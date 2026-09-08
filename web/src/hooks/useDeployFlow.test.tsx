import { act, fireEvent, renderHook, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'

vi.mock('../lib/zip', () => ({ zipFiles: vi.fn() }))
vi.mock('../api/client', async (orig) => {
  const mod = await orig<typeof import('../api/client')>()
  return { ...mod, upload: vi.fn(), api: vi.fn() }
})

import type { ReactNode } from 'react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { api, upload, ApiError } from '../api/client'
import type { Deploy, DeployAccepted, Site } from '../api/types'
import { zipFiles } from '../lib/zip'
import { summarize } from '../lib/collect'
import { useDeployFlow } from './useDeployFlow'

// The hook invalidates the sites query when a deploy finishes, so it needs a QueryClient around it.
// One client per test, held here so a test can watch what the flow does to the cache.
let client: QueryClient
const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={client}>{children}</QueryClientProvider>

const files = summarize([{ path: 'index.html', file: new File(['x'], 'index.html') }])
const site: Site = { slug: 'lunch', url: 'https://lunch.drop.example.com', owner: { id: 'A', email: 'a', name: 'A' }, retention: '7d', expiresAt: null, currentDeploy: null, createdAt: '', updatedAt: '' }
const pending: Deploy = { id: 'D', status: 'pending', fileCount: 0, totalBytes: 0, source: 'web', createdAt: '' }
const live: Deploy = { ...pending, status: 'live', fileCount: 1, totalBytes: 1, site }
const accepted: DeployAccepted = { deploy: pending, site }

/** deferred is a promise the test settles by hand, so each phase can be observed while it is on. */
function deferred<T>() {
  let resolve!: (v: T) => void
  let reject!: (e: unknown) => void
  const promise = new Promise<T>((ok, no) => {
    resolve = ok
    reject = no
  })
  return { promise, resolve, reject }
}

beforeEach(() => {
  client = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: 0 } } })
  vi.mocked(zipFiles).mockImplementation(async (_files, opts) => {
    opts?.onProgress?.({ done: 1, total: 1 })
    return new Blob(['zip'], { type: 'application/zip' })
  })
})
afterEach(() => vi.resetAllMocks())

test('runs zipping, uploading and publishing, then reports the live site', async () => {
  vi.mocked(upload).mockImplementation(async (opts) => {
    opts.onProgress?.(50, 100)
    return accepted
  })
  vi.mocked(api).mockResolvedValueOnce(pending).mockResolvedValueOnce(live)
  const invalidate = vi.spyOn(client, 'invalidateQueries')
  const { result } = renderHook(() => useDeployFlow(), { wrapper })
  await act(() => result.current.start({ collection: files, slug: 'lunch', retention: '7d' }))
  await waitFor(() => expect(result.current.phase.name).toBe('done'))
  const done = result.current.phase
  if (done.name === 'done') {
    expect(done.site.slug).toBe('lunch')
    expect(done.deploy.status).toBe('live')
    expect(done.warnings).toEqual([])
  }
  expect(vi.mocked(upload).mock.calls[0][0].path).toBe('/api/v1/sites?slug=lunch&retention=7d')
  expect(vi.mocked(api).mock.calls[0][0]).toBe('/api/v1/deploys/D?wait=25s')
  // Task 8's list is showing the sites this deploy just changed, and the site's own detail, which is
  // keyed apart from the lists and describes the deploy this one has replaced.
  expect(invalidate).toHaveBeenCalledWith({ queryKey: ['sites'] })
  expect(invalidate).toHaveBeenCalledWith({ queryKey: ['site', 'lunch'] })
})

