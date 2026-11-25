import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'
// The module the drop hosts serve; imported from the Go tree so one file is tested and shipped.
import dropshelf, { DropshelfError } from '../../../internal/serve/platform_runtime/dropshelf.js'
import type { CallResult } from '../../../internal/serve/platform_runtime/dropshelf.js'

type Listener = (ev: MessageEvent) => void

/** FakeSource stands in for EventSource: the test emits events and errors on it. */
class FakeSource {
  static instances: FakeSource[] = []
  static CLOSED = 2
  readyState = 0
  listeners = new Map<string, Listener[]>()
  onerror: ((ev: Event) => void) | null = null
  closed = false
  url: string
  constructor(url: string) { this.url = url; FakeSource.instances.push(this) }
  addEventListener(type: string, fn: Listener) { this.listeners.set(type, [...(this.listeners.get(type) ?? []), fn]) }
  close() { this.closed = true; this.readyState = 2 }
  emit(type: string, data: unknown, id?: string) { for (const fn of this.listeners.get(type) ?? []) fn({ data: JSON.stringify(data), lastEventId: id ?? '' } as MessageEvent) }
  fail() { this.readyState = 2; this.onerror?.(new Event('error')) }
}

const doc = (id: string, rev: number, place = 'Taco Truck') => ({ id, rev, place, createdBy: 'U', updatedBy: 'U', createdAt: 't', updatedAt: 't' })

let responses: Array<(url: string, init?: RequestInit) => Response | undefined>
// The module keeps one stream per (collection, filter) for the page, so every test stops what it
// started or the next test would find its stream still open.
let stops: Array<() => void>
/** flush settles the pending promises (the fake fetch and what awaits it) without moving the clock. */
const flush = () => vi.advanceTimersByTimeAsync(0)
function respond(fn: (url: string, init?: RequestInit) => Response | undefined) { responses.push(fn) }
function json(body: unknown, status = 200) { return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': status >= 400 ? 'application/problem+json' : 'application/json' } }) }

beforeEach(() => {
  responses = []
  stops = []
  FakeSource.instances = []
  vi.stubGlobal('EventSource', FakeSource)
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = String(input)
    for (const r of responses) { const res = r(url, init); if (res) return res }
    throw new Error(`unexpected fetch ${init?.method ?? 'GET'} ${url}`)
  }))
  vi.useFakeTimers()
})
afterEach(() => { for (const stop of stops) stop(); vi.unstubAllGlobals(); vi.useRealTimers() })

describe('crud', () => {
  test('sends JSON with the drop cookie and throws DropshelfError on a problem', async () => {
    const calls: Array<[string, RequestInit | undefined]> = []
    respond((url, init) => { calls.push([url, init]); return url.endsWith('/votes') ? json(doc('a', 1), 201) : json({ title: 'Forbidden', detail: 'no', status: 403 }, 403) })
    const votes = dropshelf.db.collection('votes')
    const created = await votes.create({ place: 'Taco Truck' })
    expect(created.id).toBe('a')
    expect(calls[0][0]).toBe('/_dropshelf/db/votes')
    expect(calls[0][1]?.credentials).toBe('same-origin')
    expect(new Headers(calls[0][1]?.headers).get('Content-Type')).toBe('application/json')
    await expect(votes.patch('a', { x: 1 })).rejects.toBeInstanceOf(DropshelfError)
    expect(() => dropshelf.db.collection('_x')).toThrow()
  })
  test('list encodes where, and all() follows next', async () => {
    const urls: string[] = []
    respond((url) => { urls.push(url); return url.includes('after=c1') ? json({ items: [doc('b', 1)], next: null }) : json({ items: [doc('a', 1)], next: 'c1' }) })
    const items = await dropshelf.db.collection('votes').all({ where: [['place', 'eq', 'Taco Truck'], ['score', 'gte', 3]], orderBy: 'score', order: 'desc' })
    expect(items.map((d) => d.id)).toEqual(['a', 'b'])
    // A string travels as JSON, so one that looks like a number, a boolean or null stays a string.
    expect(urls[0]).toContain('where=place%3Aeq%3A%22Taco+Truck%22')
    expect(urls[0]).toContain('where=score%3Agte%3A3')
    expect(urls[0]).toContain('orderBy=score&order=desc')
  })
  test('a string filter value is sent as a JSON string; a bare time on the two timestamp columns', async () => {
    const urls: string[] = []
    respond((url) => { urls.push(url); return json({ items: [], next: null }) })
    await dropshelf.db.collection('votes').list({
      where: [['zip', 'eq', '12345'], ['flag', 'eq', 'true'], ['open', 'eq', true], ['score', 'gte', 3], ['tag', 'in', ['a', 'b']], ['createdBy', 'eq', '01J8'], ['createdAt', 'gte', '2026-09-29T10:00:00Z']],
    })
    expect(new URL(urls[0], 'https://lunch.drop.example.com').searchParams.getAll('where')).toEqual([
      'zip:eq:"12345"', 'flag:eq:"true"', 'open:eq:true', 'score:gte:3', 'tag:in:["a","b"]', 'createdBy:eq:"01J8"',
      // The server refuses a quoted time.
      'createdAt:gte:2026-09-29T10:00:00Z',
    ])
  })
})

