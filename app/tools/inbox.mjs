// Run from app/ with Vite on localhost:5183.
import assert from 'node:assert/strict';
import { join } from 'node:path';
import { withTestDrive } from './drive-browser.mjs';

await withTestDrive(async ({ page, db, queries, errors }) => {
  const see = (selector) => page.waitForSelector(selector, { visible: true });
  const click = async (selector) => {
    await see(selector);
    await page.click(selector);
  };
  const center = 'dialog[open][aria-label="通知"],dialog[open][aria-label="Notifications"]';
  const bell = 'button[aria-haspopup=dialog][aria-label^=通知]';
  const shot = async (name) => {
    const over = await page.evaluate(async (center) => {
      await Promise.all(
        document
          .getAnimations()
          .filter((a) => a.effect.getTiming().iterations !== Infinity)
          .map((a) => a.finished.catch(() => {})),
      );
      const dialog = document.querySelector(center);
      const bounds = dialog.getBoundingClientRect();
      if (
        bounds.left < 0 ||
        bounds.right > innerWidth ||
        bounds.top < 0 ||
        bounds.bottom > innerHeight
      )
        return ['dialog'];
      return [...dialog.querySelectorAll('button,input,select')]
        .filter((el) => {
          const r = el.getBoundingClientRect();
          return r.width && (r.left < bounds.left - 1 || r.right > bounds.right + 1);
        })
        .map((el) => el.outerHTML.slice(0, 65));
    }, center);
    if (process.env.BROWSE_SHOTS)
      await page.screenshot({ path: join(process.env.BROWSE_SHOTS, 'notify-' + name + '.png') });
    assert.deepEqual(over, []);
  };
  const uid = await page.evaluate(async () => {
    const { api } = await import('/src/lib/api.ts');
    const { user } = await api.auth.register({
      name: '林清',
      email: 'inbox@example.test',
      password: crypto.randomUUID() + 'A1a',
    });
    return user.id;
  });
  // Force uploads onto a different browse page from the first 50 folders.
  db.prepare(
    `WITH RECURSIVE folders(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM folders WHERE n<55)
     INSERT INTO nodes(id,space_id,owner_id,parent_id,display_name,normalized_name,kind,file_type,policy_id,created_at,updated_at)
     SELECT 'ref-'||n,?,?,'root','ref-'||n,'ref-'||n,'folder','folder','pol-local',?,? FROM folders`,
  ).run(uid, uid, new Date().toISOString(), new Date().toISOString());
  const add = db.prepare(
    'INSERT INTO notify_events(user_id,event_key,event_type,occurred_at) VALUES(?,?,?,?)',
  );
  const insert = (key, type) =>
    String(add.run(uid, key, type, new Date().toISOString()).lastInsertRowid);
  let oldTask;
  for (let i = 0; i < 11; i++) oldTask = insert('old' + i, 'offline.succeeded');
  const account = insert('security', 'auth.login');
  const task = insert('recent', 'offline.failed');
  const read = (id) => db.prepare('SELECT read_at FROM notify_events WHERE seq=?').get(id).read_at;
  const unread = (type) =>
    db
      .prepare('SELECT COUNT(*) AS n FROM notify_events WHERE event_type=? AND read_at IS NULL')
      .get(type).n;
  await page.reload({ waitUntil: 'networkidle2' });
  await see('#drop-zone');
  await page.$eval('#hidden-file-input', (input) => {
    const dt = new DataTransfer();
    for (let i = 0; i < 12; i++)
      dt.items.add(
        new File(['test'], '设计交付清单-第' + (i + 1) + '版.pdf', { type: 'application/pdf' }),
      );
    input.files = dt.files;
    input.dispatchEvent(new Event('change', { bubbles: true }));
  });
  await page.waitForFunction(
    () =>
      document.querySelector('[data-transfer-filter="ended"] .mp-transfer-filter-count')
        ?.textContent === '12',
  );
  await click('#transfer-close-btn');
  await see(bell + '[aria-label*="14"]');
  const groups = db
    .prepare(
      "SELECT upload_batch_id, MAX(seq) id, COUNT(*) n FROM notify_events WHERE event_type='file.uploaded' GROUP BY upload_batch_id",
    )
    .all();
  assert.equal(groups.length, 1);
  assert(groups[0].upload_batch_id);
  assert.equal(groups[0].n, 12);
  const batch = String(groups[0].id);
  await click(bell);
  await see('[data-open-batch="' + batch + '"]');
  await shot('desktop');
  const select = (id) => click('[data-select-notification="' + id + '"]');
  await select(task);
  await select(account);
  await shot('selected');
  const result = page.waitForResponse(
    (r) => r.url().endsWith('/notifications/read') && r.request().method() === 'PUT',
  );
  await click('[data-read-selected]');
  const r = await result;
  assert.equal(r.status(), 204);
  assert.deepEqual(JSON.parse(r.request().postData()).ids.sort(), [account, task].sort());
  assert(read(account) && read(task));
  assert.equal(unread('file.uploaded'), 12);
  await click('[data-inbox-unread]');
  await page.waitForSelector('[data-notification-id="' + account + '"]', { hidden: true });
  await page.setViewport({ width: 390, height: 844 });
  const category = async (value) => {
    await page.select('[data-inbox-category]', value);
  };
  await category('tasks');
  await see('[data-notification-id="' + oldTask + '"]');
  await page.waitForSelector('[data-open-batch]', { hidden: true });
  await shot('tasks');
  const newer = insert('newer', 'offline.succeeded');
  await click('dialog[open] .mp-notify-all');
  await see('[data-notification-id="' + newer + '"]');
  assert.equal(await page.$('[data-notification-id="' + oldTask + '"]'), null);
  assert.equal(unread('offline.succeeded'), 1);
  assert.equal(read(newer), null);
  assert.equal(unread('file.uploaded'), 12);
  await category('uploads');
  await click('[data-open-batch="' + batch + '"]');
  await see('[data-locate-upload]');
  await shot('files');
  await click('.mp-notify-batch-read');
  await page.waitForSelector('.mp-notify-batch-read', { hidden: true });
  assert.equal(unread('file.uploaded'), 0);
  await click('dialog[open] [aria-label="下一页"]');
  const last = db
    .prepare(
      "SELECT resource_id AS file FROM notify_events WHERE event_type='file.uploaded' ORDER BY seq ASC LIMIT 1",
    )
    .get().file;
  await click('[data-locate-upload="' + last + '"]');
  await page.waitForSelector(center, { hidden: true });
  await see('[data-file-id="' + last + '"].selected');
  assert(queries.some((u) => u.searchParams.get('locate_id') === last));
  await click('[data-set-locale="en-US"]');
  await page.setViewport({ width: 320, height: 568 });
  await click('button[aria-haspopup=dialog][aria-label^=Notifications]');
  await see('[data-open-batch]');
  await shot('en');
  await click('[data-open-batch]');
  await see('[data-locate-upload]');
  await shot('en-files');
  assert.deepEqual(errors, []);
  console.log(
    '12 uploads to one alert, batch receipts, filtered read boundary, paged file location and narrow English UI passed.',
  );
});
