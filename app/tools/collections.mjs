import assert from 'node:assert/strict';
import { join } from 'node:path';

export async function checkCollections({ page, db, uid, click, count }) {
  const stamp = new Date().toISOString();
  db.prepare(
    `INSERT INTO shares(id, owner_id, node_id, token_hash, has_password, views, downloads, created_at, updated_at)
    SELECT id, ?, id, 'fixture-' || id, CAST(substr(id,-5) AS INTEGER) % 2, 2, 1, ?, ? FROM nodes
    WHERE id BETWEEN 'report-00001' AND 'report-00499'`,
  ).run(uid, stamp, stamp);
  db.prepare(
    `UPDATE nodes SET deleted_at=?, deleted_root_id=id, original_parent_id=parent_id
    WHERE id BETWEEN 'report-00501' AND 'report-01000'`,
  ).run(stamp);
  const created = await page.evaluate(async () => {
    const { api } = await import('/src/lib/api.ts');
    await api.bootstrap();
    return (await api.shares.create({ node_id: 'report-00500', auto_password: false })).id;
  });
  const requests = [];
  page.on('request', (r) => {
    const url = new URL(r.url());
    if (r.method() === 'GET' && ['/api/v1/shares', '/api/v1/trash'].includes(url.pathname))
      requests.push(url.searchParams);
  });

  async function mobile(name) {
    await page.setViewport({ width: 390, height: 844 });
    await page.waitForFunction(() =>
      document
        .getAnimations()
        .every((a) => a.effect.getTiming().iterations === Infinity || a.playState !== 'running'),
    );
    assert.equal(
      await page.evaluate(() => {
        const content = document.querySelector('#content-scroll');
        return (
          document.body.scrollWidth <= innerWidth && content.scrollWidth <= content.clientWidth
        );
      }),
      true,
    );
    if (process.env.BROWSE_SHOTS)
      await page.screenshot({ path: join(process.env.BROWSE_SHOTS, name + '.png') });
    await page.setViewport({ width: 1440, height: 900 });
  }

  await click('#sidebar [data-nav="shares"]');
  await count('共 500 条分享');
  await page.waitForSelector('[data-share-actions]');
  assert.equal((await page.$$('[data-share-actions]')).length, 10);
  assert.deepEqual(
    await page.$$eval('#main-content dl dd', (els) => els.map((el) => el.textContent)),
    ['500', '998', '499'],
  );
  await page.waitForSelector('[data-copy-share="' + created + '"]');
  assert.equal(await page.$('[data-copy-share="report-00499"]'), null);
  await mobile('shares');
  await click('.mp-pagination [aria-label="第 50 页"]');
  await page.waitForSelector('[data-share-actions="report-00001"]');
  await click('button[aria-label="提取码"]');
  await click('[role="option"] ::-p-text(提取码保护)');
  await count('共 250 条分享');
  assert.equal(requests.at(-1).get('page'), '1');
  assert.equal(await page.$eval('#badge-shares', (el) => el.textContent), '500');
  await click('button[aria-label="提取码"]');
  await click('[role="option"] ::-p-text(全部外链)');
  await count('共 500 条分享');
  const shareSearch = '[aria-label="搜索分享文件名"]';
  await page.type(shareSearch, '00235');
  await count('共 1 条分享');
  await click('[data-share-actions="report-00235"]');
  await click('#context-menu ::-p-text(撤销分享)');
  await click('#modal-box ::-p-text(确认撤销)');
  await page.waitForSelector('#main-content ::-p-text(已撤销)');
  await click('button[aria-label="分享状态"]');
  await click('[role="option"] ::-p-text(已撤销)');
  await page.focus(shareSearch);
  await page.keyboard.press('Escape');
  await page.waitForFunction(
    () =>
      document.querySelector('[aria-label="搜索分享文件名"]').value === '' &&
      document.querySelector('#main-content dd')?.textContent === '499',
  );
  await count('共 1 条分享');
  assert.equal(requests.at(-1).get('status'), 'revoked');
  assert.equal(requests.at(-1).has('q'), false);

  await click('#sidebar [data-nav="trash"]');
  await count('共 500 项');
  await page.waitForSelector('[data-restore-trash]');
  assert.equal((await page.$$('[data-restore-trash]')).length, 10);
  await mobile('trash');
  await click('#empty-trash-btn');
  await page.waitForSelector('#modal-box ::-p-text(全部 500 项)');
  await click('#modal-box [aria-label="关闭"]');
  await click('input[aria-label="选择 月报-01000.md"]');
  await click('.mp-pagination [aria-label="第 50 页"]');
  await click('input[aria-label="选择 月报-00501.md"]');
  await page.waitForFunction(() =>
    document.querySelector('.mp-trash-page')?.innerText.includes('还原所选 (2)'),
  );
  await click('.mp-trash-page ::-p-text(还原所选)');
  await count('共 498 项');
  assert.equal(
    db.prepare('SELECT COUNT(*) AS n FROM nodes WHERE deleted_at IS NOT NULL').get().n,
    498,
  );
  assert.equal(
    await page.$eval('.mp-pagination [aria-current="page"]', (el) => el.textContent),
    '50',
  );
  await click('input[aria-label="选择 月报-00502.md"]:enabled');
  await page.type('[aria-label="搜索回收站"]', '00503');
  await count('共 1 项');
  assert.equal(await page.$('#empty-trash-btn'), null);
  assert.equal(await page.$('.mp-trash-page ::-p-text(还原所选)'), null);
  await click('[data-restore-trash="report-00503"]');
  await count('共 0 项');
  await page.waitForSelector('#main-content ::-p-text(没有匹配的项目)');
  await click('button[aria-label="清除搜索"]:enabled');
  await count('共 497 项');
  assert(requests.every((q) => Number(q.get('page')) > 0 && q.get('limit') === '10'));
  console.log(
    'Passed: paged collections, filters, global totals, cross-page restore, selection reset and narrow screens.',
  );
}
