// Run from app/ with Vite on 5183. Each policy targets the isolated test drive.
import assert from 'node:assert/strict';
import { writeFileSync, unlinkSync } from 'node:fs';
import { join } from 'node:path';
import { withTestDrive } from './drive-browser.mjs';

await withTestDrive(async ({ page, tmp, vite, errors }) => {
  const wait = (selector) => page.waitForSelector(selector, { visible: true });
  const click = async (selector) => (await wait(selector)).click();
  const shot = async (name) => {
    if (!process.env.BROWSE_SHOTS) return;
    await page.waitForFunction(() =>
      document
        .getAnimations()
        .every((a) => a.effect.getTiming().iterations === Infinity || a.playState !== 'running'),
    );
    await page.screenshot({ path: join(process.env.BROWSE_SHOTS, 'policies-' + name + '.png') });
  };
  const paths = Array.from({ length: 12 }, (_, i) => join(tmp, 'store-' + i));
  const busy = paths.at(-1);
  writeFileSync(busy, 'occupied', { flag: 'wx' });
  const id = await page.evaluate(async (paths) => {
    const { api } = await import('/src/lib/api.ts');
    await api.auth.register({
      email: 'storage@example.test',
      name: '存储管理',
      password: crypto.randomUUID() + 'A1a',
    });
    for (const [i, endpoint] of paths.entries()) {
      const suffix = String(i).padStart(2, '0');
      await api.admin.createPolicy({
        id: 'disk-' + suffix,
        name: 'archive-' + suffix,
        label: '归档存储 ' + suffix,
        driver: 'local',
        region: '华东',
        endpoint,
        enabled: i !== 2,
        quota_total_bytes: i === 4 ? '0' : '50000000000',
      });
    }
    await api.admin.updatePolicy('pol-local', { quota_total_bytes: '10000000' });
    const upload = await api.uploads.create({
      display_name: '归档.zip',
      parent_id: 'root',
      total_size_bytes: '4000000',
      mime_type: 'application/zip',
    });
    return upload.upload_id;
  }, paths);
  const probes = [];
  page.on('request', (r) => {
    const match = new URL(r.url()).pathname.match(/\/admin\/policies\/([^/]+)\/probe$/);
    if (match) probes.push(match[1]);
  });
  const row = '[data-policy-id=pol-local]';
  const broken = '[data-policy-id=disk-11]';
  const refresh = '.storage-filters [aria-label="刷新"]';
  const search = '.storage-filters input';
  await page.goto(vite + '/admin/storages', { waitUntil: 'networkidle2' });
  await wait(row);
  const usage = () => page.$eval(row + ' .storage-usage', (e) => e.innerText);
  assert.match(await usage(), /4 MB/);
  assert.match(await usage(), /6 MB/);
  assert.equal(probes.length, 0);
  const s3 = '[data-policy-id="pol-s3"]';
  await page.type(search, 'MinIO');
  await wait(s3);
  const mark = s3 + ' .adm-driver-mark';
  assert.equal(await page.$eval(mark, (el) => el.offsetWidth), 24);
  assert.equal(await page.$eval(mark, (el) => el.textContent.trim()), '');
  assert.equal(await page.$$eval(mark + ' svg', (icons) => icons.length), 1);
  assert.equal(await page.$$eval(s3 + ' .storage-identity small', (lines) => lines.length), 1);
  await page.click(search, { clickCount: 3 });
  await page.keyboard.press('Backspace');
  await wait(row);
  await shot('overview');
  await click('.storage-list [aria-label="下一页"]');
  await wait(broken);
  await page.type(search, '华东');
  await wait('[data-policy-id=disk-00]');
  await click('#storage-probe-all');
  await wait('#storage-retry:not([disabled])');
  assert.equal(probes.length, 11);
  assert.equal(new Set(probes).size, 11);
  assert.ok(
    probes.includes('disk-11') && !probes.includes('disk-02') && !probes.includes('pol-local'),
  );
  await click('#storage-show-failed');
  await wait(broken + '[data-health=unhealthy]');
  await page.setViewport({ width: 390, height: 844 });
  await shot('failure');
  unlinkSync(busy);
  await click('#storage-retry');
  await page.waitForFunction(
    () =>
      !document.querySelector('#storage-retry') &&
      !document.querySelector('.storage-progress [aria-busy=true]') &&
      !document.querySelector('[data-health=unhealthy]'),
  );
  assert.equal(probes.length, 12);
  assert.equal(probes.at(-1), 'disk-11');
  await page.reload({ waitUntil: 'networkidle2' });
  await page.type(search, 'disk-11');
  await wait(broken + '[data-health=healthy]');
  await shot('healthy');
  await page.evaluate(async (id) => {
    const { api } = await import('/src/lib/api.ts');
    await api.bootstrap();
    await api.uploads.cancel(id);
    await api.admin.updatePolicy('disk-11', { label: '归档存储（新）' });
  }, id);
  await click(refresh);
  await wait(broken + '[data-health=unknown]');
  await page.click(search, { clickCount: 3 });
  await page.keyboard.press('Backspace');
  await wait(row);
  assert.match(await usage(), /10 MB/);
  assert.doesNotMatch(await usage(), /4 MB/);
  await click('#storage-capacity');
  await click('[role=listbox] ::-p-text(零容量)');
  await wait('[data-policy-id=disk-04] .storage-usage[data-capacity=zero]');
  assert.equal(await page.$$eval('.storage-row', (rows) => rows.length), 1);
  assert.deepEqual(errors, []);
  console.log(
    'Passed: open upload capacity, search across pages, enabled policy checks, failed-only retry, health after reload and reconfiguration, cancellation and zero quota.',
  );
});
