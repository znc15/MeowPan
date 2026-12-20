// Run from app/ with Vite on localhost:5183. Accounts, SQLite data and reset tokens are test-only.
import assert from 'node:assert/strict';
import { createHmac } from 'node:crypto';
import { mkdirSync } from 'node:fs';
import { join } from 'node:path';
import { withTestDrive } from './drive-browser.mjs';

function base32Decode(input) {
  const alphabet = 'ABCDEFGHIJKLMNOPQRSTUVWXYZ234567';
  const clean = input.toUpperCase().replace(/=+$/, '').replace(/\s+/g, '');
  let bits = 0;
  let value = 0;
  const bytes = [];
  for (const char of clean) {
    const index = alphabet.indexOf(char);
    if (index < 0) throw new Error('Invalid base32 character');
    value = (value << 5) | index;
    bits += 5;
    if (bits >= 8) {
      bytes.push((value >>> (bits - 8)) & 0xff);
      bits -= 8;
    }
  }
  return Buffer.from(bytes);
}

function totp(secret) {
  const counter = BigInt(Math.floor(Date.now() / 1000 / 30));
  const buffer = Buffer.alloc(8);
  buffer.writeBigUInt64BE(counter);
  const digest = createHmac('sha1', base32Decode(secret)).update(buffer).digest();
  const offset = digest[digest.length - 1] & 0x0f;
  const code =
    ((digest[offset] & 0x7f) << 24) |
    (digest[offset + 1] << 16) |
    (digest[offset + 2] << 8) |
    digest[offset + 3];
  return String(code % 1000000).padStart(6, '0');
}

