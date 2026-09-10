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
import type { Site } from '../api/types'
import { summarize } from '../lib/collect'
import { zipFiles } from '../lib/zip'
import { useDeployFlow } from './useDeployFlow'

let client: QueryClient
const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={client}>{children}</QueryClientProvider>

const files = summarize([{ path: 'index.html', file: new File(['x'], 'index.html') }])
const site: Site = { slug: 'lunch', url: 'https://lunch.drop.example.com', owner: { id: 'A', email: 'a', name: 'A' }, retention: '7d', expiresAt: null, currentDeploy: null, createdAt: '', updatedAt: '' }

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

/** lookup is what the stubbed fetch answers for GET /api/v1/sites/lunch. */
let lookup: () => Promise<Response>

beforeEach(() => {
  client = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: 0 } } })
  lookup = () => Promise.resolve(new Response(JSON.stringify(site)))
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
      if (path === '/api/v1/sites/lunch') return lookup()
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
  act(() => void hook.result.current.start({ collection: files, slug, retention: '7d' }))
  await waitFor(() => expect(hook.result.current.phase.name).toBe('uploading'))
  return hook
}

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
