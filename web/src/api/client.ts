import { isDeployAccepted } from './types'
import type { DeployAccepted, Problem } from './types'

/** ApiError carries the RFC 9457 body the server answered with. */
export class ApiError extends Error {
  readonly status: number
  readonly problem: Problem
  constructor(problem: Problem) {
    super(problem.detail ? `${problem.title}: ${problem.detail}` : problem.title)
    this.name = 'ApiError'
    this.status = problem.status
    this.problem = problem
  }
}

/**
 * detailOf is the one sentence a failed request leaves on screen. A problem document's detail is
 * written to be shown, so it wins over the title, and anything that is not an ApiError never reached
 * the server and says so in its own message. Every dialog and list that reports a refusal inline
 * uses this, rather than each of them unwrapping ApiError for itself.
 *
 * The shell's own whyNot in App.tsx is deliberately not this: it adds a sentence for a 503, because a
 * store the server cannot reach is worth saying differently on a screen that has nothing else on it.
 */
export function detailOf(error: Error | null | undefined): string {
  if (!error) return ''
  if (error instanceof ApiError) return error.problem.detail || error.problem.title
  return error.message
}

function problemFrom(text: string, status: number, statusText: string): Problem {
  try {
    const p = JSON.parse(text) as Partial<Problem>
    if (typeof p.title === 'string') {
      // A problem's own members (RFC 9457 section 3.2) travel with it: a refusal a client acts on, such as
      // Live version moved on, says more than its title and detail.
      return { ...p, type: p.type ?? 'about:blank', title: p.title, status: p.status ?? status, detail: p.detail, instance: p.instance, ...(Array.isArray(p.drops) ? { drops: p.drops } : {}) }
    }
  } catch {
    // not JSON: a proxy or gateway answered
  }
  return { type: 'about:blank', title: statusText || `HTTP ${status}`, status }
}

/**
 * problemOf reads a failed answer the same way api() and upload() read theirs. It exists for the one
 * request in this dashboard whose body is not JSON and not a zip, the avatar PUT: that request cannot
 * go through api(), and without this it would grow a second way of turning a refusal into a sentence,
 * which is how two screens end up reporting the same 413 differently.
 */
export async function problemOf(res: Response): Promise<Problem> {
  return problemFrom(await res.text(), res.status, res.statusText)
}

export type JsonInit = { method?: 'GET' | 'POST' | 'PUT' | 'PATCH' | 'DELETE'; body?: unknown; signal?: AbortSignal }

/**
 * api sends one JSON request with the session cookie and turns every non-2xx answer into ApiError.
 * The browser adds Origin on its own, which is what the server's CSRF rule checks.
 *
 * The other half of that rule is the media type, and it belongs to the method rather than to the
 * body. internal/auth/middleware.go refuses a POST, PUT or PATCH from a session whose Content-Type is
 * not application/json, application/zip, application/x-ndjson or an image type, and it does so whether or not there is anything to send,
 * so declaring it only when there is a body answers a bodyless POST with a 415. Publishing a version
 * is exactly such a request: the deploy is named in the path and there is nothing to put in a body.
 * Sending an empty JSON object instead would satisfy the rule and misdescribe the request, so the
 * header is set here, once, for the methods the middleware checks.
 *
 * DELETE is deliberately not one of them. RFC 9110 ties Content-Type to content, the middleware does
 * not check a DELETE, and this API has no route that reads a body off one, so declaring a type there
 * would describe something that is not being sent for no gain.
 *
 * A transport failure and a cancellation are left as they are: fetch rejects with a TypeError or an
 * AbortError DOMException, and both callers and TanStack Query recognise the latter by name.
 */
export async function api<T>(path: string, init: JsonInit = {}): Promise<T> {
  const headers: Record<string, string> = { Accept: 'application/json' }
  const method = init.method ?? 'GET'
  let body: string | undefined
  if (init.body !== undefined) body = JSON.stringify(init.body)
  if (method !== 'GET' && method !== 'DELETE') headers['Content-Type'] = 'application/json'
  const res = await fetch(path, { method, headers, body, credentials: 'same-origin', signal: init.signal })
  if (!res.ok) throw new ApiError(problemFrom(await res.text(), res.status, res.statusText))
  if (res.status === 204) return undefined as T
  return (await res.json()) as T
}

export type UploadOptions = { path: string; body: Blob; onProgress?: (sent: number, total: number) => void; signal?: AbortSignal }

