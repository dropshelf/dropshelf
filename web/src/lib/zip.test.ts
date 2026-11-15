import { afterEach, expect, test, vi } from 'vitest'
import type { Collected } from './collect'
import { zipFiles } from './zip'

type Msg = { type: string; [k: string]: unknown }

class FakeWorker {
  static last: FakeWorker | null = null
  onmessage: ((e: MessageEvent<Msg>) => void) | null = null
  onerror: ((e: ErrorEvent) => void) | null = null
  sent: Msg[] = []
  terminated = false
  constructor() {
    FakeWorker.last = this
  }
  postMessage(m: Msg) {
    this.sent.push(m)
  }
  terminate() {
    this.terminated = true
  }
  emit(m: Msg) {
    this.onmessage?.({ data: m } as MessageEvent<Msg>)
  }
}

afterEach(() => vi.unstubAllGlobals())

const files: Collected[] = [{ path: 'index.html', file: new File(['x'], 'index.html') }]

test('relays progress and resolves with the blob', async () => {
  vi.stubGlobal('Worker', FakeWorker)
  const progress: number[] = []
  const p = zipFiles(files, { onProgress: (x) => progress.push(x.done) })
  const w = FakeWorker.last!
  expect(w.sent[0]).toMatchObject({ type: 'start' })
  w.emit({ type: 'progress', done: 1, total: 1 })
  const archive = new Blob([new Uint8Array([80, 75])], { type: 'application/zip' })
  w.emit({ type: 'done', blob: archive })
  const blob = await p
  expect(blob).toBe(archive)
  expect(blob.type).toBe('application/zip')
  expect(blob.size).toBe(2)
  expect(progress).toEqual([1])
  expect(w.terminated).toBe(true)
})

test('abort tells the worker to stop, terminates it and rejects with AbortError', async () => {
  vi.stubGlobal('Worker', FakeWorker)
  const ctl = new AbortController()
  const p = zipFiles(files, { signal: ctl.signal })
  ctl.abort()
  const err = (await p.catch((e: unknown) => e)) as DOMException
  expect(err.name).toBe('AbortError')
  expect(FakeWorker.last!.terminated).toBe(true)
  expect(FakeWorker.last!.sent.map((m) => m.type)).toEqual(['start', 'cancel'])
})

test('a signal that is already aborted rejects without starting a worker', async () => {
  vi.stubGlobal('Worker', FakeWorker)
  FakeWorker.last = null
  const err = (await zipFiles(files, { signal: AbortSignal.abort() }).catch((e: unknown) => e)) as DOMException
  expect(err.name).toBe('AbortError')
  expect(FakeWorker.last).toBe(null)
})

test('an abort after the zip is done neither reopens the promise nor talks to the worker', async () => {
  vi.stubGlobal('Worker', FakeWorker)
  const ctl = new AbortController()
  const p = zipFiles(files, { signal: ctl.signal })
  const w = FakeWorker.last!
  w.emit({ type: 'done', blob: new Blob([new Uint8Array([80, 75])], { type: 'application/zip' }) })
  await expect(p).resolves.toBeInstanceOf(Blob)
  ctl.abort()
  expect(w.sent.map((m) => m.type)).toEqual(['start'])
})

test('a worker error rejects', async () => {
  vi.stubGlobal('Worker', FakeWorker)
  const p = zipFiles(files)
  FakeWorker.last!.emit({ type: 'error', message: 'boom' })
  await expect(p).rejects.toThrow('boom')
})

test('a worker that fails to load rejects', async () => {
  vi.stubGlobal('Worker', FakeWorker)
  const p = zipFiles(files)
  const w = FakeWorker.last!
  w.onerror?.({ message: 'Failed to fetch the worker' } as ErrorEvent)
  await expect(p).rejects.toThrow('Failed to fetch the worker')
  expect(w.terminated).toBe(true)
})
