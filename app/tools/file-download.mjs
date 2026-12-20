// Run with Vite from app/. Use a private browser file system as the save destination.
import assert from 'node:assert/strict';
import { join } from 'node:path';
import { withTestDrive } from './drive-browser.mjs';

await withTestDrive(async ({ page, errors }) => {
  const files = await page.evaluate(async () => {
    const { api } = await import('/src/lib/api.ts');
    await api.auth.register({
      email: 'copy@example.test',
      name: '小满',
      password: crypto.randomUUID() + 'Aa7',
    });
    const data = Uint8Array.from({ length: 2 * 1024 * 1024 + 77 }, (_, i) => i % 251);
    const nodes = [];
    for (const name of ['春季画册.bin', '漫游记录.bin', '视频素材.bin']) {
      const n = await api.uploads.uploadFileResumable(new File([data], name), { parentId: 'root' });
      nodes.push({ id: n.id, name: n.display_name, version: n.version, etag: n.etag });
    }
    return nodes;
  });
  await page.reload({ waitUntil: 'networkidle2' });
  const click = async (selector) => {
    await page.waitForSelector(selector, { visible: true });
    await page.click(selector);
  };
  const row = (n) => `[data-download-id="${n.id}"]`;
  const button = (n, action) => `${row(n)} [data-download-action="${action}"]`;
  const control = async (n, action) => click(button(n, action));
  const [a, b, c] = files;
  const start = async (n) => {
    const file = `[data-file-id="${n.id}"]`;
    await page.waitForSelector(file);
    await page.hover(file);
    await click(`[data-action="download"][data-id="${n.id}"]`);
    await page.waitForSelector(row(n));
  };
  await page.evaluate(async () => {
    const root = await navigator.storage.getDirectory();
    const downloads = (window.downloads = {});
    window.showSaveFilePicker = async ({ suggestedName: name }) => {
      const file = await root.getFileHandle(name, { create: true });
      const state = (downloads[name] = { written: 0, aborted: false, closed: false });
      const sink = await file.createWritable();
      return {
        name: file.name,
        createWritable: () =>
          new WritableStream({
            async write(data) {
              await new Promise((resolve) => setTimeout(resolve, 36));
              await sink.write(data);
              state.written += data.byteLength;
            },
            async close() {
              await sink.close();
              const bytes = new Uint8Array(await (await file.getFile()).arrayBuffer());
              state.valid =
                bytes.length === 2 * 1024 * 1024 + 77 && bytes.every((v, i) => v === i % 251);
              state.closed = true;
            },
            async abort() {
              await sink.abort();
              state.aborted = true;
            },
          }),
      };
    };
    window.ranges = [];
    const real = window.fetch;
    window.fetch = async (url, opts) => {
      if (!String(url).endsWith('/download')) return real(url, opts);
      const response = await real(url, opts);
      const { headers, status } = response;
      window.ranges.push({
        url,
        match: opts.headers['If-Match'],
        range: opts.headers.Range,
        status,
      });
      if (!response.ok) return response;
      const breakAt = window.cut;
      window.cut = 0;
      let seen = 0;
      return new Response(
        response.body.pipeThrough(
          new TransformStream({
            transform(chunk, controller) {
              if (breakAt && seen >= breakAt) throw Error('broken connection');
              for (let i = 0; i < chunk.length; i += 32768)
                controller.enqueue(chunk.slice(i, i + 32768));
              seen += chunk.length;
            },
          }),
        ),
        { status, headers },
      );
    };
  });
  const waitState = (n, key) =>
    page.waitForFunction((name, k) => !!window.downloads[name]?.[k], {}, n.name, key);
  const save = async (n) => {
    await waitState(n, 'closed');
    assert(await page.evaluate((name) => window.downloads[name].valid, n.name));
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
    if (process.env.BROWSE_SHOTS)
      await page.screenshot({ path: join(process.env.BROWSE_SHOTS, `download-${name}.png`) });
    assert.deepEqual(
      await page.evaluate(() => {
        const bounds = document.querySelector('#transfer-list').getBoundingClientRect();
        return [
          ...document.querySelectorAll('#transfer-widget,#transfer-list,[data-download-action]'),
        ]
          .filter((el) => {
            const r = el.getBoundingClientRect();
            return el.tagName === 'BUTTON'
              ? r.right > bounds.right || r.left < bounds.left
              : el.clientWidth + 1 < el.scrollWidth;
          })
          .map((el) => el.className);
      }),
      [],
    );
  };
  await start(a);
  await waitState(a, 'written');
  await control(a, 'pause');
  await page.waitForSelector(button(a, 'resume'));
  await start(b);
  await waitState(b, 'written');
  await page.evaluate(() => window.dispatchEvent(new Event('offline')));
  await page.waitForFunction(() =>
    document.querySelector('#transfer-list')?.innerText.includes('等待网络'),
  );
  await page.setViewport({ width: 375, height: 770 });
  await click(row(b) + ' [data-transfer-details]');
  const detail = await page.$eval(row(b) + ' .transfer-detail-panel', (el) => el.innerText);
  assert.ok(detail.includes('文件版本') && detail.includes(b.name));
  assert.ok(!detail.includes('分片大小'));
  await shot('mobile');
  const offset = await page.evaluate((name) => window.downloads[name].written, b.name);
  await page.evaluate(() => window.dispatchEvent(new Event('online')));
  await save(b);
  assert(await page.$(button(a, 'resume')));
  const part = await page.evaluate(() => window.ranges.at(-1));
  assert.equal(part.range, 'bytes=' + offset + '-');
  assert.equal(part.match, '"' + b.version + '"');
  assert.equal(part.status, 206);
  await control(a, 'resume');
  await save(a);
  await page.setViewport({ width: 1366, height: 820 });
  await control(a, 'dismiss');
  await control(b, 'dismiss');
  await page.evaluate(() => (window.cut = 128 * 1024));
  await start(c);
  await page.waitForSelector(button(c, 'retry'));
  const point = await page.evaluate((name) => window.downloads[name].written, c.name);
  assert(point > 0);
  await control(c, 'retry');
  await save(c);
  assert.equal(await page.evaluate(() => window.ranges.at(-1).range), 'bytes=' + point + '-');
  await control(c, 'dismiss');
  await start(b);
  await waitState(b, 'written');
  await control(b, 'cancel');
  await waitState(b, 'aborted');
  await control(b, 'dismiss');
  await start(a);
  await waitState(a, 'written');
  await control(a, 'pause');
  await page.evaluate(async (n) => {
    const { api } = await import('/src/lib/api.ts');
    await api.bootstrap();
    await api.files.patch(n.id, { display_name: '新版画册.bin' }, n.etag);
  }, a);
  await control(a, 'resume');
  await waitState(a, 'aborted');
  assert.equal(await page.evaluate(() => window.ranges.at(-1).status), 412);
  assert.equal(await page.$(button(a, 'retry')), null);
  await shot('conflict');
  await control(a, 'dismiss');
  await page.evaluate(() => {
    window.showSaveFilePicker = undefined;
    const original = HTMLAnchorElement.prototype.click;
    HTMLAnchorElement.prototype.click = function () {
      if (this.href.startsWith('blob:')) window.handoff = this.download;
      else if (this.href.endsWith('/download')) window.nativeDownload = this.href;
      else original.call(this);
    };
  });
  await start(b);
  await page.waitForFunction(() => window.handoff);
  assert.equal(await page.evaluate(() => window.handoff), b.name);
  await page.evaluate(async (n) => {
    const { startDownload } = await import('/src/features/fileDownload.ts');
    await startDownload(
      { ...n, size: 1024 ** 3 },
      () => {
        throw Error('large file buffered');
      },
      false,
      false,
    );
  }, b);
  assert((await page.evaluate(() => window.nativeDownload)).endsWith('/' + b.id + '/download'));
  assert.deepEqual(errors, []);
  console.log(
    'File downloads: OPFS byte comparison, exact range, offline vs pause, retry, abort, stale version and native fallback passed.',
  );
});
