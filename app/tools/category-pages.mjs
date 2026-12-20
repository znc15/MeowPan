// From app/ with Vite running on localhost:5183. Uses isolated SQLite and a disposable account.
import assert from 'node:assert/strict';
import { mkdirSync } from 'node:fs';
import { join } from 'node:path';
import { crc32 } from 'node:zlib';
import { withTestDrive } from './drive-browser.mjs';

function makeZip(entries) {
  const chunks = [];
  const central = [];
  let offset = 0;
  for (const entry of entries) {
    const name = Buffer.from(entry.name, 'utf8');
    const body = entry.dir ? Buffer.alloc(0) : Buffer.from(entry.data ?? '');
    const crc = crc32(body);
    const local = Buffer.alloc(30);
    local.writeUInt32LE(0x04034b50, 0);
    local.writeUInt16LE(20, 4);
    local.writeUInt16LE(0, 6);
    local.writeUInt16LE(0, 8);
    local.writeUInt16LE(0, 10);
    local.writeUInt16LE(0x21, 12);
    local.writeUInt32LE(crc, 14);
    local.writeUInt32LE(body.length, 18);
    local.writeUInt32LE(body.length, 22);
    local.writeUInt16LE(name.length, 26);
    local.writeUInt16LE(0, 28);
    chunks.push(local, name, body);
    const item = Buffer.alloc(46);
    item.writeUInt32LE(0x02014b50, 0);
    item.writeUInt16LE((3 << 8) | 20, 4);
    item.writeUInt16LE(20, 6);
    item.writeUInt16LE(0, 8);
    item.writeUInt16LE(0, 10);
    item.writeUInt16LE(0, 12);
    item.writeUInt16LE(0x21, 14);
    item.writeUInt32LE(crc, 16);
    item.writeUInt32LE(body.length, 20);
    item.writeUInt32LE(body.length, 24);
    item.writeUInt16LE(name.length, 28);
    item.writeUInt16LE(0, 30);
    item.writeUInt16LE(0, 32);
    item.writeUInt16LE(0, 34);
    item.writeUInt16LE(0, 36);
    item.writeUInt32LE(entry.dir ? ((0o040755 << 16) | 0x10) >>> 0 : (0o100644 << 16) >>> 0, 38);
    item.writeUInt32LE(offset, 42);
    central.push(item, name);
    offset += local.length + name.length + body.length;
  }
  const directory = Buffer.concat(central);
  const end = Buffer.alloc(22);
  end.writeUInt32LE(0x06054b50, 0);
  end.writeUInt16LE(0, 4);
  end.writeUInt16LE(0, 6);
  end.writeUInt16LE(entries.length, 8);
  end.writeUInt16LE(entries.length, 10);
  end.writeUInt32LE(directory.length, 12);
  end.writeUInt32LE(offset, 16);
  end.writeUInt16LE(0, 20);
  return Buffer.concat([...chunks, directory, end]);
}

const bundleZip = makeZip([
  { name: 'note.txt', data: 'Archived note\n' },
  { name: 'folder/', dir: true },
  { name: 'folder/inner.txt', data: 'Nested note\n' },
]);
const guideEpub = makeZip([
  { name: 'mimetype', data: 'application/epub+zip' },
  {
    name: 'META-INF/container.xml',
    data: '<?xml version="1.0"?><container><rootfiles><rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/></rootfiles></container>',
  },
  {
    name: 'OEBPS/content.opf',
    data: `<?xml version="1.0" encoding="utf-8"?>
<package xmlns="http://www.idpf.org/2007/opf" version="3.0">
  <metadata xmlns:dc="http://purl.org/dc/elements/1.1/">
    <dc:title>Field Notes</dc:title>
    <dc:creator>Ada</dc:creator>
  </metadata>
  <manifest>
    <item id="c1" href="c1.xhtml" media-type="application/xhtml+xml"/>
    <item id="c2" href="c2.xhtml" media-type="application/xhtml+xml"/>
  </manifest>
  <spine>
    <itemref idref="c1"/>
    <itemref idref="c2"/>
  </spine>
</package>`,
  },
  {
    name: 'OEBPS/c1.xhtml',
    data: '<html xmlns="http://www.w3.org/1999/xhtml"><head><title>Start</title></head><body><p>First chapter text.</p></body></html>',
  },
  {
    name: 'OEBPS/c2.xhtml',
    data: '<html xmlns="http://www.w3.org/1999/xhtml"><head><title>Close</title></head><body><p>Second chapter text.</p></body></html>',
  },
]);

