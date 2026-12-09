// Corrects the server-rendered greeting/date to the browser's local time (same rules as Flame 2).
const h = document.getElementById('hd')
if (h) {
  const d = h.dataset, g = d.g.split(';'), D = d.d.split(';'), M = d.m.split(';')
  const p = n => String(n).padStart(2, '0'), gt = document.getElementById('greet'), dt = document.getElementById('dt')
  const tick = () => {
    const n = new Date(), H = n.getHours()
    gt.textContent = g[H >= 18 ? 0 : H >= 12 ? 1 : H >= 6 ? 2 : 3] || 'Hello!'
    const date = 'nodate' in d ? '' : `${D[n.getDay()]}, ${'us' in d ? `${M[n.getMonth()]} ${n.getDate()}` : `${n.getDate()} ${M[n.getMonth()]}`} ${n.getFullYear()}`
    const time = 'time' in d ? `${p(n.getHours())}:${p(n.getMinutes())}` : ''
    if (dt) dt.textContent = [date, time].filter(Boolean).join(' - ')
  }
  // Aligned to the minute: HIG widgets avoid a ticking clock, and the greeting only changes on the hour.
  const loop = () => { tick(); setTimeout(loop, 60000 - Date.now() % 60000) }
  loop()
}
