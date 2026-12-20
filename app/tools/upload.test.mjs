// Run via TestUploadBrowser. The Go harness provides isolated SQLite and local storage.
import assert from 'node:assert/strict';
import puppeteer from 'puppeteer-core';

const origin = process.argv[2];
assert.match(origin, /^http:\/\/127\.0\.0\.1:\d+$/);
const browser = await puppeteer.launch({
  executablePath:
    process.env.CHROME_PATH || 'C:/Program Files/Google/Chrome/Application/chrome.exe',
  headless: true,
});
const page = await browser.newPage();
page.setDefaultTimeout(10000);
page.setDefaultNavigationTimeout(45000);
page.on('pageerror', (e) => console.error(e.message));
await page.setViewport({ width: 1280, height: 800 });

try {
  await page.evaluateOnNewDocument(() => {
    // Keep this page on the module versions it loaded, even during another Vite edit.
    const Socket = window.WebSocket;
    window.WebSocket = class extends Socket {
      constructor(url, protocols) {
        super(url, protocols);
        if (protocols === 'vite-hmr')
          this.addEventListener('message', (e) => e.stopImmediatePropagation());
      }
    };
    const real = window.fetch.bind(window);
    const otherAccount = location.search === '?second';
    const user = {
      id: otherAccount ? 'usr-b' : 'usr-a',
      name: '测试用户',
      email: 'upload@example.test',
      role: 'user',
      quota_limit_bytes: '500000',
      quota_used_bytes: '0',
      quota_reserved_bytes: '0',
      preferences: otherAccount ? { locale: 'en-US', upload_slots: 1 } : { locale: 'zh-CN' },
      created_at: '2026-01-01T00:00:00Z',
    };
    const policies = [
      {
        id: 'pol-local',
        name: 'local',
        label: '本地存储',
        driver: 'local',
        is_default: true,
        enabled: true,
        quota_total_bytes: '500000',
      },
      {
        id: 'bucket',
        name: 'r2',
        label: '对象存储',
        driver: 'r2',
        enabled: true,
        quota_total_bytes: '32',
      },
    ];
    const setup = {
      user,
      authenticated: true,
      features: {},
      policies,
      csrf_token: 'test',
      brand: 'MeowPan',
    };
    const ok = (data) => Response.json({ data, page: { has_more: false, next_cursor: null } });
    const trace = (window.trace = {
      creates: [],
      parts: [],
      batches: [],
      ids: {},
      active: 0,
      peak: 0,
      direct: [],
      deleted: [],
      held: [],
    });
    const blocked = new Set([
      'retry.txt',
      'reload.txt',
      'disconnect.txt',
      'remove.txt',
      'fail-a.txt',
      'fail-b.txt',
    ]);
    const hold = new Set(['pause-one.txt', 'pause-two.txt', 'pause-cancel.txt', 'pause-owner.txt']);
    const writes = new Map();
    window.fetch = async (url, options = {}) => {
      const path = new URL(url, location.href).pathname;
      if (new URL(url, location.href).searchParams.has('X-Amz-Signature')) {
        trace.direct.push([
          options.credentials,
          options.body.size,
          Object.keys(options.headers || {}).length,
        ]);
        if (trace.direct.length === 2) throw new TypeError('bucket CORS');
        return real(url, options);
      }
      if (!path.startsWith('/api/')) return real(url, options);
      if (path.endsWith('/bootstrap') || path.endsWith('/auth/me')) return ok(setup);
      if (path.endsWith('/policies')) return ok(policies);
      if (path.endsWith('/workspace/counts')) return ok({ shares: 0, trash: 0 });
      if (path.endsWith('/jobs'))
        return ok({
          items: [],
          counts: { all: 0, active: 0, completed: 0, failed: 0 },
          total: 0,
          page: 1,
          limit: 10,
          total_pages: 0,
        });
      if (
        path.endsWith('/folders') ||
        (path.endsWith('/browse') && new URL(url, location.href).searchParams.has('name'))
      )
        return real(url, options);
      if (!path.startsWith('/api/v1/uploads')) return ok([]);
      options.headers['X-Test-User'] = user.id;
      if (path.endsWith('/complete')) trace.batches.push(options.headers['X-Upload-Batch']);
      if (path.endsWith('/uploads')) {
        const body = JSON.parse(options.body);
        const name = body.display_name;
        trace.creates.push(body);
        const res = await real(url, options);
        if (!res.ok) return res;
        const { data } = await res.json();
        trace.ids[data.upload_id] = name;
        if (name === 'lost.txt') throw new TypeError('lost create reply');
        if (name === 'cancel.txt' || name === 'pause-create.txt')
          await new Promise((resolve) => {
            window.finishCreate = resolve;
          });
        return ok(data);
      }
      const [, id, part] = path.match(/uploads\/([^/]+)(?:\/parts\/(\d+)(?:\/(\w+))?)?$/) ?? [];
      const name = trace.ids[id];
      if (options.method === 'DELETE') {
        trace.deleted.push(id);
        return real(url, options);
      }
      if (options.method === 'PUT') {
        trace.parts.push([name, part]);
        trace.peak = Math.max(trace.peak, ++trace.active);
        try {
          if (part === '2' && hold.delete(name)) {
            options.headers['X-Hold-Part'] = '1';
            const response = await real(url, options);
            trace.held.push(name);
            return response;
          }
          if (part === '2' && blocked.delete(name)) {
            // Let both adjacent parts reach the server before the connection drops.
            await Promise.resolve();
            await Promise.all([writes.get(id + '/1'), writes.get(id + '/3')]);
            if (name === 'disconnect.txt') {
              Object.defineProperty(navigator, 'onLine', { configurable: true, value: false });
              window.dispatchEvent(new Event('offline'));
            }
            return Response.json(
              { error: { code: 'STORAGE_UNAVAILABLE', message: '分片上传中断', retryable: true } },
              { status: 503 },
            );
          }
          const request = real(url, options);
          writes.set(id + '/' + part, request);
          return await request;
        } finally {
          trace.active--;
        }
      }
      return real(url, options);
    };
  });
  const upload = async (...names) => {
    await page.waitForSelector('#hidden-file-input');
    await page.$eval(
      '#hidden-file-input',
      (input, names) => {
        const dt = new DataTransfer();
        for (const name of names)
          dt.items.add(
            new File(
              ['direct.txt', 'fallback.txt'].includes(name)
                ? ['abc']
                : ['a'.repeat(1024), 'b'.repeat(1024), 'c'.repeat(1024)],
              name,
              {
                type: 'text/plain',
                lastModified: 1728000000000,
              },
            ),
          );
        input.files = dt.files;
        input.dispatchEvent(new Event('change', { bubbles: true }));
      },
      names,
    );
  };
  const rowText = (name, text) =>
    page.waitForFunction(
      (name, text) =>
        [...document.querySelectorAll('#transfer-list > div')].some(
          (row) => row.textContent.includes(name) && row.textContent.includes(text),
        ),
      {},
      name,
      text,
    );
  const click = (action, name) => page.click('button[aria-label="' + action + ' ' + name + '"]');
  const batch = (action) => page.click('.mp-transfer-tools button::-p-text(' + action + ')');
  const reserved = async () => Number(await (await fetch(origin + '/test/reserved')).text());
  const expectHeld = async (name, timeLabel = '剩余') => {
    await page.waitForFunction((name) => trace.held.includes(name), {}, name);
    await rowText(name, '67%');
    await rowText(name, 'B/s');
    await rowText(name, timeLabel);
  };
  const network = (online) =>
    page.evaluate((online) => {
      Object.defineProperty(navigator, 'onLine', { configurable: true, value: online });
      window.dispatchEvent(new Event(online ? 'online' : 'offline'));
    }, online);
  const parts = async () =>
    page.evaluate(() =>
      window.trace.parts
        .map(([, n]) => n)
        .sort()
        .join(''),
    );
  await page.goto(origin + '/files', { waitUntil: 'domcontentloaded' });
  await upload('pause-one.txt');
  await expectHeld('pause-one.txt');
  await click('详情', 'pause-one.txt');
  await rowText('pause-one.txt', '分片 2/3');
  const details = () => page.$eval('.transfer-detail-panel:not([hidden])', (e) => e.innerText);
  const active = await details();
  for (const field of [
    '我的文件',
    '本地存储',
    '服务器中转',
    '分片大小',
    '并发上限',
    '传输用时',
    '续传截止',
  ]) {
    assert.ok(active.includes(field), field);
  }
  await click('暂停上传', 'pause-one.txt');
  await rowText('pause-one.txt', '已暂停');
  assert.doesNotMatch(await page.$eval('#transfer-list', (el) => el.textContent), /剩余|B\/s/);
  await network(false);
  await network(true);
  await rowText('pause-one.txt', '已暂停');
  assert.equal(await reserved(), 3072);
  await click('继续上传', 'pause-one.txt');
  await rowText('pause-one.txt', '100%');
  await rowText('pause-one.txt', '分片 3/3');
  assert.doesNotMatch(await details(), /续传截止/);
  await click('详情', 'pause-one.txt');
  assert.equal(await parts(), '1223');
  assert.equal(await reserved(), 0);

  // The original POST still owns the slot and the reservation until it returns.
  await upload('pause-create.txt');
  await page.waitForFunction(() => window.finishCreate);
  await click('暂停上传', 'pause-create.txt');
  await click('继续上传', 'pause-create.txt');
  await page.evaluate(() => window.finishCreate());
  await rowText('pause-create.txt', '100%');
  assert.equal(await page.evaluate(() => trace.creates.length), 2);

  await page.setViewport({ width: 390, height: 844 });
  await upload(
    'pause-two.txt',
    'pause-cancel.txt',
    'queued.txt',
    'fail-a.txt',
    'extra.txt',
    'fail-b.txt',
  );
  await expectHeld('pause-two.txt');
  await expectHeld('pause-cancel.txt');
  await rowText('queued.txt', '排队中');
  await batch('全部暂停');
  await rowText('queued.txt', '已暂停');
  await page.waitForFunction(() =>
    document.querySelector('#transfer-title').textContent.includes('(6)'),
  );
  assert.equal(await page.evaluate(() => trace.creates.length), 4);
  assert.equal(await reserved(), 6144);
  await network(false);
  await click('取消上传', 'pause-cancel.txt');
  await rowText('pause-cancel.txt', '联网后取消上传');
  await click('继续上传', 'pause-two.txt');
  await rowText('pause-two.txt', '联网后自动续传');
  await click('暂停上传', 'pause-two.txt');
  await network(true);
  await rowText('pause-cancel.txt', '已取消');
  await rowText('pause-two.txt', '已暂停');
  assert.equal(await reserved(), 3072);
  await batch('全部继续');
  await rowText('pause-two.txt', '100%');
  await rowText('fail-a.txt', '分片上传中断');
  await rowText('extra.txt', '100%');
  await page.waitForFunction(() =>
    document.querySelector('#transfer-title').textContent.includes('失败 (2)'),
  );
  assert.equal(await reserved(), 6144);
  await batch('清除已完成');
  await rowText('fail-b.txt', '分片上传中断');
  assert.equal(await page.$$eval('.mp-transfer-item', (items) => items.length), 3);
  await batch('重试失败项');
  await rowText('fail-a.txt', '100%');
  await rowText('fail-b.txt', '100%');
  await rowText('pause-cancel.txt', '已取消');
  const batchTrace = await page.evaluate(() => trace);
  assert.equal(batchTrace.creates.length, 8);
  assert.equal(batchTrace.deleted.length, 1);
  for (const name of ['pause-two.txt', 'fail-a.txt', 'fail-b.txt']) {
    assert.equal(
      batchTrace.parts
        .filter(([item]) => item === name)
        .map(([, n]) => n)
        .sort()
        .join(''),
      '1223',
    );
  }
  assert.equal(await reserved(), 0);
  await batch('清除已完成');
  await rowText('pause-cancel.txt', '已取消');
  assert.equal(await page.$$eval('.mp-transfer-item', (items) => items.length), 1);

  // A different account selecting the same source in this tab creates its own session.
  await upload('pause-owner.txt');
  await expectHeld('pause-owner.txt');
  await click('暂停上传', 'pause-owner.txt');
  await page.goto(origin + '/files?second', { waitUntil: 'domcontentloaded' });
  await upload('pause-owner.txt', 'next.txt');
  await expectHeld('pause-owner.txt', 'left');
  await rowText('next.txt', 'Queued');
  assert.equal(await parts(), '123');
  await click('Pause upload', 'pause-owner.txt');
  await rowText('next.txt', 'Done');
  await rowText('pause-owner.txt', 'Paused');
  await click('Resume upload', 'pause-owner.txt');
  await rowText('pause-owner.txt', 'Done');
  assert.equal(await parts(), '1122233');
  assert.equal(await reserved(), 3072);
  await page.goto(origin + '/files', { waitUntil: 'domcontentloaded' });
  await upload('pause-owner.txt');
  await rowText('pause-owner.txt', '100%');
  assert.equal(await parts(), '2');
  assert.equal(await reserved(), 0);
  await page.setViewport({ width: 1280, height: 800 });
  await page.reload({ waitUntil: 'domcontentloaded' });
  await upload('retry.txt');
  await rowText('retry.txt', '分片上传中断');
  assert.equal(await parts(), '123');
  assert.equal(await page.evaluate(() => window.trace.peak), 3);
  assert.equal(await page.evaluate(() => window.trace.creates[0].policy_id), undefined);
  if (process.env.UPLOAD_SCREENSHOT)
    await (await page.$('#transfer-widget')).screenshot({ path: process.env.UPLOAD_SCREENSHOT });
  await click('重试上传', 'retry.txt');
  await rowText('retry.txt', '100%');
  assert.equal(await parts(), '1223');
  assert.equal(await page.evaluate(() => window.trace.creates.length), 1);

  await upload('reload.txt', 'sibling.txt');
  await rowText('reload.txt', '分片上传中断');
  await rowText('sibling.txt', '100%');
  const originalBatch = await page.evaluate(() => window.trace.batches.at(-1));
  assert.ok(originalBatch);
  await page.reload({ waitUntil: 'domcontentloaded' });
  await upload('reload.txt');
  await rowText('reload.txt', '100%');
  assert.equal(await page.evaluate(() => window.trace.batches[0]), originalBatch);
  assert.equal(await parts(), '2');
  assert.equal(await page.evaluate(() => window.trace.creates.length), 0);

  await upload('disconnect.txt');
  await rowText('disconnect.txt', '联网后自动续传');
  await page.evaluate(() => window.__shot({ overlay: 'auth' }));
  await page.waitForSelector('#transfer-widget', { hidden: true });
  await page.evaluate(() => {
    delete navigator.onLine;
    window.dispatchEvent(new Event('online'));
    window.__shot({ overlay: null });
  });
  await rowText('disconnect.txt', '100%');
  assert.deepEqual(
    await page.evaluate(() =>
      trace.parts
        .filter(([name]) => name === 'disconnect.txt')
        .map(([, n]) => n)
        .sort(),
    ),
    ['1', '2', '2', '3'],
  );

  await upload('remove.txt', 'cancel.txt', 'lost.txt');
  await rowText('remove.txt', '分片上传中断');
  await rowText('lost.txt', '网络连接中断');
  await page.waitForFunction(() => window.finishCreate);
  await click('取消上传', 'cancel.txt');
  await page.evaluate(() => window.finishCreate());
  await rowText('cancel.txt', '已取消');
  await click('移除传输项', 'remove.txt');
  await click('移除传输项', 'lost.txt');
  await page.waitForFunction(
    () => !/(remove|lost)\.txt/.test(document.querySelector('#transfer-list').textContent),
  );
  assert.equal(await page.evaluate(() => window.trace.deleted.length), 3);
  await page.$eval('#hidden-directory-input', (input) => {
    const dt = new DataTransfer();
    const file = new File(['abc'], 'child.txt', { type: 'text/plain' });
    Object.defineProperty(file, 'webkitRelativePath', { value: '已有目录/child.txt' });
    dt.items.add(file);
    input.files = dt.files;
    input.dispatchEvent(new Event('change', { bubbles: true }));
  });
  await rowText('已有目录/child.txt', '100%');
  await page.click('#policy-dropdown-btn');
  await page.click('#policy-dropdown-menu button:last-child');
  await page.waitForFunction(
    () => document.querySelector('#policy-current-label').textContent === '对象存储',
  );
  await upload('direct.txt');
  await rowText('direct.txt', '100%');
  await click('详情', 'direct.txt');
  assert.match(await details(), /浏览器直传/);
  await click('详情', 'direct.txt');
  await upload('fallback.txt');
  await rowText('fallback.txt', '100%');
  await click('详情', 'fallback.txt');
  assert.match(await details(), /已切换为中转/);
  const { direct, parts: puts, creates } = await page.evaluate(() => window.trace);
  assert.deepEqual(direct, [
    ['omit', 3, 0],
    ['omit', 3, 0],
  ]);
  assert.deepEqual(
    creates.slice(-2).map((c) => c.policy_id),
    ['bucket', 'bucket'],
  );
  assert.deepEqual(
    puts.filter(([name]) => ['direct.txt', 'fallback.txt'].includes(name)),
    [['fallback.txt', '1']],
  );
  console.log(
    'Verified pause, batch actions, quota, account isolation, retry, reload, reconnect, proxy fallback and cancellation.',
  );
} catch (err) {
  console.error(
    await page.evaluate(() => document.body.innerText.slice(-600)).catch(() => page.url()),
  );
  throw err;
} finally {
  await browser.close();
}