// The three phases are the deliverable, so each one is observed while it is the one that is on: a
// count while zipping, a percentage while uploading, and Cancel offered by the first two only.
test('names each phase while it is running and offers cancel for the first two only', async () => {
  const zip = deferred<Blob>()
  let zipProgress: ((p: { done: number; total: number }) => void) | undefined
  vi.mocked(zipFiles).mockImplementation((_files, opts) => {
    zipProgress = opts?.onProgress
    return zip.promise
  })
  const sent = deferred<DeployAccepted>()
  let uploadProgress: ((sent: number, total: number) => void) | undefined
  vi.mocked(upload).mockImplementation((opts) => {
    uploadProgress = opts.onProgress
    return sent.promise
  })
  const poll = deferred<Deploy>()
  vi.mocked(api).mockReturnValue(poll.promise)

  const many = summarize([1, 2, 3, 4].map((n) => ({ path: `${n}.html`, file: new File(['x'], `${n}.html`) })))
  const { result } = renderHook(() => useDeployFlow(), { wrapper })
  act(() => void result.current.start({ collection: many, slug: '', retention: '7d' }))

  await waitFor(() => expect(result.current.phase).toEqual({ name: 'zipping', done: 0, total: 4 }))
  expect(result.current.canCancel).toBe(true)
  act(() => zipProgress?.({ done: 3, total: 4 }))
  expect(result.current.phase).toEqual({ name: 'zipping', done: 3, total: 4 })

  act(() => zip.resolve(new Blob([new Uint8Array(1000)])))
  await waitFor(() => expect(result.current.phase).toEqual({ name: 'uploading', sent: 0, total: 1000 }))
  expect(result.current.canCancel).toBe(true)
  act(() => uploadProgress?.(400, 1000))
  expect(result.current.phase).toEqual({ name: 'uploading', sent: 400, total: 1000 })

  act(() => sent.resolve(accepted))
  await waitFor(() => expect(result.current.phase.name).toBe('publishing'))
  // The server owns the deploy from its 202 on, so there is nothing left to call back.
  expect(result.current.canCancel).toBe(false)

  act(() => poll.resolve(live))
  await waitFor(() => expect(result.current.phase.name).toBe('done'))
})

test('a zip collection skips zipping and a redeploy posts to the site', async () => {
  vi.mocked(upload).mockResolvedValue(accepted)
  vi.mocked(api).mockResolvedValue(live)
  const { result } = renderHook(() => useDeployFlow(), { wrapper })
  const zip = { kind: 'zip' as const, file: new File(['pk'], 's.zip', { type: 'application/zip' }) }
  await act(() => result.current.start({ collection: zip, slug: 'lunch', retention: '', redeploySlug: 'lunch' }))
  await waitFor(() => expect(result.current.phase.name).toBe('done'))
  expect(zipFiles).not.toHaveBeenCalled()
  expect(vi.mocked(upload).mock.calls[0][0].path).toBe('/api/v1/sites/lunch/deploys')
})

// A folder with nothing at its root is published all the same, and the warning rides along to the
// result card so it is still on screen once the site is live.
test('a folder with no index.html carries the warning through to the result', async () => {
  vi.mocked(upload).mockResolvedValue(accepted)
  vi.mocked(api).mockResolvedValue(live)
  const noIndex = summarize([{ path: 'about.html', file: new File(['x'], 'about.html') }])
  const { result } = renderHook(() => useDeployFlow(), { wrapper })
  await act(() => result.current.start({ collection: noIndex, slug: '', retention: '' }))
  await waitFor(() => expect(result.current.phase.name).toBe('done'))
  expect(result.current.phase).toMatchObject({ warnings: [expect.stringContaining('index.html')] })
  // Neither an empty slug nor an empty retention is sent as a parameter: the server picks both.
  expect(vi.mocked(upload).mock.calls[0][0].path).toBe('/api/v1/sites')
})

test('a failed deploy reports the server error', async () => {
  vi.mocked(upload).mockResolvedValue(accepted)
  vi.mocked(api).mockResolvedValue({ ...pending, status: 'failed', error: '5,412 files exceeds the limit of 5,000' })
  const { result } = renderHook(() => useDeployFlow(), { wrapper })
  await act(() => result.current.start({ collection: files, slug: '', retention: '7d' }))
  await waitFor(() => expect(result.current.phase.name).toBe('failed'))
  expect(result.current.phase).toMatchObject({ message: '5,412 files exceeds the limit of 5,000' })
})

