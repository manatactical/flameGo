// Spotlight-style search: any text filters apps and bookmarks as you type, Enter opens the top match or searches the web.
// "/prefix query" still forces a provider ("/l" is the explicit local filter).
const q = document.getElementById('q')
if (q) {
  const cfg = JSON.parse(document.getElementById('cfg').textContent), root = document.documentElement
  const stat = document.getElementById('sstat')
  const isUrl = /^(https?:\/\/(www\.)?)?[a-z0-9]+([-.][a-z0-9]+)*\.[a-z]{2,5}(:\d{1,5})?(\/.*)?$|^(https?:\/\/(www\.)?)?(\d{1,3}\.){3}\d{1,3}$/i
  const parse = v => {
    // Same prefix charset as store.prefixRe.
    const m = v.match(/^\/([A-Za-z0-9_/!.-]{1,16})[ ](.+)$/), prefix = m ? m[1] : cfg.d, raw = m ? m[2] : v
    return { m, prefix, tpl: cfg.p[prefix], raw, enc: encodeURIComponent(raw), url: isUrl.test(v) }
  }
  let top
  const status = () => {
    const el = top?.closest('li')
    stat.textContent = el ? `Enter opens ${el.querySelector('b,.bm>a>span').textContent}` : root.classList.contains('filtering') ? 'No matches, Enter searches the web' : ''
  }
  const filter = () => {
    const p = parse(q.value), s = (p.m ? p.prefix === 'l' ? p.raw : '' : q.value).trim().toLowerCase()
    root.classList.toggle('filtering', !!s)
    document.querySelectorAll('[data-kind=app],[data-kind=bookmark]').forEach(e => { e.hidden = !!s && !e.dataset.q.includes(s) })
    top?.closest('li').classList.remove('top')
    top = s ? document.querySelector('[data-kind=app]:not([hidden]):not([data-hidden]) a, details:not([data-hidden]) [data-kind=bookmark]:not([hidden]) a') : null
    top?.closest('li').classList.add('top')
    status()
  }
  const clear = () => { q.value = ''; filter() }
  // Providers are either a base URL the query is appended to, or a template with %s.
  const fill = (t, enc) => t.includes('%s') ? t.replace('%s', enc) : t + enc
  const go = u => cfg.t ? location.assign(u) : open(u, '_blank', 'noopener')
  const note = t => { stat.textContent = t; setTimeout(status, 2500) }

  q.form.onsubmit = e => {
    e.preventDefault()
    const v = q.value, p = parse(v)
    if (top) return top.click() // honours the link's own target, i.e. the same-tab settings
    if (!p.tpl) return note('Prefix not found')
    if (p.url) return go(/^\w+:\/\//.test(v) ? v : 'http://' + v)
    if (p.prefix !== 'l') return go(fill(p.tpl, p.enc))
    if (p.raw.trim() && cfg.p[cfg.s]) go(fill(cfg.p[cfg.s], p.enc))
  }
  q.addEventListener('input', filter)
  q.addEventListener('dblclick', clear)
  addEventListener('keydown', e => {
    if (e.key === 'Escape') clear()
    else if (e.key === '/' && !e.target.closest('input,textarea,select,[contenteditable]')) { e.preventDefault(); q.focus() }
  })
  if (!cfg.nf && matchMedia('(pointer:fine)').matches) q.focus() // no auto keyboard on phones
}