describe('sync', () => {
  test('buffers events until the list lands and applies them by rev', async () => {
    const lists: string[] = []
    respond((url) => { if (url.startsWith('/_dropshelf/db/votes?')) { lists.push(url); return json({ items: [doc('a', 5), doc('b', 6)], next: null }) } })
    const seen: string[][] = []
    const stop = dropshelf.db.collection('votes').sync({ onChange: (items) => seen.push(items.map((d) => `${d.id}:${d.rev}`).sort()) })
    const src = FakeSource.instances[0]
    expect(src.url).toBe('/_dropshelf/db/votes/_events')
    // A write lands before ready: buffered.
    src.emit('change', doc('c', 3), '3')
    src.emit('ready', {}, '6')
    await flush()
    // A write during the list, older than what the list holds: dropped by rev. A newer one wins.
    src.emit('change', doc('a', 4), '4')
    src.emit('change', doc('b', 7), '7')
    src.emit('delete', { id: 'c' }, '8')
    await flush()
    expect(lists).toHaveLength(1)
    expect(seen.at(-1)).toEqual(['a:5', 'b:7'])
    stop()
    expect(src.closed).toBe(true)
  })
  test('a document that arrives later takes its place in the order asked for', async () => {
    const at = (id: string, rev: number, createdAt: string, score?: number) => ({ ...doc(id, rev), createdAt, score })
    respond((url) => url.startsWith('/_dropshelf/db/photos?') ? json({ items: [at('b', 2, '2026-11-24T10:00:02Z', 5), at('a', 1, '2026-11-24T10:00:01Z', 9)], next: null }) : undefined)
    const seen: string[][] = []
    stops.push(dropshelf.db.collection('photos').sync({ orderBy: 'createdAt', order: 'desc', onChange: (items) => seen.push(items.map((d) => d.id)) }))
    FakeSource.instances[0].emit('ready', {})
    await flush()
    expect(seen.at(-1)).toEqual(['b', 'a'])
    // The newest comes first, as the first list had it, and a fraction of a second still counts.
    FakeSource.instances[0].emit('change', at('c', 3, '2026-11-24T10:00:02.5Z', 7), '3')
    expect(seen.at(-1)).toEqual(['c', 'b', 'a'])

    // By a field of the document, with a missing value before every number, and ties by id.
    respond((url) => url.startsWith('/_dropshelf/db/scores?') ? json({ items: [at('y', 4, 't', 5), at('x', 5, 't', 9)], next: null }) : undefined)
    const byScore: string[][] = []
    stops.push(dropshelf.db.collection('scores').sync({ orderBy: 'score', onChange: (items) => byScore.push(items.map((d) => d.id)) }))
    FakeSource.instances[1].emit('ready', {})
    await flush()
    FakeSource.instances[1].emit('change', at('w', 6, 't', 5), '6')
    FakeSource.instances[1].emit('change', at('z', 7, 't'), '7')
    expect(byScore.at(-1)).toEqual(['z', 'w', 'y', 'x'])
  })

  test('a reset during the list discards it and starts over with jitter', async () => {
    let n = 0
    respond((url) => { if (url.startsWith('/_dropshelf/db/votes?')) { n++; return json({ items: [doc('a', n)], next: null }) } })
    const seen: number[][] = []
    stops.push(dropshelf.db.collection('votes').sync({ onChange: (items) => seen.push(items.map((d) => d.rev)) }))
    const first = FakeSource.instances[0]
    first.emit('ready', {}, '1')
    first.emit('reset', {}) // arrives while the list is in flight
    await flush()
    expect(seen).toEqual([]) // the stale list was never applied
    expect(first.closed).toBe(true)
    await vi.advanceTimersByTimeAsync(10_000)
    const second = FakeSource.instances[1]
    second.emit('ready', {}, '2')
    await flush()
    expect(n).toBe(2)
    expect(seen).toEqual([[2]])
  })
  test('a ready after the browser reconnected does not re-list; a reset does', async () => {
    let n = 0
    respond((url) => { if (url.startsWith('/_dropshelf/db/votes?')) { n++; return json({ items: [], next: null }) } })
    stops.push(dropshelf.db.collection('votes').sync({ onChange: () => {} }))
    const src = FakeSource.instances[0]
    src.emit('ready', {}, '1')
    await flush()
    src.emit('ready', {}, '1') // EventSource resumed with Last-Event-ID
    await flush()
    expect(n).toBe(1)
    src.emit('reset', {})
    await vi.advanceTimersByTimeAsync(10_000)
    FakeSource.instances[1].emit('ready', {}, '1')
    await flush()
    expect(n).toBe(2)
  })
  test('a closed stream probes; 401 is terminal, 503 retries', async () => {
    let probe = 503
    respond((url) => { if (url.startsWith('/_dropshelf/db/votes?')) return json({ title: 'x', status: probe }, probe) })
    const errors: DropshelfError[] = []
    stops.push(dropshelf.db.collection('votes').sync({ onChange: () => {}, onError: (e) => errors.push(e as DropshelfError) }))
    FakeSource.instances[0].fail()
    await flush()
    await vi.advanceTimersByTimeAsync(1_000)
    expect(FakeSource.instances).toHaveLength(2)
    probe = 401
    FakeSource.instances[1].fail()
    await flush()
    await vi.advanceTimersByTimeAsync(30_000)
    expect(FakeSource.instances).toHaveLength(2)
    expect(errors.at(-1)?.reason).toBe('unauthenticated')
  })
  test('the wrapper reconnects from the last event it saw, so the gap is replayed or reset', async () => {
    respond((url) => { if (url.startsWith('/_dropshelf/db/votes?')) return json({ items: [], next: null }) })
    stops.push(dropshelf.db.collection('votes').sync({ onChange: () => {} }))
    const src = FakeSource.instances[0]
    src.emit('ready', {}, '6')
    await flush()
    src.emit('change', doc('a', 7), '7')
    src.fail() // a non-200 answer: EventSource gives up, the wrapper probes (200) and reconnects
    await flush()
    await vi.advanceTimersByTimeAsync(1_000)
    expect(FakeSource.instances).toHaveLength(2)
    expect(FakeSource.instances[1].url).toBe('/_dropshelf/db/votes/_events?since=7')
  })
  test('a sync that joins a stream already armed loads too', async () => {
    let lists = 0
    respond((url) => { if (url.startsWith('/_dropshelf/db/votes?')) { lists++; return json({ items: [doc('a', 1)], next: null }) } })
    const first: string[][] = []
    const second: string[][] = []
    const votes = dropshelf.db.collection('votes')
    stops.push(votes.sync({ onChange: (items) => first.push(items.map((d) => d.id)) }))
    FakeSource.instances[0].emit('ready', {}, '1')
    await flush()
    stops.push(votes.sync({ onChange: (items) => second.push(items.map((d) => d.id)) }))
    await flush()
    expect(FakeSource.instances).toHaveLength(1)
    expect(lists).toBe(2)
    expect(first).toEqual([['a']])
    expect(second).toEqual([['a']])
  })
  test('a sync that rejoins a live stream after a resume-time reset loads again', async () => {
    let lists = 0
    respond((url) => { if (url.startsWith('/_dropshelf/db/votes?')) { lists++; return json({ items: [doc('a', lists)], next: null }) } })
    const seen: number[][] = []
    const votes = dropshelf.db.collection('votes')
    stops.push(votes.subscribe({})) // another listener keeps the shared stream open
    stops.push(votes.sync({ onChange: (items) => seen.push(items.map((d) => d.rev)) }))
    const src = FakeSource.instances[0]
    src.emit('ready', {}, '1')
    await flush()
    // A resume outside coverage: ready, then reset, on a stream that stays open and live.
    src.emit('ready', {}, '9')
    src.emit('reset', {})
    await vi.advanceTimersByTimeAsync(10_000)
    await flush()
    expect(FakeSource.instances).toHaveLength(1)
    expect(lists).toBe(2)
    expect(seen.at(-1)).toEqual([2])
  })
  test('two subscribers with one filter share one stream', () => {
    const votes = dropshelf.db.collection('votes')
    const a = votes.subscribe({ where: [['place', 'eq', 'x']] })
    const b = votes.subscribe({ where: [['place', 'eq', 'x']] })
    const c = votes.subscribe({})
    expect(FakeSource.instances).toHaveLength(2)
    a(); b()
    expect(FakeSource.instances[0].closed).toBe(true)
    c()
  })
})

