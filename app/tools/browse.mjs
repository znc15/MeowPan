// Run from app/ with Vite on localhost:5183. The API and database are private to this run.
import assert from 'node:assert/strict';
import { checkCollections } from './collections.mjs';
import { checkDownload } from './archive.mjs';
import { spawn, execFileSync } from 'node:child_process';
import { once } from 'node:events';
import { mkdtempSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { DatabaseSync } from 'node:sqlite';
import { createServer } from 'node:net';
import { setTimeout as delay } from 'node:timers/promises';
import puppeteer from 'puppeteer-core';

const vite = 'http://localhost:5183';
const tmp = mkdtempSync(join(tmpdir(), 'meowpan-browse-'));
const dbFile = join(tmp, 'test.db');
const exe = join(tmp, process.platform === 'win32' ? 'browse.exe' : 'browse');
let server, browser, db;
try {
  execFileSync('go', ['build', '-o', exe, './cmd/meowpan'], { cwd: '../server', stdio: 'inherit' });
  const socket = createServer().listen(0, '127.0.0.1');
  await once(socket, 'listening');
  const addr = '127.0.0.1:' + socket.address().port;
  socket.close();
  await once(socket, 'close');
  server = spawn(exe, ['--role=api', '--web-mode=api-only', '--addr=' + addr], {
    cwd: '../server',
    env: {
      ...Object.fromEntries(
        Object.entries(process.env).filter(([key]) => !/^(MEOWPAN_|DATABASE_URL)/i.test(key)),
      ),
      MEOWPAN_DATA_DIR: tmp,
      MEOWPAN_DATABASE_URL: dbFile,
      MEOWPAN_BASE_URL: vite,
    },
    stdio: ['ignore', 'ignore', 'inherit'],
  });
  const api = 'http://localhost:' + addr.split(':')[1];
  for (let i = 0; i < 100; ++i) {
    if (server.exitCode !== null) throw Error('API exited before startup');
    if (
      await fetch(api + '/api/v1/bootstrap')
        .then((r) => r.ok)
        .catch(() => false)
    )
      break;
    await delay(100);
  }
  assert.equal(server.exitCode, null);
  db = new DatabaseSync(dbFile, { open: true });
  assert.equal(db.prepare('SELECT COUNT(*) AS n FROM users').get().n, 0);
  browser = await puppeteer.launch({
    executablePath:
      process.env.CHROME_PATH || 'C:/Program Files/Google/Chrome/Application/chrome.exe',
    headless: true,
  });
  const page = await browser.newPage();
  await page.setViewport({ width: 1440, height: 900 });
  const queries = [],
    errors = [];
  page.on('pageerror', (e) => errors.push(e.message));
  await page.setRequestInterception(true);
  page.on('request', (r) => {
    const u = new URL(r.url());
    if (u.pathname.startsWith('/api/')) {
      if (u.pathname === '/api/v1/browse' || u.pathname === '/api/v1/files') queries.push(u);
      return r.continue({ url: api + u.pathname + u.search });
    }
    return r.continue();
  });
  page.setDefaultTimeout(9000);
  await page.goto(vite, { waitUntil: 'networkidle2' });
  const registered = await page.evaluate(async () => {
    const { api } = await import('/src/lib/api.ts');
    await api.auth.register({
      email: 'browse@example.test',
      name: '目录测试',
      password: crypto.randomUUID() + 'Aa7',
    });
    const top = await api.files.createFolder({ parent_id: 'root', display_name: '项目归档' });
    const sub = await api.files.createFolder({ parent_id: top.id, display_name: '月报' });
    const other = await api.files.createFolder({ parent_id: sub.id, display_name: '待整理' });
    return { top: top.id, sub: sub.id, other: other.id };
  });
  const { top, sub, other } = registered;
  const uid = db.prepare('SELECT id FROM users').get().id;
  db.prepare(
    `WITH RECURSIVE seq(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM seq WHERE i<10000)
    INSERT INTO nodes(id,space_id,owner_id,parent_id,display_name,normalized_name,kind,file_type,policy_id,created_at,updated_at,tags_json)
    SELECT printf('report-%05d',i),'personal',?,?,printf('月报-%05d.md',i),printf('月报-%05d.md',i),
      'file','doc','pol-local',?,?,CASE WHEN i=9999 THEN '["决算"]' ELSE '[]' END FROM seq`,
  ).run(uid, sub, new Date().toISOString(), new Date().toISOString());
  const card = (id) => '[data-file-id="' + id + '"]';
  const click = async (selector, options) => {
    await page.waitForSelector(selector, { visible: true });
    await page.click(selector, options);
  };
  const count = (label) =>
    page.waitForFunction(
      (expected) => document.querySelector('#item-count-label')?.textContent === expected,
      {},
      label,
    );
  await page.reload({ waitUntil: 'networkidle2' });
  await count('共 1 项');
  assert.equal(queries.length, 1);
  assert.equal(queries[0].searchParams.get('parent_id'), 'root');
  await click(card(top), { clickCount: 2 });
  await click(card(sub), { clickCount: 2 });
  await count('1–50 / 10001');
  assert.equal((await page.$$('#main-content [data-file-id]')).length, 50);
  assert.equal(queries.length, 3);
  assert.equal(await page.$$eval('[data-crumb]', (els) => els.length), 2);
  await click('#sort-btn');
  await click('[data-sort="name"]');
  await page.waitForSelector(card('report-00001'));
  await click('#file-pager [aria-label="第 201 页"]');
  await count('10001–10001 / 10001');
  assert.equal(queries.at(-1).searchParams.get('page'), '201');
  assert(await page.$eval('#file-pager [aria-label="下一页"]', (btn) => btn.disabled));
  await click('#file-pager [aria-label="第 1 页"]');
  await count('1–50 / 10001');
  await click('#file-pager [aria-label="下一页"]');
  await count('51–100 / 10001');
  assert.equal((await page.$$('#main-content [data-file-id]')).length, 50);
  await page.keyboard.press('v');
  await page.mouse.move(0, 0);
  assert(
    await page.$eval('.mp-file-list [data-select-id]', (el) => {
      const style = getComputedStyle(el);
      return (
        style.opacity === '1' &&
        style.pointerEvents === 'auto' &&
        el.getBoundingClientRect().left ===
          document.querySelector('#select-all-cb').getBoundingClientRect().left
      );
    }),
  );
  await click('.mp-file-list [data-select-id]');
  assert(await page.$eval('#select-all-cb', (el) => el.indeterminate));
  await click('#select-all-cb');
  assert.equal(await page.$$eval('[data-select-id]:checked', (els) => els.length), 50);
  await click('[aria-label="上一页"]');
  await count('1–50 / 10001');
  assert.equal(await page.$$eval('[data-select-id]:checked', (els) => els.length), 0);
  if (process.env.BROWSE_SHOTS)
    await page.screenshot({ path: join(process.env.BROWSE_SHOTS, 'browse-list.png') });
  await click('[data-tag-filter="决算"]');
  await count('共 1 项');
  await click('[data-locate-id="report-09999"]');
  await count('9951–10000 / 10001');
  await page.waitForSelector(card('report-09999') + '.selected:focus');
  const before = queries.length;
  await click('[data-action="star"][data-id="report-09999"]');
  await page.waitForSelector('[aria-label="取消星标 月报-09999.md"]');
  assert.equal(queries.length, before + 1);
  assert(queries.at(-1).searchParams.get('cursor'));
  await click('[data-tag-filter="★ 星标"]');
  await count('共 1 项');
  await click('[data-crumb="root"]');
  await page.waitForSelector(card(top));
  await page.keyboard.down('Control');
  await page.keyboard.press('k');
  await page.keyboard.up('Control');
  await page.waitForSelector('#cmd-input');
  await page.type('#cmd-input', '09999');
  await page.waitForSelector('[data-cmd-idx]');
  await page.keyboard.press('Enter');
  await count('9951–10000 / 10001');
  await page.waitForSelector(card('report-09999') + '.selected:focus');
  await page.type('#search-input', '决算');
  await count('共 1 项');
  await click('[data-file-scope="folder"]');
  await page.waitForFunction(
    () =>
      document.querySelector('[data-file-scope="folder"]')?.getAttribute('aria-pressed') === 'true',
  );
  await count('共 1 项');
  assert.equal(queries.at(-1).searchParams.get('parent_id'), sub);
  await click('[data-category-nav="docs"]');
  await page.waitForSelector('[data-doc-filter="code"]');
  await click('[data-doc-filter="code"]');
  await click('#reset-filter-btn');
  await count('1–50 / 10000');
  await click('[data-nav="files"]');
  await count('1–50 / 10001');
  await page.waitForSelector(card(other));
  await page.evaluate(
    (source, dest) => {
      const dataTransfer = new DataTransfer();
      for (const [id, type] of [
        [source, 'dragstart'],
        [dest, 'dragenter'],
        [dest, 'dragover'],
        [dest, 'drop'],
      ]) {
        document
          .querySelector('[data-file-id="' + id + '"]')
          .dispatchEvent(new DragEvent(type, { dataTransfer, bubbles: true, cancelable: true }));
      }
    },
    'report-00001',
    other,
  );
  await count('1–50 / 10000');
  assert.equal(
    db.prepare("SELECT parent_id FROM nodes WHERE id='report-00001'").get().parent_id,
    other,
  );
  await page.focus(card('report-00002'));
  await page.keyboard.press('Space');
  await click('#batch-move-btn');
  await click('.move-opt[title="项目归档"]');
  await click('.move-opt[title="月报"]');
  await click('.move-opt[title="待整理"]');
  await page.waitForSelector('fieldset [aria-current="location"][title="待整理"]');
  await click('#confirm-move-btn');
  await count('1–50 / 9999');
  assert.equal(
    db.prepare("SELECT parent_id FROM nodes WHERE id='report-00002'").get().parent_id,
    other,
  );
  await page.setViewport({ width: 390, height: 844 });
  await click('#mobile-view-toggle-btn');
  await page.waitForSelector('.md-files-grid [data-file-id]');
  await page.waitForFunction(() =>
    document
      .getAnimations()
      .every((a) => a.effect.getTiming().iterations === Infinity || a.playState !== 'running'),
  );
  await count('1–50 / 9999');
  if (process.env.BROWSE_SHOTS)
    await page.screenshot({ path: join(process.env.BROWSE_SHOTS, 'browse-mobile.png') });
  assert.equal(await page.evaluate(() => document.body.scrollWidth <= innerWidth), true);
  assert(
    queries.every(
      (q) => q.pathname === '/api/v1/browse' && Number(q.searchParams.get('limit')) <= 50,
    ),
  );
  await click('#file-pager [aria-label="第 200 页"]');
  await count('9951–9999 / 9999');
  await click('#file-pager [aria-label="第 1 页"]');
  await count('1–50 / 9999');
  // A category is an account collection, not a move. Find an item outside the first page.
  await click('button[aria-label="分类"]');
  await click('#modal-box button[aria-label="新建分类"]');
  await page.type('#category-name', '交付材料');
  await click('#modal-box button[type="submit"]');
  await count('共 0 项');
  await page.setViewport({ width: 1440, height: 900 });
  await click('#add-category-items');
  await page.type('#modal-box input[type="search"]', '09999');
  await page.waitForFunction(() =>
    document.querySelector('#modal-box')?.innerText.includes('月报-09999.md'),
  );
  await click('#modal-box input[type="checkbox"]');
  await click('#modal-box .mp-button');
  await count('共 1 项');
  await page.waitForSelector(card('report-09999'));
  await page.reload({ waitUntil: 'networkidle2' });
  await click('#sidebar [data-category-id][title="交付材料"]');
  await page.waitForSelector(card('report-09999'));
  // Undo should restore category membership without fetching the entire trash
  // or share list while the file view remains open.
  const collections = [];
  page.on('request', (r) => {
    const path = new URL(r.url()).pathname;
    if (r.method() === 'GET' && ['/api/v1/trash', '/api/v1/shares'].includes(path))
      collections.push(path);
  });
  await click(card('report-09999') + ' [data-action="more"]');
  await click('#context-menu ::-p-text(移至回收站)');
  await count('共 0 项');
  await page.waitForFunction(() => document.querySelector('#badge-trash')?.textContent === '1');
  await click('#toast-container button');
  await count('共 1 项');
  await page.waitForFunction(() => document.querySelector('#badge-trash')?.textContent === '0');
  assert.deepEqual(collections, []);
  await page.focus(card('report-09999'));
  await page.keyboard.press('Space');
  await click('#batch-category-btn');
  await click('#modal-box [data-remove-category]');
  await count('共 0 项');
  assert.equal(
    db.prepare("SELECT parent_id FROM nodes WHERE id='report-09999'").get().parent_id,
    sub,
  );
  await checkCollections({ page, db, uid, click, count });
  await checkDownload({ page, click });
  assert.deepEqual(errors, []);
  console.log(
    'Passed: 10,000 files, current-page refresh, selection, locate, filters, palette, move, trash undo and mobile layout.',
  );
} finally {
  await browser?.close();
  db?.close();
  if (server && server.exitCode === null) {
    server.kill();
    await once(server, 'exit');
  }
  rmSync(tmp, { recursive: true, force: true, maxRetries: 3 });
}