/**
 * UploadUnresolved is an upload this browser cannot report the outcome of. The server can take an
 * upload and start publishing before the browser has read the 202, so the three ways of losing that
 * answer are all one thing: nothing here knows whether a deploy exists, and saying either that it
 * failed or that it was cancelled would be a claim about the server that the client cannot make.
 *
 * `accepted` separates the one case that is not in doubt. A 202 whose body could not be read is an
 * explicit acceptance: the server writes that status only after the rows are committed, so the deploy
 * exists and is being published, and what was lost is only the id and the drop that came with it.
 * Everything else, a transport failure and a cancel after the body was fully sent, leaves even that
 * open.
 *
 * A refusal is not this. A status the server chose, a 409 for a taken name or a 422 for a zip it
 * would not have, is an answer, and it stays an ApiError and a failure.
 */
export class UploadUnresolved extends Error {
  readonly accepted: boolean
  constructor(message: string, accepted: boolean) {
    super(message)
    this.name = 'UploadUnresolved'
    this.accepted = accepted
  }
}

/** upload posts a zip with XMLHttpRequest, the one browser API with upload progress. Cancel through signal. */
export function upload(opts: UploadOptions): Promise<DeployAccepted> {
  return new Promise((resolve, reject) => {
    // A signal that has already been aborted never fires the event, so without this an upload
    // cancelled a moment earlier would still be sent.
    if (opts.signal?.aborted) {
      reject(new DOMException('Upload cancelled', 'AbortError'))
      return
    }
    const xhr = new XMLHttpRequest()
    xhr.open('POST', opts.path)
    xhr.setRequestHeader('Content-Type', 'application/zip')
    xhr.setRequestHeader('Accept', 'application/json')
    // Whether the whole body reached the network, which is what decides whether a cancel is a
    // cancel. The server spools the entire archive before it creates a row, so a request cancelled
    // with bytes still to send cannot have been accepted, and that is the common cancel: a reader
    // who changed their mind part way through a large upload. Once the body is out, the server may
    // already own the deploy and the cancel says nothing about it.
    let bodySent = false
    xhr.upload.onprogress = (e) => {
      if (!e.lengthComputable) return
      if (e.loaded >= e.total) bodySent = true
      opts.onProgress?.(e.loaded, e.total)
    }
    // The upload object's own load event is the reliable half of the pair: it fires when the request
    // body has been transmitted in full, whatever progress events the browser chose to emit.
    xhr.upload.onload = () => {
      bodySent = true
    }
    xhr.onload = () => {
      if (xhr.status === 202) {
        // The deploy exists either way once the server has accepted it, so an answer that cannot be
        // read is reported rather than thrown out of the event handler, which would leave this
        // promise pending for the life of the page.
        //
        // Cannot be read is a question about the shape and not only about the syntax: a body of `{}`
        // is valid JSON and is not a deploy, and resolving it hands the flow an acceptance with
        // nothing in it, which the flow then reports as a deploy that failed. Both halves of that
        // answer, the one that is not JSON and the one that is JSON but not a deploy, are the same
        // thing: an acceptance whose details are unknown.
        let body: unknown
        try {
          body = JSON.parse(xhr.responseText)
        } catch {
          body = null
        }
        if (isDeployAccepted(body)) resolve(body)
        else reject(new UploadUnresolved('The server accepted the upload, and its answer could not be read.', true))
        return
      }
      reject(new ApiError(problemFrom(xhr.responseText, xhr.status, xhr.statusText)))
    }
    xhr.onerror = () =>
      reject(new UploadUnresolved('The connection to the server was lost before its answer arrived.', false))
    xhr.onabort = () =>
      reject(
        bodySent
          ? new UploadUnresolved('The upload was cancelled after the whole archive had been sent.', false)
          : new DOMException('Upload cancelled', 'AbortError'),
      )
    opts.signal?.addEventListener('abort', () => xhr.abort(), { once: true })
    xhr.send(opts.body)
  })
}

/** LiveMoved is a refused publish (design 2026-11-11 section 6.6): what was published since, and which files. */
export type LiveMoved = {
  live: { deploy: string; version: number; by: string; at: string; note?: string }
  root?: string
  changed: { path: string; change: 'added' | 'modified' | 'removed' }[]
  yours: string[]
  rootGone?: boolean
}

/** liveMovedOf is the refusal in e when e is a 409 Live version moved on, and null otherwise. */
export function liveMovedOf(e: unknown): LiveMoved | null {
  if (!(e instanceof ApiError) || e.status !== 409) return null
  const p = e.problem as unknown as Partial<LiveMoved> & { title?: string }
  if (p.title !== 'Live version moved on' || !p.live) return null
  return { live: p.live, root: p.root, changed: p.changed ?? [], yours: p.yours ?? [], rootGone: p.rootGone }
}