await withTestDrive(async ({ page, db, tmp, errors }) => {
  db.exec('PRAGMA busy_timeout=5000');
  const shots = process.env.BROWSE_SHOTS;
  if (shots) mkdirSync(shots, { recursive: true });
  await page.setViewport({ width: 1440, height: 900 });
  const fixture = {
    bundleZip: bundleZip.toString('base64'),
    guideEpub: guideEpub.toString('base64'),
    modelObj: Buffer.from('v 0 0 0\nv 2 0 0\nv 0 2 0\nv 2 2 0\nf 1 2 3\nf 2 4 3\n').toString(
      'base64',
    ),
    pdf: Buffer.from('%PDF-1.4\n1 0 obj\n<<>>\nendobj\ntrailer\n<<>>\n%%EOF\n').toString('base64'),
    json: Buffer.from('{"name":"meowpan","enabled":true}\n').toString('base64'),
    docx: Buffer.from('office placeholder').toString('base64'),
  };
  const ids = await page.evaluate(async (fixture) => {
    const { api } = await import('/src/lib/api.ts');
    await api.auth.register({
      email: 'category-tools@example.test',
      name: '分类工具测试',
      password: crypto.randomUUID() + 'Aa7',
    });
    const bytes = (raw) => Uint8Array.from(atob(raw), (c) => c.charCodeAt(0));
    const upload = (data, name, type) =>
      api.uploads
        .uploadFileResumable(new File([data], name, { type }), { parentId: 'root' })
        .then((node) => node.id);
    const png = async (color) => {
      const canvas = document.createElement('canvas');
      canvas.width = 320;
      canvas.height = 200;
      const ctx = canvas.getContext('2d');
      ctx.fillStyle = color;
      ctx.fillRect(0, 0, 320, 200);
      ctx.fillStyle = '#ffffff';
      ctx.font = 'bold 28px sans-serif';
      ctx.fillText('MeowPan', 20, 60);
      const blob = await new Promise((resolve) => canvas.toBlob(resolve, 'image/png'));
      return new Uint8Array(await blob.arrayBuffer());
    };
    const wave = (() => {
      const text = (value) => Uint8Array.from(value, (c) => c.charCodeAt(0));
      const data = new Uint8Array(44 + 8000);
      const view = new DataView(data.buffer);
      data.set(text('RIFF'), 0);
      view.setUint32(4, data.length - 8, true);
      data.set(text('WAVEfmt '), 8);
      view.setUint32(16, 16, true);
      view.setUint16(20, 1, true);
      view.setUint16(22, 1, true);
      view.setUint32(24, 8000, true);
      view.setUint32(28, 8000, true);
      view.setUint16(32, 1, true);
      view.setUint16(34, 8, true);
      data.set(text('data'), 36);
      view.setUint32(40, 8000, true);
      for (let i = 44; i < data.length; i++) data[i] = 128;
      return data;
    })();
    const mp4 = await (async () => {
      for (let attempt = 0; attempt < 4; attempt++) {
        const canvas = document.createElement('canvas');
        canvas.width = 320;
        canvas.height = 180;
        const ctx = canvas.getContext('2d');
        canvas.style.display = 'none';
        document.body.appendChild(canvas);
        const stream = canvas.captureStream(10);
        const track = stream.getVideoTracks()[0];
        const recorder = new MediaRecorder(stream, { mimeType: 'video/mp4' });
        const parts = [];
        recorder.ondataavailable = (event) => parts.push(event.data);
        recorder.start(100);
        await new Promise((resolve) => setTimeout(resolve, 400));
        for (let i = 0; i < 12; i++) {
          ctx.fillStyle = i % 2 ? '#1d4ed8' : '#0f766e';
          ctx.fillRect(0, 0, 320, 180);
          track.requestFrame?.();
          await new Promise((resolve) => setTimeout(resolve, 100));
        }
        await new Promise((resolve) => setTimeout(resolve, 300));
        recorder.stop();
        await new Promise((resolve) => setTimeout(resolve, 400));
        canvas.remove();
        for (const item of stream.getTracks()) item.stop();
        const blob = new Blob(parts, { type: 'video/mp4' });
        if (blob.size) return new Uint8Array(await blob.arrayBuffer());
      }
      throw Error('MP4 recording is empty');
    })();
    const sunset = await upload(await png('#1d4ed8'), 'sunset.png', 'image/png');
    const coast = await upload(await png('#0f766e'), 'coast.png', 'image/png');
    const plan = (
      await api.files.createMarkdown({ parent_id: 'root', name: 'plan', content: '# Plan\nBody' })
    ).id;
    const guide = await upload(bytes(fixture.guideEpub), 'guide.epub', 'application/octet-stream');
    const model = await upload(bytes(fixture.modelObj), 'model.obj', 'text/plain');
    const pdf = await upload(bytes(fixture.pdf), 'spec.pdf', 'application/pdf');
    const json = await upload(bytes(fixture.json), 'settings.json', 'application/json');
    const docx = await upload(
      bytes(fixture.docx),
      'brief.docx',
      'application/vnd.openxmlformats-officedocument.wordprocessingml.document',
    );
    const bundle = await upload(bytes(fixture.bundleZip), 'bundle.zip', 'application/zip');
    const audio = await upload(wave, 'clip.wav', 'audio/wav');
    const video = await upload(mp4, 'demo.mp4', 'video/mp4');
    const broken = await upload(new Uint8Array(16), 'broken.mp4', 'video/mp4');
    const review = (await api.files.createFolder({ parent_id: 'root', display_name: 'review' })).id;
    return {
      sunset,
      coast,
      plan,
      guide,
      model,
      pdf,
      json,
      docx,
      bundle,
      audio,
      video,
      broken,
      review,
    };
  }, fixture);

  const altDir = join(tmp, 'alt-store');
  mkdirSync(altDir, { recursive: true });
  const stamp = new Date().toISOString();
  db.prepare('UPDATE nodes SET updated_at=? WHERE id=?').run('2026-11-05T08:00:00Z', ids.coast);
  db.prepare(
    "UPDATE storage_policies SET name='Local NVMe SSD', label='Local NVMe SSD' WHERE id='pol-local'",
  ).run();
  db.prepare("UPDATE groups SET allow_policy_migration=1 WHERE id='grp-admin'").run();
  db.prepare(
    `INSERT INTO storage_policies
      (id,name,label,driver,region,endpoint,max_file_size_bytes,allowed_mime_types,capabilities_json,options_json,is_default,enabled,quota_total_bytes,created_at,updated_at)
      VALUES ('pol-alt','archive','归档存储','local','local',?,5368709120,'[]','{}','{}',0,1,107374182400,?,?)`,
  ).run(altDir, stamp, stamp);
  db.prepare("INSERT INTO group_policies(group_id,policy_id) VALUES('grp-admin','pol-alt')").run();

  const main = '#main-content';
  const card = (id) => `${main} [data-file-id="${id}"]`;
  const visible = (selector) => page.waitForSelector(selector, { visible: true });
  const hidden = (selector) => page.waitForSelector(selector, { hidden: true });
  const click = async (selector, options) => {
    try {
      await visible(selector);
      await page.click(selector, options);
    } catch (error) {
      throw Error('Could not click ' + selector, { cause: error });
    }
  };
  const selectCard = async (id) => {
    await visible(card(id));
    await page.evaluate((id) => {
      document.querySelector(`#main-content [data-file-id="${id}"]`)?.click();
    }, id);
  };
  const openInspector = async () => {
    if (
      (await page.evaluate(() =>
        document.querySelector('#inspector')?.getAttribute('aria-hidden'),
      )) === 'true'
    ) {
      await click('#toggle-inspector-btn');
      await page.waitForFunction(
        () => document.querySelector('#inspector')?.getAttribute('aria-hidden') === 'false',
      );
    }
  };
  const clickButton = async (scope, label) => {
    await page.waitForFunction(
      (scope, label) =>
        [...document.querySelectorAll(scope + ' button')].some(
          (button) => button.textContent?.trim().includes(label) && !button.disabled,
        ),
      {},
      scope,
      label,
    );
    await page.evaluate(
      (scope, label) =>
        [...document.querySelectorAll(scope + ' button')]
          .find((button) => button.textContent?.trim().includes(label) && !button.disabled)
          ?.click(),
      scope,
      label,
    );
  };
  const waitFor = async (check, message) => {
    for (let attempt = 0; attempt < 60; attempt++) {
      if (await check()) return;
      await new Promise((resolve) => setTimeout(resolve, 100));
    }
    assert.fail(message);
  };
  const setLocale = async (locale) => {
    if ((await page.evaluate(() => document.documentElement.lang)) === locale) return;
    await click(`[data-set-locale="${locale}"]`);
    await page.waitForFunction((locale) => document.documentElement.lang === locale, {}, locale);
  };
  const hasCjk = (selector) =>
    page.$eval(selector, (el) => /[\u3400-\u9fff]/.test(el.textContent || ''));
  const noOverflow = async (scope = main) => {
    const bad = await page.evaluate((scope) => {
      const root = document.querySelector(scope);
      const viewport = window.innerWidth;
      const issues = [];
      if (document.documentElement.scrollWidth > viewport + 1)
        issues.push(['document', document.documentElement.scrollWidth, viewport]);
      if (root && root.scrollWidth > root.clientWidth + 1)
        issues.push(['main', root.scrollWidth, root.clientWidth]);
      for (const card of document.querySelectorAll(scope + ' [data-file-id]')) {
        const box = card.getBoundingClientRect();
        if (box.width && box.right > viewport + 1)
          issues.push(['card', card.dataset.fileId, box.right]);
        for (const control of card.querySelectorAll('button, a')) {
          const rect = control.getBoundingClientRect();
          if (!rect.width) continue;
          if (rect.left < box.left - 1 || rect.right > box.right + 1)
            issues.push([
              control.textContent?.trim() || control.getAttribute('aria-label'),
              Math.round(rect.left),
              Math.round(rect.right),
              Math.round(box.right),
            ]);
        }
      }
      return issues;
    }, scope);
    assert.deepEqual(bad, []);
  };
  const injectFailure = (category) =>
    page.evaluate((category) => {
      if (!window.__origFetch) window.__origFetch = window.fetch;
      window.__failCategory = category;
      window.fetch = (input, init) => {
        const url = String(typeof input === 'string' ? input : input?.url || input);
        if (window.__failCategory && url.includes('category=' + window.__failCategory)) {
          return Promise.resolve(
            new Response(
              JSON.stringify({
                error: { code: 'INTERNAL_ERROR', message: '服务内部错误', retryable: true },
              }),
              { status: 500, headers: { 'Content-Type': 'application/json' } },
            ),
          );
        }
        return window.__origFetch(input, init);
      };
    }, category);
  const clearFailure = () => page.evaluate(() => (window.__failCategory = null));
  const shot = async (name) => {
    if (!shots) return;
    await page.evaluate(() =>
      Promise.all(
        document
          .getAnimations()
          .filter((animation) => animation.effect?.getTiming().iterations !== Infinity)
          .map((animation) => animation.finished.catch(() => {})),
      ),
    );
    await page.screenshot({ path: join(shots, name + '.png') });
  };

  await page.reload({ waitUntil: 'networkidle2' });
  await visible(card(ids.sunset));
  assert.equal(await page.evaluate(() => document.documentElement.lang), 'zh-CN');

  // Images error in Chinese, live switch to English, retry, month groups and mobile layout.
  await injectFailure('images');
  await click('[data-category-nav="images"]');
  await page.waitForFunction(() =>
    document
      .querySelector('#main-content [role="alert"]')
      ?.textContent?.includes('图片列表加载失败'),
  );
  await clickButton('#main-content', '重试');
  await page.waitForFunction(
    () =>
      document
        .querySelector('#main-content [role="alert"]')
        ?.textContent?.includes('图片列表加载失败') &&
      document.querySelector('#main-content [role="alert"] button'),
  );
  await setLocale('en-US');
  await page.waitForFunction(() =>
    document
      .querySelector('#main-content [role="alert"]')
      ?.textContent?.includes('Could not load images'),
  );
  const errorText = await page.$eval('#main-content [role="alert"]', (el) => el.textContent || '');
  assert(errorText.includes('Please try again later.'), errorText);
  assert(!/[\u3400-\u9fff]/.test(errorText), errorText);
  await clearFailure();
  await clickButton('#main-content', 'Retry');
  await visible(card(ids.sunset));
  await visible(card(ids.coast));
  const imagesText = await page.$eval(main, (el) => el.textContent || '');
  assert(imagesText.includes('December 2026') && imagesText.includes('November 2026'), imagesText);
  assert(imagesText.includes('1 image'), imagesText);
  assert(!/[\u3400-\u9fff]/.test(imagesText), imagesText);
  assert(await page.$(card(ids.sunset) + ' [data-action="download"]'));
  await shot('images-en');
  await page.setViewport({ width: 320, height: 720 });
  await noOverflow();
  await shot('images-en-320');
  await page.setViewport({ width: 1440, height: 900 });

  // Documents labels, error state, readers and editors.
  await click('[data-nav="files"]');
  await injectFailure('docs');
  await click('[data-category-nav="docs"]');
  await page.waitForFunction(() =>
    document
      .querySelector('#main-content [role="alert"]')
      ?.textContent?.includes('Could not load documents'),
  );
  await clearFailure();
  await clickButton('#main-content', 'Retry');
  await visible(card(ids.plan));
  await visible(card(ids.guide));
  await visible(card(ids.model));
  await visible(card(ids.pdf));
  await visible(card(ids.json));
  await visible(card(ids.docx));
  const docsText = await page.$eval(main, (el) => el.textContent || '');
  for (const label of [
    'PDF document',
    'Code / config',
    'Document',
    'Updated',
    'Share',
    'Download',
    'Open',
  ])
    assert(docsText.includes(label), `${label} missing: ${docsText}`);
  assert(!/[\u3400-\u9fff]/.test(docsText), docsText);
  assert(await page.$(card(ids.plan) + ' [data-action="share"]'));
  assert(await page.$(card(ids.plan) + ' a[href*="/download"]'));
  await setLocale('zh-CN');
  await page.waitForFunction(
    () =>
      document.querySelector('#main-content')?.textContent?.includes('打开阅读') &&
      document.querySelector('#main-content')?.textContent?.includes('更新于'),
  );
  const docsZh = await page.$eval(main, (el) => el.textContent || '');
  for (const label of ['PDF 文档', '代码 / 配置', '办公文档', '更新于', '分享', '下载', '打开阅读'])
    assert(docsZh.includes(label), `${label} missing: ${docsZh}`);
  await setLocale('en-US');
  await page.waitForFunction(() =>
    document.querySelector('#main-content')?.textContent?.includes('Open'),
  );
  await page.setViewport({ width: 320, height: 720 });
  await noOverflow();
  await shot('docs-en-320');
  await page.setViewport({ width: 1440, height: 900 });

  // Ebook, OBJ viewer, image editor and archive actions.
  await openInspector();
  await selectCard(ids.guide);
  await clickButton('#inspector', 'Read book');
  await visible('.mp-popup');
  await page.waitForFunction(() =>
    document.querySelector('.mp-popup h2')?.textContent?.includes('Field Notes'),
  );
  await page.waitForFunction(() =>
    document.querySelector('.mp-popup article')?.textContent?.includes('First chapter text.'),
  );
  await clickButton('.mp-popup', 'Next');
  await page.waitForFunction(() =>
    document.querySelector('.mp-popup article')?.textContent?.includes('Second chapter text.'),
  );
  assert(
    await page.evaluate(
      () =>
        [...document.querySelectorAll('.mp-popup button')].find(
          (button) => button.textContent?.trim() === 'Next',
        )?.disabled,
    ),
  );
  await shot('ebook-en');
  await click('.mp-popup header button');
  await hidden('.mp-popup');

  await selectCard(ids.model);
  await clickButton('#inspector', 'View 3D model');
  await visible('.mp-popup .mp-obj');
  await page.waitForFunction(() =>
    document.querySelector('.mp-popup')?.textContent?.includes('4 vertices'),
  );
  assert(
    await page.evaluate(
      () =>
        [...document.querySelectorAll('.mp-popup label')]
          .map((label) => label.textContent?.trim())
          .join(',') === 'Rotate,Pitch,Zoom',
    ),
  );
  await click('.mp-popup header button');
  await hidden('.mp-popup');

  await selectCard(ids.docx);
  await page.waitForFunction(() =>
    document.querySelector('#inspector')?.textContent?.includes('brief.docx'),
  );
  await new Promise((resolve) => setTimeout(resolve, 350));
  assert.equal(
    await page.evaluate(
      () =>
        [...document.querySelectorAll('#inspector button')].filter((button) =>
          button.textContent?.includes('Office Online'),
        ).length,
    ),
    0,
  );

  await click('[data-nav="files"]');
  await visible(card(ids.bundle));
  await selectCard(ids.bundle);
  await clickButton('#inspector', 'View contents');
  await visible('.mp-popup');
  await page.waitForFunction(() =>
    document.querySelector('.mp-popup h2')?.textContent?.includes('Archive contents'),
  );
  await page.waitForFunction(
    () =>
      document.querySelector('.mp-popup')?.textContent?.includes('note.txt') &&
      document.querySelector('.mp-popup')?.textContent?.includes('folder/inner.txt') &&
      document.querySelector('.mp-popup')?.textContent?.includes('Items: 3 / Extracted:'),
  );
  await clickButton('.mp-popup', 'Extract to…');
  await page.waitForFunction(() =>
    document.querySelector('.mp-popup h2')?.textContent?.includes('Extract archive'),
  );
  assert.equal(await page.$eval('.mp-popup input[name="name"]', (input) => input.value), 'bundle');
  await clickButton('.mp-popup', 'Cancel');
  await hidden('.mp-popup');

  await click('[data-category-nav="images"]');
  await visible(card(ids.sunset));
  await selectCard(ids.sunset);
  await clickButton('#inspector', 'Edit image');
  await visible('.mp-popup .mp-image-editor');
  await page.waitForFunction(() =>
    document.querySelector('.mp-popup h2')?.textContent?.includes('Edit image'),
  );
  await clickButton('.mp-popup', 'Rotate');
  await shot('image-editor-en');
  await clickButton('.mp-popup', 'Save as new version');
  await hidden('.mp-popup');
  await waitFor(
    () => db.prepare('SELECT version FROM nodes WHERE id=?').get(ids.sunset).version === 2,
    'image edit did not save a new version',
  );

  // Media error state, playback muted, localization and layout.
  await click('[data-nav="files"]');
  await injectFailure('media');
  await click('[data-category-nav="media"]');
  await page.waitForFunction(() =>
    document
      .querySelector('#main-content [role="alert"]')
      ?.textContent?.includes('Could not load media'),
  );
  await clearFailure();
  await clickButton('#main-content', 'Retry');
  await visible(card(ids.audio));
  await visible(card(ids.video));
  const mediaText = await page.$eval(main, (el) => el.textContent || '');
  for (const label of ['Audio', 'Video']) assert(mediaText.includes(label), mediaText);
  assert(!/[\u3400-\u9fff]/.test(mediaText), mediaText);
  assert(await page.$(card(ids.audio) + ' [data-action="share"]'));
  assert(await page.$(card(ids.audio) + ' [data-action="download"]'));
  const audioSelector = card(ids.audio) + ' audio';
  const videoSelector = card(ids.video) + ' video';
  await page.evaluate(async (selector) => {
    const media = document.querySelector(selector);
    media.muted = true;
    media.volume = 0;
    await media.play();
  }, audioSelector);
  await page.waitForFunction(
    (selector) => document.querySelector(selector).currentTime > 0,
    {},
    audioSelector,
  );
  await page.$eval(audioSelector, (media) => media.pause());
  await page.evaluate(async (selector) => {
    const media = document.querySelector(selector);
    media.muted = true;
    media.volume = 0;
    await media.play();
  }, videoSelector);
  await page.waitForFunction(
    (selector) => document.querySelector(selector).currentTime > 0,
    {},
    videoSelector,
  );
  await page.$eval(videoSelector, (media) => media.pause());

  await selectCard(ids.broken);
  await page.waitForFunction(
    () =>
      document.querySelector('#inspector')?.textContent?.includes('broken.mp4') &&
      document.querySelector('#inspector [role="alert"]'),
  );
  const inspectorError = await page.$eval(
    '#inspector [role="alert"]',
    (el) => el.textContent || '',
  );
  assert(/Retry/.test(inspectorError), inspectorError);
  assert(!/[\u3400-\u9fff]/.test(inspectorError), inspectorError);

  await setLocale('zh-CN');
  await page.waitForFunction(() => {
    const text = document.querySelector('#main-content')?.textContent || '';
    const label =
      document.querySelector('#main-content [data-action="preview"]')?.getAttribute('aria-label') ||
      '';
    return text.includes('音频') && text.includes('视频') && label.includes('播放预览');
  });
  const mediaZh = await page.$eval(main, (el) => el.textContent || '');
  assert(mediaZh.includes('音频') && mediaZh.includes('视频'), mediaZh);
  await setLocale('en-US');
  await page.waitForFunction(() =>
    document.querySelector('#main-content')?.textContent?.includes('Audio'),
  );
  await shot('media-en');
  await page.setViewport({ width: 320, height: 720 });
  await noOverflow();
  await shot('media-en-320');
  await page.setViewport({ width: 1440, height: 900 });

  // Storage policy actions: folder preference, migration preview and permission gating.
  await click('[data-nav="files"]');
  await openInspector();
  await visible(card(ids.review));
  await selectCard(ids.review);
  await visible('[data-policy-actions]');
  await page.waitForFunction(() =>
    document.querySelector('[data-policy-actions]')?.textContent?.includes('New file storage'),
  );
  await click('[data-policy-actions] [role="combobox"]');
  await page.waitForFunction(
    () => document.querySelectorAll('.mp-options [role="option"]').length > 0,
  );
  await page.evaluate(() =>
    [...document.querySelectorAll('.mp-options [role="option"]')]
      .find((option) => option.textContent?.includes('归档存储'))
      ?.click(),
  );
  await waitFor(
    () =>
      db.prepare('SELECT policy_id FROM folder_policies WHERE node_id=?').get(ids.review)
        ?.policy_id === 'pol-alt',
    'folder policy was not saved',
  );

  await selectCard(ids.plan);
  await page.waitForFunction(() =>
    document
      .querySelector('[data-policy-actions]')
      ?.textContent?.includes('Move file and version history'),
  );
  await click('[data-policy-actions] [role="combobox"]');
  await page.waitForFunction(
    () => document.querySelectorAll('.mp-options [role="option"]').length > 0,
  );
  await page.evaluate(() =>
    [...document.querySelectorAll('.mp-options [role="option"]')]
      .find((option) => option.textContent?.includes('归档存储'))
      ?.click(),
  );
  await page.click('[data-policy-actions] input[aria-label="Reason"]');
  await page.type('[data-policy-actions] input[aria-label="Reason"]', 'Storage review');
  await clickButton('[data-policy-actions]', 'Preview move');
  await page.waitForFunction(() => {
    const text = document.querySelector('[data-policy-actions]')?.textContent || '';
    return (
      text.includes('归档存储 / Awaiting confirmation') &&
      text.includes('Version 1') &&
      text.includes('Pending') &&
      text.includes('Confirm move')
    );
  });
  await shot('policy-actions-en');
  await clickButton('[data-policy-actions]', 'Close');
  await page.waitForFunction(() =>
    document.querySelector('[data-policy-actions] [role="combobox"]'),
  );
  await setLocale('zh-CN');
  await page.waitForFunction(() =>
    document.querySelector('[data-policy-actions]')?.textContent?.includes('迁移文件与历史版本'),
  );
  const policyZh = await page.$eval('[data-policy-actions]', (el) => ({
    text: el.textContent || '',
    label: el.querySelector('[role="combobox"]')?.getAttribute('aria-label') || '',
  }));
  assert(
    policyZh.label === '目标存储' && policyZh.text.includes('预览迁移'),
    JSON.stringify(policyZh),
  );
  await setLocale('en-US');
  await page.waitForFunction(() =>
    document
      .querySelector('[data-policy-actions]')
      ?.textContent?.includes('Move file and version history'),
  );

  db.prepare("UPDATE groups SET allow_policy_migration=0 WHERE id='grp-admin'").run();
  await page.reload({ waitUntil: 'networkidle2' });
  await setLocale('en-US');
  await visible(card(ids.plan));
  await selectCard(ids.plan);
  await page.waitForFunction(
    () =>
      document.querySelector('#inspector')?.textContent?.includes('plan.md') &&
      document.querySelector('#inspector .mp-inspector-body'),
  );
  await new Promise((resolve) => setTimeout(resolve, 250));
  assert.equal(await page.$('[data-policy-actions]'), null);
  await selectCard(ids.review);
  await visible('[data-policy-actions]');
  await setLocale('zh-CN');
  await page.waitForFunction(() =>
    document.querySelector('[data-policy-actions]')?.textContent?.includes('新文件存储位置'),
  );
  await setLocale('en-US');

  // Real feature and group permissions hide actions on all three category pages.
  db.prepare("UPDATE groups SET share_enabled=0 WHERE id='grp-admin'").run();
  db.prepare(
    `INSERT INTO system_settings(key,value_json,updated_at) VALUES('download_enabled','false','')
     ON CONFLICT(key) DO UPDATE SET value_json='false'`,
  ).run();
  await page.reload({ waitUntil: 'networkidle2' });
  await setLocale('en-US');
  await visible(card(ids.plan));
  await click('[data-category-nav="docs"]');
  await visible(card(ids.plan));
  assert.equal(await page.$(`${main} [data-action="share"]`), null);
  assert.equal(await page.$(`${main} [data-action="download"]`), null);
  assert.equal(await page.$(`${main} a[href*="/download"]`), null);
  assert(await page.$(card(ids.plan) + ' [data-action="preview"]'));

  await click('[data-category-nav="media"]');
  await visible(card(ids.audio));
  await visible(card(ids.video));
  assert.equal(await page.$(`${main} [data-action="share"]`), null);
  assert.equal(await page.$(`${main} [data-action="download"]`), null);
  assert(await page.$(card(ids.audio) + ' [data-action="preview"]'));
  assert(
    await page.$eval(card(ids.audio) + ' audio', (media) =>
      media.controlsList.contains('nodownload'),
    ),
  );
  assert(
    await page.$eval(card(ids.video) + ' video', (media) =>
      media.controlsList.contains('nodownload'),
    ),
  );
  await shot('media-no-download-en');

  await click('[data-category-nav="images"]');
  await visible(card(ids.sunset));
  assert.equal(await page.$(`${main} [data-action="download"]`), null);
  assert(await page.$(card(ids.sunset) + ' [data-action="preview"]'));
  assert(await page.$(card(ids.sunset) + ' [data-action="more"]'));

  await page.setViewport({ width: 320, height: 720 });
  await noOverflow();
  await page.setViewport({ width: 1440, height: 900 });

  assert.deepEqual(errors, []);
  console.log(
    'Category pages, FileApps, FileViewers and PolicyActions: bilingual, permissions, errors, media and narrow layouts passed.',
  );
});
