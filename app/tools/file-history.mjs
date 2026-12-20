// Run from app/ with Vite on localhost:5183.
import assert from 'node:assert/strict';
import { join } from 'node:path';
import { withTestDrive } from './drive-browser.mjs';

await withTestDrive(async ({ page, db, errors }) => {
  const { a, b, bin, batch, starred, oldMove } = await page.evaluate(async () => {
    const { api } = await import('/src/lib/api.ts');
    await api.auth.register({
      email: 'history@example.test',
      name: '林岚',
      password: crypto.randomUUID() + 'Aa7',
    });
    const folder = (display_name, parent_id = 'root') =>
      api.files.createFolder({ parent_id, display_name });
    const shots = await folder('摄影棚');
    const dest = await folder('归档');
    const a = await folder('场地记录', shots.id);
    const b = await folder('灯光方案', shots.id);
    const bin = await folder('分镜脚本');
    const starred = await folder('备忘录');
    const old = await folder('原始素材');
    const oldMove = await api.files.patch(old.id, { parent_id: dest.id }, old.etag);
    await api.files.patch(old.id, { tags: ['RAW'] }, oldMove.etag);
    const batch = await api.files.batch({
      operation: 'rename',
      items: [a, b].map(({ id, etag }, i) => ({ id, etag, display_name: '棚拍计划-0' + (i + 1) })),
    });
    await api.files.trash(bin.id);
    return { a, b, bin, batch, starred, oldMove };
  });
  const show = (selector) => page.waitForSelector(selector, { visible: true });
  const hide = (selector) => page.waitForSelector(selector, { hidden: true });
  const click = async (selector) => {
    await show(selector);
    await page.click(selector);
  };
  const op = (id) => `[data-history-undo="${id}"]`;
  const row = (id) => `[data-file-id="${id}"]`;
  const get = (id) => db.prepare('SELECT * FROM nodes WHERE id=?').get(id);
  const open = async () => {
    await click('#account-btn');
    await click('#account-menu [data-nav="profile"]');
    await show('.profile-tabs');
    await page.evaluate(() => {
      const tab = [...document.querySelectorAll('.profile-tabs button')].find((button) =>
        /个人动态|Activity/.test(button.textContent ?? ''),
      );
      if (!tab) throw new Error('Activity tab not found');
      tab.click();
    });
    await click('#profile-file-history');
    await show('[data-history-item]');
  };
  const layout = async (name) => {
    await page.evaluate(async () => {
      await document.fonts.ready;
      await Promise.all(
        document
          .getAnimations()
          .filter((a) => a.effect.getTiming().iterations !== Infinity)
          .map((a) => a.finished.catch(() => {})),
      );
    });
    if (process.env.BROWSE_SHOTS)
      await page.screenshot({ path: join(process.env.BROWSE_SHOTS, `history-${name}.png`) });
    assert.deepEqual(
      await page.evaluate(() =>
        [
          ...document.querySelectorAll(
            '#modal-box,.mp-history,.fh-list,.fh-tools,.fh-row,.fh-confirm',
          ),
        ]
          .filter((el) => el.scrollWidth > el.clientWidth + 1)
          .map((el) => [el.className, el.clientWidth, el.scrollWidth]),
      ),
      [],
    );
  };
  await page.reload({ waitUntil: 'networkidle2' });
  await show(row(starred.id));
  if (!(await page.$('#select-all-cb'))) await page.keyboard.press('v');
  await click(`[data-select-id="${starred.id}"]`);
  await click('#batch-star-btn');
  await show('[role="status"] button');
  assert.equal(get(starred.id).starred, 1);
  await click('[role="status"] button');
  await page.waitForFunction(() =>
    document.querySelector('#batch-star-btn')?.textContent.includes('加星标'),
  );
  assert.equal(get(starred.id).starred, 0);
  await open();
  await show(op(batch.operation_id));
  assert.equal(await page.$(op(oldMove.operation_id)), null);
  await layout('desktop');
  const ids = () =>
    page.$$eval('[data-history-item]', (els) => els.map((el) => el.dataset.historyItem));
  const first = await ids();
  assert.equal(first.length, 10);
  await click('.mp-history [aria-label="下一页"]');
  await show('.mp-history [aria-label="第 2 页"][aria-current="page"]');
  assert(!(await ids()).some((id) => first.includes(id)));
  await page.select('[data-history-filter]', 'rename');
  await show(op(batch.operation_id));
  assert.equal((await ids()).length, 2);
  await page.type('[data-history-search]', '灯光');
  await page.waitForFunction(() => document.querySelectorAll('[data-history-item]').length === 1);
  await click(op(batch.operation_id));
  await show('[data-history-confirm]');
  assert.equal(get(a.id).display_name, '棚拍计划-01');
  await page.setViewport({ width: 375, height: 760 });
  await layout('confirm');
  await click('[data-history-confirm]');
  await show('[data-undone="true"]');
  assert.equal(get(a.id).display_name, a.display_name);
  assert.equal(get(b.id).display_name, b.display_name);
  await page.click('[data-history-search]', { clickCount: 3 });
  await page.keyboard.press('Backspace');
  await page.select('[data-history-filter]', '');
  const restore = `[data-history-restore="${bin.id}"]`;
  await show(restore);
  await layout('mobile');
  await click(restore);
  await hide(restore);
  await show(`[data-action="restore"] [data-history-locate="${bin.id}"]`);
  assert.equal(get(bin.id).deleted_at, null);
  await page.select('[data-history-filter]', 'rename');
  await show('[data-undone="true"]');
  await click(`[data-action="rename"] [data-history-locate="${b.id}"]`);
  await hide('[data-file-history]');
  await show(row(b.id));
  assert.equal(await page.$eval(row(b.id), (el) => el.innerText.includes('灯光方案')), true);
  db.prepare('UPDATE users SET preferences_json=?').run(
    JSON.stringify({ theme: 'light', locale: 'en-US' }),
  );
  await page.setViewport({ width: 1280, height: 800 });
  await page.reload({ waitUntil: 'networkidle2' });
  await open();
  await show('[aria-label="Filter by action"]');
  await layout('light');
  await page.select('[data-history-filter]', 'move');
  await show('[data-action="move"]');
  assert.equal((await ids()).length, 1);
  assert.equal(await page.$('[data-history-undo]'), null);
  await page.type('[data-history-search]', 'missing-name');
  await show('.fh-empty');
  assert.deepEqual(errors, []);
  console.log(
    'History passed: toast undo, paging, old-name filter, whole batch, changed item, restore and locate.',
  );
});
