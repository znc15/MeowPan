import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import { createServer } from 'node:http';
import { extname } from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import puppeteer from 'puppeteer-core';
import { build } from 'vite';

const types = {
  '.js': 'text/javascript',
  '.css': 'text/css',
  '.html': 'text/html',
  '.png': 'image/png',
  '.webmanifest': 'application/manifest+json',
};

test('installable shell and workspace locales', async (t) => {
  const { output } = await build({
    root: fileURLToPath(new URL('../', import.meta.url)),
    define: { 'import.meta.env.VITE_API_BASE_URL': "''" },
    build: { write: false },
    logLevel: 'error',
  });
  const files = new Map(output.map((asset) => ['/' + asset.fileName, asset.code ?? asset.source]));
  for (const name of [
    'manifest.webmanifest',
    'meowpan-sw.js',
    'meowpan-192.png',
    'meowpan-512.png',
    'meowpan-maskable.png',
  ]) {
    files.set('/' + name, await readFile(new URL('../public/' + name, import.meta.url)));
  }
  const user = {
    id: '1',
    name: '测试用户',
    email: 'test@example.invalid',
    role: 'user',
    preferences: {},
    quota_used_bytes: '1500000000',
    quota_limit_bytes: '1000000000000',
  };
  const policy = {
    id: 'local',
    driver: 'local',
    name: 'volume',
    label: '资料库',
    enabled: true,
    is_default: true,
    quota_used_bytes: '0',
    quota_total_bytes: '1000000000000',
  };
  const features = {
    registration_enabled: true,
    billing_enabled: false,
    download_enabled: false,
    offline_enabled: false,
  };
  let authenticated = false;
  let offline = false;
  let failBootstrap = false;
  const accountWrites = [];
  const apiCalls = [];
  const anonymousAssets = new Set();
  const server = createServer(async (req, res) => {
    if (offline) return req.socket.destroy();
    const path = new URL(req.url, 'http://localhost').pathname;
    if (path.startsWith('/api/')) {
      res.setHeader('Content-Type', 'application/json');
      apiCalls.push(path);
      let data = [];
      if (path === '/api/v1/bootstrap') {
        if (failBootstrap) {
          res.statusCode = 503;
          return res.end('{}');
        }
        data = {
          brand: 'MeowPan',
          features,
          authenticated,
          user: authenticated ? user : undefined,
          policies: authenticated ? [policy] : [],
          oauth_providers: [],
        };
      } else if (path === '/api/v1/workspace/counts') {
        data = { shares: 57, trash: 128 };
      } else if (path === '/api/v1/jobs') {
        data = {
          items: [],
          counts: { all: 0, active: 0, completed: 0, failed: 0 },
          total: 0,
          page: 1,
          limit: 10,
          total_pages: 0,
        };
      } else if (path === '/api/v1/auth/me') {
        if (req.method === 'PATCH') {
          let body = '';
          for await (const chunk of req) body += chunk;
          const patch = JSON.parse(body);
          accountWrites.push(patch);
          Object.assign(user.preferences, patch.preferences);
          data = user;
        } else data = { user, identities: [] };
      } else if (path === '/api/v1/auth/me/stats') {
        data = {
          file_types: {},
          policies: [],
          share_count: 57,
          trash_count: 128,
          api_token_count: 0,
          webdav_account_count: 0,
        };
      } else if (path === '/api/v1/auth/accounts') {
        data = [];
      } else if (path === '/api/v1/auth/sessions') {
        data = [];
      } else if (path === '/api/v1/notifications/subscriptions') {
        data = {
          topics: { uploads: true, security: true, membership: true, tasks: true },
          email_available: false,
          email_subscribed: false,
          webhook_host: '',
        };
      } else if (path === '/api/v1/policies') data = [policy];
      else if (path === '/api/v1/policies/local/probe') {
        data = {
          policy_id: 'local',
          healthy: true,
          driver: 'local',
          checked_at: '2026-01-02T10:30:00Z',
          latency_ms: 0,
        };
      } else if (path === '/api/v1/auth/change-password') {
        res.statusCode = 400;
        return res.end(
          JSON.stringify({
            error: {
              code: 'INVALID_ARGUMENT',
              field_errors: { current_password: '当前密码不正确' },
            },
          }),
        );
      }
      return res.end(JSON.stringify({ data, page: { next_cursor: null, has_more: false } }));
    }
    const file = path === '/' || path === '/settings' ? '/index.html' : path;
    if (files.has(file)) {
      if (path.startsWith('/assets/') && !req.headers.cookie) anonymousAssets.add(path);
      res.setHeader('Content-Type', types[extname(file)]);
      return res.end(files.get(file));
    }
    res.end('private fixture');
  });
  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve));
  t.after(() => server.close());
  const origin = 'http://127.0.0.1:' + server.address().port;
  const browser = await puppeteer.launch({
    executablePath:
      process.env.CHROME_PATH || 'C:/Program Files/Google/Chrome/Application/chrome.exe',
    headless: true,
  });
  t.after(() => browser.close());
  const page = await browser.newPage();
  page.setDefaultTimeout(8000);
  await page.emulateTimezone('Asia/Shanghai');
  await page.setCookie({ name: 'fixture', value: 'private', url: origin });
  await page.setRequestInterception(true);
  page.on('request', (req) => (req.url().startsWith('https:') ? req.abort() : req.continue()));
  const errors = [];
  page.on('pageerror', (error) => errors.push(error.message));
  const text = (selector) => page.$eval(selector, (el) => el.innerText);
  const click = async (selector) => {
    await page.waitForSelector(selector, { visible: true });
    await page.click(selector);
  };
  const cached = () =>
    page.evaluate(async () => {
      const keys = await caches.keys();
      const paths = await Promise.all(
        keys.map(async (name) =>
          (await (await caches.open(name)).keys()).map((request) =>
            request.url.slice(location.origin.length),
          ),
        ),
      );
      return paths.flat().sort();
    });

  await page.setViewport({ width: 390, height: 844 });
  await page.goto(origin);
  await page.waitForSelector('#home-hero-title');
  assert.match(await text('#home-hero-title'), /文件归你/);
  await click('#home-page-overlay [data-lang-trigger]');
  await click('.lang-menu [data-set-locale="en-US"]');
  await click('[data-stage-node="drive"]');
  assert.equal(await text('#stage-dst-title'), 'Cloud drives');
  assert.equal(await text('#home-hero-primary-label'), 'Sign in / Sign up');
  assert.doesNotMatch(await text('#home-page-overlay'), /[\u4e00-\u9fff]/);
  assert.equal(await page.$('#home-pricing, #home-nav-download'), null);
  assert(await page.$eval('#home-page-overlay', (el) => el.scrollWidth <= el.clientWidth));
  await page.waitForFunction(() => navigator.serviceWorker.controller !== null);
  const cdp = await page.createCDPSession();
  const { installabilityErrors } = await cdp.send('Page.getInstallabilityErrors');
  assert.deepEqual(installabilityErrors, []);
  await page.waitForFunction(() =>
    document.querySelector('#home-hero').innerText.includes('Install app'),
  );
  const shell = await cached();
  assert(shell.length >= 2);
  assert(shell.some((path) => /^\/assets\/index-[\w-]+\.js$/.test(path)));
  assert(shell.some((path) => /^\/assets\/index-[\w-]+\.css$/.test(path)));
  assert(shell.every((path) => /^\/assets\/[\w-]+\.(?:js|css)$/.test(path)));
  assert(shell.every((path) => anonymousAssets.has(path)));

  failBootstrap = true;
  await page.reload();
  await page.waitForSelector('[role="alert"] button');
  assert.equal(await text('[role="alert"] button'), 'Retry');
  failBootstrap = false;
  await Promise.all([page.waitForNavigation(), click('[role="alert"] button')]);
  await page.waitForSelector('#home-hero-title');
  await page.setViewport({ width: 1280, height: 800 });
  authenticated = true;
  apiCalls.length = 0;
  await page.reload();
  await page.waitForFunction(() => document.querySelector('#badge-shares')?.textContent === '57');
  assert.equal(await text('#badge-trash'), '128');
  for (const path of ['shares', 'trash', 'auth/me', 'auth/sessions', 'policies'])
    assert(!apiCalls.includes('/api/v1/' + path), 'unnecessary startup request: ' + path);
  assert.equal(await page.$('#sidebar [data-nav="settings"], #sidebar [data-nav="profile"]'), null);
  await click('#account-btn');
  assert.equal(await page.$('#account-menu [data-nav="admin"]'), null);
  assert.deepEqual(
    await page.$$eval('#account-menu button', (items) => items.map((item) => item.id)),
    ['acc-go-settings', 'acc-logout'],
  );
  assert.equal(
    await page.$(
      '#account-menu [data-open-file-history], #account-menu [data-open-space], #account-menu [data-open-links], #account-menu [data-open-page], #account-menu [data-nav="files"], #account-menu [data-nav="trash"], #account-menu [data-nav="billing"], #account-menu .mp-hairline-t, #account-menu .md-container, #account-menu .mp-status-info, #menu-avatar-circle, #menu-user-name, #menu-user-email',
    ),
    null,
  );
  await click('#account-menu [data-nav="settings"]');
  await click('[data-settings-tab="files"]');
  await page.waitForSelector('#pref-default_view');
  await click('[data-settings-tab="policies"]');
  assert.equal(await text('#sidebar [data-nav="files"]'), 'My files');
  assert.equal(await text('#quota-text'), '1.5 GB used of 1 TB');
  assert.equal(
    await page.$('#sidebar [data-nav="admin"], #sidebar-upgrade-btn, #sidebar [data-nav="tasks"]'),
    null,
  );
  await click('[data-probe-policy="local"]');
  await page.waitForSelector('#main-content time');
  assert.match(await text('#main-content'), /资料库/);
  assert.match(await text('#main-content'), /Jan 2, 2026/);
  await click('[data-settings-tab="security"]');
  await page.waitForSelector('input[name="current"]');
  await page.type('input[name="current"]', 'test-only');
  await page.type('input[name="new"]', 'test-only');
  await page.type('input[name="again"]', 'test-only');
  await click('#main-content form button.mp-button');
  await page.waitForFunction(() =>
    document.querySelector('#main-content').innerText.includes('Check your current password'),
  );
  await click('[data-settings-tab="notifications"]');
  assert.equal(
    await page.$('[data-notify-key="taskStatus"], [data-notify-key="membershipExpiry"]'),
    null,
  );
  await page.waitForSelector('[data-notify-key="securityLogin"]');
  assert.match(await text('#main-content'), /New sign-ins and security alerts/);
  await click('[data-settings-tab="appearance"]');
  await click('#main-content [data-set-locale="zh-CN"]');
  assert.equal(await text('#sidebar [data-nav="files"]'), '我的文件');
  assert.match(await text('#main-content'), /界面语言/);
  await click('#main-content [data-set-locale="en-US"]');
  await page.waitForNetworkIdle();
  assert.deepEqual(accountWrites, [
    { preferences: { locale: 'zh-CN' } },
    { preferences: { locale: 'en-US' } },
  ]);
  await page.setViewport({ width: 390, height: 844 });
  assert.equal(await text('#mobile-bottom-nav [data-nav="tasks"]'), 'Transfers');
  await click('#mobile-bottom-nav [data-nav="tasks"]');
  await page.waitForSelector('#transfer-widget', { visible: true });
  features.offline_enabled = true;
  user.role = 'admin';
  await page.reload();
  await page.waitForSelector('#mobile-bottom-nav');
  assert.equal(await text('#mobile-bottom-nav [data-nav="tasks"]'), 'Tasks');
  assert.equal(await page.$$eval('#mobile-bottom-nav button', (items) => items.length), 4);
  assert.equal(await page.$('#sidebar [data-nav="admin"]'), null);
  await click('#account-btn');
  await page.waitForSelector('#account-menu [data-nav="admin"]', { visible: true });
  assert.deepEqual(
    await page.$$eval('#account-menu button', (items) => items.map((item) => item.id)),
    ['acc-go-settings', 'acc-go-admin', 'acc-logout'],
  );
  assert.equal(
    await page.$(
      '#account-menu [data-open-file-history], #account-menu [data-open-space], #account-menu [data-open-links], #account-menu [data-open-page], #account-menu [data-nav="billing"], #account-menu [data-nav="trash"], #account-menu .mp-hairline-t, #account-menu .md-container, #account-menu .mp-status-info, #menu-avatar-circle, #menu-user-name, #menu-user-email',
    ),
    null,
  );
  await click('#account-btn');

  await click('#mobile-bottom-nav [data-nav="files"]');
  assert.equal(new URL(page.url()).pathname, '/');
  const sensitive = [
    '/settings',
    '/login',
    '/register',
    '/profile',
    '/s/example',
    '/d/example',
    '/dav/file',
    '/oauth/callback',
    '/api/v1/auth/me',
    '/api/v1/files/example/content',
    '/?oauth=bound',
  ];
  const probe = await browser.newPage();
  for (const path of sensitive) {
    const response = await probe.goto(origin + path);
    assert.equal(response.fromServiceWorker(), false, path);
  }
  await probe.close();
  assert.deepEqual(await cached(), shell);
  await page.setCacheEnabled(false);
  offline = true;
  await page.reload();
  await page.waitForSelector('#offline-shell');
  assert.match(await text('#offline-shell'), /Reconnect/);
  assert.doesNotMatch(await text('body'), /测试用户|资料库|test@example/);
  assert.equal(await page.$('#sidebar, #home-page-overlay, input'), null);
  await Promise.all([page.waitForNavigation(), click('#offline-shell main button')]);
  await page.waitForSelector('#offline-shell');
  await click('#offline-shell [data-lang-trigger]');
  await click('.lang-menu [data-set-locale="zh-CN"]');
  assert.match(await text('#offline-shell'), /重新连接/);
  const wasDark = await page.evaluate(() => document.documentElement.classList.contains('dark'));
  await click('#offline-theme-btn');
  await page.waitForFunction(
    (previous) => document.documentElement.classList.contains('dark') !== previous,
    {},
    wasDark,
  );
  assert.deepEqual(await cached(), shell);
  await cdp.send('Network.overrideNetworkState', {
    offline: true,
    latency: 0,
    downloadThroughput: 0,
    uploadThroughput: 0,
  });
  assert.equal(await page.evaluate(() => navigator.onLine), false);
  offline = false;
  await cdp.send('Network.overrideNetworkState', {
    offline: false,
    latency: 0,
    downloadThroughput: -1,
    uploadThroughput: -1,
  });
  await page.waitForSelector('#mobile-bottom-nav');
  assert.equal(await page.evaluate(() => document.documentElement.lang), 'en-US');
  assert.deepEqual(errors, []);
});
