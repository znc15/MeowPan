// Run from app/ with Vite on localhost:5183.
import assert from 'node:assert/strict';
import { join } from 'node:path';
import { withTestDrive } from './drive-browser.mjs';

await withTestDrive(async ({ page, db, errors }) => {
  const shots = process.env.BROWSE_SHOTS;
  const shot = async (name) => {
    if (!shots) return;
    await page.evaluate(() =>
      Promise.all(
        document
          .getAnimations()
          .filter((a) => a.effect.getTiming().iterations !== Infinity)
          .map((a) => a.finished.catch(() => {})),
      ),
    );
    await page.screenshot({ path: join(shots, name + '.png') });
  };
  const { ids, destination, archive } = await page.evaluate(async () => {
    const { api } = await import('/src/lib/api.ts');
    await api.auth.register({
      email: 'editor@example.test',
      name: '林岚',
      password: crypto.randomUUID() + 'Aa7',
    });
    const folder = async (display_name) =>
      (await api.files.createFolder({ parent_id: 'root', display_name })).id;
    const doc = (name, parent_id = 'root') =>
      api.files.createMarkdown({ parent_id, name, content: 'draft' });
    const destination = await folder('项目资料');
    const archive = await folder('归档');
    const ids = [];
    for (const name of ['拍摄计划', '镜头清单', '场地记录']) ids.push((await doc(name)).id);
    await doc('样片-01', destination);
    await doc('样片-02', archive);
    return { ids, destination, archive };
  });
  const file = (id) => '[data-file-id="' + id + '"]';
  const checkbox = (id) => '[data-select-id="' + id + '"]';
  const select = async (files) => {
    for (const id of files) await click(checkbox(id));
  };
  const visible = (selector) => page.waitForSelector(selector, { visible: true });
  const hidden = (selector) => page.waitForSelector(selector, { hidden: true });
  const click = async (selector) => {
    try {
      await visible(selector);
      await page.click(selector);
    } catch (e) {
      throw Error('Could not click ' + selector, { cause: e });
    }
  };
  const names = (parent) =>
    db
      .prepare('SELECT display_name FROM nodes WHERE parent_id=? ORDER BY display_name')
      .all(parent)
      .map((r) => r.display_name);
  const countIn = (parent) =>
    db.prepare('SELECT count(*) AS n FROM nodes WHERE parent_id=?').get(parent).n;
  const payloads = [],
    copies = [];
  page.on('request', (r) => {
    const path = new URL(r.url()).pathname;
    if (path === '/api/v1/files/batch') payloads.push(JSON.parse(r.postData()));
    if (path.endsWith('/copies'))
      copies.push({ id: path.split('/').at(-2), tag: r.headers()['if-match'] });
  });
  const waitClosed = async (selector) => {
    await hidden(selector);
    await hidden('#selection-bar');
  };
  const replace = async (selector, value) => {
    await page.click(selector, { clickCount: 3 });
    await page.keyboard.press('Backspace');
    await page.type(selector, value);
  };
  const noOverflow = async () => {
    const bad = await page.evaluate(() =>
      [
        ...document.querySelectorAll(
          'body,#modal-box,.mp-batch,.mp-rename-preview,#mp-batch-more:popover-open',
        ),
      ]
        .filter((el) => el.scrollWidth > el.clientWidth + 1)
        .map((el) => [el.id || el.className, el.scrollWidth, el.clientWidth]),
    );
    assert.deepEqual(bad, []);
  };
  await page.reload({ waitUntil: 'networkidle2' });
  await visible(file(ids[0]));
  if (!(await page.$('#select-all-cb'))) await page.keyboard.press('v');
  await visible('#select-all-cb');
  await select(ids);
  await visible('#batch-rename-btn');
  await noOverflow();
  await shot('batch-bar');
  await click('#batch-star-btn');
  await page.waitForFunction(() =>
    document.querySelector('#batch-star-btn')?.textContent.includes('取消'),
  );
  assert.equal(db.prepare('SELECT count(*) AS n FROM nodes WHERE starred=1').get().n, 3);
  assert.deepEqual(
    payloads.map((b) => [b.operation, b.items.length]),
    [['star', 3]],
  );
  await click('#batch-rename-btn');
  await click('#batch-rename-dialog .mp-tabs button:nth-child(3)');
  await page.type('#batch-rename-base', '图集-');
  await visible('#batch-rename-submit:enabled');
  const originals = await page.$$eval('[data-rename-row]', (els) =>
    els.map((el) => el.dataset.renameRow),
  );
  assert.equal(originals.length, 3);
  await page.evaluate(async () => {
    const { api } = await import('/src/lib/api.ts');
    await api.bootstrap();
    await api.files.createMarkdown({ parent_id: 'root', name: '图集-02', content: 'new' });
  });
  await click('#batch-rename-submit');
  await visible('[data-rename-row][data-error="true"]');
  assert.equal(
    db.prepare("SELECT count(*) AS n FROM nodes WHERE display_name LIKE '图集-%'").get().n,
    1,
  );
  assert.equal(
    db.prepare("SELECT count(*) AS n FROM audit_logs WHERE action='file.rename'").get().n,
    0,
  );
  await shot('batch-conflict');
  await replace('#batch-rename-base', '样片-');
  await visible('#batch-rename-submit:enabled');
  await shot('batch-rename');
  await click('#batch-rename-submit');
  await waitClosed('#batch-rename-dialog');
  assert.deepEqual(
    originals.map(
      (id) => db.prepare('SELECT display_name FROM nodes WHERE id=?').get(id).display_name,
    ),
    ['样片-01.md', '样片-02.md', '样片-03.md'],
  );
  assert.equal(payloads.filter((b) => b.operation === 'rename' && !b.preview).length, 2);
  console.log('Batch star and atomic rename checked, including a late collision.');
  await select(ids);
  await click('#batch-copy-btn');
  await click('.move-opt[title="项目资料"]');
  await click('#modal-box ::-p-text(提示冲突)');
  await shot('batch-copy');
  await click('#confirm-copy-btn');
  await visible('#modal-box [role="alert"]');
  assert.equal(copies.length, 3);
  assert(copies.every((r) => r.tag));
  assert.equal(countIn(destination), 3);
  await click('#modal-box ::-p-text(保留两者)');
  await click('#confirm-copy-btn');
  await waitClosed('#confirm-copy-btn');
  assert.equal(copies.length, 4);
  assert.equal(copies[3].id, originals[0]);
  assert.deepEqual(names(destination), [
    '样片-01 (副本).md',
    '样片-01.md',
    '样片-02.md',
    '样片-03.md',
  ]);
  assert.equal(db.prepare('SELECT quota_used_bytes AS used FROM users').get().used, 43);
  assert.equal(db.prepare('SELECT quota_reserved_bytes AS reserved FROM users').get().reserved, 0);
  console.log('Three copies with one conflict, one retry, exact byte accounting.');
  await select(ids);
  await click('#batch-move-btn');
  await visible('#confirm-move-btn:disabled');
  await click('.move-opt[title="归档"]');
  await click('#confirm-move-btn');
  await visible('#modal-box [role="alert"]');
  await shot('batch-move');
  assert.equal(countIn(archive), 3);
  await click('#modal-box ::-p-text(保留两者)');
  await click('#confirm-move-btn');
  await waitClosed('#confirm-move-btn');
  assert.deepEqual(
    payloads.filter((b) => b.operation === 'move').map((b) => b.items.length),
    [3, 1],
  );
  assert.deepEqual(names(archive), ['样片-01.md', '样片-02 (副本).md', '样片-02.md', '样片-03.md']);
  await page.setViewport({ width: 390, height: 844, isMobile: true, hasTouch: true });
  await visible(file(archive));
  for (const id of [destination, archive]) {
    await page.focus(file(id));
    await page.keyboard.press('Space');
  }
  await click('[popovertarget="mp-batch-more"]');
  await noOverflow();
  await shot('batch-mobile-menu');
  await click('#batch-rename-btn');
  await page.type('#batch-rename-prefix', '2026-');
  await visible('#batch-rename-submit:enabled');
  await noOverflow();
  await shot('batch-mobile-rename');
  await click('#batch-rename-submit');
  await waitClosed('#batch-rename-dialog');
  assert(names('root').includes('2026-归档'));
  assert.deepEqual(errors, []);
  console.log('Move conflict and retries, mobile actions and rename passed.');

  db.prepare(`UPDATE users SET preferences_json=?`).run(
    JSON.stringify({
      locale: 'en-US',
      theme: 'light',
      page_size: 100,
      default_view: 'list',
      default_sort: 'name',
      default_direction: 'asc',
      show_details: false,
    }),
  );
  db.exec(`WITH RECURSIVE seq(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM seq WHERE i<100)
    INSERT INTO nodes(id,space_id,owner_id,parent_id,display_name,normalized_name,kind,file_type,policy_id,created_at,updated_at)
    SELECT printf('series-%03d',i),'personal',u.id,'root',printf('100-%03d',i),printf('100-%03d',i),
      'folder','folder','pol-local','2026-01-01','2026-01-01' FROM seq CROSS JOIN users u`);
  await page.setViewport({ width: 1600, height: 900 });
  await page.reload({ waitUntil: 'networkidle2' });
  await click('#select-all-cb');
  await visible('#batch-star-btn');
  await click('#batch-star-btn');
  await page.waitForFunction(() =>
    document.querySelector('#batch-star-btn')?.textContent.includes('Unstar'),
  );
  assert.equal(payloads.at(-1).operation, 'star');
  assert.equal(payloads.at(-1).items.length, 100);
  assert.equal(
    db.prepare("SELECT count(*) AS n FROM nodes WHERE id LIKE 'series-%' AND starred=1").get().n,
    100,
  );
  await click('#batch-rename-btn');
  await click('#batch-rename-dialog .mp-tabs button:nth-child(2)');
  await page.type('#batch-rename-find', '100-');
  await page.type('#batch-rename-replacement', 'Archive-');
  await visible('#batch-rename-submit:enabled');
  assert.equal((await page.$$('[data-rename-row]')).length, 100);
  await noOverflow();
  await shot('batch-hundred');
  await click('#batch-rename-submit');
  await waitClosed('#batch-rename-dialog');
  assert.equal(
    db
      .prepare("SELECT count(*) AS n FROM nodes WHERE display_name LIKE 'Archive-%' AND version=3")
      .get().n,
    100,
  );
  await click('#select-all-cb');
  await visible('#batch-star-btn');
  for (const width of [1400, 1024, 904, 650, 480, 320]) {
    await page.setViewport({ width, height: 800 });
    await page.evaluate(
      () =>
        new Promise((resolve) =>
          requestAnimationFrame(() => requestAnimationFrame(() => resolve())),
        ),
    );
    await noOverflow();
  }
  await shot('batch-narrow');
  assert.deepEqual(errors, []);
  console.log('100 items: one star request, one rename write, responsive English toolbar.');
});
