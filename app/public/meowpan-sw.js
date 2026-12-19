const params = new URL(self.location.href).searchParams;
const js = params.get('js');
const css = params.get('css');
if (!/^\/assets\/index-[\w-]+\.js$/.test(js) || !/^\/assets\/index-[\w-]+\.css$/.test(css)) {
  throw new Error('Invalid MeowPan shell assets');
}
const cachePrefix = 'meowpan-shell:';
const cacheName = cachePrefix + js + ':' + css;

async function loadAsset(path, mime) {
  const response = await fetch(path, { credentials: 'omit', redirect: 'error', cache: 'no-store' });
  if (
    response.status !== 200 ||
    !mime.test(response.headers.get('Content-Type') || '') ||
    /private|no-store/i.test(response.headers.get('Cache-Control') || '')
  ) {
    throw new Error('Unavailable MeowPan shell asset');
  }
  return response;
}

async function install() {
  const [script, style] = await Promise.all([
    loadAsset(js, /^(?:text|application)\/javascript\b/i),
    loadAsset(css, /^text\/css\b/i),
  ]);
  const cache = await caches.open(cacheName);
  await Promise.all([cache.put(js, script), cache.put(css, style)]);
  await self.skipWaiting();
}

self.addEventListener('install', (event) => event.waitUntil(install()));
self.addEventListener('activate', (event) => {
  event.waitUntil(
    (async () => {
      const old = (await caches.keys()).filter(
        (name) => name.startsWith(cachePrefix) && name !== cacheName,
      );
      await Promise.all(old.map((name) => caches.delete(name)));
      await self.clients.claim();
    })(),
  );
});

// Build a clean document locally. No navigations or API responses enter Cache Storage.
function offlineDocument() {
  return new Response(
    `<!doctype html>
    <html lang="zh-CN" data-offline-shell>
      <head>
        <meta charset="utf-8">
        <meta name="viewport" content="width=device-width, initial-scale=1">
        <title>MeowPan</title>
        <link rel="stylesheet" href="${css}">
      </head>
      <body><div id="root"></div><script type="module" src="${js}"></script></body>
    </html>`,
    {
      headers: { 'Content-Type': 'text/html; charset=utf-8', 'Cache-Control': 'no-store' },
    },
  );
}

self.addEventListener('fetch', (event) => {
  const request = event.request;
  if (
    request.method !== 'GET' ||
    request.headers.has('Authorization') ||
    request.headers.has('Range')
  )
    return;
  const url = new URL(request.url);
  if (url.origin !== self.location.origin || url.search) return;
  if (request.mode === 'navigate' && (url.pathname === '/' || url.pathname === '/index.html')) {
    event.respondWith(fetch(request, { cache: 'no-store' }).catch(offlineDocument));
    return;
  }
  if (
    (request.destination === 'script' && url.pathname === js) ||
    (request.destination === 'style' && url.pathname === css)
  ) {
    event.respondWith(caches.match(request, { cacheName }).then((hit) => hit || fetch(request)));
  }
});
