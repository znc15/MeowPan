// Run from app/ with Vite on localhost:5183.
import assert from 'node:assert/strict';
import { join } from 'node:path';
import { withTestDrive } from './drive-browser.mjs';

await withTestDrive(async ({ page, browser, db, errors }) => {
  await browser
    .defaultBrowserContext()
    .overridePermissions('http://localhost:5183', ['clipboard-read', 'clipboard-write']);

  const seeded = await page.evaluate(async () => {
    const { api } = await import('/src/lib/api.ts');
    await api.auth.register({
      email: 'inspector@example.test',
      name: '许知',
      password: crypto.randomUUID() + 'Aa7',
    });
    const folder = await api.files.createFolder({
      parent_id: 'root',
      display_name: '季度资料归档与跨区域交付清单',
    });
    const longName = '年度预算复核与跨区域交付材料汇总-' + 'A'.repeat(42) + '.md';
    const longFile = await api.files.createMarkdown({
      parent_id: 'root',
      name: longName.slice(0, -3),
      content: '# 预算\n' + '内容'.repeat(80),
    });
    const mime = 'application/vnd.openxmlformats-officedocument.wordprocessingml.document';
    const upload = (content, resolution) =>
      api.uploads.uploadFileResumable(new File([content], '交付说明.docx', { type: mime }), {
        parentId: 'root',
        resolution,
      });
    const first = await upload('v1-' + 'a'.repeat(160));
    const second = await upload('v2-' + 'b'.repeat(220), {
      conflict: 'replace',
      target_id: first.id,
      target_version: first.version,
    });
    const third = await upload('v3-' + 'c'.repeat(300), {
      conflict: 'replace',
      target_id: second.id,
      target_version: second.version,
    });
    const longTag = '跨部门协作-' + 'x'.repeat(24);
    return {
      folder: { id: folder.id, name: folder.display_name },
      longFile: { id: longFile.id, name: longFile.display_name },
      doc: { id: third.id, name: third.display_name },
      mime,
      longTag,
    };
  });

  const row = (id) => `[data-file-id="${id}"]`;
  const show = (selector) => page.waitForSelector(selector, { visible: true });
  const hide = (selector) => page.waitForSelector(selector, { hidden: true });
  const click = async (selector) => {
    await show(selector);
    await page.click(selector);
  };
  const clickReady = async (selector) => {
    await show(selector);
    await page.waitForFunction((sel) => !document.querySelector(sel)?.disabled, {}, selector);
    await page.click(selector);
  };
  const toast = (text) =>
    page.waitForFunction(
      (expected) =>
        [...document.querySelectorAll('#toast-container [role="status"]')].some((el) =>
          el.textContent.includes(expected),
        ),
      {},
      text,
    );
  const modalOpen = () => show('#modal-root:not(.hidden) #modal-box');
  const modalClosed = () =>
    page.waitForFunction(() => document.querySelector('#modal-root')?.classList.contains('hidden'));
  const closeModal = async () => {
    await click('#modal-box .mp-popup > header button');
    await modalClosed();
  };
  const fill = async (selector, value) => {
    await click(selector);
    await page.click(selector, { clickCount: 3 });
    await page.keyboard.press('Backspace');
    await page.type(selector, value);
  };
  const waitText = (selector, text) =>
    page.waitForFunction(
      (sel, expected) => {
        const el = document.querySelector(sel);
        return Boolean(el && (el.innerText || el.textContent || '').includes(expected));
      },
      {},
      selector,
      text,
    );
  const nodeRow = (id) => db.prepare('SELECT * FROM nodes WHERE id=?').get(id);
  const waitDb = async (check, label) => {
    for (let i = 0; i < 120; i += 1) {
      if (check()) return;
      await new Promise((resolve) => setTimeout(resolve, 50));
    }
    throw Error('DB wait timed out: ' + label);
  };
  const shot = async (name) => {
    if (!process.env.BROWSE_SHOTS) return;
    await page.evaluate(async () => {
      await document.fonts.ready;
      await Promise.all(
        document
          .getAnimations()
          .filter((a) => a.effect.getTiming().iterations !== Infinity)
          .map((a) => a.finished.catch(() => {})),
      );
    });
    await page.screenshot({ path: join(process.env.BROWSE_SHOTS, name + '.png') });
  };
  const checkOverflow = async (label, selector) => {
    const list = await page.evaluate((sel) => {
      const root = document.querySelector(sel);
      if (!root) return [['MISSING', sel, 0, 0]];
      return [root, ...root.querySelectorAll('*')].flatMap((el) => {
        if (!(el instanceof HTMLElement)) return [];
        if (['INPUT', 'TEXTAREA', 'OPTION', 'SELECT'].includes(el.tagName)) return [];
        const r = el.getBoundingClientRect();
        if (!r.width || !r.height) return [];
        const style = getComputedStyle(el);
        if (style.visibility === 'hidden' || style.display === 'none') return [];
        if (el.scrollWidth > el.clientWidth + 1)
          return [[el.tagName, String(el.className), el.clientWidth, el.scrollWidth]];
        return [];
      });
    }, selector);
    assert.deepEqual(list, [], `${label} horizontal overflow: ${JSON.stringify(list)}`);
  };
  const checkActions = async (label, selector) => {
    const info = await page.$$eval(selector + ' .mp-inspector-actions > *', (els) =>
      els
        .filter((el) => el.getBoundingClientRect().width > 0)
        .map((el) => {
          const r = el.getBoundingClientRect();
          return {
            text: el.textContent.trim(),
            left: r.left,
            right: r.right,
            top: r.top,
            bottom: r.bottom,
            scrollWidth: el.scrollWidth,
            clientWidth: el.clientWidth,
          };
        }),
    );
    const parent = await page.$eval(selector + ' .mp-inspector-actions', (el) => {
      const r = el.getBoundingClientRect();
      return { left: r.left, right: r.right, top: r.top, bottom: r.bottom };
    });
    assert(info.length >= 3, `${label} actions missing: ${info.length}`);
    for (const item of info) {
      assert(
        item.left >= parent.left - 1 && item.right <= parent.right + 1,
        `${label} action x: ${item.text}`,
      );
      assert(
        item.top >= parent.top - 1 && item.bottom <= parent.bottom + 1,
        `${label} action y: ${item.text}`,
      );
      assert(item.scrollWidth <= item.clientWidth + 1, `${label} action overflow: ${item.text}`);
      assert(item.text.length > 0, `${label} empty action label`);
    }
    for (let i = 0; i < info.length; i += 1)
      for (let j = i + 1; j < info.length; j += 1) {
        const a = info[i];
        const b = info[j];
        const overlapX = Math.min(a.right, b.right) - Math.max(a.left, b.left);
        const overlapY = Math.min(a.bottom, b.bottom) - Math.max(a.top, b.top);
        assert(
          !(overlapX > 0.5 && overlapY > 0.5),
          `${label} actions overlap: ${a.text} / ${b.text}`,
        );
      }
  };
  const checkTags = async (label, selector) => {
    const rects = await page.$$eval(
      selector + ' [data-inspector-section="tags"] .mp-inspector-tag',
      (els) =>
        els
          .filter((el) => el.getBoundingClientRect().width > 0)
          .map((el) => {
            const r = el.getBoundingClientRect();
            return {
              text: el.textContent.trim(),
              left: r.left,
              right: r.right,
              top: r.top,
              bottom: r.bottom,
            };
          }),
    );
    assert(rects.length >= 1, `${label} tags missing`);
    for (let i = 0; i < rects.length; i += 1)
      for (let j = i + 1; j < rects.length; j += 1) {
        const a = rects[i];
        const b = rects[j];
        const overlapX = Math.min(a.right, b.right) - Math.max(a.left, b.left);
        const overlapY = Math.min(a.bottom, b.bottom) - Math.max(a.top, b.top);
        assert(!(overlapX > 0.5 && overlapY > 0.5), `${label} tags overlap: ${a.text} / ${b.text}`);
        if (overlapX > 0.5)
          assert(overlapY <= -4, `${label} tags cramped vertically: ${a.text} / ${b.text}`);
        else if (overlapY > 0.5)
          assert(
            Math.min(Math.abs(a.left - b.right), Math.abs(b.left - a.right)) >= 4,
            `${label} tags cramped horizontally: ${a.text} / ${b.text}`,
          );
      }
  };
  const assertNoChinese = async (label, selector) => {
    const chunks = await page.$$eval(selector, (els) =>
      els.map((el) => el.innerText || el.textContent || ''),
    );
    const bad = chunks.join('\n').match(/[\u4e00-\u9fff]+/g);
    assert.equal(bad, null, `${label} has residual Chinese: ${bad && bad.join(',')}`);
  };
  const assertNoChineseAttrs = async (label, selector, attrs) => {
    const values = await page.$$eval(
      selector,
      (els, names) =>
        els.flatMap((el) =>
          names
            .map((name) => [name, el.getAttribute(name) || '', el.outerHTML.slice(0, 120)])
            .filter(([, value]) => /[\u4e00-\u9fff]/.test(value)),
        ),
      attrs,
    );
    assert.deepEqual(values, [], `${label} has residual Chinese attributes`);
  };
  const detailCopy = (root) =>
    [
      `${root} .mp-inspector-heading h2`,
      `${root} .mp-inspector-actions > *`,
      `${root} .mp-inspector-tabs button`,
      `${root} .mp-inspector-properties dt`,
      `${root} .mp-inspector-properties summary`,
      `${root} .mp-inspector-properties button`,
      `${root} [data-inspector-section="folder-visual"] > div:first-child`,
      `${root} [data-inspector-section="tags"] > div:first-child`,
      `${root} [data-toggle-tag]`,
      `${root} [data-inspector-section="tags"] button[type="submit"]`,
      `${root} [data-inspector-section="meta"] > div:first-child`,
      `${root} .mp-inspector-versions`,
    ].join(', ');
  const detailAttrs = (root) =>
    `${root} .mp-inspector button, ${root} .mp-inspector a, ${root} .mp-inspector input, ${root} .mp-inspector summary`;
  const retentionCopy =
    '#modal-box .mp-popup h2, #modal-box .mp-popup label, #modal-box .mp-popup button, #modal-box .mp-popup [role="alert"], #modal-box .mp-popup [role="status"]';
  const directLinkCopy =
    '#modal-box .mp-popup h2, #modal-box .mp-popup label, #modal-box .mp-popup button, #modal-box .mp-popup small, #modal-box .mp-popup .mp-empty';
  const overviewCopy =
    '#inspector [data-inspector-overview] > div:first-child > span, #inspector [data-inspector-overview] .md-text-variant';
  const openFile = async (id, name) => {
    await click(row(id));
    await page.waitForFunction(
      (expected) => document.querySelector('.mp-inspector-identity h3')?.textContent === expected,
      {},
      name,
    );
  };

  await page.reload({ waitUntil: 'networkidle2' });
  await show(row(seeded.longFile.id));

  // 1. Chinese desktop: long filename, summary, actions, empty states.
  await click(row(seeded.longFile.id));
  await show('#inspector .mp-inspector');
  await waitText('#inspector .mp-inspector-identity h3', seeded.longFile.name);
  await waitText('#inspector .mp-inspector-tabs', '属性');
  await waitText('#inspector .mp-inspector-tabs', '动态');
  await waitText('#inspector [data-inspector-section="meta"]', '暂无自定义属性');
  await checkOverflow('zh desktop long name', '#inspector .mp-inspector');
  await checkActions('zh desktop', '#inspector .mp-inspector');
  await checkTags('zh desktop', '#inspector .mp-inspector');
  await shot('inspector-zh-desktop-long-name');

  // Empty direct-link state on a file without links, pagination is hidden.
  await click('#inspector [data-action="direct-link"]');
  await modalOpen();
  await waitText('#modal-box .mp-popup', '获取直链');
  await waitText('#modal-box .mp-popup', '暂无直链');
  assert.equal(await page.$('#modal-box .mp-pagination'), null);
  await checkOverflow('zh empty direct links', '#modal-box .mp-popup');
  await closeModal();

  // Tags: preset translation uses canonical value; long custom tag wraps cleanly.
  await clickReady('#inspector [data-toggle-tag="置顶"]');
  await toast('已添加标签：置顶');
  assert(nodeRow(seeded.longFile.id).tags_json.includes('置顶'));
  await page.waitForFunction(
    () => document.querySelector('#inspector [data-toggle-tag="置顶"]')?.ariaPressed === 'true',
  );
  const tagInput = '#inspector [data-inspector-section="tags"] input[type="text"]';
  await page.type(tagInput, seeded.longTag);
  await clickReady('#inspector [data-inspector-section="tags"] button[type="submit"]');
  await toast('已添加标签：' + seeded.longTag);
  await waitText('#inspector [data-inspector-section="tags"]', seeded.longTag);
  await checkOverflow('zh long tag', '#inspector .mp-inspector');
  await checkTags('zh long tag', '#inspector .mp-inspector');
  await shot('inspector-zh-tags');

  // Custom properties: add, delete, and keep one for English verification.
  await click('#inspector [data-add-meta]');
  await modalOpen();
  await waitText('#modal-box', '添加自定义属性');
  await page.type('#meta-k-in', 'project');
  await page.type('#meta-v-in', 'Q4-Launch-总经理办公室与跨区域交付');
  await click('#modal-box button[type="submit"]');
  await toast('已添加属性 project: Q4-Launch-总经理办公室与跨区域交付');
  await modalClosed();
  await waitText(
    '#inspector [data-inspector-section="meta"]',
    'Q4-Launch-总经理办公室与跨区域交付',
  );
  assert(JSON.parse(nodeRow(seeded.longFile.id).custom_meta_json).project);
  await click('#inspector [data-add-meta]');
  await modalOpen();
  await page.type('#meta-k-in', 'owner');
  await page.type('#meta-v-in', 'Lin');
  await click('#modal-box button[type="submit"]');
  await toast('已添加属性 owner: Lin');
  await modalClosed();
  await clickReady('#inspector [data-del-meta-key="owner"]');
  await toast('已删除自定义属性');
  await page.waitForFunction(
    () => !document.querySelector('#inspector [data-del-meta-key="owner"]'),
  );
  assert.equal(JSON.parse(nodeRow(seeded.longFile.id).custom_meta_json).owner, undefined);
  await checkOverflow('zh custom meta', '#inspector .mp-inspector');
  await shot('inspector-zh-meta');

  // 2. Long MIME, SHA copy, versions, restore, retention.
  await openFile(seeded.doc.id, seeded.doc.name);
  await waitText('#inspector .mp-inspector-properties', seeded.mime);
  await click('#inspector .mp-inspector-hash details summary');
  await show('#inspector .mp-inspector-hash code');
  const sha = await page.$eval('#inspector .mp-inspector-hash code', (el) => el.textContent.trim());
  assert.match(sha, /^[0-9a-f]{64}$/);
  await click('#inspector [data-copy-hash]');
  await toast('已复制 SHA-256');
  assert.equal(await page.evaluate(() => navigator.clipboard.readText()), sha);
  await checkOverflow('zh long MIME', '#inspector .mp-inspector');
  await shot('inspector-zh-mime');

  await click('#inspector [data-insp-tab="versions"]');
  await show('#inspector .mp-inspector-version');
  assert.equal(await page.$$eval('#inspector .mp-inspector-version', (els) => els.length), 3);
  await waitText('#inspector .mp-inspector-versions', '历史版本');
  await waitText('#inspector .mp-inspector-versions', '当前版本');
  await checkOverflow('zh versions', '#inspector .mp-inspector');

  const versionBefore = nodeRow(seeded.doc.id).version;
  await click('#inspector [aria-label="恢复 v2"]');
  await modalOpen();
  await waitText('#modal-box .mp-popup', '恢复 v2');
  await waitText('#modal-box .mp-popup', '创建新版本');
  await checkOverflow('zh restore dialog', '#modal-box .mp-popup');
  await shot('inspector-zh-restore-confirm');
  await click('#modal-box .mp-popup .mp-danger');
  await toast('已恢复为 v');
  await modalClosed();
  await page.waitForFunction(
    () =>
      document.querySelector('#inspector .mp-inspector-version .font-mono')?.textContent !== 'v3',
  );
  assert(nodeRow(seeded.doc.id).version > versionBefore);

  await click('#inspector .mp-inspector-versions > div:first-child button');
  await modalOpen();
  await waitText('#modal-box .mp-popup', '历史版本保留设置');
  await fill('#modal-box input[type="number"]', '101');
  await waitText('#modal-box .mp-popup [role="alert"]', '请输入 0 到 100 之间的整数');
  assert.equal(await page.$eval('#modal-box button[type="submit"]', (el) => el.disabled), true);
  await fill('#modal-box input[type="number"]', '1');
  await waitText('#modal-box .mp-popup [role="status"]', '将永久删除');
  await waitText('#modal-box .mp-popup', '确认删除并保存');
  await checkOverflow('zh retention dialog', '#modal-box .mp-popup');
  await shot('inspector-zh-retention');
  await click('#modal-box button[type="submit"]');
  await toast('已更新保留设置');
  await modalClosed();
  await page.waitForFunction(
    () => document.querySelectorAll('#inspector .mp-inspector-version').length === 2,
  );
  assert.equal(nodeRow(seeded.doc.id).history_limit, 1);
  await waitText('#inspector .mp-inspector-versions', '保留 1 个');

  await click('#inspector [data-insp-tab="activity"]');
  await show('#inspector .mp-inspector-body .md-container');
  await waitText('#inspector .mp-inspector-body', '更新历史版本保留设置');
  await checkOverflow('zh activity', '#inspector .mp-inspector');

  // 3. Direct links: seeding, paging, create, expiry formatting and revoke.
  await click('#inspector [data-insp-tab="details"]');
  await page.evaluate(async (id) => {
    const { api } = await import('/src/lib/api.ts');
    await api.bootstrap();
    for (let i = 1; i <= 6; i += 1) {
      await api.files.directLinks.create(id, {
        max_downloads: i === 2 ? 1 : 0,
        expires_at: i === 3 ? new Date(Date.now() + 7 * 86400000).toISOString() : undefined,
      });
    }
  }, seeded.doc.id);
  const linksBefore = db
    .prepare('SELECT COUNT(*) AS n FROM direct_links WHERE node_id=? AND revoked_at IS NULL')
    .get(seeded.doc.id).n;
  await click('#inspector [data-action="direct-link"]');
  await modalOpen();
  await waitText('#modal-box .mp-popup', '获取直链');
  await show('#modal-box [data-direct-link-item]');
  assert.equal(await page.$$eval('#modal-box [data-direct-link-item]', (els) => els.length), 5);
  await show('#modal-box .mp-pagination [aria-label="下一页"]');
  await checkOverflow('zh direct links', '#modal-box .mp-popup');
  await click('#modal-box .mp-pagination [aria-label="下一页"]');
  await show('#modal-box .mp-pagination [aria-label="第 2 页"][aria-current="page"]');
  assert.equal(await page.$$eval('#modal-box [data-direct-link-item]', (els) => els.length), 1);
  await click('#modal-box .mp-pagination [aria-label="上一页"]');
  await show('#modal-box .mp-pagination [aria-label="第 1 页"][aria-current="page"]');
  await fill('#modal-box input[name="limit"]', '3');
  await click('#modal-box [data-direct-link-form] .mp-button');
  await toast('直链已创建');
  await show('#modal-box [data-direct-link-item]');
  await page.waitForFunction(
    () => document.querySelectorAll('#modal-box [data-direct-link-item]').length === 5,
  );
  assert.equal(
    db
      .prepare('SELECT COUNT(*) AS n FROM direct_links WHERE node_id=? AND revoked_at IS NULL')
      .get(seeded.doc.id).n,
    linksBefore + 1,
  );
  await waitText('#modal-box .mp-popup', '已下载');
  await click('#modal-box [data-revoke-direct-link]');
  await toast('直链已撤销');
  assert.equal(
    db
      .prepare('SELECT COUNT(*) AS n FROM direct_links WHERE node_id=? AND revoked_at IS NULL')
      .get(seeded.doc.id).n,
    linksBefore,
  );
  await shot('inspector-zh-direct-links');
  await closeModal();

  // 4. Folder visuals and overview (Chinese).
  await openFile(seeded.folder.id, seeded.folder.name);
  await waitText('#inspector [data-inspector-section="folder-visual"]', '目录配色与图标');
  await clickReady('#inspector [data-folder-color="blue"]');
  await waitDb(() => nodeRow(seeded.folder.id).folder_color === 'blue', 'folder color');
  await clickReady('#inspector [data-folder-emoji="📷"]');
  await waitDb(() => nodeRow(seeded.folder.id).folder_emoji === '📷', 'folder emoji');
  await waitText('#inspector .mp-inspector-actions', '打开目录');
  await waitText('#inspector .mp-inspector-actions', '打包下载');
  await waitText('#inspector .mp-inspector-actions', '分享');
  await checkOverflow('zh folder', '#inspector .mp-inspector');
  await checkActions('zh folder', '#inspector .mp-inspector');
  await clickReady('#inspector [data-action="star"]');
  await toast('已加星标');
  await clickReady('#inspector [data-action="star"]');
  await toast('已取消星标');
  await click('[data-nav="shares"]');
  await show('#inspector [data-inspector-overview]');
  await waitText('#inspector [data-inspector-overview]', '页面概览');
  await waitText('#inspector [data-inspector-overview]', '默认存储节点');
  await waitText('#inspector [data-inspector-overview]', '存储用量');
  await waitText('#inspector [data-inspector-overview]', '可用存储策略');
  await waitText('#inspector [data-inspector-overview]', '其中历史版本');
  await checkOverflow('zh overview', '#inspector [data-inspector-overview]');
  await shot('inspector-zh-overview');
  await click('[data-nav="files"]');
  await show(row(seeded.doc.id));

  // 5. English desktop.
  await page.evaluate(async () => {
    const { api } = await import('/src/lib/api.ts');
    await api.bootstrap();
    await api.auth.updateProfile({ preferences: { locale: 'en-US' } });
  });
  await page.reload({ waitUntil: 'networkidle2' });
  await page.waitForFunction(() => document.documentElement.lang === 'en-US');
  await show(row(seeded.doc.id));
  await click(row(seeded.doc.id));
  await show('#inspector .mp-inspector');
  await waitText('#inspector .mp-inspector-heading', 'File details');
  await waitText('#inspector .mp-inspector-identity', seeded.doc.name);
  await waitText('#inspector .mp-inspector-actions', 'Preview');
  await waitText('#inspector .mp-inspector-actions', 'Share');
  await waitText('#inspector .mp-inspector-actions', 'Direct link');
  await waitText('#inspector .mp-inspector-tabs', 'Properties');
  await waitText('#inspector .mp-inspector-tabs', 'Versions (2)');
  await waitText('#inspector .mp-inspector-tabs', 'Activity');
  await waitText('#inspector .mp-inspector-properties', 'Storage policy');
  await waitText('#inspector .mp-inspector-properties', 'MIME type');
  await waitText('#inspector .mp-inspector-properties', seeded.mime);
  await waitText('#inspector .mp-inspector-properties', 'Modified');
  await waitText('#inspector .mp-inspector-properties', 'Created');
  await assertNoChinese('en desktop detail', detailCopy('#inspector'));
  await assertNoChineseAttrs('en desktop detail attrs', detailAttrs('#inspector'), [
    'aria-label',
    'title',
    'placeholder',
  ]);
  await checkOverflow('en desktop doc', '#inspector .mp-inspector');
  await checkActions('en desktop', '#inspector .mp-inspector');
  await shot('inspector-en-desktop');

  // English tags: canonical tag remains pinned in storage and UI.
  await page.type('#inspector [data-inspector-section="tags"] input[type="text"]', 'Review');
  await clickReady('#inspector [data-inspector-section="tags"] button[type="submit"]');
  await toast('Tag added: Review');
  await waitText('#inspector [data-inspector-section="tags"]', 'Review');
  assert(nodeRow(seeded.doc.id).tags_json.includes('Review'));
  assert.equal(
    await page.$eval('#inspector [data-toggle-tag="置顶"]', (el) =>
      el.getAttribute('aria-pressed'),
    ),
    'false',
  );
  await clickReady('#inspector [data-toggle-tag="置顶"]');
  await toast('Tag added: Pinned');
  await page.waitForFunction(
    () => document.querySelector('#inspector [data-toggle-tag="置顶"]')?.ariaPressed === 'true',
  );
  assert(nodeRow(seeded.doc.id).tags_json.includes('置顶'));
  await clickReady('#inspector [aria-label="Remove tag Review"]');
  await toast('Tag removed: Review');
  await page.waitForFunction(
    () =>
      !document
        .querySelector('#inspector [data-inspector-section="tags"]')
        ?.textContent.includes('Review'),
  );
  await clickReady('#inspector [data-toggle-tag="置顶"]');
  await toast('Tag removed: Pinned');
  await page.waitForFunction(
    () => document.querySelector('#inspector [data-toggle-tag="置顶"]')?.ariaPressed === 'false',
  );
  await clickReady('#inspector [data-toggle-tag="置顶"]');
  await toast('Tag added: Pinned');
  await checkOverflow('en tags', '#inspector .mp-inspector');
  await checkTags('en tags', '#inspector .mp-inspector');
  await shot('inspector-en-tags');

  // English custom property dialog and delete toast.
  await click('#inspector [data-add-meta]');
  await modalOpen();
  await waitText('#modal-box', 'Add custom property');
  await page.waitForSelector('#meta-k-in', { visible: true });
  assert.equal(
    await page.$eval('#meta-k-in', (el) => el.getAttribute('placeholder')),
    'e.g. project / client',
  );
  assert.equal(
    await page.$eval('#meta-v-in', (el) => el.getAttribute('placeholder')),
    'e.g. Q4-Launch',
  );
  await assertNoChinese('en add meta dialog', '#modal-box');
  await page.type('#meta-k-in', 'team');
  await page.type('#meta-v-in', 'Platform');
  await click('#modal-box button[type="submit"]');
  await toast('Property added: team = Platform');
  await modalClosed();
  await waitText('#inspector [data-inspector-section="meta"]', 'team');
  await clickReady('#inspector [data-del-meta-key="team"]');
  await toast('Custom property deleted');
  await page.waitForFunction(
    () => !document.querySelector('#inspector [data-del-meta-key="team"]'),
  );
  await assertNoChinese(
    'en custom properties',
    '#inspector [data-inspector-section="meta"] > div:first-child',
  );
  await assertNoChineseAttrs(
    'en custom properties attrs',
    '#inspector [data-inspector-section="meta"] button',
    ['aria-label', 'title'],
  );

  // English versions, restore confirm, retention, activity.
  await click('#inspector [data-insp-tab="versions"]');
  await show('#inspector .mp-inspector-version');
  await waitText('#inspector .mp-inspector-versions', 'Stored versions:');
  await waitText('#inspector .mp-inspector-versions', 'Current');
  await waitText('#inspector .mp-inspector-versions', 'Keep 1');
  await assertNoChinese('en versions', '#inspector .mp-inspector-versions');
  await checkOverflow('en versions', '#inspector .mp-inspector');

  await click('#inspector [aria-label^="Restore v"]');
  await modalOpen();
  await waitText('#modal-box .mp-popup', 'Restore v');
  await waitText('#modal-box .mp-popup', 'will be created');
  await assertNoChinese(
    'en restore confirm',
    '#modal-box .mp-popup h2, #modal-box .mp-popup button',
  );
  await assertNoChineseAttrs('en restore confirm attrs', '#modal-box .mp-popup button', [
    'aria-label',
  ]);
  const restoreDetail = await page.$eval('#modal-box .mp-popup p', (el) => el.textContent || '');
  assert(restoreDetail.includes(seeded.doc.name));
  assert.equal(
    restoreDetail.replace(seeded.doc.name, '').match(/[\u4e00-\u9fff]+/g),
    null,
    'restore dialog body contains Chinese copy',
  );
  await checkOverflow('en restore confirm', '#modal-box .mp-popup');
  await click('#modal-box .mp-popup .mp-danger');
  await toast('Restored as v');
  await modalClosed();

  await click('#inspector .mp-inspector-versions > div:first-child button');
  await modalOpen();
  await waitText('#modal-box .mp-popup', 'Version retention');
  await waitText('#modal-box .mp-popup', 'Keep up to');
  await waitText('#modal-box .mp-popup', 'versions');
  await assertNoChinese('en retention', retentionCopy);
  await assertNoChineseAttrs('en retention attrs', '#modal-box .mp-popup input', [
    'aria-label',
    'placeholder',
  ]);
  await fill('#modal-box input[type="number"]', '101');
  await waitText('#modal-box .mp-popup [role="alert"]', 'Enter a whole number from 0 to 100.');
  await fill('#modal-box input[type="number"]', '0');
  await waitText('#modal-box .mp-popup', 'Only the current version will be kept.');
  await checkOverflow('en retention', '#modal-box .mp-popup');
  await shot('inspector-en-retention');
  await click('#modal-box button[type="submit"]');
  await toast('Retention settings updated');
  await modalClosed();
  await page.waitForFunction(
    () => document.querySelectorAll('#inspector .mp-inspector-version').length === 1,
  );
  assert.equal(nodeRow(seeded.doc.id).history_limit, 0);
  await waitText('#inspector .mp-inspector-versions', 'Current only');

  await click('#inspector [data-insp-tab="activity"]');
  await show('#inspector .mp-inspector-body .md-container');
  await waitText('#inspector .mp-inspector-body', 'Version retention updated');
  await assertNoChinese('en activity', '#inspector .mp-inspector-body .md-container');
  await checkOverflow('en activity', '#inspector .mp-inspector');

  // English direct links: localized expiry formatting and revoke.
  await click('#inspector [data-insp-tab="details"]');
  await click('#inspector [data-action="direct-link"]');
  await modalOpen();
  await waitText('#modal-box .mp-popup', 'Direct link');
  await show('#modal-box [data-direct-link-item]');
  await waitText('#modal-box .mp-popup', 'Downloads:');
  await waitText('#modal-box .mp-popup', 'Expires ');
  await waitText('#modal-box .mp-popup', 'No expiry');
  assert.equal(
    await page.$eval('#modal-box input[name="limit"]', (el) => el.getAttribute('placeholder')),
    'Unlimited',
  );
  assert(await page.$('#modal-box input[name="expires_at"]'));
  await waitText('#modal-box .mp-popup', 'Expires (optional)');
  await assertNoChinese('en direct links', directLinkCopy);
  await assertNoChineseAttrs(
    'en direct links attrs',
    '#modal-box .mp-popup input, #modal-box .mp-popup button',
    ['aria-label', 'placeholder'],
  );
  await checkOverflow('en direct links', '#modal-box .mp-popup');
  await click('#modal-box [data-revoke-direct-link]');
  await toast('Direct link revoked');
  await shot('inspector-en-direct-links');
  await closeModal();

  // English folder details and overview.
  await click(row(seeded.folder.id));
  await page.waitForFunction(
    (expected) => document.querySelector('.mp-inspector-identity h3')?.textContent === expected,
    {},
    seeded.folder.name,
  );
  await waitText('#inspector .mp-inspector-heading', 'Folder details');
  await waitText('#inspector [data-inspector-section="folder-visual"]', 'Folder color and icon');
  assert.equal(
    await page.$eval('#inspector [data-folder-color="blue"]', (el) =>
      el.getAttribute('aria-label'),
    ),
    'Folder color blue',
  );
  assert.equal(
    await page.$eval('#inspector [data-folder-emoji=""]', (el) => el.getAttribute('aria-label')),
    'Default folder icon',
  );
  await assertNoChinese('en folder', detailCopy('#inspector'));
  await assertNoChineseAttrs(
    'en folder attrs',
    '#inspector [data-inspector-section="folder-visual"] button, #inspector .mp-inspector-heading button, #inspector .mp-inspector-actions > *',
    ['aria-label', 'title'],
  );
  await checkOverflow('en folder', '#inspector .mp-inspector');
  await click('[data-nav="shares"]');
  await show('#inspector [data-inspector-overview]');
  await waitText('#inspector [data-inspector-overview]', 'Overview');
  await waitText('#inspector [data-inspector-overview]', 'Default storage');
  await waitText('#inspector [data-inspector-overview]', 'Storage usage');
  await waitText('#inspector [data-inspector-overview]', 'Available policies');
  await waitText('#inspector [data-inspector-overview]', 'History versions');
  await assertNoChinese('en overview', overviewCopy);
  await assertNoChineseAttrs('en overview attrs', '#inspector [data-inspector-overview] button', [
    'aria-label',
    'title',
  ]);
  await checkOverflow('en overview', '#inspector [data-inspector-overview]');
  await shot('inspector-en-overview');
  await click('[data-nav="files"]');
  await show(row(seeded.doc.id));

  // 6. Narrow screens (390 / 375 / 320) with drawer and dialogs.
  for (const width of [390, 375, 320]) {
    await page.setViewport({ width, height: 760 });
    await page.waitForFunction((w) => window.innerWidth === w, {}, width);
    await click(row(seeded.doc.id));
    const drawerSel = '.md-sheet.mp-inspector-drawer .mp-inspector';
    if (!(await page.$(drawerSel))) await page.keyboard.press('i');
    await show(drawerSel);
    await page.evaluate(() => {
      const el = document.querySelector('.md-sheet.mp-inspector-drawer');
      if (el) el.scrollTo(0, 0);
    });
    const rect = await page.$eval('.md-sheet.mp-inspector-drawer', (el) => {
      const r = el.getBoundingClientRect();
      return { left: r.left, right: r.right, vw: window.innerWidth };
    });
    assert(rect.left >= -1, `drawer left at ${width}: ${rect.left}`);
    assert(rect.right <= rect.vw + 1, `drawer right at ${width}: ${rect.right}`);
    await waitText(drawerSel + ' .mp-inspector-heading', 'File details');
    await waitText(drawerSel + ' .mp-inspector-identity', seeded.doc.name);
    await checkOverflow(`en drawer ${width}`, drawerSel);
    await checkActions(`en drawer ${width}`, drawerSel);
    await checkTags(`en drawer ${width}`, drawerSel);
    await assertNoChinese(`en drawer ${width}`, detailCopy('.md-sheet.mp-inspector-drawer'));
    await assertNoChineseAttrs(
      `en drawer ${width} attrs`,
      detailAttrs('.md-sheet.mp-inspector-drawer'),
      ['aria-label', 'title', 'placeholder'],
    );
    if (width === 320) await shot('inspector-en-mobile-320');
    if (width === 375) await shot('inspector-en-mobile-375');

    if (width === 320) {
      await click(drawerSel + ' [data-add-meta]');
      await modalOpen();
      await page.waitForSelector('#meta-k-in', { visible: true });
      await checkOverflow('en mobile add meta', '#modal-box');
      const modal = await page.$eval('#modal-box', (el) => {
        const r = el.getBoundingClientRect();
        return { left: r.left, right: r.right, vw: window.innerWidth };
      });
      assert(
        modal.left >= 0 && modal.right <= modal.vw + 1,
        `meta modal at 320: ${JSON.stringify(modal)}`,
      );
      await assertNoChinese('en mobile add meta', '#modal-box');
      await assertNoChineseAttrs('en mobile add meta attrs', '#modal-box input', ['placeholder']);
      await click('#modal-box [data-close-modal]');
      await modalClosed();

      await click(drawerSel + ' [data-action="direct-link"]');
      await modalOpen();
      await waitText('#modal-box .mp-popup', 'Direct link');
      await show('#modal-box [data-direct-link-item]');
      await checkOverflow('en mobile direct links', '#modal-box .mp-popup');
      const modal2 = await page.$eval('#modal-box', (el) => {
        const r = el.getBoundingClientRect();
        return { left: r.left, right: r.right, vw: window.innerWidth };
      });
      assert(
        modal2.left >= 0 && modal2.right <= modal2.vw + 1,
        `links modal at 320: ${JSON.stringify(modal2)}`,
      );
      await assertNoChinese('en mobile direct links', directLinkCopy);
      await assertNoChineseAttrs(
        'en mobile direct links attrs',
        '#modal-box .mp-popup input, #modal-box .mp-popup button',
        ['aria-label', 'placeholder'],
      );
      await shot('inspector-en-mobile-direct-links');
      await closeModal();

      await click(drawerSel + ' [data-insp-tab="versions"]');
      await show(drawerSel + ' .mp-inspector-version');
      await checkOverflow('en mobile versions', drawerSel);
      await assertNoChinese('en mobile versions', drawerSel + ' .mp-inspector-versions');
      await click(drawerSel + ' .mp-inspector-versions > div:first-child button');
      await modalOpen();
      await waitText('#modal-box .mp-popup', 'Version retention');
      await checkOverflow('en mobile retention', '#modal-box .mp-popup');
      const modal3 = await page.$eval('#modal-box', (el) => {
        const r = el.getBoundingClientRect();
        return { left: r.left, right: r.right, vw: window.innerWidth };
      });
      assert(
        modal3.left >= 0 && modal3.right <= modal3.vw + 1,
        `retention modal at 320: ${JSON.stringify(modal3)}`,
      );
      await assertNoChinese('en mobile retention', retentionCopy);
      await assertNoChineseAttrs('en mobile retention attrs', '#modal-box .mp-popup input', [
        'aria-label',
        'placeholder',
      ]);
      await shot('inspector-en-mobile-retention');
      await closeModal();
      await click(drawerSel + ' [data-insp-tab="details"]');
    }

    await click('.md-sheet.mp-inspector-drawer #close-inspector-inner');
    await hide('.md-sheet.mp-inspector-drawer');
  }

  assert.deepEqual(errors, []);
  console.log(
    'Inspector passed: bilingual details, tags, metadata, versions/restore/retention, direct links paging/revoke, folder visuals, overview, long text, mobile 390/375/320.',
  );
});