/** FakeXHR stands in for XMLHttpRequest: the test reads what was sent and answers it. */
class FakeXHR {
  static last: FakeXHR | null = null
  method = ''
  url = ''
  headers: Record<string, string> = {}
  body: unknown = null
  status = 0
  statusText = ''
  responseText = ''
  withCredentials = false
  aborted = false
  upload: { onprogress: ((e: { lengthComputable: boolean; loaded: number; total: number }) => void) | null } = { onprogress: null }
  onload: (() => void) | null = null
  onerror: (() => void) | null = null
  onabort: (() => void) | null = null
  sent = false
  constructor() { FakeXHR.last = this }
  open(method: string, url: string) { this.method = method; this.url = url }
  setRequestHeader(k: string, v: string) { this.headers[k] = v }
  send(body: unknown) { this.body = body; this.sent = true }
  abort() { this.aborted = true; this.onabort?.() }
  answer(status: number, body: unknown) { this.status = status; this.responseText = typeof body === 'string' ? body : JSON.stringify(body); this.onload?.() }
}

const fileRepr = (id: string) => ({ id, url: `/_dropshelf/assets/${id}`, name: 'a b.png', type: 'image/png', size: 3, createdBy: 'U', createdAt: 't' })

describe('assets', () => {
  test('upload sends the file as the body, its name encoded in a header', async () => {
    const calls: Array<[string, RequestInit | undefined]> = []
    respond((url, init) => { calls.push([url, init]); return json(fileRepr('f1'), 201) })
    const file = new File(['abc'], 'a b.png', { type: 'image/png' })
    const got = await dropshelf.assets.upload(file)
    expect(got.url).toBe('/_dropshelf/assets/f1')
    const [url, init] = calls.filter(([u]) => u !== '/_dropshelf/limits')[0]
    expect(url).toBe('/_dropshelf/assets')
    expect(init?.method).toBe('POST')
    expect(init?.credentials).toBe('same-origin')
    expect(init?.body).toBe(file)
    const h = new Headers(init?.headers)
    expect(h.get('Content-Type')).toBe('image/png')
    expect(h.get('X-Dropshelf-Filename')).toBe('a%20b.png')
  })

  test('a blob without a type or a name goes as octet-stream named file, or by the given name', async () => {
    const calls: Array<RequestInit | undefined> = []
    respond((_url, init) => { if (init?.method === 'POST') calls.push(init); return json(fileRepr('f1'), 201) })
    await dropshelf.assets.upload(new Blob(['x']))
    await dropshelf.assets.upload(new Blob(['x']), { name: 'notes.txt' })
    expect(new Headers(calls[0]?.headers).get('Content-Type')).toBe('application/octet-stream')
    expect(new Headers(calls[0]?.headers).get('X-Dropshelf-Filename')).toBe('file')
    expect(new Headers(calls[1]?.headers).get('X-Dropshelf-Filename')).toBe('notes.txt')
  })

  test('a refused upload throws DropshelfError with the status', async () => {
    respond(() => json({ title: 'Quota full', detail: 'full', status: 507 }, 507))
    const err = await dropshelf.assets.upload(new Blob(['x'])).catch((e) => e)
    expect(err).toBeInstanceOf(DropshelfError)
    expect(err.status).toBe(507)
    expect(err.detail).toBe('full')
  })

  test('onProgress uploads through XMLHttpRequest and reports the fraction sent', async () => {
    vi.stubGlobal('XMLHttpRequest', FakeXHR)
    const seen: number[] = []
    const file = new File(['abc'], 'r.mp3', { type: 'audio/mpeg' })
    const p = dropshelf.assets.upload(file, { onProgress: (f: number) => seen.push(f) })
    await flush() // the limits read and the slot come first
    const xhr = FakeXHR.last!
    expect([xhr.method, xhr.url, xhr.body]).toEqual(['POST', '/_dropshelf/assets', file])
    expect(xhr.headers['Content-Type']).toBe('audio/mpeg')
    expect(xhr.headers['X-Dropshelf-Filename']).toBe('r.mp3')
    xhr.upload.onprogress?.({ lengthComputable: true, loaded: 1, total: 4 })
    xhr.answer(201, fileRepr('f2'))
    expect((await p).id).toBe('f2')
    expect(seen).toEqual([0.25])

    const refused = dropshelf.assets.upload(file, { onProgress: () => {} })
    await flush()
    FakeXHR.last!.answer(413, { title: 'File too large', status: 413 })
    await expect(refused).rejects.toMatchObject({ status: 413, title: 'File too large' })

    const ctl = new AbortController()
    const aborted = dropshelf.assets.upload(file, { onProgress: () => {}, signal: ctl.signal })
    await flush()
    const x = FakeXHR.last!
    ctl.abort()
    expect(x.aborted).toBe(true)
    await expect(aborted).rejects.toMatchObject({ name: 'AbortError' })

    FakeXHR.last = null
    await expect(dropshelf.assets.upload(file, { onProgress: () => {}, signal: ctl.signal })).rejects.toMatchObject({ name: 'AbortError' })
    expect((FakeXHR.last as FakeXHR | null)?.sent ?? false).toBe(false)

    const garbled = dropshelf.assets.upload(file, { onProgress: () => {} })
    await flush()
    FakeXHR.last!.answer(201, '<html>proxy</html>')
    await expect(garbled).rejects.toBeInstanceOf(DropshelfError)
  })

  test('the fetch path rejects a non-JSON answer with DropshelfError, and an abort with AbortError', async () => {
    respond((_url, init) => {
      if (init?.signal?.aborted) throw new DOMException('Aborted', 'AbortError')
      return new Response('<html>proxy</html>', { status: 201 })
    })
    await expect(dropshelf.assets.upload(new Blob(['x']))).rejects.toBeInstanceOf(DropshelfError)
    const ctl = new AbortController()
    ctl.abort()
    await expect(dropshelf.assets.upload(new Blob(['x']), { signal: ctl.signal })).rejects.toMatchObject({ name: 'AbortError' })
  })

  test('a name that cannot be encoded is sent as file', async () => {
    const calls: Array<RequestInit | undefined> = []
    respond((_url, init) => { if (init?.method === 'POST') calls.push(init); return json(fileRepr('f1'), 201) })
    await expect(dropshelf.assets.upload(new Blob(['x']), { name: 'bad\uD800' })).resolves.toMatchObject({ id: 'f1' })
    expect(new Headers(calls[0]?.headers).get('X-Dropshelf-Filename')).toBe('file')
  })

  test('list, all, info, delete, url and limits', async () => {
    const urls: string[] = []
    respond((url, init) => {
      urls.push(`${init?.method ?? 'GET'} ${url}`)
      if (url.startsWith('/_dropshelf/assets?')) {
        return url.includes('after=p2') ? json({ items: [fileRepr('f3')], next: null }) : json({ items: [fileRepr('f1'), fileRepr('f2')], next: 'p2' })
      }
      if (url.endsWith('/info')) return json(fileRepr('f1'))
      if (init?.method === 'DELETE') return new Response(null, { status: 204 })
      if (url === '/_dropshelf/limits') return json({ assets: { maxFileBytes: 1, maxBytes: 2, usedBytes: 0 } })
      return undefined
    })
    const page = await dropshelf.assets.list({ createdBy: 'U', limit: 2 })
    expect(page.next).toBe('p2')
    expect(urls[0]).toBe('GET /_dropshelf/assets?createdBy=U&limit=2')
    const all = await dropshelf.assets.all({ createdBy: 'U' })
    expect(all.map((f: { id: string }) => f.id)).toEqual(['f1', 'f2', 'f3'])
    expect(urls.slice(1)).toEqual(['GET /_dropshelf/assets?createdBy=U&limit=100', 'GET /_dropshelf/assets?createdBy=U&limit=100&after=p2'])
    expect((await dropshelf.assets.info('f1')).id).toBe('f1')
    expect(await dropshelf.assets.delete('f/1')).toBeNull()
    expect(urls.at(-1)).toBe('DELETE /_dropshelf/assets/f%2F1')
    expect(dropshelf.assets.url('f1')).toBe('/_dropshelf/assets/f1')
    expect(await dropshelf.limits()).toEqual({ assets: { maxFileBytes: 1, maxBytes: 2, usedBytes: 0 } })
  })
})

