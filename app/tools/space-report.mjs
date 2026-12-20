// Run from app/ with Vite on localhost:5183.
import assert from 'node:assert/strict';
import { mkdirSync } from 'node:fs';
import { join } from 'node:path';
import { withTestDrive } from './drive-browser.mjs';

const fmtSize = (raw) => {
  let value = Number(raw) || 0;
  let unit = 0;
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  while (value >= 1000 && unit < units.length - 1) {
    value /= 1000;
    unit++;
  }
  return `${new Intl.NumberFormat('zh-CN', { maximumFractionDigits: 2 }).format(value)} ${units[unit]}`;
};

await withTestDrive(async ({ page, db, errors }) => {
  const shots = process.env.BROWSE_SHOTS;
  if (shots) mkdirSync(shots, { recursive: true });
  const reportRequests = [];
  page.on('request', (request) => {
    const url = new URL(request.url());
    if (url.pathname === '/api/v1/auth/me/space-report')
      reportRequests.push(Object.fromEntries(url.searchParams));
  });
  const show = (selector) => page.waitForSelector(selector, { visible: true });
  const hide = (selector) => page.waitForSelector(selector, { hidden: true });
  const click = async (selector) => {
    await show(selector);
    await page.click(selector);
  };
  const shot = async (name) => {
    await page.evaluate(async () => {
      await document.fonts.ready;
      await Promise.all(
        document
          .getAnimations()
          .filter((a) => a.effect.getTiming().iterations !== Infinity)
          .map((a) => a.finished.catch(() => {})),
      );
    });
    if (shots) await page.screenshot({ path: join(shots, 'space-' + name + '.png') });
  };
  const noOverflow = async () => {
    const bad = await page.evaluate(() => {
      const targets = [
        ...document.querySelectorAll(
          '#modal-box, .mp-space-report, .sr-overview, .sr-tools, .sr-list, .sr-row, .sr-detail, .sr-selection, .sr-confirm',
        ),
      ];
      return {
        boxes: targets
          .filter((el) => el.getClientRects().length && el.scrollWidth > el.clientWidth + 1)
          .map((el) => [el.className, el.clientWidth, el.scrollWidth]),
        page: document.documentElement.scrollWidth > innerWidth + 1,
      };
    });
    assert.deepEqual(bad.boxes, []);
    assert.equal(bad.page, false);
  };
  const noTinyText = async () => {
    const tiny = await page.evaluate(() =>
      [...document.querySelectorAll('[data-space-report] *, .sr-confirm *')]
        .filter((el) => {
          if (!el.getClientRects().length) return false;
          if (![...el.childNodes].some((n) => n.nodeType === 3 && n.textContent.trim()))
            return false;
          return parseFloat(getComputedStyle(el).fontSize) < 12;
        })
        .map((el) => [el.className, getComputedStyle(el).fontSize, el.textContent.slice(0, 30)]),
    );
    assert.deepEqual(tiny, []);
  };
  const rowIds = () =>
    page.$$eval('[data-space-item]', (els) => els.map((el) => el.dataset.spaceItem));
  const deletedAt = (id) =>
    db.prepare('SELECT deleted_at FROM nodes WHERE id=?').get(id).deleted_at;
  const getReport = (view, pageNo = 1, q = '') =>
    page.evaluate(
      async ({ view, pageNo, q }) => {
        const { requestData } = await import('/src/lib/api.ts');
        const params = new URLSearchParams({
          view,
          page: String(pageNo),
          limit: '10',
        });
        if (q) params.set('q', q);
        return requestData('/api/v1/auth/me/space-report?' + params.toString(), {});
      },
      { view, pageNo, q },
    );
  const mount = async () => {
    const desktopSidebar = await page
      .$eval('#sidebar', (el) => getComputedStyle(el).display !== 'none')
      .catch(() => false);
    if (desktopSidebar) {
      await click('[data-sidebar-space]');
    } else {
      await click('#mobile-bottom-nav [data-nav="profile"]');
      await click('[data-profile-space]');
    }
    await show('[data-space-report]');
    await page.waitForFunction(() => document.querySelectorAll('[data-space-item]').length > 0);
  };

  const seeded = await page.evaluate(async () => {
    const { api, requestData } = await import('/src/lib/api.ts');
    const { user } = await api.auth.register({
      name: '林清',
      email: 'space@example.test',
      password: crypto.randomUUID() + 'Aa1',
    });
    const folder = await api.files.createFolder({ parent_id: 'root', display_name: '资料' });
    const upload = (name, content, parentId = 'root', resolution) => {
      const blob =
        content instanceof Uint8Array
          ? new Blob([content])
          : new Blob([content], { type: 'text/plain' });
      return api.uploads.uploadFileResumable(new File([blob], name), {
        parentId,
        resolution,
      });
    };
    const main = await upload('主文件.bin', new Uint8Array(5 * 1024 * 1024), folder.id);
    const large = [];
    for (let i = 0; i < 12; i++) {
      large.push(
        await upload(`大文件-${String(i + 1).padStart(2, '0')}.txt`, 'L'.repeat(80 + i * 13)),
      );
    }
    const duplicateIds = [];
    for (let i = 0; i < 12; i++) {
      duplicateIds.push(
        await upload(
          `重复-${String(i + 1).padStart(2, '0')}.txt`,
          'same-duplicate-content:' + 'x'.repeat(400),
        ),
      );
    }
    const pairIds = [];
    for (const suffix of ['A', 'B']) {
      pairIds.push(
        await upload(`成对-${suffix}.txt`, 'paired-duplicate-content:' + 'y'.repeat(300)),
      );
    }
    const versions = [];
    for (let i = 0; i < 11; i++) {
      const name = `版本-${String(i + 1).padStart(2, '0')}.txt`;
      const first = await upload(name, `version-one-${i}-` + 'a'.repeat(50 + i));
      const replaced = await upload(name, `version-two-${i}-` + 'b'.repeat(260 + i), 'root', {
        conflict: 'replace',
        target_id: first.id,
        target_version: first.version,
      });
      versions.push(replaced);
    }
    const trashed = await upload('已移入回收站.txt', 'trashed-content-' + 'z'.repeat(120));
    await api.files.trash(trashed.id);
    await api.uploads.create({
      parent_id: 'root',
      display_name: '待上传.bin',
      total_size_bytes: '777777',
      mime_type: 'application/octet-stream',
    });
    const report = (view, pageNo = 1, q = '') =>
      requestData(
        '/api/v1/auth/me/space-report?' +
          new URLSearchParams({
            view,
            page: String(pageNo),
            limit: '10',
            ...(q ? { q } : {}),
          }).toString(),
        {},
      );
    const largePage = await report('large');
    const duplicatePage = await report('duplicates');
    const versionPage = await report('versions');
    return {
      uid: user.id,
      mainId: main.id,
      folderId: folder.id,
      duplicateIds: duplicateIds.map((node) => node.id),
      pairIds: pairIds.map((node) => node.id),
      versionIds: versions.map((node) => node.id),
      trashedId: trashed.id,
      largePage,
      duplicatePage,
      versionPage,
    };
  });

  const { summary } = seeded.largePage;
  assert.equal(typeof summary.active_bytes, 'string');
  assert.equal(typeof summary.trash_bytes, 'string');
  assert.equal(typeof summary.history_bytes, 'string');
  assert.equal(typeof summary.reserved_bytes, 'string');
  assert.equal(typeof summary.quota_used_bytes, 'string');
  assert.equal(typeof summary.quota_limit_bytes, 'string');
  assert.equal(typeof summary.duplicate_bytes, 'string');
  assert.equal(typeof summary.duplicate_groups, 'number');
  assert.ok(Number(summary.active_bytes) > 5 * 1024 * 1024);
  assert.ok(Number(summary.trash_bytes) > 0);
  assert.ok(Number(summary.history_bytes) > 0);
  assert.equal(Number(summary.reserved_bytes), 777777);
  assert.ok(Number(summary.duplicate_bytes) > 0);
  assert.equal(summary.duplicate_groups, 2);
  assert.ok(Array.isArray(summary.types) && summary.types.length > 0);
  for (const type of summary.types) {
    assert.equal(typeof type.file_type, 'string');
    assert.equal(typeof type.bytes, 'string');
    assert.ok(Number.isInteger(type.count));
  }
  assert.equal(seeded.largePage.items.length, 10);
  assert.equal(seeded.largePage.page, 1);
  assert.equal(typeof seeded.largePage.total, 'number');
  assert.equal(typeof seeded.largePage.pages, 'number');
  assert.ok(seeded.largePage.pages > 1);

  await page.reload({ waitUntil: 'networkidle2' });
  await mount();
  await shot('desktop-overview');
  await noOverflow();

  await show('[data-space-legend="active"]');
  for (const key of ['active', 'trash', 'history', 'reserved', 'remaining']) {
    assert.ok(await page.$(`[data-space-legend="${key}"]`), 'legend ' + key);
  }
  for (const key of ['active', 'trash', 'history', 'reserved']) {
    if (Number(summary[key + '_bytes']) > 0) {
      assert.ok(await page.$(`.sr-seg[data-segment="${key}"]`), 'bar ' + key);
    }
  }
  const usedText = await page.$eval('.sr-used-value', (el) =>
    el.textContent.replace(/\s+/g, ' ').trim(),
  );
  assert.ok(usedText.includes(fmtSize(summary.quota_used_bytes)), usedText);
  assert.ok(usedText.includes(fmtSize(summary.quota_limit_bytes)), usedText);
  assert.match(await page.$eval('[data-space-duplicate-note]', (el) => el.textContent), /2 组/);
  assert.match(
    await page.$eval('.sr-cap-notes', (el) => el.textContent),
    /移入回收站不会直接释放配额/,
  );
  assert.equal((await page.$$('[data-space-type]')).length, summary.types.length);

  assert.deepEqual(
    await rowIds(),
    seeded.largePage.items.map((item) => item.id),
  );
  const firstSize = Number(await page.$eval('[data-space-item]', (el) => el.dataset.sizeBytes));
  assert.equal(firstSize, Number(seeded.largePage.items[0].size_bytes));
  assert.ok(firstSize >= 5 * 1024 * 1024);

  await click('.mp-space-report [aria-label="下一页"]');
  await show('.mp-space-report [aria-label="第 2 页"][aria-current="page"]');
  const largePage2 = await getReport('large', 2);
  await page.waitForFunction(
    (ids) => {
      const now = [...document.querySelectorAll('[data-space-item]')].map(
        (el) => el.dataset.spaceItem,
      );
      return ids.length === now.length && ids.every((id, index) => id === now[index]);
    },
    {},
    largePage2.items.map((item) => item.id),
  );
  await click('.mp-space-report [aria-label="上一页"]');
  await show('.mp-space-report [aria-label="第 1 页"][aria-current="page"]');

  await page.type('[data-space-search]', '主文件');
  await page.waitForFunction(
    (id) =>
      document.querySelectorAll('[data-space-item]').length === 1 &&
      document.querySelector('[data-space-item]')?.dataset.spaceItem === id,
    {},
    seeded.mainId,
  );
  await page.waitForFunction(() =>
    [...document.querySelectorAll('.sr-item-meta')].some((el) => el.textContent.includes('资料')),
  );
  const lastLargeQuery = reportRequests.filter((entry) => entry.view === 'large').at(-1);
  assert.equal(lastLargeQuery.q, '主文件');
  assert.equal(lastLargeQuery.page, '1');
  assert.equal(lastLargeQuery.limit, '10');
  await click('[data-space-clear-search]');
  await page.waitForFunction(() => document.querySelectorAll('[data-space-item]').length === 10);

  // Duplicates: keeper is protected, selection starts empty, cleanup requires confirmation.
  await click('[data-space-view="duplicates"]');
  await page.waitForFunction(
    () =>
      document.querySelector('[data-space-view="duplicates"]')?.getAttribute('aria-selected') ===
        'true' && document.querySelectorAll('[data-space-item]').length > 0,
  );
  assert.equal(await page.$$eval('input[data-space-select]:checked', (els) => els.length), 0);
  const dupPage1 = await getReport('duplicates', 1);
  const keeperId = dupPage1.items[0].duplicate_key;
  assert.ok(keeperId);
  assert.ok(dupPage1.items.every((item) => item.duplicate_count === 12));
  let keeperPage = 1;
  let keeperItems = dupPage1.items;
  while (!keeperItems.some((item) => item.id === keeperId) && keeperPage < dupPage1.pages) {
    keeperPage += 1;
    keeperItems = (await getReport('duplicates', keeperPage)).items;
  }
  if (keeperPage > 1) {
    await click(`.mp-space-report [aria-label="第 ${keeperPage} 页"]`);
    await show(`[data-space-item="${keeperId}"]`);
  }
  assert.equal(
    await page.$eval(`[data-space-item="${keeperId}"]`, (el) => el.dataset.spaceKeep),
    'true',
  );
  assert.equal(await page.$eval(`[data-space-select="${keeperId}"]`, (el) => el.disabled), true);
  assert.match(await page.$eval(`[data-space-item="${keeperId}"]`, (el) => el.textContent), /保留/);
  if (keeperPage > 1) {
    await click('.mp-space-report [aria-label="第 1 页"]');
    await show('.mp-space-report [aria-label="第 1 页"][aria-current="page"]');
  }
  const removable = dupPage1.items.filter((item) => item.id !== keeperId).slice(0, 2);
  assert.equal(removable.length, 2);
  for (const item of removable) {
    await click(`[data-space-select="${item.id}"]`);
  }
  await show('[data-space-selection]');
  assert.match(await page.$eval('[data-space-selection]', (el) => el.textContent), /已选 2 项/);
  assert.equal(await page.$$eval('input[data-space-select]:checked', (els) => els.length), 2);
  if (keeperPage === 1) {
    assert.equal(await page.$eval(`[data-space-select="${keeperId}"]`, (el) => el.checked), false);
  } else {
    assert.equal(await page.$(`[data-space-select="${keeperId}"]`), null);
  }
  await shot('duplicates-selected');
  await click('[data-space-trash]');
  await show('[data-space-confirm]');
  assert.match(
    await page.$eval('[data-space-confirm]', (el) => el.textContent),
    /移入回收站不会直接释放空间/,
  );
  assert.match(await page.$eval('[data-space-confirm]', (el) => el.textContent), /至少保留 1 份/);
  assert.equal(deletedAt(removable[0].id), null);
  assert.equal(deletedAt(removable[1].id), null);
  await shot('duplicates-confirm');
  await noOverflow();
  await click('[data-space-confirm-cancel]');
  await hide('[data-space-confirm]');
  assert.equal(deletedAt(removable[0].id), null);
  assert.match(await page.$eval('[data-space-selection]', (el) => el.textContent), /已选 2 项/);
  await click('[data-space-trash]');
  await click('[data-space-confirm-ok]');
  await hide('[data-space-confirm]');
  await hide('[data-space-selection]');
  await page.waitForFunction(
    (removed) => removed.every((id) => !document.querySelector(`[data-space-item="${id}"]`)),
    {},
    removable.map((item) => item.id),
  );
  for (const item of removable) assert.ok(deletedAt(item.id));
  assert.equal(deletedAt(keeperId), null);
  const dupAfter = await getReport('duplicates', 1);
  assert.equal(dupAfter.items[0].duplicate_count, 10);
  assert.equal(dupAfter.items[0].duplicate_key, keeperId);
  assert.ok(!dupAfter.items.some((item) => item.id === removable[0].id));
  assert.match(
    await page.$eval('.sr-cap-notes', (el) => el.textContent),
    /移入回收站不会直接释放配额/,
  );

  // Versions: paged list, search, and expandable details.
  await click('[data-space-view="versions"]');
  await page.waitForFunction(
    () =>
      document.querySelector('[data-space-view="versions"]')?.getAttribute('aria-selected') ===
        'true' && document.querySelectorAll('[data-space-item]').length === 10,
  );
  assert.deepEqual(
    await rowIds(),
    seeded.versionPage.items.map((item) => item.id),
  );
  assert.match(await page.$eval('[data-space-item]', (el) => el.textContent), /历史版本/);
  assert.match(await page.$eval('[data-space-item]', (el) => el.textContent), /v2/);
  await click('.mp-space-report [aria-label="下一页"]');
  await show('.mp-space-report [aria-label="第 2 页"][aria-current="page"]');
  await page.waitForFunction(() => document.querySelectorAll('[data-space-item]').length === 1);
  await click('.mp-space-report [aria-label="第 1 页"]');
  await page.type('[data-space-search]', '版本-11');
  await page.waitForFunction(
    () =>
      document.querySelectorAll('[data-space-item]').length === 1 &&
      document.querySelector('.sr-name')?.textContent === '版本-11.txt',
  );
  const version11 = seeded.versionIds[10];
  const searchVersion = await getReport('versions', 1, '版本-11');
  assert.equal(searchVersion.items.length, 1);
  assert.equal(searchVersion.items[0].id, version11);
  await click(`[data-space-detail-toggle="${version11}"]`);
  await show(`[data-space-detail="${version11}"]`);
  assert.match(
    await page.$eval(`[data-space-detail="${version11}"]`, (el) => el.textContent),
    /ETag/,
  );
  assert.match(
    await page.$eval(`[data-space-detail="${version11}"]`, (el) => el.textContent),
    /历史版本占用/,
  );
  await noOverflow();
  await shot('versions-detail');
  await click('[data-space-clear-search]');

  // Trash link opens the real trash page containing the moved copies.
  await click('[data-space-trash-link]');
  await hide('[data-space-report]');
  await show('.mp-trash-page');
  await show(`[data-restore-trash="${removable[0].id}"]`);
  await shot('trash-entry');

  // Locate closes the modal and inspects the file in its folder.
  await page.reload({ waitUntil: 'networkidle2' });
  await mount();
  await page.type('[data-space-search]', '主文件');
  await page.waitForFunction(
    (id) =>
      document.querySelectorAll('[data-space-item]').length === 1 &&
      document.querySelector('[data-space-item]')?.dataset.spaceItem === id,
    {},
    seeded.mainId,
  );
  await click(`[data-space-locate="${seeded.mainId}"]`);
  await hide('[data-space-report]');
  await show(`[data-file-id="${seeded.mainId}"]`);

  // Mobile 375px: no horizontal overflow, readable text, confirm fits the viewport.
  await page.setViewport({ width: 375, height: 760 });
  await page.reload({ waitUntil: 'networkidle2' });
  await mount();
  await noOverflow();
  await noTinyText();
  await shot('mobile-overview');
  await click('.sr-fold');
  await show('#space-overview');
  await click('.sr-fold');
  await hide('#space-overview');
  await click('[data-space-detail-toggle]');
  await page.waitForFunction(() => document.querySelector('[data-space-detail]'));
  await page.$eval('[data-space-detail]', (el) => el.scrollIntoView({ block: 'nearest' }));
  await noOverflow();
  await noTinyText();
  await shot('mobile-detail');
  await click('[data-space-detail-toggle]');
  await click('[data-space-select]');
  await show('[data-space-selection]');
  await noOverflow();
  await shot('mobile-selection');
  await click('[data-space-trash]');
  await show('[data-space-confirm]');
  await noOverflow();
  await noTinyText();
  const confirmBounds = await page.$eval('[data-space-confirm]', (el) => {
    const r = el.getBoundingClientRect();
    return { left: r.left, right: r.right, top: r.top, bottom: r.bottom };
  });
  assert.ok(confirmBounds.left >= 0 && confirmBounds.right <= 375);
  assert.ok(confirmBounds.top >= 0 && confirmBounds.bottom <= 760);
  await shot('mobile-confirm');
  await click('[data-space-confirm-cancel]');
  await hide('[data-space-confirm]');
  await page.click('[data-space-view="duplicates"]');
  await page.waitForFunction(
    () =>
      document.querySelector('[data-space-view="duplicates"]')?.getAttribute('aria-selected') ===
        'true' && document.querySelectorAll('[data-space-item]').length === 10,
  );
  await noOverflow();
  await shot('mobile-duplicates');

  // English interface.
  db.prepare('UPDATE users SET preferences_json=? WHERE id=?').run(
    JSON.stringify({ theme: 'light', locale: 'en-US' }),
    seeded.uid,
  );
  await page.setViewport({ width: 1280, height: 800 });
  await page.reload({ waitUntil: 'networkidle2' });
  await mount();
  await show('[data-space-view="duplicates"]');
  assert.match(await page.$eval('.mp-popup h2', (el) => el.textContent), /Storage analysis/);
  assert.match(await page.$eval('.sr-tabs', (el) => el.textContent), /Large files/);
  await click('[data-space-view="duplicates"]');
  await page.waitForFunction(() => document.querySelectorAll('[data-space-item]').length === 10);
  const enDupPage = await getReport('duplicates', 1);
  const enRemovable = enDupPage.items.find((item) => item.id !== item.duplicate_key);
  await click(`[data-space-select="${enRemovable.id}"]`);
  await show('[data-space-selection]');
  await click('[data-space-trash]');
  await show('[data-space-confirm]');
  assert.match(
    await page.$eval('[data-space-confirm]', (el) => el.textContent),
    /does not free quota/,
  );
  await noOverflow();
  await shot('english-confirm');
  await click('[data-space-confirm-cancel]');
  await hide('[data-space-confirm]');

  assert.deepEqual(errors, []);
  assert.ok(reportRequests.some((entry) => entry.view === 'large'));
  assert.ok(reportRequests.some((entry) => entry.view === 'duplicates'));
  assert.ok(reportRequests.some((entry) => entry.view === 'versions'));
  console.log(
    'Space report passed: summary, types, large paging/search, duplicate keeper protection, confirm/trash, versions details, trash entry, locate, mobile 375 and English.',
  );
});
