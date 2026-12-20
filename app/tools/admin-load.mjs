// After build:web, measure production modules actually requested by a cold admin overview.
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { gzipSync } from 'node:zlib';
import { withTestDrive } from './drive-browser.mjs';

await withTestDrive(async ({ page, browser, apiOrigin, errors }) => {
  await page.evaluate(async () => {
    const { api } = await import('/src/lib/api.ts');
    await api.auth.register({
      email: 'admin@example.test',
      name: 'Admin',
      password: crypto.randomUUID() + 'Aa1',
    });
  });
  const admin = await browser.newPage();
  admin.on('pageerror', (e) => errors.push(e.message));
  await admin.setCacheEnabled(false);
  await admin.setBypassServiceWorker(true);
  await admin.setRequestInterception(true);
  const sizes = new Map();
  admin.on('request', (r) => {
    const u = new URL(r.url());
    if (u.origin !== apiOrigin) return r.abort();
    if (u.pathname.startsWith('/api/')) return r.continue();
    if (u.pathname === '/admin')
      return r.respond({
        contentType: 'text/html; charset=utf-8',
        body: readFileSync('dist/index.html'),
      });
    if (/^\/assets\/[\w.-]+\.(js|css)$/.test(u.pathname)) {
      const body = readFileSync('dist' + u.pathname);
      const js = u.pathname.endsWith('.js');
      if (js)
        sizes.set(u.pathname.split('/').pop(), { raw: body.length, gzip: gzipSync(body).length });
      return r.respond({ contentType: js ? 'text/javascript' : 'text/css', body });
    }
    return r.respond({ status: 204 });
  });
  await admin.goto(apiOrigin + '/admin', { waitUntil: 'networkidle2' });
  await admin.waitForSelector('.adm-stats', { timeout: 9000 });
  const sizesAtOverview = [...sizes.values()];
  const sum = (key) => sizesAtOverview.reduce((n, v) => n + v[key], 0);
  console.log(
    'Overview JS',
    sum('raw'),
    'bytes, gzip',
    sum('gzip'),
    'bytes:',
    [...sizes.keys()].join(', '),
  );
  assert(
    ![...sizes.keys()].some((n) =>
      /^(Billing|Storages|Tasks|Users|Reports|ShareAccess|billingPayments)-/.test(n),
    ),
  );
  const before = new Set(sizes.keys());
  await admin.setViewport({ width: 1366, height: 900 });
  await admin.click('.adm-desktop a[href="/admin/storages"]');
  await admin.waitForSelector('.storage-filters', { timeout: 9000 });
  assert([...sizes.keys()].some((n) => n.startsWith('Storages-') && !before.has(n)));
  assert.deepEqual(errors, []);
});
