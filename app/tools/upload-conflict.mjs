// Run with Vite from app/. All files and users live in a temporary drive.
import assert from 'node:assert/strict';
import { join } from 'node:path';
import { withTestDrive } from './drive-browser.mjs';

await withTestDrive(async ({ page, db, errors }) => {
  const see = (selector) => page.waitForSelector(selector, { visible: true });
  const gone = (selector) => page.waitForSelector(selector, { hidden: true });
  const click = async (selector) => {
    await see(selector);
    await page.click(selector);
  };
  const shot = async (label) => {
    const clipped = await page.evaluate(async () => {
      await Promise.all(
        document
          .getAnimations()
          .filter((a) => a.effect.getTiming().iterations !== Infinity)
          .map((a) => a.finished.catch(() => {})),
      );
      const bounds = document.querySelector('#transfer-list').getBoundingClientRect();
      const outside = [...document.querySelectorAll('#transfer-list button')].filter((el) => {
        const r = el.getBoundingClientRect();
        return r.width && (r.left < bounds.left || r.right > bounds.right);
      });
      return outside
        .map((el) => el.className)
        .concat(
          [
            ...document.querySelectorAll(
              '#transfer-widget, #transfer-list, #modal-box, [data-conflict-dialog], fieldset',
            ),
          ]
            .filter((e) => e.scrollWidth > e.clientWidth + 1)
            .map((el) => el.className),
        );
    });
    if (process.env.BROWSE_SHOTS)
      await page.screenshot({ path: join(process.env.BROWSE_SHOTS, 'conflict-' + label + '.png') });
    assert.deepEqual(clipped, []);
  };
  const pick = async (pairs) =>
    page.$eval(
      '#hidden-file-input',
      (input, items) => {
        const dt = new DataTransfer();
        for (const [name, content] of items)
          dt.items.add(new File([content], name, { type: 'text/plain' }));
        input.files = dt.files;
        input.dispatchEvent(new Event('change', { bubbles: true }));
      },
      pairs,
    );
  const row = (name) => '.mp-transfer-item:has([title="' + name + '"])';
  const action = (name) => row(name) + ' [data-resolve-conflict]';
  const choice = (id) => '[data-conflict-choice="' + id + '"]';
  const confirm = async () => {
    await click('[data-conflict-confirm]');
    await gone('[data-conflict-dialog]');
  };
  const finished = async (name) => {
    await see(row(name) + ' [role="progressbar"][aria-valuenow="100"]');
  };
  const file = (name) =>
    db
      .prepare(
        'SELECT id,version,starred,display_name FROM nodes WHERE display_name=? AND deleted_at IS NULL',
      )
      .get(name);
  const quota = () =>
    db.prepare('SELECT quota_reserved_bytes FROM users').get().quota_reserved_bytes;
  const content = (id) =>
    page.evaluate(async (id) => {
      const res = await fetch('/api/v1/files/' + id + '/download', { credentials: 'include' });
      if (!res.ok) throw Error('download ' + res.status);
      return res.text();
    }, id);
  const same = Array.from({ length: 7 }, (_, i) => ['旧稿-' + i + '.txt', 'edited-' + i]);
  const seeded = await page.evaluate(async (pairs) => {
    const { api } = await import('/src/lib/api.ts');
    await api.auth.register({
      name: '林清',
      email: 'versions@example.test',
      password: crypto.randomUUID() + 'Aa1',
    });
    const upload = (name) =>
      api.uploads.uploadFileResumable(new File(['original'], name, { type: 'text/plain' }), {
        parentId: 'root',
      });
    for (const [name] of pairs) await upload(name);
    await api.files.createFolder({ parent_id: 'root', display_name: 'folder.txt' });
    const locked = await upload('locked.txt');
    await api.files.patch(locked.id, { locked: true }, locked.etag);
    return upload('brief.txt');
  }, same);
  await page.reload({ waitUntil: 'networkidle2' });
  await see('#drop-zone');
  await pick([...same, ['folder.txt', 'folder conflict']]);
  await page.waitForFunction(
    () =>
      document.querySelector('[data-transfer-filter="failed"] .mp-transfer-filter-count')
        ?.textContent === '8',
  );
  assert.equal(quota(), 0);
  await page.type('#transfer-search', '旧稿-');
  await see(action('旧稿-0.txt'));
  await page.setViewport({ width: 390, height: 844 });
  await shot('list');
  await click(action('旧稿-0.txt'));
  await click('[data-conflict-all]');
  assert.match(await page.$eval('[data-conflict-confirm]', (el) => el.textContent), /7/);
  await shot('copy');
  await confirm();
  await page.waitForFunction(
    () =>
      document.querySelector('[data-transfer-filter="ended"] .mp-transfer-filter-count')
        ?.textContent === '7',
  );
  for (const [name, body] of same) {
    const copy = file(name.replace('.txt', ' (副本).txt'));
    assert(copy, name);
    assert.equal(await content(copy.id), body);
    assert.equal(await content(file(name).id), 'original');
  }
  await see(row('旧稿-0 (副本).txt'));
  await click('.mp-transfer-search button');
  await click('[data-transfer-filter="failed"]');
  await click(action('folder.txt'));
  assert.equal(await page.$eval(choice('replace'), (el) => el.disabled), true);
  await click(choice('skip'));
  await confirm();
  await gone(action('folder.txt'));
  await click('[data-transfer-filter="all"]');
  await click('[data-clear-completed]');
  await gone('#transfer-widget');
  await pick([['locked.txt', 'blocked']]);
  await click(action('locked.txt'));
  assert.equal(await page.$eval(choice('replace'), (el) => el.disabled), true);
  await click(choice('skip'));
  await confirm();
  await gone('#transfer-widget');
  assert.equal(await content(file('locked.txt').id), 'original');

  // A metadata edit made after opening the dialog must invalidate the first replacement.
  await pick([['brief.txt', 'new content']]);
  await click(action('brief.txt'));
  await click(choice('replace'));
  await shot('replace');
  await page.evaluate(async (node) => {
    const { api } = await import('/src/lib/api.ts');
    await api.bootstrap();
    await api.files.patch(node.id, { starred: true }, node.etag);
  }, seeded);
  const stale = page.waitForResponse((r) => r.url().endsWith('/complete') && r.status() === 409);
  await confirm();
  await stale;
  await click(action('brief.txt'));
  assert.equal(await content(seeded.id), 'original');
  await see('[data-conflict-dialog] [role="alert"]');
  assert.equal(quota(), 11);
  await click(choice('replace'));
  await confirm();
  await finished('brief.txt');
  const updated = file('brief.txt');
  assert.equal(updated.id, seeded.id);
  assert.equal(updated.version, 3);
  assert.equal(updated.starred, 1);
  assert.equal(await content(updated.id), 'new content');
  const v = db
    .prepare('SELECT id FROM node_versions WHERE node_id=? AND version_no=1')
    .get(updated.id);
  assert.equal(await content(updated.id + '/versions/' + v.id), 'original');
  assert.equal(
    db.prepare('SELECT COUNT(*) n FROM notify_events WHERE resource_id=?').get(updated.id).n,
    2,
  );
  await click('#transfer-close-btn');

  // Inject a real second writer between the final part receipt and completion.
  await page.evaluate(() => {
    const real = window.fetch.bind(window);
    let pending = true;
    window.fetch = async (url, opts) => {
      if (pending && String(url).endsWith('/complete')) {
        pending = false;
        const { api } = await import('/src/lib/api.ts');
        await api.uploads.uploadFileResumable(new File(['first'], 'late.txt'), {
          parentId: 'root',
        });
      }
      return real(url, opts);
    };
  });
  await page.setViewport({ width: 320, height: 568 });
  await click('[data-set-locale="en-US"]');
  await pick([['late.txt', 'second']]);
  await click(action('late.txt'));
  assert.equal(quota(), 6);
  await shot('late');
  await confirm();
  await finished('late (副本).txt');
  assert.equal(await content(file('late.txt').id), 'first');
  assert.equal(await content(file('late (副本).txt').id), 'second');
  assert.equal(
    db.prepare("SELECT COUNT(*) n FROM upload_sessions WHERE display_name='late.txt'").get().n,
    2,
  );
  assert.equal(quota(), 0);
  assert.deepEqual(errors, []);
  console.log(
    'Cross-page copy, filtered skip, folder and lock protection, changed version, history, late conflict and quota passed.',
  );
});
