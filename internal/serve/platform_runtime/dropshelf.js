// dropshelf.js: the client module every drop host serves at /_dropshelf/dropshelf.js. Plain ES module,
// no dependencies, no build step. Every call is same-origin fetch with the drop's own cookie.
// subscribe and sync (realtime) are added below by the realtime task.

export class DropshelfError extends Error {
  constructor(problem, status) {
    super(problem.detail ? `${problem.title}: ${problem.detail}` : problem.title || `HTTP ${status}`)
    this.name = 'DropshelfError'
    this.status = status
    this.title = problem.title || ''
    this.detail = problem.detail || ''
    // a short, stable word for the refusal where it has one, such as blocked or bad_parameter
    this.code = typeof problem.code === 'string' ? problem.code : ''
  }
}

async function call(method, path, body, signal) {
  const init = { method, credentials: 'same-origin', headers: {}, signal }
  if (body !== undefined) {
    init.headers['Content-Type'] = 'application/json'
    init.body = JSON.stringify(body)
  }
  const res = await fetch(path, init)
  if (res.status === 204) return null
  const text = await res.text()
  let parsed = null
  try { parsed = text ? JSON.parse(text) : null } catch { parsed = null }
  if (!res.ok) throw new DropshelfError(parsed && typeof parsed.title === 'string' ? parsed : { title: res.statusText }, res.status)
  return parsed
}

// filterValue is how a where value travels: as JSON, so a string that looks like a number, a boolean
// or null stays a string. The two timestamp columns are the exception, because the server takes a
// time bare and refuses a quoted one.
function filterValue(field, value) {
  if (typeof value === 'string' && (field === 'createdAt' || field === 'updatedAt')) return value
  return JSON.stringify(value)
}

function query(params) {
  const q = new URLSearchParams()
  for (const w of params.where || []) q.append('where', `${w[0]}:${w[1]}:${filterValue(w[0], w[2])}`)
  if (params.orderBy) q.set('orderBy', params.orderBy)
  if (params.order) q.set('order', params.order)
  if (params.limit) q.set('limit', String(params.limit))
  if (params.after) q.set('after', params.after)
  const s = q.toString()
  return s ? `?${s}` : ''
}

class Collection {
  constructor(name) {
    if (!/^[a-z0-9][a-z0-9_-]{0,63}$/.test(name)) throw new Error(`dropshelf: invalid collection name ${JSON.stringify(name)}`)
    this.name = name
    this.base = `/_dropshelf/db/${name}`
  }
  create(data, opts = {}) { return call('POST', this.base + (opts.id ? `?id=${encodeURIComponent(opts.id)}` : ''), data, opts.signal) }
  get(id, opts = {}) { return call('GET', `${this.base}/${encodeURIComponent(id)}`, undefined, opts.signal) }
  patch(id, merge, opts = {}) { return call('PATCH', `${this.base}/${encodeURIComponent(id)}`, merge, opts.signal) }
  put(id, data, opts = {}) { return call('PUT', `${this.base}/${encodeURIComponent(id)}`, data, opts.signal) }
  delete(id, opts = {}) { return call('DELETE', `${this.base}/${encodeURIComponent(id)}`, undefined, opts.signal) }
  list(params = {}) { return call('GET', this.base + query(params), undefined, params.signal) }
  /** every page of a list, concatenated, at the largest page the server allows unless told otherwise */
  async all(params = {}) {
    const items = []
    let after
    do {
      const page = await this.list({ limit: 200, ...params, after })
      items.push(...page.items)
      after = page.next || undefined
    } while (after)
    return items
  }
}

const people = new Map()

// problemFrom turns an answer's body into the error a refusal throws.
function problemFrom(text, status, statusText) {
  let parsed = null
  try { parsed = text ? JSON.parse(text) : null } catch { parsed = null }
  return new DropshelfError(parsed && typeof parsed.title === 'string' ? parsed : { title: statusText }, status)
}

// parseAnswer reads a 2xx body, which a proxy in the way can turn into something other than JSON.
function parseAnswer(text, status) {
  try { return JSON.parse(text) } catch {
    throw new DropshelfError({ title: 'Bad response', detail: 'The server answered with something other than JSON.' }, status)
  }
}

