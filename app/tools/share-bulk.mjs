// Run from app/ with Vite on localhost:5183. One isolated SQLite drive and account.
import assert from 'node:assert/strict';
import { mkdirSync } from 'node:fs';
import { join } from 'node:path';
import { setTimeout as delay } from 'node:timers/promises';
import { withTestDrive } from './drive-browser.mjs';

await withTestDrive(async ({ page, vite, db, errors }) => {
  const shots = process.env.BROWSE_SHOTS;
  if (shots) mkdirSync(shots, { recursive: true });
  const card = (id) => `[data-share-id="${id}"]`;
  const checkbox = (id) => `[data-share-select="${id}"]`;
  const see = (selector) => page.waitForSelector(selector, { visible: true });
  const hide = (selector) => page.waitForSelector(selector, { hidden: true });
  const click = async (selector) => {
    await see(selector);
    await page.click(selector);
  };
  const text = (selector) => page.$eval(selector, (el) => el.textContent?.trim() ?? '');
  const selectedCount = (value) =>
    page.waitForFunction(
      (expected) =>
        document.querySelector('#share-selected-count')?.textContent?.trim() === expected,
      {},
      value,
    );
  const expiryOptions = async () => {
    await page.waitForFunction(() => {
      const trigger = document.querySelector('#share-bulk-expiry-mode');
      const listId = trigger?.getAttribute('aria-controls');
      return !!(listId && document.getElementById(listId));
    });
    return page.evaluate(() => {
      const trigger = document.querySelector('#share-bulk-expiry-mode');
      const listId = trigger?.getAttribute('aria-controls');
      const list = listId ? document.getElementById(listId) : null;
      return list
        ? [...list.querySelectorAll('[role="option"]')].map((el) => el.textContent?.trim())
        : [];
    });
  };
  const chooseOption = async (label) => {
    await page.waitForFunction(() => {
      const trigger = document.querySelector('#share-bulk-expiry-mode');
      const listId = trigger?.getAttribute('aria-controls');
      return !!(listId && document.getElementById(listId));
    });
    const ok = await page.evaluate((target) => {
      const trigger = document.querySelector('#share-bulk-expiry-mode');
      const listId = trigger?.getAttribute('aria-controls');
      const list = listId ? document.getElementById(listId) : null;
      const option = [...(list?.querySelectorAll('[role="option"]') ?? [])].find(
        (el) => el.textContent?.trim() === target,
      );
      if (!option) return false;
      option.click();
      return true;
    }, label);
    assert(ok, 'missing select option: ' + label);
  };
  const shoot = async (name) => {
    if (!shots) return;
    await page.evaluate(() =>
      Promise.all(
        document
          .getAnimations()
          .filter((a) => a.effect.getTiming().iterations !== Infinity)
          .map((a) => a.finished.catch(() => {})),
      ),
    );
    await page.screenshot({ path: join(shots, 'share-bulk-' + name + '.png') });
  };

  const fixture = await page.evaluate(async () => {
    const { api } = await import('/src/lib/api.ts');
    await api.auth.register({
      email: 'owner@example.test',
      name: '林清',
      password: crypto.randomUUID() + 'Aa1',
    });
    const items = [];
    for (let i = 1; i <= 13; i++) {
      const name = '分享文件 ' + String(i).padStart(2, '0');
      const file = await api.files.createMarkdown({
        parent_id: 'root',
        name,
        content: 'note ' + i,
      });
      const share = await api.shares.create({
        node_id: file.id,
        auto_password: i === 13 || i === 4,
        expires_in_days: 0,
      });
      items.push({
        id: share.id,
        fileName: share.node_name,
        url: share.url,
        code: share.extract_code || '',
      });
    }
    const revokedFile = await api.files.createMarkdown({
      parent_id: 'root',
      name: '已撤销分享',
      content: 'revoked',
    });
    const revoked = await api.shares.create({ node_id: revokedFile.id, expires_in_days: 0 });
    await api.shares.revoke(revoked.id);
    return { items, revoked: { id: revoked.id, url: revoked.url } };
  });
  const byIndex = (n) => fixture.items[n - 1];
  const stamp = (n) => `2026-01-01T00:00:${String(n).padStart(2, '0')}Z`;
  fixture.items.forEach((item, index) => {
    db.prepare('UPDATE shares SET created_at=?, updated_at=? WHERE id=?').run(
      stamp(index + 1),
      stamp(index + 1),
      item.id,
    );
  });
  db.prepare('UPDATE shares SET created_at=?, updated_at=? WHERE id=?').run(
    stamp(14),
    stamp(14),
    fixture.revoked.id,
  );
  db.prepare('UPDATE shares SET expires_at=? WHERE id=?').run(
    '2020-01-01T00:00:00Z',
    byIndex(6).id,
  );
  db.prepare('UPDATE shares SET expires_at=? WHERE id=?').run(
    '2020-01-01T00:00:00Z',
    byIndex(2).id,
  );

  await page.reload({ waitUntil: 'networkidle2' });
  await click('#sidebar [data-nav="shares"]');
  await see('#share-bulk-bar');
  await page.waitForFunction(() => document.querySelectorAll('[data-share-id]').length === 10);
  const page1Order = await page.$$eval('[data-share-id]', (els) =>
    els.map((el) => el.getAttribute('data-share-id')),
  );
  assert.deepEqual(page1Order, [
    fixture.revoked.id,
    ...[13, 12, 11, 10, 9, 8, 7, 6, 5].map((n) => byIndex(n).id),
  ]);
  assert.equal(await text('#share-selected-count'), '已选 0 项');
  assert.equal(await text('#share-bulk-copy'), '复制有效链接 (0)');
  assert.equal(await text('#share-bulk-expiry'), '调整有效期 (0)');
  assert.equal(await text('#share-bulk-revoke'), '撤销分享 (0)');
  assert(await page.$eval('#share-bulk-copy', (el) => el.disabled));
  assert(await page.$eval('#share-bulk-expiry', (el) => el.disabled));
  assert(await page.$eval('#share-bulk-revoke', (el) => el.disabled));
  assert.deepEqual(
    await page.$eval(checkbox(fixture.revoked.id), (el) => ({
      disabled: el.disabled,
      checked: el.checked,
    })),
    { disabled: true, checked: false },
  );

  await click(checkbox(byIndex(13).id));
  await selectedCount('已选 1 项');
  assert.equal(await text('#share-bulk-copy'), '复制有效链接 (1)');
  assert.equal(await text('#share-bulk-expiry'), '调整有效期 (1)');
  assert.equal(await text('#share-bulk-revoke'), '撤销分享 (1)');
  assert(await page.$eval(card(byIndex(13).id), (el) => el.dataset.shareSelected === 'true'));
  assert(await page.$eval('#share-select-page', (el) => el.indeterminate && !el.checked));

  await click('#share-select-page');
  await selectedCount('已选 9 项');
  assert.equal(await text('#share-bulk-copy'), '复制有效链接 (8)');
  assert.equal(await text('#share-bulk-expiry'), '调整有效期 (9)');
  assert.equal(await text('#share-bulk-revoke'), '撤销分享 (9)');
  assert(await page.$eval('#share-select-page', (el) => el.checked && !el.indeterminate));
  assert(!(await page.$eval(checkbox(fixture.revoked.id), (el) => el.checked)));
  assert.equal(await page.$$eval('[data-share-selected="true"]', (els) => els.length), 9);

  await click('.mp-pagination [aria-label="下一页"]');
  await see(card(byIndex(4).id));
  await page.waitForFunction(() => document.querySelectorAll('[data-share-id]').length === 4);
  assert.equal(await text('#share-selected-count'), '已选 9 项');
  assert(await page.$eval('#share-select-page', (el) => !el.checked && !el.indeterminate));
  await click(checkbox(byIndex(4).id));
  await click(checkbox(byIndex(2).id));
  await selectedCount('已选 11 项');
  assert.equal(await text('#share-bulk-copy'), '复制有效链接 (9)');
  assert.equal(await text('#share-bulk-expiry'), '调整有效期 (11)');
  assert.equal(await text('#share-bulk-revoke'), '撤销分享 (11)');
  assert(await page.$eval('#share-select-page', (el) => el.indeterminate && !el.checked));

  await click('.mp-pagination [aria-label="上一页"]');
  await see(card(byIndex(13).id));
  await page.waitForFunction(() => document.querySelectorAll('[data-share-id]').length === 10);
  assert.equal(await text('#share-selected-count'), '已选 11 项');
  assert(await page.$eval(checkbox(byIndex(13).id), (el) => el.checked));
  assert(await page.$eval('#share-select-page', (el) => el.checked && !el.indeterminate));
  await click('.mp-pagination [aria-label="下一页"]');
  await see(card(byIndex(4).id));
  await page.waitForFunction(() => document.querySelectorAll('[data-share-id]').length === 4);
  assert(await page.$eval(checkbox(byIndex(4).id), (el) => el.checked));
  assert(await page.$eval(checkbox(byIndex(2).id), (el) => el.checked));
  await shoot('selected');

  await page.evaluate(() => {
    window.__copied = null;
    Object.defineProperty(navigator, 'clipboard', {
      configurable: true,
      value: {
        writeText: async (value) => {
          window.__copied = value;
        },
      },
    });
  });
  await click('#share-bulk-copy');
  await page.waitForFunction(() => typeof window.__copied === 'string');
  await page.waitForFunction(() =>
    document.body.innerText.includes('已复制 9 条有效链接，跳过 2 条失效链接'),
  );
  const copied = await page.evaluate(() => window.__copied);
  const copiedLines = copied.split('\n');
  const expectedLinks = new Set(
    [13, 12, 11, 10, 9, 8, 7, 5, 4].map((n) => new URL(byIndex(n).url, vite).toString()),
  );
  assert.equal(copiedLines.length, 9);
  assert.deepEqual(new Set(copiedLines), expectedLinks);
  for (const line of copiedLines) {
    assert.match(line, /^http:\/\/localhost:5183\/s\/[^?#]+$/);
  }
  assert(!copiedLines.includes(new URL(byIndex(6).url, vite).toString()));
  assert(!copiedLines.includes(new URL(byIndex(2).url, vite).toString()));
  assert(!copiedLines.includes(new URL(fixture.revoked.url, vite).toString()));
  assert(!copied.includes('?code='));
  assert(!copied.includes('?pwd='));

  await click('#share-bulk-clear');
  await selectedCount('已选 0 项');
  assert.equal(await page.$$eval('[data-share-select]:checked', (els) => els.length), 0);
  assert(
    await page.$eval('#share-bulk-copy', (el) => el.disabled && el.textContent.includes('(0)')),
  );
  await click(checkbox(byIndex(2).id));
  await selectedCount('已选 1 项');
  assert.equal(await text('#share-bulk-copy'), '复制有效链接 (0)');
  assert(await page.$eval('#share-bulk-copy', (el) => el.disabled));
  assert.equal(await text('#share-bulk-expiry'), '调整有效期 (1)');
  assert(await page.$eval('#share-bulk-expiry', (el) => !el.disabled));
  await click('#share-bulk-clear');
  await selectedCount('已选 0 项');

  await click(checkbox(byIndex(3).id));
  await selectedCount('已选 1 项');
  await page.type('input[role="searchbox"]', '分享文件 03');
  await selectedCount('已选 0 项');
  await click('button[aria-label="清除搜索"]');
  await see(card(byIndex(13).id));
  await page.waitForFunction(() => document.querySelectorAll('[data-share-id]').length === 10);
  assert.equal(await text('#share-selected-count'), '已选 0 项');

  await click('#share-select-page');
  await selectedCount('已选 9 项');
  await click('.mp-pagination [aria-label="下一页"]');
  await see(card(byIndex(4).id));
  await page.waitForFunction(() => document.querySelectorAll('[data-share-id]').length === 4);
  await click(checkbox(byIndex(4).id));
  await click(checkbox(byIndex(2).id));
  await selectedCount('已选 11 项');

  await click('#share-bulk-expiry');
  await see('#share-bulk-expiry-mode');
  assert((await text('#modal-box')).includes('已选 11 个分享'));
  assert((await text('#modal-box')).includes('含 2 个已过期分享'));
  assert.equal(await text('#share-bulk-expiry-mode'), '7 天');
  await click('#share-bulk-expiry-mode');
  const options = await expiryOptions();
  assert.deepEqual(options, ['永不过期', '1 天', '7 天', '30 天', '自定义时间']);
  await chooseOption('自定义时间');
  await see('#share-bulk-expiry-date');
  await click('#share-bulk-expiry-confirm');
  await page.waitForFunction(() =>
    document.querySelector('#modal-box')?.textContent?.includes('请选择晚于当前时间的日期和时间'),
  );
  const target = await page.evaluate(() => {
    const date = new Date(Date.now() + 3 * 86400_000);
    date.setSeconds(0, 0);
    const pad = (value) => String(value).padStart(2, '0');
    const local = `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}T${pad(date.getHours())}:${pad(date.getMinutes())}`;
    const input = document.querySelector('#share-bulk-expiry-date');
    const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set;
    setter.call(input, local);
    input.dispatchEvent(new Event('input', { bubbles: true }));
    return { local, iso: date.toISOString() };
  });
  assert.equal(await page.$eval('#share-bulk-expiry-date', (el) => el.value), target.local);

  const externalExpiry = await page.evaluate(async (share12) => {
    const { api, requestData } = await import('/src/lib/api.ts');
    await api.bootstrap();
    const result = await requestData('/api/v1/shares/' + encodeURIComponent(share12) + '/expiry', {
      method: 'PATCH',
      body: { current_expires_at: null, expires_in_days: 5 },
    });
    return result.expires_at;
  }, byIndex(12).id);
  await page.evaluate(async (share4) => {
    const { api } = await import('/src/lib/api.ts');
    await api.bootstrap();
    await api.shares.revoke(share4);
  }, byIndex(4).id);
  await page.evaluate(() => {
    const orig = window.fetch.bind(window);
    window.__bulkFetch = { active: 0, max: 0, calls: [] };
    window.fetch = async (input, init) => {
      const url = typeof input === 'string' ? input : input.url;
      const method = (init?.method || 'GET').toUpperCase();
      if (method === 'PATCH' && /\/api\/v1\/shares\/[^/]+\/expiry$/.test(url)) {
        const state = window.__bulkFetch;
        state.active += 1;
        state.max = Math.max(state.max, state.active);
        state.calls.push({
          id: decodeURIComponent(url.split('/shares/')[1].split('/')[0]),
          body: JSON.parse(init.body),
        });
        await new Promise((resolve) => setTimeout(resolve, 300));
        try {
          return await orig(input, init);
        } finally {
          state.active -= 1;
        }
      }
      return orig(input, init);
    };
  });

  await click('#share-bulk-expiry-confirm');
  await see('#share-bulk-pause');
  await click('#share-bulk-pause');
  await page.waitForFunction(() =>
    document.querySelector('#share-bulk-status')?.textContent?.includes('已暂停，已完成 3/11'),
  );
  await see('[data-bulk-failure-id="' + byIndex(12).id + '"]');
  assert.equal(await page.$$eval('[data-bulk-failure-id]', (els) => els.length), 1);
  assert.equal(await text('#share-bulk-pause'), '继续');
  await delay(450);
  assert.equal(await text('#share-bulk-status'), '已暂停，已完成 3/11');
  const pausedFetch = await page.evaluate(() => ({
    calls: window.__bulkFetch.calls.length,
    max: window.__bulkFetch.max,
  }));
  assert.equal(pausedFetch.calls, 3);
  assert.equal(pausedFetch.max, 3);
  await shoot('paused');
  await click('#share-bulk-pause');
  await page.waitForFunction(() =>
    document.querySelector('#share-bulk-status')?.textContent?.includes('成功 9 项，失败 2 项'),
  );
  await see('#share-bulk-retry');
  const failures = await page.$$eval('[data-bulk-failure-id]', (els) =>
    els.map((el) => el.getAttribute('data-bulk-failure-id')),
  );
  assert.deepEqual(new Set(failures), new Set([byIndex(12).id, byIndex(4).id]));
  const failureText = (id) =>
    page.$eval(`[data-bulk-failure-id="${id}"]`, (el) => el.textContent ?? '');
  assert((await failureText(byIndex(12).id)).includes('分享已变更，请重试'));
  assert((await failureText(byIndex(4).id)).includes('分享已撤销或不存在'));
  await selectedCount('已选 10 项');
  const firstRun = await page.evaluate(() => window.__bulkFetch);
  assert.equal(firstRun.max, 3);
  assert.equal(firstRun.calls.length, 11);
  for (const call of firstRun.calls) {
    assert.equal(call.body.expires_at, target.iso);
    assert('current_expires_at' in call.body);
  }
  assert.equal(
    firstRun.calls.find((call) => call.id === byIndex(2).id).body.current_expires_at,
    '2020-01-01T00:00:00Z',
  );
  const row = (id) => db.prepare('SELECT expires_at, revoked_at FROM shares WHERE id=?').get(id);
  assert.equal(Date.parse(row(byIndex(13).id).expires_at), Date.parse(target.iso));
  assert.equal(Date.parse(row(byIndex(6).id).expires_at), Date.parse(target.iso));
  assert.equal(Date.parse(row(byIndex(2).id).expires_at), Date.parse(target.iso));
  assert.notEqual(row(byIndex(12).id).expires_at, target.iso);
  assert(row(byIndex(12).id).expires_at);
  assert(row(byIndex(4).id).revoked_at);
  await shoot('failed');

  await page.setViewport({ width: 390, height: 844 });
  const clipped = await page.evaluate(() =>
    ['body', '#share-bulk-bar', '#share-bulk-result', '.mp-share-grid'].flatMap((selector) =>
      [...document.querySelectorAll(selector)]
        .map((el) => ({
          selector,
          clips: el.scrollWidth > el.clientWidth + 2,
          width: el.scrollWidth,
          client: el.clientWidth,
        }))
        .filter((entry) => entry.clips),
    ),
  );
  assert.deepEqual(clipped, []);
  await shoot('mobile');
  await page.setViewport({ width: 1366, height: 900 });

  await click('#share-bulk-retry');
  await page.waitForFunction(() =>
    document.querySelector('#share-bulk-status')?.textContent?.includes('成功 1 项，失败 1 项'),
  );
  await see('#share-bulk-retry');
  const retryFailures = await page.$$eval('[data-bulk-failure-id]', (els) =>
    els.map((el) => el.getAttribute('data-bulk-failure-id')),
  );
  assert.deepEqual(retryFailures, [byIndex(4).id]);
  assert((await failureText(byIndex(4).id)).includes('分享已撤销或不存在'));
  assert.equal(Date.parse(row(byIndex(12).id).expires_at), Date.parse(target.iso));
  assert.equal(row(byIndex(4).id).expires_at, null);
  const afterRetry = await page.evaluate(() => window.__bulkFetch);
  assert.equal(afterRetry.calls.length, 13);
  assert.equal(
    afterRetry.calls.slice(11).find((call) => call.id === byIndex(12).id).body.current_expires_at,
    externalExpiry,
  );
  await click('#share-bulk-dismiss');
  await hide('#share-bulk-result');
  await click('#share-bulk-clear');
  await selectedCount('已选 0 项');

  await click(checkbox(byIndex(3).id));
  await selectedCount('已选 1 项');
  await click('#share-bulk-expiry');
  await see('#share-bulk-expiry-mode');
  await click('#share-bulk-expiry-mode');
  await chooseOption('30 天');
  await click('#share-bulk-expiry-confirm');
  await page.waitForFunction(() =>
    document.querySelector('#share-bulk-status')?.textContent?.includes('已更新 1 个分享的有效期'),
  );
  await see('#share-bulk-dismiss');
  const quickRow = row(byIndex(3).id);
  const quickDays = (Date.parse(quickRow.expires_at) - Date.now()) / 86400_000;
  assert(quickDays > 29.9 && quickDays < 30.1, 'quick expiry days: ' + quickDays);
  await click('#share-bulk-dismiss');
  await hide('#share-bulk-result');
  await click('#share-bulk-clear');
  await selectedCount('已选 0 项');

  await click(checkbox(byIndex(1).id));
  await selectedCount('已选 1 项');
  await click('#share-bulk-expiry');
  await see('#share-bulk-expiry-mode');
  await click('#share-bulk-expiry-mode');
  await chooseOption('永不过期');
  await click('#share-bulk-expiry-confirm');
  await page.waitForFunction(() =>
    document.querySelector('#share-bulk-status')?.textContent?.includes('已更新 1 个分享的有效期'),
  );
  await see('#share-bulk-dismiss');
  assert.equal(row(byIndex(1).id).expires_at, null);
  await click('#share-bulk-dismiss');
  await hide('#share-bulk-result');
  await click('#share-bulk-clear');
  await selectedCount('已选 0 项');

  await page.evaluate((failId) => {
    const orig = window.fetch.bind(window);
    window.__revokeFailed = false;
    window.fetch = async (input, init) => {
      const url = typeof input === 'string' ? input : input.url;
      const method = (init?.method || 'GET').toUpperCase();
      if (method === 'DELETE' && url.includes('/api/v1/shares/')) {
        const id = decodeURIComponent(url.split('/shares/')[1]);
        if (id === failId && !window.__revokeFailed) {
          window.__revokeFailed = true;
          return new Response(
            JSON.stringify({
              request_id: 'test-revoke',
              error: {
                code: 'INTERNAL_ERROR',
                message: '服务暂时不可用',
                retryable: true,
              },
            }),
            { status: 500, headers: { 'Content-Type': 'application/json' } },
          );
        }
      }
      return orig(input, init);
    };
  }, byIndex(1).id);
  await click(checkbox(byIndex(3).id));
  await click(checkbox(byIndex(1).id));
  await selectedCount('已选 2 项');
  await click('#share-bulk-revoke');
  await see('#share-bulk-revoke-confirm');
  assert((await text('#modal-box')).includes('已选 2 个分享'));
  await click('#share-bulk-revoke-confirm');
  await page.waitForFunction(() =>
    document.querySelector('#share-bulk-status')?.textContent?.includes('成功 1 项，失败 1 项'),
  );
  await see('#share-bulk-retry');
  assert((await failureText(byIndex(1).id)).includes('服务暂时不可用'));
  assert(row(byIndex(3).id).revoked_at);
  assert.equal(row(byIndex(1).id).revoked_at, null);
  await selectedCount('已选 1 项');
  await click('#share-bulk-retry');
  await page.waitForFunction(() =>
    document.querySelector('#share-bulk-status')?.textContent?.includes('重试成功 1 项'),
  );
  await selectedCount('已选 0 项');
  assert(row(byIndex(1).id).revoked_at);
  assert.equal(await page.$$eval('[data-bulk-failure-id]', (els) => els.length), 0);
  await click('#share-bulk-dismiss');
  await hide('#share-bulk-result');

  await click('.mp-share-tabs ::-p-text(与我共享)');
  await see('#shared-inbox');
  await click('.mp-share-tabs ::-p-text(我创建的)');
  await see('#share-bulk-bar');
  await page.waitForFunction(() => document.querySelectorAll('[data-share-id]').length === 10);
  await click(`[data-share-actions="${byIndex(13).id}"]`);
  await see('#context-menu');
  await page.keyboard.press('Escape');
  await hide('#context-menu');

  await page.evaluate(async () => {
    const { api } = await import('/src/lib/api.ts');
    await api.bootstrap();
    await api.auth.updateProfile({ preferences: { locale: 'en-US' } });
  });
  await page.reload({ waitUntil: 'networkidle2' });
  await click('#sidebar [data-nav="shares"]');
  await see('#share-bulk-bar');
  await page.waitForFunction(() => document.querySelectorAll('[data-share-id]').length === 10);
  assert.equal(await text('#share-selected-count'), '0 selected');
  const englishBar = await text('#share-bulk-bar');
  for (const label of ['Select page', 'Copy valid links (0)', 'Change expiry (0)', 'Revoke (0)']) {
    assert(englishBar.includes(label), 'missing English label: ' + label);
  }
  await click(checkbox(byIndex(13).id));
  await selectedCount('1 selected');
  assert.equal(await text('#share-bulk-clear'), 'Clear');
  await click('#share-bulk-expiry');
  await see('#share-bulk-expiry-mode');
  assert((await text('#modal-box')).includes('1 link selected'));
  await click('#share-bulk-expiry-mode');
  const englishOptions = await expiryOptions();
  assert.deepEqual(englishOptions, ['Never', '1 day', '7 days', '30 days', 'Custom date']);
  await page.keyboard.press('Escape');
  await click('#modal-box [aria-label="Close"]');
  await hide('#share-bulk-expiry-mode');

  assert.deepEqual(errors, []);
  console.log(
    'Share bulk: cross-page selection, valid-link copy, paused expiry with partial failure and retry, quick and permanent modes, revoke retry, mobile and bilingual labels passed.',
  );
});