// Firefox and WebKit report a refusal answered before the body is read as a network error once the
// body is large, so the module checks what it can first and names the cause after a failure.
describe('asset limits in the client', () => {
  const limitsOf = (assets: { maxFileBytes: number; maxBytes: number; usedBytes: number }) => json({ assets })

  test('a file over the drop\'s largest file is refused before a byte is sent', async () => {
    const posts: string[] = []
    respond((url, init) => {
      if (url === '/_dropshelf/limits') return limitsOf({ maxFileBytes: 2, maxBytes: 100, usedBytes: 0 })
      if (init?.method === 'POST') { posts.push(url); return json(fileRepr('f1'), 201) }
      return undefined
    })
    const err = await dropshelf.assets.upload(new Blob(['abc'])).catch((e) => e)
    expect(err).toBeInstanceOf(DropshelfError)
    expect(err.status).toBe(413)
    expect(err.detail).toContain('2 bytes')
    expect(posts).toEqual([])
  })

  test('a file that would overfill the drop is refused before a byte is sent', async () => {
    const posts: string[] = []
    respond((url, init) => {
      if (url === '/_dropshelf/limits') return limitsOf({ maxFileBytes: 10, maxBytes: 100, usedBytes: 98 })
      if (init?.method === 'POST') { posts.push(url); return json(fileRepr('f1'), 201) }
      return undefined
    })
    const err = await dropshelf.assets.upload(new Blob(['abc'])).catch((e) => e)
    expect(err).toMatchObject({ status: 507, title: 'Quota full' })
    expect(posts).toEqual([])
  })

  test('a page sends at most two uploads at once; the third waits for one to finish', async () => {
    const pending: Array<() => void> = []
    let inFlight = 0
    let most = 0
    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input)
      if (url === '/_dropshelf/limits') return limitsOf({ maxFileBytes: 10, maxBytes: 100, usedBytes: 0 })
      inFlight++
      most = Math.max(most, inFlight)
      await new Promise<void>((r) => pending.push(r))
      inFlight--
      return json(fileRepr(`f${init?.method}`), 201)
    }))
    const all = [1, 2, 3].map(() => dropshelf.assets.upload(new Blob(['x'])))
    await flush()
    expect(inFlight).toBe(2)
    pending.shift()!()
    await flush()
    expect(inFlight).toBe(2)
    while (pending.length) { pending.shift()!(); await flush() }
    await Promise.all(all)
    expect(most).toBe(2)
  })

  test('a network error names the limit it ran into when the limits now explain it', async () => {
    let calls = 0
    respond((url, init) => {
      if (url === '/_dropshelf/limits') {
        calls++
        // Room before the upload; full after it, as a parallel upload from another tab left it.
        return limitsOf({ maxFileBytes: 10, maxBytes: 100, usedBytes: calls === 1 ? 0 : 99 })
      }
      if (init?.method === 'POST') throw new TypeError('NetworkError when attempting to fetch resource.')
      return undefined
    })
    await expect(dropshelf.assets.upload(new Blob(['abc']))).rejects.toMatchObject({ status: 507 })
  })

  test('a network error the limits do not explain stays a network error', async () => {
    respond((url, init) => {
      if (url === '/_dropshelf/limits') return limitsOf({ maxFileBytes: 10, maxBytes: 100, usedBytes: 0 })
      if (init?.method === 'POST') throw new TypeError('Failed to fetch')
      return undefined
    })
    await expect(dropshelf.assets.upload(new Blob(['abc']))).rejects.toBeInstanceOf(TypeError)
  })
})

