import { afterEach, describe, expect, test, vi } from 'vitest'
import { ApiError, UploadUnresolved, api, upload } from './client'

afterEach(() => vi.unstubAllGlobals())

describe('api', () => {
  test('sends JSON with the session cookie and parses the answer', async () => {
    const fetchMock = vi.fn(async () => new Response(JSON.stringify({ ok: true }), { status: 200 }))
    vi.stubGlobal('fetch', fetchMock)
    const out = await api<{ ok: boolean }>('/api/v1/x', { method: 'PATCH', body: { a: 1 } })
    expect(out).toEqual({ ok: true })
    const [path, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit]
    expect(path).toBe('/api/v1/x')
    expect(init.method).toBe('PATCH')
    expect(init.credentials).toBe('same-origin')
    expect((init.headers as Record<string, string>)['Content-Type']).toBe('application/json')
    expect(init.body).toBe('{"a":1}')
  })

  test('a read sends no body and no content type', async () => {
    const fetchMock = vi.fn(async () => new Response(JSON.stringify({ ok: true }), { status: 200 }))
    vi.stubGlobal('fetch', fetchMock)
    await api('/api/v1/me')
    const [, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit]
    expect(init.method).toBe('GET')
    expect(init.body).toBeUndefined()
    expect((init.headers as Record<string, string>)['Content-Type']).toBeUndefined()
  })

  // The server's CSRF rule refuses a POST, PUT or PATCH from a session unless it declares
  // application/json or application/zip (internal/auth/middleware.go), and it refuses it with a 415
  // whether or not there is anything to send. A POST with nothing to say is exactly what publishing
  // a version is, so the header is the method's and not the body's.
  test('a bodyless POST still declares application/json, which is the CSRF rule', async () => {
    const fetchMock = vi.fn(async () => new Response(JSON.stringify({ ok: true }), { status: 200 }))
    vi.stubGlobal('fetch', fetchMock)
    await api('/api/v1/sites/lunch/deploys/D/publish', { method: 'POST' })
    const [, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit]
    expect(init.method).toBe('POST')
    expect(init.body).toBeUndefined()
    expect((init.headers as Record<string, string>)['Content-Type']).toBe('application/json')
  })

  test('204 resolves to undefined', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => new Response(null, { status: 204 })))
    await expect(api('/api/v1/x', { method: 'DELETE' })).resolves.toBeUndefined()
  })

  test('problem+json becomes ApiError with the detail', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ type: 'about:blank', title: 'Slug taken', status: 409, detail: 'Another live site uses this name.' }), { status: 409, headers: { 'Content-Type': 'application/problem+json' } })))
    const err = await api('/api/v1/x').catch((e: unknown) => e)
    expect(err).toBeInstanceOf(ApiError)
    expect((err as ApiError).status).toBe(409)
    expect((err as ApiError).problem.detail).toBe('Another live site uses this name.')
    expect((err as ApiError).message).toBe('Slug taken: Another live site uses this name.')
  })

  test('a non-JSON error still becomes ApiError', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => new Response('<html>gateway</html>', { status: 502, statusText: 'Bad Gateway' })))
    const err = (await api('/api/v1/x').catch((e: unknown) => e)) as ApiError
    expect(err.status).toBe(502)
    expect(err.problem.title).toBe('Bad Gateway')
  })

  test('an outage answer keeps its 503 status, so a caller can tell it from a 401', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ type: 'about:blank', title: 'Service unavailable', status: 503, detail: 'The store could not be reached. Try again in a moment.' }), { status: 503, headers: { 'Content-Type': 'application/problem+json' } })))
    const err = (await api('/api/v1/me').catch((e: unknown) => e)) as ApiError
    expect(err.status).toBe(503)
    expect(err.problem.detail).toBe('The store could not be reached. Try again in a moment.')
  })

  test('an abort rejects with the fetch AbortError, not with ApiError', async () => {
    // The real fetch is used here: cancellation has to stay a DOMException for TanStack Query and
    // for the deploy flow, both of which recognise a cancelled request by name. The URL is absolute
    // only because the fetch behind jsdom rejects a relative one; nothing is sent, because an
    // aborted signal ends the request before it opens a connection.
    const ctl = new AbortController()
    ctl.abort()
    const err = (await api('http://127.0.0.1:1/api/v1/me', { signal: ctl.signal }).catch((e: unknown) => e)) as Error
    expect(err).not.toBeInstanceOf(ApiError)
    expect(err.name).toBe('AbortError')
  })
})

