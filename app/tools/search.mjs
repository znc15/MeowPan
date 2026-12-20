// Run from app/ with Vite on localhost:5183. Each run gets a new SQLite database.
import assert from 'node:assert/strict';
import { join } from 'node:path';
import { withTestDrive } from './drive-browser.mjs';

await withTestDrive(async ({ page, db, queries, errors }) => {
  const seen = (selector) => page.waitForSelector(selector, { visible: true });
  const click = async (selector, opts) => {
    await seen(selector);
    await page.click(selector, opts);
  };
  const shot = async (name) => {
    await page.evaluate(() =>
      Promise.all(
        document
          .getAnimations()
          .filter((a) => a.effect.getTiming().iterations !== Infinity)
          .map((a) => a.finished.catch(() => {})),
      ),
    );
    const clipped = await page.evaluate(() =>
      [...document.querySelectorAll('body,#search-filter-menu,#adv-fields,.saved-searches')]
        .filter((el) => el.scrollWidth > el.clientWidth + 2)
        .map((el) => el.id || el.tagName),
    );
    assert.deepEqual(clipped, []);
    if (process.env.BROWSE_SHOTS)
      await page.screenshot({ path: join(process.env.BROWSE_SHOTS, 'search-' + name + '.png') });
  };
  const count = (label) =>
    page.waitForFunction(
      (value) => document.querySelector('#item-count-label')?.textContent === value,
      {},
      label,
    );
  const last = () => queries.at(-1).searchParams;
  const panel = async () => {
    await click('#search-filter-btn');
    await seen('#adv-from');
    await page.evaluate(() =>
      Promise.all(
        document
          .querySelector('#search-filter-menu')
          .getAnimations()
          .map((a) => a.finished.catch(() => {})),
      ),
    );
  };
  const typeDate = (selector, day) =>
    page.$eval(
      selector,
      (el, v) => {
        Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set.call(el, v);
        el.dispatchEvent(new Event('input', { bubbles: true }));
        el.dispatchEvent(new Event('change', { bubbles: true }));
      },
      day,
    );
  await page.emulateTimezone('Asia/Shanghai');
  const { top, child } = await page.evaluate(async () => {
    const { api } = await import('/src/lib/api.ts');
    await api.auth.register({
      email: 'search@example.test',
      name: '早春',
      password: crypto.randomUUID() + 'Aa9',
    });
    const folder = async (parent_id, display_name) =>
      (await api.files.createFolder({ parent_id, display_name })).id;
    const top = await folder('root', '华东项目');
    return { top, child: await folder(top, '四月归档') };
  });
  const owner = db.prepare('SELECT id FROM users').get().id;
  const add =
    db.prepare(`INSERT INTO nodes(id,space_id,owner_id,parent_id,display_name,normalized_name,kind,file_type,policy_id,created_at,updated_at,tags_json)
    VALUES(?,'personal',?,?,?,?,'file','archive','pol-local',?,?,?)`);
  const start = '2026-04-01T16:00:00Z';
  const insert = (i, parent = child, stamp = start, suffix = '.ZIP') => {
    const name = '合同-' + String(i).padStart(3, '0') + suffix;
    add.run('item-' + i, owner, parent, name, name, start, stamp, i === 1 ? '["全部"]' : '[]');
  };
  for (let i = 1; i <= 55; i++) insert(i);
  insert(56, child, '2026-04-02T16:00:00Z');
  insert(57, child, '2026-04-01T15:59:59.999Z');
  insert(58, child, start, '.zip.old');
  insert(59, 'root');
  await page.reload({ waitUntil: 'networkidle2' });
  await click('[data-file-id="' + top + '"]', { clickCount: 2 });
  await seen('[data-file-id="' + child + '"]');
  await panel();
  await typeDate('#adv-from', '2026-04-02');
  await typeDate('#adv-to', '2026-04-01');
  await page.type('#adv-extension', '.ZiP');
  await click('#apply-adv-filter-btn');
  await seen('#adv-error');
  assert(!last().has('extension'));
  await typeDate('#adv-to', '2026-04-02');
  await shot('desktop');
  await click('#apply-adv-filter-btn');
  await count('1–50 / 56');
  assert.equal(last().get('updated_from'), '2026-04-01T16:00:00.000Z');
  assert.equal(last().get('updated_before'), '2026-04-02T16:00:00.000Z');
  assert.equal(last().get('extension'), 'zip');
  await click('[data-file-scope="folder"]');
  await page.waitForFunction(
    () =>
      !document.querySelector('#main-content [data-file-id]') &&
      !!document.querySelector('[data-file-scope="folder"][aria-pressed="true"]'),
  );
  await seen('#reset-filter-btn');
  assert.equal(last().get('scope'), 'folder');
  await click('[data-file-scope="tree"]');
  await count('1–50 / 55');
  await click('#file-pager [aria-label="下一页"]');
  await count('51–55 / 55');
  assert.equal(last().get('parent_id'), top);
  assert.equal(last().get('scope'), 'tree');
  await panel();
  await click('#save-current-search');
  await seen('#saved-search-name');
  await page.type('#saved-search-name', '华东合同');
  await click('#saved-search-submit');
  const act = (op) => '[data-search-action="' + op + '"]';
  await seen(act('apply'));
  const saved = JSON.parse(
    db.prepare('SELECT filters_json FROM saved_searches').get().filters_json,
  );
  assert.deepEqual(Object.keys(saved).sort(), [
    'extension',
    'parent_id',
    'scope',
    'updated_before',
    'updated_from',
  ]);
  await shot('saved');
  console.log('Date bounds, extension, all/folder/tree, pagination and saved filters passed.');
  insert(60);
  await page.setViewport({ width: 390, height: 844, isMobile: true, hasTouch: true });
  await page.emulateTimezone('America/Los_Angeles');
  await page.reload({ waitUntil: 'networkidle2' });
  await seen('[data-file-id="' + top + '"]');
  await panel();
  await click('#saved-searches-toggle');
  await seen(act('apply'));
  await shot('mobile');
  await click(act('apply'));
  await count('1–50 / 56');
  for (const [key, value] of Object.entries(saved)) assert.equal(last().get(key), value, key);
  assert(!last().has('page'));
  await shot('results');
  const fits = () =>
    page.$eval('[data-clear-filter="modified"]', (el) => {
      const parent = el.closest('#active-file-filters').getBoundingClientRect();
      const text = el.querySelector('span');
      return (
        text.scrollWidth <= text.clientWidth + 1 &&
        el.getBoundingClientRect().right <= parent.right + 1 &&
        el.innerText.includes('09:00')
      );
    });
  assert(await fits());
  await page.setViewport({ width: 360, height: 780, isMobile: true, hasTouch: true });
  await click('[data-set-locale="en-US"]');
  await seen('[data-set-locale="zh-CN"]');
  await click('#mobile-theme-toggle-btn');
  await page.waitForFunction(() => !document.documentElement.classList.contains('dark'));
  await shot('compact');
  assert(await fits());
  assert(await page.$eval('#breadcrumb-bar', (bar) => bar.scrollWidth <= bar.clientWidth + 1));
  await click('[data-set-locale="zh-CN"]');
  await seen('[data-set-locale="en-US"]');
  await panel();
  await click('#saved-searches-toggle');
  await click(act('rename'));
  await seen('#saved-search-name');
  await page.focus('#saved-search-name');
  await page.keyboard.down('Control');
  await page.keyboard.press('a');
  await page.keyboard.up('Control');
  await page.type('#saved-search-name', '周报');
  await click('#saved-search-submit');
  await seen(act('apply'));
  assert.equal(db.prepare('SELECT name FROM saved_searches').get().name, '周报');
  await click(act('delete'));
  await click('#saved-search-submit');
  await page.waitForSelector('#saved-search-submit', { hidden: true });
  await page.waitForSelector(act('apply'), { hidden: true });
  assert.equal(db.prepare('SELECT count(*) n FROM saved_searches').get().n, 0);
  await click('#reset-adv-filter-btn');
  await seen('[data-file-id="' + child + '"]');
  assert.equal(last().get('parent_id'), top);
  assert.equal(last().get('scope'), 'folder');
  assert(!last().has('extension'));
  await page.tap('[data-file-id="' + child + '"]');
  await count('1–50 / 59');
  await seen('[data-tag-filter="全部"][data-custom-tag]');
  await click('[data-tag-filter="全部"][data-custom-tag]');
  await count('共 1 项');
  assert.equal(last().get('tag'), '全部');
  await panel();
  await click('#save-current-search');
  await seen('#saved-search-name');
  await page.type('#saved-search-name', '同名标签');
  await click('#saved-search-submit');
  await seen(act('apply'));
  await page.reload({ waitUntil: 'networkidle2' });
  await panel();
  await click('#saved-searches-toggle');
  await click(act('apply'));
  await seen('[data-file-id="item-1"]');
  assert.equal(last().get('tag'), '全部');
  assert.equal(last().get('scope'), 'folder');
  assert.equal(last().get('parent_id'), child);
  assert.deepEqual(errors, []);
  console.log('Mobile replay across time zones, new matches, rename, delete and reset passed.');
});