// A deploy of this site that landed while this one was publishing takes the site over. The site is
// live either way, so this is the result card with a sentence about it and not a failure.
test('a deploy that was superseded while publishing is still a live site', async () => {
  vi.mocked(upload).mockResolvedValue(accepted)
  vi.mocked(api).mockResolvedValue({ ...live, status: 'superseded' })
  const { result } = renderHook(() => useDeployFlow(), { wrapper })
  await act(() => result.current.start({ collection: files, slug: '', retention: '7d' }))
  await waitFor(() => expect(result.current.phase.name).toBe('done'))
  expect(result.current.phase).toMatchObject({ warnings: [expect.stringContaining('replaced')] })
})

// A status this dashboard has never heard of still ends the flow: polling on for a state that will
// never be pending again would leave Publishing on screen for good.
test('a status this dashboard does not know ends the flow rather than polling on', async () => {
  vi.mocked(upload).mockResolvedValue(accepted)
  vi.mocked(api).mockResolvedValue({ ...pending, status: 'quarantined' as Deploy['status'] })
  const { result } = renderHook(() => useDeployFlow(), { wrapper })
  await act(() => result.current.start({ collection: files, slug: '', retention: '7d' }))
  await waitFor(() => expect(result.current.phase.name).toBe('failed'))
  expect(result.current.phase).toMatchObject({ message: expect.stringContaining('quarantined') })
  expect(vi.mocked(api)).toHaveBeenCalledTimes(1)
})

test('a rejected upload reports the problem detail', async () => {
  vi.mocked(upload).mockRejectedValue(new ApiError({ type: 'about:blank', title: 'Slug taken', status: 409, detail: 'Another live site uses this name.' }))
  const { result } = renderHook(() => useDeployFlow(), { wrapper })
  await act(() => result.current.start({ collection: files, slug: 'x', retention: '7d' }))
  expect(result.current.phase).toMatchObject({ name: 'failed', message: 'Another live site uses this name.' })
})

test('a zip that fails reports its own error and never uploads', async () => {
  vi.mocked(zipFiles).mockRejectedValue(new Error('The zip worker failed.'))
  const { result } = renderHook(() => useDeployFlow(), { wrapper })
  await act(() => result.current.start({ collection: files, slug: '', retention: '7d' }))
  expect(result.current.phase).toMatchObject({ name: 'failed', message: 'The zip worker failed.' })
  expect(upload).not.toHaveBeenCalled()
})

test('cancel during zipping returns to idle and stops the worker', async () => {
  let signal: AbortSignal | undefined
  vi.mocked(zipFiles).mockImplementation((_files, opts) => {
    signal = opts?.signal
    return new Promise((_, reject) => opts?.signal?.addEventListener('abort', () => reject(new DOMException('x', 'AbortError'))))
  })
  const { result } = renderHook(() => useDeployFlow(), { wrapper })
  let p!: Promise<void>
  act(() => {
    p = result.current.start({ collection: files, slug: '', retention: '7d' })
  })
  await waitFor(() => expect(result.current.phase.name).toBe('zipping'))
  expect(result.current.canCancel).toBe(true)
  act(() => result.current.cancel())
  await p
  expect(signal?.aborted).toBe(true)
  // waitFor rather than a plain assertion: start resolves in the same continuation that sets the
  // phase, so awaiting it resumes this test before React has committed that render.
  await waitFor(() => expect(result.current.phase.name).toBe('idle'))
  expect(upload).not.toHaveBeenCalled()
})