// aborted is what an abort rejects with on both paths, as fetch does: the signal's reason.
function aborted(signal) {
  return signal?.reason ?? new DOMException('Aborted', 'AbortError')
}

// At most two uploads leave this page at once, the server's bound per member and drop; the rest wait
// their turn rather than meet a 429.
const uploadSlots = { free: 2, waiting: [] }

async function takeUploadSlot(signal) {
  if (uploadSlots.free > 0) { uploadSlots.free--; return }
  await new Promise((resolve, reject) => {
    const turn = () => { signal?.removeEventListener('abort', onAbort); resolve() }
    const onAbort = () => { uploadSlots.waiting.splice(uploadSlots.waiting.indexOf(turn), 1); reject(aborted(signal)) }
    uploadSlots.waiting.push(turn)
    signal?.addEventListener('abort', onAbort, { once: true })
  })
}

function giveUploadSlot() {
  const next = uploadSlots.waiting.shift()
  if (next) next()
  else uploadSlots.free++
}

// refusalFor is the refusal the drop's limits would give an asset of size, or null. Firefox and WebKit
// report a refusal the server answers before reading a large body as a network error, so the module
// checks first, and again after a network error to name its cause. A limits read that fails says
// nothing: the server decides.
async function refusalFor(size, signal) {
  let assets
  try { assets = (await call('GET', '/_dropshelf/limits', undefined, signal))?.assets } catch (err) {
    if (err?.name === 'AbortError') throw err
    return null
  }
  if (!assets) return null
  if (size > assets.maxFileBytes) {
    return new DropshelfError({ title: 'File too large', detail: `An asset on this drop is at most ${assets.maxFileBytes} bytes.` }, 413)
  }
  if (assets.usedBytes + size > assets.maxBytes) {
    return new DropshelfError({ title: 'Quota full', detail: `This drop's assets use ${assets.usedBytes} of ${assets.maxBytes} bytes, and this one is ${size}. Delete assets to make room.` }, 507)
  }
  return null
}

// upload checks the drop's limits, waits for a slot, and sends. A network error the limits now explain
// is reported as that refusal.
async function upload(file, opts = {}) {
  await takeUploadSlot(opts.signal)
  try {
    const refused = await refusalFor(file.size, opts.signal)
    if (refused) throw refused
    try {
      return await send(file, opts)
    } catch (err) {
      const network = err instanceof TypeError || (err instanceof DropshelfError && err.status === 0 && err.title === 'Network error')
      if (network) {
        const cause = await refusalFor(file.size, opts.signal)
        if (cause) throw cause
      }
      throw err
    }
  } finally {
    giveUploadSlot()
  }
}

// send sends the file as the request body, not multipart: the server streams it to storage as it
// arrives. onProgress needs XMLHttpRequest, because fetch cannot report upload progress everywhere.
// Both paths reject alike: DropshelfError for a refusal or a garbled answer, the signal's reason for an
// abort.
async function send(file, opts) {
  const name = opts.name ?? file.name ?? 'file'
  let encoded
  try { encoded = encodeURIComponent(name) } catch { encoded = 'file' } // a lone surrogate
  const headers = { 'Content-Type': file.type || 'application/octet-stream', 'X-Dropshelf-Filename': encoded }
  const signal = opts.signal
  if (!opts.onProgress) {
    const res = await fetch('/_dropshelf/assets', { method: 'POST', credentials: 'same-origin', signal, body: file, headers })
    const text = await res.text()
    if (!res.ok) throw problemFrom(text, res.status, res.statusText)
    return parseAnswer(text, res.status)
  }
  return new Promise((resolve, reject) => {
    if (signal?.aborted) { reject(aborted(signal)); return }
    const xhr = new XMLHttpRequest()
    const onAbort = () => xhr.abort()
    const settle = (fn, value) => { signal?.removeEventListener('abort', onAbort); fn(value) }
    xhr.open('POST', '/_dropshelf/assets')
    for (const [k, v] of Object.entries(headers)) xhr.setRequestHeader(k, v)
    xhr.upload.onprogress = (e) => { if (e.lengthComputable) opts.onProgress(e.loaded / e.total) }
    xhr.onload = () => {
      if (xhr.status < 200 || xhr.status >= 300) { settle(reject, problemFrom(xhr.responseText, xhr.status, xhr.statusText)); return }
      try { settle(resolve, parseAnswer(xhr.responseText, xhr.status)) } catch (err) { settle(reject, err) }
    }
    xhr.onerror = () => settle(reject, new DropshelfError({ title: 'Network error' }, 0))
    xhr.onabort = () => settle(reject, aborted(signal))
    signal?.addEventListener('abort', onAbort, { once: true })
    xhr.send(file)
  })
}

