// From app/ with Vite running on port 5183. Uses isolated SQLite and disposable test accounts.
import assert from 'node:assert/strict';
import { join } from 'node:path';
import { withTestDrive } from './drive-browser.mjs';

function localISO(year, month, day, hour, minute, second, ms = 0) {
  return new Date(year, month - 1, day, hour, minute, second, ms).toISOString();
}

await withTestDrive(async ({ page, browser, db, vite, errors, apiOrigin }) => {
  const see = (selector) => page.waitForSelector(selector, { visible: true });
  const click = async (selector) => {
    await see(selector);
    await page.click(selector);
  };
  const viewport = (width) => page.setViewport({ width, height: width < 600 ? 844 : 920 });

  const checkOverflowAndCapture = async (name) => {
    const issues = await page.evaluate(async () => {
      await Promise.all(
        document
          .getAnimations()
          .filter((a) => a.effect?.getTiming().iterations !== Infinity)
          .map((a) => a.finished.catch(() => {})),
      );
      const targets = [
        'body',
        '.adm-shell',
        '.adm-scroll',
        '.adm-page',
        '.adm-panel',
        '.billing-order-tools',
        '.billing-summary',
        '.adm-table',
        '.adm-pager',
      ];
      const overflow = [...document.querySelectorAll(targets.join(','))]
        .filter((e) => e.clientWidth > 0 && e.scrollWidth > e.clientWidth + 2)
        .map((e) => [e.className || e.tagName, e.scrollWidth - e.clientWidth]);
      const tinyText = [...document.querySelectorAll('.billing-orders-panel *')]
        .filter((e) => {
          const style = getComputedStyle(e);
          return (
            e.childElementCount === 0 &&
            e.textContent?.trim() &&
            style.display !== 'none' &&
            parseFloat(style.fontSize) < 11.9
          );
        })
        .map((e) => [e.className || e.tagName, getComputedStyle(e).fontSize, e.textContent.trim()]);
      return { overflow, tinyText };
    });
    if (process.env.BROWSE_SHOTS) {
      await page.screenshot({ path: join(process.env.BROWSE_SHOTS, 'billing-' + name + '.png') });
    }
    assert.deepEqual(issues.overflow, [], `overflow in ${name}`);
    assert.deepEqual(issues.tinyText, [], `font < 12px in ${name}`);
  };

  const waitOrdersReady = () =>
    page.waitForFunction(() => {
      const panel = document.querySelector('.billing-orders-panel');
      return (
        panel &&
        panel.querySelector('.billing-summary') &&
        !panel.querySelector('.mp-spinner, [inert].adm-results')
      );
    });

  const chooseSelect = async (label, optionText) => {
    await click(`.billing-order-tools button[role="combobox"][aria-label="${label}"]`);
    const opt = `.mp-options [role="option"] ::-p-text(${optionText})`;
    await click(opt);
    await waitOrdersReady();
  };

  const setDateInput = async (name, value) => {
    const sel = `input[name="${name}"]`;
    await see(sel);
    await page.$eval(
      sel,
      (el, val) => {
        const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set;
        setter.call(el, val);
        el.dispatchEvent(new Event('input', { bubbles: true }));
        el.dispatchEvent(new Event('change', { bubbles: true }));
      },
      value,
    );
  };

  // 1. Register isolated admin and member accounts.
  const memberPassword = 'MemberPass1234!';
  await page.evaluate(async (pwd) => {
    const { api } = await import('/src/lib/api.ts');
    await api.auth.register({
      name: '林主管',
      email: 'admin@example.test',
      password: crypto.randomUUID() + 'Aa1',
    });
    await api.bootstrap();
    await api.admin.createUser({
      name: '陈小雨',
      email: 'chen-private@example.test',
      password: pwd,
      role: 'user',
    });
    await api.admin.createUser({
      name: '已删客户',
      email: 'deleted-private@example.test',
      password: pwd,
      role: 'user',
    });
  }, memberPassword);

  const memberRow = db
    .prepare("SELECT id FROM users WHERE email='chen-private@example.test'")
    .get();
  const goneRow = db
    .prepare("SELECT id FROM users WHERE email='deleted-private@example.test'")
    .get();
  const memberId = memberRow.id;
  const goneId = goneRow.id;
  db.prepare("UPDATE users SET last_ip='198.51.100.77', bio='private-bio-text' WHERE id=?").run(
    memberId,
  );

  // Verify non-admin and unauthenticated cannot download CSV.
  const unauthRes = await fetch(apiOrigin + '/api/v1/admin/billing/orders/export');
  assert.equal(unauthRes.status, 401);

  const memberCtx = await browser.createBrowserContext();
  try {
    const memberPage = await memberCtx.newPage();
    await memberPage.setRequestInterception(true);
    memberPage.on('request', (r) => {
      const u = new URL(r.url());
      if (u.pathname.startsWith('/api/'))
        return r.continue({ url: apiOrigin + u.pathname + u.search });
      return r.continue();
    });
    await memberPage.goto(vite, { waitUntil: 'networkidle2' });
    const memberExportStatus = await memberPage.evaluate(async (pwd) => {
      const { api } = await import('/src/lib/api.ts');
      await api.auth.login({ email: 'chen-private@example.test', password: pwd });
      const res = await fetch('/api/v1/admin/billing/orders/export', { credentials: 'include' });
      return res.status;
    }, memberPassword);
    assert.equal(memberExportStatus, 403);
  } finally {
    await memberCtx.close();
  }

  // 2. Seed realistic orders across dates, channels, statuses, and >1 page (14 orders total).
  const insertOrder = db.prepare(`INSERT INTO orders(
    id,order_no,user_id,type,product_id,product_name,cycle,
    amount_cents,status,payment_method,quota_bytes,group_id,duration_days,
    created_at,paid_at,transaction_id,refunded_cents,refund_request,
    checkout_enc,request_key,guest_id,seller_id,review_by
  ) VALUES(?,?,?,?,?,?,?,?,?,?,0,'',0,?,?,?,?,?,'secret-checkout-enc',?,'secret-guest-id','secret-seller-id','secret-reviewer')`);

  const seed = [
    // Just before local 2026-04-02 00:00:00 (must be excluded by 2026-04-02 range)
    [
      'ord-prev',
      '202604010001',
      memberId,
      'plan',
      'plan-pro',
      '专业版',
      'monthly',
      1999,
      'paid',
      'wechat',
      localISO(2026, 4, 1, 23, 59, 59, 999),
      localISO(2026, 4, 1, 23, 59, 59, 999),
      'wx-prev',
      0,
      '',
    ],
    // On local 2026-04-02 (8 orders)
    [
      'ord-d1',
      '202604020001',
      memberId,
      'plan',
      'plan-pro',
      '专业版',
      'monthly',
      1999,
      'paid',
      'wechat',
      localISO(2026, 4, 2, 0, 0, 0, 0),
      localISO(2026, 4, 2, 0, 1, 0, 0),
      'wx-d1',
      0,
      '',
    ],
    [
      'ord-d2',
      '202604020002',
      memberId,
      'pack',
      'pack-100',
      '100GB 扩容包',
      'once',
      505,
      'paid',
      'wechat',
      localISO(2026, 4, 2, 8, 15, 0, 0),
      localISO(2026, 4, 2, 8, 16, 0, 0),
      'wx-d2',
      105,
      '',
    ],
    [
      'ord-d3',
      '202604020003',
      memberId,
      'points',
      '500',
      '500 积分',
      'once',
      500,
      'pending',
      '',
      localISO(2026, 4, 2, 9, 0, 0, 0),
      null,
      '',
      0,
      '',
    ],
    [
      'ord-d4',
      '202604020004',
      goneId,
      'plan',
      'plan-pro',
      '专业版年付',
      'yearly',
      19900,
      'refunded',
      'alipay',
      localISO(2026, 4, 2, 10, 30, 0, 0),
      localISO(2026, 4, 2, 10, 31, 0, 0),
      'ali-d4',
      19900,
      '',
    ],
    [
      'ord-d5',
      '202604020005',
      '',
      'share',
      'shr-demo',
      '分享访问权限',
      'once',
      5,
      'canceled',
      'manual',
      localISO(2026, 4, 2, 11, 45, 0, 0),
      null,
      '',
      0,
      '',
    ],
    [
      'ord-d6',
      '202604020006',
      memberId,
      'points',
      '750',
      '750 积分',
      'once',
      750,
      'expired',
      'custom',
      localISO(2026, 4, 2, 14, 0, 0, 0),
      localISO(2026, 4, 2, 14, 5, 0, 0),
      'late-d6',
      0,
      'required',
    ],
    [
      'ord-d7',
      '202604020007',
      memberId,
      'pack',
      'pack-50',
      '50GB 扩容包',
      'once',
      880,
      'paid',
      'points',
      localISO(2026, 4, 2, 18, 20, 0, 0),
      localISO(2026, 4, 2, 18, 20, 0, 0),
      'points:202604020007',
      0,
      '',
    ],
    [
      'ord-d8',
      '202604020008',
      memberId,
      'points',
      '1200',
      '1200 积分',
      'once',
      1200,
      'pending',
      'manual',
      localISO(2026, 4, 2, 23, 59, 59, 500),
      null,
      '',
      0,
      '',
    ],
    // At exact local 2026-04-03 00:00:00 and later (5 orders -> total 14 orders, > 10/page)
    [
      'ord-next1',
      '202604030001',
      memberId,
      'plan',
      'plan-pro',
      '专业版',
      'monthly',
      1999,
      'paid',
      'stripe',
      localISO(2026, 4, 3, 0, 0, 0, 0),
      localISO(2026, 4, 3, 0, 1, 0, 0),
      'stripe-1',
      0,
      '',
    ],
    [
      'ord-next2',
      '202604030002',
      memberId,
      'pack',
      'pack-50',
      '50GB 扩容包',
      'once',
      600,
      'paid',
      'alipay',
      localISO(2026, 4, 3, 9, 0, 0, 0),
      localISO(2026, 4, 3, 9, 1, 0, 0),
      'ali-next2',
      0,
      '',
    ],
    [
      'ord-next3',
      '202604030003',
      memberId,
      'points',
      '300',
      '300 积分',
      'once',
      300,
      'pending',
      'manual',
      localISO(2026, 4, 4, 10, 0, 0, 0),
      null,
      '',
      0,
      '',
    ],
    [
      'ord-next4',
      '202604030004',
      memberId,
      'points',
      '400',
      '400 积分',
      'once',
      400,
      'canceled',
      'wechat',
      localISO(2026, 4, 4, 12, 0, 0, 0),
      null,
      '',
      0,
      '',
    ],
    [
      'ord-next5',
      '202604030005',
      memberId,
      'points',
      '250',
      '250 积分',
      'once',
      250,
      'expired',
      'alipay',
      localISO(2026, 4, 5, 15, 0, 0, 0),
      null,
      '',
      0,
      '',
    ],
  ];

  for (const row of seed) {
    insertOrder.run(...row, 'req-key-' + row[0]);
  }
  db.prepare('DELETE FROM users WHERE id=?').run(goneId);
  db.prepare(
    `INSERT INTO payment_events(channel,event_id,order_id,transaction_id,refund_cents,received_at)
     VALUES('wechat','raw-callback-secret-evt','ord-d1','wx-d1',0,?)`,
  ).run(localISO(2026, 4, 2, 0, 1, 0, 0));

  // Track admin GET requests to ensure locale switch does not re-query.
  const orderRequests = [];
  page.on('request', (r) => {
    const u = new URL(r.url());
    if (u.pathname === '/api/v1/admin/billing/orders' && r.method() === 'GET') {
      orderRequests.push(u.search);
    }
  });

  // 3. Open Admin Billing -> Orders tab.
  await viewport(1280);
  await page.goto(vite + '/admin/billing', { waitUntil: 'networkidle2' });
  await click('.mp-tabs ::-p-text(订单管理)');
  await waitOrdersReady();
  await checkOverflowAndCapture('orders-desktop-zh');

  // Verify initial full summary covers all 14 orders.
  const readSummary = () =>
    page.$eval('.billing-summary', (el) => ({
      orderCount: el.querySelector('[data-summary-field="order_count"]').textContent.trim(),
      amount: el.querySelector('[data-summary-field="amount_cents"]').textContent.trim(),
      net: el.querySelector('[data-summary-field="net_cents"]').textContent.trim(),
      refunded: el.querySelector('[data-summary-field="refunded_cents"]').textContent.trim(),
      paid: el.querySelector('[data-summary-status="paid"]').textContent.trim(),
      pending: el.querySelector('[data-summary-status="pending"]').textContent.trim(),
      refundedStatus: el.querySelector('[data-summary-status="refunded"]').textContent.trim(),
      canceled: el.querySelector('[data-summary-status="canceled"]').textContent.trim(),
      expired: el.querySelector('[data-summary-status="expired"]').textContent.trim(),
    }));

  const fullSummary = await readSummary();
  assert.equal(fullSummary.orderCount, '14 笔');
  assert(fullSummary.amount.includes('312.87'), fullSummary.amount);
  assert(fullSummary.refunded.includes('200.05'), fullSummary.refunded);
  assert(fullSummary.net.includes('86.27'), fullSummary.net);

  // Switch page size to 10/page and verify summary remains identical on Page 2.
  await click('.adm-pager button[role="combobox"]');
  await click('.mp-options [role="option"] ::-p-text(10 条 / 页)');
  await waitOrdersReady();
  assert.equal((await page.$$('.adm-table tbody tr')).length, 10);
  await click('.adm-pager button[aria-label="第 2 页"]');
  await waitOrdersReady();
  assert.equal((await page.$$('.adm-table tbody tr')).length, 4);
  assert.deepEqual(await readSummary(), fullSummary);

  // 4. Verify existing username -> ID detail dialog and single-step offline confirmation (no 复核).
  await click('.adm-pager button[aria-label="第 1 页"]');
  await waitOrdersReady();
  const tableText = await page.$eval('.adm-table', (el) => el.innerText);
  assert(!tableText.includes(memberId), 'user_id should stay hidden until username clicked');
  assert(!tableText.includes('复核'), 'must preserve single-step confirmation');

  await click('.adm-table tbody tr:first-child td button[aria-haspopup="dialog"]');
  await see('.adm-order-detail');
  assert((await page.$eval('.adm-order-detail', (el) => el.innerText)).includes(memberId));
  await click('.adm-dialog [aria-label="关闭"]');

  // Confirm manual pending order (ord-next3, ¥3.00) and verify summary updates immediately.
  const confirmRow = await page.evaluateHandle(() =>
    [...document.querySelectorAll('.adm-table tbody tr')].find((tr) =>
      tr.innerText.includes('202604030003'),
    ),
  );
  const confirmBtn = await confirmRow.asElement().$('::-p-text(确认到账)');
  assert(confirmBtn, 'confirm button missing for manual pending order');
  await confirmBtn.click();
  await click('.adm-dialog .adm-primary');
  await page.waitForFunction(() =>
    document.querySelector('[data-summary-field="net_cents"]')?.textContent?.includes('89.27'),
  );
  assert.equal(db.prepare("SELECT status FROM orders WHERE id='ord-next3'").get().status, 'paid');

  // 5. Filter by local date range 2026-04-02 .. 2026-04-02 (8 matching orders).
  await setDateInput('created_from_date', '2026-04-02');
  await setDateInput('created_to_date', '2026-04-02');
  await page.waitForFunction(
    () =>
      document.querySelector('[data-summary-field="order_count"]')?.textContent?.trim() === '8 笔',
  );
  await waitOrdersReady();
  const daySummary = await readSummary();
  assert.equal(daySummary.orderCount, '8 笔');
  // 1999 + 505 + 500 + 19900 + 5 + 750 + 880 + 1200 = 25739 (¥257.39)
  // refunded: 105 + 19900 = 20005 (¥200.05)
  // net: 1999 + 400 + 0 + 750 + 880 = 4029 (¥40.29)
  assert(daySummary.amount.includes('257.39'), daySummary.amount);
  assert(daySummary.refunded.includes('200.05'), daySummary.refunded);
  assert(daySummary.net.includes('40.29'), daySummary.net);

  // 6. Export CSV for filtered local day, verify browser handoff + UTF-8 BOM + Chinese + precision + zero leaks.
  await page.evaluate(() => {
    window.__csvDownloads = [];
    const origClick = HTMLAnchorElement.prototype.click;
    HTMLAnchorElement.prototype.click = function () {
      if (this.href.startsWith('blob:')) {
        const name = this.download;
        fetch(this.href)
          .then((r) => r.arrayBuffer())
          .then((buf) => window.__csvDownloads.push({ name, bytes: [...new Uint8Array(buf)] }));
        return;
      }
      return origClick.call(this);
    };
  });

  await click('.billing-export-btn');
  await page.waitForFunction(() => window.__csvDownloads.length === 1);
  const zhDownload = await page.evaluate(() => window.__csvDownloads[0]);
  assert.match(zhDownload.name, /^meowpan-orders-\d{8}\.csv$/);
  assert.deepEqual(zhDownload.bytes.slice(0, 3), [0xef, 0xbb, 0xbf], 'CSV must include UTF-8 BOM');
  const zhCsv = new TextDecoder('utf-8').decode(new Uint8Array(zhDownload.bytes.slice(3)));
  assert(zhCsv.startsWith('订单号,用户名,商品名称,'), zhCsv.slice(0, 80));
  assert(
    zhCsv.includes(
      '202604020001,陈小雨,专业版,会员套餐,月付,微信支付,已支付,19.99,0.00,19.99,wx-d1',
    ),
  );
  assert(
    zhCsv.includes(
      '202604020002,陈小雨,100GB 扩容包,容量扩容包,一次性,微信支付,已支付,5.05,1.05,4.00,wx-d2',
    ),
  );
  assert(
    zhCsv.includes(
      '202604020004,已删除用户,专业版年付,会员套餐,年付,支付宝,已退款,199.00,199.00,0.00,ali-d4',
    ),
  );
  assert(
    zhCsv.includes('202604020005,访客,分享访问权限,付费分享,一次性,线下付款,已取消,0.05,0.00,0.00'),
  );
  assert(!zhCsv.includes('202604010001'), 'previous day leaked into CSV');
  assert(!zhCsv.includes('202604030001'), 'next day leaked into CSV');
  for (const secret of [
    'secret-checkout-enc',
    'req-key-',
    'secret-guest-id',
    'secret-seller-id',
    'secret-reviewer',
    'chen-private@example.test',
    '198.51.100.77',
    'private-bio-text',
    'raw-callback-secret-evt',
    memberId,
    goneId,
  ]) {
    assert(!zhCsv.includes(secret), `CSV leaked sensitive field: ${secret}`);
  }

  // 7. Combine status + channel + search on top of the local date range.
  await chooseSelect('全部渠道', '微信支付');
  await chooseSelect('全部状态', '已支付');
  await page.type('.billing-order-tools input[type="search"]', '陈小雨');
  await page.keyboard.press('Enter');
  await page.waitForFunction(
    () =>
      document.querySelector('[data-summary-field="order_count"]')?.textContent?.trim() === '2 笔',
  );
  await waitOrdersReady();
  const comboSummary = await readSummary();
  assert.equal(comboSummary.orderCount, '2 笔');
  assert(comboSummary.amount.includes('25.04'), comboSummary.amount);
  assert(comboSummary.refunded.includes('1.05'), comboSummary.refunded);
  assert(comboSummary.net.includes('23.99'), comboSummary.net);
  await checkOverflowAndCapture('orders-filtered-zh');

  // 8. Export error feedback & retry recovery.
  await page.evaluate(() => {
    const origFetch = window.fetch;
    let failOnce = true;
    window.fetch = async (url, opts) => {
      if (failOnce && String(url).includes('/admin/billing/orders/export')) {
        failOnce = false;
        return new Response(
          JSON.stringify({
            request_id: 'req-export-fail',
            error: { code: 'INTERNAL_ERROR', message: '导出服务暂时不可用', retryable: true },
          }),
          { status: 500, headers: { 'Content-Type': 'application/json' } },
        );
      }
      return origFetch(url, opts);
    };
  });
  await click('.billing-export-btn');
  await see('.billing-order-feedback .adm-error');
  assert(
    (await page.$eval('.billing-order-feedback .adm-error', (el) => el.textContent)).includes(
      '导出服务暂时不可用',
    ),
  );
  await click('.billing-order-feedback .adm-error button');
  await page.waitForFunction(() => window.__csvDownloads.length === 2);
  await page.waitForSelector('.billing-order-feedback .adm-error', { hidden: true });

  // 9. Invalid date range feedback disables export until corrected.
  await setDateInput('created_from_date', '2026-04-05');
  await see('.billing-order-feedback .adm-error');
  assert(
    (await page.$eval('.billing-order-feedback .adm-error', (el) => el.textContent)).includes(
      '开始日期不能晚于结束日期',
    ),
  );
  assert.equal(await page.$eval('.billing-export-btn', (b) => b.disabled), true);

  // 10. Empty state when no orders match + disabled export + Reset restores full list.
  await setDateInput('created_to_date', '2026-04-06');
  await page.waitForFunction(
    () =>
      document.querySelector('[data-summary-field="order_count"]')?.textContent?.trim() === '0 笔',
  );
  await see('.billing-orders-panel .adm-empty');
  assert.equal(await page.$eval('.billing-export-btn', (b) => b.disabled), true);

  await click('.billing-order-toolbar-actions ::-p-text(重置筛选)');
  await page.waitForFunction(
    () =>
      document.querySelector('[data-summary-field="order_count"]')?.textContent?.trim() === '14 笔',
  );
  await waitOrdersReady();

  // 11. Unselected channel filter works.
  await chooseSelect('全部渠道', '未选择渠道');
  await page.waitForFunction(
    () =>
      document.querySelector('[data-summary-field="order_count"]')?.textContent?.trim() === '1 笔',
  );
  assert(
    (await page.$eval('.adm-table', (el) => el.innerText)).includes('202604020003'),
    'unselected channel filter did not match empty payment_method order',
  );

  // 12. Bilingual switch (en-US) without extra API reload + English CSV export.
  await click('.billing-order-toolbar-actions ::-p-text(重置筛选)');
  await page.waitForFunction(
    () =>
      document.querySelector('[data-summary-field="order_count"]')?.textContent?.trim() === '14 笔',
  );
  const reqCountBeforeLocale = orderRequests.length;
  await click('.adm-top [data-set-locale="en-US"]');
  await page.waitForFunction(() => document.documentElement.lang === 'en-US');
  await see('.billing-export-btn ::-p-text(Export CSV)');
  assert.equal(
    orderRequests.length,
    reqCountBeforeLocale,
    'locale switch triggered redundant order reload',
  );
  assert.equal(
    await page.$eval('[data-summary-field="order_count"]', (el) => el.textContent.trim()),
    '14 orders',
  );
  await checkOverflowAndCapture('orders-desktop-en');

  await click('.billing-export-btn');
  await page.waitForFunction(() => window.__csvDownloads.length === 3);
  const enDownload = await page.evaluate(() => window.__csvDownloads[2]);
  const enCsv = new TextDecoder('utf-8').decode(new Uint8Array(enDownload.bytes.slice(3)));
  assert(enCsv.startsWith('Order No.,User,Product,'), enCsv.slice(0, 80));

  // 13. Mobile narrow screens (390px light & 360px dark).
  await viewport(390);
  await checkOverflowAndCapture('orders-mobile-390');
  await click('#admin-theme-btn');
  await viewport(360);
  await checkOverflowAndCapture('orders-mobile-360-dark');

  assert.deepEqual(errors, []);
  console.log(
    'Passed: admin billing orders combined filters, real summary across pages, CSV export security/encoding, error states, bilingual UI and mobile layout.',
  );
});
