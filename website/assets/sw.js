// TG团餐网 基础 Service Worker：缓存应用外壳，接口请求始终走网络。
const CACHE = 'pgf-shell-v38';
const ASSETS = [
  '/',
  '/assets/app.js',
  '/assets/app.css',
  '/assets/vendor/vue.global.prod.js',
  '/assets/icon.svg',
  '/assets/manifest.webmanifest',
];

self.addEventListener('install', (e) => {
  e.waitUntil(caches.open(CACHE).then((c) => c.addAll(ASSETS)).then(() => self.skipWaiting()));
});

self.addEventListener('activate', (e) => {
  e.waitUntil(
    caches.keys()
      .then((keys) => Promise.all(keys.filter((k) => k !== CACHE).map((k) => caches.delete(k))))
      .then(() => self.clients.claim())
  );
});

self.addEventListener('fetch', (e) => {
  const url = new URL(e.request.url);
  if (e.request.method !== 'GET' || url.pathname.startsWith('/api/')) return;
  e.respondWith(caches.match(e.request).then((r) => r || fetch(e.request)));
});
