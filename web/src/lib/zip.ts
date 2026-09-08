import type { Collected } from './collect'
import type { ZipRequest, ZipResponse } from './zip.worker'

export type ZipProgress = { done: number; total: number }

function abortError(): DOMException {
  return new DOMException('Zipping cancelled', 'AbortError')
}

/** zipFiles runs the fflate worker and resolves with an application/zip Blob. Cancel through signal. */
export function zipFiles(
  files: Collected[],
  opts: { onProgress?: (p: ZipProgress) => void; signal?: AbortSignal } = {},
): Promise<Blob> {
  return new Promise((resolve, reject) => {
    const signal = opts.signal
    // An abort event fires once, so a signal that was aborted before this call never reaches the
    // listener below: the promise would settle only when the zip it was meant to cancel finished.
    if (signal?.aborted) {
      reject(abortError())
      return
    }
    const worker = new Worker(new URL('./zip.worker.ts', import.meta.url), { type: 'module' })

    // Both handlers are hoisted so they can name each other. finish drops the abort listener as well
    // as the worker, so a cancel after the archive is already in hand does nothing at all.
    function finish() {
      signal?.removeEventListener('abort', onAbort)
      worker.terminate()
    }
    function onAbort() {
      // terminate is what actually stops the work, immediately and mid-file. The message is the
      // graceful half of the protocol, which a worker that outlived one archive would need.
      worker.postMessage({ type: 'cancel' } satisfies ZipRequest)
      finish()
      reject(abortError())
    }

    worker.onmessage = (e: MessageEvent<ZipResponse>) => {
      const m = e.data
      if (m.type === 'progress') opts.onProgress?.({ done: m.done, total: m.total })
      else if (m.type === 'done') {
        finish()
        resolve(new Blob([m.bytes], { type: 'application/zip' }))
      } else {
        finish()
        reject(new Error(m.message))
      }
    }
    worker.onerror = (e) => {
      finish()
      reject(new Error(e.message || 'The zip worker failed.'))
    }
    signal?.addEventListener('abort', onAbort, { once: true })
    worker.postMessage({ type: 'start', files } satisfies ZipRequest)
  })
}
