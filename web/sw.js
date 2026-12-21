// Caches the app shell so the app opens fast and still opens when the mini
// cannot be reached. Bump CACHE_VERSION on every change to the web files,
// or the phone keeps the old shell.
//
// The scripts and the stylesheet are fetched with ?v=<CACHE_VERSION>, so a
// fresh app.js never runs against a stale api.js (review C9). Bump these
// together: CACHE_VERSION and SHELL here, the ?v= in index.html, and the
// ?v= on the import in app.js. A Go test checks that they match.
//
// Only GET requests for the shell are handled. /api/ and /audio/ are never
// touched (no respondWith), so they go straight to the network: the Cache
// API cannot store a POST, a turn can take 15 minutes, Safari's <audio>
// sends Range requests, and Phase 3's event stream lives under /api/.

const CACHE_VERSION = 'v6';
const CACHE = `shell-${CACHE_VERSION}`;
const SHELL = [
  '/',
  '/style.css?v=6',
  '/app.js?v=6',
  '/api.js?v=6',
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
  // The app's own page is one entry whatever its query (?timing=1, ?stream=0),
  // so opening it with a setting still gets the saved copy at once.
  const key = url.pathname === '/index.html' || url.pathname === '/' ? '/' : url.pathname + url.search;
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
  // A 5xx (Serve's 502 when voiceserver is down) counts as no network, and
  // so does a 403 (a login that is not allowed), so the saved app opens and
  // shows the reason (review C7).
  const fresh = network.then((res) => (res.status >= 500 || res.status === 403 ? cached : res), () => cached);
  return Promise.race([fresh, timer]);
}
