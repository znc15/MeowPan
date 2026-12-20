// From app/ with Vite running. Drop real paths into Chromium, then check the stored hierarchy.
import assert from 'node:assert/strict';
import { mkdirSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { withTestDrive } from './drive-browser.mjs';

await withTestDrive(async ({ page, db, tmp, errors }) => {
  const see = (selector) => page.waitForSelector(selector, { visible: true });
  const click = async (selector) => {
    await see(selector);
    await page.click(selector);
  };
  const shot = async (name) => {
    const overflow = await page.evaluate(async () => {
      await Promise.all(
        document
          .getAnimations()
          .filter((a) => a.effect.getTiming().iterations !== Infinity)
          .map((a) => a.finished.catch(() => {})),
      );
      const list = document.querySelector('#transfer-list')?.getBoundingClientRect();
      const clipped = [...document.querySelectorAll('#transfer-list button')].filter((e) => {
        const r = e.getBoundingClientRect();
        return r.width && (r.left < list.left || r.right > list.right);
      });
      return [
        ...clipped,
        ...[
          ...document.querySelectorAll(
            'body,#transfer-widget,#transfer-list,.mp-transfer-tools,.mp-transfer-filters,header',
          ),
        ].filter((e) => e.scrollWidth > e.clientWidth + 2),
      ].map((e) => e.id || e.className);
    });
    if (process.env.BROWSE_SHOTS)
      await page.screenshot({ path: join(process.env.BROWSE_SHOTS, 'drop-' + name + '.png') });
    assert.deepEqual(overflow, []);
  };
  await page.evaluate(async () => {
    const { api } = await import('/src/lib/api.ts');
    await api.auth.register({
      name: '林清',
      email: 'user@example.test',
      password: crypto.randomUUID() + 'Aa1',
    });
  });
  await page.reload({ waitUntil: 'networkidle2' });
  await see('#drop-zone');
  const tree = join(tmp, '春季项目'),
    loose = join(tmp, '交付说明.txt');
  mkdirSync(join(tree, '空白目录', '子目录'), { recursive: true });
  for (const [folder, content] of [
    ['东区', 'East'],
    ['西区', 'West'],
  ]) {
    mkdirSync(join(tree, folder));
    writeFileSync(join(tree, folder, '清单.txt'), content);
  }
  for (let i = 0; i < 103; i++)
    writeFileSync(join(tree, '样本-' + String(i).padStart(3, '0') + '.txt'), 'sample');
  writeFileSync(join(tree, '空文件.txt'), '');
  writeFileSync(loose, 'ready');
  const cdp = await page.createCDPSession();
  const drop = async (files) => {
    const { x, y } = await page.$eval('#drop-zone', (e) => {
      const r = e.getBoundingClientRect();
      return { x: r.left + 70, y: r.top + 127 };
    });
    for (const type of ['dragEnter', 'dragOver', 'drop']) {
      await cdp.send('Input.dispatchDragEvent', {
        type,
        x,
        y,
        data: { items: [], files, dragOperationsMask: 1 },
      });
    }
  };
  const simulateRead = async (fails) =>
    page.evaluate((fails) => {
      const entry = {
        name: '暂停测试',
        isFile: false,
        isDirectory: true,
        createReader() {
          return {
            readEntries(resolve, reject) {
              if (fails) reject(new DOMException('unavailable', 'NotReadableError'));
              else window.completeScan = () => resolve([]);
            },
          };
        },
      };
      const event = new DragEvent('drop', { cancelable: true, bubbles: true });
      Object.defineProperty(event, 'dataTransfer', {
        value: {
          types: ['Files'],
          items: [{ kind: 'file', webkitGetAsEntry: () => entry }],
          files: [],
        },
      });
      document.querySelector('#drop-zone').dispatchEvent(event);
    }, fails);
  await simulateRead(false);
  await see('#cancel-drop-scan');
  await shot('scan');
  await click('#cancel-drop-scan');
  await page.evaluate(() => window.completeScan());
  await simulateRead(false);
  await see('#cancel-drop-scan');
  await click('[data-nav="shares"]');
  await page.waitForSelector('#drag-overlay', { hidden: true });
  await page.evaluate(() => window.completeScan());
  await click('[data-nav="files"]');
  await simulateRead(true);
  await see('::-p-text(读取失败)');
  assert.equal(db.prepare('SELECT count(*) n FROM nodes').get().n, 0);
  const network = (online) =>
    page.evaluate((value) => {
      Object.defineProperty(navigator, 'onLine', { configurable: true, value });
      window.dispatchEvent(new Event(value ? 'online' : 'offline'));
    }, online);
  const waitForCount = async (bucket, count) => {
    await page.waitForFunction(
      (bucket, count) =>
        Number(
          document.querySelector(
            '[data-transfer-filter="' + bucket + '"] .mp-transfer-filter-count',
          )?.textContent,
        ) === count,
      { timeout: 45000 },
      bucket,
      count,
    );
  };
  const nodes = () =>
    db
      .prepare(
        `WITH RECURSIVE dirs(id,path,kind) AS (
   SELECT id,display_name,kind FROM nodes WHERE parent_id='root' AND deleted_at IS NULL
   UNION ALL SELECT n.id,dirs.path||'/'||n.display_name,n.kind FROM nodes n JOIN dirs ON n.parent_id=dirs.id WHERE n.deleted_at IS NULL)
   SELECT id,path,kind FROM dirs`,
      )
      .all();
  const creates = [],
    lookups = [];
  page.on('request', (r) => {
    const u = new URL(r.url());
    if (u.pathname === '/api/v1/browse' && u.searchParams.get('name') === '补充材料')
      lookups.push(u);
    if (u.pathname === '/api/v1/uploads' && r.method() === 'POST')
      creates.push(JSON.parse(r.postData()));
  });
  await network(false);
  await drop([tree, loose]);
  await see('#transfer-search');
  await waitForCount('all', 108);
  await waitForCount('paused', 108);
  assert.equal(nodes().length, 0);
  await shot('queued');
  await page.type('#transfer-search', '清单');
  await waitForCount('all', 2);
  await see('[title="春季项目/东区/清单.txt"]');
  await see('[title="春季项目/西区/清单.txt"]');
  await click('.mp-transfer-tools ::-p-text(暂停)');
  await page.setViewport({ width: 390, height: 844 });
  await shot('paused');
  await network(true);
  await page.waitForFunction(
    () =>
      document.querySelectorAll('#transfer-list [role="status"]').length === 2 &&
      [...document.querySelectorAll('#transfer-list [role="status"]')].every(
        (el) => el.innerText === '已暂停',
      ),
  );
  await click('.mp-transfer-search button');
  await waitForCount('ended', 106);
  await waitForCount('paused', 2);
  await click('[data-transfer-filter="paused"]');
  await click('.mp-transfer-tools ::-p-text(继续)');
  await waitForCount('ended', 108);
  await click('[data-transfer-filter="all"]');
  assert.equal(creates.length, 107);
  const inbox = async () =>
    page.evaluate(async () => {
      const { requestData } = await import('/src/lib/api.ts');
      const [list, count] = await Promise.all([
        requestData('/api/v1/notifications?category=uploads'),
        requestData('/api/v1/notifications/unread'),
      ]);
      return { files: list.map((event) => event.upload_count), unread: count.unread };
    });
  assert.deepEqual(await inbox(), { files: [107], unread: 1 });
  const stored = nodes();
  assert.equal(stored.filter((n) => n.kind === 'file').length, 107);
  assert.equal(stored.filter((n) => n.kind === 'folder').length, 5);
  assert(stored.find((n) => n.path === '春季项目/空白目录/子目录' && n.kind === 'folder'));
  assert(stored.find((n) => n.path === '交付说明.txt'));
  const content = async (path) => {
    const node = stored.find((n) => n.path === path);
    assert(node, path);
    return page.evaluate(async (id) => {
      const response = await fetch('/api/v1/files/' + encodeURIComponent(id) + '/download', {
        credentials: 'include',
      });
      if (!response.ok) throw Error('download ' + response.status);
      return response.text();
    }, node.id);
  };
  assert.equal(await content('春季项目/东区/清单.txt'), 'East');
  assert.equal(await content('春季项目/西区/清单.txt'), 'West');
  assert.equal(await content('春季项目/空文件.txt'), '');
  assert.equal(db.prepare('SELECT quota_reserved_bytes FROM users').get().quota_reserved_bytes, 0);
  await page.type('#transfer-search', '空白目录');
  await waitForCount('all', 1);
  await shot('empty');
  assert(!(await page.$('#transfer-list [role="progressbar"]')));
  console.log(
    '108 items: real Chromium mixed drop, nested duplicate names, empty folder, zero-byte file and filtered pause/resume passed.',
  );
  await click('#transfer-close-btn');
  await page.waitForSelector('#transfer-widget', { hidden: true });
  await click('#header-transfer-btn');
  await see('#transfer-search');
  await waitForCount('all', 1);
  await click('[data-clear-completed]');
  await waitForCount('all', 0);
  await click('.mp-transfer-search button');
  await waitForCount('all', 107);
  await click('[data-clear-completed]');
  await page.waitForSelector('#transfer-widget', { hidden: true });

  // Make an existing target absent from the current listing.
  const extra = join(tmp, '补充材料');
  mkdirSync(join(extra, '忽略'), { recursive: true });
  for (let i = 0; i < 12; i++) writeFileSync(join(extra, '忽略', i + '.txt'), 'ignored');
  for (const name of ['保留1.txt', '保留2.txt']) writeFileSync(join(extra, name), 'keep');
  await page.evaluate(async () => {
    const { api } = await import('/src/lib/api.ts');
    await api.bootstrap();
    await api.files.createFolder({ parent_id: 'root', display_name: '补充材料' });
  });
  await network(false);
  await drop([extra]);
  await waitForCount('all', 14);
  await page.type('#transfer-search', '忽略');
  await waitForCount('all', 12);
  await page.setViewport({ width: 320, height: 568 });
  await click('#transfer-widget [aria-label="第 2 页"]');
  await shot('phone');
  assert.match(await page.$eval('#transfer-title', (e) => e.textContent), /12 \/ 14/);
  await click('#transfer-close-btn');
  await page.waitForSelector('#transfer-widget', { hidden: true });
  await click('#header-transfer-btn');
  await waitForCount('all', 12);
  await click('.mp-transfer-tools ::-p-text(取消匹配项)');
  await waitForCount('all', 0);
  await click('.mp-transfer-search button');
  await waitForCount('all', 2);
  await click('[data-set-locale="en-US"]');
  await page.setViewport({ width: 640, height: 360 });
  await see('#transfer-search[placeholder="Search name or path"]');
  await shot('landscape');
  await network(true);
  await waitForCount('ended', 2);
  assert.equal(creates.length, 109);
  assert.equal(lookups.length, 1);
  assert.deepEqual(await inbox(), { files: [2, 107], unread: 2 });
  assert.deepEqual(
    nodes()
      .map((n) => n.path)
      .filter((path) => path.startsWith('补充材料'))
      .sort(),
    ['补充材料', '补充材料/保留1.txt', '补充材料/保留2.txt'],
  );
  console.log(
    'Scoped clear, mobile reopen, cancel across three pages and single lookup of an existing parent passed.',
  );
  await page.setViewport({ width: 390, height: 844 });
  await click('#transfer-close-btn');
  await click('#mobile-new-btn');
  await see('#mob-act-folder');
  await shot('new');
  await click('#mob-act-folder');
  await see('#folder-name-input[placeholder="For example, Project files"]');
  const storage = await page.$eval('#folder-name-input', (e) => e.closest('form').innerText);
  assert.match(storage, /Automatic/);
  await page.type('#folder-name-input', 'Reference');
  await page.keyboard.press('Enter');
  await page.waitForSelector('#folder-name-input', { hidden: true });
  assert(nodes().find((n) => n.path === 'Reference' && n.kind === 'folder'));
  assert.deepEqual(errors, []);
});
