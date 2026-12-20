// Run from app/ with Vite on localhost:5183. All accounts, nodes and shares are temporary.
import assert from 'node:assert/strict';
import { join } from 'node:path';
import { withTestDrive } from './drive-browser.mjs';

await withTestDrive(async ({ page, browser, db, apiOrigin, vite, errors }) => {
  const see = (p, sel) => p.waitForSelector(sel, { visible: true });
  const click = async (p, sel) => {
    await see(p, sel);
    await p.click(sel);
  };
  const count = (p, selector, n) =>
    p.waitForFunction(
      (sel, total) => document.querySelectorAll(sel).length === total,
      {},
      selector,
      n,
    );
  const shot = async (p, name) => {
    const clipped = await p.evaluate(async () => {
      await Promise.all(
        document
          .getAnimations()
          .filter((a) => a.effect.getTiming().iterations !== Infinity)
          .map((a) => a.finished.catch(() => {})),
      );
      return [
        ...document.querySelectorAll(
          'body,#shared-inbox,#share-items,.incoming-row,#share-target-picker,.mp-pagination',
        ),
      ]
        .filter((el) => el.scrollWidth > el.clientWidth + 2)
        .map((el) => el.id || el.className);
    });
    assert.deepEqual(clipped, []);
    if (process.env.BROWSE_SHOTS)
      await p.screenshot({ path: join(process.env.BROWSE_SHOTS, 'shared-' + name + '.png') });
  };
  const register = async (email, name) => {
    const { api } = await import('/src/lib/api.ts');
    await api.auth.register({ email, name, password: crypto.randomUUID() + 'Aa1' });
  };
  await page.evaluate(register, 'owner@example.test', '林清');
  const root = await page.evaluate(async () => {
    const { api } = await import('/src/lib/api.ts');
    return (await api.files.createFolder({ parent_id: 'root', display_name: '城市影像档案' })).id;
  });
  const now = new Date().toISOString();
  const owner = db.prepare("SELECT id FROM users WHERE email='owner@example.test'").get().id;
  db.prepare(
    `WITH RECURSIVE seq(i) AS (SELECT 0 UNION ALL SELECT i+1 FROM seq WHERE i<10000),
 src AS (SELECT i, CASE WHEN i=0 THEN '内部草稿' WHEN i<=13 THEN printf('采风手记 %02d',i) ELSE printf('照片说明 %05d.md',i) END AS name FROM seq)
 INSERT INTO nodes(id,space_id,owner_id,parent_id,display_name,normalized_name,kind,file_type,policy_id,created_at,updated_at)
 SELECT 'sample-'||i,?,?,?,name,name,CASE WHEN i<=13 THEN 'folder' ELSE 'file' END,CASE WHEN i<=13 THEN 'folder' ELSE 'doc' END,'pol-local',?,? FROM src`,
  ).run(owner, owner, root, now, now);
  const link = await page.evaluate(async (root) => {
    const { api } = await import('/src/lib/api.ts');
    await api.files.createMarkdown({ parent_id: 'sample-11', name: '访谈记录', content: 'notes' });
    return api.shares.create({ node_id: root, auto_password: true });
  }, root);
  const guest = await (await browser.createBrowserContext()).newPage();
  const calls = [];
  guest.on('pageerror', (e) => errors.push(e.message));
  guest.setDefaultTimeout(10000);
  await guest.setViewport({ width: 1366, height: 920 });
  await guest.setRequestInterception(true);
  guest.on('request', (r) => {
    const u = new URL(r.url());
    if (u.pathname.startsWith('/api/')) {
      if (u.pathname.includes('/shares/')) calls.push(u);
      return r.continue({ url: apiOrigin + u.pathname + u.search });
    }
    return r.continue();
  });
  await guest.goto(vite, { waitUntil: 'networkidle2' });
  await guest.evaluate(register, 'member@example.test', '陆晨');
  await page.evaluate(
    async (root, id) => {
      const { requestRaw } = await import('/src/lib/api.ts');
      const member = { subject_type: 'user', subject_id: 'member@example.test' };
      await requestRaw('/api/v1/shares/' + id + '/access', {
        method: 'PUT',
        body: {
          auth_version: 1,
          public_read: false,
          price_cents: 0,
          rules: [
            {
              node_id: root,
              subject_type: 'group',
              subject_id: 'grp-user',
              allow: ['list', 'read', 'download'],
              pinned: true,
            },
            { node_id: 'sample-0', ...member, deny: ['list'] },
            ...Array.from({ length: 15 }, (_, i) => ({
              node_id: 'sample-' + (i + 1),
              ...member,
              allow: [i < 13 ? 'list' : 'read'],
            })),
          ],
        },
      });
    },
    root,
    link.id,
  );
  const nav = '#sidebar [data-nav="shares"]';
  const next = '.mp-pagination [aria-label="下一页"]';
  await page.reload({ waitUntil: 'networkidle2' });
  await click(page, nav);
  await click(page, '[data-share-actions="' + link.id + '"]');
  await click(page, '#context-menu ::-p-text(权限与定价)');
  await see(page, '[data-share-rule]');
  await click(page, '#share-rule-add');
  await click(page, '#share-target-open');
  await see(page, '[data-share-target="sample-0"]');
  await count(page, '[data-share-target]', 10);
  await click(page, '#share-target-picker ' + next);
  await see(page, '[data-share-target="sample-11"]');
  await page.type('#share-target-picker input', '10000');
  await see(page, '[data-share-target="sample-10000"]');
  await count(page, '[data-share-target]', 1);
  await shot(page, 'target');
  await page.evaluate(async () => {
    const { api } = await import('/src/lib/api.ts');
    await api.bootstrap();
    await api.auth.updateProfile({ preferences: { locale: 'en-US', theme: 'light' } });
  });
  await page.goto(vite + '/admin/shares', { waitUntil: 'networkidle2' });
  await click(page, '.adm-shares ::-p-text(Access and pricing)');
  await count(page, '[data-share-rule]', 10);
  await click(page, '#share-access-form [aria-label="Next page"]');
  await count(page, '[data-share-rule]', 7);
  await shot(page, 'admin');
  await click(page, '.adm-dialog [aria-label="Close"]');
  await page.waitForSelector('#share-access-form', { hidden: true });
  await guest.reload({ waitUntil: 'networkidle2' });
  await see(guest, '[data-default-share-id]');
  await click(guest, nav);
  await click(guest, '.mp-share-tabs ::-p-text(与我共享)');
  const rows = '[data-incoming-id]';
  await count(guest, rows, 10);
  await shot(guest, 'inbox');
  await click(guest, '#shared-inbox ' + next);
  await count(guest, rows, 6);
  await click(guest, '#incoming-kind');
  await click(guest, '[role=listbox] ::-p-text(文件夹)');
  await count(guest, rows, 10);
  await guest.type('#shared-inbox input', '采风');
  await guest.waitForFunction(() =>
    document.querySelector('#incoming-total')?.textContent.includes('13'),
  );
  await click(guest, '#shared-inbox ' + next);
  await count(guest, rows, 3);
  await guest.setViewport({ width: 390, height: 844 });
  await shot(guest, 'phone');
  await guest.setViewport({ width: 1366, height: 920 });
  await click(guest, '[data-default-share-id="' + link.id + '"]');
  await see(guest, '#unlock-code-input');
  await guest.type('#unlock-code-input', link.extract_code);
  await guest.keyboard.press('Enter');
  const items = '[data-share-item]';
  await count(guest, items, 10);
  assert.equal(calls.filter((u) => u.pathname.endsWith('/children')).length, 0);
  assert(calls.some((u) => u.pathname.endsWith('/unlock') && u.searchParams.get('limit') === '10'));
  assert(!(await guest.$('[data-share-item="sample-0"]')));
  await shot(guest, 'folder');
  await guest.type('#share-filter', '采风');
  await see(guest, '#share-page-body [aria-label="第 2 页"]');
  await guest.waitForFunction(
    () => !document.querySelector('#share-page-body [aria-label="第 3 页"]'),
  );
  await click(guest, '#share-page-body ' + next);
  await count(guest, items, 3);
  await click(guest, '[data-share-item="sample-11"]');
  await see(guest, '[title="访谈记录.md"]');
  await click(guest, '#share-root-btn');
  await see(guest, '[data-share-item="sample-11"]');
  assert.equal(await guest.$eval('#share-filter', (el) => el.value), '采风');
  await count(guest, items, 3);
  await guest.setViewport({ width: 390, height: 844 });
  await shot(guest, 'return');
  assert(
    calls.filter((u) => u.pathname.endsWith('/children')).every((u) => u.searchParams.has('page')),
  );
  assert(
    calls
      .filter((u) => u.pathname.endsWith('/incoming'))
      .every((u) => ['4', '10'].includes(u.searchParams.get('limit'))),
  );
  await page.evaluate(async (id) => {
    const { api } = await import('/src/lib/api.ts');
    await api.bootstrap();
    await api.shares.revoke(id);
  }, link.id);
  const denied = guest.waitForResponse(
    (r) => new URL(r.url()).pathname.endsWith('/children') && r.status() === 404,
  );
  await click(guest, '#share-refresh-btn');
  await denied;
  await guest.waitForSelector('#share-items', { hidden: true });
  await guest.waitForSelector('#share-filter', { hidden: true });
  await guest.setViewport({ width: 1366, height: 920 });
  await click(guest, '#share-page-back-btn');
  await see(guest, '#incoming-clear');
  await count(guest, '[data-incoming-id],[data-default-share-id]', 0);
  const protectedLink = await page.evaluate(async (node_id) => {
    const { api } = await import('/src/lib/api.ts');
    return api.shares.create({ node_id, auto_password: true });
  }, root);
  const targetURL = new URL(protectedLink.url, vite);
  await guest.goto(vite + targetURL.pathname + '?node_id=sample-11', { waitUntil: 'networkidle2' });
  await see(guest, '#unlock-code-input');
  assert(!(await guest.evaluate(() => document.body.innerText.includes('采风手记 11'))));
  await guest.type('#unlock-code-input', protectedLink.extract_code);
  await guest.keyboard.press('Enter');
  await see(guest, '[title="访谈记录.md"]');
  await count(guest, items, 1);
  assert.deepEqual(errors, []);
  console.log(
    '10,001 nodes: owner target search, member filtering, unlock, nested return, live revoke and mobile layout passed',
  );
});
