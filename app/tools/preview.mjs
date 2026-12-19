// Run in app/ with Vite on localhost:5183. --serve opens the same in-memory fixtures for manual use.
import assert from 'node:assert/strict';
import { once } from 'node:events';
import { createServer } from 'node:http';
import { readFile } from 'node:fs/promises';
import puppeteer from 'puppeteer-core';

const browser = await puppeteer.launch({
  executablePath:
    process.env.CHROME_PATH || 'C:/Program Files/Google/Chrome/Application/chrome.exe',
  args: ['--mute-audio', '--disable-gpu'],
  headless: true,
});
const page = await browser.newPage();
const features = { download_enabled: true, public_share_enabled: true };
const user = {
  id: 'test',
  name: '预览测试',
  role: 'user',
  email: 'preview@example.invalid',
  preferences: {},
};
const policy = {
  id: 'local',
  name: 'Local',
  label: 'Local',
  driver: 'local',
  enabled: true,
  is_default: true,
};
const files = [];
const bodies = new Map();
const now = '2026-12-20T08:00:00Z';
function item(id, name, type, mime, body, extra = {}) {
  files.push({
    id,
    display_name: name,
    file_type: type,
    mime_type: mime,
    size_bytes: String(body.length),
    kind: type === 'folder' ? 'folder' : 'file',
    parent_id: 'root',
    policy_id: 'local',
    version: 1,
    created_at: now,
    updated_at: now,
    tags: [],
    ...extra,
  });
  bodies.set(id, body);
}
const fail = new Set();
let conflict = false;
let write;
async function api(req, res, url) {
  res.setHeader('Content-Type', 'application/json');
  const send = (data, page) => res.end(JSON.stringify({ data, page }));
  const [, , , route, id, action] = url.pathname.split('/');
  if (route === 'bootstrap')
    return send({
      authenticated: true,
      user,
      features,
      policies: [policy],
      brand: 'MeowPan',
      oauth_providers: [],
    });
  if (route === 'auth' && id === 'me') return send({ user });
  if (route === 'workspace') return send({ shares: 0, trash: 0 });
  if (route === 'jobs') return send({ items: [], counts: {}, total: 0 });
  if (route === 'browse') {
    const category = url.searchParams.get('category');
    const list = files.filter(
      (f) =>
        !category ||
        { images: ['image'], media: ['video'], docs: ['doc', 'code', 'pdf'] }[category]?.includes(
          f.file_type,
        ),
    );
    return send(list, { total: list.length, offset: 0, parents: {}, child_counts: {}, tags: [] });
  }
  const node = files.find((f) => f.id === id);
  if (!node || route !== 'files') return send([]);
  if (!action) return send({ node, versions: [{ version_no: node.version }], activities: [] });
  if (action === 'version-policy') return send({ version: node.version });
  if (action === 'office')
    return send({
      enabled: true,
      can_view: true,
      can_write: false,
      host: 'office.example.invalid',
    });
  if (action === 'content' && req.method === 'PUT') {
    let body = '';
    for await (const chunk of req) body += chunk;
    write = { id, match: req.headers['if-match'], ...JSON.parse(body) };
    if (conflict || write.match !== String(node.version)) {
      res.statusCode = 412;
      return res.end(JSON.stringify({ error: { code: 'VERSION_CONFLICT' } }));
    }
    bodies.set(id, Buffer.from(write.content));
    node.size_bytes = String(bodies.get(id).length);
    node.version++;
    return send(node);
  }
  if (action !== 'thumbnail' && action !== 'preview') return send([]);
  if (action === 'preview' && fail.has(id) && !url.searchParams.has('retry')) {
    res.statusCode = 503;
    return res.end('{}');
  }
  const data = bodies.get(id);
  res.setHeader('Content-Type', id === 'readme' ? 'text/plain; charset=utf-8' : node.mime_type);
  res.setHeader('Content-Security-Policy', "sandbox; default-src 'none'");
  res.setHeader('X-Content-Type-Options', 'nosniff');
  res.setHeader('Accept-Ranges', 'bytes');
  const start = Number(req.headers.range?.match(/^bytes=(\d+)/)?.[1] ?? 0);
  if (req.headers.range) {
    res.statusCode = 206;
    res.setHeader('Content-Range', 'bytes ' + start + '-' + (data.length - 1) + '/' + data.length);
  }
  res.setHeader('Content-Length', data.length - start);
  res.end(data.subarray(start));
}

