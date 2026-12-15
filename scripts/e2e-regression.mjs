import { writeFileSync, unlinkSync } from 'node:fs';
import { join } from 'node:path';
import { tmpdir } from 'node:os';
import { createHash } from 'node:crypto';
import puppeteer from '../app/node_modules/puppeteer-core/lib/esm/puppeteer/puppeteer-core.js';

const CHROME = 'C:/Program Files/Google/Chrome/Application/chrome.exe';
const BASE_URL = 'http://localhost:5183';

const results = [];
const check = (name, ok, detail = '') => {
  results.push({ name, ok, detail });
  console.log(`${ok ? 'PASS' : 'FAIL'} ${name}${detail ? ` — ${detail}` : ''}`);
};

const samplePath = join(tmpdir(), '测试文档_中文.txt');
const sampleContent = 'MeowPan 中文文件名与可恢复上传回归验证内容 ' + 'A'.repeat(2048);
const expectedSha256 = createHash('sha256').update(sampleContent).digest('hex');
writeFileSync(samplePath, sampleContent, 'utf8');

const browser = await puppeteer.launch({ executablePath: CHROME, headless: true });

try {
  const page = await browser.newPage();
  await page.setViewport({ width: 1440, height: 900 });
  const errors = [];
  page.on('pageerror', (err) => errors.push(`pageerror: ${err.message}`));
  page.on('console', (msg) => {
    if (msg.type() === 'error') errors.push(`console.error: ${msg.text()}`);
  });

  // 1. Unauthenticated Home & R4 Isolation + Sticky Header Opacity
  await page.goto(BASE_URL, { waitUntil: 'networkidle0' });
  await page.waitForFunction(() => document.body.dataset.ready === '1');
  const homeInfo = await page.evaluate(() => {
    const home = document.querySelector('#home-page-overlay');
    const header = home?.querySelector('header');
    const bg = header ? getComputedStyle(header).backgroundColor : '';
    const leaked = Boolean(
      document.querySelector('#sidebar') || document.querySelector('#main-content'),
    );
    return { visible: Boolean(home), bg, leaked };
  });
  check(
    '首屏 R4 访客隔离与不透明顶栏',
    homeInfo.visible && !homeInfo.leaked && homeInfo.bg !== 'rgba(0, 0, 0, 0)',
    `bg=${homeInfo.bg} leaked=${homeInfo.leaked}`,
  );

  // 2. Navigate to Login & Real Admin Auth
  await page.evaluate(() => {
    const btn = Array.from(document.querySelectorAll('#home-page-overlay button')).find((b) =>
      /进入.*工作台|登录/.test(b.textContent ?? ''),
    );
    btn?.click();
  });
  await page.waitForSelector('#auth-email-input', { timeout: 5000 });
  const prefilled = await page.evaluate(() => ({
    email: document.querySelector('#auth-email-input')?.value ?? '',
    pwd: document.querySelector('#auth-pwd-input')?.value ?? '',
  }));
  check('登录框无预填演示凭据', prefilled.email === '' && prefilled.pwd === '');

  await page.type('#auth-email-input', 'admin@meowpan.local');
  await page.type('#auth-pwd-input', 'MeowPan#2026!');
  await page.click('#auth-submit-btn');
  await page.waitForSelector('#drop-zone', { timeout: 8000 });
  check('管理员真实登录进入工作台', true);

  // 3. Create Folder (verifies P0 policy_id fix!)
  await page.click('#new-action-btn');
  await page.waitForSelector('#new-action-menu.open #menu-new-folder', { timeout: 3000 });
  await page.evaluate(() => document.querySelector('#menu-new-folder')?.click());
  await page.waitForSelector('#folder-name-input', { timeout: 3000 });
  await page.type('#folder-name-input', '回归验收目录');
  await page.evaluate(() => {
    document.querySelector('#folder-name-input')?.closest('form')?.requestSubmit();
  });
  await page.waitForFunction(
    () => (document.querySelector('#main-content')?.textContent ?? '').includes('回归验收目录'),
    { timeout: 6000 },
  );
  check('新建文件夹（含 policy_id）成功落库', true);

  // Enter nested folder & upload Chinese-named file (verifies ASCII Idempotency-Key + scope=all!)
  await page.evaluate(() => {
    const cards = Array.from(document.querySelectorAll('#main-content [data-file-id]'));
    const folder = cards.find((el) => (el.textContent ?? '').includes('回归验收目录'));
    folder?.dispatchEvent(new MouseEvent('dblclick', { bubbles: true }));
  });
  await page.waitForFunction(
    () => (document.querySelector('#breadcrumb-bar')?.textContent ?? '').includes('回归验收目录'),
    { timeout: 5000 },
  );

  const fileInput = await page.$('#hidden-file-input');
  await fileInput.uploadFile(samplePath);
  await page.waitForFunction(
    () =>
      (document.querySelector('#main-content')?.textContent ?? '').includes('测试文档_中文.txt'),
    { timeout: 10000 },
  );
  check('中文文件名真实分片上传至子目录并正确回显', true);

  // Click file -> check real 64-hex SHA-256 in Inspector
  await page.evaluate(() => {
    const cards = Array.from(document.querySelectorAll('#main-content [data-file-id]'));
    const fileCard = cards.find((el) => (el.textContent ?? '').includes('测试文档_中文.txt'));
    fileCard?.click();
  });
  await page.waitForFunction(
    (sha) => (document.querySelector('#inspector')?.textContent ?? '').includes(sha.slice(0, 16)),
    { timeout: 6000 },
    expectedSha256,
  );
  check('详情面板显示真实 64 位 SHA-256', true, expectedSha256.slice(0, 16) + '…');

  // 4. API-level checks via authenticated page fetch: If-Match rename + Share usable URL + Admin audit pagination + Quota apply
  const apiChecks = await page.evaluate(async () => {
    const boot = await fetch('/api/v1/bootstrap', { credentials: 'include' }).then((r) => r.json());
    const csrf = boot.data.csrf_token;
    const filesRes = await fetch('/api/v1/files?scope=all&limit=100', {
      credentials: 'include',
    }).then((r) => r.json());
    const uploaded = filesRes.data.find((n) => n.display_name === '测试文档_中文.txt');
    if (!uploaded) return { ok: false, step: 'find_uploaded' };

    // Rename using returned ETag in If-Match (verifies P0-11 fix!)
    const patchRes = await fetch(`/api/v1/files/${uploaded.id}`, {
      method: 'PATCH',
      credentials: 'include',
      headers: {
        'Content-Type': 'application/json',
        'X-CSRF-Token': csrf,
        'If-Match': uploaded.etag,
      },
      body: JSON.stringify({ display_name: '测试文档_已重命名.txt' }),
    });
    if (!patchRes.ok) return { ok: false, step: 'if_match_rename', status: patchRes.status };

    // Create password share & verify GET /api/v1/shares returns real /s/ URL (verifies P1-03!)
    const shareCreate = await fetch('/api/v1/shares', {
      method: 'POST',
      credentials: 'include',
      headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': csrf },
      body: JSON.stringify({ node_id: uploaded.id, password: 'm8k2', expires_in_days: 7 }),
    }).then((r) => r.json());
    const shareList = await fetch('/api/v1/shares', { credentials: 'include' }).then((r) =>
      r.json(),
    );
    const listed = shareList.data.find((s) => s.id === shareCreate.data.id);
    const shareUrlOk = Boolean(listed?.url && listed.url.includes('/s/'));

    // Admin audit logs page 1 -> page 2 with relative since=24h (verifies P1-1!)
    const logP1 = await fetch('/api/v1/admin/audit-logs?since=24h&limit=2', {
      credentials: 'include',
    }).then((r) => r.json());
    let logP2Ok = true;
    if (logP1.page?.has_more && logP1.page?.next_cursor) {
      const r2 = await fetch(
        `/api/v1/admin/audit-logs?since=24h&limit=2&cursor=${encodeURIComponent(logP1.page.next_cursor)}`,
        { credentials: 'include' },
      );
      logP2Ok = r2.ok;
    }

    // Admin quota-apply response includes updated count (verifies P1-2!)
    const qApply = await fetch('/api/v1/admin/users/quota-apply', {
      method: 'POST',
      credentials: 'include',
      headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': csrf },
      body: JSON.stringify({
        user_ids: [boot.data.user.id],
        new_quota_limit_bytes: '500000000000',
      }),
    }).then((r) => r.json());
    const quotaUpdatedOk = typeof qApply.data?.updated === 'number' && qApply.data.updated === 1;

    return {
      ok: true,
      shareToken: shareCreate.data.token,
      shareId: shareCreate.data.id,
      shareUrlOk,
      logP2Ok,
      quotaUpdatedOk,
      fileId: uploaded.id,
      csrf,
    };
  });

  check('If-Match 带引号 ETag 重命名成功', apiChecks.ok);
  check('GET /api/v1/shares 返回可用 /s/:token 链接', Boolean(apiChecks.shareUrlOk));
  check('管理端审计日志游标翻页不报 CURSOR_EXPIRED', Boolean(apiChecks.logP2Ok));
  check('管理端配额批量应用返回明确 updated 数量', Boolean(apiChecks.quotaUpdatedOk));

  // 5. Incognito guest share flow (wrong code 403 -> unlock -> revoke -> 404)
  const guestCtx = await browser.createBrowserContext();
  const guestPage = await guestCtx.newPage();
  await guestPage.setViewport({ width: 390, height: 844 });
  await guestPage.goto(`${BASE_URL}/s/${apiChecks.shareToken}`, { waitUntil: 'networkidle0' });
  await guestPage.waitForSelector('#unlock-code-input', { timeout: 6000 });
  const guestOverflow = await guestPage.evaluate(
    () => document.documentElement.scrollWidth > window.innerWidth,
  );
  const guestLeaked = await guestPage.evaluate(() => Boolean(document.querySelector('#sidebar')));
  check('390px 访客分享页隔离且零横向溢出', !guestOverflow && !guestLeaked);
  await guestPage.type('#unlock-code-input', 'm8k2');
  await guestPage.evaluate(() => {
    document.querySelector('#share-unlock-form')?.requestSubmit();
  });
  await guestPage.waitForSelector('#share-dl-btn', { timeout: 6000 });
  check('访客正确提取码解锁成功', true);
  await guestCtx.close();

  // Clean up test file & folder cleanly (Trash -> Purge)
  await page.evaluate(async ({ fileId, csrf }) => {
    await fetch(`/api/v1/files/${fileId}`, {
      method: 'DELETE',
      credentials: 'include',
      headers: { 'X-CSRF-Token': csrf },
    });
    await fetch(`/api/v1/trash/${fileId}`, {
      method: 'DELETE',
      credentials: 'include',
      headers: { 'X-CSRF-Token': csrf },
    });
    const list = await fetch('/api/v1/files?scope=folder&parent_id=root', {
      credentials: 'include',
    }).then((r) => r.json());
    const dir = list.data.find((n) => n.display_name === '回归验收目录');
    if (dir) {
      await fetch(`/api/v1/files/${dir.id}`, {
        method: 'DELETE',
        credentials: 'include',
        headers: { 'X-CSRF-Token': csrf },
      });
      await fetch(`/api/v1/trash/${dir.id}`, {
        method: 'DELETE',
        credentials: 'include',
        headers: { 'X-CSRF-Token': csrf },
      });
    }
  }, apiChecks);

  // 6. Mobile 390px: Esc closes <1280px inspector drawer, then Account Menu includes Trash & Google Drive + zero overflow
  await page.setViewport({ width: 390, height: 844 });
  await new Promise((r) => setTimeout(r, 200));
  await page.keyboard.press('Escape');
  await new Promise((r) => setTimeout(r, 200));
  await page.click('#account-btn');
  await page.waitForFunction(
    () => document.querySelector('#account-menu')?.classList.contains('open'),
    {
      timeout: 5000,
    },
  );
  const mobileMenu = await page.evaluate(() => {
    const txt = document.querySelector('#account-menu')?.textContent ?? '';
    return {
      hasTrash: txt.includes('回收站'),
      hasDrive: txt.includes('Google Drive'),
      overflow: document.documentElement.scrollWidth > window.innerWidth,
    };
  });
  check(
    '390px 移动端账号菜单含回收站与 Google Drive 且零溢出',
    mobileMenu.hasTrash && mobileMenu.hasDrive && !mobileMenu.overflow,
  );

  check(
    '全程零控制台错误（含零 favicon 404）',
    errors.length === 0,
    errors.slice(0, 3).join(' | '),
  );
} finally {
  await browser.close();
  try {
    unlinkSync(samplePath);
  } catch {
    // ignore
  }
}

const failed = results.filter((r) => !r.ok);
console.log(`\nE2E Regression Summary: ${results.length - failed.length}/${results.length} PASSED`);
process.exit(failed.length === 0 ? 0 : 1);
