// From app/ with Vite running on port 5183. Uses isolated SQLite and disposable test accounts.
// No external payment channel is contacted: only points and manual settlement run.
import assert from 'node:assert/strict';
import { join } from 'node:path';
import { withTestDrive } from './drive-browser.mjs';

const normalize = (value) => (value ?? '').replace(/\s+/g, ' ').trim();
const hasCjk = (value) => /[\u3400-\u9fff]/.test(value ?? '');

const ordersSectionScript = `
  (() => {
    const sections = [...document.querySelectorAll('#main-content section.mp-panel')];
    return sections.find((section) => {
      const heading = section.querySelector(':scope > div > h2');
      return /我的订单|My orders/.test(heading?.textContent ?? '');
    });
  })()
`;

await withTestDrive(async ({ page, db, vite, errors }) => {
  const see = (selector) => page.waitForSelector(selector, { visible: true });
  const waitText = (value) =>
    page.waitForFunction(
      (text) => (document.querySelector('#main-content')?.textContent ?? '').includes(text),
      { timeout: 9000 },
      value,
    );
  const waitModalText = (value) =>
    page.waitForFunction(
      (text) => (document.querySelector('#modal-box')?.textContent ?? '').includes(text),
      { timeout: 9000 },
      value,
    );
  const waitModalClosed = () =>
    page.waitForFunction(() => !(document.querySelector('#modal-box')?.textContent ?? '').trim());
  const clickButton = async (scope, label) => {
    const clicked = await page.evaluate(
      ({ scope, label }) => {
        const root = document.querySelector(scope);
        const button = [...(root?.querySelectorAll('button') ?? [])].find(
          (item) => (item.textContent ?? '').replace(/\s+/g, ' ').trim() === label,
        );
        if (!button) return false;
        button.click();
        return true;
      },
      { scope, label },
    );
    assert.ok(clicked, `missing button "${label}" in ${scope}`);
  };
  const clickButtonContaining = async (scope, label) => {
    const clicked = await page.evaluate(
      ({ scope, label }) => {
        const root = document.querySelector(scope);
        const button = [...(root?.querySelectorAll('button') ?? [])].find((item) =>
          (item.textContent ?? '').replace(/\s+/g, ' ').trim().includes(label),
        );
        if (!button) return false;
        button.click();
        return true;
      },
      { scope, label },
    );
    assert.ok(clicked, `missing button containing "${label}" in ${scope}`);
  };
  const clickCardButton = async (heading, label) => {
    const clicked = await page.evaluate(
      ({ heading, label }) => {
        const card = [...document.querySelectorAll('#main-content section.mp-panel')].find(
          (section) =>
            (section.querySelector('h2, h3')?.textContent ?? '').replace(/\s+/g, ' ').trim() ===
            heading,
        );
        const button = [...(card?.querySelectorAll('button') ?? [])].find(
          (item) => (item.textContent ?? '').replace(/\s+/g, ' ').trim() === label,
        );
        if (!button) return false;
        button.click();
        return true;
      },
      { heading, label },
    );
    assert.ok(clicked, `missing button "${label}" in card "${heading}"`);
  };
  const orderRows = () =>
    page.evaluate((script) => {
      const section = eval(script);
      return [...(section?.querySelectorAll('.mp-line') ?? [])].map((row) =>
        (row.textContent ?? '').replace(/\s+/g, ' ').trim(),
      );
    }, ordersSectionScript);
  const orderRow = (orderNo) =>
    page.evaluate(
      ({ script, orderNo }) => {
        const section = eval(script);
        const row = [...(section?.querySelectorAll('.mp-line') ?? [])].find((item) =>
          (item.textContent ?? '').includes(orderNo),
        );
        return (row?.textContent ?? '').replace(/\s+/g, ' ').trim();
      },
      { script: ordersSectionScript, orderNo },
    );
  const waitOrderRow = (orderNo, fragment) =>
    page.waitForFunction(
      ({ script, orderNo, fragment }) => {
        const section = eval(script);
        const row = [...(section?.querySelectorAll('.mp-line') ?? [])].find((item) =>
          (item.textContent ?? '').includes(orderNo),
        );
        return (row?.textContent ?? '').includes(fragment);
      },
      { timeout: 9000 },
      { script: ordersSectionScript, orderNo, fragment },
    );
  const clickOrderButton = async (orderNo, label) => {
    const clicked = await page.evaluate(
      ({ script, orderNo, label }) => {
        const section = eval(script);
        const row = [...(section?.querySelectorAll('.mp-line') ?? [])].find((item) =>
          (item.textContent ?? '').includes(orderNo),
        );
        const button = [...(row?.querySelectorAll('button') ?? [])].find(
          (item) => (item.textContent ?? '').replace(/\s+/g, ' ').trim() === label,
        );
        if (!button) return false;
        button.click();
        return true;
      },
      { script: ordersSectionScript, orderNo, label },
    );
    assert.ok(clicked, `missing button "${label}" on ${orderNo}`);
  };
  const clickOrdersButton = (label) =>
    page.evaluate(
      ({ script, label }) => {
        const section = eval(script);
        const button = [...(section?.querySelectorAll('button') ?? [])].find(
          (item) => (item.textContent ?? '').replace(/\s+/g, ' ').trim() === label,
        );
        if (!button) return false;
        button.click();
        return true;
      },
      { script: ordersSectionScript, label },
    );
  const typeInto = async (selector, value) => {
    await page.click(selector, { clickCount: 3 });
    await page.keyboard.press('Backspace');
    if (value) await page.type(selector, value);
  };
  const openHistory = () =>
    page.evaluate(() => {
      const details = document.querySelector('#main-content details.mp-panel');
      if (details) details.open = true;
    });
  const historyRows = () =>
    page.evaluate(() =>
      [...document.querySelectorAll('#main-content details.mp-panel .mp-line')].map((row) =>
        (row.textContent ?? '').replace(/\s+/g, ' ').trim(),
      ),
    );
  const setLocale = async (locale) => {
    const selector = `[data-set-locale="${locale}"]`;
    await see(selector);
    await page.click(selector);
    await page.waitForFunction((value) => document.documentElement.lang === value, {}, locale);
  };
  const checkLayout = async (name) => {
    const report = await page.evaluate(async () => {
      await Promise.all(
        document
          .getAnimations()
          .filter((animation) => animation.effect?.getTiming().iterations !== Infinity)
          .map((animation) => animation.finished.catch(() => {})),
      );
      const root = document.querySelector('#main-content');
      const targets = [
        document.documentElement,
        document.body,
        root,
        ...(root
          ? root.querySelectorAll(
              '.mp-stack, .mp-panel, .mp-grid, .mp-row, .mp-split, .mp-line, form, .mp-tabs, .mp-pagination, .mp-copy, details',
            )
          : []),
      ].filter(Boolean);
      const overflow = targets
        .filter(
          (element) => element.clientWidth > 0 && element.scrollWidth > element.clientWidth + 2,
        )
        .map(
          (element) =>
            `${element.tagName}.${element.className}:${element.scrollWidth}>${element.clientWidth}`,
        );
      const tiny = [];
      for (const element of root?.querySelectorAll('*') ?? []) {
        if (element.childElementCount > 0) continue;
        const text = (element.textContent ?? '').trim();
        if (!text) continue;
        const style = getComputedStyle(element);
        if (style.display === 'none' || style.visibility === 'hidden') continue;
        if (parseFloat(style.fontSize) < 11.9)
          tiny.push(`${element.tagName}.${element.className}:${style.fontSize}:${text}`);
      }
      return { overflow, tiny };
    });
    if (process.env.BROWSE_SHOTS)
      await page.screenshot({ path: join(process.env.BROWSE_SHOTS, `billing-${name}.png`) });
    assert.deepEqual(report.overflow, [], `overflow in ${name}`);
    assert.deepEqual(report.tiny, [], `font below 12px in ${name}`);
  };
  const checkModalLayout = async (name) => {
    const report = await page.evaluate(async () => {
      await Promise.all(
        document
          .getAnimations()
          .filter((animation) => animation.effect?.getTiming().iterations !== Infinity)
          .map((animation) => animation.finished.catch(() => {})),
      );
      const box = document.getElementById('modal-box');
      if (!box) return { missing: true };
      const nodes = [
        box,
        ...box.querySelectorAll(
          '.mp-popup, .mp-panel, .mp-stack, .mp-split, .mp-row, .mp-copy, button, code',
        ),
      ];
      const overflow = nodes
        .filter(
          (element) => element.clientWidth > 0 && element.scrollWidth > element.clientWidth + 2,
        )
        .map(
          (element) =>
            `${element.tagName}.${element.className}:${element.scrollWidth}>${element.clientWidth}`,
        );
      const tiny = [];
      for (const element of box.querySelectorAll('*')) {
        if (element.childElementCount > 0) continue;
        const text = (element.textContent ?? '').trim();
        if (!text) continue;
        const style = getComputedStyle(element);
        if (style.display === 'none' || style.visibility === 'hidden') continue;
        if (parseFloat(style.fontSize) < 11.9)
          tiny.push(`${element.tagName}.${element.className}:${style.fontSize}:${text}`);
      }
      const rect = box.getBoundingClientRect();
      return {
        overflow,
        tiny,
        outside:
          rect.left < -1 ||
          rect.right > window.innerWidth + 1 ||
          rect.top < -1 ||
          rect.bottom > window.innerHeight + 1,
        bounds: [
          rect.left,
          rect.top,
          rect.right,
          rect.bottom,
          window.innerWidth,
          window.innerHeight,
        ],
      };
    });
    if (process.env.BROWSE_SHOTS)
      await page.screenshot({
        path: join(process.env.BROWSE_SHOTS, `billing-${name}.png`),
      });
    assert.equal(report.missing, undefined, `modal missing in ${name}`);
    assert.deepEqual(report.overflow, [], `modal overflow in ${name}`);
    assert.deepEqual(report.tiny, [], `modal font below 12px in ${name}`);
    assert.equal(report.outside, false, `modal outside viewport in ${name}: ${report.bounds}`);
  };

  // 1. Isolated admin creates a normal user and two real points redeem codes.
  const password = crypto.randomUUID() + 'Aa1';
  const redeemCodes = await page.evaluate(
    async ({ password }) => {
      const { api } = await import('/src/lib/api.ts');
      await api.auth.register({
        name: '站点管理员',
        email: 'owner@example.test',
        password,
      });
      await api.admin.createUser({
        name: '林测试',
        email: 'billing@example.test',
        password,
        role: 'user',
      });
      const codes = await api.admin.billing.generate({ type: 'points', points: 5000, count: 2 });
      await api.auth.logout();
      await api.auth.login({ email: 'billing@example.test', password });
      return codes.map((code) => code.code);
    },
    { password },
  );
  assert.equal(redeemCodes.length, 2);
  const user = db.prepare('SELECT id FROM users WHERE email=?').get('billing@example.test');
  assert.ok(user?.id, 'temporary billing user was not created');
  db.prepare(
    "UPDATE storage_packs SET price_cents=1200, duration_days=30 WHERE id='pack-100'",
  ).run();
  db.prepare("UPDATE storage_packs SET price_cents=2500 WHERE id='pack-500'").run();

  // 2. Chinese page: empty orders, empty points history, plans, packs, tabs and meter.
  await page.goto(vite + '/billing', { waitUntil: 'networkidle2' });
  await waitText('我的订单');
  await waitText('会员套餐');
  await waitText('容量扩容包');
  await waitText('可用积分 0');
  await waitText('100 积分抵 1 元 / 分享收益 80%');
  await waitText('暂无订单');
  await waitText('当前套餐');
  await waitText('100GB 扩容包');
  await waitText('30 天');
  await waitText('永久');
  await waitText('购买 ¥12.00');
  await see('#main-content [role="meter"][aria-label="已用空间"]');
  await openHistory();
  await waitText('暂无积分明细');
  await clickButton('#main-content .mp-tabs', '年付');
  await waitText('¥190.00');
  await clickButton('#main-content .mp-tabs', '月付');
  await waitText('¥19.00');

  // 3. Seed realistic orders across dates, statuses and channels.
  const insertOrder = db.prepare(`INSERT INTO orders(
    id, order_no, user_id, type, product_id, product_name, cycle, amount_cents, status,
    payment_method, quota_bytes, group_id, duration_days, created_at, paid_at, expires_at,
    refunded_cents, refund_request, checkout_until
  ) VALUES(?,?,?,?,?,?,?,?,?,?,0,'',0,?,?,?,?,?,?)`);
  const base = Date.UTC(2026, 3, 2, 0, 0, 0);
  const hour = (index) => new Date(base + index * 3600000).toISOString();
  const seedOrders = [
    [
      'ord-0001',
      'ORD-20260402-0001',
      'plan',
      'plan-pro',
      'Pro 专业版',
      'monthly',
      1900,
      'paid',
      'wechat',
      hour(1),
      hour(1),
      '2026-05-02T00:00:00.000Z',
      0,
      '',
      null,
    ],
    [
      'ord-0002',
      'ORD-20260402-0002',
      'points',
      '500',
      '500 积分',
      'once',
      500,
      'paid',
      'points',
      hour(2),
      hour(2),
      null,
      0,
      '',
      null,
    ],
    [
      'ord-0003',
      'ORD-20260402-0003',
      'pack',
      'pack-100',
      '100GB 扩容包',
      'once',
      1200,
      'paid',
      'points',
      hour(3),
      hour(3),
      null,
      0,
      '',
      null,
    ],
    [
      'ord-0004',
      'ORD-20260402-0004',
      'plan',
      'plan-ultra',
      '旗舰版',
      'yearly',
      49000,
      'refunded',
      'alipay',
      hour(4),
      hour(4),
      null,
      49000,
      '',
      null,
    ],
    [
      'ord-0005',
      'ORD-20260402-0005',
      'points',
      '800',
      '800 积分',
      'once',
      800,
      'expired',
      'custom',
      hour(5),
      hour(5),
      null,
      0,
      'required',
      null,
    ],
    [
      'ord-0006',
      'ORD-20260402-0006',
      'plan',
      'plan-pro',
      'Pro 专业版',
      'monthly',
      1900,
      'paid',
      'stripe',
      hour(6),
      hour(6),
      null,
      0,
      'processing',
      null,
    ],
    [
      'ord-0007',
      'ORD-20260402-0007',
      'plan',
      'plan-pro',
      'Pro 专业版',
      'monthly',
      1900,
      'paid',
      'alipay',
      hour(7),
      hour(7),
      null,
      500,
      '',
      null,
    ],
    [
      'ord-0008',
      'ORD-20260402-0008',
      'points',
      '1200',
      '1200 积分',
      'once',
      1200,
      'pending',
      'manual',
      hour(8),
      null,
      null,
      0,
      '',
      null,
    ],
    [
      'ord-0009',
      'ORD-20260402-0009',
      'plan',
      'plan-pro',
      'Pro 专业版',
      'monthly',
      1900,
      'pending',
      '',
      hour(9),
      null,
      null,
      0,
      '',
      '2026-04-03T00:00:00.000Z',
    ],
    [
      'ord-0010',
      'ORD-20260402-0010',
      'plan',
      'plan-pro',
      'Pro 专业版',
      'monthly',
      1900,
      'pending',
      'wechat',
      hour(10),
      null,
      null,
      0,
      '',
      '2099-01-01T00:00:00.000Z',
    ],
    [
      'ord-0011',
      'ORD-20260402-0011',
      'share',
      'shr-1',
      '分享访问权限',
      'once',
      500,
      'pending',
      '',
      hour(11),
      null,
      null,
      0,
      '',
      null,
    ],
    [
      'ord-0012',
      'ORD-20260402-0012',
      'plan',
      'plan-custom',
      'Custom plan',
      'biennial',
      300,
      'archived',
      'crypto',
      hour(12),
      null,
      null,
      0,
      '',
      null,
    ],
  ];
  for (const order of seedOrders) {
    insertOrder.run(
      order[0],
      order[1],
      user.id,
      order[2],
      order[3],
      order[4],
      order[5],
      order[6],
      order[7],
      order[8],
      order[9],
      order[10],
      order[11],
      order[12],
      order[13],
      order[14],
    );
  }
  assert.equal(
    db.prepare('SELECT COUNT(*) AS count FROM orders WHERE user_id=?').get(user.id).count,
    12,
  );
  await clickOrdersButton('刷新');
  await waitOrderRow('ORD-20260402-0012', '未知状态');
  assert.equal((await orderRows()).length, 10, 'page one shows ten orders');
  await waitText('共 12 项');
  const unknownRow = normalize(await orderRow('ORD-20260402-0012'));
  assert.match(unknownRow, /Custom plan \/ 未知周期/);
  assert.match(unknownRow, /未知状态/);
  assert.match(unknownRow, /其他支付方式/);
  for (const raw of ['archived', 'biennial', 'crypto']) {
    assert.equal(unknownRow.includes(raw), false, `raw enum leaked: ${raw}`);
  }
  const manualPending = normalize(await orderRow('ORD-20260402-0008'));
  assert.match(manualPending, /1200 积分 \/ 一次性/);
  assert.match(manualPending, /线下付款/);
  assert.match(manualPending, /待支付/);
  assert.match(manualPending, /查看进度/);
  assert.match(manualPending, /取消订单/);
  const expiredPending = normalize(await orderRow('ORD-20260402-0009'));
  assert.match(expiredPending, /支付链接已过期/);
  assert.match(expiredPending, /取消订单/);
  assert.equal(expiredPending.includes('继续支付'), false);
  const futurePending = normalize(await orderRow('ORD-20260402-0010'));
  assert.match(futurePending, /待支付/);
  assert.match(futurePending, /继续支付/);
  assert.match(futurePending, /微信支付/);
  assert.equal(futurePending.includes('取消订单'), false);
  const sharePending = normalize(await orderRow('ORD-20260402-0011'));
  assert.match(sharePending, /分享访问权限 \/ 一次性/);
  assert.match(sharePending, /请从分享链接支付/);
  assert.match(sharePending, /取消订单/);
  const refundRequired = normalize(await orderRow('ORD-20260402-0005'));
  assert.match(refundRequired, /800 积分 \/ 一次性/);
  assert.match(refundRequired, /在线支付/);
  assert.match(refundRequired, /逾期到账，待退款/);
  assert.match(normalize(await orderRow('ORD-20260402-0006')), /退款处理中/);
  assert.match(normalize(await orderRow('ORD-20260402-0007')), /已退 ¥5\.00/);
  assert.match(normalize(await orderRow('ORD-20260402-0004')), /已退款/);
  assert.match(normalize(await orderRow('ORD-20260402-0003')), /100GB 扩容包 \/ 一次性/);
  assert.match(normalize(await orderRow('ORD-20260402-0003')), /积分/);
  assert.match(normalize(await orderRow('ORD-20260402-0003')), /已支付/);
  await page.click('#main-content .mp-pagination button[aria-label="下一页"]');
  await waitOrderRow('ORD-20260402-0001', '到期');
  assert.equal((await orderRows()).length, 2, 'page two shows the remaining two orders');
  assert.match(normalize(await orderRow('ORD-20260402-0001')), /Pro 专业版 \/ 月付/);
  assert.match(normalize(await orderRow('ORD-20260402-0001')), /微信支付/);
  assert.match(normalize(await orderRow('ORD-20260402-0001')), /已支付/);
  assert.match(normalize(await orderRow('ORD-20260402-0002')), /500 积分 \/ 一次性/);
  await page.click('#main-content .mp-pagination button[aria-label="上一页"]');
  await waitOrderRow('ORD-20260402-0012', '未知状态');

  // 4. Manual pending order opens the payment dialog with the order number only.
  await clickOrderButton('ORD-20260402-0008', '查看进度');
  await waitModalText('订单支付');
  await waitModalText('1200 积分');
  await waitModalText('一次性');
  await waitModalText('等待管理员确认到账');
  await waitModalText('请向站点管理员提供订单号');
  await waitModalText('复制订单号');
  assert.match(await page.$eval('#modal-box code', (el) => el.textContent.trim()), /^ORD-/);
  await page.click('#modal-box button[aria-label="关闭"]');
  await waitModalClosed();

  // 5. The localized cancellation dialog can be dismissed without closing the order.
  await clickOrderButton('ORD-20260402-0009', '取消订单');
  await waitModalText('取消订单');
  await waitModalText('取消「Pro 专业版」的待支付订单？');
  await waitModalText('保留订单');
  await clickButton('#modal-box', '保留订单');
  await waitModalClosed();
  assert.match(normalize(await orderRow('ORD-20260402-0009')), /支付链接已过期/);

  // 6. Redeem code error and real points credit; history reloads with the new entry.
  await typeInto('form.mp-panel input[name="code"]', 'BAD-CODE');
  await clickButton('form.mp-panel', '立即激活');
  await see('form.mp-panel .mp-status-error');
  assert.match(
    await page.$eval('form.mp-panel .mp-status-error', (el) => el.textContent),
    /兑换码无效或已过期/,
  );
  await typeInto('form.mp-panel input[name="code"]', redeemCodes[0]);
  await clickButton('form.mp-panel', '立即激活');
  await page.waitForSelector('form.mp-panel .mp-status-error', { hidden: true });
  await waitText('可用积分 5,000');
  await openHistory();
  await page.waitForFunction(
    () =>
      [...document.querySelectorAll('#main-content details.mp-panel .mp-line')].some((row) =>
        (row.textContent ?? '').includes('+5000'),
      ),
    { timeout: 9000 },
  );
  const credited = await historyRows();
  assert.ok(
    credited.some((row) => row.includes('兑换码') && row.includes('+5000')),
    credited.join(' | '),
  );

  // 7. Subscribe to Pro with points; payment completes immediately and updates membership.
  await clickCardButton('Pro 专业版', '立即订阅');
  await waitModalText('订单支付');
  await waitModalText('Pro 专业版');
  await waitModalText('¥19.00');
  await waitModalText('使用 1900 积分');
  await waitModalText('余额 5,000');
  await clickButtonContaining('#modal-box', '使用 1900 积分');
  await waitModalClosed();
  await waitText('可用积分 3,100');
  await page.waitForFunction(
    () => {
      const cards = [...document.querySelectorAll('#main-content section.mp-panel')];
      return cards.some(
        (card) =>
          (card.textContent ?? '').includes('当前套餐') &&
          (card.textContent ?? '').includes('Pro 专业版') &&
          (card.textContent ?? '').includes('续订'),
      );
    },
    { timeout: 9000 },
  );
  await page.waitForFunction(
    () => {
      const sections = [...document.querySelectorAll('#main-content section.mp-panel')];
      const orders = sections.find((section) =>
        /我的订单/.test(section.querySelector(':scope > div > h2')?.textContent ?? ''),
      );
      const rows = [...(orders?.querySelectorAll('.mp-line') ?? [])];
      return rows.some(
        (row) =>
          (row.textContent ?? '').includes('Pro 专业版 / 月付') &&
          (row.textContent ?? '').includes('已支付') &&
          (row.textContent ?? '').includes('¥19.00'),
      );
    },
    { timeout: 9000 },
  );
  await openHistory();
  await page.waitForFunction(
    () =>
      [...document.querySelectorAll('#main-content details.mp-panel .mp-line')].some(
        (row) =>
          (row.textContent ?? '').includes('订单消费') && (row.textContent ?? '').includes('-1900'),
      ),
    { timeout: 9000 },
  );

  // 8. Manual pack purchase stays pending for single administrator confirmation.
  await clickCardButton('100GB 扩容包', '购买 ¥12.00');
  await waitModalText('订单支付');
  await waitModalText('一次性');
  await waitModalText('线下付款');
  await clickButtonContaining('#modal-box', '线下付款');
  await waitModalText('等待管理员确认到账');
  await waitModalText('请向站点管理员提供订单号');
  const pendingOrderNo = await page.$eval('#modal-box code', (el) => el.textContent.trim());
  assert.ok(pendingOrderNo && !/\s/.test(pendingOrderNo), 'pending order number missing');
  await page.click('#modal-box button[aria-label="关闭"]');
  await waitModalClosed();
  await waitOrderRow(pendingOrderNo, '待支付');
  await waitOrderRow(pendingOrderNo, '查看进度');
  assert.match(await page.$eval('#main-content', (el) => el.textContent), /可用积分 3,100/);

  // 9. English: all billing surfaces, product names, enums and checkout text switch.
  await setLocale('en-US');
  await waitText('My orders');
  await waitText('Membership plans');
  await waitText('Available points 3,100');
  await waitText('100 points = CN¥1.00 / Share revenue 80%');
  await waitText('Ultra');
  await waitText('Free');
  await waitText('30 days');
  await waitText('Permanent');
  await waitText('Buy CN¥12.00');
  await see('#main-content [role="meter"][aria-label="Storage used"]');
  const ordersEn = await page.evaluate((script) => {
    const section = eval(script);
    return (section?.textContent ?? '').replace(/\s+/g, ' ').trim();
  }, ordersSectionScript);
  assert.equal(hasCjk(ordersEn), false, `Chinese text left in English orders: ${ordersEn}`);
  for (const text of [
    'Paid',
    'Pending',
    'Refunded',
    'Late payment, refund due',
    'Refund in progress',
    'Refunded CN¥5.00',
    'Payment link expired',
    'Continue payment',
    'View status',
    'Cancel order',
    'Pay from the share link',
    'WeChat Pay',
    'Offline payment',
    'Online payment',
    'Other payment method',
    'Unknown status',
    'Unknown billing cycle',
    'Custom plan / Unknown billing cycle',
    'Pro / Monthly',
    '100 GB storage pack / One-time',
    '800 points / One-time',
    'Share access / One-time',
  ]) {
    assert.ok(ordersEn.includes(text), `missing English order text: ${text}`);
  }
  for (const raw of ['archived', 'biennial', 'crypto']) {
    assert.equal(ordersEn.includes(raw), false, `raw enum leaked: ${raw}`);
  }
  await openHistory();
  assert.equal(
    hasCjk(await page.$eval('#main-content', (el) => el.textContent)),
    false,
    'Chinese text remains in the English billing page',
  );

  // 10. English error state and reload recovery on real order data.
  await page.evaluate(() => {
    const original = window.fetch;
    window.__billingFailOrders = true;
    window.fetch = async (input, init) => {
      const url =
        typeof input === 'string' ? input : input instanceof Request ? input.url : String(input);
      const method = init?.method ?? (input instanceof Request ? input.method : 'GET');
      if (
        window.__billingFailOrders &&
        method === 'GET' &&
        url.includes('/api/v1/billing/orders')
      ) {
        window.__billingFailOrders = false;
        return new Response(
          JSON.stringify({
            request_id: 'req-billing-fail',
            error: {
              code: 'INTERNAL_ERROR',
              message: '订单服务暂时不可用',
              retryable: true,
            },
          }),
          { status: 500, headers: { 'Content-Type': 'application/json' } },
        );
      }
      return original(input, init);
    };
  });
  await clickOrdersButton('Refresh');
  await page.waitForFunction(
    (script) => {
      const section = eval(script);
      return Boolean(section?.querySelector('.mp-status-error'));
    },
    { timeout: 9000 },
    ordersSectionScript,
  );
  const orderError = await page.evaluate((script) => {
    const section = eval(script);
    return section?.querySelector('.mp-status-error')?.textContent ?? '';
  }, ordersSectionScript);
  assert.match(orderError, /Server error\. Try again later\./);
  assert.equal(hasCjk(orderError), false, orderError);
  assert.equal(await clickOrdersButton('Reload'), true, 'orders reload button missing');
  await waitOrderRow('ORD-20260402-0012', 'Unknown status');
  assert.equal((await orderRows()).length, 10);

  // 11. English manual checkout dialog.
  await clickOrderButton(pendingOrderNo, 'View status');
  await waitModalText('Checkout');
  await waitModalText('100 GB storage pack');
  await waitModalText('One-time');
  await waitModalText('CN¥12.00');
  await waitModalText('Awaiting admin confirmation');
  await waitModalText('Send this order number to the site administrator.');
  await waitModalText('Copy order number');
  assert.equal(hasCjk(await page.$eval('#modal-box', (el) => el.textContent)), false);
  await page.click('#modal-box button[aria-label="Close"]');
  await waitModalClosed();

  // 12. English invalid redeem code shows a translated error.
  await typeInto('form.mp-panel input[name="code"]', 'BAD-CODE-EN');
  await clickButton('form.mp-panel', 'Activate');
  await see('form.mp-panel .mp-status-error');
  const redeemError = await page.$eval('form.mp-panel .mp-status-error', (el) =>
    el.textContent.trim(),
  );
  assert.match(redeemError, /Check the details you entered\./);
  assert.equal(hasCjk(redeemError), false, redeemError);

  // 13. English cancellation dialog and real cancel response.
  await clickOrderButton(pendingOrderNo, 'Cancel order');
  await waitModalText('Cancel order');
  await waitModalText('Cancel the unpaid order for “100 GB storage pack”?');
  await waitModalText('Keep order');
  await clickButton('#modal-box', 'Cancel order');
  await waitModalClosed();
  await waitOrderRow(pendingOrderNo, 'Canceled');
  assert.equal((await orderRow(pendingOrderNo)).includes('View status'), false);
  assert.equal((await orderRow(pendingOrderNo)).includes('Cancel order'), false);

  // 14. Desktop and 390px mobile layout, font floor, and mobile checkout dialog.
  await page.setViewport({ width: 1440, height: 920 });
  await checkLayout('desktop-en');
  await page.setViewport({ width: 390, height: 844 });
  await checkLayout('mobile-en');
  await clickOrderButton('ORD-20260402-0008', 'View status');
  await waitModalText('Checkout');
  await waitModalText('Awaiting admin confirmation');
  await checkModalLayout('checkout-mobile-en');
  await page.click('#modal-box button[aria-label="Close"]');
  await waitModalClosed();
  await setLocale('zh-CN');
  await waitText('我的订单');
  await waitText('可用积分 3,100');
  await checkLayout('mobile-zh');
  await see('#main-content [role="meter"][aria-label="已用空间"]');

  assert.deepEqual(errors, [], `page errors: ${errors.join(' | ')}`);
});
