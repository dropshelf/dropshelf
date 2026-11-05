import { act, renderHook, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'

// This file drives the hook through the production upload client, which is the difference between it
// and useDeployFlow.test.tsx: there `upload` is a mock and each unresolved outcome is fabricated, so
// a test can pass while the real client and the real hook disagree about what a cancel means. Here
// the only fakes are the two things jsdom does not have, the zip worker and XMLHttpRequest, and the
// cancel is the hook's own `cancel`.
vi.mock('../lib/zip', () => ({ zipFiles: vi.fn() }))

import type { ReactNode } from 'react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { Drop } from '../api/types'
import { summarize } from '../lib/collect'
import { zipFiles } from '../lib/zip'
import { useDeployFlow } from './useDeployFlow'

let client: QueryClient
const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={client}>{children}</QueryClientProvider>

const files = summarize([{ path: 'index.html', file: new File(['x'], 'index.html') }])
const drop: Drop = { name: null, description: null, slug: 'lunch', type: 'site', url: 'https://lunch.drop.example.com', owner: { id: 'A', email: 'a', name: 'A' }, visibility: 'public', role: 'owner' as const, social: { likes: 0, comments: 0, likedByMe: false, bookmarkedByMe: false, openChangeRequests: 0 }, retention: '7d', expiresAt: null, currentDeploy: null, waitingVersion: null, createdAt: '', updatedAt: '' }

/** FakeXHR is the production client's own view of XMLHttpRequest and nothing more. */
class FakeXHR {
  static last: FakeXHR | null = null
  status = 0
  responseText = ''
  statusText = ''
  upload: { onprogress?: (e: { lengthComputable: boolean; loaded: number; total: number }) => void; onload?: () => void } = {}
  onload?: () => void
  onerror?: () => void
  onabort?: () => void
  aborted = false
  constructor() {
    FakeXHR.last = this
  }
  open() {}
  setRequestHeader() {}
  send() {}
  abort() {
    this.aborted = true
    this.onabort?.()
  }
}

/** lookup is what the stubbed fetch answers for GET /api/v1/drops/lunch. */
let lookup: () => Promise<Response>

beforeEach(() => {
  client = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: 0 } } })
  lookup = () => Promise.resolve(new Response(JSON.stringify(drop)))
  vi.mocked(zipFiles).mockResolvedValue(new Blob(['zip'], { type: 'application/zip' }))
  FakeXHR.last = null
  vi.stubGlobal('XMLHttpRequest', FakeXHR)
  vi.stubGlobal(
    'fetch',
    vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
      // The signal is honoured, because the platform's fetch honours it: a stub that answers a
      // request made with an aborted signal is the reason a lookup handed a cancelled controller
      // could look like it worked.
      if (init?.signal?.aborted) return Promise.reject(new DOMException('The operation was aborted.', 'AbortError'))
      const path = String(input).split('?')[0]
      if (path === '/api/v1/drops/lunch') return lookup()
      return Promise.resolve(new Response(JSON.stringify({ title: 'Not found', status: 404 }), { status: 404 }))
    }),
  )
})

afterEach(() => {
  vi.unstubAllGlobals()
  vi.resetAllMocks()
})

/** started leaves the hook in `uploading`, with the fake request in hand. */
async function started(slug: string) {
  const hook = renderHook(() => useDeployFlow(), { wrapper })
  act(() => void hook.result.current.start({ collection: files, slug, retention: '7d', publish: true }))
  await waitFor(() => expect(hook.result.current.phase.name).toBe('uploading'))
  return hook
}

// The case the hook's own suite could not see, because there the upload is a mock and the unresolved
// outcome is handed to the hook already made: here Cancel is pressed, the production client decides
// what that cancel means from its own view of the request, and the hook is left to report it. It
// used to end on an idle screen, because reconciliation was handed the controller that had just been
// aborted, so the lookup failed before it was sent and run read that as the cancellation.
test('a real cancel after the archive was sent is reported rather than lost with the cancel', async () => {
  const { result } = await started('lunch')
  // The whole body is out, which is what makes this cancel one that cannot promise anything.
  act(() => FakeXHR.last!.upload.onload!())
  act(() => result.current.cancel())
  await waitFor(() => expect(result.current.phase).toMatchObject({ name: 'unconfirmed', slug: 'lunch', accepted: false }))
  // The request was still aborted: what changed is what the flow says about it, not what it does.
  expect(FakeXHR.last!.aborted).toBe(true)
  // And the question the cancel raised was actually asked, of a server that could still answer.
  await waitFor(() => expect(result.current.phase).toMatchObject({ lookup: { state: 'present' } }))
  expect(vi.mocked(fetch).mock.calls.map((c) => String(c[0]))).toContain('/api/v1/drops/lunch')
})

// The ordinary cancel keeps its meaning, from the same client and the same button: with bytes still
// to send the server cannot have a row, so there is nothing to reconcile and nothing to show.
test('a real cancel with bytes still to send returns to idle and asks nothing', async () => {
  const { result } = await started('lunch')
  act(() => FakeXHR.last!.upload.onprogress!({ lengthComputable: true, loaded: 40, total: 100 }))
  act(() => result.current.cancel())
  await waitFor(() => expect(result.current.phase.name).toBe('idle'))
  expect(vi.mocked(fetch).mock.calls.map((c) => String(c[0]))).not.toContain('/api/v1/drops/lunch')
})

test('a 202 whose body is not a deploy is an acceptance, not a type error', async () => {
  const { result } = await started('lunch')
  act(() => {
    const xhr = FakeXHR.last!
    xhr.status = 202
    xhr.responseText = '{}'
    xhr.onload!()
  })
  await waitFor(() => expect(result.current.phase.name).not.toBe('uploading'))
  expect(result.current.phase).toMatchObject({ name: 'unconfirmed', accepted: true })
})

// The same defect one answer later. The lookup read the owner off whatever came back, so a 200 that
// is not a drop landed in the failed arm with a type error as the reason the reader is shown for a
// name that could not be checked: an honest state under a sentence about the wrong thing. The state
// is unchanged and the reason now says what happened.
test('a 200 that is not a drop is a lookup this page could not read, not a type error', async () => {
  lookup = () => Promise.resolve(new Response(JSON.stringify({ ok: true })))
  const { result } = await started('lunch')
  act(() => FakeXHR.last!.upload.onload!())
  act(() => result.current.cancel())
  await waitFor(() => expect(result.current.phase).toMatchObject({ name: 'unconfirmed', lookup: { state: 'failed' } }))
  const phase = result.current.phase
  if (phase.name !== 'unconfirmed' || phase.lookup.state !== 'failed') throw new Error('the lookup did not fail')
  expect(phase.lookup.reason).toBe('The server answered with something this page could not read as a drop.')
  expect(phase.lookup.reason).not.toMatch(/undefined|Cannot read propert/i)
})
