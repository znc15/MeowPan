// From app/ with Vite on localhost:5183. Use a fresh drive and two isolated browser sessions.
import assert from 'node:assert/strict';
import { join } from 'node:path';
import { withTestDrive } from './drive-browser.mjs';

await withTestDrive(async ({ page, browser, db, apiOrigin, vite, errors }) => {
  const see = (p, sel) => p.waitForSelector(sel, { visible: true });
  const click = async (p, sel) => {
    await see(p, sel);
    await p.click(sel);
  };
  const shot = async (p, name) => {
    const clipped = await p.evaluate(async () => {
      await Promise.all(
        document
          .getAnimations()
          .filter((a) => a.effect.getTiming().iterations !== Infinity)
          .map((a) => a.finished.catch(() => {})),
      );
      return [
        ...document.querySelectorAll(
          'body,#share-drop,#submission-inbox,.submission-row,#share-page-body,.mp-share-dialog',
        ),
      ]
        .filter((el) => el.scrollWidth > el.clientWidth + 2)
        .map((el) => el.id || el.className);
    });
    assert.deepEqual(clipped, []);
    if (process.env.BROWSE_SHOTS)
      await p.screenshot({ path: join(process.env.BROWSE_SHOTS, 'request-' + name + '.png') });
  };
  const register = async (email) => {
    const { api } = await import('/src/lib/api.ts');
    await api.auth.register({
      name: email.startsWith('owner') ? '林清' : '陆晨',
      email,
      password: crypto.randomUUID() + 'Aa1',
    });
  };
  await page.evaluate(register, 'owner@example.test');
  const target = await page.evaluate(async () => {
    const { api } = await import('/src/lib/api.ts');
    const folder = await api.files.createFolder({ parent_id: 'root', display_name: '活动照片' });
    await api.files.createMarkdown({ parent_id: folder.id, name: '内部安排', content: 'private' });
    return folder.id;
  });
  await page.reload({ waitUntil: 'networkidle2' });
  await see(page, '[data-file-id="' + target + '"]');
  if (!(await page.$('#select-all-cb'))) await page.keyboard.press('v');
  await click(page, '[data-select-id="' + target + '"]');
  await click(page, '[popovertarget="mp-batch-more"]');
  await click(page, '#batch-share-btn');
  await click(page, '#share-mode-upload-only');
  assert(!(await page.$('#share-allow-preview,#share-allow-download,#share-collection-add')));
  if (!(await page.$eval('#share-use-pwd', (e) => e.checked))) await click(page, '#share-use-pwd');
  await shot(page, 'create');
  await click(page, '#share-submit');
  await see(page, '#share-result-url');
  const path = await page.$eval(
    '#share-result-url',
    (el) => new URL(el.value, location.origin).pathname,
  );
  const code = await page.$eval('#share-result-code', (el) => el.value);
  const share = db
    .prepare('SELECT id,allow_preview,allow_download,public_read FROM shares WHERE upload_only=1')
    .get();
  assert.equal(share.allow_download + share.allow_preview + share.public_read, 0);
  const link = '[data-share-submissions="' + share.id + '"]';
  await click(page, link);
  await see(page, '#submission-clear-share');
  const context = await browser.createBrowserContext();
  const sender = await context.newPage();
  sender.setDefaultTimeout(11500);
  sender.on('pageerror', (e) => errors.push(e.message));
  await sender.setViewport({ width: 390, height: 844, isMobile: true, hasTouch: true });
  await sender.setRequestInterception(true);
  const keys = [];
  sender.on('request', (r) => {
    const url = new URL(r.url());
    if (url.pathname.endsWith('/content')) keys.push(r.headers()['idempotency-key']);
    return url.pathname.startsWith('/api/')
      ? r.continue({ url: apiOrigin + url.pathname + url.search })
      : r.continue();
  });
  async function open() {
    await sender.goto(vite + path, { waitUntil: 'networkidle2' });
    if (await sender.$('#unlock-code-input')) {
      await sender.type('#unlock-code-input', code);
      await sender.keyboard.press('Enter');
    }
    await see(sender, '#share-drop');
    assert(!(await sender.$('#share-items,#share-archive-btn,#share-save-btn')));
    assert(!(await sender.evaluate(() => document.body.innerText.includes('内部安排'))));
  }
  const pick = async (items) =>
    sender.evaluate((files) => {
      const data = new DataTransfer();
      for (const [name, body] of files)
        data.items.add(new File([body], name, { type: 'text/plain', lastModified: 1000 }));
      const el = document.querySelector('#share-drop-input');
      el.files = data.files;
      el.dispatchEvent(new Event('change', { bubbles: true }));
    }, items);
  const pending = () => db.prepare('SELECT count(*) n FROM share_submissions').get().n;
  await open();
  assert(!(await sender.$('#share-drop-sender')));
  await shot(sender, 'ready');
  // Drop the first success response after the real API has stored the complete file.
  await sender.evaluate(() => {
    const fetch = window.fetch.bind(window);
    window.fetch = async (...args) => {
      const r = await fetch(...args);
      if (r.ok && String(args[0]).includes('/content?')) {
        window.fetch = fetch;
        await r.arrayBuffer();
        throw new TypeError('Network interruption');
      }
      return r;
    };
  });
  await pick([
    ['清单.txt', 'aaa'],
    ['清单.txt', 'bbb'],
  ]);
  await click(sender, '#share-drop-submit');
  await see(sender, '#share-drop-retry');
  await click(sender, '#share-drop-retry');
  await sender.waitForFunction(
    () => document.querySelectorAll('#share-drop-queue [data-status="submitted"]').length === 2,
  );
  assert.equal(pending(), 2);
  assert(keys.every(Boolean));
  assert.equal(keys.length, 3);
  assert.equal(keys[0], keys[2]);
  assert.notEqual(keys[0], keys[1]);
  await shot(sender, 'submitted');
  await sender.goto(vite, { waitUntil: 'networkidle2' });
  await sender.evaluate(register, 'sender@example.test');
  await open();
  await see(sender, '#share-drop-sender');
  assert((await sender.$eval('#share-drop-sender', (el) => el.textContent)).includes('陆晨'));
  await shot(sender, 'member');
  await pick(Array.from({ length: 10 }, (_, i) => ['活动-' + i + '.txt', 'note-' + i]));
  await click(sender, '#share-drop-submit');
  await sender.waitForFunction(
    () => document.querySelectorAll('#share-drop-queue [data-status="submitted"]').length === 10,
  );
  assert.equal(pending(), 12);
  assert.equal(db.prepare('SELECT count(*) n FROM nodes WHERE parent_id=?').get(target).n, 1);
  assert.equal(
    db.prepare("SELECT count(*) n FROM notify_events WHERE event_type='share.submitted'").get().n,
    1,
  );
  await context.close();
  console.log(
    'Password-gated drop: same-name files, lost response retry, signed-in uploads and one inbox notification passed.',
  );
  await page.reload({ waitUntil: 'networkidle2' });
  await click(page, '[aria-haspopup="dialog"][aria-label^="通知"]');
  await click(page, '[data-submission-alert="' + share.id + '"]');
  const rows = (n) =>
    page.waitForFunction(
      (x) => document.querySelectorAll('[data-submission-id]').length === x,
      {},
      n,
    );
  await rows(10);
  await see(page, '#submission-clear-share');
  assert.equal(
    await page.$$eval(
      '[data-submission-submitter]',
      (els) => els.filter((el) => el.textContent.includes('陆晨')).length,
    ),
    10,
  );
  await shot(page, 'inbox');
  await click(page, '#submission-inbox [aria-label="第 2 页"]');
  await rows(2);
  assert(!(await page.$('[data-submission-submitter]')));
  const search = '#submission-inbox [role="searchbox"]';
  await page.type(search, '清单');
  await page.waitForFunction(
    () =>
      !document.querySelector('#submission-inbox [aria-label="第 2 页"]') &&
      document.querySelectorAll('[data-submission-id]').length === 2,
  );
  await click(page, '#submission-select-all');
  await click(page, '#submission-accept-selected');
  await rows(0);
  await page.waitForFunction(() => !document.querySelector('#submission-select-all'));
  assert.equal(pending(), 10);
  const accepted = db
    .prepare("SELECT id,display_name FROM nodes WHERE parent_id=? AND display_name LIKE '清单%'")
    .all(target);
  assert.equal(accepted.length, 2);
  assert.notEqual(accepted[0].display_name, accepted[1].display_name);
  const texts = await page.evaluate(
    (ids) =>
      Promise.all(
        ids.map(async (id) =>
          (await fetch('/api/v1/files/' + id + '/download', { credentials: 'include' })).text(),
        ),
      ),
    accepted.map((item) => item.id),
  );
  assert.deepEqual(texts.sort(), ['aaa', 'bbb']);
  await click(page, '#submission-inbox [aria-label="清除搜索"]');
  await rows(10);
  await page.setViewport({ width: 360, height: 800 });
  await shot(page, 'compact');
  await click(page, '#submission-select-all');
  await click(page, '#submission-reject-selected');
  await see(page, '#submission-confirm-reject');
  assert.equal(pending(), 10);
  await click(page, '#submission-confirm-reject');
  await page.waitForSelector('#submission-confirm-reject', { hidden: true });
  await rows(0);
  assert.equal(pending(), 0);
  const usage = db
    .prepare('SELECT quota_used_bytes used,quota_reserved_bytes reserved FROM users ORDER BY email')
    .all();
  assert.equal(usage[0].used, 13);
  assert.equal(usage[1].used + usage[1].reserved + usage[0].reserved, 0);
  await page.setViewport({ width: 1440, height: 900 });
  await page.goto(vite + '/admin/shares', { waitUntil: 'networkidle2' });
  const request = '[data-admin-request="' + share.id + '"]';
  await see(page, request);
  assert((await page.$eval(request, (el) => el.innerText)).includes('收集文件'));
  assert(!(await page.$eval(request, (el) => el.innerText)).includes('权限与定价'));
  await click(page, request + ' button.adm-link');
  await see(page, '[name="expires_at"]');
  assert(!(await page.$('[name="allow_preview"],[name="allow_download"]')));
  await shot(page, 'admin');
  assert.deepEqual(errors, []);
  console.log(
    'Scoped inbox, pagination, search, batch accept, independent contents, confirmed reject and exact owner charges passed.',
  );
});
