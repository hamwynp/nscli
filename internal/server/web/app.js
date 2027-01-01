// The panel: the same views as nstui. Everything that comes from the network is put in with
// textContent, never as HTML.

const $ = id => document.getElementById(id)
const SVG = 'http://www.w3.org/2000/svg'
const STATUSES = ['open', 'filtered', 'refused', 'unreachable']
const STATES = { online: 'Online', limited: 'Limited', national: 'National network only', offline: 'Offline' }
const RANGES = [['hour', 'Hour'], ['day', 'Day'], ['week', 'Week'], ['month', 'Month'], ['quarter', '90 days'], ['year', 'Year']]
const VIEWS = [['network', 'Network'], ['country', 'Country'], ['sites', 'Sites'], ['servers', 'Servers'], ['events', 'Events']]
const KINDS = [['', 'All'], ['net', 'Connection'], ['country', 'Country'], ['site', 'Sites'], ['about', 'About sites'], ['proto', 'Protocols'], ['address', 'Address'], ['limits', 'Limits'], ['monitor', 'Monitor']]
const LEVELS = [['0', 'Everything'], ['1', 'Without small changes'], ['2', 'Important only']]
const GROUPS = { world: 'Seen from abroad', providers: 'Providers', carriers: 'Carriers abroad', paths: 'Ways out', regions: 'Distance to the world', hosting: 'Clouds and big services', apps: 'Apps, tested by volunteers', dns: 'DNS servers', names: 'Root and country name servers', ports: 'Ports to abroad' }
const SORTS = [['name', 'Name'], ['uptime', 'Uptime'], ['latency', 'Latency'], ['change', 'Last change']]

const keep = {
  get: (k, d) => { try { return localStorage.getItem('nscli.' + k) ?? d } catch { return d } },
  set: (k, v) => { try { localStorage.setItem('nscli.' + k, v) } catch { /* private window */ } },
}
const S = {
  view: 'network', host: '', range: keep.get('range', 'day'), over: null, list: null, site: null,
  item: '', land: null, sig: null, odd: false, level: keep.get('level', '1'),
  events: [], next: 0, kind: '', q: '', group: '', status: '', sort: 'name', picked: new Set(), cur: 0,
  tables: new Set(), busy: new Map(), signIn: false, g: false,
}

// ---------- small things ----------

function h(tag, props, ...kids) {
  const el = document.createElement(tag)
  for (const [k, v] of Object.entries(props ?? {})) {
    if (v === undefined || v === null || v === false) continue
    if (k.startsWith('on')) el.addEventListener(k.slice(2), v)
    else if (k === 'style') el.style.cssText = v
    else if (k === 'class') el.className = v
    else if (k === 'value' || k === 'checked') el[k] = v
    else el.setAttribute(k, v === true ? '' : v)
  }
  el.append(...kids.flat().filter(x => x !== null && x !== undefined && x !== false))
  return el
}
function s(tag, props, ...kids) {
  const el = document.createElementNS(SVG, tag)
  for (const [k, v] of Object.entries(props ?? {})) el.setAttribute(k, v)
  el.append(...kids)
  return el
}
const SHAPES = { open: 'M5 0a5 5 0 100 10A5 5 0 005 0', refused: 'M5 0.5L10 9.5H0z', filtered: 'M5 0l5 5-5 5-5-5z', unreachable: 'M5 0a5 5 0 100 10A5 5 0 005 0m0 2.4a2.6 2.6 0 110 5.2 2.6 2.6 0 010-5.2' }
Object.assign(SHAPES, { online: SHAPES.open, limited: SHAPES.refused, national: SHAPES.filtered, offline: SHAPES.unreachable })
Object.assign(SHAPES, { good: SHAPES.open, odd: SHAPES.refused, bad: SHAPES.unreachable, known: 'M5 0a5 5 0 100 10A5 5 0 005 0m0 1.4a3.6 3.6 0 110 7.2 3.6 3.6 0 010-7.2' })
const DOING = { good: 'as usual', odd: 'odd', bad: 'bad', known: 'limited, as usual' }
function mark(status, word = status, known) {
  return h('span', { class: 'st ' + (known ? 'known' : status || 'none') },
    s('svg', { viewBox: '0 0 10 10', 'aria-hidden': 'true' }, s('path', { d: SHAPES[status] ?? 'M3 5h4', 'fill-rule': 'evenodd', ...(SHAPES[status] ? {} : { stroke: 'currentColor' }) })), word)
}
const cssVar = { open: 'var(--open)', filtered: 'var(--filtered)', refused: 'var(--refused)', unreachable: 'var(--unreachable)', online: 'var(--open)', limited: 'var(--refused)', national: 'var(--filtered)', offline: 'var(--unreachable)' }

