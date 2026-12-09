// Edit mode, loaded on demand. Cards are always rendered by the server (GET /); this file only adds
// transient controls (.ex), forms, drag and drop, and talks to the JSON API.
const root = document.documentElement, fab = document.getElementById('edit')
const $ = (s, r = document) => r.querySelector(s)
const $$ = (s, r = document) => [...r.querySelectorAll(s)]
const esc = s => String(s ?? '').replace(/[&<>"']/g, c => `&#${c.charCodeAt(0)};`)
const h = s => { const t = document.createElement('template'); t.innerHTML = s; return t.content.firstElementChild }
const reduce = matchMedia('(prefers-reduced-motion: reduce)')
const ic = (d, x = '') => `<svg class=i viewBox="0 0 24 24" aria-hidden=true><path d="${d}"/>${x}</svg>`
const GRIP = 'M8 4h3v3H8zM13 4h3v3h-3zM8 10.5h3v3H8zM13 10.5h3v3h-3zM8 17h3v3H8zM13 17h3v3h-3z'
const PEN = 'M3 17.25V21h3.75L17.81 9.94l-3.75-3.75L3 17.25zM20.71 7.04a1 1 0 000-1.41l-2.34-2.34a1 1 0 00-1.41 0l-1.83 1.83 3.75 3.75 1.83-1.83z'
const EYE = 'M12 4.5C7 4.5 2.73 7.61 1 12c1.73 4.39 6 7.5 11 7.5s9.27-3.11 11-7.5c-1.73-4.39-6-7.5-11-7.5zM12 17a5 5 0 110-10 5 5 0 010 10zm0-8a3 3 0 100 6 3 3 0 000-6z'
const PLUS = 'M19 13h-6v6h-2v-6H5v-2h6V5h2v6h6v2z'
const CLOSE = 'M19 6.41L17.59 5 12 10.59 6.41 5 5 6.41 10.59 12 5 17.59 6.41 19 12 13.41 17.59 19 19 17.59 13.41 12z'
const eye = off => ic(EYE, off ? '<path d="M3 3l18 18" stroke="currentColor" stroke-width=2 fill=none />' : '')
const SEL = { app: '[data-kind=app][data-id]', category: '[data-kind=category]', bookmark: '[data-kind=bookmark]', section: 'main > [data-section]' }
const KIND = { header: 'Header', search: 'Search', apps: 'Apps', bookmarks: 'Bookmarks' }

let D, A, C, B // last /api/data and id indexes
let on = false, drag, pend, suppress = 0, trig = '', q = Promise.resolve()

const link = Object.assign(document.createElement('link'), { rel: 'stylesheet', href: fab.dataset.css || '/static/edit.css' })
document.head.append(link)
await new Promise(r => { link.onload = link.onerror = r })
sessionStorage.removeItem('flame-edit')

const api = async (method, url, body) => {
  const raw = body instanceof FormData
  const r = await fetch(url, { method, credentials: 'same-origin', headers: body === undefined || raw ? {} : { 'Content-Type': 'application/json' },
    body: body === undefined ? undefined : raw ? body : JSON.stringify(body) }).catch(() => { throw new Error('Network error') })
  const j = r.status === 204 ? null : await r.json().catch(() => null)
  if (!r.ok) throw Object.assign(new Error(r.status === 401 && url !== '/api/login' ? 'Session expired. Reload to log in again.' : j?.error || r.statusText || 'Request failed'), { status: r.status })
  return j
}

async function load() {
  D = await api('GET', '/api/data')
  A = new Map(D.apps.map(a => [a.id, a]))
  C = new Map(D.categories.map(c => [c.id, c]))
  B = new Map(D.categories.flatMap(c => c.bookmarks.map(b => [b.id, [b, c.id]])))
}

// Re-fetch the page and swap in the sections. Header and search keep their nodes: clock.js and search.js hold references to them.
async function refresh() {
  const [html] = await Promise.all([fetch('/', { credentials: 'same-origin' }).then(r => r.text()), load()])
  const doc = new DOMParser().parseFromString(html, 'text/html')
  const keep = new Map($$('main > [data-section]').filter(s => s.id === 'hd' || s.matches('.search')).map(s => [s.dataset.section, s]))
  const apply = () => {
    $('main').replaceChildren(...$$('main > *', doc).map(n => keep.get(n.dataset.section) || n))
    root.style.cssText = doc.documentElement.style.cssText
    decorate()
  }
  if (reduce.matches || !document.startViewTransition) apply()
  else await document.startViewTransition(apply).updateCallbackDone.catch(() => {})
}

// Toast with optional Undo, visible for ~6 s.
const tw = document.body.appendChild(h('<div class=toast role=status aria-live=polite></div>'))
let tt
function toast(msg, undo, err) {
  clearTimeout(tt)
  tw.className = 'toast' + (err ? ' err' : '')
  tw.replaceChildren(Object.assign(document.createElement('span'), { textContent: msg }))
  if (undo) {
    const b = Object.assign(document.createElement('button'), { type: 'button', textContent: 'Undo' })
    b.onclick = () => { tw.classList.remove('show'); undo().then(() => toast('Undone'), e => toast(e.message, 0, 1)) }
    tw.append(b)
  }
  void tw.offsetWidth
  tw.classList.add('show')
  tt = setTimeout(() => tw.classList.remove('show'), 6000)
}
const fail = e => toast(e.message, 0, 1)

// ---------- forms
const inp = (label, name, v = '', x = '') => `<label class=fl><span>${label}</span><input name=${name} value="${esc(v)}" ${x}></label>`
const chk = (label, name, on) => `<label class=ck><input type=checkbox name=${name}${on ? ' checked' : ''}><span>${label}</span></label>`
const strip = ({ id, bookmarks, ...v }) => v

function dialog({ title, body, ok = 'Save', save, remove, name }) {
  const fk = trig // Safari does not focus a clicked button, so the opener is remembered explicitly
  trig = ''
  const d = h(`<dialog class=dlg aria-labelledby=dt><form><header><h2 id=dt>${esc(title)}</h2><button type=button class=x data-x aria-label=Close>${ic(CLOSE)}</button></header>
<div class=bd>${body}</div><p class=err role=alert hidden></p>
<footer>${remove ? '<span class=nm><button type=button class="btn danger" data-del>Delete</button></span>' : ''}<span class=sp></span>
<span class=nm><button type=button class=btn data-x>Cancel</button><button class="btn pri">${ok}</button></span>
<span class=cf><span>Delete “${esc(name)}”?</span><button type=button class=btn data-no>Keep</button><button type=button class="btn danger" data-yes>Yes, delete</button></span></footer></form></dialog>`)
  const f = $('form', d), err = $('.err', d), foot = $('footer', d)
  d.fail = m => { err.textContent = m; err.hidden = false }
  const run = async fn => {
    err.hidden = true
    $$('footer button', d).forEach(b => b.disabled = true)
    try { await fn(); d.close() } catch (e) { d.fail(e.message) }
    $$('footer button', d).forEach(b => b.disabled = false)
  }
  let dn
  d.onpointerdown = e => { dn = e.target }
  f.onsubmit = e => { e.preventDefault(); run(() => save(new FormData(f))) }
  d.onclick = e => {
    const t = e.target
    if ((t === d && dn === d) || t.closest('[data-x]')) d.close()
    else if (t.closest('[data-del]')) { foot.dataset.c = 1; $('[data-yes]', d).focus() }
    else if (t.closest('[data-no]')) { delete foot.dataset.c; $('[data-del]', d).focus() }
    else if (t.closest('[data-yes]')) run(remove)
  }
  d.onclose = () => { d.remove(); ($(`[data-fk="${CSS.escape(fk || '')}"]`) || (on ? $('.pri', tb) : fab))?.focus() }
  document.body.append(d)
  d.showModal()
  if (matchMedia('(pointer:fine)').matches) $('input:not([type=checkbox]):not([type=hidden])', d)?.focus()
  return d
}

const iconField = v => `<div class="fl ic"><span>Icon</span><div class=ir><span class=pv aria-hidden=true></span>
<input name=icon value="${esc(v)}" aria-label=Icon placeholder="docker, di:plex, si:github or https://…" autocapitalize=off autocomplete=off spellcheck=false>
<button type=button class=btn data-up>Upload</button><input type=file hidden accept=".png,.jpg,.jpeg,.gif,.webp,.ico,.svg,image/*"></div>
<input type=search data-ps placeholder="Search Material Design icons…" aria-label="Search icons" autocomplete=off><div class=pg></div>
<small>A bare name is a Material Design icon. <code>di:name</code> is a dashboard icon, <code>si:name</code> a Simple Icon, or paste an image URL.</small></div>`

function wireIcon(d) {
  const i = $('[name=icon]', d), pv = $('.pv', d), pg = $('.pg', d), ps = $('[data-ps]', d), file = $('[type=file]', d)
  let n = 0, t
  const get = names => api('GET', '/api/icon-preview?' + names.map(x => 'i=' + encodeURIComponent(x)).join('&'))
  const prev = async () => {
    const v = i.value.trim()
    pv.innerHTML = v ? (await get([v]).catch(() => ({})))[v] || '' : ''
  }
  const wait = fn => () => { clearTimeout(t); t = setTimeout(fn, 250) }
  i.oninput = wait(prev)
  ps.oninput = wait(async () => {
    const my = ++n, v = ps.value.trim()
    if (!v) return void (pg.innerHTML = '')
    try {
      const names = await api('GET', '/api/icons?q=' + encodeURIComponent(v)), m = names.length ? await get(names) : {}
      if (my === n) pg.innerHTML = names.map(x => `<button type=button class=pi data-n="${esc(x)}" title="${esc(x)}" aria-label="${esc(x)}">${m[x] || ''}</button>`).join('') || '<small>No icons found</small>'
    } catch (e) { d.fail(e.message) }
  })
  pg.onclick = e => { const b = e.target.closest('[data-n]'); if (b) { i.value = b.dataset.n; prev() } }
  $('[data-up]', d).onclick = () => file.click()
  file.onchange = async () => {
    const fd = new FormData()
    fd.append('file', file.files[0])
    try { i.value = (await api('POST', '/api/uploads', fd)).icon; prev() } catch (e) { d.fail(e.message) }
    file.value = ''
  }
  prev()
}

const pub = (o, hid = true) => `<div class=cks>${chk('Public (shown to visitors who are not logged in)', 'public', o.public)}${hid ? chk('Hidden (only visible while editing)', 'hidden', o.hidden) : ''}</div>`
const text = (f, k) => f.get(k).trim()
const reorder = (url, ids) => api('PUT', url, { ids })
const swapId = (ids, a, b) => ids.map(i => i === a ? b : i)

function appForm(a) {
  const n = !a, o = a || { name: '', url: '', description: '', icon: '', public: true, hidden: false }
  const ids = D.apps.map(x => x.id)
  wireIcon(dialog({
    title: n ? 'Add app' : 'Edit app', name: o.name,
    body: inp('Name', 'name', o.name, 'required maxlength=100') + inp('URL', 'url', o.url, 'type=url required inputmode=url autocapitalize=off placeholder=https://') +
      inp('Description', 'description', o.description, 'maxlength=500') + iconField(o.icon) + pub(o),
    save: async f => {
      const v = { name: text(f, 'name'), url: text(f, 'url'), description: text(f, 'description'), icon: text(f, 'icon'), public: f.has('public'), hidden: f.has('hidden') }
      await (n ? api('POST', '/api/apps', v) : api('PUT', '/api/apps/' + o.id, v))
      await refresh()
    },
    remove: n ? null : async () => {
      await api('DELETE', '/api/apps/' + o.id)
      await refresh()
      toast(`Deleted “${o.name}”`, async () => {
        const r = await api('POST', '/api/apps', strip(o))
        await reorder('/api/apps/order', swapId(ids, o.id, r.id))
        await refresh()
      })
    },
  }))
}

function catForm(c) {
  const n = !c, o = c || { name: '', public: true, hidden: false }
  const ids = D.categories.map(x => x.id)
  dialog({
    title: n ? 'Add category' : 'Edit category', name: o.name,
    body: inp('Name', 'name', o.name, 'required maxlength=100') + pub(o),
    save: async f => {
      const v = { name: text(f, 'name'), public: f.has('public'), hidden: f.has('hidden') }
      await (n ? api('POST', '/api/categories', v) : api('PUT', '/api/categories/' + o.id, v))
      await refresh()
    },
    remove: n ? null : async () => {
      await api('DELETE', '/api/categories/' + o.id)
      await refresh()
      toast(`Deleted “${o.name}” and its ${o.bookmarks.length} bookmarks`, async () => {
        const r = await api('POST', '/api/categories', strip(o))
        for (const b of o.bookmarks) await api('POST', `/api/categories/${r.id}/bookmarks`, strip(b))
        await reorder('/api/categories/order', swapId(ids, o.id, r.id))
        await refresh()
      })
    },
  })
}

function bmForm(b, cid) {
  const n = !b, o = b || { name: '', url: '', icon: '', public: true }
  const ids = C.get(cid).bookmarks.map(x => x.id)
  const opts = D.categories.map(c => `<option value="${c.id}"${c.id === cid ? ' selected' : ''}>${esc(c.name)}</option>`).join('')
  wireIcon(dialog({
    title: n ? 'Add bookmark' : 'Edit bookmark', name: o.name,
    body: inp('Name', 'name', o.name, 'required maxlength=100') + inp('URL', 'url', o.url, 'type=url required inputmode=url autocapitalize=off placeholder=https://') +
      iconField(o.icon) + `<label class=fl><span>Category</span><select name=cat>${opts}</select></label>` + pub(o, false),
    save: async f => {
      const v = { name: text(f, 'name'), url: text(f, 'url'), icon: text(f, 'icon'), public: f.has('public') }, to = f.get('cat')
      if (n) await api('POST', `/api/categories/${to}/bookmarks`, v)
      else {
        await api('PUT', '/api/bookmarks/' + o.id, v)
        if (to !== cid) await reorder(`/api/categories/${to}/bookmarks/order`, [...C.get(to).bookmarks.map(x => x.id), o.id])
      }
      await refresh()
    },
    remove: n ? null : async () => {
      await api('DELETE', '/api/bookmarks/' + o.id)
      await refresh()
      toast(`Deleted “${o.name}”`, async () => {
        const r = await api('POST', `/api/categories/${cid}/bookmarks`, strip(o))
        await reorder(`/api/categories/${cid}/bookmarks/order`, swapId(ids, o.id, r.id))
        await refresh()
      })
    },
  }))
}

function login() {
  dialog({
    title: 'Log in to edit', ok: 'Log in',
    body: inp('Password', 'password', '', 'type=password required autocomplete=current-password') + chk('Keep me logged in for 30 days', 'remember'),
    save: async f => {
      await api('POST', '/api/login', { password: f.get('password'), remember: f.has('remember') })
      sessionStorage.setItem('flame-edit', '1')
      location.reload()
      await new Promise(() => {}) // keep the dialog until the reload happens
    },
  })
}

function editCard(card) {
  const id = card.dataset.id, k = card.dataset.kind
  trig = `${k}:${id}:e`
  if (k === 'app') appForm(A.get(id))
  else if (k === 'category') catForm(C.get(id))
  else bmForm(...B.get(id))
}

// ---------- controls
const grip = (fk, label) => `<button type=button class=eh data-fk="${fk}" aria-label="Move ${esc(label)}" aria-keyshortcuts="Alt+ArrowUp Alt+ArrowDown Alt+ArrowLeft Alt+ArrowRight" title="Drag to move, or press Alt and an arrow key">${ic(GRIP)}</button>`
const add = (act, label, x = '') => `<button type=button data-act=${act} ${x}>${ic(PLUS)}<span>${label}</span></button>`

function decorate() {
  $$('.ex').forEach(e => e.remove())
  $$('main > [data-section]').forEach(s => {
    const l = D.layout.find(x => x.id === s.dataset.section)
    if (!l) return
    const nm = KIND[l.kind], cols = $('.grid', s) && l.kind !== 'header'
    s.prepend(h(`<div class="ex sbar">${grip('sec:' + l.id, 'section ' + nm)}<b>${nm}</b>
<div class=seg role=group aria-label="Width of ${nm}">${['full', 'half', 'third'].map(v => `<button type=button data-span=${v} aria-pressed=${l.span === v}>${v[0].toUpperCase() + v.slice(1)}</button>`).join('')}</div>
${cols ? `<div class=stp role=group aria-label="Columns of ${nm}"><button type=button data-col=-1 aria-label="Fewer columns">−</button><output>${l.columns || 4}</output><button type=button data-col=1 aria-label="More columns">+</button></div>` : ''}</div>`))
  })
  $$('[data-kind][data-id]').forEach(c => {
    const k = c.dataset.kind, id = c.dataset.id, o = k === 'bookmark' ? B.get(id)?.[0] : (k === 'app' ? A : C).get(id)
    if (!o) return
    c.insertAdjacentHTML('beforeend', `${grip(`${k}:${id}:m`, o.name).replace('class=eh', 'class="ex eh"')}<span class="ex ea"><button type=button data-act=edit data-fk="${k}:${id}:e" aria-label="Edit ${esc(o.name)}" title=Edit>${ic(PEN)}</button>${k === 'bookmark' ? '' :
      `<button type=button data-act=vis data-fk="${k}:${id}:v" aria-label="${o.hidden ? 'Show' : 'Hide'} ${esc(o.name)}" title="${o.hidden ? 'Show' : 'Hide'}">${eye(o.hidden)}</button>`}</span>`)
  })
  $$('main a, main img').forEach(a => { a.draggable = false })
  $('.apps ul.grid')?.insertAdjacentHTML('beforeend', `<li class="ex card add">${add('app', 'Add app', 'data-fk=add:app')}</li>`)
  $$('details.cat').forEach(c => {
    c.open = true
    $('ul', c).insertAdjacentHTML('beforeend', `<li class="ex add">${add('bm', 'Add bookmark', `data-cat=${c.dataset.id} data-fk=add:bm:${c.dataset.id}`)}</li>`)
  })
  $('.bms .grid')?.insertAdjacentHTML('beforeend', `<div class="ex card add">${add('cat', 'Add category', 'data-fk=add:cat')}</div>`)
  $('[data-t=sort]', tb).hidden = !$('.apps')
}

let lq = Promise.resolve()
const saveLayout = () => { lq = lq.then(() => api('PUT', '/api/layout', D.layout)).catch(e => { fail(e); return refresh() }) }

async function vis(card, b) {
  const k = card.dataset.kind, o = (k === 'app' ? A : C).get(card.dataset.id), hid = !o.hidden
  const set = v => {
    o.hidden = v
    card.classList.toggle('hidden-item', v)
    card.toggleAttribute('data-hidden', v)
    b.innerHTML = eye(v)
    b.title = v ? 'Show' : 'Hide'
    b.setAttribute('aria-label', `${v ? 'Show' : 'Hide'} ${o.name}`)
  }
  set(hid)
  try { await api('PUT', (k === 'app' ? '/api/apps/' : '/api/categories/') + o.id, k === 'app' ? o : { name: o.name, public: o.public, hidden: hid }) } catch (e) { set(!hid); fail(e) }
}

document.addEventListener('click', e => {
  if (!on) return
  if (Date.now() - suppress < 400) { e.preventDefault(); return }
  const b = e.target.closest('.ex button')
  if (b) {
    e.preventDefault()
    trig = b.dataset.fk || ''
    const d = b.dataset, card = b.closest('[data-kind]'), sec = b.closest('[data-section]'), l = sec && D.layout.find(x => x.id === sec.dataset.section)
    if (d.act === 'edit') editCard(card)
    else if (d.act === 'vis') vis(card, b)
    else if (d.act === 'app') appForm()
    else if (d.act === 'cat') catForm()
    else if (d.act === 'bm') bmForm(null, d.cat)
    else if (d.span) {
      l.span = d.span
      sec.className = sec.className.replace(/span-\w+/, 'span-' + d.span)
      $$('[data-span]', sec).forEach(x => x.setAttribute('aria-pressed', x === b))
      saveLayout()
    } else if (d.col) {
      l.columns = Math.min(8, Math.max(2, (l.columns || 4) + +d.col))
      $('.grid', sec).style.setProperty('--cols', l.columns)
      $('output', sec).textContent = l.columns
      saveLayout()
    }
    return
  }
  const card = e.target.closest('[data-id]')
  if (card && e.target.closest('a, summary')) { e.preventDefault(); editCard(card) }
}, true)

// ---------- toolbar
const tb = h(`<div class=etb role=toolbar aria-label="Edit mode" hidden><button type=button class="btn pri" data-t=done>Done</button>
<button type=button class=btn data-t=sort>Sort A→Z</button><a class=btn href=/settings>Settings</a><button type=button class=btn data-t=out>Log out</button></div>`)
document.body.append(tb)
tb.onclick = async e => {
  const t = e.target.closest('[data-t]')?.dataset.t
  if (t === 'done') setEdit(false)
  else if (t === 'out') { await api('POST', '/api/logout').catch(() => {}); location.reload() }
  else if (t === 'sort') {
    const old = D.apps.map(a => a.id), ids = [...D.apps].sort((a, b) => a.name.localeCompare(b.name, undefined, { sensitivity: 'base' })).map(a => a.id)
    try {
      await reorder('/api/apps/order', ids)
      await refresh()
      toast('Apps sorted A→Z', async () => { await reorder('/api/apps/order', old); await refresh() })
    } catch (err) { fail(err) }
  }
}

async function setEdit(v) {
  if (v) try { await load() } catch (e) { return fail(e) }
  on = v
  root.classList.toggle('editing', v)
  tb.hidden = !v
  fab.hidden = v
  if (v) { decorate(); $('.pri', tb).focus({ preventScroll: true }) } else { $$('.ex').forEach(e => e.remove()); fab.focus() }
}

// ---------- drag and drop (Pointer Events)
const ids = (box, sel) => box ? $$(`:scope > ${sel}`, box).map(e => e.dataset.id) : []
const state = () => ({
  apps: ids($('.apps ul.grid'), SEL.app), cats: ids($('.bms .grid'), SEL.category),
  bms: Object.fromEntries($$('details.cat').map(c => [c.dataset.id, ids($('ul', c), SEL.bookmark)])),
  sec: $$(SEL.section).map(s => s.dataset.section),
})
const lay = sec => { const by = Object.fromEntries(D.layout.map(l => [l.id, l])), set = new Set(sec); let i = 0; return D.layout.map(l => set.has(l.id) ? by[sec[i++]] : l) }
const same = (a, b) => JSON.stringify(a) === JSON.stringify(b)

async function put(from, to) {
  if (!same(from.apps, to.apps)) await reorder('/api/apps/order', to.apps)
  if (!same(from.cats, to.cats)) await reorder('/api/categories/order', to.cats)
  for (const [id, l] of Object.entries(to.bms)) if (!same(from.bms[id], l)) await reorder(`/api/categories/${id}/bookmarks/order`, l)
  if (!same(from.sec, to.sec)) await api('PUT', '/api/layout', lay(to.sec))
}

const nameOf = el => el.dataset.kind === 'app' ? A.get(el.dataset.id)?.name : el.dataset.kind === 'category' ? C.get(el.dataset.id)?.name :
  el.dataset.kind === 'bookmark' ? B.get(el.dataset.id)?.[0].name : KIND[D.layout.find(l => l.id === el.dataset.section)?.kind]

function commit(el, before) {
  const after = state(), name = nameOf(el)
  if (same(before, after)) return
  q = q.then(async () => {
    try {
      await put(before, after)
      await load()
      toast(`Moved “${name}”`, async () => { await put(after, before); await refresh() })
    } catch (e) { fail(e); await refresh().catch(() => {}) }
  })
}

// FLIP: record positions, run the DOM change, then animate every sibling from its old spot.
function flip(sel, fn) {
  const els = $$(sel)
  els.forEach(e => e.getAnimations().forEach(a => a.cancel()))
  const r0 = new Map(els.map(e => [e, e.getBoundingClientRect()]))
  fn()
  if (reduce.matches) return
  for (const e of els) {
    const a = r0.get(e), b = e.getBoundingClientRect(), dx = a.left - b.left, dy = a.top - b.top
    if ((dx || dy) && e !== drag?.el) e.animate([{ transform: `translate(${dx}px,${dy}px)` }, { transform: 'none' }], { duration: 180, easing: 'cubic-bezier(.2,.8,.2,1)' })
  }
}

function lift(el, e) {
  clearTimeout(pend?.t)
  pend = null
  const r = el.getBoundingClientRect(), g = el.cloneNode(true)
  g.removeAttribute('data-id')
  g.removeAttribute('id')
  $$('[id]', g).forEach(n => n.removeAttribute('id'))
  g.className += ' ghost'
  g.style.width = r.width + 'px'
  g.style.height = r.height + 'px'
  document.body.append(g)
  drag = { el, g, before: state(), ox: e.clientX - r.left, oy: e.clientY - r.top, x: e.clientX, y: e.clientY }
  el.classList.add('lifted')
  root.classList.add('dragging')
  navigator.vibrate?.(10)
  frame()
}

function frame() {
  const d = drag
  if (!d) return
  d.g.style.transform = `translate(${d.x - d.ox}px,${d.y - d.oy}px) scale(1.03)`
  const E = 72, v = d.y < E ? d.y - E : d.y > innerHeight - E ? d.y - innerHeight + E : 0
  if (v) scrollBy(0, v / 3)
  place(d)
  d.raf = requestAnimationFrame(frame)
}

const inside = (r, x, y) => x >= r.left && x <= r.right && y >= r.top && y <= r.bottom
const appendTo = (box, el) => { const t = $(':scope > .add', box); t ? t.before(el) : box.append(el) }

function place({ el, x, y }) {
  const k = el.dataset.kind || 'section', sel = SEL[k]
  let box = el.parentElement, cat
  if (k === 'bookmark' && (cat = document.elementFromPoint(x, y)?.closest('details.cat'))) box = $('ul', cat)
  const items = $$(`:scope > ${sel.replace('main > ', '')}`, box).filter(i => i !== el)
  const over = items.find(i => inside(i.getBoundingClientRect(), x, y))
  if (over) {
    const r = over.getBoundingClientRect()
    const after = r.width > box.clientWidth * .8 ? y > r.top + r.height / 2 : y > r.top + r.height * .75 || (y > r.top + r.height * .25 && x > r.left + r.width / 2)
    if (after ? over.nextElementSibling !== el : over.previousElementSibling !== el) flip(sel, () => after ? over.after(el) : over.before(el))
  } else if (cat && (!items.length || y > items.at(-1).getBoundingClientRect().bottom) && box.lastElementChild !== el && $(':scope > .add', box)?.previousElementSibling !== el) {
    flip(sel, () => appendTo(box, el))
  }
}

function drop(cancel) {
  const d = drag
  if (!d) return
  drag = null
  cancelAnimationFrame(d.raf)
  root.classList.remove('dragging')
  suppress = Date.now()
  const r = d.el.getBoundingClientRect(), done = () => { d.g.remove(); d.el.classList.remove('lifted') }
  if (reduce.matches) done()
  else d.g.animate([{ transform: d.g.style.transform }, { transform: `translate(${r.left}px,${r.top}px)` }], { duration: 150, easing: 'ease-out' }).onfinish = done
  if (cancel) { done(); refresh().catch(fail) } else commit(d.el, d.before)
}

addEventListener('pointerdown', e => {
  if (!on || drag || e.button) return
  const t = e.target, hd = t.closest('.eh'), card = t.closest('[data-kind][data-id]')
  if (hd) {
    const el = hd.closest('[data-kind],[data-section]')
    pend = { el, x: e.clientX, y: e.clientY, handle: 1 }
    hd.setPointerCapture?.(e.pointerId)
    if (e.pointerType !== 'mouse') lift(el, e)
  } else if (card && e.pointerType !== 'mouse' && !t.closest('.ex, input, select, textarea')) {
    pend = { el: card, x: e.clientX, y: e.clientY, t: setTimeout(() => lift(card, { clientX: pend.x, clientY: pend.y }), 350) }
  }
})
addEventListener('pointermove', e => {
  if (drag) { drag.x = e.clientX; drag.y = e.clientY; return }
  if (!pend) return
  const m = Math.hypot(e.clientX - pend.x, e.clientY - pend.y)
  if (pend.handle) { if (m > 4) lift(pend.el, e) } else if (m > 8) { clearTimeout(pend.t); pend = null }
})
const up = e => { clearTimeout(pend?.t); pend = null; drop(e.type === 'pointercancel') }
addEventListener('pointerup', up)
addEventListener('pointercancel', up)
// Once a long-press has lifted a card the finger must not scroll the page.
addEventListener('touchmove', e => { if (drag && e.cancelable) e.preventDefault() }, { passive: false })
addEventListener('contextmenu', e => { if (on && matchMedia('(pointer:coarse)').matches && e.target.closest('[data-id]')) e.preventDefault() })
addEventListener('dragstart', e => { if (on) e.preventDefault() })

// Keyboard: Alt+arrows move the focused card (or section handle).
const cols = box => getComputedStyle(box).gridTemplateColumns.split(' ').length
addEventListener('keydown', e => {
  if (!on) return
  if (e.key === 'Escape' && drag) return drop(true)
  if (!e.altKey || !e.key.startsWith('Arrow') || e.target.closest('input,select,textarea')) return
  const el = e.target.closest('[data-kind],[data-section]')
  if (!el) return
  e.preventDefault()
  const k = el.dataset.kind || 'section', box = el.parentElement, sel = SEL[k], dir = { ArrowUp: -1, ArrowLeft: -1, ArrowDown: 1, ArrowRight: 1 }[e.key]
  const vert = e.key === 'ArrowUp' || e.key === 'ArrowDown', before = state(), focus = document.activeElement
  const sibs = $$(`:scope > ${sel.replace('main > ', '')}`, box), i = sibs.indexOf(el)
  let moved = true
  flip(sel, () => {
    if (k === 'bookmark') {
      const cs = $$('details.cat'), ci = cs.indexOf(el.closest('details.cat'))
      if (vert && sibs[i + dir]) return dir < 0 ? sibs[i - 1].before(el) : sibs[i + 1].after(el)
      const t = cs[ci + dir]
      if (!t) return void (moved = false)
      const ul = $('ul', t), list = $$(`:scope > ${SEL.bookmark}`, ul), at = vert ? (dir < 0 ? list.length : 0) : Math.min(i, list.length)
      list[at] ? list[at].before(el) : appendTo(ul, el)
    } else {
      const j = Math.min(sibs.length - 1, Math.max(0, i + dir * (vert && k !== 'section' ? cols(box) : 1)))
      if (j === i) return void (moved = false)
      j > i ? sibs[j].after(el) : sibs[j].before(el)
    }
  })
  if (moved) { focus.focus(); commit(el, before) }
})

fab.onclick = enter
function enter() { root.dataset.auth ? setEdit(!on) : login() }
enter()
