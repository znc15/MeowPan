// Run from app/ with Vite on localhost:5183. All accounts, tokens and WebDAV rows are temporary.
import assert from 'node:assert/strict';
import { join } from 'node:path';
import { withTestDrive } from './drive-browser.mjs';

await withTestDrive(async ({ page, browser, db, vite, errors, apiOrigin }) => {
  const see = (p, sel) => p.waitForSelector(sel, { visible: true });
  const click = async (p, sel) => {
    await see(p, sel);
    await p.click(sel);
  };
  const text = (p, sel) => p.$eval(sel, (el) => (el.textContent ?? '').replace(/\s+/g, ' ').trim());
  const count = (p, sel) => p.$$eval(sel, (els) => els.length);
  const waitCount = (p, sel, n) =>
    p.waitForFunction(
      (selector, total) => document.querySelectorAll(selector).length === total,
      { timeout: 9000 },
      sel,
      n,
    );
  const waitText = (p, sel, fragment) =>
    p.waitForFunction(
      (selector, value) => (document.querySelector(selector)?.textContent ?? '').includes(value),
      { timeout: 9000 },
      sel,
      fragment,
    );
  const waitBody = (p, fragment) =>
    p.waitForFunction((value) => (document.body.textContent ?? '').includes(value), {}, fragment);
  const searchSection = async (p, section, value) => {
    const input = await see(p, section + ' input[role="searchbox"]');
    await input.click({ clickCount: 3 });
    await p.keyboard.press('Backspace');
    if (value) await input.type(value);
  };
  const pickOption = async (p, section, label) => {
    await click(p, section + ' [role="combobox"]');
    await see(p, '.mp-options [role="option"]');
    await p.evaluate((optionLabel) => {
      const option = [...document.querySelectorAll('.mp-options [role="option"]')].find(
        (el) => (el.textContent ?? '').trim() === optionLabel,
      );
      if (!option) throw new Error('Option not found');
      option.click();
    }, label);
    await p.waitForSelector('.mp-options', { hidden: true });
  };
  const noOverflow = async (p, label) => {
    const issues = await p.evaluate(async () => {
      await Promise.all(
        document
          .getAnimations()
          .filter((a) => a.effect.getTiming().iterations !== Infinity)
          .map((a) => a.finished.catch(() => {})),
      );
      const nodes = [
        document.body,
        document.querySelector('#app'),
        document.querySelector('#content-scroll'),
        document.querySelector('#main-content'),
        document.querySelector('.profile-center'),
        ...document.querySelectorAll(
          '.profile-center .mp-panel,.profile-center .profile-item,.profile-center .profile-tools,.profile-center .profile-stat-grid,.profile-center .profile-empty,.profile-center .profile-tabs .mp-tabs',
        ),
      ];
      return nodes
        .filter(Boolean)
        .filter((el) => el.clientWidth > 0 && el.scrollWidth > el.clientWidth + 2)
        .map((el) => `${el.id || el.className || el.tagName}:${el.scrollWidth}>${el.clientWidth}`);
    });
    assert.deepEqual(issues, [], label);
  };
  const shots = async (p, name) => {
    if (process.env.BROWSE_SHOTS)
      await p.screenshot({ path: join(process.env.BROWSE_SHOTS, 'profile-' + name + '.png') });
  };
  const tab = (label) => page.click('.profile-tabs ::-p-text(' + label + ')');
  const tokenRequests = [];
  page.on('request', (request) => {
    if (request.method() !== 'POST') return;
    const url = new URL(request.url());
    if (url.pathname !== '/api/v1/auth/tokens') return;
    try {
      tokenRequests.push(JSON.parse(request.postData() || '{}'));
    } catch {
      tokenRequests.push(null);
    }
  });
  const secondSession = async () => {
    const context = await browser.createBrowserContext();
    const extra = await context.newPage();
    await extra.setUserAgent(
      'Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.0 Mobile/15E148 Safari/604.1',
    );
    await extra.setRequestInterception(true);
    extra.on('request', (request) => {
      const url = new URL(request.url());
      if (url.pathname.startsWith('/api/'))
        return request.continue({ url: apiOrigin + url.pathname + url.search });
      return request.continue();
    });
    await extra.goto(vite, { waitUntil: 'networkidle2' });
    await extra.evaluate(
      async ({ email, password }) => {
        const { api } = await import('/src/lib/api.ts');
        await api.auth.login({ email, password, remember_me: false });
      },
      { email, password },
    );
    await context.close();
  };

  const email = 'profile@example.test';
  const password = crypto.randomUUID() + 'Aa1';
  await page.evaluate(
    async ({ email, name, password }) => {
      const { api } = await import('/src/lib/api.ts');
      await api.auth.register({ email, name, password });
    },
    { email, name: '林清', password },
  );
  await page.goto(vite + '/profile', { waitUntil: 'networkidle2' });
  await see(page, '#profile-save-btn');
  await see(page, '[data-profile-stat="tokens"]');
  assert.match(await text(page, '.profile-tabs'), /概览/);
  assert.equal(await text(page, '[data-profile-stat="tokens"] strong'), '0');

  await click(page, '#profile-name-input');
  await page.$eval('#profile-name-input', (el) => el.select());
  await page.keyboard.type('林清修订');
  await click(page, '#profile-bio-input');
  await page.keyboard.type('摄影与归档');
  await click(page, '.profile-colors button[aria-label="绿色"]');
  await click(page, '#profile-save-btn');
  await waitBody(page, '资料已保存');
  await waitText(page, '.profile-center', '林清修订');
  await page.reload({ waitUntil: 'networkidle2' });
  await see(page, '#profile-save-btn');
  assert.equal(await page.$eval('#profile-name-input', (el) => el.value), '林清修订');
  assert.equal(await page.$eval('#profile-bio-input', (el) => el.value), '摄影与归档');
  await noOverflow(page, 'overview desktop');
  await shots(page, 'overview-zh');

  const tokenNames = [
    'Nightly backup',
    ...Array.from({ length: 10 }, (_, i) => `Seeded token ${String(i + 1).padStart(2, '0')}`),
    'Expired export',
  ];
  await page.evaluate(async (names) => {
    const { api } = await import('/src/lib/api.ts');
    await api.bootstrap();
    for (const name of names) {
      await api.auth.tokens.create({ name, scope: name === 'Nightly backup' ? 'write' : 'read' });
    }
  }, tokenNames);
  db.prepare(
    "UPDATE api_tokens SET expires_at='2020-01-01T00:00:00Z' WHERE name='Expired export'",
  ).run();
  db.prepare(
    "UPDATE api_tokens SET last_used_at='2026-12-19T08:00:00Z' WHERE name='Nightly backup'",
  ).run();

  await page.evaluate(async () => {
    const { api } = await import('/src/lib/api.ts');
    await api.bootstrap();
    for (const name of ['docs', 'photos', 'media', 'ephemeral']) {
      await api.files.createFolder({ parent_id: 'root', display_name: name });
    }
    for (let i = 1; i <= 11; ++i) {
      await api.webdav.create({
        name:
          i === 1
            ? 'Laptop sync'
            : i === 3
              ? 'Disabled mount'
              : `Mount ${String(i).padStart(2, '0')}`,
        root_path: i === 2 ? '/docs' : '/',
        read_only: i === 2,
        enabled: i !== 3,
        password: 'StrongPass!2026',
      });
    }
  });
  const folderIds = Object.fromEntries(
    db
      .prepare(
        "SELECT id, display_name FROM nodes WHERE kind='folder' AND deleted_at IS NULL AND display_name IN ('docs','photos','media','ephemeral')",
      )
      .all()
      .map((row) => [row.display_name, row.id]),
  );
  assert.equal(Object.keys(folderIds).length, 4);

  await tab('API Token');
  await see(page, '[data-profile-section="tokens"]');
  await see(page, '.profile-token');
  await waitCount(page, '.profile-token', 10);
  assert.match(await text(page, '.profile-token'), /创建于/);
  await click(page, '[data-profile-section="tokens"] .mp-pagination [aria-label="下一页"]');
  await waitCount(page, '.profile-token', 2);
  await click(page, '[data-profile-section="tokens"] .mp-pagination [aria-label="上一页"]');
  await waitCount(page, '.profile-token', 10);

  await click(page, '#profile-token-name');
  await page.keyboard.type('UI created token');
  await pickOption(page, '#profile-token-form', '读写');
  tokenRequests.length = 0;
  await click(page, '#profile-token-create');
  await see(page, '.mp-popup');
  await waitText(page, '.mp-popup', 'API Token 已创建');
  assert.ok((await count(page, '.mp-popup code')) >= 1);
  await click(page, '.mp-popup button.mp-button');
  await page.waitForSelector('.mp-popup', { hidden: true });
  assert.deepEqual(tokenRequests.at(-1), { name: 'UI created token', scope: 'write' });
  await searchSection(page, '[data-profile-section="tokens"]', 'UI created');
  await waitCount(page, '.profile-token', 1);
  assert.match(await text(page, '.profile-token'), /UI created token/);
  assert.match(await text(page, '.profile-token'), /读写/);
  await searchSection(page, '[data-profile-section="tokens"]', '');
  await waitCount(page, '.profile-token', 10);

  await click(page, '#profile-token-name');
  await page.keyboard.type('Photo listing');
  await pickOption(page, '#profile-token-form', '仅列出指定文件夹');
  await see(page, '#profile-token-form .move-opt');
  assert.equal(await page.$eval('#profile-token-create', (el) => el.disabled), true);
  await page.$eval('#profile-token-form input[name="expires_at"]', (el) => {
    const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set;
    setter.call(el, '2030-01-02T03:04');
    el.dispatchEvent(new Event('input', { bubbles: true }));
    el.dispatchEvent(new Event('change', { bubbles: true }));
  });
  await page.evaluate(() => {
    const option = [...document.querySelectorAll('#profile-token-form .move-opt')].find(
      (el) => (el.textContent ?? '').trim() === 'photos',
    );
    if (!option) throw new Error('Folder option missing');
    option.click();
  });
  await waitText(page, '#profile-token-form', '已选择文件夹：photos');
  assert.equal(await page.$eval('#profile-token-create', (el) => el.disabled), false);
  await noOverflow(page, 'token folder form');
  await shots(page, 'token-folder-form-zh');
  tokenRequests.length = 0;
  await click(page, '#profile-token-create');
  await see(page, '.mp-popup');
  await waitText(page, '.mp-popup', 'API Token 已创建');
  await click(page, '.mp-popup button.mp-button');
  await page.waitForSelector('.mp-popup', { hidden: true });
  const folderListBody = tokenRequests.at(-1);
  assert.deepEqual(Object.keys(folderListBody).sort(), [
    'expires_at',
    'folder_id',
    'name',
    'scope',
  ]);
  assert.equal(folderListBody.name, 'Photo listing');
  assert.equal(folderListBody.scope, 'folder_list');
  assert.equal(folderListBody.folder_id, folderIds.photos);
  assert.ok(!Number.isNaN(Date.parse(folderListBody.expires_at)));
  await searchSection(page, '[data-profile-section="tokens"]', 'Photo listing');
  await waitCount(page, '.profile-token', 1);
  const folderListRow = await text(page, '.profile-token');
  assert.match(folderListRow, /仅列出指定文件夹/);
  assert.match(folderListRow, /授权目录: photos/);
  assert.match(folderListRow, /起始请求/);
  const startPath = await text(page, '.profile-token .profile-request-path');
  assert.equal(startPath, '/api/v1/files?parent_id=' + encodeURIComponent(folderIds.photos));
  assert.doesNotMatch(startPath, /mp_|Bearer|token/i);
  assert.equal(
    await page.$eval('.profile-token', (el) => el.getAttribute('data-token-folder')),
    'available',
  );
  await page.$eval('.profile-token', (el) => el.scrollIntoView({ block: 'center' }));
  await shots(page, 'token-folder-zh');
  await searchSection(page, '[data-profile-section="tokens"]', '');
  await waitCount(page, '.profile-token', 10);

  await click(page, '#profile-token-name');
  await page.keyboard.type('Doc reader');
  await pickOption(page, '#profile-token-form', '读取指定文件夹');
  await see(page, '#profile-token-form .move-opt');
  await page.evaluate(() => {
    const option = [...document.querySelectorAll('#profile-token-form .move-opt')].find(
      (el) => (el.textContent ?? '').trim() === 'docs',
    );
    if (!option) throw new Error('Folder option missing');
    option.click();
  });
  await waitText(page, '#profile-token-form', '已选择文件夹：docs');
  tokenRequests.length = 0;
  await click(page, '#profile-token-create');
  await see(page, '.mp-popup');
  await waitText(page, '.mp-popup', 'API Token 已创建');
  await click(page, '.mp-popup button.mp-button');
  await page.waitForSelector('.mp-popup', { hidden: true });
  assert.deepEqual(tokenRequests.at(-1), {
    name: 'Doc reader',
    scope: 'folder_read',
    folder_id: folderIds.docs,
  });
  await searchSection(page, '[data-profile-section="tokens"]', 'Doc reader');
  await waitCount(page, '.profile-token', 1);
  assert.match(await text(page, '.profile-token'), /读取指定文件夹/);
  assert.match(await text(page, '.profile-token'), /授权目录: docs/);
  assert.equal(
    await text(page, '.profile-token .profile-request-path'),
    '/api/v1/files?parent_id=' + encodeURIComponent(folderIds.docs),
  );
  await searchSection(page, '[data-profile-section="tokens"]', '');
  await waitCount(page, '.profile-token', 10);

  await page.evaluate(async (folderId) => {
    const { api } = await import('/src/lib/api.ts');
    await api.bootstrap();
    await api.auth.tokens.create({
      name: 'Gone folder',
      scope: 'folder_list',
      folder_id: folderId,
    });
    await api.files.trash(folderId);
  }, folderIds.ephemeral);
  await tab('概览');
  await see(page, '#profile-save-btn');
  await tab('API Token');
  await see(page, '[data-profile-section="tokens"]');
  await waitCount(page, '.profile-token', 10);
  await searchSection(page, '[data-profile-section="tokens"]', 'Gone folder');
  await waitCount(page, '.profile-token', 1);
  const goneRow = await text(page, '.profile-token');
  assert.match(goneRow, /Gone folder/);
  assert.match(goneRow, /目录不可用/);
  assert.equal(await count(page, '.profile-token .profile-request'), 0);
  assert.equal(
    await page.$eval('.profile-token', (el) => el.getAttribute('data-token-folder')),
    'unavailable',
  );
  await searchSection(page, '[data-profile-section="tokens"]', '');
  await waitCount(page, '.profile-token', 10);
  await pickOption(page, '[data-profile-section="tokens"]', '已过期');
  await waitCount(page, '.profile-token', 1);
  assert.match(await text(page, '.profile-token'), /Expired export/);
  assert.match(await text(page, '.profile-token'), /已过期/);
  await pickOption(page, '[data-profile-section="tokens"]', '全部状态');
  await waitCount(page, '.profile-token', 10);

  await searchSection(page, '[data-profile-section="tokens"]', 'Nightly');
  await waitCount(page, '.profile-token', 1);
  assert.match(await text(page, '.profile-token'), /上次使用/);
  await click(page, '[data-profile-section="tokens"] .profile-token button.mp-danger');
  await see(page, '.mp-popup');
  await click(page, '.mp-popup button.mp-danger');
  await page.waitForSelector('.mp-popup', { hidden: true });
  await page.waitForFunction(
    () => document.querySelector('.profile-token')?.getAttribute('data-token-status') === 'revoked',
    { timeout: 9000 },
  );
  assert.match(await text(page, '.profile-token'), /已吊销/);
  assert.equal(
    await count(page, '[data-profile-section="tokens"] .profile-token button.mp-danger'),
    0,
  );
  await searchSection(page, '[data-profile-section="tokens"]', '');
  await waitCount(page, '.profile-token', 10);
  await pickOption(page, '[data-profile-section="tokens"]', '已吊销');
  await waitCount(page, '.profile-token', 1);
  assert.match(await text(page, '.profile-token'), /Nightly backup/);
  await pickOption(page, '[data-profile-section="tokens"]', '全部状态');
  await waitCount(page, '.profile-token', 10);
  await noOverflow(page, 'tokens desktop');

  await tab('WebDAV');
  await see(page, '[data-profile-section="dav"]');
  await see(page, '[data-profile-section="dav"] .profile-item');
  await waitCount(page, '[data-profile-section="dav"] .profile-item', 10);
  await click(page, '[data-profile-section="dav"] .mp-pagination [aria-label="下一页"]');
  await waitCount(page, '[data-profile-section="dav"] .profile-item', 1);
  await click(page, '[data-profile-section="dav"] .mp-pagination [aria-label="上一页"]');
  await waitCount(page, '[data-profile-section="dav"] .profile-item', 10);

  await click(page, '#profile-dav-create');
  await see(page, '#profile-dav-form');
  await page.type('#profile-dav-name', 'Phone mount');
  await page.click('#profile-dav-form input[name="root_path"]', { clickCount: 3 });
  await page.keyboard.type('/photos');
  await click(page, '#profile-dav-submit');
  await see(page, '.mp-popup');
  await waitText(page, '.mp-popup', 'WebDAV 账号已创建');
  const credentialText = await text(page, '.mp-popup');
  assert.match(credentialText, /用户名/);
  assert.match(credentialText, /密码/);
  assert.match(credentialText, /仅显示一次/);
  await click(page, '.mp-popup button.mp-button');
  await page.waitForSelector('.mp-popup', { hidden: true });
  await searchSection(page, '[data-profile-section="dav"]', 'Phone');
  await waitCount(page, '[data-profile-section="dav"] .profile-item', 1);
  assert.match(await text(page, '[data-profile-section="dav"] .profile-item'), /Phone mount/);
  assert.match(await text(page, '[data-profile-section="dav"] .profile-item'), /\/photos/);
  await click(page, '[data-profile-section="dav"] .profile-item input[type="checkbox"]');
  await page.waitForFunction(
    () =>
      document
        .querySelector('[data-profile-section="dav"] .profile-item')
        ?.getAttribute('data-dav-enabled') === 'false',
    { timeout: 9000 },
  );
  assert.match(await text(page, '[data-profile-section="dav"] .profile-item'), /已停用/);
  await click(page, '[data-profile-section="dav"] .profile-item button.mp-text');
  await see(page, '#profile-dav-form');
  await page.click('#profile-dav-form input[name="root_path"]', { clickCount: 3 });
  await page.keyboard.type('/media');
  await click(page, '#profile-dav-submit');
  await page.waitForSelector('.mp-popup', { hidden: true });
  await waitCount(page, '[data-profile-section="dav"] .profile-item', 1);
  await waitText(page, '[data-profile-section="dav"] .profile-item', '/media');
  await click(page, '[data-profile-section="dav"] .profile-item button.mp-danger');
  await see(page, '.mp-popup');
  await click(page, '.mp-popup button.mp-danger');
  await page.waitForSelector('.mp-popup', { hidden: true });
  await waitCount(page, '[data-profile-section="dav"] .profile-item', 0);
  await waitText(page, '[data-profile-section="dav"] .profile-empty', '没有匹配的挂载账号');
  await click(page, '[data-profile-section="dav"] .profile-empty button');
  await waitCount(page, '[data-profile-section="dav"] .profile-item', 10);
  await pickOption(page, '[data-profile-section="dav"]', '已停用');
  await waitCount(page, '[data-profile-section="dav"] .profile-item', 1);
  assert.match(await text(page, '[data-profile-section="dav"] .profile-item'), /Disabled mount/);
  assert.match(await text(page, '[data-profile-section="dav"] .profile-item'), /已停用/);
  await pickOption(page, '[data-profile-section="dav"]', '全部状态');
  await waitCount(page, '[data-profile-section="dav"] .profile-item', 10);
  await noOverflow(page, 'dav desktop');
  await shots(page, 'dav-zh');

  await secondSession();
  await tab('账号安全');
  await see(page, '[data-profile-section="sessions"]');
  await waitCount(page, '[data-profile-section="sessions"] .profile-item', 2);
  const sessionText = await text(page, '[data-profile-section="sessions"]');
  assert.match(sessionText, /当前会话/);
  assert.match(sessionText, /最近活动/);
  assert.match(sessionText, /Chrome \/ Windows/);
  assert.match(sessionText, /Safari \/ iOS/);
  await searchSection(page, '[data-profile-section="sessions"]', 'Safari');
  await waitCount(page, '[data-profile-section="sessions"] .profile-item', 1);
  assert.match(
    await text(page, '[data-profile-section="sessions"] .profile-item'),
    /Safari \/ iOS/,
  );
  await searchSection(page, '[data-profile-section="sessions"]', '');
  await waitCount(page, '[data-profile-section="sessions"] .profile-item', 2);
  await pickOption(page, '[data-profile-section="sessions"]', '已过期');
  await waitCount(page, '[data-profile-section="sessions"] .profile-item', 0);
  assert.match(
    await text(page, '[data-profile-section="sessions"] .profile-empty'),
    /已过期的会话会自动从列表移除/,
  );
  await click(page, '[data-profile-section="sessions"] .profile-empty button');
  await waitCount(page, '[data-profile-section="sessions"] .profile-item', 2);
  await click(page, '[data-profile-section="sessions"] .mp-split button.mp-text');
  await see(page, '.mp-popup');
  assert.match(await text(page, '.mp-popup'), /将结束其他 1 个登录会话/);
  await click(page, '.mp-popup button.mp-text');
  await page.waitForSelector('.mp-popup', { hidden: true });

  await searchSection(page, '[data-profile-section="sessions"]', 'Safari');
  await waitCount(page, '[data-profile-section="sessions"] .profile-item', 1);
  await click(page, '[data-profile-section="sessions"] .profile-item button.mp-danger');
  await waitCount(page, '[data-profile-section="sessions"] .profile-item', 0);
  await waitBody(page, '设备已下线');
  await searchSection(page, '[data-profile-section="sessions"]', '');
  await waitCount(page, '[data-profile-section="sessions"] .profile-item', 1);
  assert.match(await text(page, '[data-profile-section="sessions"] .profile-item'), /当前会话/);
  assert.equal(
    await page.$eval(
      '[data-profile-section="sessions"] .mp-split button.mp-text',
      (el) => el.disabled,
    ),
    true,
  );

  await secondSession();
  await page.evaluate(() => history.replaceState({}, '', '/profile#security'));
  await page.reload({ waitUntil: 'networkidle2' });
  await see(page, '[data-profile-section="sessions"]');
  await waitCount(page, '[data-profile-section="sessions"] .profile-item', 2);
  await click(page, '[data-profile-section="sessions"] .mp-split button.mp-text');
  await see(page, '.mp-popup');
  await click(page, '.mp-popup button.mp-danger');
  await page.waitForSelector('.mp-popup', { hidden: true });
  await page.waitForFunction(
    () => document.querySelectorAll('[data-profile-section="sessions"] .profile-item').length === 1,
    { timeout: 9000 },
  );
  assert.match(await text(page, '[data-profile-section="sessions"] .profile-item'), /当前会话/);
  await noOverflow(page, 'security desktop');

  await tab('个人动态');
  await see(page, '[data-profile-section="events"]');
  await see(page, '[data-profile-section="events"] .profile-item');
  await waitCount(page, '[data-profile-section="events"] .profile-item', 10);
  const eventsText = await text(page, '[data-profile-section="events"]');
  assert.match(eventsText, /创建 API Token/);
  assert.doesNotMatch(eventsText, /token\.create|auth\.login|INVALID_ARGUMENT/);
  await see(page, '#profile-file-history');
  await click(page, '[data-profile-section="events"] .mp-pagination [aria-label="下一页"]');
  await page.waitForFunction(
    () =>
      document
        .querySelector('[data-profile-section="events"] .mp-pagination [aria-current="page"]')
        ?.textContent?.trim() === '2',
    { timeout: 9000 },
  );
  await see(page, '[data-profile-section="events"] .profile-item');
  await noOverflow(page, 'events desktop');
  await shots(page, 'events-zh');

  await page.evaluate(async () => {
    const { api } = await import('/src/lib/api.ts');
    await api.bootstrap();
    await api.auth.updateProfile({ preferences: { locale: 'en-US' } });
  });
  await page.goto(vite + '/profile', { waitUntil: 'networkidle2' });
  await page.waitForFunction(() => document.documentElement.lang === 'en-US');
  await see(page, '#profile-save-btn');
  assert.match(await text(page, '.profile-tabs'), /Overview/);
  assert.match(await text(page, '.profile-tabs'), /Activity/);
  assert.match(await text(page, '.profile-center'), /Local accounts/);
  assert.match(await text(page, '.profile-center'), /Active shares/);
  assert.doesNotMatch(await text(page, '.profile-center'), /本机账号|存储用量|有效分享|暂无数据/);
  await noOverflow(page, 'overview en');

  await tab('API Token');
  await see(page, '.profile-token');
  assert.match(await text(page, '[data-profile-section="tokens"]'), /Personal API tokens/);
  assert.match(await text(page, '#profile-token-form'), /Create API token/);
  const tokenSectionEn = await text(page, '[data-profile-section="tokens"]');
  assert.match(tokenSectionEn, /Read only/);
  assert.match(tokenSectionEn, /List one folder/);
  assert.match(tokenSectionEn, /Read one folder/);
  assert.match(tokenSectionEn, /Authorized folder: photos/);
  assert.match(tokenSectionEn, /Folder unavailable/);
  assert.match(tokenSectionEn, /Start request/);
  assert.match(tokenSectionEn, /\/api\/v1\/files\?parent_id=/);
  assert.doesNotMatch(tokenSectionEn, /只读|读写|创建于|已过期|吊销|目录不可用|授权目录/);
  await pickOption(page, '[data-profile-section="tokens"]', 'Expired');
  await waitCount(page, '.profile-token', 1);
  assert.match(await text(page, '.profile-token'), /Expired export/);
  assert.match(await text(page, '.profile-token'), /Expired/);
  await pickOption(page, '[data-profile-section="tokens"]', 'All statuses');
  await waitCount(page, '.profile-token', 10);
  await noOverflow(page, 'tokens en');

  await tab('WebDAV');
  await see(page, '[data-profile-section="dav"] .profile-item');
  assert.match(await text(page, '.profile-center'), /WebDAV endpoint/);
  assert.match(await text(page, '[data-profile-section="dav"]'), /WebDAV accounts/);
  assert.match(await text(page, '[data-profile-section="dav"]'), /Read and write/);
  assert.doesNotMatch(
    await text(page, '[data-profile-section="dav"]'),
    /新建账号|挂载账号|已启用|只读/,
  );
  await noOverflow(page, 'dav en');

  await tab('Security');
  await see(page, '[data-profile-section="sessions"] .profile-item');
  assert.match(await text(page, '.profile-center'), /Change password/);
  assert.match(await text(page, '[data-profile-section="sessions"]'), /Signed-in devices/);
  assert.match(await text(page, '[data-profile-section="sessions"]'), /Current session/);
  assert.match(await text(page, '[data-profile-section="sessions"]'), /Last active/);
  assert.doesNotMatch(await text(page, '.profile-center'), /修改密码|登录设备|当前会话|最近活动/);
  await noOverflow(page, 'security en');

  await tab('Activity');
  await see(page, '[data-profile-section="events"] .profile-item');
  assert.match(await text(page, '[data-profile-section="events"]'), /File history/);
  assert.match(await text(page, '[data-profile-section="events"]'), /Created API token/);
  assert.doesNotMatch(
    await text(page, '[data-profile-section="events"]'),
    /token\.create|个人动态/,
  );
  await noOverflow(page, 'events en');

  await page.setViewport({ width: 390, height: 844 });
  for (const [label, section] of [
    ['Overview', null],
    ['Security', '[data-profile-section="sessions"]'],
    ['API Token', '[data-profile-section="tokens"]'],
    ['WebDAV', '[data-profile-section="dav"]'],
    ['Activity', '[data-profile-section="events"]'],
  ]) {
    await tab(label);
    if (section) await see(page, section);
    await page.waitForFunction(
      () =>
        !document.querySelector('.profile-center .mp-spinner') &&
        document.querySelectorAll('.profile-tabs button').length === 5,
      { timeout: 9000 },
    );
    await noOverflow(page, label + ' mobile');
    const clipped = await page.evaluate(() =>
      [...document.querySelectorAll('.profile-tabs button')]
        .filter((el) => {
          const rect = el.getBoundingClientRect();
          return rect.width < 1 || rect.right > window.innerWidth + 1 || rect.left < -1;
        })
        .map((el) => (el.textContent ?? '').trim()),
    );
    assert.deepEqual(clipped, [], label + ' mobile tabs');
    await shots(page, 'mobile-en-' + label.toLowerCase().replace(/\s+/g, '-'));
  }
  await page.evaluate(async () => {
    const { api } = await import('/src/lib/api.ts');
    await api.bootstrap();
    await api.auth.updateProfile({ preferences: { locale: 'zh-CN' } });
  });
  await page.goto(vite + '/profile', { waitUntil: 'networkidle2' });
  await page.waitForFunction(() => document.documentElement.lang === 'zh-CN');
  await see(page, '#profile-save-btn');
  await noOverflow(page, 'overview mobile zh');
  await shots(page, 'mobile-zh-overview');
  await tab('账号安全');
  await see(page, '[data-profile-section="sessions"]');
  await noOverflow(page, 'security mobile zh');
  await tab('API Token');
  await see(page, '.profile-token');
  await noOverflow(page, 'tokens mobile zh');
  await shots(page, 'mobile-zh-tokens');
  await searchSection(page, '[data-profile-section="tokens"]', 'Photo listing');
  await waitCount(page, '.profile-token', 1);
  await noOverflow(page, 'tokens folder mobile zh');
  await page.$eval('.profile-token', (el) => el.scrollIntoView({ block: 'center' }));
  await shots(page, 'mobile-zh-token-folder');
  assert.deepEqual(errors, [], 'page errors');
});
