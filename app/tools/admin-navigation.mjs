// From app/ with Vite running. All user records and preferences are disposable.
import assert from 'node:assert/strict';
import { join } from 'node:path';
import { withTestDrive } from './drive-browser.mjs';

await withTestDrive(async ({ page, db, vite, errors }) => {
  const see = (selector) => page.waitForSelector(selector, { visible: true });
  const click = async (selector) => {
    await see(selector);
    await page.click(selector);
  };
  const viewport = (width) => page.setViewport({ width, height: width < 600 ? 844 : 920 });
  const capture = async (name) => {
    const report = await page.evaluate(async () => {
      await Promise.all(
        document
          .getAnimations()
          .filter((a) => a.effect.getTiming().iterations !== Infinity)
          .map((a) => a.finished.catch(() => {})),
      );
      const shell = [
        'body',
        '.adm-shell',
        '.adm-top',
        '.adm-scroll',
        '.adm-page',
        '.adm-pager',
        '.adm-worklist',
        '.adm-panel',
        '.adm-jobs',
        '.adm-metrics',
        '.adm-jump[open]',
        '.adm-dialog[open]',
      ];
      const width = [...document.querySelectorAll(shell.join(','))]
        .filter((e) => e.clientWidth > 0 && e.scrollWidth > e.clientWidth + 2)
        .map((e) => [e.className || e.tagName, e.scrollWidth - e.clientWidth]);
      const heading = document.querySelector('.adm-title');
      const buttons = document.querySelector('.adm-actions');
      if (
        heading &&
        buttons &&
        heading.querySelector('h1').getBoundingClientRect().right >
          buttons.getBoundingClientRect().left &&
        heading.getBoundingClientRect().bottom > buttons.getBoundingClientRect().top + 1
      )
        width.push('title/actions');
      return width;
    });
    if (process.env.BROWSE_SHOTS)
      await page.screenshot({ path: join(process.env.BROWSE_SHOTS, 'console-' + name + '.png') });
    assert.deepEqual(report, [], name);
  };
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
  const requests = [];
  page.on('request', (r) => {
    const url = new URL(r.url());
    if (url.pathname.startsWith('/api/v1/admin/') && r.method() === 'GET') requests.push(url);
  });
  await page.evaluate(async () => {
    const { api } = await import('/src/lib/api.ts');
    await api.auth.register({
      name: 'Lin',
      email: 'admin@example.test',
      password: crypto.randomUUID() + 'Aa1',
    });
  });
  db.exec(`WITH RECURSIVE seq(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM seq WHERE i<133)
    INSERT INTO users(id,email,name,group_id,created_at,updated_at)
    SELECT 'user-'||i,printf('member%03d@example.test',i),printf('Member %03d',i),'grp-user','2026-01-02T10:00:00Z','2026-01-02T10:00:00Z' FROM seq`);
  await page.goto(vite + '/admin', { waitUntil: 'networkidle2' });
  await see('.adm-stats');
  await capture('zh');
  const desktop = '.adm-desktop .adm-sidebar nav a';
  const path = (section) => (section === 'overview' ? '/admin' : '/admin/' + section);
  const sections = await page.$$eval(desktop, (links) =>
    links.map((l) => l.pathname.split('/')[2] || 'overview'),
  );
  assert.equal(new Set(sections).size, 13);
  const toggle = async (lang) => {
    await click('.adm-top [data-set-locale="' + lang + '"]');
    await page.waitForFunction((lang) => document.documentElement.lang === lang, {}, lang);
  };
  const before = requests.length;
  await toggle('en-US');
  await see('.adm-desktop [aria-label="Overview"]');
  await click('#admin-theme-btn');
  await capture('en');
  assert.equal(requests.length, before, 'appearance controls reloaded dashboard data');
  await viewport(390);
  await capture('mobile');
  await click('.adm-avatar');
  await see('#admin-account-menu:popover-open');
  await capture('account');
  await page.keyboard.press('Escape');
  await page.waitForSelector('#admin-account-menu:popover-open', { hidden: true });
  await click('[aria-label="Open navigation"]');
  await see('.adm-drawer[open] [aria-current="page"]');
  await capture('drawer');
  await viewport(1280);
  await page.waitForSelector('.adm-drawer[open]', { hidden: true });
  await page.keyboard.down('Control');
  await page.keyboard.press('k');
  await page.keyboard.up('Control');
  await see('.adm-jump[open] input');
  await page.keyboard.type('xyz-nomatch');
  await see('.adm-jump [role=status]');
  await page.keyboard.press('Escape');
  await click('.adm-find');
  await see('.adm-jump[open] input');
  await page.keyboard.type('用户');
  await see('#adm-result-users');
  await page.keyboard.press('ArrowDown');
  await page.keyboard.press('ArrowUp');
  await capture('search');
  await page.keyboard.press('Enter');
  await loaded('users');
  const jump = '.adm-pager input[inputmode="numeric"]';
  await see(jump);
  await page.type(jump, '4');
  await page.keyboard.press('Enter');
  await see('.adm-pager [aria-current="page"][aria-label="Page 4"]');
  const filter = '.adm-tools input[type="search"]';
  await page.type(filter, 'member');
  const reads = requests.filter((u) => u.pathname.endsWith('/users')).length;
  await toggle('zh-CN');
  await see('.adm-pager [aria-current="page"][aria-label="第 4 页"]');
  assert.equal(await page.$eval(filter, (el) => el.value), 'member');
  assert.equal(requests.filter((u) => u.pathname.endsWith('/users')).length, reads);
  await page.focus(filter);
  await page.keyboard.press('Enter');
  await see('.adm-pager [aria-current="page"][aria-label="第 1 页"]');
  await toggle('en-US');
  await loaded('users');
  await capture('users');
  await click('.adm-user-actions button:first-child');
  const address = '.adm-dialog input[name="email"]';
  await see(address);
  await page.click(address, { clickCount: 3 });
  await page.keyboard.type('admin@example.test');
  await click('.adm-dialog button[type="submit"]');
  await see('.adm-dialog .adm-invalid');
  assert.match(await page.$eval('.adm-invalid', (el) => el.textContent), /already in use/);
  await click('.adm-dialog button[aria-label="Close"]');
  const offset = requests.length;
  await click(desktop + '[href="/admin/settings"]');
  await see('input[name="site_name"]');
  assert(!requests.slice(offset).some((u) => /\/(groups|policies)$/.test(u.pathname)));
  const site = 'input[name="site_name"]';
  await page.type(site, '-draft');
  const draft = await page.$eval(site, (el) => el.value);
  await toggle('zh-CN');
  assert.equal(await page.$eval(site, (el) => el.value), draft);
  await toggle('en-US');
  assert.equal(await page.$eval(site, (el) => el.value), draft);
  await click('.mp-tabs ::-p-text(Registration & sign-in)');
  await see('input[name="smtp_host"]');
  await page.type('input[name="smtp_host"]', 'mail.example.test');
  await click('input[name="registration_enabled"]');
  await click('.adm-panel button[type="submit"]');
  await page.waitForFunction(
    () => document.querySelector('input[name="registration_enabled"]')?.defaultChecked === false,
  );
  assert.equal(await page.$eval('input[name="smtp_host"]', (el) => el.value), 'mail.example.test');
  await page.evaluate(async () => {
    const { api } = await import('/src/lib/api.ts');
    await api.bootstrap();
    await api.billing.createOrder({ type: 'points', product_id: '1024', cycle: 'once' });
  });
  const uid = db.prepare("select id from users where email='admin@example.test'").get().id;
  await click(desktop + '[href="/admin/billing"]');
  await click('.mp-tabs ::-p-text(Orders)');
  await viewport(390);
  const purchaser = '.adm-table td button[aria-haspopup="dialog"]';
  await see(purchaser);
  assert.equal(await page.$eval(purchaser, (b) => b.innerText), 'Lin');
  const table = await page.$eval('.adm-table', (el) => ({
    w: el.clientWidth,
    sw: el.scrollWidth,
    body: el.innerText,
  }));
  assert(!table.body.includes(uid));
  assert(table.sw <= table.w + 1);
  await capture('order');
  await click(purchaser);
  assert((await page.$eval('.adm-order-detail', (el) => el.innerText)).includes(uid));
  await click('.adm-dialog [aria-label="Close"]');
  await click('.adm-table ::-p-text(Confirm payment)');
  await click('.adm-dialog .adm-primary');
  await see('.adm-table ::-p-text(Record refund)');
  assert.equal(db.prepare('SELECT status FROM orders WHERE user_id=?').get(uid).status, 'paid');
  await toggle('zh-CN');
  await see('.adm-table ::-p-text(登记退款)');
  assert(!(await page.$eval('.adm-table', (el) => el.innerText.includes('复核'))));
  await toggle('en-US');
  await viewport(1280);
  console.log(
    'Inline validation, isolated registration save, mobile order identity and payment passed.',
  );
  console.log(
    'Desktop, mobile drawer, shortcut, page jump and language switch with filters and draft passed.',
  );
  if (!process.argv.includes('--core')) {
    for (const s of sections) {
      await click(desktop + '[href="' + path(s) + '"]');
      await loaded(s);
      assert.equal(new URL(page.url()).pathname, path(s));
      await capture(s + '-en');
      await viewport(360);
      await capture(s + '-360');
      await viewport(1280);
    }
  }
  assert.deepEqual(errors, []);
});
