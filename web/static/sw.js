// Cache-first for versioned static files and icons; network-first for the page, falling back to the last copy.
const C = 'flame-v1'
addEventListener('install', () => skipWaiting())
addEventListener('activate', e => e.waitUntil(
  caches.keys().then(ks => Promise.all(ks.filter(k => k !== C).map(k => caches.delete(k)))).then(() => clients.claim())))
addEventListener('fetch', e => {
  const r = e.request, u = new URL(r.url), p = u.pathname
  if (r.method !== 'GET' || u.origin !== location.origin || p.startsWith('/api/')) return
  if ((p.startsWith('/static/') && u.searchParams.has('v')) || p.startsWith('/icons/') || p.startsWith('/uploads/')) {
    e.respondWith(caches.match(r).then(hit => hit || fetch(r).then(res => save(r, res))))
  } else if (p === '/' || p === '/flame.css') {
    e.respondWith(fetch(r).then(res => save(r, res)).catch(() => caches.match(r)))
  }
})
const save = (r, res) => {
  if (res.ok) { const copy = res.clone(); caches.open(C).then(c => c.put(r, copy)) }
  return res
}