const server = createServer(async (req, res) => {
  const url = new URL(req.url, 'http://localhost');
  if (url.pathname.startsWith('/api/')) return api(req, res, url);
  const asset = await fetch('http://localhost:5183' + url.pathname + url.search);
  res.writeHead(asset.status, {
    'Content-Type': asset.headers.get('content-type') || 'text/plain',
  });
  res.end(Buffer.from(await asset.arrayBuffer()));
});
try {
  const icon = await readFile(new URL('../public/meowpan-512.png', import.meta.url));
  const wave = Buffer.alloc(44 + 8000 * 4, 128);
  wave.write('RIFF');
  wave.writeUInt32LE(wave.length - 8, 4);
  wave.write('WAVEfmt ', 8);
  wave.writeUInt32LE(16, 16);
  wave.writeUInt16LE(1, 20);
  wave.writeUInt16LE(1, 22);
  wave.writeUInt32LE(8000, 24);
  wave.writeUInt32LE(8000, 28);
  wave.writeUInt16LE(1, 32);
  wave.writeUInt16LE(8, 34);
  wave.write('data', 36);
  wave.writeUInt32LE(wave.length - 44, 40);
  await page.setContent('<h1>MeowPan</h1><p>Preview document</p>');
  const pdf = Buffer.from(await page.pdf());
  const [png, video] = await page.evaluate(async () => {
    const canvas = document.createElement('canvas');
    canvas.width = 1680;
    canvas.height = 840;
    const ctx = canvas.getContext('2d');
    const gradient = ctx.createLinearGradient(0, 0, 1680, 840);
    gradient.addColorStop(0, '#192c59');
    gradient.addColorStop(1, '#2eadd3');
    ctx.fillStyle = gradient;
    ctx.fillRect(0, 0, 1680, 840);
    ctx.font = 'bold 140px sans-serif';
    ctx.fillStyle = 'white';
    ctx.fillText('MeowPan', 144, 470);
    const movie = document.body.appendChild(document.createElement('canvas'));
    movie.width = 320;
    movie.height = 160;
    const stream = movie.captureStream(10);
    const recorder = new MediaRecorder(stream, { mimeType: 'video/webm;codecs=vp8' });
    const parts = [];
    recorder.ondataavailable = (e) => parts.push(e.data);
    recorder.start(200);
    for (let i = 0; i < 10; i++) {
      ctx.fillRect(150 + 60 * i, 540, 60, 6);
      movie.getContext('2d').drawImage(canvas, 0, 0, 320, 160);
      await new Promise((resolve) => setTimeout(resolve, 100));
    }
    const done = new Promise((resolve) => {
      recorder.onstop = resolve;
    });
    recorder.stop();
    await done;
    return [
      canvas.toDataURL().split(',')[1],
      [...new Uint8Array(await new Blob(parts).arrayBuffer())],
    ];
  });
  item('folder', '项目资料', 'folder', '', Buffer.alloc(0));
  item('cover', '封面设计.png', 'image', 'image/png', Buffer.from(png, 'base64'));
  item('zip', '素材.zip', 'archive', 'application/zip', Buffer.alloc(0));
  item('icon', '应用图标.png', 'image', 'image/png', icon);
  item('text', '项目说明.md', 'doc', 'text/plain', Buffer.from('项目说明\n'));
  item('audio', '录音.wav', 'video', 'audio/wav', wave, { media_kind: 'audio' });
  item('video', '演示.webm', 'video', 'video/webm', Buffer.from(video), { media_kind: 'video' });
  item('pdf', '演示文档.pdf', 'pdf', 'application/pdf', pdf);
  item('locked', '只读.txt', 'doc', 'text/plain', Buffer.from('Locked'), { locked: true });
  item('bin', '应用程序.bin', 'doc', 'application/octet-stream', Buffer.alloc(12));
  item('large', '存档日志.log', 'doc', 'text/plain', Buffer.alloc(2097153, 97));
  item('readme', 'README', 'doc', 'application/octet-stream', Buffer.from('Read only'));
  item(
    'office',
    '简报.docx',
    'doc',
    'application/vnd.openxmlformats-officedocument.wordprocessingml.document',
    Buffer.alloc(0),
  );
  server.listen(0, '127.0.0.1');
  await once(server, 'listening');
  const url = 'http://127.0.0.1:' + server.address().port;
  if (process.argv.includes('--serve')) {
    await browser.close();
    console.log(url);
    await once(process, 'SIGINT');
  } else await check(url);
} finally {
  if (browser.connected) await browser.close();
  server.close();
  server.closeAllConnections();
}