test('cancel during upload returns to idle without an error', async () => {
  vi.mocked(upload).mockImplementation((opts) => new Promise((_, reject) => opts.signal?.addEventListener('abort', () => reject(new DOMException('x', 'AbortError')))))
  const { result } = renderHook(() => useDeployFlow(), { wrapper })
  let p!: Promise<void>
  act(() => {
    p = result.current.start({ collection: files, slug: '', retention: '7d' })
  })
  await waitFor(() => expect(result.current.phase.name).toBe('uploading'))
  expect(result.current.canCancel).toBe(true)
  act(() => result.current.cancel())
  await p
  await waitFor(() => expect(result.current.phase.name).toBe('idle'))
  expect(api).not.toHaveBeenCalled()
})

// The upload is the one request this dashboard cannot lose to a mis-aimed drop: the browser's own
// default for a dropped file is to navigate to it, which takes the page and the upload with it.
test('while a deploy is in flight a stray drop on the page cannot navigate it away', async () => {
  vi.mocked(upload).mockImplementation((opts) => new Promise((_, reject) => opts.signal?.addEventListener('abort', () => reject(new DOMException('x', 'AbortError')))))
  const { result } = renderHook(() => useDeployFlow(), { wrapper })
  const dataTransfer = { types: ['Files'] }
  // dispatchEvent answers false for an event whose default was prevented.
  expect(fireEvent.drop(document.body, { dataTransfer })).toBe(true)
  let p!: Promise<void>
  act(() => {
    p = result.current.start({ collection: files, slug: '', retention: '7d' })
  })
  await waitFor(() => expect(result.current.phase.name).toBe('uploading'))
  expect(fireEvent.dragOver(document.body, { dataTransfer })).toBe(false)
  expect(fireEvent.drop(document.body, { dataTransfer })).toBe(false)
  // A drag of anything else is left alone, because dropping text on a page is not a navigation.
  expect(fireEvent.drop(document.body, { dataTransfer: { types: ['text/plain'] } })).toBe(true)
  act(() => result.current.cancel())
  await p
  await waitFor(() => expect(result.current.phase.name).toBe('idle'))
  expect(fireEvent.drop(document.body, { dataTransfer })).toBe(true)
})

// Publishing cannot be cancelled, but a reader who navigates away is done with this flow: the poll
// stops rather than long-polling on behind a page nobody is watching.
test('unmounting stops the flow', async () => {
  let signal: AbortSignal | undefined
  vi.mocked(upload).mockImplementation((opts) => {
    signal = opts.signal
    return new Promise((_, reject) => opts.signal?.addEventListener('abort', () => reject(new DOMException('x', 'AbortError'))))
  })
  const { result, unmount } = renderHook(() => useDeployFlow(), { wrapper })
  act(() => void result.current.start({ collection: files, slug: '', retention: '7d' }))
  await waitFor(() => expect(result.current.phase.name).toBe('uploading'))
  unmount()
  expect(signal?.aborted).toBe(true)
})

// Nothing in the dashboard starts a second deploy while one is running, which is exactly why the
// hook must not fall apart if something does: the older run is stopped and cannot report anything.
test('a second start supersedes the first', async () => {
  const first = deferred<DeployAccepted>()
  let firstSignal: AbortSignal | undefined
  vi.mocked(upload)
    .mockImplementationOnce((opts) => {
      firstSignal = opts.signal
      return first.promise
    })
    .mockImplementationOnce(async () => accepted)
  vi.mocked(api).mockResolvedValue(live)
  const { result } = renderHook(() => useDeployFlow(), { wrapper })
  act(() => void result.current.start({ collection: files, slug: 'one', retention: '7d' }))
  await waitFor(() => expect(result.current.phase.name).toBe('uploading'))
  await act(() => result.current.start({ collection: files, slug: 'two', retention: '7d' }))
  expect(firstSignal?.aborted).toBe(true)
  // The first run rejects with its abort after the second has already finished, and its handler must
  // not put the flow back to idle over the second run's result.
  act(() => first.reject(new DOMException('x', 'AbortError')))
  await waitFor(() => expect(result.current.phase.name).toBe('done'))
  expect(vi.mocked(upload).mock.calls[1][0].path).toBe('/api/v1/sites?slug=two&retention=7d')
})

