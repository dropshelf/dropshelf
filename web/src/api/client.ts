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
      return { type: p.type ?? 'about:blank', title: p.title, status: p.status ?? status, detail: p.detail, instance: p.instance }
    }
  } catch {
    // not JSON: a proxy or gateway answered
  }
  return { type: 'about:blank', title: statusText || `HTTP ${status}`, status }
}

export type JsonInit = { method?: 'GET' | 'POST' | 'PATCH' | 'DELETE'; body?: unknown; signal?: AbortSignal }

/**
 * api sends one JSON request with the session cookie and turns every non-2xx answer into ApiError.
 * The browser adds Origin on its own, which is what the server's CSRF rule checks.
 *
 * A transport failure and a cancellation are left as they are: fetch rejects with a TypeError or an
 * AbortError DOMException, and both callers and TanStack Query recognise the latter by name.
 */
export async function api<T>(path: string, init: JsonInit = {}): Promise<T> {
  const headers: Record<string, string> = { Accept: 'application/json' }
  let body: string | undefined
  if (init.body !== undefined) {
    headers['Content-Type'] = 'application/json'
    body = JSON.stringify(init.body)
  }
  const res = await fetch(path, { method: init.method ?? 'GET', headers, body, credentials: 'same-origin', signal: init.signal })
  if (!res.ok) throw new ApiError(problemFrom(await res.text(), res.status, res.statusText))
  if (res.status === 204) return undefined as T
  return (await res.json()) as T
}

export type UploadOptions = { path: string; body: Blob; onProgress?: (sent: number, total: number) => void; signal?: AbortSignal }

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
    xhr.upload.onprogress = (e) => {
      if (e.lengthComputable) opts.onProgress?.(e.loaded, e.total)
    }
    xhr.onload = () => {
      if (xhr.status === 202) {
        // The deploy exists either way once the server has accepted it, so an answer that cannot be
        // parsed is reported rather than thrown out of the event handler, which would leave this
        // promise pending for the life of the page.
        try {
          resolve(JSON.parse(xhr.responseText) as DeployAccepted)
        } catch {
          reject(new ApiError({ type: 'about:blank', title: 'Unreadable answer', status: xhr.status, detail: 'The server accepted the upload but its answer could not be read. Reload to see whether the site is live.' }))
        }
        return
      }
      reject(new ApiError(problemFrom(xhr.responseText, xhr.status, xhr.statusText)))
    }
    xhr.onerror = () => reject(new ApiError({ type: 'about:blank', title: 'Network error', status: 0, detail: 'The upload did not reach the server.' }))
    xhr.onabort = () => reject(new DOMException('Upload cancelled', 'AbortError'))
    opts.signal?.addEventListener('abort', () => xhr.abort(), { once: true })
    xhr.send(opts.body)
  })
}