class FakeXHR {
  static last: FakeXHR | null = null
  method = ''
  url = ''
  headers: Record<string, string> = {}
  status = 0
  responseText = ''
  upload: { onprogress?: (e: { lengthComputable: boolean; loaded: number; total: number }) => void; onload?: () => void } = {}
  onload?: () => void
  onerror?: () => void
  onabort?: () => void
  aborted = false
  sent = false
  constructor() { FakeXHR.last = this }
  open(m: string, u: string) { this.method = m; this.url = u }
  setRequestHeader(k: string, v: string) { this.headers[k] = v }
  send(_body: Blob) { this.sent = true }
  abort() { this.aborted = true; this.onabort?.() }
}

describe('upload', () => {
  test('reports progress and resolves on 202', async () => {
    vi.stubGlobal('XMLHttpRequest', FakeXHR)
    const progress: number[] = []
    const p = upload({ path: '/api/v1/sites?slug=x', body: new Blob(['zip']), onProgress: (sent, total) => progress.push(sent / total) })
    const xhr = FakeXHR.last!
    expect(xhr.method).toBe('POST')
    expect(xhr.url).toBe('/api/v1/sites?slug=x')
    expect(xhr.headers['Content-Type']).toBe('application/zip')
    expect(xhr.sent).toBe(true)
    xhr.upload.onprogress!({ lengthComputable: true, loaded: 50, total: 100 })
    xhr.status = 202
    xhr.responseText = JSON.stringify({ deploy: { id: 'D', status: 'pending' }, site: { slug: 'x' } })
    xhr.onload!()
    const out = await p
    expect(out.deploy.id).toBe('D')
    expect(out.site.slug).toBe('x')
    expect(progress).toEqual([0.5])
  })

  test('a problem answer rejects with ApiError', async () => {
    vi.stubGlobal('XMLHttpRequest', FakeXHR)
    const p = upload({ path: '/api/v1/sites', body: new Blob(['zip']) })
    const xhr = FakeXHR.last!
    xhr.status = 413
    xhr.responseText = JSON.stringify({ title: 'Zip too large', status: 413, detail: 'The limit is 100 bytes.' })
    xhr.onload!()
    const err = (await p.catch((e: unknown) => e)) as ApiError
    expect(err).toBeInstanceOf(ApiError)
    expect(err.status).toBe(413)
    expect(err.problem.detail).toBe('The limit is 100 bytes.')
  })

  // A 202 is an acceptance whatever its body says, so an answer that cannot be parsed is not a
  // failure: the deploy exists, and only the id and the site that came with it are lost.
  test('an accepted answer that is not JSON is an acceptance with no detail, not an error', async () => {
    vi.stubGlobal('XMLHttpRequest', FakeXHR)
    const p = upload({ path: '/api/v1/sites', body: new Blob(['zip']) })
    const xhr = FakeXHR.last!
    xhr.status = 202
    xhr.responseText = '<html>accepted</html>'
    xhr.onload!()
    const err = (await p.catch((e: unknown) => e)) as UploadUnresolved
    expect(err).toBeInstanceOf(UploadUnresolved)
    expect(err).not.toBeInstanceOf(ApiError)
    expect(err.accepted).toBe(true)
    expect(err.message).toContain('could not be read')
  })

  // The other half of the same answer, and the one that used to get through: valid JSON that is not
  // a deploy. It resolved, and the flow then read a status off nothing and reported the type error
  // as a deploy that had failed, which put the unsafe retry back in front of the reader. Both halves
  // are one thing, an acceptance whose details are unknown.
  test.each([
    ['an empty object', '{}'],
    ['a proxy answering for itself', '{"status":"accepted"}'],
    ['an acceptance with no site', '{"deploy":{"id":"D","status":"pending"}}'],
    ['a deploy with no id', '{"deploy":{"status":"pending"},"site":{"slug":"x"}}'],
    ['a deploy with no status', '{"deploy":{"id":"D"},"site":{"slug":"x"}}'],
  ])('an accepted answer that is JSON but not a deploy is an acceptance with no detail: %s', async (_case, body) => {
    vi.stubGlobal('XMLHttpRequest', FakeXHR)
    const p = upload({ path: '/api/v1/sites', body: new Blob(['zip']) })
    const xhr = FakeXHR.last!
    xhr.status = 202
    xhr.responseText = body
    xhr.onload!()
    const err = (await p.catch((e: unknown) => e)) as UploadUnresolved
    expect(err).toBeInstanceOf(UploadUnresolved)
    expect(err.accepted).toBe(true)
    expect(err.message).toContain('could not be read')
  })

  // The check is what the flow steers by and not every field the server sends, so an acceptance that
  // carries a deploy to follow is followed even if something the cards only print is missing:
  // discarding it would leave a live deploy nobody can watch.
  test('an accepted answer with a deploy to follow resolves even without the site address', async () => {
    vi.stubGlobal('XMLHttpRequest', FakeXHR)
    const p = upload({ path: '/api/v1/sites', body: new Blob(['zip']) })
    const xhr = FakeXHR.last!
    xhr.status = 202
    xhr.responseText = JSON.stringify({ deploy: { id: 'D', status: 'pending' }, site: { slug: 'x' } })
    xhr.onload!()
    expect((await p).deploy.id).toBe('D')
  })

  // The server can take an upload and start publishing before the answer reaches the browser, so a
  // lost connection says nothing about whether a deploy exists. It used to say the upload did not
  // reach the server, which is a claim about the server this side cannot make.
  test('a lost connection is unresolved rather than a failure', async () => {
    vi.stubGlobal('XMLHttpRequest', FakeXHR)
    const p = upload({ path: '/api/v1/sites', body: new Blob(['zip']) })
    FakeXHR.last!.onerror!()
    const err = (await p.catch((e: unknown) => e)) as UploadUnresolved
    expect(err).toBeInstanceOf(UploadUnresolved)
    expect(err).not.toBeInstanceOf(ApiError)
    expect(err.accepted).toBe(false)
    expect(err.message).toContain('lost before its answer arrived')
  })

  test('abort part way through the body is a cancellation and aborts the request', async () => {
    vi.stubGlobal('XMLHttpRequest', FakeXHR)
    const ctl = new AbortController()
    const p = upload({ path: '/api/v1/sites', body: new Blob(['zip']), signal: ctl.signal })
    FakeXHR.last!.upload.onprogress!({ lengthComputable: true, loaded: 40, total: 100 })
    ctl.abort()
    const err = (await p.catch((e: unknown) => e)) as DOMException
    expect(err.name).toBe('AbortError')
    expect(err).not.toBeInstanceOf(UploadUnresolved)
    expect(FakeXHR.last!.aborted).toBe(true)
  })

  // Once the archive is out the server may already own the deploy, and Cancel cannot take that back:
  // there is no call that stops a deploy. So a cancel in that window is unresolved and not a
  // cancellation, which is the difference between the reader being told nothing happened and being
  // told to go and look.
  test('abort after the whole body was sent is unresolved, not a cancellation', async () => {
    vi.stubGlobal('XMLHttpRequest', FakeXHR)
    const ctl = new AbortController()
    const p = upload({ path: '/api/v1/sites', body: new Blob(['zip']), signal: ctl.signal })
    FakeXHR.last!.upload.onload!()
    ctl.abort()
    const err = (await p.catch((e: unknown) => e)) as UploadUnresolved
    expect(err).toBeInstanceOf(UploadUnresolved)
    expect(err.accepted).toBe(false)
    expect(err.message).toContain('after the whole archive had been sent')
    expect(FakeXHR.last!.aborted).toBe(true)
  })

  // The progress events are the other half of the same signal, for a browser that reports the last
  // chunk without firing load on the upload object.
  test('a final progress event counts as the body having been sent', async () => {
    vi.stubGlobal('XMLHttpRequest', FakeXHR)
    const ctl = new AbortController()
    const p = upload({ path: '/api/v1/sites', body: new Blob(['zip']), signal: ctl.signal })
    FakeXHR.last!.upload.onprogress!({ lengthComputable: true, loaded: 100, total: 100 })
    ctl.abort()
    expect((await p.catch((e: unknown) => e))).toBeInstanceOf(UploadUnresolved)
  })

  test('a signal that is already aborted sends nothing at all', async () => {
    vi.stubGlobal('XMLHttpRequest', FakeXHR)
    FakeXHR.last = null
    const ctl = new AbortController()
    ctl.abort()
    const settled = upload({ path: '/api/v1/sites', body: new Blob(['zip']), signal: ctl.signal }).catch((e: unknown) => e)
    // Asserted before the await, so a client that sends anyway fails here instead of timing out on a
    // promise that an abort event will never settle.
    expect(FakeXHR.last).toBeNull()
    expect(((await settled) as DOMException).name).toBe('AbortError')
  })
})
