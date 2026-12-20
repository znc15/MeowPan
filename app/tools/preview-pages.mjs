// Run from app/ with the local Vite dev server.
import assert from 'node:assert/strict';
import { withTestDrive } from './drive-browser.mjs';
import { join } from 'node:path';

await withTestDrive(async ({ page, db, queries, errors }) => {
  const docs = await page.evaluate(async () => {
    const { api } = await import('/src/lib/api.ts');
    await api.auth.register({
      email: 'viewer@example.test',
      name: '小雨',
      password: crypto.randomUUID() + 'Aa7',
    });
    const items = [];
    for (let i = 1; i <= 29; i++) {
      const name = '策划-' + String(i).padStart(2, '0');
      const file = await api.files.createMarkdown({
        parent_id: 'root',
        name,
        content: '正文 ' + i,
      });
      items.push(file.id);
    }
    return items;
  });
  db.prepare('UPDATE users SET preferences_json=?').run(
    JSON.stringify({
      default_view: 'list',
      page_size: 25,
      default_sort: 'name',
      default_direction: 'asc',
    }),
  );
  await page.reload({ waitUntil: 'networkidle2' });
  const row = (i) => `[data-file-id="${docs[i - 1]}"]`;
  const see = (s) => page.waitForSelector(s, { visible: true });
  await see(row(25));
  assert.equal(await page.$(row(26)), null);
  await page.click(row(25), { clickCount: 2 });
  const position = (i) =>
    page.waitForFunction(
      (n) =>
        document.querySelector('.mp-preview-pager span')?.textContent.trim() === n + ' / 29' &&
        document.querySelector('#preview-title')?.innerText.includes('策划-' + n),
      {},
      i,
    );
  await position(25);
  await page.keyboard.press('ArrowRight');
  await position(26);
  await page.waitForFunction(() =>
    document.querySelector('.mp-preview')?.innerText.includes('正文 26'),
  );
  await page.click('.mp-preview-pager button:first-child');
  await position(25);
  await page.keyboard.press('Escape');
  await page.waitForSelector('.mp-preview', { hidden: true });
  await see(row(25));
  assert.equal(await page.$(row(26)), null);
  assert.equal(queries.filter((q) => q.searchParams.has('preview_only')).length, 3);
  await page.click('#account-btn');
  await see('#acc-go-profile');
  if (process.env.BROWSE_SHOTS)
    await page.screenshot({ path: join(process.env.BROWSE_SHOTS, 'system-menu.png') });
  await page.click('#account-btn');
  await page.click('[data-sidebar-space]');
  await see('[data-space-report]');
  await page.waitForSelector(
    '[data-space-report] [role="progressbar"],[data-space-report] table,[data-space-report] [data-space-item], [data-space-report] button',
  );
  assert.deepEqual(errors, []);
  console.log(
    'Cross-page preview: item 25 to 26, back, correct content and original listing preserved.',
  );
});
