import { Zip, ZipDeflate, ZipPassThrough } from 'fflate'

export type ZipInput = { path: string; bytes: Uint8Array }

/** A ZipSource reads its bytes only when the archive is ready for them. */
export type ZipSource = { path: string; open: () => Promise<Uint8Array> }

// ttf and otf are not compressed containers, unlike woff/woff2: they typically deflate by a third to
// a half, so they are left off this list and deflated like any other asset.
const stored = /\.(png|jpe?g|gif|webp|avif|ico|woff2?|mp4|webm|mp3|ogg|zip|gz|br|pdf)$/i

/** shouldStore is true for types that are already compressed, where deflate only costs time. */
export function shouldStore(path: string): boolean {
  return stored.test(path)
}

function abort(): DOMException {
  return new DOMException('Zipping cancelled', 'AbortError')
}

function concat(chunks: Uint8Array[]): Uint8Array<ArrayBuffer> {
  const out = new Uint8Array(chunks.reduce((n, c) => n + c.length, 0))
  let off = 0
  for (const c of chunks) {
    out.set(c, off)
    off += c.length
  }
  return out
}

/**
 * createZipFrom streams entries through fflate's Zip and opens each source only when the archive is
 * about to take it, so memory holds the output and one input at a time rather than every input at
 * once: a build output can be hundreds of megabytes. Progress fires after each entry, and cancelled
 * is polled around every read, which is the only place the loop yields.
 */
export function createZipFrom(
  sources: ZipSource[],
  onProgress: (done: number, total: number) => void,
  cancelled: () => boolean,
): Promise<Uint8Array<ArrayBuffer>> {
  return new Promise((resolve, reject) => {
    const chunks: Uint8Array[] = []
    const zip = new Zip((err, chunk, final) => {
      if (err) {
        reject(err)
        return
      }
      chunks.push(chunk)
      if (final) resolve(concat(chunks))
    })
    const stop = () => {
      zip.terminate()
      reject(abort())
    }
    void (async () => {
      try {
        let done = 0
        for (const source of sources) {
          if (cancelled()) {
            stop()
            return
          }
          const bytes = await source.open()
          if (cancelled()) {
            stop()
            return
          }
          // ZipDeflate compresses synchronously, so the entry is complete before the next add and the
          // archive stays in order without any queueing of its own.
          const entry = shouldStore(source.path) ? new ZipPassThrough(source.path) : new ZipDeflate(source.path, { level: 6 })
          zip.add(entry)
          entry.push(bytes, true)
          done++
          onProgress(done, sources.length)
        }
        zip.end()
      } catch (e) {
        zip.terminate()
        reject(e)
      }
    })()
  })
}

/** createZip is createZipFrom for bytes that are already in hand. */
export function createZip(
  files: ZipInput[],
  onProgress: (done: number, total: number) => void,
  cancelled: () => boolean,
): Promise<Uint8Array<ArrayBuffer>> {
  return createZipFrom(
    files.map((f) => ({ path: f.path, open: () => Promise.resolve(f.bytes) })),
    onProgress,
    cancelled,
  )
}