const assets = {
  /** upload a File or Blob: { id, url, name, type, size, createdBy, createdAt } */
  upload,
  list(params = {}) {
    const q = new URLSearchParams()
    if (params.createdBy) q.set('createdBy', params.createdBy)
    if (params.limit) q.set('limit', String(params.limit))
    if (params.after) q.set('after', params.after)
    const s = q.toString()
    return call('GET', '/_dropshelf/assets' + (s ? `?${s}` : ''), undefined, params.signal)
  },
  /** every page of a list, concatenated, at the largest page the server allows */
  async all(params = {}) {
    const items = []
    let after
    do {
      const page = await assets.list({ ...params, after, limit: 100 })
      items.push(...page.items)
      after = page.next || undefined
    } while (after)
    return items
  },
  info: (id, opts = {}) => call('GET', `/_dropshelf/assets/${encodeURIComponent(id)}/info`, undefined, opts.signal),
  delete: (id, opts = {}) => call('DELETE', `/_dropshelf/assets/${encodeURIComponent(id)}`, undefined, opts.signal),
  url: (id) => `/_dropshelf/assets/${encodeURIComponent(id)}`,
}

// connect reads company data through a connector source an admin set up (connectors design
// 2026-10-26 section 9). A query is called by the name it has in the drop's _dropshelf/queries.yaml;
// the page never sends SQL, a tool's name or its arguments. Parameters travel in the query string;
// undefined and null are left out.
function connect(source) {
  return {
    /**
     * runs a named query. A statement answers { columns: [{ name, type }], rows: [[...]], fetchedAt,
     * cachedUntil }; a tool call answers { result, access, fetchedAt, cachedUntil }. Both have objects().
     */
    async run(name, params = {}, opts = {}) {
      const q = new URLSearchParams()
      for (const [k, v] of Object.entries(params)) if (v !== undefined && v !== null) q.append(k, String(v))
      const qs = q.toString()
      const path = `/_dropshelf/connect/${encodeURIComponent(source)}/${encodeURIComponent(name)}${qs ? `?${qs}` : ''}`
      const res = await call('GET', path, undefined, opts.signal)
      return {
        ...res,
        /** the rows as objects: keyed by column name for a statement, the result itself for a tool call that answered with rows */
        objects() {
          if (!('result' in res)) return (res.rows || []).map((row) => Object.fromEntries(res.columns.map((c, i) => [c.name, row[i]])))
          const isRow = (v) => v !== null && typeof v === 'object' && !Array.isArray(v)
          if (Array.isArray(res.result) && res.result.every(isRow)) return res.result
          throw new TypeError('this tool call did not answer with a list of objects; read result instead')
        },
      }
    },
  }
}

const dropshelf = {
  /** the visitor: { id, email, name, picture?, avatarUrl, admin, canEdit } */
  me: (opts = {}) => call('GET', '/_dropshelf/me', undefined, opts.signal),
  /** { name, picture?, avatarUrl } per user id, cached for the page's lifetime; unknown ids are left out */
  async users(ids) {
    const missing = [...new Set(ids)].filter((id) => !people.has(id))
    for (let i = 0; i < missing.length; i += 100) {
      const got = await call('GET', `/_dropshelf/users?id=${missing.slice(i, i + 100).map(encodeURIComponent).join(',')}`)
      for (const [id, person] of Object.entries(got)) people.set(id, person)
    }
    const out = {}
    for (const id of ids) if (people.has(id)) out[id] = people.get(id)
    return out
  },
  db: { collection: (name) => new Collection(name) },
  assets,
  connect,
  /** the drop's effective limits and usage: { db?: { maxBytes, usedBytes }, assets?: { maxFileBytes, maxBytes, usedBytes } } */
  limits: (opts = {}) => call('GET', '/_dropshelf/limits', undefined, opts.signal),
}

