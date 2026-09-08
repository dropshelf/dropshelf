import type { Collected } from './collect'
import { createZipFrom } from './zipcore'

export type ZipRequest = { type: 'start'; files: Collected[] } | { type: 'cancel' }

export type ZipResponse =
  | { type: 'progress'; done: number; total: number }
  | { type: 'done'; bytes: Uint8Array<ArrayBuffer> }
  | { type: 'error'; message: string }

// This module runs as a module worker. tsconfig's lib is DOM rather than WebWorker, because the two
// redeclare each other's globals, so the worker scope is reached through one narrow cast instead.
const scope = self as unknown as {
  onmessage: ((e: MessageEvent<ZipRequest>) => void) | null
  postMessage: (m: ZipResponse, transfer?: Transferable[]) => void
}

let cancelled = false

async function run(files: Collected[]): Promise<void> {
  try {
    // Reading happens here, off the main thread, and one file at a time: createZipFrom opens a source
    // only when the archive is about to take it, so the peak is the archive plus one file rather than
    // the whole drop. Each file is at most deploy.maxFileBytes, which is what that limit already allows.
    const bytes = await createZipFrom(
      files.map(({ path, file }) => ({ path, open: async () => new Uint8Array(await file.arrayBuffer()) })),
      (done, total) => scope.postMessage({ type: 'progress', done, total }),
      () => cancelled,
    )
    scope.postMessage({ type: 'done', bytes }, [bytes.buffer])
  } catch (err) {
    if (cancelled) return
    scope.postMessage({ type: 'error', message: err instanceof Error ? err.message : String(err) })
  }
}

scope.onmessage = (e) => {
  if (e.data.type === 'cancel') {
    cancelled = true
    return
  }
  void run(e.data.files)
}