async function check(url) {
  const errors = [];
  page.on('pageerror', (e) => errors.push(e.message));
  page.setDefaultTimeout(8000);
  await page.setViewport({ width: 1360, height: 860 });
  const modal = '.mp-preview ';
  const card = (id) => '#main-content [data-file-id="' + id + '"]';
  const click = async (selector, options) => {
    await page.waitForSelector(selector, { visible: true });
    await page.click(selector, options);
  };
  const open = (id) => click(card(id), { clickCount: 2 });
  const btn = (s) => modal + '[aria-label="' + s + '"]';
  const current = async (name, pos) => {
    await page.waitForFunction(
      (s) => document.querySelector('#preview-title')?.textContent === s,
      {},
      name,
    );
    assert.equal(await page.$eval('.mp-preview-pager span', (e) => e.textContent), pos + ' / 8');
  };
  await page.goto(url, { waitUntil: 'networkidle2' });
  await open('cover');
  await current('封面设计.png', 1);
  await click(btn('放大'));
  assert(await page.$('.mp-preview-image[data-pan]'));
  await click(btn('顺时针旋转'));
  await click(btn('适应窗口'));
  assert(
    await page.$eval(
      '.mp-preview-image img',
      (e) => e.getBoundingClientRect().height > e.getBoundingClientRect().width,
    ),
  );
  await click(btn('复位'));
  assert.equal(await page.$('.mp-preview-image[data-pan]'), null);
  assert(await page.$eval(btn('上一个文件'), (b) => b.disabled));
  fail.add('icon');
  await page.keyboard.press('ArrowRight');
  await current('应用图标.png', 2);
  await click(modal + '[role=alert] + button');
  await page.waitForSelector(btn('放大'));
  assert.equal(
    await page.$eval('#modal-download-btn', (a) => a.getAttribute('href')),
    '/api/v1/files/icon/download',
  );
  await click(btn('下一个文件'));
  await current('项目说明.md', 3);
  await click('.mp-preview-tools button');
  await page.keyboard.type('draft');
  await page.keyboard.press('ArrowLeft');
  assert(
    await page.evaluate(
      () => !window.dispatchEvent(new Event('beforeunload', { cancelable: true })),
    ),
  );
  await page.mouse.click(3, 3);
  await page.keyboard.press('Escape');
  await page.waitForSelector('.mp-preview-editor .mp-danger');
  await click('.mp-preview-editor .mp-button');
  const draft = await page.$eval(modal + 'textarea', (el) => el.value);
  assert(draft.includes('draft'));
  conflict = true;
  await click('.mp-preview-editor .mp-button');
  await page.waitForSelector('.mp-preview-editor [role=alert]');
  assert.equal(await page.$eval(modal + 'textarea', (el) => el.value), draft);
  conflict = false;
  await click('.mp-preview-editor .mp-button');
  await page.waitForSelector(modal + 'pre');
  assert.deepEqual(write, { id: 'text', match: '1', content: draft });
  assert.equal(await page.$eval(modal + 'pre', (e) => e.textContent), draft);
  await page.keyboard.press('ArrowRight');
  await current('录音.wav', 4);
  fail.add('pdf');
  for (const tag of ['audio', 'video']) {
    const player = await page.waitForSelector(modal + tag);
    await player.evaluate(async (el) => {
      el.muted = true;
      try {
        await el.play();
      } catch (e) {
        throw Error(el.localName + ': ' + (el.error?.message || e.message));
      }
    });
    await player.focus();
    await page.keyboard.press('ArrowRight');
    assert(await player.evaluate((el) => el.isConnected));
    await click(btn('下一个文件'));
    assert(await player.evaluate((el) => el.paused));
  }
  await current('演示文档.pdf', 6);
  await click(modal + '[role=alert] + button');
  await page.waitForSelector(modal + 'iframe[src^="blob:"]');
  await click(btn('下一个文件'));
  await current('只读.txt', 7);
  await page.waitForSelector('.mp-preview-tools button[disabled]');
  await click(btn('下一个文件'));
  await current('存档日志.log', 8);
  await page.waitForSelector(modal + 'iframe[sandbox]');
  assert(await page.$eval(btn('下一个文件'), (b) => b.disabled));
  await click(btn('关闭'));
  await open('zip');
  await page.waitForSelector(modal + '.mp-archive-actions');
  assert.equal(await page.$('.mp-preview-pager'), null);
  await page.keyboard.press('Escape');
  await open('readme');
  await page.waitForSelector(modal + 'iframe[sandbox]');
  assert.equal(await page.$('.mp-preview-tools button'), null);
  await page.keyboard.press('Escape');
  await open('office');
  await click(modal + '.mp-tonal:is(button)');
  await page.waitForSelector('#modal-box .mp-end');
  assert.match(await page.$eval('#modal-box .mp-end', (e) => e.textContent), /^只读打开$/);
  await page.keyboard.press('Escape');
  await click('[data-category-nav=images]');
  await page.waitForFunction(
    () => document.querySelectorAll('#main-content [data-file-id]').length === 2,
  );
  await page.focus(card('cover'));
  await page.keyboard.press('Enter');
  await click(btn('下一个文件'));
  assert.equal(await page.$eval('.mp-preview-pager span', (e) => e.textContent), '2 / 2');
  await click(modal + '[data-action=share]');
  await page.waitForSelector('#share-use-pwd');
  assert.match(await page.$eval('#modal-box form', (e) => e.textContent), /应用图标.png/);
  await page.keyboard.press('Escape');
  features.download_enabled = features.public_share_enabled = false;
  user.preferences = { locale: 'en-US', theme: 'dark' };
  fail.clear();
  await page.setViewport({ width: 390, height: 844, isMobile: true, hasTouch: true });
  await page.reload({ waitUntil: 'networkidle2' });
  await page.waitForSelector(card('cover'));
  await page.tap(card('cover'));
  await page.waitForSelector(btn('Zoom in'));
  assert.equal(await page.$('#modal-download-btn, .mp-preview [data-action=share]'), null);
  const swipe = async () => {
    await page.touchscreen.touchStart(315, 350);
    for (const x of [290, 240, 180, 100]) await page.touchscreen.touchMove(x, 350);
    await page.touchscreen.touchEnd();
  };
  await page.tap(btn('Zoom in'));
  await swipe();
  await current('封面设计.png', 1);
  await page.tap(btn('Reset image'));
  await swipe();
  await current('应用图标.png', 2);
  assert(await page.$eval('.mp-preview', (el) => el.scrollWidth <= el.clientWidth));
  assert.deepEqual(errors, []);
  console.log(
    'Preview: navigation, image tools, retry, editing, media, PDF, lock, permissions and swipe passed.',
  );
}