// 41,425 networks, 82 ms, 35.7%
const amount = (v, unit = '') => !(v > 0) && unit !== '%' ? '–' : (v < 10 && v % 1 ? v.toFixed(1) : Math.round(v).toLocaleString('en')) + (unit[0] === '%' ? unit : unit && ' ' + unit)
const ms = v => !(v > 0) ? '–' : v < 10 ? v.toFixed(1) + ' ms' : v < 10000 ? Math.round(v) + ' ms' : Math.round(v / 1000) + ' s'
const pct = v => !(v >= 0) ? '–' : v === 0 || v >= 100 ? v.toFixed(0) + '%' : v > 99.9 ? '99.9%' : v.toFixed(1) + '%'
function span(t) {
  t = Math.max(0, Math.round(t))
  if (t < 60) return t + 's'
  if (t < 3600) return Math.floor(t / 60) + 'm'
  const [a, b, x, y] = t < 86400 ? [Math.floor(t / 3600), Math.floor(t % 3600 / 60), 'h', 'm'] : [Math.floor(t / 86400), Math.floor(t % 86400 / 3600), 'd', 'h']
  return a + x + (b ? ' ' + b + y : '')
}
const date = (t, o) => new Date(t * 1000).toLocaleString('en-GB', o)
const clock = t => date(t, { hour: '2-digit', minute: '2-digit' })
const short = t => date(t, { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' })
const shamsi = t => {
  const p = Object.fromEntries(new Intl.DateTimeFormat('en-u-ca-persian', { day: 'numeric', month: 'long', year: 'numeric' }).formatToParts(new Date(t * 1000)).map(x => [x.type, x.value]))
  return `${p.day} ${p.month} ${p.year}`
}
const now = () => Date.now() / 1000
const size = n => n >= 1 << 30 ? (n / (1 << 30)).toFixed(0) + ' GB' : n >= 1 << 20 ? (n / (1 << 20)).toFixed(0) + ' MB' : (n / 1024).toFixed(0) + ' KB'

let toastTimer
function toast(text, bad) {
  const t = $('toast')
  t.textContent = text
  t.className = bad ? 'bad' : ''
  t.hidden = false
  clearTimeout(toastTimer)
  toastTimer = setTimeout(() => { t.hidden = true }, bad ? 8000 : 4000)
}

// ---------- the API ----------

class SignIn extends Error {}
async function api(path, body) {
  let res
  try {
    res = await fetch('api/' + path, body ? { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) } : undefined)
  } catch {
    throw new Error('The server can\'t be reached')
  }
  if (res.headers.get('Nscli-Sign-In')) S.signIn = true
  const data = await res.json().catch(() => ({ error: res.statusText }))
  if (res.status === 401 && path !== 'login') throw new SignIn()
  if (!res.ok) throw new Error(data.error)
  return data
}

const eventLevel = () => S.kind === 'about' ? 0 : S.level
let loading = 0
async function load(quiet) {
  const turn = ++loading
  if (!quiet) $('page').classList.add('stale')
  try {
    const q = new URLSearchParams({ range: S.range })
    if (S.host) {
      q.set('host', S.host)
      const d = await api('site?' + q)
      if (turn === loading) S.site = d
    } else if (S.item) {
      q.set('id', S.item)
      const [d, e] = await Promise.all([api('item?' + q), api('events?' + new URLSearchParams({ item: S.item }))])
      if (turn === loading) S.sig = { ...d, events: e.events }
    } else if (S.view === 'country') {
      const d = await api('country')
      if (turn === loading) S.land = d
    } else if (S.view === 'network') {
      const d = await api('overview?' + q)
      if (turn === loading) S.over = d
    } else if (S.view === 'events') {
      const d = await api('events?' + new URLSearchParams({ kind: S.kind, q: S.q, level: eventLevel() }))
      if (turn === loading && (!quiet || S.events.length <= d.events.length)) { S.events = d.events; S.next = d.next ?? 0 }
    } else {
      const d = await api('sites')
      if (turn === loading) S.list = d
    }
    if (!S.over && S.view !== 'network') api('overview?range=day').then(d => { S.over ??= d; header() }, () => {})
  } catch (e) {
    if (e instanceof SignIn) return login()
    if (turn === loading) toast(e.message, true)
  }
  if (turn === loading) { $('page').classList.remove('stale'); draw() }
}

function login() {
  S.out = true
  const pass = h('input', { type: 'password', autocomplete: 'current-password', 'aria-label': 'Password', placeholder: 'Password' })
  const err = h('div', { class: 'sub', role: 'alert' })
  $('tabs').replaceChildren(); $('tools').replaceChildren(); $('state').replaceChildren()
  $('page').classList.remove('stale')
  $('page').replaceChildren(h('form', { class: 'login', onsubmit: async e => {
    e.preventDefault()
    try { await api('login', { password: pass.value }); S.out = false; load() } catch (x) { err.textContent = x.message; pass.select() }
  } }, h('h1', {}, 'nscli'), pass, h('button', { class: 'main' }, 'Sign in'), err))
  pass.focus()
}

async function act(host, what, path, body, done) {
  if (S.busy.has(host)) return
  S.busy.set(host, what)
  draw()
  try {
    const r = await api(path, body)
    toast(done(r))
  } catch (e) {
    if (e instanceof SignIn) return login()
    toast(e.message, true)
  } finally { S.busy.delete(host) }
  load(true)
}
const check = host => act(host, 'checking', 'check', { hosts: [host] }, r => `${r.host}: ${r.status}, ${r.detail}`)
const look = host => act(host, 'looking', 'look', { hosts: [host] }, () => `Everything about ${host} is up to date`)
const measure = host => act(host, 'measuring', 'limits', { hosts: [host] }, () => `Limits of ${host} measured`)

// ---------- charts ----------

function tip(e, ...lines) {
  const t = $('tip')
  if (!e) { t.hidden = true; return }
  t.replaceChildren(...lines)
  t.hidden = false
  const r = t.getBoundingClientRect()
  t.style.left = Math.min(Math.max(e.clientX + 14, 8), innerWidth - r.width - 8) + 'px'
  t.style.top = (e.clientY + 18 + r.height > innerHeight ? e.clientY - r.height - 12 : e.clientY + 18) + 'px'
}
const tipRow = (color, value, name) => h('div', {}, color && h('span', { class: 'key', style: 'background:' + color }), h('b', { class: 'num' }, value), ' ', h('span', { class: 'sub' }, name))

function nice(v) {
  if (!(v > 0)) return 1
  const p = 10 ** Math.floor(Math.log10(v))
  return [1, 2, 5, 10].map(m => m * p).find(x => v <= x)
}
function timeForm(len) {
  return len > 100 * 86400 ? { month: 'short', year: '2-digit' } : len > 8 * 86400 ? { day: 'numeric', month: 'short' } : len > 86400 * 1.1 ? { weekday: 'short', hour: '2-digit', minute: '2-digit' } : { hour: '2-digit', minute: '2-digit' }
}

const observer = new ResizeObserver(list => { for (const e of list) e.target.redraw?.() })

// One line over time, filled underneath. points: [{t, v}], v = null leaves a gap.
function line({ points, color, unit, top, height = 120, name, extra, step = 0, gap }) {
  const box = h('div', { class: 'chart', tabindex: 0, role: 'img', 'aria-label': name + ' over time' })
  let width = 0
  box.redraw = () => {
    const w = box.clientWidth
    if (!w || w === width) return
    width = w
    const L = 44, B = 20, T = 6, iw = w - L - 4, ih = height - B - T
    const real = points.filter(p => p.v !== null)
    const max = top ?? nice(Math.max(...real.map(p => p.v), 0))
    const t0 = points[0]?.t ?? 0, t1 = (points.at(-1)?.t ?? 1) + step
    const x = t => L + (t - t0) / Math.max(t1 - t0, 1) * iw, y = v => T + ih - Math.min(v / max, 1) * ih
    const mid = p => x(p.t + step / 2)
    const svg = s('svg', { height, viewBox: `0 0 ${w} ${height}` })
    for (const f of [0, .5, 1]) {
      svg.append(s('line', { class: 'grid', x1: L, x2: w - 4, y1: y(max * f), y2: y(max * f) }))
      const label = s('text', { x: L - 8, y: y(max * f) + 4, 'text-anchor': 'end' })
      label.textContent = +(max * f).toFixed(1) + (f === 1 && unit === '%' ? '%' : '')
      svg.append(label)
    }
    const n = Math.max(2, Math.min(7, Math.floor(iw / 110)))
    for (let i = 0; i < n; i++) {
      const t = t0 + (t1 - t0) * i / n
      const label = s('text', { x: x(t), y: height - 4 })
      label.textContent = date(t, timeForm(t1 - t0))
      svg.append(label)
    }
    let run = []
    const flush = () => {
      if (run.length === 1) svg.append(s('circle', { cx: mid(run[0]), cy: y(run[0].v), r: 2, fill: color }))
      if (run.length > 1) {
        const d = run.map((p, i) => (i ? 'L' : 'M') + mid(p).toFixed(1) + ' ' + y(p.v).toFixed(1)).join('')
        svg.append(s('path', { d: d + `L${mid(run.at(-1)).toFixed(1)} ${y(0)}L${mid(run[0]).toFixed(1)} ${y(0)}Z`, fill: color, 'fill-opacity': .14 }),
          s('path', { d, fill: 'none', stroke: color, 'stroke-width': 2, 'stroke-linejoin': 'round' }))
      }
      run = []
    }
    for (const p of points) {
      if (p.v === null || gap && run.length && p.t - run.at(-1).t > gap) flush()
      if (p.v !== null) run.push(p)
    }
    flush()
    const cross = s('line', { class: 'cross', y1: T, y2: T + ih, visibility: 'hidden' })
    const dot = s('circle', { r: 4, fill: color, stroke: 'var(--card)', 'stroke-width': 2, visibility: 'hidden' })
    svg.append(cross, dot)
    const at = (p, e) => {
      const ok = p.v !== null
      cross.setAttribute('x1', mid(p)); cross.setAttribute('x2', mid(p)); cross.setAttribute('visibility', 'visible')
      dot.setAttribute('visibility', ok ? 'visible' : 'hidden')
      if (ok) { dot.setAttribute('cx', mid(p)); dot.setAttribute('cy', y(p.v)) }
      tip(e, tipRow(color, ok ? +p.v.toFixed(1) + (unit === '%' ? '%' : ' ' + unit) : 'No data', name), ...(extra?.(p) ?? []), h('div', { class: 'sub' }, short(p.t)))
    }
    const off = () => { cross.setAttribute('visibility', 'hidden'); dot.setAttribute('visibility', 'hidden'); tip() }
    svg.addEventListener('pointermove', e => {
      const px = e.clientX - svg.getBoundingClientRect().left
      if (points.length) at(points.reduce((a, b) => Math.abs(mid(b) - px) < Math.abs(mid(a) - px) ? b : a), e)
    })
    svg.addEventListener('pointerleave', off)
    let i = points.length - 1
    box.onkeydown = e => {
      if (e.key !== 'ArrowLeft' && e.key !== 'ArrowRight' || !points.length) return
      e.preventDefault()
      i = Math.max(0, Math.min(points.length - 1, i + (e.key === 'ArrowLeft' ? -1 : 1)))
      const r = svg.getBoundingClientRect()
      at(points[i], { clientX: r.left + mid(points[i]), clientY: r.top + 20 })
    }
    box.onblur = off
    box.replaceChildren(svg)
  }
  observer.observe(box)
  return box
}

// A strip is one background image, so a list of a thousand sites stays light.
function strip(cells, { big, label } = {}) {
  const n = cells.length, stops = []
  for (let i = 0; i < n;) {
    let j = i
    while (j < n && cells[j].color === cells[i].color) j++
    if (cells[i].color) stops.push(`${cells[i].color} ${i / n * 100}% ${j / n * 100}%`)
    else stops.push(`transparent ${i / n * 100}% ${j / n * 100}%`)
    i = j
  }
  const el = h('div', { class: 'strip' + (big ? ' big' : ''), role: 'img', 'aria-label': label, style: stops.length ? `background-image:linear-gradient(90deg,${stops})` : '' })
  el.addEventListener('pointermove', e => {
    const r = el.getBoundingClientRect(), c = cells[Math.min(n - 1, Math.max(0, Math.floor((e.clientX - r.left) / r.width * n)))]
    if (c) tip(e, tipRow(c.color, c.text, ''), h('div', { class: 'sub' }, c.when))
  })
  el.addEventListener('pointerleave', () => tip())
  return el
}
const shade = p => p < 0 ? '' : p >= 99 ? 'var(--open)' : p >= 80 ? 'var(--refused)' : p > 0 ? 'var(--filtered)' : 'var(--unreachable)'
const spark = (list, known) => strip((list ?? []).map((p, i, l) => ({ color: known && p === 0 ? 'var(--sub)' : shade(p), text: p < 0 ? 'No data' : p + '%', when: short((Math.floor(now() / 3600) - l.length + 1 + i) * 3600) })), { label: 'Last 48 hours' })

// A card whose chart can be read as a table instead.
function chartCard(id, title, side, chart, head, rows) {
  const on = S.tables.has(id)
  return h('section', { class: 'card' },
    h('div', { class: 'bar' }, title, h('span', { class: 'grow' }), side,
      h('button', { class: 'sub', 'aria-pressed': String(on), onclick: () => { on ? S.tables.delete(id) : S.tables.add(id); draw() } }, on ? 'Chart' : 'Table')),
    on ? h('div', { class: 'scroll' }, table(head, rows())) : chart)
}
const table = (head, rows) => h('table', {}, h('thead', {}, h('tr', {}, head.map(x => h('th', {}, x)))), h('tbody', {}, rows.map(r => h('tr', {}, r.map(x => h('td', { class: 'num' }, x))))))
const title = (text, color) => h('h2', {}, color && h('span', { class: 'key', style: 'background:' + color }), text)
const ranges = () => h('div', { class: 'seg', role: 'group', 'aria-label': 'Time range' }, RANGES.map(([id, n]) =>
  h('button', { 'aria-pressed': String(S.range === id), onclick: () => setRange(id) }, n)))
function setRange(id) { S.range = id; keep.set('range', id); load() }

// ---------- network ----------

function network() {
  const o = S.over
  if (!o) return [h('div', { class: 'empty' }, '…')]
  if (!o.pulse.at) return [h('div', { class: 'empty' }, 'Nothing measured yet')]
  const len = o.buckets.length * o.step
  const total = Object.values(o.timeIn).reduce((a, b) => a + b, 0) || 1
  const series = (key, pk) => o.buckets.map(b => ({ t: b.t, v: b[key] > 0 ? b[key] : null, p: b.n ? b[pk] : null }))
  const ref = p => p.p === null ? [] : [h('div', { class: 'sub' }, Math.round(p.p) + '% of references answered')]
  const lat = (id, name, key, pk, color, ok, n, rtt) => {
    const pts = series(key, pk)
    return chartCard(id, title(name, color), h('span', { class: 'num' }, h('b', { class: 'big-num' }, ms(rtt)), h('span', { class: 'sub' }, `  ${ok} of ${n}`)),
      line({ points: pts, color, unit: 'ms', name, step: o.step, extra: ref }), ['Time', 'Latency', 'References answered'],
      () => pts.filter(p => p.p !== null).reverse().map(p => [short(p.t), ms(p.v), Math.round(p.p) + '%']))
  }
  const last = k => o.speeds.findLast(x => x.kind === k)
  const speeds = [['domestic', 'Download, inside', 'var(--inside)'], ['international', 'Download, abroad', 'var(--abroad)'], ['upload', 'Upload', 'var(--accent)']].filter(([k]) => last(k))
  const fastest = nice(Math.max(...o.speeds.map(x => x.mbps), 0))
  const scope = (id, name) => {
    const c = o.counts[id] ?? {}, sum = STATUSES.reduce((a, x) => a + (c[x] ?? 0), 0)
    return sum > 0 && h('div', {}, h('div', { class: 'bar' }, name, h('span', { class: 'sub num' }, sum)),
      h('div', { class: 'seg-bar' }, STATUSES.filter(x => c[x]).map(x => h('i', { class: x, style: `flex:${c[x]}` }))),
      h('div', { class: 'legend' }, STATUSES.filter(x => c[x]).map(x => h('button', { onclick: () => { S.status = x; S.group = ''; S.q = ''; go('sites') } }, mark(x, `${c[x]} ${x}`), ' ', h('span', { class: 'sub num' }, pct(c[x] / sum * 100))))))
  }
  const census = o.census.map(c => ({ t: c.at, v: c.counts.filtered ?? 0, c: c.counts }))
  const strips = p => strip((p.strip ?? []).map((v, i, l) => ({ color: p.known && v === 0 ? 'var(--sub)' : shade(v), text: v < 0 ? 'No data' : v === 100 ? 'Works' : v === 0 ? 'Blocked' : `Works ${v}% of the time`, when: short(o.now - len + len * i / l.length) })), { label: p.name })
  return [
    h('div', { class: 'bar' }, h('div', {}, h('h1', {}, mark(o.pulse.state, STATES[o.pulse.state] ?? o.pulse.state)),
      h('div', { class: 'sub' }, [`for ${span(o.now - o.since)}`, o.operator, o.address].filter(Boolean).join('  ·  '))), h('span', { class: 'grow' }), ranges()),
    chartCard('state', title('Connection'), h('div', { class: 'legend' }, Object.keys(STATES).filter(x => o.timeIn[x]).map(x => h('span', {}, mark(x, STATES[x]), ' ', h('span', { class: 'sub num' }, pct(o.timeIn[x] / total * 100))))),
      strip(o.buckets.map(b => ({ color: cssVar[b.state] ?? '', text: STATES[b.state] ?? 'No data', when: short(b.t) })), { big: true, label: 'Connection over time' }),
      ['Time', 'State', 'Inside', 'Abroad'], () => o.buckets.filter(b => b.n).reverse().map(b => [short(b.t), mark(b.state, STATES[b.state]), pct(b.dom), pct(b.intl)])),
    h('div', { class: 'two' },
      lat('intl', 'Latency abroad', 'intlRtt', 'intl', 'var(--abroad)', o.pulse.intlOk, o.pulse.intlN, o.pulse.intlRtt),
      lat('dom', 'Latency inside', 'domRtt', 'dom', 'var(--inside)', o.pulse.domOk, o.pulse.domN, o.pulse.domRtt)),
    h('div', { class: 'two' },
      h('div', { class: 'stack' }, h('section', { class: 'card' }, h('div', { class: 'bar' }, title('Protocols')),
        table(['', 'Now', 'Since', RANGES.find(r => r[0] === o.range)[1]], (o.protos ?? []).map(p => [
          h('span', { title: p.use }, p.name), h('span', { title: p.detail ?? '' }, mark(p.ok ? 'open' : 'unreachable', p.ok ? 'works' : 'blocked', p.known)), h('span', { class: 'sub' }, span(o.now - p.since)), strips(p)]))),
      h('section', { class: 'card' }, h('div', { class: 'bar' }, title('Interruptions')), o.outages.length === 0 ? h('div', { class: 'sub' }, 'None') :
      h('div', { class: 'scroll' }, table(['State', 'From', 'To', 'Length'], o.outages.map(p => [mark(p.status, STATES[p.status]), short(p.start), p.end ? short(p.end) : 'now', span((p.end || o.now) - p.start)]))))),
      h('div', { class: 'stack' },
        h('section', { class: 'card stack' }, title('Sites'), scope('domestic', 'Domestic'), scope('international', 'International')),
        census.length > 1 && chartCard('census', title('Filtered sites abroad', 'var(--filtered)'), h('b', { class: 'big-num num' }, census.at(-1).v),
          line({ points: census, color: 'var(--filtered)', unit: 'sites', name: 'Filtered', height: 110, gap: Math.max(3 * 3600, len / 60) }),
          ['Time', ...STATUSES], () => census.toReversed().map(c => [short(c.t), ...STATUSES.map(x => c.c[x] ?? 0)])),
        speeds.length > 0 && chartCard('speed', title('Speed'), null, h('div', { class: 'stack' }, speeds.map(([k, n, c]) => h('div', {},
          h('div', { class: 'bar' }, title(n, c), h('span', { class: 'grow' }), h('b', { class: 'num' }, last(k).mbps.toFixed(1) + ' Mbit/s')),
          line({ points: o.speeds.filter(x => x.kind === k).map(x => ({ t: x.at, v: x.mbps })), color: c, unit: 'Mbit/s', name: n, height: 76, top: fastest })))),
          ['Time', 'Kind', 'Mbit/s'], () => o.speeds.toReversed().map(x => [short(x.at), speeds.find(z => z[0] === x.kind)?.[1] ?? x.kind, x.mbps.toFixed(1)])))),
  ]
}

// ---------- sites and servers ----------

function shown() {
  const q = S.q.toLowerCase(), by = {
    name: (a, b) => a.host < b.host ? -1 : 1,
    uptime: (a, b) => (a.uptime < 0) - (b.uptime < 0) || a.uptime - b.uptime,
    latency: (a, b) => !a.rtt - !b.rtt || (a.rtt ?? 0) - (b.rtt ?? 0),
    change: (a, b) => (b.since ?? 0) - (a.since ?? 0),
  }[S.sort]
  return (S.list ?? []).filter(x => (S.view !== 'servers' || x.mine) && (!S.group || S.view === 'servers' || x.groups?.includes(S.group)) && (!S.status || x.status === S.status) && (x.host.includes(q) || x.owner?.toLowerCase().includes(q))).sort(by)
}

function siteRows() {
  const list = shown()
  S.cur = Math.max(0, Math.min(S.cur, list.length - 1))
  if (!S.list) return [h('div', { class: 'empty' }, '…')]
  if (!list.length) return [h('div', { class: 'empty' }, S.view === 'servers' && !S.q && !S.status ? 'No servers of your own yet' : 'Nothing here')]
  return [h('div', { class: 'site head' }, h('span'), h('span', {}, 'Site'), h('span', {}, 'Status'), h('span', { class: 'right' }, '24 h'), h('span', { class: 'right' }, 'Latency'), h('span', {}, '48 hours'), h('span')),
    ...list.map((x, i) => h('div', { class: 'site' + (i === S.cur ? ' cur' : ''), onclick: e => { if (e.target.type !== 'checkbox') go('site/' + x.host) } },
      h('span', { class: 'pick' }, h('input', { type: 'checkbox', 'aria-label': 'Select ' + x.host, checked: S.picked.has(x.host), onchange: e => { e.target.checked ? S.picked.add(x.host) : S.picked.delete(x.host); tools() } })),
      h('a', { class: x.mine && S.view === 'sites' ? 'mine' : '', href: '#site/' + x.host, style: 'text-decoration:none;color:inherit' }, x.host),
      mark(x.status, S.busy.get(x.host) ?? (x.status || 'waiting'), x.known), h('span', { class: 'num right up' }, pct(x.uptime)), h('span', { class: 'num right ms' }, ms(x.rtt)), spark(x.spark, x.known), h('span', { class: 'sub detail', title: x.detail }, x.detail)))]
}

function pick(name, value, options, set) {
  return h('select', { 'aria-label': name, onchange: e => { set(e.target.value); S.cur = 0; refreshRows() } }, options.map(([v, n]) => h('option', { value: v, selected: v === value }, n)))
}
function refreshRows() { $('rows')?.replaceChildren(...(S.view === 'events' ? [] : siteRows())); tools() }

// what can be done with the selected sites
function tools() {
  const box = $('picked')
  if (!box) return
  const hosts = [...S.picked].filter(x => S.list?.some(y => y.host === x))
  box.replaceChildren(...(hosts.length ? [h('span', { class: 'sub' }, hosts.length + ' selected'),
    h('button', { onclick: () => ask('Group', 'Put in group', name => change('add', { hosts, group: name }, 'Saved')) }, 'Group'),
    S.group && S.view === 'sites' && h('button', { onclick: () => change('ungroup', { hosts, group: S.group }, 'Saved') }, 'Ungroup'),
    h('button', { class: 'bad', onclick: () => confirmRemove(hosts) }, 'Remove')].filter(Boolean) : []))
}

async function change(path, body, text) {
  try { await api(path, body); toast(text); S.picked.clear(); await load(true) } catch (e) { e instanceof SignIn ? login() : toast(e.message, true) }
}

function sitesView() {
  const groups = [...new Set((S.list ?? []).flatMap(x => x.groups ?? []))].sort()
  const mine = S.view === 'servers'
  const out = [h('div', { class: 'bar' },
    h('input', { id: 'search', type: 'search', placeholder: 'Search', 'aria-label': 'Search', value: S.q, oninput: e => { S.q = e.target.value; S.cur = 0; refreshRows() } }),
    !mine && pick('Group', S.group, [['', 'All groups'], ...groups.map(g => [g, g])], v => { S.group = v; S.picked.clear() }),
    pick('Status', S.status, [['', 'Any status'], ...STATUSES.map(x => [x, x])], v => { S.status = v }),
    pick('Sort', S.sort, SORTS, v => { S.sort = v }),
    h('span', { id: 'picked', class: 'bar' }), h('span', { class: 'grow' }), h('button', { class: 'main', onclick: () => addSites(mine) }, 'Add')),
  h('div', { class: 'rows', id: 'rows' }, siteRows())]
  queueMicrotask(tools)
  return out
}

// ---------- one site ----------

function limitGroups(l) {
  const out = [], cap = (v, c) => v ? v + (c ? ' or more' : '') : '', yes = v => v ? 'yes' : 'no'
  const until = t => t ? `${date(t, { day: 'numeric', month: 'short', year: 'numeric' })}, ${t < now() ? 'over' : Math.floor((t - now()) / 86400) + ' days'}` : ''
  const some = a => a?.length > 6 ? a.slice(0, 6).join(', ') + ` and ${a.length - 6} more` : a?.join(', ')
  const add = (name, rows) => { rows = rows.filter(r => r[1]); if (rows.length) out.push([name, rows]) }
  if (l.full) add('Load', [['Requests', [cap(l.maxRate && l.maxRate + ' per second', l.rateCapped) || (l.rateNote ? 'below 2 per second' : ''), l.rateNote && `(${l.rateNote})`].filter(Boolean).join(' ')],
    ['Connections at once', cap(l.maxConns, l.connsCapped)], ['Request header', cap(l.maxHeader && size(l.maxHeader), l.headerCapped)], ['Upload', cap(l.maxBody && size(l.maxBody), l.bodyCapped)]])
  add('Server', [['Ping', l.pingOk ? `${ms(l.rttAvg)} (${ms(l.rttMin)} to ${ms(l.rttMax)}), jitter ${ms(l.jitter)}` : 'no answer'], ['Loss', l.pingOk && Math.round(l.loss) + '%'],
    ['Largest packet', l.mtu && l.mtu + ' bytes'], ['Fastest ping', l.minPingMs && `every ${l.minPingMs} ms`],
    ['Open ports', l.ports?.map(p => `${p.port} ${p.name}` + (p.banner ? ` (${p.banner})` : '')).join(', ') || 'none found'], ['Address', l.ip + (l.rdns ? ` (${l.rdns})` : '')]])
  if (l.httpStatus) add('Web', [['Answer', `${l.httpStatus} in ${ms(l.ttfb)}`], ['Software', l.server], ['Versions', ['HTTP/1.1', l.http2 && 'HTTP/2', l.http3 && 'HTTP/3'].filter(Boolean).join(', ')],
    ['Compression', l.gzip || 'none'], ['Sends HTTP to HTTPS', l.tlsVersions && yes(l.toHttps)], ['HSTS', l.tlsVersions && yes(l.hsts)]])
  add('Certificate', [['Ends', until(l.certExpires)], ['Problem', l.certProblem], ['From', l.certIssuer], ['For', some(l.certNames)], ['TLS', some(l.tlsVersions)]])
  if (l.domain) add('Domain', [['Name', l.domain], ['Registered until', until(l.domainUntil)], ['Registrar', l.registrar], ['Name servers', some(l.ns)], ['Addresses', some([...l.a ?? [], ...l.aaaa ?? []])],
    ['Kept by DNS for', l.ttl && span(l.ttl)], ['Mail', some(l.mx)], ['Mail protection', l.mx && ([l.spf && 'SPF', l.dmarc && 'DMARC'].filter(Boolean).join(', ') || 'none')]])
  return out
}

function siteView() {
  const d = S.site
  if (!d || d.site.host !== S.host) return [h('div', { class: 'empty' }, '…')]
  const x = d.site, busy = S.busy.get(x.host) ?? (d.busy ? 'measuring' : ''), l = d.limits
  const up = d.buckets.map(b => ({ t: b.t, v: b.n ? b.up : null, n: b.n })), rtt = d.buckets.map(b => ({ t: b.t, v: b.rtt > 0 ? b.rtt : null, max: b.max }))
  const past = [l, ...d.past ?? []].filter(Boolean)
  return [
    h('div', { class: 'bar' }, h('div', {}, h('h1', {}, x.host), h('div', { class: 'bar' }, mark(x.status, x.status || 'waiting', x.known), h('span', { class: 'sub' }, [x.since && 'for ' + span(now() - x.since), x.detail, x.owner, x.groups?.join(', ')].filter(Boolean).join('  ·  ')))), h('span', { class: 'grow' }), ranges()),
    h('div', { class: 'bar' }, h('button', { class: 'main', disabled: !!busy, onclick: () => check(x.host) }, busy === 'checking' ? 'Checking…' : 'Check now'),
      h('button', { disabled: !!busy, onclick: () => measure(x.host) }, busy === 'measuring' ? 'Measuring…' : 'Measure limits'),
      h('button', { disabled: !!busy || d.looking, onclick: () => look(x.host) }, busy === 'looking' || d.looking ? 'Looking…' : 'Find out everything again'),
      h('button', { onclick: () => change('mine', { hosts: [x.host], mine: !x.mine }, 'Saved') }, x.mine ? 'Not my server' : 'My server'),
      h('button', { class: 'bad', onclick: () => confirmRemove([x.host]) }, 'Remove')),
    h('div', { class: 'two' },
      chartCard('up', title('Uptime', 'var(--open)'), h('b', { class: 'big-num num' }, pct(d.uptime)), line({ points: up, color: 'var(--open)', unit: '%', top: 100, name: 'Uptime', step: d.step, extra: p => p.n ? [h('div', { class: 'sub' }, p.n + ' checks')] : [] }),
        ['Time', 'Uptime', 'Checks'], () => up.filter(p => p.n).reverse().map(p => [short(p.t), pct(p.v), p.n])),
      chartCard('rtt', title('Latency', 'var(--accent)'), h('b', { class: 'big-num num' }, ms(x.rtt)), line({ points: rtt, color: 'var(--accent)', unit: 'ms', name: 'Latency', step: d.step, extra: p => p.v ? [h('div', { class: 'sub' }, 'slowest ' + ms(p.max))] : [] }),
        ['Time', 'Average', 'Slowest'], () => rtt.filter(p => p.v).reverse().map(p => [short(p.t), ms(p.v), ms(p.max)]))),
    h('div', { class: 'two' },
      h('section', { class: 'card' }, h('div', { class: 'bar' }, title('Last look'), h('span', { class: 'grow' }), h('span', { class: 'sub' }, x.checked ? short(x.checked) : '')),
        table(['Step', 'Took', ''], (d.report?.steps ?? []).map(t => [mark(t.ok ? 'open' : 'unreachable', t.name), t.ms ? ms(t.ms) : '', h('span', { class: 'sub', style: 'overflow-wrap:anywhere' }, t.detail ?? '')]))),
      h('section', { class: 'card' }, h('div', { class: 'bar' }, title('History')), h('div', { class: 'scroll' }, table(['Status', 'From', 'Length', ''], d.periods.map(p => [mark(p.status), short(p.start), span((p.end || now()) - p.start), h('span', { class: 'sub' }, p.detail ?? '')]))))),
    ...about(d),
    l && h('h1', { style: 'margin-top:8px' }, 'Limits'),
    l && h('div', { class: 'two' }, limitGroups(l).map(([name, rows]) => h('section', { class: 'card' }, h('div', { class: 'bar' }, title(name)), h('dl', { class: 'kv' }, rows.flatMap(([k, v]) => [h('dt', {}, k), h('dd', {}, v)]))))),
    past.length > 1 && h('section', { class: 'card' }, h('div', { class: 'bar' }, title('Measured before')), h('div', { class: 'scroll' }, table(['When', 'Requests/s', 'Connections', 'Packet', 'Ping', 'Ports'],
      past.map(p => [short(p.at), p.maxRate || '–', p.maxConns || '–', p.mtu || '–', p.pingOk ? ms(p.rttAvg) : '–', (p.ports ?? []).map(q => q.port).join(', ')])))),
  ]
}

// everything else about a site. The server has put it into words already.
function about(d) {
  const x = d.dossier, days = x?.days ?? []
  if (!x) return d.looking ? [h('div', { class: 'empty' }, 'Looking…')] : []
  const share = days.map(e => ({ t: Date.parse(e.key) / 1000, v: e.ok + e.blocked ? e.blocked / (e.ok + e.blocked) * 100 : null, n: e.ok + e.blocked }))
  const cards = [
    share.length > 1 && chartCard('days', title('Signs of blocking across the country', 'var(--filtered)'), h('span', { class: 'sub num' }, days.reduce((a, e) => a + e.count, 0) + ' tests'),
      line({ points: share, color: 'var(--filtered)', unit: '%', top: 100, name: 'Signs of blocking', height: 130, extra: p => [h('div', { class: 'sub' }, p.n + ' tests by volunteers')] }),
      ['Day', 'Signs of blocking', 'Tests'], () => share.toReversed().map(p => [date(p.t, { day: 'numeric', month: 'short' }), pct(p.v), p.n])),
    ...(d.sheets ?? []).map(sheet),
    d.near?.length > 0 && h('section', { class: 'card' }, h('div', { class: 'bar' }, title('Also on this network'), h('span', { class: 'grow' }), h('span', { class: 'sub' }, d.site.owner)),
      h('div', { class: 'legend scroll' }, d.near.map(n => h('button', { onclick: () => go('site/' + n.host) }, mark(n.status, n.host))))),
    d.events?.length > 0 && h('section', { class: 'card' }, h('div', { class: 'bar' }, title('What changed')), h('div', { class: 'scroll' }, changes(d.events))),
  ]
  return [h('div', { class: 'bar', style: 'margin-top:8px' }, h('h1', {}, 'Everything else'), h('span', { class: 'grow' }), h('span', { class: 'sub' }, 'found out ' + short(x.at))), h('div', { class: 'columns' }, cards)]
}
const WIDE = new Set(['records', 'headers', 'names', 'answers', 'path'])
function sheet(x) {
  return h('section', { class: 'card' }, h('div', { class: 'bar' }, title(x.title)),
    h('div', { class: x.rows.length > 9 ? 'scroll' : '' }, h('dl', { class: 'kv' + (WIDE.has(x.id) ? ' thin' : '') }, x.rows.flatMap(r => [
      h('dt', {}, r.state ? mark(r.state, r.name) : r.name), h('dd', {}, r.value, r.note && h('div', { class: 'sub small' }, r.note))]))))
}
const changes = list => table(['When', ''], list.map(e => [short(e.at), h('span', { class: 'st', style: 'white-space:normal' }, toneOf(e) && mark(toneOf(e), ''), e.text)]))

// ---------- the country ----------

// A small line between its own lowest and highest value.
function trend(v, state) {
  const real = (v ?? []).filter(x => x >= 0)
  if (real.length < 2) return h('span')
  let hi = Math.max(...real), lo = Math.min(...real)
  const w = 120, H = 24, mid = (lo + hi) / 2
  if (hi - lo < hi * .4) [lo, hi] = [mid - hi * .2, mid + hi * .2] // a small wobble isn't a mountain range
  const el = s('svg', { viewBox: `0 0 ${w} ${H}`, class: 'trend ' + (state || 'none'), 'aria-hidden': 'true', preserveAspectRatio: 'none' })
  let d = '', pen = false
  v.forEach((x, i) => {
    if (x < 0) { pen = false; return }
    d += (pen ? 'L' : 'M') + (i / (v.length - 1) * w).toFixed(1) + ' ' + (H - 2 - (hi > lo ? (x - lo) / (hi - lo) : 1) * (H - 4)).toFixed(1)
    pen = true
  })
  el.append(s('path', { d, fill: 'none', 'stroke-width': 1.5, 'vector-effect': 'non-scaling-stroke', 'stroke-linejoin': 'round' }))
  return el
}
function thing(it) {
  return h('a', { class: 'thing', href: '#item/' + it.id }, mark(it.state, ''),
    h('span', { class: 'what' }, it.name, h('span', { class: 'sub small' }, it.detail || it.note || '')),
    trend(it.line, it.state), h('span', { class: 'num right' }, amount(it.value, it.unit)))
}
const news = it => it.state === 'odd' || it.state === 'bad'
function countryView() {
  const c = S.land
  if (!c) return [h('div', { class: 'empty' }, '…')]
  if (!c.groups.length) return [h('div', { class: 'empty' }, 'Nothing measured yet')]
  const all = c.groups.flatMap(g => g.items), q = S.q.toLowerCase()
  const fits = (g, it) => (!S.odd || news(it)) && (!q || `${g.name} ${it.name} ${it.note} ${it.detail}`.toLowerCase().includes(q))
  const groups = c.groups.map(g => ({ ...g, all: g.items, items: g.items.filter(it => fits(g, it)) })).filter(g => g.items.length)
  return [
    h('div', { class: 'bar' }, h('input', { id: 'search', type: 'search', placeholder: 'Search', 'aria-label': 'Search', value: S.q, onchange: e => { S.q = e.target.value; draw() } }),
      h('div', { class: 'seg', role: 'group', 'aria-label': 'Show' }, [[false, `All ${all.length}`], [true, `Not as usual ${all.filter(news).length}`]].map(([v, n]) =>
        h('button', { 'aria-pressed': String(S.odd === v), onclick: () => { S.odd = v; draw() } }, n)))),
    !q && !S.odd && c.unusual.length > 0 && h('section', { class: 'card' }, h('div', { class: 'bar' }, title('New this week')),
      h('div', {}, c.unusual.map(it => h('a', { class: 'thing news', href: '#item/' + it.id }, mark(it.state, ''), h('span', { class: 'what' }, it.name, h('span', { class: 'sub small' }, GROUPS[it.group])),
        h('span', {}, amount(it.value, it.unit), it.usual > 0 && h('span', { class: 'sub' }, `  usually ${amount(it.usual, it.unit)}`)), h('span', { class: 'sub num right' }, span(c.now - it.since)))))),
    groups.length ? h('div', { class: 'columns' }, groups.map(g => h('section', { class: 'card' }, h('div', { class: 'bar' }, title(g.name), h('span', { class: 'grow' }),
      ['odd', 'bad'].map(x => [x, g.all.filter(i => i.state === x).length]).filter(x => x[1]).map(([x, n]) => h('span', { class: 'sub' }, mark(x, `${n} ${x}`)))), g.items.map(thing)))) : h('div', { class: 'empty' }, 'Nothing here'),
  ]
}
function itemView() {
  const g = S.sig
  if (!g || g.item.id !== S.item) return [h('div', { class: 'empty' }, '…')]
  const it = g.item, r = RANGES.find(x => x[0] === g.range)
  const facts = [['Now', it.value > 0 && amount(it.value, it.unit)], ['Usually', it.usual > 0 && amount(it.usual, it.unit)], ['About', it.note], ['Found', it.detail], ['Measured', short(it.at)]].filter(x => x[1])
  return [
    h('div', { class: 'bar' }, h('div', {}, h('h1', {}, it.name), h('div', { class: 'bar' }, mark(it.state, DOING[it.state] ?? 'not judged yet'), h('span', { class: 'sub' }, [it.since && 'for ' + span(now() - it.since), GROUPS[it.group]].filter(Boolean).join('  ·  ')))), h('span', { class: 'grow' }), ranges()),
    ...g.series.map((x, i) => {
      const pts = x.points.map(p => ({ t: p.t, v: p.v })), gap = pts.length > 2 ? 4 * pts.slice(1).map((p, j) => p.t - pts[j].t).sort((a, b) => a - b)[Math.floor(pts.length / 2)] : 0
      return chartCard('series' + i, title(x.name, 'var(--accent)'), h('b', { class: 'big-num num' }, amount(pts.at(-1).v, x.unit)),
        line({ points: pts, color: 'var(--accent)', unit: x.unit[0] === '%' ? '%' : x.unit, name: x.name, height: 180, gap }), ['Time', r[1]], () => pts.toReversed().map(p => [short(p.t), amount(p.v, x.unit)]))
    }),
    h('div', { class: 'two' }, h('section', { class: 'card' }, h('div', { class: 'bar' }, title('What is known')), h('dl', { class: 'kv' }, facts.flatMap(([k, v]) => [h('dt', {}, k), h('dd', {}, v)]))),
      g.events?.length > 0 && h('section', { class: 'card' }, h('div', { class: 'bar' }, title('What changed')), h('div', { class: 'scroll' }, changes(g.events)))),
    it.hops?.length > 0 && h('section', { class: 'card' }, h('div', { class: 'bar' }, title('Router by router')), table(['', 'Address', 'Network', 'Country', 'Took'],
      it.hops.map(x => [x.n, x.ip ?? h('span', { class: 'sub' }, 'silent'), x.name ?? '', x.cc ?? '', x.ms ? ms(x.ms) : '']))),
  ]
}

// ---------- events ----------

const toneOf = e => ({ works: 'open', blocked: 'filtered' })[e.to] ?? (SHAPES[e.to] ? e.to : '')
// where an event leads; one about many things at once leads to all of them
const target = e => !e.site ? '' : e.kind !== 'country' ? 'site/' + e.site : e.site.endsWith('.') ? 'country' : 'item/' + e.site
const counted = l => !l?.length ? '' : l.length === 1 ? 'all: ' + l[0].name : l.slice(0, 3).map(c => `${c.n} ${c.name}`).join(', ') + (l.length > 3 ? `, ${l.length - 3} others` : '')
// the changes that were joined into one, what they have in common and each of them
const unfolded = new Set()
function parts(e) {
  const key = [e.kind, e.from, e.to, e.parts.at(-1).at].join()
  return h('details', { open: unfolded.has(key), onclick: x => x.stopPropagation(), ontoggle: x => x.target.open ? unfolded.add(key) : unfolded.delete(key) },
    h('summary', {}, counted(e.networks) || `${e.parts.length} of them`),
    e.reasons?.length > 0 && h('div', { class: 'sub', style: 'padding:6px 0' }, counted(e.reasons)),
    table(['When', e.kind === 'country' ? 'What' : 'Site', 'Why', 'Network', 'Now'], e.parts.map(p => [clock(p.at), h('a', { href: '#' + (e.kind === 'country' ? 'item/' : 'site/') + p.site }, p.name),
      h('span', { class: 'sub' }, p.detail ?? ''), p.owner ?? '', p.now ? mark(p.now, DOING[p.now] ?? p.now) : ''])))
}
function eventsView() {
  const out = [h('div', { class: 'bar' },
    h('input', { id: 'search', type: 'search', placeholder: 'Search', 'aria-label': 'Search', value: S.q, onchange: e => { S.q = e.target.value; load() } }),
    h('div', { class: 'seg', role: 'group', 'aria-label': 'Kind' }, KINDS.map(([id, n]) => h('button', { 'aria-pressed': String(S.kind === id), onclick: () => { S.kind = id; S.events = []; load() } }, n))),
    S.kind !== 'about' && h('select', { 'aria-label': 'Importance', onchange: e => { S.level = e.target.value; keep.set('level', S.level); S.events = []; load() } }, LEVELS.map(([v, n]) => h('option', { value: v, selected: v === S.level }, n))))]
  if (!S.events.length) return [...out, h('div', { class: 'empty' }, 'Nothing has changed yet')]
  let day = '', rows
  S.events.forEach((e, i) => {
    const d = date(e.at, { weekday: 'long', day: 'numeric', month: 'long', year: 'numeric' })
    if (d !== day) {
      day = d
      out.push(h('div', { class: 'day' }, d, h('span', { class: 'sub', style: 'font-weight:400' }, '  ·  ' + shamsi(e.at))), rows = h('div', { class: 'rows' }))
    }
    const to = toneOf(e), link = target(e)
    rows.append(h('div', { class: 'event' + (link ? ' link' : '') + (i === S.cur ? ' cur' : ''), onclick: () => link && go(link) },
      h('span', { class: 'sub num' }, clock(e.at)), h('div', {}, h('span', { class: 'st', style: 'white-space:normal' }, mark(to, ''), e.text), e.parts && parts(e))))
  })
  if (S.next) out.push(h('button', { onclick: async () => {
    try { const d = await api('events?' + new URLSearchParams({ kind: S.kind, q: S.q, level: eventLevel(), before: S.next })); S.events.push(...d.events); S.next = d.next ?? 0; draw() } catch (e) { toast(e.message, true) }
  } }, 'Older'))
  return out
}

// ---------- dialogs ----------

function dialog(wide, ...kids) {
  const d = $('dialog')
  d.className = wide ? 'wide' : ''
  d.replaceChildren(...kids)
  if (!d.open) d.showModal()
  return d
}
const cancel = () => h('button', { type: 'button', onclick: () => $('dialog').close() }, 'Cancel')
function ask(label, button, done, extra) {
  const input = h('input', { 'aria-label': label, placeholder: label, list: 'groups' })
  dialog(false, h('form', { onsubmit: e => { e.preventDefault(); if (input.value.trim()) { $('dialog').close(); done(input.value.trim()) } } }, input, extra,
    h('datalist', { id: 'groups' }, label === 'Group' ? [...new Set((S.list ?? []).flatMap(x => x.groups ?? []))].map(g => h('option', { value: g })) : []),
    h('div', { class: 'bar' }, h('span', { class: 'grow' }), cancel(), h('button', { class: 'main' }, button))))
  input.focus()
}
function addSites(mine) {
  const own = h('input', { type: 'checkbox', checked: mine })
  ask('Site or server', 'Add', text => change('add', { hosts: text.split(/[\s,]+/).filter(Boolean), group: S.view === 'sites' ? S.group : '', mine: own.checked }, 'Added'),
    h('label', {}, own, ' My own server'))
}
function confirmRemove(hosts) {
  dialog(false, h('form', { onsubmit: async e => { e.preventDefault(); $('dialog').close(); await change('remove', { hosts }, 'Removed'); if (S.host) go(S.view) } },
    h('h2', {}, `Remove ${hosts.length === 1 ? hosts[0] : hosts.length + ' sites'} and the history?`), h('div', { class: 'bar' }, h('span', { class: 'grow' }), cancel(), h('button', { class: 'main' }, 'Remove'))))
}
const KEYS = [
  ['Everywhere', [['1 … 5', 'Network, country, sites, servers, events'], ['d / D', 'Longer, shorter time range'], ['r', 'Refresh, or check the open site'], ['t', 'Dark, light, or as the system'], ['Ctrl+/', 'This card']]],
  ['Lists', [['j / k', 'Down, up'], ['gg / G', 'Top, bottom'], ['Enter', 'Open, or unfold'], ['/', 'Search'], ['Space', 'Select'], ['a', 'Add']]],
  ['One site', [['Esc', 'Back'], ['I', 'Find out everything again'], ['L', 'Measure the limits']]],
  ['Charts', [['← / →', 'Read the values']]],
]
const WORDS = [['open', 'It loads'], ['filtered', 'The network in between blocks it: a false DNS answer, a cut connection or a block page'],
  ['refused', 'It answers, but turns Iranian addresses away'], ['unreachable', 'No answer, and nothing that proves it is blocked']]
function help() {
  dialog(true, h('div', { class: 'keys' }, KEYS.map(([name, rows]) => h('section', {}, h('h2', {}, name), rows.map(([k, v]) => h('div', {}, h('kbd', {}, k), v)))),
    h('section', {}, h('h2', {}, 'What the words mean'), WORDS.map(([k, v]) => h('div', {}, h('kbd', {}, mark(k)), v)))))
}

// ---------- the frame ----------

function theme(next) {
  const all = ['system', 'dark', 'light']
  let t = new URLSearchParams(location.search).get('theme') ?? keep.get('theme', 'dark')
  if (next) { t = all[(all.indexOf(t) + 1) % 3]; keep.set('theme', t); toast({ system: 'As the system', dark: 'Dark', light: 'Light' }[t]) }
  const light = t === 'light' || t === 'system' && matchMedia('(prefers-color-scheme: light)').matches
  document.documentElement.dataset.theme = light ? 'light' : 'dark'
}
matchMedia('(prefers-color-scheme: light)').addEventListener('change', () => theme())

function header() {
  if (S.out) return
  $('tabs').replaceChildren(...VIEWS.map(([id, n]) => h('button', { 'aria-current': S.view === id ? 'page' : null, onclick: () => go(id) }, n)))
  const st = S.over?.pulse.state
  $('state').replaceChildren(...(st && (S.view !== 'network' || S.host) ? [mark(st, STATES[st])] : []))
  $('tools').replaceChildren(...[S.over?.demo && h('span', { class: 'sub' }, 'Demo'),
    S.signIn && h('button', { class: 'sub', onclick: async () => { await api('logout', {}).catch(() => {}); login() } }, 'Sign out')].filter(Boolean))
}
function draw() {
  if (S.out) return
  tip()
  header()
  const y = scrollY, focus = document.activeElement?.id
  // a field someone is typing in stays as it is
  if (focus === 'search' && !S.host && !S.item) { if (S.view !== 'events' && S.view !== 'country') refreshRows(); return }
  const kids = S.host ? siteView() : S.item ? itemView() : S.view === 'country' ? countryView() : S.view === 'network' ? network() : S.view === 'events' ? eventsView() : sitesView()
  $('page').replaceChildren(...kids.filter(Boolean))
  document.title = (S.host || S.item && S.sig?.item.name || VIEWS.find(v => v[0] === S.view)[1]) + ' · nscli'
  scrollTo(0, y)
}
const go = where => { if (location.hash === '#' + where) route(); else location.hash = where }
function route() {
  const where = decodeURIComponent(location.hash.slice(1)), before = S.view + S.host + S.item
  const from = S.view
  S.host = S.item = ''
  if (where.startsWith('site/')) { S.host = where.slice(5); if (S.view === 'network' || S.view === 'country') S.view = 'sites' }
  else if (where.startsWith('item/')) { S.item = where.slice(5); if (S.view !== 'events') S.view = 'country' }
  else {
    const v = where.split('/')[0]
    const next = VIEWS.some(x => x[0] === v) ? v : 'network'
    if (next !== S.view) { S.cur = 0; S.picked.clear(); S.q = '' }
    S.view = next
  }
  if (from !== S.view && where.includes('/')) S.q = ''
  $('dialog').close()
  if (before !== S.view + S.host + S.item) scrollTo(0, 0)
  draw()
  load()
  if (where.endsWith('/help')) help()
}

function move(to) {
  const rows = [...document.querySelectorAll('.site:not(.head), .event, .columns .thing')]
  if (!rows.length) return
  S.cur = Math.max(0, Math.min(rows.length - 1, to(rows.length)))
  rows.forEach((r, i) => r.classList.toggle('cur', i === S.cur))
  rows[S.cur].scrollIntoView({ block: 'nearest' })
}
addEventListener('keydown', e => {
  if (e.ctrlKey && (e.key === '/' || e.code === 'Slash')) { e.preventDefault(); $('dialog').open ? $('dialog').close() : help(); return }
  if (S.out || $('dialog').open || e.ctrlKey || e.metaKey || e.altKey) return
  if (e.target.matches('input:not([type=checkbox]), select')) { if (e.key === 'Escape' || e.key === 'Enter') e.target.blur(); return }
  // the key's place on the board, so they work on a Persian layout too
  const key = /^(Key|Digit)/.test(e.code) ? (e.shiftKey ? e.code.at(-1) : e.code.at(-1).toLowerCase()) : e.code === 'Slash' && !e.shiftKey ? '/' : e.key
  const list = !S.host && !S.item && S.view !== 'network', plain = S.view === 'events' || S.view === 'country', g = S.g
  S.g = key === 'g'
  const site = () => shown()[S.cur]?.host
  const i = RANGES.findIndex(r => r[0] === S.range)
  const acts = {
    1: () => go('network'), 2: () => go('country'), 3: () => go('sites'), 4: () => go('servers'), 5: () => go('events'),
    d: () => setRange(RANGES[(i + 1) % RANGES.length][0]), D: () => setRange(RANGES[(i + RANGES.length - 1) % RANGES.length][0]),
    r: () => S.host ? check(S.host) : load(), t: () => theme(true), '?': help,
    j: () => list ? move(() => S.cur + 1) : scrollBy(0, 80), k: () => list ? move(() => S.cur - 1) : scrollBy(0, -80),
    G: () => list ? move(n => n - 1) : scrollTo(0, document.body.scrollHeight), g: () => g && (list ? move(() => 0) : scrollTo(0, 0)),
    '/': () => $('search')?.focus(), Escape: () => (S.host || S.item) && go(S.view), I: () => S.host && look(S.host), L: () => S.host && measure(S.host),
    a: () => list && !plain && addSites(S.view === 'servers'),
  }
  if (list && e.key === 'Enter' && !e.target.matches('button, a, summary')) {
    if (S.view === 'country') { const x = document.querySelector('.thing.cur')?.getAttribute('href'); if (x) go(x.slice(1)) }
    else if (S.view === 'events') { const x = S.events[S.cur], to = x && target(x), d = document.querySelectorAll('.event')[S.cur]?.querySelector('details'); if (d) d.open = !d.open; else if (to) go(to) }
    else if (site()) go('site/' + site())
    return
  }
  if (list && e.key === ' ' && !plain && !e.target.matches('button, a')) { e.preventDefault(); const x = site(); if (x) { S.picked.has(x) ? S.picked.delete(x) : S.picked.add(x); S.cur++; refreshRows() } return }
  const f = acts[key]
  if (f) { e.preventDefault(); f() }
})
$('dialog').addEventListener('click', e => { if (e.target === $('dialog')) $('dialog').close() })
addEventListener('hashchange', route)
setInterval(() => { if (S.host && S.site?.looking && !S.out) load(true) }, 4000)
setInterval(() => { if (!document.hidden && !S.out && !$('dialog').open && !S.picked.size) load(true) }, 30000)
theme()
route()
