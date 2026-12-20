// Run from app/ with Vite on localhost:5183.
import assert from 'node:assert/strict';
import { mkdirSync, statSync } from 'node:fs';
import { join } from 'node:path';
import { setTimeout as delay } from 'node:timers/promises';
import { withTestDrive } from './drive-browser.mjs';

const shotsDir = process.env.BROWSE_SHOTS;

function countOperations(yaml) {
  let inPaths = false;
  let count = 0;
  for (const rawLine of yaml.split(/\r?\n/)) {
    const line = rawLine.replace(/\s+$/, '');
    if (!inPaths) {
      if (line === 'paths:') inPaths = true;
      continue;
    }
    if (line.startsWith('components:')) break;
    if (line && !/^\s/.test(line)) break;
    if (/^ {4}(get|post|put|patch|delete|head|options):\s*$/i.test(line)) count += 1;
  }
  return count;
}

function countLines(yaml) {
  return yaml.split(/\r?\n/).length;
}

await withTestDrive(async ({ page, vite, apiOrigin, errors }) => {
  const cdp = await page.createCDPSession();
  await cdp.send('Browser.grantPermissions', {
    origin: vite,
    permissions: ['clipboardReadWrite', 'clipboardSanitizedWrite'],
  });

  const specResponse = await fetch(apiOrigin + '/api/v1/openapi.yaml');
  assert.equal(specResponse.status, 200, 'openapi.yaml is served');
  const yamlText = await specResponse.text();
  const totalOps = countOperations(yamlText);
  const yamlLines = countLines(yamlText);
  assert.ok(totalOps > 100, 'contract exposes operations');

  const shot = async (name) => {
    if (!shotsDir) return;
    mkdirSync(shotsDir, { recursive: true });
    const path = join(shotsDir, name);
    await page.screenshot({ path });
    assert.ok(statSync(path).size > 1000, `screenshot ${name} has content`);
  };

  const waitForDocs = async (locale) => {
    await page.waitForSelector('#docs-page-overlay', { timeout: 9000 });
    await page.waitForFunction(
      (expected) => document.querySelectorAll('[data-api-endpoint]').length === expected,
      { timeout: 12000 },
      totalOps,
    );
    await page.waitForFunction(
      (lang) => document.documentElement.lang === lang,
      { timeout: 4000 },
      locale,
    );
  };

  const overlayText = () => page.$eval('#docs-page-overlay', (el) => el.innerText);
  const copyableText = () =>
    page.evaluate(() => {
      const overlay = document.querySelector('#docs-page-overlay');
      if (!overlay) return '';
      const clone = overlay.cloneNode(true);
      clone
        .querySelectorAll('[data-api-docs-try-status], #api-docs-raw-yaml')
        .forEach((node) => node.remove());
      return clone.textContent ?? '';
    });
  const endpointCount = () =>
    page.$$eval('[data-api-endpoint]', (els) => els.length).catch(() => 0);
  const checkTagLayout = async () => {
    const overflow = await page.$eval('[data-api-docs-tag="all"]', (el) => {
      const group = el.parentElement;
      return group.scrollWidth - group.clientWidth;
    });
    assert.ok(overflow <= 1, 'all endpoint filters fit without horizontal scrolling');
  };
  const readClipboard = () => page.evaluate(() => navigator.clipboard.readText());
  const waitClipboard = async (expected) => {
    for (let attempt = 0; attempt < 40; attempt += 1) {
      const text = await readClipboard();
      if (expected(text)) return text;
      await delay(100);
    }
    throw new Error('clipboard did not update');
  };

  await page.evaluate(async () => {
    const { api } = await import('/src/lib/api.ts');
    const stamp = crypto.randomUUID();
    await api.auth.register({
      email: `docs-viewer-${stamp}@example.test`,
      name: 'Docs Viewer',
      password: stamp + 'Aa1',
    });
  });
  await page.goto(vite + '/docs', { waitUntil: 'networkidle2' });
  await waitForDocs('zh-CN');

  assert.equal(
    await page.$eval('#docs-page-overlay h1', (el) => el.textContent.trim()),
    'MeowPan API 文档',
  );
  assert.equal(
    await page.$eval('#api-docs-result-count', (el) => el.textContent.trim()),
    `${totalOps} 个操作`,
  );
  assert.equal(
    await page.$eval('#api-docs-source-link', (el) => el.getAttribute('href')),
    '/api/v1/openapi.yaml',
  );
  assert.ok(
    await page.$eval(
      '#doc-overview a[href="/api/v1/openapi.yaml"]',
      (el) => el.getAttribute('href') === '/api/v1/openapi.yaml',
    ),
    'hero links the served OpenAPI path',
  );

  const zhText = await overlayText();
  assert.ok(!zhText.includes('\u00b7'), 'no middle dot in Chinese copy');

  const scopesText = await page.$eval('[data-api-docs-scopes]', (el) => el.innerText);
  for (const word of [
    'read',
    'write',
    'folder_list',
    'folder_read',
    'folder_id',
    'parent_id',
    'download',
    'preview',
    '403',
    'root',
    '/api/v1/files',
  ]) {
    assert.ok(scopesText.includes(word), `scope section mentions ${word}`);
  }
  const folderListScope = await page.$eval('[data-scope="folder_list"]', (el) => el.innerText);
  assert.ok(folderListScope.includes('/api/v1/files?parent_id='));
  assert.ok(!folderListScope.includes('/download'));
  assert.ok(!folderListScope.includes('/preview'));
  const folderReadScope = await page.$eval('[data-scope="folder_read"]', (el) => el.innerText);
  assert.ok(folderReadScope.includes('/api/v1/files/{id}/download'));
  assert.ok(folderReadScope.includes('/api/v1/files/{id}/preview'));
  assert.ok(folderReadScope.includes('GET|HEAD'));
  assert.ok(zhText.includes('folder_id 必须是当前用户拥有且未删除的非根目录文件夹'));
  assert.ok(zhText.includes('POST /api/v1/auth/tokens'));

  const examplesText = await page.$eval('#doc-examples', (el) => el.innerText);
  assert.ok(examplesText.includes('<personal_token>'));
  assert.ok(examplesText.includes('<folder_id>'));
  assert.ok(examplesText.includes('<csrf_token>'));
  assert.ok(!/\bmp_[A-Za-z0-9]{8,}/.test(examplesText), 'no sample API token literal');
  assert.ok(!/sk-[A-Za-z0-9]{8,}/.test(examplesText), 'no sample secret key literal');

  await shot('api-docs-zh-desktop.png');

  await page.click('[data-copy-base-url]');
  assert.equal(await waitClipboard((text) => text === `${vite}/api/v1`), `${vite}/api/v1`);
  await page.click('[data-copy-example="bearer"]');
  await page.waitForFunction(() =>
    document.querySelector('[data-copy-example="bearer"]')?.textContent?.includes('已复制'),
  );
  const copiedExample = await waitClipboard((text) => text.includes(`${vite}/api/v1/auth/me`));
  assert.ok(copiedExample.includes('<personal_token>'));
  assert.ok(!copiedExample.includes('mp_'));
  await page.click('[data-copy-path="GET /files"]');
  assert.equal(await waitClipboard((text) => text === '/api/v1/files'), '/api/v1/files');

  await page.click('#api-docs-search');
  await page.type('#api-docs-search', 'files');
  const filesShown = await endpointCount();
  assert.ok(filesShown > 0 && filesShown < totalOps, 'search narrows endpoints');
  const searchCount = await page.$eval('#api-docs-result-count', (el) => el.textContent.trim());
  assert.equal(searchCount, `显示 ${filesShown} / ${totalOps} 个操作`);
  await checkTagLayout();
  await page.click('[data-api-docs-clear-search]');
  assert.equal(await page.evaluate(() => document.activeElement.id), 'api-docs-search');
  assert.equal(await endpointCount(), totalOps);

  await page.click('[data-api-docs-tag="Files"]');
  const filesTagShown = await endpointCount();
  assert.ok(filesTagShown > 0 && filesTagShown < totalOps, 'tag filter narrows endpoints');
  assert.equal(
    await page.$eval('[data-api-docs-tag="Files"]', (el) => el.getAttribute('aria-pressed')),
    'true',
  );
  await page.click('[data-api-docs-tag="all"]');
  assert.equal(await endpointCount(), totalOps);

  await page.click('#api-docs-search');
  await page.type('#api-docs-search', 'zz-no-such-endpoint');
  await page.waitForSelector('[data-api-docs-empty]');
  assert.ok(
    (await page.$eval('[data-api-docs-empty]', (el) => el.innerText)).includes('没有匹配的端点'),
  );
  await page.click('[data-api-docs-reset]');
  assert.equal(await endpointCount(), totalOps);
  assert.equal(await page.$eval('#api-docs-search', (el) => el.value), '');

  await page.click('#api-docs-try-btn');
  await page.waitForSelector('[data-api-docs-try-status="success"]', { timeout: 9000 });
  const tryText = await page.$eval('[data-api-docs-try-status="success"]', (el) => el.innerText);
  assert.ok(tryText.includes('GET /api/v1/bootstrap 200 OK'));
  assert.ok(tryText.includes('"brand"'));
  assert.ok(!/"csrf_token":\s*"[0-9a-f]{16,}"/.test(tryText));

  await page.click('#api-docs-toggle-raw');
  await page.waitForSelector('#api-docs-raw-yaml');
  const rawText = await page.$eval('#api-docs-raw-yaml', (el) => el.textContent);
  assert.equal(rawText.trim(), yamlText.trim());
  const openApiSection = await page.$eval('#doc-openapi', (el) => el.innerText);
  assert.ok(openApiSection.includes('/api/v1/openapi.yaml'));
  assert.ok(openApiSection.includes(String(yamlLines)));
  await page.click('#api-docs-toggle-raw');
  assert.equal(await page.$('#api-docs-raw-yaml'), null);

  await page.click('[data-api-docs-aside] a[href="#doc-errors"]');
  await page.waitForFunction(
    () => {
      const overlay = document.querySelector('#docs-page-overlay');
      const target = document.querySelector('#doc-errors');
      if (!overlay || !target) return false;
      const rect = target.getBoundingClientRect();
      return overlay.scrollTop > 0 && rect.top < window.innerHeight && rect.bottom > 0;
    },
    { timeout: 4000 },
  );

  await page.click('#api-docs-header [data-set-locale="en-US"]');
  await page.waitForFunction(
    () =>
      document.documentElement.lang === 'en-US' &&
      document.querySelector('#docs-page-overlay h1')?.textContent?.includes('API Reference'),
    { timeout: 5000 },
  );
  const enText = await overlayText();
  const enCopy = await copyableText();
  assert.ok(!enCopy.includes('\u00b7'), 'no middle dot in English copy');
  assert.ok(
    !/[\u4e00-\u9fff]/.test(enCopy),
    'English view renders no Chinese copy, including contract summaries',
  );
  for (const label of [
    'Personal token scopes',
    'Copy-ready examples',
    'Unified error dictionary',
    'Pagination, concurrency, and idempotency',
    'View OpenAPI contract',
  ]) {
    assert.ok(enText.includes(label), `English view includes ${label}`);
  }
  assert.equal(
    await page.$eval('#api-docs-result-count', (el) => el.textContent.trim()),
    `${totalOps} operations`,
  );
  assert.ok(
    (await page.$eval('#api-docs-search', (el) => el.getAttribute('placeholder'))).includes(
      'Search',
    ),
  );
  const emptyEnSummaries = await page.$$eval(
    '[data-api-endpoint-summary]',
    (els) => els.filter((el) => !el.textContent.trim()).length,
  );
  assert.equal(emptyEnSummaries, 0);
  const enScopes = await page.$eval('[data-api-docs-scopes]', (el) => el.innerText);
  assert.ok(enScopes.includes('Folder listing'));
  assert.ok(enScopes.includes('Folder reading'));
  assert.ok(enScopes.includes('GET|HEAD /api/v1/files/{id}/download'));
  await page.$eval('#docs-page-overlay', (el) => el.scrollTo({ top: 0, behavior: 'instant' }));
  await delay(150);
  await shot('api-docs-en-desktop.png');
  await page.click('[data-copy-example="list"]');
  await page.waitForFunction(() =>
    document.querySelector('[data-copy-example="list"]')?.textContent?.includes('Copied'),
  );
  const copiedList = await waitClipboard((text) =>
    text.includes(`${vite}/api/v1/files?parent_id=<folder_id>&limit=50`),
  );
  assert.ok(copiedList.includes('<folder_id>'));

  await page.setViewport({ width: 390, height: 844, isMobile: true, hasTouch: true });
  await delay(400);
  await page.waitForSelector('#api-docs-header [data-set-locale="zh-CN"]');
  await page.click('#api-docs-header [data-set-locale="zh-CN"]');
  await page.waitForFunction(
    () =>
      document.documentElement.lang === 'zh-CN' &&
      document.querySelector('#docs-page-overlay h1')?.textContent?.includes('MeowPan API 文档'),
    { timeout: 5000 },
  );
  await page.$eval('#docs-page-overlay', (el) => el.scrollTo({ top: 0, behavior: 'instant' }));
  await delay(150);
  const measureMobile = () =>
    page.evaluate(() => {
      const overlay = document.querySelector('#docs-page-overlay');
      const aside = document.querySelector('[data-api-docs-aside]');
      const mobileNav = document.querySelector('[data-api-docs-mobile-nav]');
      const search = document.querySelector('#api-docs-search');
      const rect = search.getBoundingClientRect();
      return {
        overlayOverflow: overlay.scrollWidth - overlay.clientWidth,
        documentOverflow: document.documentElement.scrollWidth - window.innerWidth,
        bodyOverflow: document.body.scrollWidth - window.innerWidth,
        asideDisplay: getComputedStyle(aside).display,
        mobileNavDisplay: getComputedStyle(mobileNav).display,
        searchInside: rect.left >= 0 && rect.right <= window.innerWidth + 1 && rect.width > 200,
      };
    });
  const mobileZh = await measureMobile();
  await checkTagLayout();
  assert.equal(mobileZh.asideDisplay, 'none');
  assert.notEqual(mobileZh.mobileNavDisplay, 'none');
  assert.ok(mobileZh.searchInside, 'mobile search input fits the viewport');
  assert.ok(mobileZh.overlayOverflow <= 1, 'mobile overlay has no horizontal overflow');
  assert.ok(mobileZh.documentOverflow <= 1, 'mobile document has no horizontal overflow');
  assert.ok(mobileZh.bodyOverflow <= 1, 'mobile body has no horizontal overflow');
  await shot('api-docs-zh-mobile.png');

  await page.click('[data-api-docs-mobile-nav] a[href="#doc-auth"]');
  await page.waitForFunction(
    () => {
      const overlay = document.querySelector('#docs-page-overlay');
      const target = document.querySelector('#doc-auth');
      if (!overlay || !target) return false;
      const rect = target.getBoundingClientRect();
      return overlay.scrollTop > 0 && rect.top < window.innerHeight && rect.bottom > 0;
    },
    { timeout: 4000 },
  );
  await page.click('[data-api-docs-mobile-nav] a[href="#doc-overview"]');
  await delay(300);
  await page.click('#api-docs-search');
  await page.type('#api-docs-search', '回收站');
  const zhSearchShown = await endpointCount();
  assert.ok(zhSearchShown > 0 && zhSearchShown < totalOps, 'Chinese search filters endpoints');
  await page.click('[data-api-docs-clear-search]');

  await page.click('#api-docs-header [data-set-locale="en-US"]');
  await page.waitForFunction(
    () =>
      document.documentElement.lang === 'en-US' &&
      document.querySelector('#docs-page-overlay h1')?.textContent?.includes('API Reference'),
    { timeout: 5000 },
  );
  await page.$eval('#docs-page-overlay', (el) => el.scrollTo({ top: 0, behavior: 'instant' }));
  await delay(150);
  const mobileEn = await measureMobile();
  await checkTagLayout();
  assert.ok(mobileEn.searchInside, 'mobile English search input fits the viewport');
  assert.ok(mobileEn.overlayOverflow <= 1, 'mobile English overlay has no horizontal overflow');
  assert.ok(mobileEn.documentOverflow <= 1, 'mobile English document has no horizontal overflow');
  assert.ok(mobileEn.bodyOverflow <= 1, 'mobile English body has no horizontal overflow');
  assert.ok(!/[\u4e00-\u9fff]/.test(await copyableText()), 'mobile English view has no Chinese');
  await shot('api-docs-en-mobile.png');

  const scoped = await page.evaluate(async () => {
    const { api } = await import('/src/lib/api.ts');
    await api.auth.me();
    const stamp = Math.random().toString(36).slice(2);
    const folderA = await api.files.createFolder({
      parent_id: 'root',
      display_name: `docs-a-${stamp}`,
    });
    const folderB = await api.files.createFolder({
      parent_id: folderA.id,
      display_name: `docs-b-${stamp}`,
    });
    const folderC = await api.files.createFolder({
      parent_id: 'root',
      display_name: `docs-c-${stamp}`,
    });
    const markdown = await api.files.createMarkdown({
      parent_id: folderB.id,
      name: `note-${stamp}.md`,
      content: '# scoped docs',
    });
    const listToken = await api.auth.tokens.create({
      name: 'Folder list',
      scope: 'folder_list',
      folder_id: folderA.id,
    });
    const readToken = await api.auth.tokens.create({
      name: 'Folder read',
      scope: 'folder_read',
      folder_id: folderA.id,
    });
    const readAllToken = await api.auth.tokens.create({ name: 'Read all', scope: 'read' });
    const writeToken = await api.auth.tokens.create({ name: 'Write all', scope: 'write' });
    const createStatus = async (body) => {
      try {
        await api.auth.tokens.create(body);
        return 0;
      } catch (error) {
        return error?.status ?? -1;
      }
    };
    const invalid = {
      missingFolder: await createStatus({ name: 'x', scope: 'folder_list' }),
      rootFolder: await createStatus({
        name: 'x',
        scope: 'folder_list',
        folder_id: 'root',
      }),
      readWithFolder: await createStatus({
        name: 'x',
        scope: 'read',
        folder_id: folderA.id,
      }),
      writeWithFolder: await createStatus({
        name: 'x',
        scope: 'write',
        folder_id: folderA.id,
      }),
    };
    const bearer = async (path, token, method = 'GET', body) => {
      const headers = { Authorization: `Bearer ${token}` };
      if (body !== undefined) headers['Content-Type'] = 'application/json';
      const response = await fetch(path, {
        method,
        headers,
        credentials: 'omit',
        body: body === undefined ? undefined : JSON.stringify(body),
      });
      return { status: response.status, body: await response.text() };
    };
    const listA = await bearer(`/api/v1/files?parent_id=${folderA.id}&limit=10`, listToken.token);
    const listB = await bearer(`/api/v1/files?parent_id=${folderB.id}&limit=10`, listToken.token);
    const listRoot = await bearer('/api/v1/files?parent_id=root', listToken.token);
    const listC = await bearer(`/api/v1/files?parent_id=${folderC.id}`, listToken.token);
    const listScopeAll = await bearer(
      `/api/v1/files?parent_id=${folderA.id}&scope=all`,
      listToken.token,
    );
    const listDownload = await bearer(`/api/v1/files/${markdown.id}/download`, listToken.token);
    const listMe = await bearer('/api/v1/auth/me', listToken.token);
    const readList = await bearer(
      `/api/v1/files?parent_id=${folderB.id}&limit=10`,
      readToken.token,
    );
    const readDownload = await bearer(`/api/v1/files/${markdown.id}/download`, readToken.token);
    const readPreviewHead = await bearer(
      `/api/v1/files/${markdown.id}/preview`,
      readToken.token,
      'HEAD',
    );
    const readOther = await bearer(`/api/v1/files/${folderC.id}`, readToken.token);
    const readMe = await bearer('/api/v1/auth/me', readToken.token);
    const readPostFolder = await bearer('/api/v1/folders', readToken.token, 'POST', {
      parent_id: 'root',
      display_name: `docs-r-${stamp}`,
    });
    const allRead = await bearer('/api/v1/files?limit=1', readAllToken.token);
    const allReadWrite = await bearer('/api/v1/folders', readAllToken.token, 'POST', {
      parent_id: 'root',
      display_name: `docs-rw-${stamp}`,
    });
    const writeCreate = await bearer('/api/v1/folders', writeToken.token, 'POST', {
      parent_id: 'root',
      display_name: `docs-w-${stamp}`,
    });
    const tokens = await api.auth.tokens.list();
    return {
      invalid,
      listA: listA.status,
      listAHasChild: listA.status === 200 && listA.body.includes(folderB.id),
      listB: listB.status,
      listRoot: listRoot.status,
      listC: listC.status,
      listScopeAll: listScopeAll.status,
      listDownload: listDownload.status,
      listMe: listMe.status,
      readList: readList.status,
      readDownload: readDownload.status,
      readDownloadBody: readDownload.body,
      readPreviewHead: readPreviewHead.status,
      readOther: readOther.status,
      readMe: readMe.status,
      readPostFolder: readPostFolder.status,
      allRead: allRead.status,
      allReadWrite: allReadWrite.status,
      writeCreate: writeCreate.status,
      listMeta: tokens.find((item) => item.id === listToken.id),
      readMeta: tokens.find((item) => item.id === readToken.id),
      folderAId: folderA.id,
    };
  });

  assert.deepEqual(scoped.invalid, {
    missingFolder: 400,
    rootFolder: 400,
    readWithFolder: 400,
    writeWithFolder: 400,
  });
  assert.equal(scoped.listA, 200);
  assert.ok(scoped.listAHasChild, 'folder_list listing returns direct children');
  assert.equal(scoped.listB, 200);
  assert.equal(scoped.listRoot, 403);
  assert.equal(scoped.listC, 403);
  assert.equal(scoped.listScopeAll, 403);
  assert.equal(scoped.listDownload, 403);
  assert.equal(scoped.listMe, 403);
  assert.equal(scoped.readList, 200);
  assert.equal(scoped.readDownload, 200);
  assert.ok(scoped.readDownloadBody.includes('scoped docs'));
  assert.equal(scoped.readPreviewHead, 200);
  assert.equal(scoped.readOther, 403);
  assert.equal(scoped.readMe, 403);
  assert.equal(scoped.readPostFolder, 403);
  assert.equal(scoped.allRead, 200);
  assert.equal(scoped.allReadWrite, 403);
  assert.equal(scoped.writeCreate, 201);
  assert.equal(scoped.listMeta?.folder_id, scoped.folderAId);
  assert.ok(scoped.listMeta?.folder_name?.startsWith('docs-a-'));
  assert.equal(scoped.readMeta?.folder_id, scoped.folderAId);
  assert.ok(scoped.readMeta?.folder_name?.startsWith('docs-a-'));

  assert.deepEqual(errors, []);
  console.log(`docs-view passed: ${totalOps} operations, ${yamlLines} YAML lines`);
});
