// Run from app/ with Vite on localhost:5183. Owner and guest have separate browser contexts.
import assert from 'node:assert/strict';
import { existsSync, readFileSync } from 'node:fs';
import { join } from 'node:path';
import { setTimeout as delay } from 'node:timers/promises';
import { withTestDrive } from './drive-browser.mjs';

await withTestDrive(async ({ page, browser, db, vite, tmp, apiOrigin, errors }) => {
  const data = await page.evaluate(async () => {
    const { api } = await import('/src/lib/api.ts');
    await api.auth.register({
      email: 'editor@example.test',
      name: '沈知夏',
      password: crypto.randomUUID() + 'Aa7',
    });
    const folder = async (display_name, parent_id = 'root') =>
      (await api.files.createFolder({ parent_id, display_name })).id;
    const doc = async (name, parent_id = 'root') =>
      (await api.files.createMarkdown({ parent_id, name, content: 'notes ' + name })).id;
    const trip = await folder('采风手记');
    const privateDir = await folder('个人资料');
    const first = await doc('同行指南'),
      second = await doc('同行指南', privateDir),
      later = await doc('更新安排', privateDir);
    const notes = [];
    for (let i = 1; i <= 12; i++) notes.push(await doc('路线-' + String(i).padStart(2, '0'), trip));
    return { trip, privateDir, first, second, later, notes };
  });
  const { trip, privateDir, first, second, later, notes } = data;
  const see = (p, sel) => p.waitForSelector(sel, { visible: true });
  const click = async (p, sel) => {
    await see(p, sel);
    await p.click(sel);
  };
  const hide = (p, sel) => p.waitForSelector(sel, { hidden: true });
  const shot = async (p, name) => {
    await p.evaluate(() =>
      Promise.all(
        document
          .getAnimations()
          .filter((a) => a.effect.getTiming().iterations !== Infinity)
          .map((a) => a.finished.catch(() => {})),
      ),
    );
    const over = await p.evaluate(() =>
      [
        ...document.querySelectorAll(
          'body,#modal-box,#share-page-overlay,#share-page-body,.mp-share-dialog,#share-items',
        ),
      ]
        .filter((e) => e.scrollWidth > e.clientWidth + 2)
        .map((e) => [e.id, e.scrollWidth, e.clientWidth]),
    );
    assert.deepEqual(over, []);
    if (process.env.BROWSE_SHOTS)
      await p.screenshot({ path: join(process.env.BROWSE_SHOTS, 'share-' + name + '.png') });
  };
  const sel = (name, id) => '[data-' + name + '="' + id + '"]';
  const picker = '#share-collection-picker';
  const item = (id) => sel('share-item', id);
  await page.reload({ waitUntil: 'networkidle2' });
  await see(page, sel('file-id', first));
  if (!(await page.$('#select-all-cb'))) await page.keyboard.press('v');
  await click(page, sel('select-id', trip));
  await click(page, sel('select-id', first));
  await click(page, '[popovertarget="mp-batch-more"]');
  await click(page, '#batch-share-btn');
  await see(page, '#share-collection-name');
  await page.type('#share-collection-name', '八月的川西');
  assert(await page.$eval('#share-use-pwd', (e) => e.checked));
  await click(page, '#share-collection-add');
  await click(page, sel('collection-open', privateDir));
  await click(page, sel('collection-pick', second));
  await shot(page, 'picker');
  await click(page, '#share-collection-apply');
  await see(page, sel('collection-remove', second));
  await shot(page, 'create');
  await click(page, '#share-submit');
  await see(page, '#share-result-url');
  const href = await page.$eval('#share-result-url', (el) => el.value);
  const code = await page.$eval('#share-result-code', (el) => el.value);
  const token = new URL(href).pathname.split('/').pop();
  const shareId = db.prepare('SELECT id FROM shares WHERE collection_name=?').get('八月的川西').id;
  const members = () =>
    db
      .prepare('SELECT node_id FROM share_items WHERE share_id=? ORDER BY position')
      .all(shareId)
      .map((r) => r.node_id);
  assert.deepEqual(members().sort(), [trip, first, second].sort());
  await click(page, '#modal-box button[data-close-modal]');
  await click(page, '#sidebar [data-nav="shares"]');
  await see(page, sel('share-actions', shareId));
  await shot(page, 'owner');
  const context = await browser.createBrowserContext();
  const guest = await context.newPage();
  guest.on('pageerror', (e) => errors.push(e.message));
  guest.setDefaultTimeout(9000);
  await guest.setViewport({ width: 1280, height: 850 });
  await guest.setRequestInterception(true);
  const pages = [];
  guest.on('request', (r) => {
    const u = new URL(r.url());
    if (u.pathname.endsWith('/children')) pages.push(u.searchParams);
    if (u.pathname.startsWith('/api/'))
      return r.continue({ url: apiOrigin + u.pathname + u.search });
    return r.continue();
  });
  const cdp = await guest.createCDPSession();
  await cdp.send('Page.setDownloadBehavior', { behavior: 'allow', downloadPath: tmp });
  const downloaded = async (name) => {
    const file = join(tmp, name);
    for (let i = 0; i < 70 && !existsSync(file); i++) await delay(100);
    assert(existsSync(file), 'missing download ' + name);
    return readFileSync(file);
  };
  await guest.goto(vite + '/s/' + token, { waitUntil: 'networkidle2' });
  const unlock = async () => {
    await see(guest, '#unlock-code-input');
    assert(!(await guest.$('#share-items, #share-archive-btn')));
    await guest.type('#unlock-code-input', code);
    await guest.keyboard.press('Enter');
    await see(guest, item(trip));
  };
  await unlock();
  await shot(guest, 'visitor');
  assert.equal((await guest.$$('[data-share-item]')).length, 3);
  assert(!(await guest.$eval('#share-items', (e) => e.innerText.includes('个人资料'))));
  await click(guest, '#share-archive-btn');
  const zip = await downloaded('八月的川西.zip');
  assert.equal(zip.readUInt16LE(0), 0x4b50);
  for (const name of ['同行指南.md', '同行指南 (2).md', '采风手记/路线-12.md'])
    assert(zip.includes(Buffer.from(name)), name);
  assert(!zip.includes(Buffer.from('更新安排.md')));
  assert(await guest.$eval(item(second), (e) => e.textContent.includes('同行指南 (2).md')));
  await click(guest, sel('share-download', first));
  assert.equal((await downloaded('同行指南.md')).toString(), 'notes 同行指南');
  console.log(
    'Created protected collection; isolated visitor downloaded a ZIP and an individual file.',
  );
  await click(guest, item(trip) + ' button');
  await see(guest, item(notes[0]));
  assert.equal((await guest.$$('[data-share-item]')).length, 10);
  await click(guest, '#share-page-body [aria-label="第 2 页"]');
  await see(guest, item(notes.at(-1)));
  assert.equal((await guest.$$('[data-share-item]')).length, 2);
  assert.equal(pages.at(-1).get('page'), '2');
  await guest.type('#share-filter', '路线-06');
  await see(guest, item(notes[5]));
  assert.equal(pages.at(-1).get('page'), '1');
  assert.equal(pages.at(-1).get('q'), '路线-06');
  const preview = guest.waitForResponse((r) => new URL(r.url()).pathname.endsWith('/preview'));
  await click(guest, item(notes[5]) + ' button');
  const previewResponse = await preview;
  assert.equal(previewResponse.status(), 206);
  await see(guest, '[data-share-text]');
  assert.equal(await guest.$eval('[data-share-text]', (n) => n.textContent), 'notes 路线-06');
  await shot(guest, 'preview');
  await click(guest, '#share-preview-back');
  await click(guest, '#share-root-btn');
  await see(guest, item(second));
  await guest.setViewport({ width: 390, height: 844, isMobile: true, hasTouch: true });
  await see(guest, item(second));
  await shot(guest, 'mobile');
  await click(page, sel('share-actions', shareId));
  await click(page, '#context-menu ::-p-text(管理内容)');
  await see(page, sel('collection-remove', first));
  assert(await page.$eval('#share-collection-items', (e) => e.innerText.includes('个人资料')));
  await click(page, sel('collection-remove', first));
  await click(page, '#share-collection-add');
  await page.type(picker + ' [role="searchbox"]', '更新安排');
  await click(page, sel('collection-pick', later));
  await click(page, '#share-collection-apply');
  await click(page, '#share-allow-download');
  await shot(page, 'edit');
  await click(page, '#share-submit');
  await hide(page, '#share-submit');
  assert.deepEqual(members().sort(), [trip, later, second].sort());
  const status = async (action) =>
    guest.evaluate(
      async ({ token, action }) =>
        (
          await fetch('/api/v1/public/shares/' + token + action, {
            credentials: 'include',
            cache: 'no-store',
          })
        ).status,
      { token, action },
    );
  assert.equal(await status('/children'), 403);
  await guest.reload({ waitUntil: 'networkidle2' });
  await unlock();
  await see(guest, item(later));
  assert(!(await guest.$('[data-share-download], #share-archive-btn')));
  assert.equal(await status('/archive'), 403);
  assert.equal(await status('/preview?node_id=' + first), 403);
  assert.equal(await status('/children'), 200);
  assert.equal(await status('/preview?node_id=' + later), 200);
  assert.equal(db.prepare('SELECT downloads FROM shares WHERE id=?').get(shareId).downloads, 2);
  await click(guest, '#share-page-overlay [data-set-locale="en-US"]');
  await click(guest, '#share-page-body ::-p-text(Report)');
  await see(guest, 'dialog[open] textarea[name="description"]');
  await guest.type('dialog[open] textarea[name="description"]', 'Duplicate listing');
  await shot(guest, 'report');
  await click(guest, 'dialog[open] form button.mp-button');
  const link = 'dialog[open] a[href^="/reports/"]';
  await see(guest, link);
  const receipt = await guest.$eval(link, (el) => el.getAttribute('href'));
  await click(guest, 'dialog[open] button[aria-label="Close"]');
  await click(page, sel('share-actions', shareId));
  await click(page, '#context-menu ::-p-text(撤销分享)');
  await click(page, '#modal-box ::-p-text(确认撤销)');
  await hide(page, sel('share-actions', shareId));
  assert.equal(await status('/children'), 404);
  assert.equal(await status('/preview?node_id=' + later), 404);
  assert.equal(await status('/archive'), 404);
  assert.equal(db.prepare('SELECT COUNT(*) AS n FROM nodes WHERE deleted_at IS NULL').get().n, 17);
  await guest.goto(vite + receipt, { waitUntil: 'networkidle2' });
  const state = 'main strong[role=status]';
  await see(guest, state);
  assert.equal(await guest.$eval(state, (n) => n.textContent), 'Pending');
  await shot(guest, 'report-status');
  await context.close();
  assert.deepEqual(errors, []);
  console.log(
    'Nested paging, search, preview, same-link edits, password renewal and revocation passed.',
  );
});
