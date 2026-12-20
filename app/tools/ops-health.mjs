// From app/ with Vite running on port 5183. Uses isolated SQLite and disposable accounts.
import assert from 'node:assert/strict';
import { writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { withTestDrive } from './drive-browser.mjs';

await withTestDrive(async ({ page, db, vite, errors, tmp }) => {
  const see = (selector) => page.waitForSelector(selector, { visible: true });
  const click = async (selector) => {
    await see(selector);
    await page.click(selector);
  };
  const viewport = (width, height = width < 600 ? 844 : 920) => page.setViewport({ width, height });
  const loaded = (section) =>
    page.waitForFunction(
      (s) => {
        const el = document.querySelector('main[data-tone="' + s + '"] .adm-page');
        return (
          el &&
          el.children.length > 1 &&
          !el.querySelector('.mp-spinner,.adm-error,[inert].adm-results')
        );
      },
      {},
      section,
    );

  const checkLayout = async (name) => {
    const issues = await page.evaluate(async () => {
      await Promise.all(
        document
          .getAnimations()
          .filter((a) => a.effect?.getTiming?.().iterations !== Infinity)
          .map((a) => a.finished.catch(() => {})),
      );
      const selectors = [
        'body',
        '.adm-shell',
        '.adm-top',
        '.adm-scroll',
        '.adm-page',
        '.adm-worklist',
        '.adm-panel',
        '.adm-jobs',
        '.adm-metrics',
        '.ov-cap-summary',
        '.ov-probe-stats',
        '.ov-list',
      ];
      const problems = [];
      for (const el of document.querySelectorAll(selectors.join(','))) {
        if (el.clientWidth > 0 && el.scrollWidth > el.clientWidth + 2) {
          problems.push(
            `overflow:${el.className || el.tagName}:${el.scrollWidth - el.clientWidth}`,
          );
        }
      }
      const heading = document.querySelector('.adm-title');
      const actions = document.querySelector('.adm-actions');
      if (
        heading &&
        actions &&
        heading.querySelector('h1').getBoundingClientRect().right >
          actions.getBoundingClientRect().left &&
        heading.getBoundingClientRect().bottom > actions.getBoundingClientRect().top + 1
      ) {
        problems.push('overlap:title/actions');
      }
      const pageEl = document.querySelector('.adm-page');
      if (pageEl) {
        if (pageEl.innerText.includes('·')) problems.push('copy:middle-dot');
        for (const node of pageEl.querySelectorAll('span,small,strong,button,a,h1,h2,b,time')) {
          const rect = node.getBoundingClientRect();
          if (rect.width === 0 || rect.height === 0) continue;
          const size = parseFloat(getComputedStyle(node).fontSize);
          if (size > 0 && size < 11.9) {
            problems.push(`font<12:${node.tagName}:${size}:${node.textContent?.slice(0, 20)}`);
          }
        }
      }
      return problems;
    });
    if (process.env.BROWSE_SHOTS) {
      await page.screenshot({
        path: join(process.env.BROWSE_SHOTS, 'ops-health-' + name + '.png'),
        fullPage: true,
      });
    }
    assert.deepEqual(issues, [], name);
  };

  const adminGets = [];
  page.on('request', (r) => {
    const u = new URL(r.url());
    if (u.pathname.startsWith('/api/v1/admin/') && r.method() === 'GET') adminGets.push(u.pathname);
  });

  // 1) Isolated admin account setup.
  await page.evaluate(async () => {
    const { api } = await import('/src/lib/api.ts');
    await api.auth.register({
      name: 'Ops Admin',
      email: 'ops-admin@example.test',
      password: crypto.randomUUID() + 'Aa1',
    });
  });

  // 2) Fresh instance state: missing wait & probe data explicitly show 暂无数据.
  await page.goto(vite + '/admin', { waitUntil: 'networkidle2' });
  await loaded('overview');
  await see('[data-ov-card="capacity"]');
  await see('[data-ov-card="probes"]');

  const initialText = await page.$eval('.adm-page', (el) => el.innerText);
  assert(initialText.includes('最后成功刷新'), 'missing last refresh label');
  assert(
    (await page.$eval('[data-ov-card="queue"] .ov-metric-row strong', (el) => el.textContent)) ===
      '暂无数据',
    'empty queue wait should show 暂无数据',
  );
  assert(
    (await page.$eval('[data-ov-card="probes"] .adm-badge', (el) => el.textContent)) === '暂无数据',
    'unchecked probe status should show 暂无数据',
  );
  assert(
    (await page.$eval('[data-ov-card="probes"] .ov-metric-row strong', (el) => el.textContent)) ===
      '暂无数据',
    'empty last probe timestamp should show 暂无数据',
  );
  const firstRefreshAt = await page.$eval(
    '.ov-refresh-meta',
    (el) => el.getAttribute('data-last-refresh') || '',
  );
  assert(firstRefreshAt.length > 0, 'last refresh attribute should be populated');
  await checkLayout('initial-zh');

  // 3) Seed real operational conditions in isolated SQLite + real local probe failure.
  const now = Date.now();
  const iso = (offsetMs) => new Date(now + offsetMs).toISOString();
  const adminId = db.prepare("SELECT id FROM users WHERE email='ops-admin@example.test'").get().id;

  // Queued job waiting 7 minutes (> 5m threshold) + one running job.
  db.prepare(
    `INSERT INTO jobs(id,user_id,kind,status,stage,created_at,updated_at) VALUES(?,?,?,?,?,?,?)`,
  ).run('job-old', adminId, 'file_copy', 'queued', 'queued', iso(-7 * 60 * 1000), iso(-1000));
  db.prepare(
    `INSERT INTO jobs(id,user_id,kind,status,stage,created_at,updated_at) VALUES(?,?,?,?,?,?,?)`,
  ).run('job-run', adminId, 'file_copy', 'running', 'running', iso(-60 * 1000), iso(-1000));

  // pol-local at 85% including open upload reservation (3500 used + 5000 reserved / 10000 total).
  db.prepare(`UPDATE storage_policies SET quota_total_bytes=10000 WHERE id='pol-local'`).run();
  db.prepare(
    `INSERT INTO objects(id,policy_id,storage_key,size_bytes,created_at) VALUES('obj-l1','pol-local','k-l1',3500,?)`,
  ).run(iso(-2000));
  db.prepare(
    `INSERT INTO upload_sessions(id,user_id,display_name,normalized_name,policy_id,storage_key,total_size_bytes,confirmed_bytes,operation_id,status,expires_at,created_at,updated_at)
     VALUES('up-l1',?,'big.bin','big.bin','pol-local','u-l1',5000,1000,'op-l1','open',?,?,?)`,
  ).run(adminId, iso(3600 * 1000), iso(-2000), iso(-2000));

  // 5 critical policies (>= 90%) so total alerts = 6 (> page size 4, exercises pagination).
  for (let i = 1; i <= 5; i++) {
    const id = `pol-crit-${i}`;
    db.prepare(
      `INSERT INTO storage_policies(id,name,label,driver,region,quota_total_bytes,enabled,is_default,created_at,updated_at)
       VALUES(?,?,?,'local','local',1000,1,0,?,?)`,
    ).run(id, `高水位卷 ${i}`, `高水位卷 ${i}`, iso(-3000), iso(-3000));
    db.prepare(
      `INSERT INTO objects(id,policy_id,storage_key,size_bytes,created_at) VALUES(?,?,?,920,?)`,
    ).run(`obj-c-${i}`, id, `k-c-${i}`, iso(-2000));
  }
  // Disabled policy at 98% must not appear in alerts.
  db.prepare(
    `INSERT INTO storage_policies(id,name,label,driver,region,quota_total_bytes,enabled,is_default,created_at,updated_at)
     VALUES('pol-disabled-full','停用满卷','停用满卷','local','local',100,0,0,?,?)`,
  ).run(iso(-3000), iso(-3000));
  db.prepare(
    `INSERT INTO objects(id,policy_id,storage_key,size_bytes,created_at) VALUES('obj-df','pol-disabled-full','k-df',98,?)`,
  ).run(iso(-2000));

  // Enabled local policy backed by a regular file path -> local probe fails immediately without network.
  const blockerPath = join(tmp, 'not-a-directory-blocker');
  writeFileSync(blockerPath, 'blocked');
  db.prepare(
    `INSERT INTO storage_policies(id,name,label,driver,region,endpoint,quota_total_bytes,enabled,is_default,created_at,updated_at)
     VALUES('pol-probe-bad','故障存储','故障本地存储','local','local',?,100000,1,0,?,?)`,
  ).run(blockerPath, iso(-3000), iso(-3000));

  // Fresh offline download node failure.
  db.prepare(
    `INSERT INTO offline_nodes(id,config_json,credential,checked_at,health,updated_at)
     VALUES('node-down','{"name":"离线节点 A","engine":"aria2","enabled":true,"group_ids":[]}','',?,'offline',?)`,
  ).run(iso(-15 * 1000), iso(-60 * 1000));

  // Run real probes through admin API (local filesystem only, zero external network).
  await page.evaluate(async () => {
    const { api } = await import('/src/lib/api.ts');
    await api.bootstrap();
    await api.admin.probePolicy('pol-local');
    await api.admin.probePolicy('pol-probe-bad');
  });

  // Trigger manual refresh on Overview.
  await click('.ov-actions button[aria-label="刷新"]');
  await page.waitForFunction(
    (prev) => {
      const el = document.querySelector('.ov-refresh-meta');
      const next = el?.getAttribute('data-last-refresh') || '';
      return next.length > 0 && next !== prev && !document.querySelector('.ov-refreshing');
    },
    {},
    firstRefreshAt,
  );
  const refreshedAt = await page.$eval(
    '.ov-refresh-meta',
    (el) => el.getAttribute('data-last-refresh') || '',
  );
  assert.notEqual(refreshedAt, firstRefreshAt, 'manual refresh should advance timestamp');

  // Verify queue wait >= 5m badge, storage 90%/80% watermarks + pagination, and probe failures.
  const zhText = await page.$eval('.adm-page', (el) => el.innerText);
  assert(zhText.includes('超 5 分钟'), 'expected 5-minute queue wait alert');
  assert(zhText.includes('90% 升级处置'), 'expected 90% critical storage badge');
  assert(!zhText.includes('停用满卷'), 'disabled policy must not appear in alerts');
  assert(zhText.includes('2 项异常'), 'expected 2 probe anomalies');
  assert(zhText.includes('故障本地存储'), 'expected failed storage policy in probe card');
  assert(zhText.includes('离线节点 A'), 'expected failed offline node in probe card');

  // Verify storage alert pagination (6 alerts, 4 per page -> page 2 contains pol-local 85%).
  await see('[data-ov-card="capacity"] .mp-pagination');
  await click('[data-ov-card="capacity"] .mp-pagination button[aria-label="第 2 页"]');
  await see('[data-policy-alert="pol-local"][data-watermark="warning"]');
  const localAlertText = await page.$eval('[data-policy-alert="pol-local"]', (el) => el.innerText);
  assert(localAlertText.includes('85%'), 'pol-local alert should show 85%');
  assert(localAlertText.includes('含预留'), 'pol-local alert should note reserved bytes');
  await checkLayout('alerts-zh-desktop');

  // 4) Switch language to en-US and toggle dark theme without triggering extra API fetches.
  const getsBeforeAppearance = adminGets.length;
  await click('.adm-top [data-set-locale="en-US"]');
  await page.waitForFunction(() => document.documentElement.lang === 'en-US');
  await click('#admin-theme-btn');
  assert.equal(
    adminGets.length,
    getsBeforeAppearance,
    'switching locale or theme must not reload overview',
  );
  const enText = await page.$eval('.adm-page', (el) => el.innerText);
  assert(enText.includes('Last refreshed'), 'missing English last refresh label');
  assert(enText.includes('Over 5m'), 'missing English queue alert');
  assert(enText.includes('90%+ critical'), 'missing English storage watermark badge');
  assert(enText.includes('2 failed'), 'missing English probe issue count');
  assert(enText.includes('Download node offline.'), 'missing English offline node message');
  assert(enText.includes('Local NVMe SSD'), 'seeded policy label should localize in English');
  await checkLayout('alerts-en-dark');

  // 5) Small screen verification: 390px and 360px (top and scrolled operational cards).
  await viewport(390, 844);
  await page.evaluate(() => document.querySelector('.adm-scroll')?.scrollTo(0, 0));
  await checkLayout('mobile-390');
  await viewport(360, 780);
  await page.evaluate(() =>
    document.querySelector('[data-ov-card="capacity"]')?.scrollIntoView({ block: 'start' }),
  );
  await checkLayout('mobile-360-ops');

  // 6) Offline refresh failure preserves previous snapshot & last successful refresh timestamp.
  await viewport(1280, 900);
  await page.setOfflineMode(true);
  await click('.ov-actions button[aria-label="Refresh"]');
  await see('.adm-error');
  const preservedRefreshAt = await page.$eval(
    '.ov-refresh-meta',
    (el) => el.getAttribute('data-last-refresh') || '',
  );
  assert.equal(
    preservedRefreshAt,
    refreshedAt,
    'failed refresh must preserve last successful refresh timestamp',
  );
  await see('[data-ov-card="capacity"]');
  await see('[data-ov-card="probes"]');

  await page.setOfflineMode(false);
  await click('.adm-error button');
  await page.waitForSelector('.adm-error', { hidden: true });
  const recoveredRefreshAt = await page.$eval(
    '.ov-refresh-meta',
    (el) => el.getAttribute('data-last-refresh') || '',
  );
  assert.notEqual(recoveredRefreshAt, refreshedAt, 'retry after recovery should update timestamp');

  // 7) Direct jumps to relevant admin pages (page 2 preserved after retry; switch back to page 1 too).
  await see('[data-policy-alert="pol-local"]');
  await click('[data-ov-card="capacity"] .mp-pagination button[aria-label="Page 1"]');
  await click('[data-policy-alert="pol-crit-1"]');
  await loaded('storages');
  assert.equal(new URL(page.url()).pathname, '/admin/storages');

  await page.goto(vite + '/admin', { waitUntil: 'networkidle2' });
  await loaded('overview');
  await click('[data-probe-issue="node-down"]');
  await loaded('tasks');
  assert.equal(new URL(page.url()).pathname, '/admin/tasks');

  await page.goto(vite + '/admin', { waitUntil: 'networkidle2' });
  await loaded('overview');
  await click('[data-ov-card="system"] .adm-link');
  await loaded('logs');
  assert.equal(new URL(page.url()).pathname, '/admin/logs');

  assert.deepEqual(errors, [], 'unexpected page errors');
  console.log('ops-health ok');
});
