// Run with Vite on 5183. Hold two parts in the browser, not on the API server.
import assert from 'node:assert/strict';
import { join } from 'node:path';
import { withTestDrive } from './drive-browser.mjs';

await withTestDrive(async ({ page, db, errors }) => {
  const folder = await page.evaluate(async () => {
    const { api } = await import('/src/lib/api.ts');
    await api.auth.register({
      email: 'transfer@example.test',
      name: '季夏',
      password: crypto.randomUUID() + 'Aa1',
    });
    await api.admin.updatePolicy('pol-local', {
      options: { chunk_size_mib: 1, parallel_parts: 2, session_ttl_hours: 6 },
    });
    return api.files.createFolder({ parent_id: 'root', display_name: '旅行视频' });
  });
  await page.reload({ waitUntil: 'networkidle2' });
  const click = async (selector, options) => {
    await page.waitForSelector(selector, { visible: true });
    await page.click(selector, options);
  };
  await click('[data-file-id="' + folder.id + '"]', { clickCount: 2 });
  await page.waitForFunction(() =>
    document.querySelector('#breadcrumb-bar').innerText.includes('旅行视频'),
  );
  await page.evaluate(() => {
    const real = window.fetch;
    const hold = new Promise((resolve) => {
      window.sendRest = resolve;
    });
    window.parts = [];
    window.fetch = async (url, init) => {
      const part = String(url).match(/\/parts\/(\d+)$/);
      if (part && init?.method === 'PUT') {
        window.parts.push(+part[1]);
        if (+part[1] > 1) await hold;
      }
      return real(url, init);
    };
    const input = document.querySelector('#hidden-file-input');
    const data = new DataTransfer();
    data.items.add(
      new File([new Uint8Array(5 * 1024 * 1024)], 'Astra-6.3-4K60.mp4', { type: 'video/mp4' }),
    );
    input.files = data.files;
    input.dispatchEvent(new Event('change', { bubbles: true }));
  });
  const widget = '#transfer-widget';
  const panel = '.transfer-detail-panel';
  const shot = async (name) => {
    await page.evaluate(() =>
      Promise.all(
        document
          .getAnimations()
          .filter((a) => a.effect.getTiming().iterations !== Infinity)
          .map((a) => a.finished.catch(() => {})),
      ),
    );
    assert(await page.$eval(widget, (el) => el.scrollWidth <= el.clientWidth + 1));
    const bounds = await page.$eval(widget, (el) => el.getBoundingClientRect().toJSON());
    assert(bounds.left >= 0 && bounds.right <= page.viewport().width);
    if (process.env.BROWSE_SHOTS) {
      const { x, y, width, height } = bounds;
      await page.screenshot({
        path: join(process.env.BROWSE_SHOTS, name + '.png'),
        clip: { x, y, width, height },
        captureBeyondViewport: false,
      });
    }
  };
  await page.waitForFunction(() =>
    document.querySelector('[data-transfer-parts]')?.textContent.includes('1/5'),
  );
  assert.deepEqual(await page.evaluate(() => window.parts), [1, 2, 3]);
  await shot('summary');
  await click('[data-transfer-details]');
  await page.waitForSelector(panel, { visible: true });
  const info = await page.$$eval(panel + ' dl div', (fields) =>
    Object.fromEntries(fields.map((el) => [el.firstChild.textContent, el.lastChild.textContent])),
  );
  assert.equal(info['分片大小'], '1 MiB');
  assert.equal(info['并发上限'], '2');
  assert.equal(info['目标目录'], '我的文件 / 旅行视频');
  assert.equal(info['存储策略'], '本地存储 NVMe SSD');
  const session = db.prepare('SELECT created_at, expires_at FROM upload_sessions').get();
  assert.ok(
    Math.abs(Date.parse(session.expires_at) - Date.parse(session.created_at) - 6 * 3600000) < 1000,
  );
  await shot('details');
  await page.setViewport({ width: 375, height: 760 });
  await shot('mobile');
  await page.setViewport({ width: 1280, height: 840 });
  await click('[data-crumb="root"]');
  await page.waitForSelector('[data-file-id="' + folder.id + '"]');
  assert.ok((await page.$eval(panel, (el) => el.innerText)).includes('旅行视频'));
  await page.evaluate(() => window.sendRest());
  await page.waitForSelector('.transfer-locate');
  assert.equal(
    await page.$eval('[data-transfer-parts]', (el) => el.textContent.trim()),
    '分片 5/5',
  );
  assert.ok(!(await page.$eval(panel, (el) => el.innerText)).includes('续传截止'));
  const file = db.prepare("SELECT id FROM nodes WHERE kind='file'").get();
  await click('.transfer-locate');
  await page.waitForSelector('[data-file-id="' + file.id + '"]', { visible: true });
  assert.deepEqual(errors, []);
  console.log(
    'Upload details: policy, part limit, expiry, destination after navigation and file location passed.',
  );
});