test('reset stops a running deploy and clears the phase', async () => {
  let signal: AbortSignal | undefined
  vi.mocked(upload).mockImplementation((opts) => {
    signal = opts.signal
    return new Promise((_, reject) => opts.signal?.addEventListener('abort', () => reject(new DOMException('x', 'AbortError'))))
  })
  const { result } = renderHook(() => useDeployFlow(), { wrapper })
  let p!: Promise<void>
  act(() => {
    p = result.current.start({ collection: files, slug: '', retention: '7d' })
  })
  await waitFor(() => expect(result.current.phase.name).toBe('uploading'))
  act(() => result.current.reset())
  await p
  expect(signal?.aborted).toBe(true)
  expect(result.current.phase.name).toBe('idle')
})

// A poll that could not be answered says nothing about the deploy: the server owns it and is most
// likely still writing objects, so the flow asks again instead of declaring a failure.
test('a poll that fails once is retried', async () => {
  vi.mocked(upload).mockResolvedValue(accepted)
  vi.mocked(api)
    .mockRejectedValueOnce(new ApiError({ type: 'about:blank', title: 'Bad Gateway', status: 502 }))
    .mockResolvedValueOnce(live)
  const { result } = renderHook(() => useDeployFlow(), { wrapper })
  await act(() => result.current.start({ collection: files, slug: '', retention: '7d' }))
  await waitFor(() => expect(result.current.phase.name).toBe('done'))
  expect(vi.mocked(api)).toHaveBeenCalledTimes(2)
})

// A poll nobody could answer is not the server saying the deploy failed. The server has owned the
// deploy since it answered 202, so the flow stops watching and says so, keeping the id and the site
// it was given: the deploy is whatever it is, and the reader can still go and look.
test('a poll that keeps failing stops watching rather than claiming a failure', async () => {
  vi.mocked(upload).mockResolvedValue(accepted)
  vi.mocked(api).mockRejectedValue(new TypeError('Failed to fetch'))
  const { result } = renderHook(() => useDeployFlow(), { wrapper })
  await act(() => result.current.start({ collection: files, slug: '', retention: '7d' }))
  await waitFor(() => expect(result.current.phase.name).toBe('unwatched'))
  expect(result.current.phase).toMatchObject({
    deploy: { id: 'D', status: 'pending' },
    site: { slug: 'lunch' },
    reason: expect.stringContaining('Failed to fetch'),
  })
  expect(vi.mocked(api).mock.calls.length).toBeGreaterThan(1)
})

// A problem document is an answer to the request and not a hiccup, so it is not repeated: a session
// that has ended will have ended on the fourth attempt too. It is still not an answer about the
// deploy, so this ends the same way, watching stopped rather than a failure announced.
test('a poll refused with a problem document is not retried and still claims no outcome', async () => {
  vi.mocked(upload).mockResolvedValue(accepted)
  vi.mocked(api).mockRejectedValue(new ApiError({ type: 'about:blank', title: 'Unauthorized', status: 401, detail: 'Your session has ended.' }))
  const { result } = renderHook(() => useDeployFlow(), { wrapper })
  await act(() => result.current.start({ collection: files, slug: '', retention: '7d' }))
  await waitFor(() => expect(result.current.phase.name).toBe('unwatched'))
  expect(result.current.phase).toMatchObject({ deploy: { id: 'D' }, reason: 'Your session has ended.' })
  expect(vi.mocked(api)).toHaveBeenCalledTimes(1)
})

