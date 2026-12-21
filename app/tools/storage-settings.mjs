// Run from app/ with Vite on 5183. Exercises admin storage policy upload settings,
// capability-driven controls, validation focus, preservation across driver switch /
// retry / OAuth return, zh-CN & en-US copy, and desktop + narrow-screen layout.
import assert from 'node:assert/strict';
import { join } from 'node:path';
import { withTestDrive } from './drive-browser.mjs';

await withTestDrive(async ({ page, db, vite, apiOrigin, errors }) => {
  const wait = (selector) => page.waitForSelector(selector, { visible: true });
  const click = async (selector) => {
    const el = await wait(selector);
    await el.evaluate((node) => node.scrollIntoView({ block: 'center' }));
    await el.click();
  };
  const setInput = async (selector, text) => {
    const el = await wait(selector);
    await el.evaluate((node) => node.scrollIntoView({ block: 'center' }));
    await el.focus();
    await page.keyboard.down('Control');
    await page.keyboard.press('a');
    await page.keyboard.up('Control');
    await page.keyboard.press('Backspace');
    if (text) await page.type(selector, text);
  };
  const readVal = (selector) => page.$eval(selector, (el) => el.value);
  const toggleLocale = async (lang) => {
    await click('.adm-top [data-set-locale="' + lang + '"]');
    await page.waitForFunction((target) => document.documentElement.lang === target, {}, lang);
  };
  const checkLayout = async (label) => {
    const issues = await page.evaluate(async () => {
      await Promise.all(
        document
          .getAnimations()
          .filter((a) => a.effect?.getTiming().iterations !== Infinity)
          .map((a) => a.finished.catch(() => {})),
      );
      const selectors = [
        'body',
        '.adm-shell',
        '.adm-scroll',
        '.adm-page',
        '.adm-panel',
        '.adm-wizard',
        '.mp-steps',
        '.storage-settings',
        '.adm-detail',
      ];
      const overflow = [...document.querySelectorAll(selectors.join(','))]
        .filter((e) => e.clientWidth > 0 && e.scrollWidth > e.clientWidth + 2)
        .map((e) => [e.className || e.tagName, e.scrollWidth - e.clientWidth]);
      const middleDots = [...document.querySelectorAll('.adm-wizard, .storage-list')]
        .map((e) => e.innerText)
        .filter((text) => text.includes('·'));
      return { overflow, middleDots };
    });
    if (process.env.BROWSE_SHOTS) {
      await page.screenshot({
        path: join(process.env.BROWSE_SHOTS, 'storage-settings-' + label + '.png'),
      });
    }
    assert.deepEqual(issues.overflow, [], label + ' overflow');
    assert.deepEqual(issues.middleDots, [], label + ' middle dot copy');
  };

  // Replace default interceptor with one that records writes & supports fault/OAuth simulation.
  const writes = [];
  const probes = [];
  let nextSaveFault = null;
  let mockOAuthUrl = null;
  page.removeAllListeners('request');
  page.on('request', (r) => {
    const u = new URL(r.url());
    if (u.pathname.startsWith('/api/')) {
      if (u.pathname.endsWith('/probe') || u.pathname.endsWith('/policies/test')) {
        probes.push(u.pathname);
      }
      if (
        u.pathname === '/api/v1/admin/policies/oauth/start' &&
        r.method() === 'POST' &&
        mockOAuthUrl
      ) {
        const authorize_url = mockOAuthUrl;
        mockOAuthUrl = null;
        return r.respond({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({ data: { authorize_url } }),
        });
      }
      if (
        (u.pathname === '/api/v1/admin/policies' && r.method() === 'POST') ||
        (/^\/api\/v1\/admin\/policies\/[^/]+$/.test(u.pathname) && r.method() === 'PATCH')
      ) {
        const payload = JSON.parse(r.postData() || '{}');
        writes.push({ method: r.method(), path: u.pathname, body: payload });
        if (nextSaveFault) {
          const fault = nextSaveFault;
          nextSaveFault = null;
          return r.respond({
            status: fault.status,
            contentType: 'application/json',
            body: JSON.stringify(fault.body),
          });
        }
      }
      return r.continue({ url: apiOrigin + u.pathname + u.search });
    }
    return r.continue();
  });

  await page.evaluate(async () => {
    const { api } = await import('/src/lib/api.ts');
    await api.auth.register({
      email: 'storage-settings@example.test',
      name: '存储策略验收',
      password: crypto.randomUUID() + 'Aa1',
    });
  });

  await page.goto(vite + '/admin/storages', { waitUntil: 'networkidle2' });
  await wait('[data-policy-id="pol-local"]');

  // 1. Verify single-bucket icon remains intact on pol-s3 in list.
  const s3Row = '[data-policy-id="pol-s3"]';
  assert.equal(await page.$$eval(s3Row + ' .adm-driver-mark svg', (svgs) => svgs.length), 1);
  assert.equal(await page.$eval(s3Row + ' .adm-driver-mark', (el) => el.textContent.trim()), '');

  // 2. Edit existing pol-local: lands directly on Step 2 (存储与上传) without probing.
  await click('[data-policy-id="pol-local"] ::-p-text(编辑配置)');
  await wait('#storage-chunk_size_mib');
  assert.equal(probes.length, 0, 'editing saved policy must not require probing');
  assert.equal(
    await page.$eval('.mp-steps li[aria-current="step"]', (el) => el.textContent.trim()),
    '3存储与上传',
  );
  // Local driver does not support direct upload -> upload_mode hidden; no redundant helper captions.
  assert.equal(await page.$('#storage-upload_mode'), null);
  assert.equal(
    await page.$$eval('[aria-labelledby="storage-sec-upload"] small', (nodes) => nodes.length),
    0,
  );
  assert.equal(await page.$eval('#storage-chunk_size_mib', (el) => el.getAttribute('min')), '1');
  assert.equal(await page.$eval('#storage-chunk_size_mib', (el) => el.getAttribute('max')), '1024');
  assert.equal(await page.$eval('#storage-parallel_parts', (el) => el.getAttribute('min')), '1');
  assert.equal(await page.$eval('#storage-parallel_parts', (el) => el.getAttribute('max')), '32');
  assert.equal(await page.$eval('#storage-session_ttl_hours', (el) => el.getAttribute('min')), '1');
  assert.equal(
    await page.$eval('#storage-session_ttl_hours', (el) => el.getAttribute('max')),
    '168',
  );

  // Validation + focus on chunk_size_mib, parallel_parts, session_ttl_hours.
  await setInput('#storage-chunk_size_mib', '0');
  await click('.mp-wizard-footer .adm-primary');
  await wait('#storage-chunk_size_mib-error');
  assert.equal(await page.evaluate(() => document.activeElement?.id), 'storage-chunk_size_mib');

  await setInput('#storage-chunk_size_mib', '1.5');
  await click('.mp-wizard-footer .adm-primary');
  await wait('#storage-chunk_size_mib-error');
  assert.equal(await page.evaluate(() => document.activeElement?.id), 'storage-chunk_size_mib');

  await setInput('#storage-chunk_size_mib', '16');
  await setInput('#storage-parallel_parts', '33');
  await click('.mp-wizard-footer .adm-primary');
  await wait('#storage-parallel_parts-error');
  assert.equal(await page.evaluate(() => document.activeElement?.id), 'storage-parallel_parts');

  await setInput('#storage-parallel_parts', '5');
  await setInput('#storage-session_ttl_hours', '200');
  await click('.mp-wizard-footer .adm-primary');
  await wait('#storage-session_ttl_hours-error');
  assert.equal(await page.evaluate(() => document.activeElement?.id), 'storage-session_ttl_hours');

  await setInput('#storage-session_ttl_hours', '48');
  await checkLayout('local-step2-zh');

  // Review step shows effective settings and hides upload_mode for local.
  await click('.mp-wizard-footer .adm-primary');
  await wait('[data-review-upload]');
  assert.equal(
    await page.$eval('[data-review-field="chunk_size_mib"]', (e) => e.innerText),
    '16 MiB',
  );
  assert.equal(await page.$eval('[data-review-field="parallel_parts"]', (e) => e.innerText), '5');
  assert.equal(
    await page.$eval('[data-review-field="session_ttl_hours"]', (e) => e.innerText),
    '48 小时',
  );
  assert.equal(await page.$('[data-review-field="upload_mode"]'), null);
  await checkLayout('local-review-zh');

  // 3. Backend 400 field_errors jumps back to Step 2 and focuses field; 500 retry preserves draft.
  nextSaveFault = {
    status: 400,
    body: {
      error: {
        code: 'INVALID_ARGUMENT',
        message: '存储策略参数无效',
        field_errors: { chunk_size_mib: '分片大小超出允许范围' },
      },
    },
  };
  await click('.mp-wizard-footer .adm-primary');
  await wait('#storage-chunk_size_mib-error');
  assert.equal(await page.evaluate(() => document.activeElement?.id), 'storage-chunk_size_mib');
  assert.equal(await readVal('#storage-chunk_size_mib'), '16');
  assert.equal(await readVal('#storage-parallel_parts'), '5');
  assert.equal(await readVal('#storage-session_ttl_hours'), '48');

  // Advance to Review again, trigger 500 error, then retry successfully without losing fields.
  await click('.mp-wizard-footer .adm-primary');
  await wait('[data-review-upload]');
  nextSaveFault = {
    status: 500,
    body: { error: { code: 'INTERNAL_ERROR', message: '临时服务错误' } },
  };
  await click('.mp-wizard-footer .adm-primary');
  await wait('.adm-wizard .adm-error');
  assert.equal(
    await page.$eval('[data-review-field="chunk_size_mib"]', (e) => e.innerText),
    '16 MiB',
  );
  await click('.mp-wizard-footer .adm-primary');
  await wait('[data-policy-id="pol-local"] .storage-upload-meta');

  const localSave = writes.at(-1);
  assert.equal(localSave.method, 'PATCH');
  assert.equal(localSave.path, '/api/v1/admin/policies/pol-local');
  assert.deepEqual(localSave.body.options, {
    chunk_size_mib: 16,
    parallel_parts: 5,
    session_ttl_hours: 48,
  });
  assert.equal(probes.length, 0);

  // Reload and verify read-back on list + Step 2.
  await page.reload({ waitUntil: 'networkidle2' });
  await wait('[data-policy-id="pol-local"] .storage-upload-meta');
  assert.match(
    await page.$eval('[data-policy-id="pol-local"] .storage-upload-meta', (e) => e.innerText),
    /分片 16 MiB.*并行 5.*会话 48 小时/,
  );

  // 4. Omit preserves unchanged upload options (省略保留), null clears cleared ones (null 清除).
  await click('[data-policy-id="pol-local"] ::-p-text(编辑配置)');
  await wait('#storage-chunk_size_mib');
  assert.equal(await readVal('#storage-chunk_size_mib'), '16');
  assert.equal(await readVal('#storage-parallel_parts'), '5');
  assert.equal(await readVal('#storage-session_ttl_hours'), '48');
  // Edit only label -> upload options must be omitted in PATCH and remain in DB.
  await setInput('#storage-label', '本地存储 NVMe SSD 主盘');
  await click('.mp-wizard-footer .adm-primary');
  await wait('[data-review-upload]');
  await click('.mp-wizard-footer .adm-primary');
  await wait('[data-policy-id="pol-local"]');
  const omitSave = writes.at(-1);
  assert.equal(omitSave.body.options?.chunk_size_mib, undefined);
  assert.equal(omitSave.body.options?.parallel_parts, undefined);
  assert.equal(omitSave.body.options?.session_ttl_hours, undefined);
  const storedAfterOmit = JSON.parse(
    db.prepare("SELECT options_json FROM storage_policies WHERE id='pol-local'").get().options_json,
  );
  assert.equal(storedAfterOmit.chunk_size_mib, 16);
  assert.equal(storedAfterOmit.parallel_parts, 5);
  assert.equal(storedAfterOmit.session_ttl_hours, 48);

  // Clear chunk_size_mib & session_ttl_hours, keep parallel_parts -> sends null for cleared keys only.
  await click('[data-policy-id="pol-local"] ::-p-text(编辑配置)');
  await wait('#storage-chunk_size_mib');
  await setInput('#storage-chunk_size_mib', '');
  await setInput('#storage-session_ttl_hours', '');
  await click('.mp-wizard-footer .adm-primary');
  await wait('[data-review-upload]');
  assert.match(
    await page.$eval('[data-review-field="chunk_size_mib"]', (e) => e.innerText),
    /跟随站点/,
  );
  assert.equal(await page.$eval('[data-review-field="parallel_parts"]', (e) => e.innerText), '5');
  assert.equal(
    await page.$eval('[data-review-field="session_ttl_hours"]', (e) => e.innerText),
    '跟随站点',
  );
  await click('.mp-wizard-footer .adm-primary');
  await wait('[data-policy-id="pol-local"]');
  const clearSave = writes.at(-1);
  assert.equal(clearSave.body.options.chunk_size_mib, null);
  assert.equal(clearSave.body.options.session_ttl_hours, null);
  assert.equal(Object.hasOwn(clearSave.body.options, 'parallel_parts'), false);

  await page.reload({ waitUntil: 'networkidle2' });
  await click('[data-policy-id="pol-local"] ::-p-text(编辑配置)');
  await wait('#storage-chunk_size_mib');
  assert.equal(await readVal('#storage-chunk_size_mib'), '');
  assert.equal(await readVal('#storage-parallel_parts'), '5');
  assert.equal(await readVal('#storage-session_ttl_hours'), '');
  // Reset defaults clears remaining parallel_parts via null.
  await click('#storage-reset-upload');
  assert.equal(await readVal('#storage-parallel_parts'), '');
  await click('.mp-wizard-footer .adm-primary');
  await wait('[data-review-upload]');
  assert.equal(
    await page.$eval('[data-review-field="parallel_parts"]', (e) => e.innerText),
    '10（默认）',
  );
  await click('.mp-wizard-footer .adm-primary');
  await wait('[data-policy-id="pol-local"]');
  assert.equal(writes.at(-1).body.options.parallel_parts, null);
  assert.equal(await page.$('[data-policy-id="pol-local"] .storage-upload-meta'), null);

  // 5. Add new S3 policy: single bucket icon, S3 5 MiB floor, upload_mode visible, read-back & clear.
  await click('.storage-actions .adm-primary');
  await wait('.adm-wizard [data-category="object_storage"]');
  // Single bucket SVG on s3 driver card.
  const s3CardIcons = await page.$$eval('.mp-driver', (cards) => {
    const card = cards.find((c) => c.textContent.includes('S3 兼容存储'));
    return card ? card.querySelectorAll('.adm-driver-mark svg').length : -1;
  });
  assert.equal(s3CardIcons, 1);

  await click('.mp-driver ::-p-text(S3 兼容存储)');
  await click('.mp-wizard-footer .adm-primary');
  await wait('#storage-endpoint');
  await setInput('#storage-endpoint', 'https://s3.example.test');
  await setInput('#storage-bucket', 'media-bucket');
  await click('.mp-wizard-footer .adm-primary');
  await wait('#storage-upload_mode');

  // Verify S3 5 MiB floor placeholder and live feedback when < 5.
  assert.match(await page.$eval('#storage-chunk_size_mib', (e) => e.placeholder), /5 MiB/);
  assert.equal(await page.$('#storage-chunk_size_mib-hint'), null);
  await setInput('#storage-name', 'media-s3');
  await setInput('#storage-label', '媒体对象存储');
  await setInput('#storage-prefix', 'media/');
  await setInput('#storage-chunk_size_mib', '2');
  assert.match(await page.$eval('#storage-chunk_size_mib-hint', (e) => e.innerText), /5 MiB/);
  await setInput('#storage-parallel_parts', '4');
  await setInput('#storage-session_ttl_hours', '24');
  await click('#storage-upload_mode');
  await click('[role="listbox"] ::-p-text(服务端中转)');

  // Check Review effective 5 MiB floor when chunk_size_mib is 2 on S3.
  await click('.mp-wizard-footer .adm-primary');
  await wait('[data-review-upload]');
  assert.match(
    await page.$eval('[data-review-field="chunk_size_mib"]', (e) => e.innerText),
    /5 MiB.*2 MiB/,
  );
  assert.equal(
    await page.$eval('[data-review-field="upload_mode"]', (e) => e.innerText),
    '服务端中转',
  );

  // Jump back to Step 2 via clickable stepper, update chunk to 12, then save.
  await click('.adm-step-btn[data-step="2"]');
  await wait('#storage-chunk_size_mib');
  await setInput('#storage-chunk_size_mib', '12');
  await click('.adm-step-btn[data-step="3"]');
  await wait('[data-review-upload]');
  assert.equal(
    await page.$eval('[data-review-field="chunk_size_mib"]', (e) => e.innerText),
    '12 MiB',
  );
  await click('.mp-wizard-footer .adm-primary');
  await wait('.storage-list');

  const createS3 = writes.at(-1);
  assert.equal(createS3.method, 'POST');
  assert.equal(createS3.body.driver, 's3');
  assert.equal(createS3.body.options.chunk_size_mib, 12);
  assert.equal(createS3.body.options.parallel_parts, 4);
  assert.equal(createS3.body.options.session_ttl_hours, 24);
  assert.equal(createS3.body.options.upload_mode, 'proxy');

  // Reload, edit newly created S3 policy directly into Step 2, verify read-back and clearing upload_mode.
  await page.reload({ waitUntil: 'networkidle2' });
  const createdId = db.prepare("SELECT id FROM storage_policies WHERE name='media-s3'").get().id;
  await wait(`[data-policy-id="${createdId}"] .storage-upload-meta`);
  await click(`[data-policy-id="${createdId}"] ::-p-text(编辑配置)`);
  await wait('#storage-upload_mode');
  assert.equal(await readVal('#storage-chunk_size_mib'), '12');
  assert.equal(await readVal('#storage-parallel_parts'), '4');
  assert.equal(await readVal('#storage-session_ttl_hours'), '24');
  assert.equal(await page.$eval('#storage-upload_mode', (e) => e.innerText.trim()), '服务端中转');

  // Switch upload_mode back to auto -> sends null to clear upload_mode, omits other unchanged options.
  await click('#storage-upload_mode');
  await click('[role="listbox"] ::-p-text(自动（支持时直传）)');
  await click('.mp-wizard-footer .adm-primary');
  await wait('[data-review-upload]');
  assert.equal(
    await page.$eval('[data-review-field="upload_mode"]', (e) => e.innerText),
    '自动（支持时直传）',
  );
  await click('.mp-wizard-footer .adm-primary');
  await wait(`[data-policy-id="${createdId}"]`);
  const clearModeSave = writes.at(-1);
  assert.equal(clearModeSave.body.options.upload_mode, null);
  assert.equal(Object.hasOwn(clearModeSave.body.options, 'chunk_size_mib'), false);
  const storedS3 = JSON.parse(
    db.prepare('SELECT options_json FROM storage_policies WHERE id=?').get(createdId).options_json,
  );
  assert.equal(Object.hasOwn(storedS3, 'upload_mode'), false);
  assert.equal(storedS3.chunk_size_mib, 12);

  // 6. Driver switch preserves all Step 2 fields including upload options.
  await click('.storage-actions .adm-primary');
  await wait('.adm-wizard [data-category="object_storage"]');
  await click('.mp-driver ::-p-text(S3 兼容存储)');
  await click('.mp-wizard-footer .adm-primary');
  await wait('#storage-endpoint');
  await setInput('#storage-endpoint', 'https://switch.example.test');
  await setInput('#storage-bucket', 'switch-bucket');
  await click('.mp-wizard-footer .adm-primary');
  await wait('#storage-upload_mode');
  await setInput('#storage-name', 'switch-test');
  await setInput('#storage-label', '切换驱动测试');
  await setInput('#storage-prefix', 'keep/');
  await setInput('#storage-chunk_size_mib', '32');
  await setInput('#storage-parallel_parts', '6');
  await setInput('#storage-session_ttl_hours', '72');
  await click('#storage-upload_mode');
  await click('[role="listbox"] ::-p-text(服务端中转)');

  // Switch s3 -> r2 (presign supported): all fields + upload_mode retained.
  await click('.adm-step-btn[data-step="0"]');
  await wait('.mp-driver ::-p-text(Cloudflare R2)');
  await click('.mp-driver ::-p-text(Cloudflare R2)');
  await click('.mp-wizard-footer .adm-primary');
  await wait('#storage-account_id');
  await setInput('#storage-account_id', 'cf-acc-01');
  await setInput('#storage-bucket', 'r2-bucket');
  await click('.mp-wizard-footer .adm-primary');
  await wait('#storage-upload_mode');
  assert.equal(await readVal('#storage-name'), 'switch-test');
  assert.equal(await readVal('#storage-label'), '切换驱动测试');
  assert.equal(await readVal('#storage-prefix'), 'keep/');
  assert.equal(await readVal('#storage-chunk_size_mib'), '32');
  assert.equal(await readVal('#storage-parallel_parts'), '6');
  assert.equal(await readVal('#storage-session_ttl_hours'), '72');
  assert.equal(await page.$eval('#storage-upload_mode', (e) => e.innerText.trim()), '服务端中转');

  // Switch r2 -> local (non-presign): upload_mode hidden, other fields still preserved.
  await click('.adm-step-btn[data-step="0"]');
  await wait('.mp-driver ::-p-text(本机存储)');
  await click('.mp-driver ::-p-text(本机存储)');
  await click('.adm-step-btn[data-step="2"]');
  await wait('#storage-chunk_size_mib');
  assert.equal(await readVal('#storage-name'), 'switch-test');
  assert.equal(await readVal('#storage-prefix'), 'keep/');
  assert.equal(await readVal('#storage-chunk_size_mib'), '32');
  assert.equal(await readVal('#storage-parallel_parts'), '6');
  assert.equal(await readVal('#storage-session_ttl_hours'), '72');
  assert.equal(await page.$('#storage-upload_mode'), null);

  // 7. OAuth callback preserves Step 1 and Step 2 fields including upload options.
  await click('.adm-step-btn[data-step="0"]');
  await wait('.mp-driver ::-p-text(Google Drive)');
  await click('.mp-driver ::-p-text(Google Drive)');
  await click('.mp-wizard-footer .adm-primary');
  await wait('#storage-client_id');
  await setInput('#storage-client_id', 'gd-client-123');
  mockOAuthUrl =
    vite + '/admin/storages?oauth_status=ok&driver=google_drive&oauth_ticket=test-oauth-ticket';
  await Promise.all([
    page.waitForNavigation({ waitUntil: 'networkidle2' }),
    click('.mp-panel .adm-primary'),
  ]);
  await wait('.adm-badge.mp-status-success');
  assert.equal(await readVal('#storage-client_id'), 'gd-client-123');
  await click('.mp-wizard-footer .adm-primary');
  await wait('#storage-chunk_size_mib');
  assert.equal(await readVal('#storage-name'), 'switch-test');
  assert.equal(await readVal('#storage-label'), '切换驱动测试');
  assert.equal(await readVal('#storage-prefix'), 'keep/');
  assert.equal(await readVal('#storage-chunk_size_mib'), '32');
  assert.equal(await readVal('#storage-parallel_parts'), '6');
  assert.equal(await readVal('#storage-session_ttl_hours'), '72');
  assert.equal(await page.$('#storage-upload_mode'), null);

  // 8. English & narrow-screen (360px / 390px) checks without losing draft values.
  await toggleLocale('en-US');
  await wait('#storage-chunk_size_mib');
  assert.equal(await readVal('#storage-name'), 'switch-test');
  assert.equal(await readVal('#storage-chunk_size_mib'), '32');
  assert.equal(
    await page.$eval('#storage-sec-upload', (e) => e.innerText.trim()),
    'Upload & transfer',
  );
  await page.setViewport({ width: 390, height: 844 });
  await checkLayout('mobile-390-step2-en');
  await click('.mp-wizard-footer .adm-primary');
  await wait('[data-review-upload]');
  assert.equal(
    await page.$eval('[data-review-field="chunk_size_mib"]', (e) => e.innerText),
    '32 MiB',
  );
  assert.equal(
    await page.$eval('[data-review-field="session_ttl_hours"]', (e) => e.innerText),
    '72 hours',
  );
  await checkLayout('mobile-390-review-en');

  await page.setViewport({ width: 360, height: 800 });
  await checkLayout('mobile-360-review-en');
  await toggleLocale('zh-CN');
  await wait('[data-review-upload]');
  await checkLayout('mobile-360-review-zh');
  await click('.adm-step-btn[data-step="2"]');
  await wait('#storage-chunk_size_mib');
  await checkLayout('mobile-360-step2-zh');

  // Return to list and check narrow screen list with custom upload summary.
  await click('.adm-wizard .adm-link');
  await wait(`[data-policy-id="${createdId}"] .storage-upload-meta`);
  await checkLayout('mobile-360-list-zh');
  await toggleLocale('en-US');
  await wait(`[data-policy-id="${createdId}"] .storage-upload-meta`);
  assert.match(
    await page.$eval(`[data-policy-id="${createdId}"] .storage-upload-meta`, (e) => e.innerText),
    /Chunk 12 MiB.*Parallel 4.*TTL 24 h/,
  );
  await checkLayout('mobile-360-list-en');

  assert.deepEqual(errors, []);
  console.log(
    'Passed: direct Step 2 edit without probe, capability-driven upload options, S3 5 MiB floor, null clear / omit preserve, validation focus, driver switch, retry, OAuth callback, zh/en & narrow screens.',
  );
});
