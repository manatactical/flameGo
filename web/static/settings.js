// Settings page: each form sends JSON to the API; the server-rendered fields hold the current values.
const $ = (s, r = document) => r.querySelector(s)
const $$ = (s, r = document) => [...r.querySelectorAll(s)]
const esc = s => String(s ?? '').replace(/[&<>"']/g, c => `&#${c.charCodeAt(0)};`)
const root = document.documentElement, D = JSON.parse($('#sd').textContent), S = D.settings

const tw = $('.toast')
let tt
function toast(msg, err) {
  clearTimeout(tt)
  tw.className = 'toast' + (err ? ' err' : '')
  tw.textContent = msg
  void tw.offsetWidth
  tw.classList.add('show')
  tt = setTimeout(() => tw.classList.remove('show'), err ? 6000 : 2500)
}

async function api(method, url, body, type = 'application/json') {
  const r = await fetch(url, { method, credentials: 'same-origin', headers: body === undefined ? {} : { 'Content-Type': type },
    body: body === undefined ? undefined : typeof body === 'string' ? body : JSON.stringify(body) }).catch(() => { throw new Error('Network error') })
  const j = r.status === 204 ? null : await r.json().catch(() => null)
  if (!r.ok) {
    if (r.status === 401) setTimeout(() => location.assign('/'), 1500)
    throw new Error(r.status === 401 ? 'Session expired, redirecting…' : j?.error || r.statusText)
  }
  return j
}
const run = fn => async (...a) => { try { await fn(...a) } catch (e) { toast(e.message, 1) } }

// ---------- groups
const panels = $$('.pn'), links = $$('.stn a'), sel = $('.stsel')
function show(id) {
  if (!panels.some(p => p.id === id)) id = 'general'
  panels.forEach(p => { p.hidden = p.id !== id })
  links.forEach(a => a.toggleAttribute('aria-current', a.hash === '#' + id))
  sel.value = id
  history.replaceState(null, '', '#' + id)
}
links.forEach(a => { a.onclick = e => { e.preventDefault(); show(a.hash.slice(1)) } })
sel.onchange = () => show(sel.value)
addEventListener('hashchange', () => show(location.hash.slice(1)))
show(location.hash.slice(1))

// ---------- plain settings forms
const save = run(async () => { await api('PUT', '/api/settings', S); toast('Saved') })
const collect = f => {
  for (const el of f.elements) if (el.name) S[el.name] = el.type === 'checkbox' ? el.checked : ['lat', 'lon'].includes(el.name) ? +el.value : el.value
}
$$('form[data-s]').forEach(f => { f.onsubmit = e => { e.preventDefault(); collect(f); save() } })

// ---------- themes
const rgb = h => { h = h.slice(1); if (h.length === 3) h = [...h].map(c => c + c).join(''); const n = parseInt(h.slice(0, 6), 16); return [n >> 16 & 255, n >> 8 & 255, n & 255] }
const hex6 = h => '#' + rgb(h).map(v => v.toString(16).padStart(2, '0')).join('')
const lin = v => (v /= 255) <= .03928 ? v / 12.92 : ((v + .055) / 1.055) ** 2.4
const L = h => { const [r, g, b] = rgb(h); return .2126 * lin(r) + .7152 * lin(g) + .0722 * lin(b) }
const ratio = (a, b) => { const x = L(a), y = L(b); return (Math.max(x, y) + .05) / (Math.min(x, y) + .05) }
const isLight = bg => { const [r, g, b] = rgb(bg); return .299 * r + .587 * g + .114 * b > 140 }

const tf = $('#tf'), sws = $('#sws'), del = $('#del-theme')
let cur = S.theme
const themes = () => [...D.themes.builtin, ...D.themes.custom.map(t => ({ ...t, custom: 1 }))]
function paint(bg, fg, ac) {
  root.style.cssText = `--bg:${bg};--fg:${fg};--accent:${ac};color-scheme:${isLight(bg) ? 'light' : 'dark'}`
  $('meta[name=theme-color]').content = bg
  const r = ratio(bg, fg), c = $('#contrast')
  c.className = r < 4.5 ? 'warn' : ''
  c.textContent = r < 4.5 ? `Low contrast (${r.toFixed(1)}:1). Text may be hard to read, aim for 4.5:1 or more.` : `Contrast ${r.toFixed(1)}:1`
}
function drawThemes() {
  sws.innerHTML = themes().map(t => `<button type=button class=sw data-n="${esc(t.name)}" aria-pressed=${t.name === cur}
style="background:${esc(t.background)};color:${esc(t.primary)};--ac:${esc(t.accent)}"><i>Aa</i><span>${esc(t.name)}${t.custom ? ' (custom)' : ''}</span></button>`).join('')
}
function pick(t) {
  cur = t.name
  const c = tf.elements
  c.name.value = t.custom ? t.name : ''
  c.background.value = hex6(t.background)
  c.primary.value = hex6(t.primary)
  c.accent.value = hex6(t.accent)
  del.hidden = !t.custom
  paint(c.background.value, c.primary.value, c.accent.value)
  drawThemes()
}
sws.onclick = e => { const b = e.target.closest('[data-n]'); if (b) pick(themes().find(t => t.name === b.dataset.n)) }
tf.oninput = () => { const c = tf.elements; paint(c.background.value, c.primary.value, c.accent.value) }
$('#save-theme').onclick = () => { S.theme = cur; save() }
tf.onsubmit = run(async e => {
  e.preventDefault()
  const c = tf.elements, t = { name: c.name.value.trim(), background: c.background.value, primary: c.primary.value, accent: c.accent.value }
  const i = D.themes.custom.findIndex(x => x.name === t.name)
  if (i < 0) { await api('POST', '/api/themes', t); D.themes.custom.push(t) } else { await api('PUT', '/api/themes/' + encodeURIComponent(t.name), t); D.themes.custom[i] = t }
  cur = t.name
  del.hidden = false
  drawThemes()
  toast('Theme saved. Choose “Use this theme” to switch to it.')
})
del.onclick = run(async () => {
  const n = tf.elements.name.value
  if (!confirm(`Delete the theme “${n}”?`)) return
  await api('DELETE', '/api/themes/' + encodeURIComponent(n))
  D.themes.custom = D.themes.custom.filter(t => t.name !== n)
  if (S.theme === n) { S.theme = 'tron'; await api('PUT', '/api/settings', S) }
  pick(themes().find(t => t.name === S.theme) || D.themes.builtin[0])
  toast('Theme deleted')
})
$('#cf').onsubmit = run(async e => { e.preventDefault(); await api('PUT', '/api/css', $('#css').value, 'text/css'); toast('CSS saved') })
{
  const t = themes().find(t => t.name === cur) || themes().find(t => t.name === 'tron')
  cur = t.name
  const c = tf.elements
  c.background.value = hex6(t.background); c.primary.value = hex6(t.primary); c.accent.value = hex6(t.accent)
  c.name.value = t.custom ? t.name : ''
  del.hidden = !t.custom
  drawThemes()
  paint(c.background.value, c.primary.value, c.accent.value)
}

// ---------- weather
const wr = $('#w-res'), wf = $('#w-res').closest('section').querySelector('form')
const where = () => { $('#w-cur').textContent = S.weatherCity ? `${S.weatherCity} (${S.lat.toFixed(2)}, ${S.lon.toFixed(2)})` : 'not set' }
const setPlace = (city, lat, lon) => { wf.elements.weatherCity.value = city; wf.elements.lat.value = lat; wf.elements.lon.value = lon; collect(wf); where(); return save() }
const geocode = run(async () => {
  const v = $('#w-q').value.trim()
  if (!v) return
  const r = await api('GET', '/api/geocode?q=' + encodeURIComponent(v))
  wr.innerHTML = r.length ? r.map((p, i) => `<li><button type=button data-i="${i}">${esc([p.name, p.admin1, p.country].filter(Boolean).join(', '))}</button></li>`).join('') : '<li>No places found</li>'
  wr.onclick = e => { const b = e.target.closest('[data-i]'); if (b) { const p = r[b.dataset.i]; wr.innerHTML = ''; setPlace(p.name, p.lat, p.lon) } }
})
$('#w-go').onclick = geocode
$('#w-q').onkeydown = e => { if (e.key === 'Enter') { e.preventDefault(); geocode() } }
$('#w-clear').onclick = () => setPlace('', 0, 0)
where()

// ---------- search providers
const qf = $('#qf'), qs = $('#qs')
let qe = ''
const all = () => [...D.queries.builtin, ...D.queries.custom]
function drawQ() {
  for (const s of $$('[name=defaultSearch],[name=secondarySearch]')) {
    s.innerHTML = all().map(q => `<option value="${esc(q.prefix)}">${esc(q.name)} (/${esc(q.prefix)})</option>`).join('')
    s.value = S[s.name]
  }
  qs.innerHTML = D.queries.custom.map((q, i) => `<li><b>/${esc(q.prefix)}</b><span>${esc(q.name)} · ${esc(q.template)}</span>
<button type=button class=btn data-e="${i}" aria-label="Edit ${esc(q.name)}">Edit</button><button type=button class="btn danger" data-d="${i}" aria-label="Delete ${esc(q.name)}">Delete</button></li>`).join('')
}
const resetQ = () => { qe = ''; qf.reset(); $('#q-save').textContent = 'Add provider'; $('#q-cancel').hidden = true }
qs.onclick = run(async e => {
  const b = e.target.closest('button')
  if (!b) return
  if (b.dataset.e) {
    const q = D.queries.custom[b.dataset.e]
    qe = q.prefix
    qf.elements.name.value = q.name; qf.elements.prefix.value = q.prefix; qf.elements.template.value = q.template
    $('#q-save').textContent = 'Save provider'
    $('#q-cancel').hidden = false
    qf.elements.name.focus()
  } else if (confirm('Delete this provider?')) {
    const q = D.queries.custom[b.dataset.d]
    await api('DELETE', '/api/queries/' + encodeURIComponent(q.prefix))
    D.queries.custom.splice(b.dataset.d, 1)
    for (const k of ['defaultSearch', 'secondarySearch']) if (S[k] === q.prefix) S[k] = 'l'
    drawQ()
  }
})
$('#q-cancel').onclick = resetQ
qf.onsubmit = run(async e => {
  e.preventDefault()
  const c = qf.elements, q = { name: c.name.value.trim(), prefix: c.prefix.value.trim(), template: c.template.value.trim() }
  if (qe) { await api('PUT', '/api/queries/' + encodeURIComponent(qe), q); D.queries.custom[D.queries.custom.findIndex(x => x.prefix === qe)] = q } else { await api('POST', '/api/queries', q); D.queries.custom.push(q) }
  resetQ()
  drawQ()
  toast('Provider saved')
})
drawQ()

// ---------- data and session
$('#imp-go').onclick = run(async () => {
  const f = $('#imp').files[0]
  if (!f) throw new Error('Choose a flame.json file first')
  const raw = await f.text()
  JSON.parse(raw)
  if (!confirm('Replace ALL current data with this file? This cannot be undone.')) return
  await api('POST', '/api/import', raw)
  toast('Imported. Reloading…')
  setTimeout(() => location.reload(), 800)
})
$('#out').onclick = run(async () => { await api('POST', '/api/logout'); location.assign('/') })