// Losing sight of a deploy is recoverable, and recovering means watching the deploy that was already
// accepted rather than uploading the files a second time.
test('resume watches the same deploy again and reports the site it finds', async () => {
  vi.mocked(upload).mockResolvedValue(accepted)
  vi.mocked(api).mockRejectedValueOnce(new ApiError({ type: 'about:blank', title: 'Unauthorized', status: 401, detail: 'Your session has ended.' }))
  const noIndex = summarize([{ path: 'about.html', file: new File(['x'], 'about.html') }])
  const { result } = renderHook(() => useDeployFlow(), { wrapper })

  // Nothing to resume from an idle screen, so nothing is asked of the server.
  await act(() => result.current.resume())
  expect(result.current.phase.name).toBe('idle')
  expect(api).not.toHaveBeenCalled()

  await act(() => result.current.start({ collection: noIndex, slug: '', retention: '7d' }))
  await waitFor(() => expect(result.current.phase.name).toBe('unwatched'))
  // The warnings this deploy collected are carried through, so whichever page resumes can render the
  // result exactly as it would have if the poll had never been interrupted.
  expect(result.current.phase).toMatchObject({ warnings: [expect.stringContaining('index.html')] })

  vi.mocked(api).mockResolvedValueOnce(live)
  await act(() => result.current.resume())
  await waitFor(() => expect(result.current.phase.name).toBe('done'))
  expect(result.current.phase).toMatchObject({ site: { slug: 'lunch' }, warnings: [expect.stringContaining('index.html')] })
  expect(vi.mocked(api).mock.calls[1][0]).toBe('/api/v1/deploys/D?wait=25s')
  // The archive was posted once: resume is not a second upload.
  expect(upload).toHaveBeenCalledTimes(1)
})

// The card for a deploy this browser lost sight of holds the only copy of an id the server has
// already accepted, so a mis-aimed drop while it is up must not navigate the page away and take that
// id with it. The three running phases are covered above; this is the fourth thing worth keeping.
test('a stray drop cannot navigate away the card that holds an unwatched deploy id', async () => {
  vi.mocked(upload).mockResolvedValue(accepted)
  vi.mocked(api).mockRejectedValue(new ApiError({ type: 'about:blank', title: 'Unauthorized', status: 401, detail: 'Your session has ended.' }))
  const { result } = renderHook(() => useDeployFlow(), { wrapper })
  const dataTransfer = { types: ['Files'] }
  await act(() => result.current.start({ collection: files, slug: '', retention: '7d' }))
  await waitFor(() => expect(result.current.phase.name).toBe('unwatched'))
  // dispatchEvent answers false for an event whose default was prevented.
  expect(fireEvent.dragOver(document.body, { dataTransfer })).toBe(false)
  expect(fireEvent.drop(document.body, { dataTransfer })).toBe(false)
  act(() => result.current.reset())
  expect(fireEvent.drop(document.body, { dataTransfer })).toBe(true)
})

// The warnings live in the phase, which is React state, and watch appends to the array it is given.
// Resuming twice into a superseded deploy is what shows the difference: with the array shared, the
// second resume finds the first one's warning already there and reports it twice.
test('resume does not write into the warnings held in the phase it was rendered with', async () => {
  vi.mocked(upload).mockResolvedValue(accepted)
  vi.mocked(api).mockRejectedValue(new ApiError({ type: 'about:blank', title: 'Unauthorized', status: 401, detail: 'Your session has ended.' }))
  const noIndex = summarize([{ path: 'about.html', file: new File(['x'], 'about.html') }])
  const { result } = renderHook(() => useDeployFlow(), { wrapper })
  await act(() => result.current.start({ collection: noIndex, slug: '', retention: '7d' }))
  await waitFor(() => expect(result.current.phase.name).toBe('unwatched'))
  const held = result.current.phase.name === 'unwatched' ? result.current.phase.warnings : []
  expect(held).toHaveLength(1)

  vi.mocked(api).mockResolvedValueOnce({ ...live, status: 'superseded' })
  await act(() => result.current.resume())
  await waitFor(() => expect(result.current.phase.name).toBe('done'))
  expect(result.current.phase).toMatchObject({ warnings: [expect.stringContaining('index.html'), expect.stringContaining('already replaced')] })
  // The array the card was rendered with is untouched, so a second look at that same card would not
  // start from a warning the first look appended.
  expect(held).toHaveLength(1)
})