await withTestDrive(async ({ page, db, vite, errors }) => {
  await page.evaluateOnNewDocument(() => {
    const storageKey = '__meowpan_auth_recovery_cfg';
    const load = () => {
      try {
        return JSON.parse(sessionStorage.getItem(storageKey) || '{}');
      } catch {
        return {};
      }
    };
    const cfg = {
      passwordResetEnabled: true,
      providers: [
        {
          provider_key: 'mock-idp',
          display_name: 'Acme ID',
          purpose: 'login',
          enabled: true,
          available: true,
          protocol: 'oidc',
        },
      ],
      requestMode: 'ok',
      confirmMode: 'ok',
      requestDelayMs: 0,
      confirmDelayMs: 0,
      ...load(),
    };
    sessionStorage.setItem(storageKey, JSON.stringify(cfg));
    window.__authMock = {
      cfg,
      calls: [],
      configure(patch) {
        Object.assign(cfg, patch);
        sessionStorage.setItem(storageKey, JSON.stringify(cfg));
      },
    };
    const json = (body, status) =>
      new Response(JSON.stringify(body), {
        status,
        headers: { 'Content-Type': 'application/json' },
      });
    const originalFetch = window.fetch.bind(window);
    window.fetch = async (input, init = {}) => {
      const raw =
        typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url;
      const url = new URL(raw, location.origin);
      if (url.pathname === '/api/v1/bootstrap') {
        const response = await originalFetch(input, init);
        if (!response.ok) return response;
        const envelope = await response.json();
        if (envelope && envelope.data) {
          if (!envelope.data.features) envelope.data.features = {};
          envelope.data.features.password_reset_enabled = cfg.passwordResetEnabled;
          const existing = (envelope.data.oauth_providers || []).filter(
            (provider) => provider.provider_key !== 'mock-idp',
          );
          envelope.data.oauth_providers = cfg.providers?.length
            ? [...cfg.providers, ...existing]
            : existing;
        }
        return json(envelope, response.status);
      }
      if (url.pathname === '/api/v1/auth/password-reset/request') {
        let body = null;
        try {
          body = JSON.parse(init.body || '{}');
        } catch {
          body = null;
        }
        window.__authMock.calls.push({
          path: url.pathname,
          query: url.search,
          method: init.method || 'GET',
          body,
        });
        if (cfg.requestDelayMs) {
          await new Promise((resolve) => setTimeout(resolve, cfg.requestDelayMs));
        }
        if (cfg.requestMode === 'error429') {
          return json(
            {
              request_id: 'mock-reset',
              error: {
                code: 'RATE_LIMITED',
                message: '发送频繁，请稍后重试',
                retryable: true,
                retry_after_seconds: 30,
              },
            },
            429,
          );
        }
        if (cfg.requestMode === 'error502') {
          return json(
            {
              request_id: 'mock-reset',
              error: { code: 'PROVIDER_ERROR', message: '验证码发送失败', retryable: true },
            },
            502,
          );
        }
        return new Response(null, { status: 204 });
      }
      if (url.pathname === '/api/v1/auth/password-reset/confirm') {
        let body = null;
        try {
          body = JSON.parse(init.body || '{}');
        } catch {
          body = null;
        }
        window.__authMock.calls.push({
          path: url.pathname,
          query: url.search,
          method: init.method || 'GET',
          body,
        });
        if (cfg.confirmDelayMs) {
          await new Promise((resolve) => setTimeout(resolve, cfg.confirmDelayMs));
        }
        if (cfg.confirmMode === 'invalid') {
          return json(
            {
              request_id: 'mock-reset',
              error: {
                code: 'INVALID_ARGUMENT',
                message: '重置链接无效或已过期',
                retryable: false,
              },
            },
            400,
          );
        }
        if (cfg.confirmMode === 'fieldError') {
          return json(
            {
              request_id: 'mock-reset',
              error: {
                code: 'INVALID_ARGUMENT',
                message: '请求参数校验失败',
                retryable: false,
                field_errors: { password: '密码至少需要 8 个字符' },
              },
            },
            400,
          );
        }
        if (cfg.confirmMode === 'error429') {
          return json(
            {
              request_id: 'mock-reset',
              error: {
                code: 'RATE_LIMITED',
                message: '请求过于频繁',
                retryable: true,
                retry_after_seconds: 20,
              },
            },
            429,
          );
        }
        if (cfg.confirmMode === 'error500') {
          return json(
            {
              request_id: 'mock-reset',
              error: { code: 'INTERNAL_ERROR', message: '服务暂时不可用', retryable: true },
            },
            500,
          );
        }
        return new Response(null, { status: 204 });
      }
      return originalFetch(input, init);
    };
  });
  await page.reload({ waitUntil: 'networkidle2' });

  const see = (selector) => page.waitForSelector(selector, { visible: true });
  const click = async (selector) => {
    await see(selector);
    await page.click(selector);
  };
  const clickVisible = async (selector) => {
    const handle = await page.evaluateHandle(
      (value) =>
        [...document.querySelectorAll(value)].find((node) => node.getClientRects().length > 0) ||
        null,
      selector,
    );
    const element = handle.asElement();
    assert.ok(element, 'visible target ' + selector);
    await element.click();
  };
  const fill = async (selector, value) => {
    await see(selector);
    await page.$eval(selector, (element) => {
      if (element instanceof HTMLInputElement || element instanceof HTMLTextAreaElement) {
        element.focus();
        element.select();
      }
    });
    if (value) await page.keyboard.type(value);
    else await page.keyboard.press('Backspace');
  };
  const text = (selector) =>
    page.$eval(selector, (element) => (element.textContent ?? '').replace(/\s+/g, ' ').trim());
  const waitText = (selector, fragment) =>
    page.waitForFunction(
      (value, expected) => (document.querySelector(value)?.textContent ?? '').includes(expected),
      { timeout: 9000 },
      selector,
      fragment,
    );
  const waitHeading = (value) =>
    page.waitForFunction(
      (expected) =>
        (document.querySelector('#auth-heading')?.textContent ?? '').trim() === expected,
      { timeout: 9000 },
      value,
    );
  const waitOverlayGone = () => page.waitForSelector('#auth-page-overlay', { hidden: true });
  const switchLang = async (lang) => {
    await clickVisible(`#auth-page-overlay [data-set-locale="${lang}"]`);
    await page.waitForFunction((value) => document.documentElement.lang === value, {}, lang);
  };
  const setViewport = (width, height) => page.setViewport({ width, height });
  const layout = async (label) => {
    const report = await page.evaluate(async () => {
      await Promise.all(
        document
          .getAnimations()
          .filter((animation) => animation.effect?.getTiming().iterations !== Infinity)
          .map((animation) => animation.finished.catch(() => {})),
      );
      const overlay = document.querySelector('#auth-page-overlay');
      if (!overlay) return { missing: true, overflow: [], small: [] };
      const targets = [
        overlay,
        ...overlay.querySelectorAll(
          'section, form, .auth-recovery, .auth-recovery-actions, #auth-page-overlay > div',
        ),
      ];
      const overflow = targets
        .filter(
          (element) => element.clientWidth > 0 && element.scrollWidth > element.clientWidth + 1,
        )
        .map((element) => `${element.tagName}.${element.className}:${element.scrollWidth}`);
      const small = [];
      for (const element of overlay.querySelectorAll('*')) {
        if (!element.getClientRects().length) continue;
        const direct = [...element.childNodes].some(
          (node) => node.nodeType === Node.TEXT_NODE && (node.textContent ?? '').trim(),
        );
        if (!direct) continue;
        const size = parseFloat(getComputedStyle(element).fontSize);
        if (size < 12) small.push(`${element.tagName}:${size}:${element.textContent.trim()}`);
      }
      return { missing: false, overflow, small };
    });
    assert.equal(report.missing, false, label + ' overlay missing');
    assert.deepEqual(report.overflow, [], label + ' overflow');
    assert.deepEqual(report.small, [], label + ' font below 12px');
  };
  const shot = async (name) => {
    if (!process.env.BROWSE_SHOTS) return;
    mkdirSync(process.env.BROWSE_SHOTS, { recursive: true });
    await page.screenshot({ path: join(process.env.BROWSE_SHOTS, name + '.png') });
  };
  const configureMock = (patch) =>
    page.evaluate((value) => window.__authMock.configure(value), patch);
  const mockCalls = () => page.evaluate(() => window.__authMock.calls);
  const waitNavigation = async (action) => {
    await Promise.all([page.waitForNavigation({ waitUntil: 'networkidle2' }), action()]);
  };
  const authedFetch = (method, path, body) =>
    page.evaluate(
      async ({ method, path, body }) => {
        const me = await fetch('/api/v1/auth/me', { credentials: 'include' });
        const mePayload = await me.json();
        if (!me.ok) throw new Error('auth/me failed: ' + me.status);
        const headers = {};
        if (body !== undefined) headers['Content-Type'] = 'application/json';
        if (mePayload.data?.csrf_token) headers['X-CSRF-Token'] = mePayload.data.csrf_token;
        const response = await fetch(path, {
          method,
          credentials: 'include',
          headers,
          body: body === undefined ? undefined : JSON.stringify(body),
        });
        if (response.status === 204) return null;
        const payload = await response.json();
        if (!response.ok)
          throw new Error('API failed: ' + response.status + ' ' + JSON.stringify(payload));
        return payload.data;
      },
      { method, path, body },
    );

  const adminEmail = 'admin@example.test';
  const adminPassword = 'AdminPass!2026';

  // Initial setup: feature enabled but hidden while needsSetup, bilingual, mobile and desktop.
  await see('#auth-page-overlay');
  await waitHeading('初始化站点管理员');
  assert.equal(await page.$('#auth-forgot-btn'), null);
  assert.match(await text('#auth-left-desc'), /登录 MeowPan 工作台/);
  assert.equal(await page.$eval('#auth-tab-login', (el) => el.disabled), true);
  assert.match(await text('#auth-page-overlay [role="status"]'), /第一个注册的账号/);
  await layout('setup zh desktop');
  await shot('setup-zh-desktop');
  await setViewport(390, 844);
  await layout('setup zh mobile');
  await shot('setup-zh-mobile');
  await switchLang('en-US');
  await waitHeading('Set up site administrator');
  assert.equal(await text('#auth-submit-btn'), 'Create account');
  assert.match(await text('#auth-left-desc'), /Sign in to MeowPan/);
  assert.equal(await text('#auth-name-label'), 'Display name');
  assert.equal(await page.$('#auth-forgot-btn'), null);
  await layout('setup en mobile');
  await shot('setup-en-mobile');
  await setViewport(1440, 900);
  await layout('setup en desktop');
  await shot('setup-en-desktop');
  await switchLang('zh-CN');
  await waitHeading('初始化站点管理员');

  // Register first administrator through the UI.
  await fill('#auth-name-input', '管理员');
  await fill('#auth-email-input', adminEmail);
  await fill('#auth-pwd-input', adminPassword);
  await click('#auth-toggle-pwd');
  assert.equal(await page.$eval('#auth-pwd-input', (el) => el.type), 'text');
  await click('#auth-toggle-pwd');
  await click('#auth-submit-btn');
  await waitOverlayGone();
  await see('#main-content');
  assert.equal(db.prepare('SELECT role FROM users WHERE email = ?').get(adminEmail).role, 'admin');

  // Enable real TOTP, then log out to exercise the real login and MFA UI.
  const secret = (await authedFetch('POST', '/api/v1/auth/2fa/setup')).secret;
  assert.equal(
    (await authedFetch('POST', '/api/v1/auth/2fa/verify', { code: totp(secret) })).two_fa_enabled,
    true,
  );
  await authedFetch('POST', '/api/v1/auth/logout');
  await page.goto(vite + '/login', { waitUntil: 'networkidle2' });
  await see('#auth-page-overlay');
  await waitHeading('欢迎回来');
  assert.equal(await text('#auth-forgot-btn'), '忘记密码？');
  await waitText('#auth-page-overlay', '使用 Acme ID 登录');
  assert.equal(await page.$eval('#auth-remember-input', (el) => el.checked), false);
  await layout('login zh desktop');
  await shot('login-zh-desktop');

  await switchLang('en-US');
  await waitHeading('Welcome back');
  assert.equal(await text('#auth-forgot-btn'), 'Forgot password?');
  await waitText('#auth-page-overlay', 'Sign in with Acme ID');
  assert.equal(await text('#auth-email-label'), 'Email');
  assert.equal(await text('#auth-pwd-label'), 'Password');
  assert.equal(await text('#auth-submit-btn'), 'Sign in');
  await layout('login en desktop');
  await shot('login-en-desktop');

  // 2FA flow with invalid password and code feedback, desktop and mobile layouts.
  await fill('#auth-email-input', adminEmail);
  await fill('#auth-pwd-input', 'WrongPass!2026');
  await click('#auth-submit-btn');
  await waitText('#auth-form [role="alert"]', 'Incorrect email or password.');
  await fill('#auth-pwd-input', adminPassword);
  await click('#auth-submit-btn');
  await waitHeading('Two-step verification');
  assert.equal(await text('#auth-subheading'), adminEmail);
  assert.equal(await text('#auth-submit-btn'), 'Verify and sign in');
  await fill('#auth-totp', '000000');
  await click('#auth-submit-btn');
  await waitText('#auth-form [role="alert"]', 'Invalid verification code. Try again.');
  await layout('mfa en desktop');
  await shot('mfa-en-desktop');
  await setViewport(390, 844);
  await layout('mfa en mobile');
  await shot('mfa-en-mobile');
  await setViewport(1440, 900);
  await fill('#auth-totp', totp(secret));
  await click('#auth-submit-btn');
  await waitOverlayGone();
  await see('#main-content');

  // Add-account overlay from Profile: login mode, no forgot link, English provider label.
  await page.goto(vite + '/profile', { waitUntil: 'networkidle2' });
  await see('[data-profile-section="accounts"]');
  const addButton = '[data-profile-section="accounts"] button.mp-tonal';
  await page.evaluate((selector) => {
    document.querySelector(selector)?.scrollIntoView({ block: 'center' });
  }, addButton);
  await click(addButton);
  await see('#auth-page-overlay');
  await waitHeading('Add account');
  assert.equal(
    await page.$eval('#auth-page-overlay', (el) => el.getAttribute('aria-label')),
    'Add account',
  );
  assert.equal(await page.$('#auth-forgot-btn'), null);
  await waitText('#auth-page-overlay', 'Sign in with Acme ID');
  assert.equal(await text('#auth-submit-btn'), 'Sign in and switch');
  await layout('add account en desktop');
  await shot('add-en-desktop');
  await setViewport(390, 844);
  await layout('add account en mobile');
  assert.equal(await text('#auth-mob-back-label'), 'Back');
  await shot('add-en-mobile');
  await clickVisible('#auth-mob-back-btn');
  await waitOverlayGone();
  await setViewport(1440, 900);

  // Log out and exercise the forgot-password request flow.
  await authedFetch('POST', '/api/v1/auth/logout');
  await page.goto(vite + '/login', { waitUntil: 'networkidle2' });
  await see('#auth-page-overlay');
  await waitHeading('Welcome back');
  await fill('#auth-email-input', 'prefill@example.test');
  await click('#auth-forgot-btn');
  await waitHeading('Reset your password');
  assert.equal(await page.$eval('#auth-reset-email', (el) => el.value), 'prefill@example.test');
  assert.equal(await page.evaluate(() => document.activeElement?.id), 'auth-reset-email');
  await fill('#auth-reset-email', '');
  await layout('reset request en desktop');
  await shot('reset-request-en-desktop');

  await click('#auth-reset-submit');
  await waitText('#auth-reset-email-error', 'Enter your email address.');
  assert.equal((await mockCalls()).length, 0);
  await fill('#auth-reset-email', 'not-an-email');
  await click('#auth-reset-submit');
  await waitText('#auth-reset-email-error', 'Enter a valid email address.');
  assert.equal((await mockCalls()).length, 0);
  await fill('#auth-reset-email', 'nobody@example.test');
  await configureMock({ requestDelayMs: 300 });
  const requestClick = click('#auth-reset-submit');
  await page.waitForFunction(() => {
    const button = document.querySelector('#auth-reset-submit');
    return (
      button?.getAttribute('aria-busy') === 'true' &&
      button.disabled &&
      button.textContent?.includes('Sending...')
    );
  });
  await requestClick;
  await waitHeading('Check your email');
  await configureMock({ requestDelayMs: 0 });
  assert.equal(
    await text('#auth-page-overlay .mp-status-info'),
    'If nobody@example.test is registered, we have sent a password reset link.',
  );
  let calls = await mockCalls();
  assert.equal(calls.length, 1);
  assert.deepEqual(
    { path: calls[0].path, query: calls[0].query, method: calls[0].method, body: calls[0].body },
    {
      path: '/api/v1/auth/password-reset/request',
      query: '',
      method: 'POST',
      body: { email: 'nobody@example.test' },
    },
  );
  assert.equal(new URL(page.url()).pathname, '/login');
  assert.equal(new URL(page.url()).hash, '');
  await layout('reset sent en desktop');
  await shot('reset-sent-en-desktop');

  await switchLang('zh-CN');
  await waitHeading('检查你的邮箱');
  assert.equal(
    await text('#auth-page-overlay .mp-status-info'),
    '如果 nobody@example.test 已注册，我们已发送密码重置链接。',
  );
  await shot('reset-sent-zh-desktop');
  await switchLang('en-US');
  await waitHeading('Check your email');

  await configureMock({ requestMode: 'error429' });
  await click('#auth-reset-resend');
  await waitText(
    '#auth-page-overlay [role="alert"]',
    'Too many attempts. Try again in 30 seconds.',
  );
  assert.equal(await text('#auth-heading'), 'Check your email');
  calls = await mockCalls();
  assert.equal(calls.length, 2);
  assert.equal(calls[1].body.email, 'nobody@example.test');
  await configureMock({ requestMode: 'ok' });
  await click('#auth-reset-resend');
  await waitText('#auth-page-overlay .mp-status-success', 'Reset email sent again.');
  calls = await mockCalls();
  assert.equal(calls.length, 3);
  assert.equal(calls[2].body.email, 'nobody@example.test');

  await click('#auth-reset-change-email');
  await waitHeading('Reset your password');
  assert.equal(await page.$eval('#auth-reset-email', (el) => el.value), 'nobody@example.test');
  await fill('#auth-reset-email', adminEmail);
  await click('#auth-reset-submit');
  await waitHeading('Check your email');
  assert.equal(
    await text('#auth-page-overlay .mp-status-info'),
    `If ${adminEmail} is registered, we have sent a password reset link.`,
  );
  assert.ok(!/not found|unregistered|未注册/i.test(await text('#auth-page-overlay')));
  calls = await mockCalls();
  assert.equal(calls.length, 4);
  assert.equal(calls[3].body.email, adminEmail);

  await click('#auth-reset-change-email');
  await waitHeading('Reset your password');
  await fill('#auth-reset-email', 'user@example.test');
  await configureMock({ requestMode: 'error502' });
  await click('#auth-reset-submit');
  await waitText(
    '#auth-page-overlay [role="alert"]',
    'Could not send the email. Try again later or contact an administrator.',
  );
  assert.equal(await page.$eval('#auth-reset-email', (el) => el.value), 'user@example.test');
  await configureMock({ requestMode: 'ok' });
  await click('#auth-reset-submit');
  await waitHeading('Check your email');
  calls = await mockCalls();
  assert.equal(calls.length, 6);
  assert.equal(calls[5].body.email, 'user@example.test');

  // Mobile forgot-password request and sent states, then return to login in the SPA.
  await setViewport(390, 844);
  await click('#auth-reset-change-email');
  await waitHeading('Reset your password');
  await layout('reset request mobile');
  await shot('reset-request-mobile');
  await fill('#auth-reset-email', 'mobile@example.test');
  await click('#auth-reset-submit');
  await waitHeading('Check your email');
  await layout('reset sent mobile');
  await shot('reset-sent-mobile');
  await click('#auth-reset-back');
  await waitHeading('Welcome back');
  assert.equal(new URL(page.url()).pathname, '/login');
  assert.equal(new URL(page.url()).hash, '');
  await setViewport(1440, 900);

  // Feature flag off hides the forgot link; login tabs still work on mobile.
  await configureMock({ passwordResetEnabled: false });
  await page.reload({ waitUntil: 'networkidle2' });
  await see('#auth-page-overlay');
  await waitHeading('Welcome back');
  assert.equal(await page.$('#auth-forgot-btn'), null);
  await setViewport(390, 844);
  await layout('login flag-off en mobile');
  await switchLang('zh-CN');
  await waitHeading('欢迎回来');
  await layout('login zh mobile');
  await shot('login-zh-mobile');
  await click('#auth-tab-register');
  await waitHeading('创建 MeowPan 账号');
  await layout('register zh mobile');
  await shot('register-zh-mobile');
  await switchLang('en-US');
  await waitHeading('Create your MeowPan account');
  assert.equal(await text('#auth-submit-btn'), 'Create account');
  await layout('register en mobile');
  await shot('register-en-mobile');
  await click('#auth-tab-login');
  await waitHeading('Welcome back');
  await setViewport(1440, 900);
  await configureMock({ passwordResetEnabled: true });
  await page.reload({ waitUntil: 'networkidle2' });
  await see('#auth-page-overlay');
  await waitHeading('Welcome back');
  await see('#auth-forgot-btn');
  await setViewport(390, 844);
  await layout('login flag-on en mobile');
  await shot('login-en-mobile');
  await setViewport(1440, 900);
  await switchLang('zh-CN');
  await waitHeading('欢迎回来');
  await page.reload({ waitUntil: 'networkidle2' });
  await see('#auth-page-overlay');
  await waitHeading('欢迎回来');

  // Standalone reset-token mount to simulate the Shell passing resetToken.
  const mountReset = async (token) => {
    await page.evaluate(async (resetToken) => {
      const overlaySource = await (await fetch('/src/overlays/AuthOverlay.tsx')).text();
      const mainSource = await (await fetch('/src/main.tsx')).text();
      const reactUrl = overlaySource.match(
        /from\s+"([^"]*\/node_modules\/\.vite\/deps\/react\.js\?[^"]*)"/,
      )?.[1];
      const reactDomUrl = mainSource.match(
        /from\s+"([^"]*\/node_modules\/\.vite\/deps\/react-dom_client\.js\?[^"]*)"/,
      )?.[1];
      const storeUrl = overlaySource.match(/from\s+"([^"]*\/src\/lib\/store\.tsx[^"]*)"/)?.[1];
      if (!reactUrl || !reactDomUrl || !storeUrl) {
        throw new Error('Vite module URLs not found');
      }
      const React = (await import(reactUrl)).default;
      const createRoot = (await import(reactDomUrl)).default.createRoot;
      const { AppProvider } = await import(storeUrl);
      const { default: AuthOverlay } = await import('/src/overlays/AuthOverlay.tsx');
      document.body.innerHTML = '<div id="auth-reset-test-root"></div>';
      window.history.replaceState({}, '', '/login#reset=fake-fragment');
      const root = createRoot(document.getElementById('auth-reset-test-root'));
      root.render(
        React.createElement(AppProvider, null, React.createElement(AuthOverlay, { resetToken })),
      );
    }, token);
    await see('#auth-page-overlay');
  };

  const invalidToken = 'test-reset-invalid-token';
  await mountReset(invalidToken);
  await waitHeading('设置新密码');
  assert.equal(await page.$('#auth-forgot-btn'), null);
  await layout('reset confirm zh desktop');
  await shot('reset-confirm-zh-desktop');
  await switchLang('en-US');
  await waitHeading('Set a new password');
  assert.equal(await text('#auth-reset-pwd-label'), 'New password');
  assert.equal(await page.$eval('#auth-reset-confirm', (el) => el.value), '');
  assert.equal(await text('#auth-reset-confirm-label'), 'Confirm new password');

  await click('#auth-reset-submit');
  await waitText('#auth-reset-pwd-error', 'Enter a new password.');
  await waitText('#auth-reset-confirm-error', 'Re-enter the new password.');
  assert.equal((await mockCalls()).length, 0);
  await fill('#auth-reset-password', 'short');
  await fill('#auth-reset-confirm', 'short');
  await click('#auth-reset-submit');
  await waitText('#auth-reset-pwd-error', 'Password must be at least 8 characters.');
  assert.equal((await mockCalls()).length, 0);
  await fill('#auth-reset-password', 'TestPass!2026');
  await fill('#auth-reset-confirm', 'TestPass!2027');
  await click('#auth-reset-submit');
  await waitText('#auth-reset-confirm-error', 'Passwords do not match.');
  assert.equal((await mockCalls()).length, 0);
  await click('#auth-reset-toggle-pwd');
  assert.equal(await page.$eval('#auth-reset-password', (el) => el.type), 'text');
  await click('#auth-reset-toggle-confirm');
  assert.equal(await page.$eval('#auth-reset-confirm', (el) => el.type), 'text');
  await fill('#auth-reset-confirm', 'TestPass!2026');

  await configureMock({ confirmMode: 'error429' });
  await click('#auth-reset-submit');
  await waitText(
    '#auth-page-overlay [role="alert"]',
    'Too many attempts. Try again in 20 seconds.',
  );
  calls = await mockCalls();
  assert.equal(calls.length, 1);
  assert.deepEqual(
    { path: calls[0].path, query: calls[0].query, method: calls[0].method, body: calls[0].body },
    {
      path: '/api/v1/auth/password-reset/confirm',
      query: '',
      method: 'POST',
      body: { token: invalidToken, password: 'TestPass!2026' },
    },
  );
  assert.equal(await page.$eval('#auth-reset-password', (el) => el.value), 'TestPass!2026');

  await configureMock({ confirmMode: 'fieldError' });
  await click('#auth-reset-submit');
  await waitText('#auth-reset-pwd-error', 'Password must be at least 8 characters.');
  assert.equal((await mockCalls()).length, 2);

  await configureMock({ confirmMode: 'invalid' });
  await click('#auth-reset-submit');
  await waitHeading('Reset link invalid');
  await waitText(
    '#auth-page-overlay [role="alert"]',
    'This reset link is invalid or has expired. Request a new one.',
  );
  calls = await mockCalls();
  assert.equal(calls.length, 3);
  assert.equal(calls[2].body.token, invalidToken);
  assert.ok(!(await text('#auth-page-overlay')).includes(invalidToken));

  await waitNavigation(() => click('#auth-reset-retry'));
  await see('#auth-page-overlay');
  await waitHeading('Reset your password');
  assert.equal(new URL(page.url()).pathname, '/login');
  assert.equal(new URL(page.url()).hash, '');
  await layout('retry request after real navigation');
  await fill('#auth-reset-email', adminEmail);
  await click('#auth-reset-submit');
  await waitHeading('Check your email');
  await click('#auth-reset-back');
  await waitHeading('Welcome back');

  // Valid reset token: validation, success guidance and real navigation back to login.
  const validToken = 'test-reset-valid-token';
  await configureMock({ confirmMode: 'ok', requestMode: 'ok' });
  await mountReset(validToken);
  await waitHeading('Set a new password');
  await layout('reset confirm en desktop');
  await shot('reset-confirm-en-desktop');
  await setViewport(390, 844);
  await layout('reset confirm en mobile');
  await shot('reset-confirm-en-mobile');
  await switchLang('zh-CN');
  await waitHeading('设置新密码');
  assert.equal(await text('#auth-reset-submit'), '保存新密码');
  assert.equal(await text('#auth-reset-back'), '返回登录');
  await layout('reset confirm zh mobile');
  await shot('reset-confirm-zh-mobile');
  await switchLang('en-US');
  await waitHeading('Set a new password');
  await fill('#auth-reset-password', 'NewPass!2026');
  await fill('#auth-reset-confirm', 'NewPass!2026');
  await configureMock({ confirmDelayMs: 300 });
  const confirmClick = click('#auth-reset-submit');
  await page.waitForFunction(() => {
    const button = document.querySelector('#auth-reset-submit');
    return (
      button?.getAttribute('aria-busy') === 'true' &&
      button.disabled &&
      button.textContent?.includes('Saving...')
    );
  });
  await confirmClick;
  await waitHeading('Password updated');
  await configureMock({ confirmDelayMs: 0 });
  await waitText('#auth-subheading', 'Sign in again with your new password.');
  assert.ok(!(await text('#auth-page-overlay')).includes(validToken));
  calls = await mockCalls();
  const confirmCalls = calls.filter((call) => call.path.endsWith('/password-reset/confirm'));
  assert.equal(confirmCalls.length, 1);
  assert.deepEqual(confirmCalls[0].body, { token: validToken, password: 'NewPass!2026' });
  assert.equal(confirmCalls[0].query, '');
  await layout('reset done en mobile');
  await shot('reset-done-en-mobile');
  await setViewport(1440, 900);

  await waitNavigation(() => click('#auth-reset-done-login'));
  await see('#auth-page-overlay');
  await waitHeading('Welcome back');
  assert.equal(new URL(page.url()).pathname, '/login');
  assert.equal(new URL(page.url()).hash, '');
  await see('#auth-email-input');
  await see('#auth-pwd-input');
  await layout('login after reset navigation');

  // Confirm the normal login surface still works after the real navigation.
  await fill('#auth-email-input', adminEmail);
  await fill('#auth-pwd-input', adminPassword);
  await click('#auth-submit-btn');
  await waitHeading('Two-step verification');
  await fill('#auth-totp', totp(secret));
  await click('#auth-submit-btn');
  await waitOverlayGone();
  await see('#main-content');

  assert.deepEqual(errors, []);
});
