// Use a disposable drive with small chunks so the browser can pause between real part receipts.
import assert from 'node:assert/strict';
import { join } from 'node:path';
import { withTestDrive } from './drive-browser.mjs';

await withTestDrive(async ({ page, db, errors }) => {
  const see = (selector) => page.waitForSelector(selector, { visible: true });
  const click = async (selector) => {
    await see(selector);
    await page.click(selector);
  };
  const shot = async (name) => {
    await page.evaluate(async () =>
      Promise.all(
        document
          .getAnimations()
          .filter((a) => a.effect.getTiming().iterations !== Infinity)
          .map((a) => a.finished.catch(() => {})),
      ),
    );
    if (process.env.BROWSE_SHOTS)
      await page.screenshot({ path: join(process.env.BROWSE_SHOTS, 'group-' + name + '.png') });
    assert.deepEqual(
      await page.evaluate(() =>
        [
          ...document.querySelectorAll(
            '#transfer-widget,[data-transfer-group],.mp-transfer-tools,#transfer-list',
          ),
        ]
          .filter((e) => e.scrollWidth > e.clientWidth + 2)
          .map((e) => e.id || e.className),
      ),
      [],
    );
  };
  const uid = await page.evaluate(async () => {
    const { api } = await import('/src/lib/api.ts');
    const { user } = await api.auth.register({
      name: '林清',
      email: 'groups@example.test',
      password: crypto.randomUUID() + 'Aa1',
    });
    return user.id;
  });
  db.prepare(
    `INSERT OR REPLACE INTO system_settings(key,value_json,updated_at,updated_by) VALUES ('default_chunk_bytes','"1024"',?,?)`,
  ).run(new Date().toISOString(), uid);
  await page.reload({ waitUntil: 'networkidle2' });
  await see('#drop-zone');
  const network = (online) =>
    page.evaluate((online) => {
      Object.defineProperty(navigator, 'onLine', { configurable: true, value: online });
      window.dispatchEvent(new Event(online ? 'online' : 'offline'));
    }, online);
  const pick = (folder, count) =>
    page.$eval(
      folder ? '#hidden-directory-input' : '#hidden-file-input',
      (input, folder, count) => {
        const dt = new DataTransfer();
        for (let i = 0; i < count; i++) {
          const file = new File(['x'.repeat(3072)], '工作记录-' + i + '.txt', {
            type: 'text/plain',
          });
          if (folder)
            Object.defineProperty(file, 'webkitRelativePath', { value: folder + '/' + file.name });
          dt.items.add(file);
        }
        input.files = dt.files;
        input.dispatchEvent(new Event('change', { bubbles: true }));
      },
      folder,
      count,
    );
  const group = async (title) => {
    await page.waitForFunction(
      (label) =>
        Array.from(document.querySelectorAll('[data-transfer-group]')).some((e) =>
          e.textContent.includes(label),
        ),
      {},
      title,
    );
    const id = await page.$$eval(
      '[data-transfer-group]',
      (groups, title) => groups.find((e) => e.textContent.includes(title)).dataset.transferGroup,
      title,
    );
    return '[data-transfer-group="' + id + '"]';
  };
  const action = (id, name) => id + ' [data-group-action="' + name + '"]';
  const count = (status, n) =>
    page.waitForFunction(
      (status, n) =>
        Number(
          document.querySelector(
            '[data-transfer-filter="' + status + '"] .mp-transfer-filter-count',
          )?.textContent,
        ) === n,
      {},
      status,
      n,
    );
  const files = () => db.prepare("select count(*) n from nodes where kind='file'").get().n;
  await network(false);
  await pick('春季归档', 8);
  const first = await group('春季归档');
  await pick('备份', 3);
  const second = await group('备份');
  await count('all', 11);
  await click(action(first, 'pause'));
  await see(action(first, 'resume'));
  await shot('offline');
  await click(action(first, 'open'));
  await click('#transfer-widget [aria-label="下一页"]');
  await see('#transfer-list [title="春季归档/工作记录-7.txt"]');
  await page.type('#transfer-search', '工作记录-7');
  await see('#transfer-list [title="春季归档/工作记录-7.txt"]');
  await click('#transfer-close-btn');
  await page.waitForSelector('#transfer-widget', { hidden: true });
  await click('#header-transfer-btn');
  await click('[data-group-action="back"]');
  await count('all', 11);
  await network(true);
  await count('ended', 3);
  assert.equal(files(), 3);
  await page.evaluate(() => {
    const real = window.fetch.bind(window);
    window.receipts = [];
    let hold = true;
    window.releaseParts = () => {
      hold = false;
    };
    window.fetch = async (url, opts) => {
      const part = String(url).match(/\/uploads\/([^/]+)\/parts\/(\d+)$/);
      if (part && opts.method === 'PUT') {
        if (part[2] === '2' && hold) {
          await new Promise((_, reject) =>
            opts.signal.addEventListener('abort', () => reject(opts.signal.reason), { once: true }),
          );
        }
        const res = await real(url, opts);
        if (res.ok) window.receipts.push(part[1] + '/' + part[2]);
        return res;
      }
      return real(url, opts);
    };
  });
  await click(action(first, 'resume'));
  await page.waitForFunction(
    (s) => {
      const card = document.querySelector(s);
      const value = Number(
        card?.querySelector('[data-transfer-progress]')?.getAttribute('aria-valuenow'),
      );
      return (
        value > 0 && value < 100 && card.innerText.includes('/s') && card.innerText.includes('剩余')
      );
    },
    {},
    first,
  );
  await shot('active');
  await click(action(first, 'pause'));
  await see(action(first, 'resume'));
  const held = db
    .prepare(
      "select id,confirmed_bytes from upload_sessions where status='open' and confirmed_bytes>0",
    )
    .all();
  assert(held.length > 0);
  await page.evaluate(() => window.releaseParts());
  await click(action(first, 'resume'));
  await count('ended', 11);
  assert.equal(files(), 11);
  const receipts = await page.evaluate(() => window.receipts);
  for (const { id } of held) assert.equal(receipts.filter((p) => p === id + '/1').length, 1);
  assert.equal(db.prepare('select count(*) n from upload_sessions').get().n, 11);
  assert.equal(
    await page.$eval(first + ' [data-transfer-progress]', (el) => el.getAttribute('aria-valuenow')),
    '100',
  );
  assert.equal(
    await page.$eval(second + ' [data-transfer-progress]', (el) =>
      el.getAttribute('aria-valuenow'),
    ),
    '100',
  );

  await page.setViewport({ width: 390, height: 844 });
  await network(false);
  await pick('不再需要', 7);
  const canceled = await group('不再需要');
  await shot('phone');
  await click(action(canceled, 'cancel'));
  await count('all', 11);
  await network(true);
  assert.equal(db.prepare("select count(*) n from nodes where display_name='不再需要'").get().n, 0);
  await click('[data-transfer-view="files"]');
  await see('#transfer-list [title="备份/工作记录-0.txt"]');
  await click('[data-transfer-view="groups"]');
  await see(first);
  await click('[data-clear-completed]');
  await page.waitForSelector('#transfer-widget', { hidden: true });
  await network(false);
  await pick('', 6);
  await click('[data-transfer-view="files"]');
  await see('#transfer-list [title="工作记录-0.txt"]');
  await click('[data-transfer-view="groups"]');
  await click('[data-transfer-group] [data-group-action="cancel"]');
  await page.waitForSelector('#transfer-widget', { hidden: true });
  assert.equal(db.prepare('select quota_reserved_bytes from users').get().quota_reserved_bytes, 0);
  assert.equal(files(), 11);
  await network(true);
  // Fail one part on the first attempt only; the other files finish normally.
  const failOne = () =>
    page.evaluate(() => {
      const real = window.fetch.bind(window);
      let next = true;
      window.fetch = (url, opts) => {
        if (next && opts.method === 'PUT' && String(url).endsWith('/parts/2')) {
          next = false;
          return Promise.resolve(
            Response.json(
              {
                error: { code: 'STORAGE_UNAVAILABLE', message: '分片暂时不可用', retryable: true },
              },
              { status: 503 },
            ),
          );
        }
        return real(url, opts);
      };
    });
  await failOne();
  await pick('待重试', 3);
  const failed = await group('待重试');
  await count('ended', 2);
  await click(action(failed, 'retry'));
  await count('ended', 3);
  assert.equal(files(), 14);
  await failOne();
  await pick('保留完成项', 3);
  const partial = await group('保留完成项');
  await count('ended', 5);
  await count('failed', 1);
  await click(action(partial, 'cancel'));
  await count('all', 5);
  assert.equal(files(), 16);
  assert.equal(db.prepare('select quota_reserved_bytes from users').get().quota_reserved_bytes, 0);
  assert.deepEqual(errors, []);
  console.log(
    'Two independent groups, second page, live rate and ETA, held-part resume, cancellation and view switching passed.',
  );
});
