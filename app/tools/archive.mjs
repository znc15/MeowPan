import assert from 'node:assert/strict';
import { join } from 'node:path';

export async function checkDownload({ page, click }) {
  const ids = await page.evaluate(async () => {
    const { api } = await import('/src/lib/api.ts');
    await api.bootstrap();
    const { id } = await api.files.createFolder({ parent_id: 'root', display_name: '下载样本' });
    const file = await api.uploads.uploadFileResumable(new File(['note'], '随附.txt'), {
      parentId: 'root',
    });
    await api.uploads.uploadFileResumable(new File(['data'], '说明.txt'), { parentId: id });
    return [id, file.id];
  });
  await page.reload({ waitUntil: 'networkidle2' });
  await page.evaluate(() => {
    const saved = (window.savedZips = []);
    window.showSaveFilePicker = async ({ suggestedName }) => ({
      createWritable: async () => {
        const chunks = [];
        return new WritableStream({
          write: (chunk) => chunks.push(chunk),
          close: async () => saved.push([suggestedName, await new Blob(chunks).text()]),
          abort: () => (chunks.length = 0),
        });
      },
    });
    const fetchData = window.fetch;
    let attempt = 0;
    // Cancel a slow stream and interrupt a second response after its headers.
    window.fetch = async (url, opts) => {
      if (!String(url).endsWith('/files/archive') || ++attempt > 2) return fetchData(url, opts);
      const body = new ReadableStream({
        start(controller) {
          controller.enqueue(new Uint8Array([80, 75]));
          if (attempt === 1)
            opts.signal.addEventListener('abort', () => controller.error(opts.signal.reason));
          else setTimeout(() => controller.error(new TypeError('Interrupted')), 60);
        },
      });
      return new Response(body, { headers: { 'Content-Type': 'application/zip' } });
    };
  });
  const folder = '[data-file-id="' + ids[0] + '"]';
  await click(folder + ' [data-action="more"]');
  await click('#context-menu ::-p-text(打包下载)');
  const action = (label) => click('[aria-label="' + label + ' 下载样本.zip"]');
  await action('取消下载');
  await page.waitForSelector('#transfer-list ::-p-text(已取消)');
  await action('重试下载');
  await page.waitForSelector('#transfer-list ::-p-text(压缩包未保存)');
  assert.equal(await page.evaluate(() => window.savedZips.length), 0);
  await action('重试下载');
  await page.waitForFunction(() => window.savedZips.length === 1);
  const [name, zip] = await page.evaluate(() => window.savedZips[0]);
  assert.equal(name, '下载样本.zip');
  assert(zip.startsWith('PK') && zip.includes('下载样本/说明.txt'));
  await action('移除传输项');
  await page.setViewport({ width: 390, height: 844 });
  for (const id of ids) await click('[data-select-id="' + id + '"]');
  assert.equal((await page.$eval('#batch-download-btn', (e) => e.innerText)).trim(), '打包下载');
  await click('#batch-download-btn');
  await page.waitForFunction(() => window.savedZips.length === 2);
  const mixed = await page.evaluate(() => window.savedZips[1][1]);
  assert(mixed.includes('下载样本/说明.txt') && mixed.includes('随附.txt'));
  if (process.env.BROWSE_SHOTS)
    await page.screenshot({ path: join(process.env.BROWSE_SHOTS, 'archive.png') });
  await click('#transfer-close-btn');
  await page.evaluate(() => {
    window.showSaveFilePicker = undefined;
    const original = HTMLAnchorElement.prototype.click;
    HTMLAnchorElement.prototype.click = function () {
      if (this.href.startsWith('blob:')) window.handoff = this.download;
      else original.call(this);
    };
  });
  await click('#batch-download-btn');
  await page.waitForFunction(() => window.handoff === 'MeowPan.zip');
  await page.waitForSelector('#transfer-list ::-p-text(已交给浏览器)');
  console.log(
    'Passed: archive cancel, interrupted stream, retry, mixed downloads and browser save.',
  );
}
