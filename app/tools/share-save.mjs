// Run from app/ with Vite on localhost:5183. All identities and objects are temporary.
import assert from 'node:assert/strict';
import { join } from 'node:path';
import { withTestDrive } from './drive-browser.mjs';

await withTestDrive(async ({ page, browser, db, vite, apiOrigin, errors }) => {
  const source = await page.evaluate(async () => {
    const { api } = await import('/src/lib/api.ts');
    await api.auth.register({
      email: 'writer@example.test',
      name: '江桐',
      password: crypto.randomUUID() + 'Aa1',
    });
    const folder = async (display_name) =>
      (await api.files.createFolder({ parent_id: 'root', display_name })).id;
    const doc = async (parent_id, content) =>
      (await api.files.createMarkdown({ parent_id, name: '清单', content })).id;
    const trip = await folder('晴天路线');
    const studio = await folder('工作室');
    const a = await doc('root', 'first');
    const b = await doc(studio, 'second');
    const c = await doc(trip, 'third');
    const all = await api.shares.create({ node_ids: [a, b, trip], collection_name: '出行资料' });
    const single = await api.shares.create({ node_id: a, auto_password: true });
    const dir = await api.shares.create({ node_id: trip });
    return { all, single, dir, trip, a, b, c };
  });
  const context = await browser.createBrowserContext();
  const guest = await context.newPage();
  guest.on('pageerror', (e) => errors.push(e.message));
  guest.setDefaultTimeout(9000);
  await guest.setViewport({ width: 390, height: 844, isMobile: true, hasTouch: true });
  await guest.setRequestInterception(true);
  const saves = [],
    locations = [];
  guest.on('request', (r) => {
    const u = new URL(r.url());
    if (u.pathname.endsWith('/save')) saves.push(JSON.parse(r.postData()));
    if (u.pathname.endsWith('/browse') && u.searchParams.has('locate_id'))
      locations.push(u.searchParams.get('locate_id'));
    if (u.pathname.startsWith('/api/'))
      return r.continue({ url: apiOrigin + u.pathname + u.search });
    return r.continue();
  });
  const see = (sel) => guest.waitForSelector(sel, { visible: true });
  const click = async (sel) => {
    await see(sel);
    await guest.click(sel);
  };
  const visit = async (share) => {
    await guest.goto(vite + new URL(share.url, vite).pathname, { waitUntil: 'networkidle2' });
  };
  const shot = async (name) => {
    await guest.evaluate(() =>
      Promise.all(
        document
          .getAnimations()
          .filter((a) => a.effect.getTiming().iterations !== Infinity)
          .map((a) => a.finished.catch(() => {})),
      ),
    );
    const overflow = await guest.evaluate(() =>
      [
        ...document.querySelectorAll(
          'body,#share-page-body,#share-items,#share-save-dialog,.mp-popup',
        ),
      ]
        .filter((el) => el.scrollWidth > el.clientWidth + 2)
        .map((el) => el.id || el.className),
    );
    assert.deepEqual(overflow, []);
    if (process.env.BROWSE_SHOTS)
      await guest.screenshot({ path: join(process.env.BROWSE_SHOTS, 'save-' + name + '.png') });
  };
  const saveRow = (id) => '[data-share-save="' + id + '"]';
  const open = '#share-save-btn',
    submit = '#share-save-submit',
    done = '#share-save-open',
    close = '#share-save-cancel';
  const selectDest = async () => {
    await click('#share-save-dialog .move-opt[title="收件箱"]');
    await see('#share-save-dialog [aria-current="location"][title="收件箱"]');
  };
  await visit(source.all);
  await see(saveRow(source.b));
  await shot('mobile');
  await click(saveRow(source.b));
  await see('#auth-form');
  assert.equal(
    new URLSearchParams(new URL(guest.url()).searchParams.get('redirect').split('?')[1]).get(
      'node_id',
    ),
    source.b,
  );
  assert.equal(saves.length, 0);
  const callback = new URL(new URL(guest.url()).searchParams.get('redirect'), vite);
  callback.searchParams.set('oauth_error', 'access_denied');
  await guest.goto(callback.href, { waitUntil: 'networkidle2' });
  await see(open);
  const after = new URL(guest.url()).searchParams;
  assert(!after.has('oauth_error'));
  assert.equal(after.get('node_id'), source.b);
  assert.equal(await guest.$eval('#share-title', (n) => n.textContent), '清单 (2).md');
  await click(open);
  await see('#auth-form');
  const dest = await guest.evaluate(async () => {
    const { api } = await import('/src/lib/api.ts');
    await api.auth.register({
      email: 'reader@example.test',
      name: '林泉',
      password: crypto.randomUUID() + 'Aa1',
    });
    return (await api.files.createFolder({ parent_id: 'root', display_name: '收件箱' })).id;
  });
  await guest.reload({ waitUntil: 'networkidle2' });
  await see(open);
  assert.equal(await guest.$eval('#share-title', (n) => n.textContent), '清单 (2).md');
  await click(open);
  await selectDest();
  await shot('picker');
  db.prepare("UPDATE users SET quota_limit_bytes=2 WHERE email='reader@example.test'").run();
  await click(submit);
  await see('#share-save-error');
  assert.match(await guest.$eval('#share-save-error', (n) => n.textContent), /还需 4 B/);
  assert.equal(db.prepare('SELECT COUNT(*) n FROM nodes WHERE parent_id=?').get(dest).n, 0);
  await shot('quota');
  db.prepare("UPDATE users SET quota_limit_bytes=1000000 WHERE email='reader@example.test'").run();
  await click(submit);
  await see(done);
  assert.deepEqual(saves.at(-1), {
    node_id: source.b,
    parent_id: dest,
    version: 1,
    auth_version: 1,
  });
  const saved = db.prepare('SELECT id,display_name FROM nodes WHERE parent_id=?').get(dest);
  assert.equal(saved.display_name, '清单 (2).md');
  await shot('result');
  await click(done);
  await see('[data-file-id="' + saved.id + '"]');
  assert.equal(locations.at(-1), saved.id);
  console.log(
    'Login redirect kept the selected file. Quota retry, target folder and saved item location passed.',
  );
  await visit(source.single);
  await see('#unlock-code-input');
  assert(!(await guest.$(open)));
  await guest.type('#unlock-code-input', source.single.extract_code);
  await guest.keyboard.press('Enter');
  await click(open);
  await click(submit);
  await see(done);
  await click(close);
  await visit(source.dir);
  await click('[data-share-item="' + source.c + '"] > button');
  await see('#share-preview [data-share-text]');
  await click('#share-preview ' + open);
  await click(submit);
  await see(done);
  assert.equal(saves.at(-1).node_id, source.c);
  await click(close);
  await click('#share-preview-back');
  await click(open);
  // The owner adds a code while the other tab still shows a public folder.
  const ownerClick = async (sel) => {
    await page.waitForSelector(sel, { visible: true });
    await page.click(sel);
  };
  await page.reload({ waitUntil: 'networkidle2' });
  await ownerClick('#sidebar [data-nav="shares"]');
  const menu = '[data-share-actions="' + source.dir.id + '"]';
  await ownerClick(menu);
  await ownerClick('#context-menu ::-p-text(修改有效期)');
  await ownerClick('#share-expiry-mode');
  await ownerClick('[role=listbox] ::-p-text(其他天数)');
  await page.type('#share-expiry-days', '13');
  if (process.env.BROWSE_SHOTS)
    await page.screenshot({ path: join(process.env.BROWSE_SHOTS, 'save-expiry.png') });
  await ownerClick('#share-expiry-save');
  await page.waitForSelector('#share-expiry-save', { hidden: true });
  const expires = db
    .prepare('SELECT expires_at FROM shares WHERE id=?')
    .get(source.dir.id).expires_at;
  assert.equal(Math.round((Date.parse(expires) - Date.now()) / 86400000), 13);
  await ownerClick(menu);
  await ownerClick('#context-menu ::-p-text(添加提取码)');
  await page.waitForSelector('#reset-code-input', { visible: true });
  const code = crypto.randomUUID().slice(0, 8);
  await page.type('#reset-code-input', code);
  await ownerClick('#reset-code-confirm');
  await page.waitForSelector('#reset-code-value', { visible: true });
  assert((await page.$eval('#reset-code-value', (el) => el.value)) === code);
  await click(submit);
  await click('#share-save-reload');
  await see('#unlock-code-input');
  await guest.type('#unlock-code-input', code);
  await guest.keyboard.press('Enter');
  await click(open);
  await click(submit);
  await see(done);
  assert.equal(saves.at(-1).node_id, source.trip);
  await click(close);
  await guest.setViewport({ width: 1280, height: 850 });
  await visit(source.all);
  await click('#share-page-overlay [data-set-locale="en-US"]');
  await see(open);
  await shot('desktop');
  await click(open);
  await selectDest();
  const count = saves.length;
  await guest.$eval(submit, (b) => {
    b.click();
    b.click();
  });
  await see(done);
  assert.equal(saves.length, count + 1);
  const collection = db
    .prepare("SELECT id FROM nodes WHERE parent_id=? AND display_name='出行资料'")
    .get(dest).id;
  assert.equal(db.prepare('SELECT COUNT(*) n FROM nodes WHERE parent_id=?').get(collection).n, 3);
  await click(close);
  await click(open);
  await selectDest();
  await click(submit);
  await see(done);
  assert.notEqual(await guest.$eval('#share-save-name', (n) => n.textContent), '出行资料');
  await click(close);
  await click(open);
  await ownerClick('#modal-box ::-p-text(我已保存)');
  const actions = '[data-share-actions="' + source.all.id + '"]';
  await ownerClick(actions);
  await ownerClick('#context-menu ::-p-text(撤销分享)');
  await ownerClick('#modal-box ::-p-text(确认撤销)');
  await page.waitForSelector(actions, { hidden: true });
  await click(submit);
  await see('#share-save-reload');
  await shot('revoked');
  await click('#share-save-reload');
  await see('#share-page-body [role=alert]');
  assert(!(await guest.$(open)));
  const content = await guest.evaluate(async (id) => {
    const r = await fetch('/api/v1/files/' + id + '/download', { credentials: 'include' });
    if (!r.ok) throw Error('Missing saved file ' + r.status);
    return r.text();
  }, saved.id);
  assert.equal(content, 'second');
  assert.equal(
    db.prepare("SELECT quota_reserved_bytes n FROM users WHERE email='reader@example.test'").get()
      .n,
    0,
  );
  assert.equal(
    db.prepare("SELECT COUNT(*) n FROM audit_logs WHERE action='share.save'").get().n,
    6,
  );
  await context.close();
  assert.deepEqual(errors, []);
  console.log(
    'Protected file, inline preview, folder, whole collection, duplicate names and revocation passed.',
  );
});
