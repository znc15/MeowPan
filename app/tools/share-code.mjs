// Run from app/ with Vite on localhost:5183. One isolated SQLite drive and temporary accounts.
import assert from 'node:assert/strict';
import { setTimeout as delay } from 'node:timers/promises';
import { withTestDrive } from './drive-browser.mjs';

await withTestDrive(async ({ page, browser, db, vite, apiOrigin, errors }) => {
  const cdp = await page.createCDPSession();
  await cdp.send('Browser.grantPermissions', {
    origin: vite,
    permissions: ['clipboardReadWrite', 'clipboardSanitizedWrite'],
  });

  const codeResponses = [];
  const listBodies = [];
  page.on('response', async (res) => {
    const u = new URL(res.url());
    if (/^\/api\/v1\/shares\/[^/]+\/code$/.test(u.pathname)) {
      const body = await res.text().catch(() => '');
      codeResponses.push({
        path: u.pathname,
        status: res.status(),
        cacheControl: res.headers()['cache-control'] ?? '',
        body,
      });
    } else if (u.pathname === '/api/v1/shares' && res.request().method() === 'GET') {
      const body = await res.text().catch(() => '');
      listBodies.push(body);
    }
  });

  const see = (sel, target = page) => target.waitForSelector(sel, { visible: true });
  const click = async (sel, target = page) => {
    await see(sel, target);
    await target.click(sel);
  };
  const readClipboard = () => page.evaluate(() => navigator.clipboard.readText());
  const waitClipboard = async (expected) => {
    for (let i = 0; i < 40; i++) {
      const text = await readClipboard();
      if (text === expected) return text;
      await delay(50);
    }
    throw new Error(`clipboard did not become ${expected}`);
  };

  // 1. Register owner and create a file for UI share-creation test + fixture shares.
  const fixture = await page.evaluate(async () => {
    const { api } = await import('/src/lib/api.ts');
    await api.auth.register({
      email: 'code-owner@example.test',
      name: '林深',
      password: crypto.randomUUID() + 'Aa1',
    });
    const mk = async (name) =>
      api.files.createMarkdown({ parent_id: 'root', name, content: 'content ' + name });

    const uiFile = await mk('新建分享验证');
    const customFile = await mk('自定义提取码');
    const legacyFile = await mk('历史旧分享');
    const publicFile = await mk('无提取码分享');
    const revokedFile = await mk('已撤销受保护');
    const expiredFile = await mk('已过期受保护');
    const staleFile = await mk('并发撤销测试');

    const customShare = await api.shares.create({
      node_id: customFile.id,
      password: 'Alpha2026',
      expires_in_days: 7,
    });
    const legacyShare = await api.shares.create({
      node_id: legacyFile.id,
      password: 'Legacy88',
      expires_in_days: 7,
    });
    const publicShare = await api.shares.create({
      node_id: publicFile.id,
      expires_in_days: 7,
    });
    const revokedShare = await api.shares.create({
      node_id: revokedFile.id,
      password: 'Revoke77',
      expires_in_days: 7,
    });
    await api.shares.revoke(revokedShare.id);
    const expiredShare = await api.shares.create({
      node_id: expiredFile.id,
      password: 'Expire66',
      expires_in_days: 7,
    });
    const staleShare = await api.shares.create({
      node_id: staleFile.id,
      password: 'Stale55',
      expires_in_days: 7,
    });

    const readTok = await api.auth.tokens.create({ name: 'ReadOnly', scope: 'read' });
    const writeTok = await api.auth.tokens.create({ name: 'ReadWrite', scope: 'write' });

    return {
      uiFile,
      customShare,
      legacyShare,
      publicShare,
      revokedShare,
      expiredShare,
      staleShare,
      readToken: readTok.token,
      writeToken: writeTok.token,
    };
  });

  // Simulate a pre-032 legacy share (keeps Argon2id password_hash, clears password_enc) and an expired share.
  db.prepare("UPDATE shares SET password_enc='' WHERE id=?").run(fixture.legacyShare.id);
  db.prepare("UPDATE shares SET expires_at='2020-01-01T00:00:00Z' WHERE id=?").run(
    fixture.expiredShare.id,
  );
  const legacyBefore = db
    .prepare('SELECT password_hash, password_enc, auth_version FROM shares WHERE id=?')
    .get(fixture.legacyShare.id);
  assert.equal(legacyBefore.password_enc, '');
  assert.ok(legacyBefore.password_hash.startsWith('$argon2id$'));

  // 2. Verify ShareDialog creation UI no longer shows "仅显示一次".
  await page.reload({ waitUntil: 'networkidle2' });
  await see(`[data-file-id="${fixture.uiFile.id}"]`);
  await click(`[data-file-id="${fixture.uiFile.id}"] [data-action="more"]`);
  await click('#context-menu ::-p-text(分享)');
  await see('#share-use-pwd');
  const checked = await page.$eval('#share-use-pwd', (el) => el.checked);
  if (!checked) await click('#share-use-pwd');
  await click('#share-submit');
  await see('#share-result-code');
  const uiCreatedCode = await page.$eval('#share-result-code', (el) => el.value);
  assert.ok(uiCreatedCode.length >= 4, 'auto-generated code shown after share creation');
  const createModalText = await page.$eval('#modal-box', (el) => el.innerText);
  assert.ok(!createModalText.includes('仅显示一次'), 'ShareDialog drops old one-time copy');
  assert.ok(
    createModalText.includes('可在我的分享查看'),
    'ShareDialog explains viewable in Shares',
  );
  assert.ok(!createModalText.includes('\u00b7'), 'no middle dot in create modal');
  await click('#modal-box ::-p-text(完成)');

  // 3. Navigate to SharesPage and verify strict on-demand loading + list isolation.
  codeResponses.length = 0;
  listBodies.length = 0;
  await click('#sidebar [data-nav="shares"]');
  await see(`[data-share-id="${fixture.customShare.id}"]`);
  await delay(250);

  assert.equal(codeResponses.length, 0, 'loading SharesPage must NOT auto-fetch any extract code');
  assert.ok(listBodies.length >= 1, 'shares list was fetched');
  const allSecrets = [uiCreatedCode, 'Alpha2026', 'Legacy88', 'Revoke77', 'Expire66', 'Stale55'];
  for (const body of listBodies) {
    for (const secret of allSecrets) {
      assert.ok(!body.includes(secret), `GET /api/v1/shares leaked ${secret}`);
    }
  }
  const initialPageText = await page.evaluate(() => document.body.innerText);
  for (const secret of allSecrets) {
    assert.ok(!initialPageText.includes(secret), `initial DOM leaked ${secret}`);
  }
  assert.equal(await page.$(`[data-share-code-box="${fixture.publicShare.id}"]`), null);
  assert.equal(await page.$(`[data-share-code-box="${fixture.revokedShare.id}"]`), null);
  assert.equal(await page.$(`[data-share-code-box="${fixture.expiredShare.id}"]`), null);
  assert.ok(await page.$(`[data-share-code-reveal="${fixture.customShare.id}"]`));
  assert.ok(await page.$(`[data-share-code-reveal="${fixture.legacyShare.id}"]`));

  // 4. On-demand reveal -> copy -> hide -> reload -> reveal again.
  await click(`[data-share-code-reveal="${fixture.customShare.id}"]`);
  await see(`[data-share-code-value="${fixture.customShare.id}"]`);
  assert.equal(
    await page.$eval(`[data-share-code-value="${fixture.customShare.id}"]`, (el) =>
      el.textContent?.trim(),
    ),
    'Alpha2026',
  );
  const firstCodeResp = codeResponses.at(-1);
  assert.equal(firstCodeResp.status, 200);
  assert.equal(firstCodeResp.cacheControl, 'no-store');

  await click(`[data-share-code-copy="${fixture.customShare.id}"]`);
  assert.equal(await waitClipboard('Alpha2026'), 'Alpha2026');

  await click(`[data-share-code-hide="${fixture.customShare.id}"]`);
  await see(`[data-share-code-reveal="${fixture.customShare.id}"]`);
  assert.equal(await page.$(`[data-share-code-value="${fixture.customShare.id}"]`), null);
  assert.ok(!(await page.evaluate(() => document.body.innerText.includes('Alpha2026'))));

  await page.reload({ waitUntil: 'networkidle2' });
  await click('#sidebar [data-nav="shares"]');
  await see(`[data-share-code-reveal="${fixture.customShare.id}"]`);
  await click(`[data-share-code-reveal="${fixture.customShare.id}"]`);
  await see(`[data-share-code-value="${fixture.customShare.id}"]`);
  assert.equal(
    await page.$eval(`[data-share-code-value="${fixture.customShare.id}"]`, (el) =>
      el.textContent?.trim(),
    ),
    'Alpha2026',
  );

  // Guest browser helper to verify real unlock behavior.
  const guestUnlockStatus = async (token, code) => {
    const res = await fetch(
      `${apiOrigin}/api/v1/public/shares/${encodeURIComponent(token)}/unlock`,
      {
        method: 'POST',
        headers: { 'Content-Type': 'application/json', Origin: vite },
        body: JSON.stringify({ code }),
      },
    );
    return res.status;
  };
  assert.equal(await guestUnlockStatus(fixture.customShare.token, 'Alpha2026'), 200);

  // 5. Reset code -> verify updated ResetCodeDialog copy, card collapse, list isolation, and new code reveal.
  listBodies.length = 0;
  await click(`[data-share-actions="${fixture.customShare.id}"]`);
  await click('#context-menu ::-p-text(重置提取码)');
  await see('#reset-code-input');
  await page.type('#reset-code-input', 'Beta2026');
  await click('#reset-code-confirm');
  await see('#reset-code-value');
  assert.equal(await page.$eval('#reset-code-value', (el) => el.value), 'Beta2026');
  const resetModalText = await page.$eval('#modal-box', (el) => el.innerText);
  assert.ok(!resetModalText.includes('仅显示一次'), 'ResetCodeDialog drops old one-time copy');
  assert.ok(!resetModalText.includes('\u00b7'), 'no middle dot in reset modal');
  await click('#modal-box ::-p-text(我已保存)');
  await delay(250);

  for (const body of listBodies) {
    assert.ok(!body.includes('Beta2026'), 'list after reset must not leak new code');
  }
  assert.equal(
    await page.$(`[data-share-code-value="${fixture.customShare.id}"]`),
    null,
    'reset clears previously revealed old code',
  );
  await click(`[data-share-code-reveal="${fixture.customShare.id}"]`);
  await see(`[data-share-code-value="${fixture.customShare.id}"]`);
  assert.equal(
    await page.$eval(`[data-share-code-value="${fixture.customShare.id}"]`, (el) =>
      el.textContent?.trim(),
    ),
    'Beta2026',
  );
  assert.equal(await guestUnlockStatus(fixture.customShare.token, 'Alpha2026'), 403);
  assert.equal(await guestUnlockStatus(fixture.customShare.token, 'Beta2026'), 200);

  // 6. Legacy share without ciphertext: old access keeps working, DB untouched, UI explains & offers explicit reset.
  assert.equal(await guestUnlockStatus(fixture.legacyShare.token, 'Legacy88'), 200);
  await click(`[data-share-code-reveal="${fixture.legacyShare.id}"]`);
  await see(
    `[data-share-code-box="${fixture.legacyShare.id}"][data-share-code-state="unavailable"]`,
  );
  const legacyNotice = await page.$eval(
    `[data-share-code-box="${fixture.legacyShare.id}"]`,
    (el) => el.innerText,
  );
  assert.ok(legacyNotice.includes('原提取码仍可正常访问'));
  assert.ok(legacyNotice.includes('重设提取码'));
  assert.ok(!legacyNotice.includes('\u00b7'));
  const legacyAfterRead = db
    .prepare('SELECT password_hash, password_enc, auth_version FROM shares WHERE id=?')
    .get(fixture.legacyShare.id);
  assert.deepEqual(legacyAfterRead, legacyBefore, 'reading legacy share must not mutate DB');
  assert.equal(await guestUnlockStatus(fixture.legacyShare.token, 'Legacy88'), 200);

  // Explicit reset from card notice makes legacy share viewable.
  await click(`[data-share-code-reset="${fixture.legacyShare.id}"]`);
  await see('#reset-code-input');
  await page.type('#reset-code-input', 'ResetLeg9');
  await click('#reset-code-confirm');
  await see('#reset-code-value');
  await click('#modal-box ::-p-text(我已保存)');
  await click(`[data-share-code-reveal="${fixture.legacyShare.id}"]`);
  await see(`[data-share-code-value="${fixture.legacyShare.id}"]`);
  assert.equal(
    await page.$eval(`[data-share-code-value="${fixture.legacyShare.id}"]`, (el) =>
      el.textContent?.trim(),
    ),
    'ResetLeg9',
  );
  assert.equal(await guestUnlockStatus(fixture.legacyShare.token, 'Legacy88'), 403);
  assert.equal(await guestUnlockStatus(fixture.legacyShare.token, 'ResetLeg9'), 200);

  // 7. Stale share revoked out-of-band: clicking reveal handles 404 and refreshes card to Revoked.
  db.prepare('UPDATE shares SET revoked_at=? WHERE id=?').run(
    new Date().toISOString(),
    fixture.staleShare.id,
  );
  await click(`[data-share-code-reveal="${fixture.staleShare.id}"]`);
  await page.waitForFunction(
    (id) => !document.querySelector(`[data-share-code-box="${id}"]`),
    {},
    fixture.staleShare.id,
  );
  const staleCardText = await page.$eval(
    `[data-share-id="${fixture.staleShare.id}"]`,
    (el) => el.innerText,
  );
  assert.ok(staleCardText.includes('已撤销'), 'stale share refreshed to revoked state');

  // 8. Backend security boundaries: API tokens, anonymous, non-owner, unprotected/revoked/expired.
  const probe = async (path, headers = {}) => {
    const res = await fetch(apiOrigin + path, { headers });
    return {
      status: res.status,
      cc: res.headers.get('cache-control') ?? '',
      body: await res.text(),
    };
  };
  const anon = await probe(`/api/v1/shares/${fixture.customShare.id}/code`);
  assert.equal(anon.status, 401);
  assert.equal(anon.cc, 'no-store');
  for (const tok of [fixture.readToken, fixture.writeToken]) {
    const res = await probe(`/api/v1/shares/${fixture.customShare.id}/code`, {
      Authorization: `Bearer ${tok}`,
    });
    assert.equal(res.status, 403);
    assert.equal(res.cc, 'no-store');
    assert.ok(!res.body.includes('Beta2026'));
  }
  const ownerChecks = await page.evaluate(
    async (ids) => {
      const out = {};
      for (const [k, id] of Object.entries(ids)) {
        const r = await fetch(`/api/v1/shares/${encodeURIComponent(id)}/code`, {
          credentials: 'include',
        });
        out[k] = { status: r.status, cc: r.headers.get('cache-control') ?? '' };
      }
      return out;
    },
    {
      unprotected: fixture.publicShare.id,
      revoked: fixture.revokedShare.id,
      expired: fixture.expiredShare.id,
    },
  );
  assert.deepEqual(ownerChecks, {
    unprotected: { status: 404, cc: 'no-store' },
    revoked: { status: 404, cc: 'no-store' },
    expired: { status: 404, cc: 'no-store' },
  });

  // Second user session cannot view owner's share code.
  const otherCtx = await browser.createBrowserContext();
  try {
    const otherPage = await otherCtx.newPage();
    otherPage.on('pageerror', (e) => errors.push(e.message));
    await otherPage.setRequestInterception(true);
    otherPage.on('request', (r) => {
      const u = new URL(r.url());
      if (u.pathname.startsWith('/api/'))
        return r.continue({ url: apiOrigin + u.pathname + u.search });
      return r.continue();
    });
    await otherPage.goto(vite, { waitUntil: 'networkidle2' });
    const otherStatus = await otherPage.evaluate(async (shareId) => {
      const { api } = await import('/src/lib/api.ts');
      await api.auth.register({
        email: 'other-user@example.test',
        name: 'Other',
        password: crypto.randomUUID() + 'Aa1',
      });
      const r = await fetch(`/api/v1/shares/${encodeURIComponent(shareId)}/code`, {
        credentials: 'include',
      });
      return { status: r.status, text: await r.text() };
    }, fixture.customShare.id);
    assert.equal(otherStatus.status, 404);
    assert.ok(!otherStatus.text.includes('Beta2026'));
  } finally {
    await otherCtx.close();
  }

  // 9. English locale & 390px mobile layout verification (zero Chinese in EN, zero overflow).
  // Make legacyShare unavailable again briefly to inspect EN unavailable notice too.
  db.prepare("UPDATE shares SET password_enc='' WHERE id=?").run(fixture.legacyShare.id);
  const setLocale = async (locale) => {
    await page.evaluate(async (nextLocale) => {
      const { api } = await import('/src/lib/api.ts');
      await api.bootstrap();
      await api.auth.updateProfile({ preferences: { locale: nextLocale } });
    }, locale);
    await page.reload({ waitUntil: 'networkidle2' });
    await page.waitForFunction((lang) => document.documentElement.lang === lang, {}, locale);
    await page.evaluate(() => {
      const btn = [...document.querySelectorAll('[data-nav="shares"]')].find(
        (el) => el.offsetParent !== null,
      );
      if (!btn) throw new Error('missing visible shares nav');
      btn.click();
    });
    await see(`[data-share-code-reveal="${fixture.customShare.id}"]`);
  };
  await setLocale('en-US');

  await click(`[data-share-code-reveal="${fixture.customShare.id}"]`);
  await see(`[data-share-code-value="${fixture.customShare.id}"]`);
  await click(`[data-share-code-reveal="${fixture.legacyShare.id}"]`);
  await see(
    `[data-share-code-box="${fixture.legacyShare.id}"][data-share-code-state="unavailable"]`,
  );

  const enBoxes = await page.evaluate(
    (ids) =>
      ids.map((id) => document.querySelector(`[data-share-code-box="${id}"]`)?.innerText ?? ''),
    [fixture.customShare.id, fixture.legacyShare.id],
  );
  for (const txt of enBoxes) {
    assert.ok(txt.length > 0);
    assert.ok(!/[\u4e00-\u9fff]/.test(txt), `English code box contained Chinese: ${txt}`);
    assert.ok(!txt.includes('\u00b7'), `English code box contained middle dot: ${txt}`);
  }
  assert.ok(
    enBoxes[0].includes('Beta2026') && enBoxes[0].includes('Copy') && enBoxes[0].includes('Hide'),
  );
  assert.ok(enBoxes[1].includes('Reset code'));

  // Mobile 390x844 check in EN and ZH (explicitly verify cards & code boxes exist and have zero overflow).
  const checkNoOverflow = async (label) => {
    const res = await page.evaluate(() => {
      const cards = document.querySelectorAll('.mp-share-card');
      const boxes = document.querySelectorAll('[data-share-code-box]');
      const bad = [];
      if (document.documentElement.scrollWidth > window.innerWidth + 1) bad.push('document');
      for (const el of [...cards, ...boxes]) {
        const rect = el.getBoundingClientRect();
        if (el.scrollWidth > el.clientWidth + 1 || rect.right > window.innerWidth + 1) {
          bad.push(
            el.getAttribute('data-share-id') ||
              el.getAttribute('data-share-code-box') ||
              el.className,
          );
        }
      }
      return { cardCount: cards.length, boxCount: boxes.length, bad };
    });
    assert.ok(res.cardCount >= 4, `expected share cards in ${label}, got ${res.cardCount}`);
    assert.ok(res.boxCount >= 2, `expected code boxes in ${label}, got ${res.boxCount}`);
    assert.deepEqual(res.bad, [], `mobile overflow in ${label}`);
  };
  await page.setViewport({ width: 390, height: 844, isMobile: true, hasTouch: true });
  await setLocale('en-US');
  await delay(200);
  await click(`[data-share-code-reveal="${fixture.customShare.id}"]`);
  await see(`[data-share-code-value="${fixture.customShare.id}"]`);
  await click(`[data-share-code-reveal="${fixture.legacyShare.id}"]`);
  await see(
    `[data-share-code-box="${fixture.legacyShare.id}"][data-share-code-state="unavailable"]`,
  );
  await checkNoOverflow('en-US mobile');
  await click(`[data-share-code-copy="${fixture.customShare.id}"]`);
  assert.equal(await waitClipboard('Beta2026'), 'Beta2026');
  await click(`[data-share-code-hide="${fixture.customShare.id}"]`);
  await see(`[data-share-code-reveal="${fixture.customShare.id}"]`);

  await setLocale('zh-CN');
  await delay(200);
  await click(`[data-share-code-reveal="${fixture.customShare.id}"]`);
  await see(`[data-share-code-value="${fixture.customShare.id}"]`);
  await click(`[data-share-code-reveal="${fixture.legacyShare.id}"]`);
  await see(
    `[data-share-code-box="${fixture.legacyShare.id}"][data-share-code-state="unavailable"]`,
  );
  await checkNoOverflow('zh-CN mobile');

  assert.deepEqual(errors, []);
  console.log(
    'share-code passed: reveal/copy/hide, refresh, reset, legacy, security, i18n & mobile verified',
  );
});
