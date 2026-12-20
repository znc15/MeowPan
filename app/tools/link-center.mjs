// Run from app/ with Vite on localhost:5183.
import assert from 'node:assert/strict';
import { join } from 'node:path';
import { withTestDrive } from './drive-browser.mjs';

await withTestDrive(async ({ page, browser, db, vite, apiOrigin, errors }) => {
  await browser
    .defaultBrowserContext()
    .overridePermissions(vite, ['clipboard-read', 'clipboard-write']);

  const setup = await page.evaluate(async () => {
    const { api } = await import('/src/lib/api.ts');
    await api.auth.register({
      email: 'links@example.test',
      name: '陈序',
      password: crypto.randomUUID() + 'Aa7',
    });

    const folder = (display_name, parent_id = 'root') =>
      api.files.createFolder({ parent_id, display_name });
    const md = (name, parent_id = 'root', content = 'hello') =>
      api.files.createMarkdown({ parent_id, name, content });

    const assetsDir = await folder('项目素材');
    await md('logo', assetsDir.id, '# logo');
    const archiveDir = await folder('归档资料');
    const reportFile = await md('季度报告_100%', archiveDir.id, '# report');
    const expiredFile = await md('旧版方案', 'root', 'expired');
    const exhaustedFile = await md('限量手册', 'root', 'limit');
    const missingUrlFile = await md('密钥轮换文件', 'root', 'sealed');
    const trashedFile = await md('回收站文档', 'root', 'trash');
    const singleRevokeFile = await md('临时草稿', 'root', 'draft');
    const batchOneFile = await md('批量撤销甲', 'root', 'batch-1');
    const batchTwoFile = await md('批量撤销乙', 'root', 'batch-2');

    const extraLinks = [];
    for (let i = 1; i <= 4; i++) {
      const f = await md(`分发包-0${i}`, 'root', `pack-${i}`);
      extraLinks.push(await api.files.directLinks.create(f.id, {}));
    }

    const folderLink = await api.files.directLinks.create(assetsDir.id, { max_downloads: 5 });
    const reportLink = await api.files.directLinks.create(reportFile.id, {});
    const expiredLink = await api.files.directLinks.create(expiredFile.id, {});
    const exhaustedLink = await api.files.directLinks.create(exhaustedFile.id, {
      max_downloads: 1,
    });
    const missingUrlLink = await api.files.directLinks.create(missingUrlFile.id, {});
    const trashedLink = await api.files.directLinks.create(trashedFile.id, {});
    const singleRevokeLink = await api.files.directLinks.create(singleRevokeFile.id, {});
    const batchOneLink = await api.files.directLinks.create(batchOneFile.id, {});
    const batchTwoLink = await api.files.directLinks.create(batchTwoFile.id, {});

    await api.files.trash(trashedFile.id);

    return {
      assetsDir,
      archiveDir,
      reportFile,
      folderLink,
      reportLink,
      expiredLink,
      exhaustedLink,
      missingUrlLink,
      trashedLink,
      singleRevokeLink,
      batchOneLink,
      batchTwoLink,
      extraLinks,
    };
  });

  // Exhaust exhaustedLink through the real public /d/ endpoint.
  const dlResp = await fetch(apiOrigin + new URL(setup.exhaustedLink.url).pathname);
  assert.equal(dlResp.status, 200);
  assert.equal(await dlResp.text(), 'limit');

  // Mark expiredLink as expired and missingUrlLink with an unavailable key version.
  db.prepare("UPDATE direct_links SET expires_at='2020-01-01T00:00:00Z' WHERE id=?").run(
    setup.expiredLink.id,
  );
  db.prepare('UPDATE direct_links SET token=? WHERE id=?').run(
    'retired-ver:invalid',
    setup.missingUrlLink.id,
  );

  // Give deterministic descending timestamps so page 1 contains our key showcase rows.
  const orderOldestToNewest = [
    ...setup.extraLinks.map((l) => l.id),
    setup.trashedLink.id,
    setup.expiredLink.id,
    setup.exhaustedLink.id,
    setup.missingUrlLink.id,
    setup.batchTwoLink.id,
    setup.batchOneLink.id,
    setup.singleRevokeLink.id,
    setup.reportLink.id,
    setup.folderLink.id,
  ];
  const baseMs = Date.parse('2026-12-01T08:00:00Z');
  for (let i = 0; i < orderOldestToNewest.length; i++) {
    const ts = new Date(baseMs + i * 60000).toISOString();
    db.prepare('UPDATE direct_links SET created_at=? WHERE id=?').run(ts, orderOldestToNewest[i]);
  }

  const show = (selector) => page.waitForSelector(selector, { visible: true });
  const hide = (selector) => page.waitForSelector(selector, { hidden: true });
  const click = async (selector) => {
    await show(selector);
    await page.click(selector);
  };
  const linkRow = (id) => db.prepare('SELECT * FROM direct_links WHERE id=?').get(id);

  const openCenter = async () => {
    await click('#sidebar [data-nav="shares"]');
    await click('[data-open-links]');
    await show('[data-link-center]');
    await show('[data-link-item]');
  };

  const checkLayout = async (name) => {
    await page.evaluate(async () => {
      await document.fonts.ready;
      await Promise.all(
        document
          .getAnimations()
          .filter((a) => a.effect.getTiming().iterations !== Infinity)
          .map((a) => a.finished.catch(() => {})),
      );
    });
    if (process.env.BROWSE_SHOTS) {
      await page.screenshot({ path: join(process.env.BROWSE_SHOTS, `link-center-${name}.png`) });
    }
    const overflows = await page.evaluate(() =>
      [
        ...document.querySelectorAll(
          '#modal-box,.mp-links,.lc-head,.lc-tools,.lc-list,.lc-row,.lc-batch,.lc-confirm,.lc-notice',
        ),
      ]
        .filter((el) => el.scrollWidth > el.clientWidth + 1)
        .map((el) => [el.className, el.clientWidth, el.scrollWidth]),
    );
    assert.deepEqual(overflows, [], `horizontal overflow on ${name}`);
    const smallFonts = await page.evaluate(() =>
      [...document.querySelectorAll('[data-link-center] *')]
        .filter((el) => {
          const style = getComputedStyle(el);
          return (
            style.display !== 'none' && el.textContent?.trim() && parseFloat(style.fontSize) < 12
          );
        })
        .map((el) => [el.className, getComputedStyle(el).fontSize]),
    );
    assert.deepEqual(smallFonts, [], `font size below 12px on ${name}`);
  };

  await page.reload({ waitUntil: 'networkidle2' });
  await show(`[data-file-id="${setup.assetsDir.id}"]`);

  // 1. Open LinkCenter and verify desktop layout, counts, and missing URL display.
  await openCenter();
  const pageIds = () =>
    page.$$eval('[data-link-item]', (els) => els.map((el) => el.dataset.linkItem));
  const firstPage = await pageIds();
  assert.equal(firstPage.length, 10);
  assert.equal(firstPage[0], setup.folderLink.id);
  await show(`[data-link-no-url="${setup.missingUrlLink.id}"]`);
  assert.equal(await page.$(`[data-link-copy="${setup.missingUrlLink.id}"]`), null);
  await show(`[data-link-revoke="${setup.missingUrlLink.id}"]`);
  await checkLayout('desktop');

  // 2. Pagination and cross-page selection persistence.
  await click('.mp-links [aria-label="下一页"]');
  await show('.mp-links [aria-label="第 2 页"][aria-current="page"]');
  const secondPage = await pageIds();
  assert.equal(secondPage.length, 3);
  assert(!secondPage.some((id) => firstPage.includes(id)));
  await click(`[data-link-select="${secondPage[0]}"]`);
  await click('.mp-links [aria-label="上一页"]');
  await show('.mp-links [aria-label="第 1 页"][aria-current="page"]');
  await page.waitForFunction(() =>
    document.querySelector('[data-link-batch-bar]')?.textContent.includes('已选 1 条'),
  );
  await page.click('[data-link-batch-bar] .lc-btn-plain');

  // 3. Status and kind filtering, copy valid folder & file links, and literal search.
  await click('[data-link-status="expired"]');
  await page.waitForFunction(() => document.querySelectorAll('[data-link-item]').length === 1);
  assert.equal((await pageIds())[0], setup.expiredLink.id);
  assert.equal(await page.$(`[data-link-copy="${setup.expiredLink.id}"]`), null);

  await click('[data-link-status="exhausted"]');
  await page.waitForFunction(() => document.querySelectorAll('[data-link-item]').length === 1);
  assert.equal((await pageIds())[0], setup.exhaustedLink.id);
  assert.equal(await page.$(`[data-link-copy="${setup.exhaustedLink.id}"]`), null);

  await click('[data-link-status="revoked"]');
  await page.waitForFunction(() => document.querySelectorAll('[data-link-item]').length === 1);
  assert.equal((await pageIds())[0], setup.trashedLink.id);
  assert.equal(await page.$(`[data-link-locate="${setup.trashedLink.node_id}"]`), null);

  await click('[data-link-status="active"]');
  await page.select('[data-link-kind]', 'folder');
  await page.waitForFunction(() => document.querySelectorAll('[data-link-item]').length === 1);
  assert.equal((await pageIds())[0], setup.folderLink.id);
  await click(`[data-link-copy="${setup.folderLink.id}"]`);
  await show(`[data-link-copy="${setup.folderLink.id}"][data-copied="true"]`);
  const copiedFolder = await page.evaluate(() => navigator.clipboard.readText());
  assert.equal(new URL(copiedFolder).pathname, new URL(setup.folderLink.url).pathname);

  await page.select('[data-link-kind]', 'all');
  await page.type('[data-link-search]', '报告_100%');
  await page.waitForFunction(() => document.querySelectorAll('[data-link-item]').length === 1);
  assert.equal((await pageIds())[0], setup.reportLink.id);
  await click(`[data-link-copy="${setup.reportLink.id}"]`);
  const copiedFile = await page.evaluate(() => navigator.clipboard.readText());
  assert.equal(new URL(copiedFile).pathname, new URL(setup.reportLink.url).pathname);

  // Empty search state and reset filters.
  await page.click('[data-link-search]', { clickCount: 3 });
  await page.keyboard.type('不存在的项目名');
  await show('.lc-empty');
  await click('[data-link-reset-filters]');
  await page.waitForFunction(() => document.querySelectorAll('[data-link-item]').length === 10);

  // 4. Locate item navigates to parent folder and selects target file.
  await click(`[data-link-locate="${setup.reportFile.id}"]`);
  await hide('[data-link-center]');
  await show(`[data-file-id="${setup.reportFile.id}"]`);

  // 5. Single revoke with confirmation.
  await openCenter();
  await click(`[data-link-revoke="${setup.singleRevokeLink.id}"]`);
  await show(`[data-link-confirm="${setup.singleRevokeLink.id}"]`);
  await click(`[data-link-confirm-ok="${setup.singleRevokeLink.id}"]`);
  await show(`[data-link-item="${setup.singleRevokeLink.id}"][data-status="revoked"]`);
  assert.ok(linkRow(setup.singleRevokeLink.id).revoked_at);

  // 6. Batch revoke with simulated partial failure + retry recovery.
  await click(`[data-link-select="${setup.batchOneLink.id}"]`);
  await click(`[data-link-select="${setup.batchTwoLink.id}"]`);
  await click('[data-link-batch-revoke]');
  await show('[data-link-batch-confirm]');

  await page.evaluate((failId) => {
    const orig = window.fetch.bind(window);
    window.fetch = async (input, init) => {
      const url =
        typeof input === 'string' ? input : input instanceof Request ? input.url : String(input);
      const method = (
        init?.method || (input instanceof Request ? input.method : 'GET')
      ).toUpperCase();
      if (method === 'DELETE' && url.includes(encodeURIComponent(failId))) {
        window.fetch = orig;
        return new Response(
          JSON.stringify({
            error: { code: 'INTERNAL_ERROR', message: '撤销服务暂不可用', retryable: true },
            request_id: 'req-fail-once',
          }),
          { status: 500, headers: { 'Content-Type': 'application/json' } },
        );
      }
      return orig(input, init);
    };
  }, setup.batchTwoLink.id);

  await click('[data-link-batch-confirm-ok]');
  await show('[data-link-revoke-errors]');
  await show('[data-link-retry-failed]');
  assert.ok(linkRow(setup.batchOneLink.id).revoked_at);
  assert.equal(linkRow(setup.batchTwoLink.id).revoked_at, null);
  await checkLayout('retry');

  await click('[data-link-retry-failed]');
  await hide('[data-link-revoke-errors]');
  await show(`[data-link-item="${setup.batchTwoLink.id}"][data-status="revoked"]`);
  assert.ok(linkRow(setup.batchTwoLink.id).revoked_at);

  // 7. Mobile narrow screen (375px) layout check with inline confirm open.
  await page.setViewport({ width: 375, height: 760 });
  await click(`[data-link-revoke="${setup.folderLink.id}"]`);
  await show(`[data-link-confirm="${setup.folderLink.id}"]`);
  await checkLayout('mobile');
  await click(`[data-link-confirm-cancel="${setup.folderLink.id}"]`);

  // 8. Disabled downloads: warning shown, copy hidden, revoke still works (including missing-URL link).
  db.prepare(
    "INSERT INTO system_settings(key,value_json,updated_at) VALUES('download_enabled','false','')",
  ).run();
  await page.setViewport({ width: 1280, height: 800 });
  await page.reload({ waitUntil: 'networkidle2' });
  await openCenter();
  await show('[data-link-disabled-notice]');
  assert.equal(await page.$(`[data-link-copy="${setup.folderLink.id}"]`), null);
  await click(`[data-link-revoke="${setup.missingUrlLink.id}"]`);
  await click(`[data-link-confirm-ok="${setup.missingUrlLink.id}"]`);
  await show(`[data-link-item="${setup.missingUrlLink.id}"][data-status="revoked"]`);
  assert.ok(linkRow(setup.missingUrlLink.id).revoked_at);
  db.prepare("DELETE FROM system_settings WHERE key='download_enabled'").run();

  // 9. English + light theme verification + list load error retry (handles React StrictMode double mount).
  db.prepare('UPDATE users SET preferences_json=?').run(
    JSON.stringify({ theme: 'light', locale: 'en-US' }),
  );
  await page.reload({ waitUntil: 'networkidle2' });

  await page.evaluate(() => {
    const orig = window.fetch.bind(window);
    window.__restoreListFetch = () => {
      window.fetch = orig;
    };
    window.fetch = async (input, init) => {
      const url =
        typeof input === 'string' ? input : input instanceof Request ? input.url : String(input);
      if (url.includes('/api/v1/direct-links')) {
        return new Response(
          JSON.stringify({
            error: { code: 'INTERNAL_ERROR', message: 'Temporary failure', retryable: true },
            request_id: 'req-list-fail',
          }),
          { status: 500, headers: { 'Content-Type': 'application/json' } },
        );
      }
      return orig(input, init);
    };
  });

  await click('#sidebar [data-nav="shares"]');
  await click('[data-open-links]');
  await show('[data-link-center]');
  await show('[data-link-list-retry]');
  await page.evaluate(() => window.__restoreListFetch?.());
  await click('[data-link-list-retry]');
  await show('[aria-label="Filter by type"]');
  await show('[data-link-item]');
  await checkLayout('en-light');

  assert.deepEqual(errors, []);
  console.log(
    'LinkCenter passed: filters, literal search, paging, copy, locate, missing URL, single & batch revoke with retry, disabled downloads, mobile and en-US light.',
  );
});
