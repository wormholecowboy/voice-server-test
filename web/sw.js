// Caches the app shell so the app opens fast and still opens when the mini
// cannot be reached. Bump CACHE_VERSION on every change to the web files,
// or the phone keeps the old shell.
//
// Only GET requests for the shell are handled. /api/ and /audio/ are never
// touched (no respondWith), so they go straight to the network: the Cache
// API cannot store a POST, a turn can take 15 minutes, Safari's <audio>
// sends Range requests, and Phase 3's event stream lives under /api/.

const CACHE_VERSION = 'v1';
const CACHE = `shell-${CACHE_VERSION}`;
const SHELL = [
  '/',
  '/style.css',
  '/app.js',
  '/api.js',
  '/manifest.webmanifest',
  '/icons/icon-180.png',
  '/icons/icon-192.png',
  '/icons/icon-512.png',
];
// How long to wait for the network before showing the saved shell (review
// P14): with Tailscale on and the mini asleep, a connect can hang.
const TIMEOUT_MS = 3000;

self.addEventListener('install', (event) => {
  event.waitUntil(
    caches.open(CACHE).then((c) => c.addAll(SHELL)).then(() => self.skipWaiting()),
  );
});

self.addEventListener('activate', (event) => {
  event.waitUntil(
    caches
      .keys()
      .then((keys) => Promise.all(keys.filter((k) => k !== CACHE).map((k) => caches.delete(k))))
      .then(() => self.clients.claim()),
  );
});

self.addEventListener('fetch', (event) => {
  const req = event.request;
  if (req.method !== 'GET') return;
  const url = new URL(req.url);
  if (url.origin !== self.location.origin) return;
  if (url.pathname.startsWith('/api/') || url.pathname.startsWith('/audio/') || url.pathname === '/healthz') return;
  event.respondWith(shell(event, req, url));
});

// shell is network first with a time limit: a fresh copy when the network
// answers within TIMEOUT_MS, else the saved copy while the network fetch
// carries on and refreshes the cache. With nothing saved yet (first
// launch), it waits for the network.
async function shell(event, req, url) {
  const cache = await caches.open(CACHE);
  const key = url.pathname === '/index.html' ? '/' : url.pathname;
  const network = fetch(req).then((res) => {
    if (res.ok) {
      const copy = res.clone();
      event.waitUntil(cache.put(key, copy));
    }
    return res;
  });
  event.waitUntil(network.catch(() => {}));
  const cached = await cache.match(key);
  if (!cached) return network;
  const timer = new Promise((resolve) => setTimeout(() => resolve(cached), TIMEOUT_MS));
  // A 5xx (Serve's 502 when voiceserver is down) counts as no network.
  const fresh = network.then((res) => (res.status >= 500 ? cached : res), () => cached);
  return Promise.race([fresh, timer]);
}
