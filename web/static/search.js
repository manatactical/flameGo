// Port of Flame 2's SearchBar + searchParser: "/prefix query" providers, local filter, Enter to open.
const q = document.getElementById('q')
if (q) {
  const cfg = JSON.parse(document.getElementById('cfg').textContent), root = document.documentElement
  const stat = document.getElementById('sstat')
  const isUrl = /^(https?:\/\/(www\.)?)?[a-z0-9]+([-.][a-z0-9]+)*\.[a-z]{2,5}(:\d{1,5})?(\/.*)?$|^(https?:\/\/(www\.)?)?(\d{1,3}\.){3}\d{1,3}$/i
  const parse = v => {
    const m = v.match(/^\/([a-z]+)[ ](.+)$/i), prefix = m ? m[1] : cfg.d, raw = m ? m[2] : v
    return { prefix, tpl: cfg.p[prefix], raw, enc: encodeURIComponent(raw), url: isUrl.test(v) }
  }
  const items = sel => document.querySelectorAll(`${sel}:not([hidden]):not([data-hidden]) a`)
  const filter = () => {
    const p = parse(q.value), s = p.prefix === 'l' ? p.raw.trim().toLowerCase() : ''
    root.classList.toggle('filtering', !!s)
    document.querySelectorAll('[data-kind=app],[data-kind=bookmark]').forEach(e => { e.hidden = !!s && !e.dataset.q.includes(s) })
  }
  const clear = () => { q.value = ''; filter() }
  // Providers are either a base URL the query is appended to, or a template with %s.
  const fill = (t, enc) => t.includes('%s') ? t.replace('%s', enc) : t + enc
  const go = u => cfg.t ? location.assign(u) : open(u, '_blank', 'noopener')
  const note = t => { stat.textContent = t; setTimeout(() => { stat.textContent = '' }, 2500) }

  q.form.onsubmit = e => {
    e.preventDefault()
    const v = q.value, p = parse(v)
    if (!p.tpl) return note('Prefix not found')
    if (p.url) return go(/^\w+:\/\//.test(v) ? v : 'http://' + v)
    if (p.prefix !== 'l') return go(fill(p.tpl, p.enc))
    if (!p.raw.trim()) return
    const hit = items('[data-kind=app]')[0] || items('[data-kind=bookmark]')[0]
    if (hit) go(hit.href)
    else if (cfg.p[cfg.s]) go(fill(cfg.p[cfg.s], p.enc))
  }
  q.addEventListener('input', filter)
  q.addEventListener('dblclick', clear)
  addEventListener('keydown', e => {
    if (e.key === 'Escape') clear()
    else if (e.key === '/' && !e.target.closest('input,textarea,select,[contenteditable]')) { e.preventDefault(); q.focus() }
  })
  if (!cfg.nf && matchMedia('(pointer:fine)').matches) q.focus() // no auto keyboard on phones
}