export default dropshelf

// ---- realtime (design sections 8.1 and 8.5)

const streams = new Map()

function jitter(max) { return Math.floor(Math.random() * max) }

/**
 * openStream holds one EventSource per (collection, filter) for the page and fans its events out
 * to every subscriber. EventSource reconnects on its own after a dropped connection and resends
 * Last-Event-ID; it does not reconnect after a non-200 answer, so on a close the stream probes the
 * list route with the same filter to learn why: 401 is a lost credential and terminal, 400, 403 and
 * 404 are terminal too, anything else is retried with backoff. That reconnect is a new EventSource,
 * which knows no Last-Event-ID, so it names the last id the stream saw as ?since=: the server then
 * replays the gap or says reset, and a subscriber that already holds state is never left behind.
 * ready marks the stream armed; a listener that joins an armed stream is handed its ready too, since
 * live delivery was armed before it joined.
 */
function openStream(url, probeUrl) {
  let entry = streams.get(url)
  if (entry) return entry
  entry = { url, probeUrl, listeners: new Set(), source: null, backoff: 1000, stopped: false, timer: null, lastId: '', ready: false, readySeq: 0 }
  const emit = (fn, ...args) => { for (const l of entry.listeners) if (l[fn]) { try { l[fn](...args) } catch (e) { console.error(e) } } }
  const connect = () => {
    if (entry.stopped) return
    const target = entry.lastId ? `${url}${url.includes('?') ? '&' : '?'}since=${encodeURIComponent(entry.lastId)}` : url
    const es = new EventSource(target)
    entry.source = es
    const seen = (ev) => { if (ev.lastEventId) entry.lastId = ev.lastEventId }
    es.addEventListener('ready', (ev) => {
      seen(ev)
      entry.backoff = 1000
      entry.ready = true
      entry.readySeq = Number(ev.lastEventId) || 0
      emit('onReady', entry.readySeq)
    })
    es.addEventListener('change', (ev) => { seen(ev); emit('onChange', JSON.parse(ev.data)) })
    es.addEventListener('delete', (ev) => { seen(ev); emit('onDelete', JSON.parse(ev.data).id) })
    // A reset leaves the stream open and armed (a resume outside coverage is ready, then reset, then
    // live), so it does not unarm the entry; a stream that actually closes does, in onerror.
    es.addEventListener('reset', () => emit('onReset'))
    es.onerror = async () => {
      entry.ready = false // not armed again until the next ready
      if (entry.stopped || es.readyState !== EventSource.CLOSED) return // still reconnecting on its own
      try {
        await call('GET', probeUrl)
      } catch (err) {
        if (err instanceof DropshelfError && err.status === 401) { err.reason = 'unauthenticated'; emit('onError', err); stop(); return }
        if (err instanceof DropshelfError && [400, 403, 404].includes(err.status)) { err.reason = 'refused'; emit('onError', err); stop(); return }
        emit('onError', err)
      }
      entry.timer = setTimeout(() => { entry.timer = null; connect() }, entry.backoff)
      entry.backoff = Math.min(entry.backoff * 2, 30000)
    }
  }
  const stop = () => {
    entry.stopped = true
    if (entry.timer) clearTimeout(entry.timer)
    entry.source?.close()
    streams.delete(url)
  }
  entry.stop = stop
  connect()
  streams.set(url, entry)
  return entry
}

/**
 * subscribe delivers the collection's events. onChange receives a document's current state, onDelete
 * an id that may be unknown to the caller, onReset means re-list. Streams are shared per
 * (collection, filter) within the page. Returns a stop function.
 */
Collection.prototype.subscribe = function (opts = {}) {
  const q = query({ where: opts.where })
  const entry = openStream(`${this.base}/_events${q}`, `${this.base}${q ? q + '&' : '?'}limit=1`)
  const listener = { onReady: opts.onReady, onChange: opts.onChange, onDelete: opts.onDelete, onReset: opts.onReset, onError: opts.onError }
  entry.listeners.add(listener)
  if (entry.ready && listener.onReady) {
    // The stream is armed already and its ready went to the listeners before this one.
    const seq = entry.readySeq
    queueMicrotask(() => { if (entry.ready && entry.listeners.has(listener)) listener.onReady(seq) })
  }
  return () => {
    entry.listeners.delete(listener)
    if (entry.listeners.size === 0) entry.stop()
  }
}