describe('connect', () => {
  test('run sends the parameters in the query string and objects() zips columns and rows', async () => {
    const calls: Array<[string, RequestInit | undefined]> = []
    respond((url, init) => {
      calls.push([url, init])
      return json({ columns: [{ name: 'day', type: 'date' }, { name: 'n', type: 'int' }], rows: [['2026-10-01', 3], ['2026-10-02', 5]], fetchedAt: 'f', cachedUntil: 'c' })
    })
    const controller = new AbortController()
    const res = await dropshelf.connect('sales').run('daily signups', { from: '2026-10-01', channel: 'web', n: 3, ok: true }, { signal: controller.signal })
    expect(calls[0][0]).toBe('/_dropshelf/connect/sales/daily%20signups?from=2026-10-01&channel=web&n=3&ok=true')
    expect(calls[0][1]?.signal).toBe(controller.signal)
    expect(calls[0][1]?.credentials).toBe('same-origin')
    expect(res.rows).toHaveLength(2)
    expect(res.fetchedAt).toBe('f')
    expect(res.cachedUntil).toBe('c')
    expect(res.objects()).toEqual([{ day: '2026-10-01', n: 3 }, { day: '2026-10-02', n: 5 }])
  })
  test('run without parameters has no query string, and a refusal is an DropshelfError', async () => {
    const urls: string[] = []
    respond((url) => { urls.push(url); return json({ title: 'Waiting for approval', detail: 'Query q is waiting for approval by an admin.', status: 403 }, 403) })
    const err = await dropshelf.connect('sales').run('q').catch((e) => e)
    expect(urls[0]).toBe('/_dropshelf/connect/sales/q')
    expect(err).toBeInstanceOf(DropshelfError)
    expect(err.status).toBe(403)
    expect(err.detail).toContain('waiting for approval')
  })
  test('a tool call answers with result and whose access ran it, and objects() is the result when it is rows', async () => {
    respond(() => json({ result: [{ day: '2026-11-01', sales: 12 }, { day: '2026-11-02', sales: 7 }], access: 'author', fetchedAt: 'f', cachedUntil: 'c' }))
    const res = await dropshelf.connect('company-mcp').run<CallResult>('by_day', { day: '2026-11-01' })
    expect(res.access).toBe('author')
    expect(res.result).toHaveLength(2)
    expect(res.objects()).toEqual([{ day: '2026-11-01', sales: 12 }, { day: '2026-11-02', sales: 7 }])
  })
  test('objects() says so when a tool call did not answer with rows', async () => {
    respond(() => json({ result: { total: 19 }, access: 'author', fetchedAt: 'f', cachedUntil: 'c' }))
    const res = await dropshelf.connect('company-mcp').run<CallResult>('total')
    expect(res.result).toEqual({ total: 19 })
    expect(() => res.objects()).toThrow(TypeError)
    respond(() => json({ result: [1, 2], access: 'author', fetchedAt: 'f', cachedUntil: 'c' }))
    const list = await dropshelf.connect('company-mcp').run('numbers')
    expect(() => list.objects()).toThrow(TypeError)
  })
  test('a refusal carries the code a page branches on', async () => {
    respond(() => json({ title: 'Query blocked', detail: 'Query q is blocked.', status: 403, code: 'blocked' }, 403))
    const err = await dropshelf.connect('company-mcp').run('q').catch((e) => e)
    expect(err).toBeInstanceOf(DropshelfError)
    expect(err.code).toBe('blocked')
  })
  test('a refusal without a code has an empty one', async () => {
    respond(() => json({ title: 'Not found', status: 404 }, 404))
    const plain = await dropshelf.connect('company-mcp').run('q').catch((e) => e)
    expect(plain.code).toBe('')
  })
  test('a parameter left undefined is not sent', async () => {
    const urls: string[] = []
    respond((url) => { urls.push(url); return json({ columns: [], rows: [] }) })
    await dropshelf.connect('s').run('q', { a: 'x', b: undefined, c: null })
    expect(urls[0]).toBe('/_dropshelf/connect/s/q?a=x')
  })
})