// rank and compareValues are the server's order over JSON values (internal/docfilter): null or
// missing, then booleans, numbers, strings by code point, arrays and objects.
function rank(v) {
  if (v === null || v === undefined) return 0
  if (typeof v === 'boolean') return 1
  if (typeof v === 'number') return 2
  if (typeof v === 'string') return 3
  return Array.isArray(v) ? 4 : 5
}
function compareText(a, b) {
  const x = [...a], y = [...b]
  for (let i = 0; i < x.length && i < y.length; i++) {
    if (x[i] !== y[i]) return x[i].codePointAt(0) - y[i].codePointAt(0)
  }
  return x.length - y.length
}
function compareValues(a, b) {
  const r = rank(a) - rank(b)
  if (r !== 0 || rank(a) === 0) return r
  if (typeof a === 'string') return compareText(a, b)
  if (typeof a === 'object') return compareText(JSON.stringify(a), JSON.stringify(b))
  return a < b ? -1 : a > b ? 1 : 0
}

// ordered sorts documents as list does: by the field, then by id, both in the direction asked for.
// The two timestamps compare as times, since their text can differ in its fraction's length.
function ordered(docs, orderBy = 'createdAt', order = 'asc') {
  const time = orderBy === 'createdAt' || orderBy === 'updatedAt'
  const dir = order === 'desc' ? -1 : 1
  return docs.sort((a, b) => {
    let c = time ? Date.parse(a[orderBy]) - Date.parse(b[orderBy]) : 0
    if (!c) c = compareValues(a[orderBy], b[orderBy])
    return dir * (c || compareText(a.id, b.id))
  })
}

/**
 * sync keeps a collection converged (design section 8.5). Open the stream, buffer until ready, list
 * every page, apply the buffer by rev, then apply live events; on a reset, or when a reset lands
 * while the list is in flight, throw the state away and start over after a random pause.
 */
Collection.prototype.sync = function (opts) {
  const collection = this
  let items = new Map()
  let buffer = []
  let primed = false   // the first list has been applied
  let listing = false
  let stale = false
  let stop = null
  let stopped = false
  const apply = (ev) => {
    if (ev.type === 'delete') { items.delete(ev.id); return }
    const have = items.get(ev.doc.id)
    if (!have || have.rev < ev.doc.rev) items.set(ev.doc.id, ev.doc)
  }
  // A document that arrives after the first list takes its place in the order asked for: the Map
  // alone would put it last, whatever orderBy said.
  const emit = () => opts.onChange(ordered([...items.values()], opts.orderBy, opts.order))
  const restart = () => {
    if (stopped) return
    stop?.()
    stop = null
    setTimeout(start, jitter(10000))
  }
  const start = () => {
    if (stopped) return
    items = new Map(); buffer = []; primed = false; listing = false; stale = false
    stop = collection.subscribe({
      where: opts.where,
      onReady: async () => {
        if (primed || listing) return // a resumed stream keeps its state
        listing = true
        try {
          const all = await collection.all({ where: opts.where, orderBy: opts.orderBy, order: opts.order })
          if (stopped) return
          if (stale) { restart(); return }
          items = new Map(all.map((d) => [d.id, d]))
          for (const ev of buffer) apply(ev)
          buffer = []
          listing = false
          primed = true
          emit()
        } catch (err) {
          listing = false
          if (opts.onError) opts.onError(err)
          restart()
        }
      },
      onChange: (doc) => { if (primed) { apply({ type: 'change', doc }); emit() } else buffer.push({ type: 'change', doc }) },
      onDelete: (id) => { if (primed) { apply({ type: 'delete', id }); emit() } else buffer.push({ type: 'delete', id }) },
      onReset: () => { if (listing) stale = true; else restart() },
      onError: (err) => { if (opts.onError) opts.onError(err); if (err && (err.reason === 'unauthenticated' || err.reason === 'refused')) stopped = true },
    })
  }
  start()
  return () => { stopped = true; stop?.() }
}
