import { QueryClient, QueryClientProvider, type InfiniteData } from '@tanstack/react-query'
import { act, renderHook, waitFor } from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, expect, test, vi } from 'vitest'
import { keys, useComments, useReact } from './queries'
import type { Comment, Owner, Page } from './types'

afterEach(() => vi.unstubAllGlobals())

const me: Owner = { id: 'ME', email: 'me@example.com', name: 'Me' }
const c1: Comment = {
  id: 'C1', author: me, body: 'hi', createdAt: '2026-11-10T10:00:00Z', parentId: null, replies: [], version: null, resolved: null,
  via: null, anchor: null, number: null, editedAt: null, changeRequest: false, mentions: [], reactions: [],
}

function setup(status: number) {
  const calls: { method: string; url: string }[] = []
  let release: () => void = () => {}
  const gate = new Promise<void>((r) => (release = r))
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    calls.push({ method: init?.method ?? 'GET', url: String(input).replace(/^https?:\/\/[^/]+/, '') })
    if (init?.method === 'PUT' || init?.method === 'DELETE') {
      await gate
      if (status !== 204) return new Response(JSON.stringify({ title: 'Forbidden', status, detail: 'No.' }), { status })
      return new Response(null, { status: 204 })
    }
    return new Response(JSON.stringify({ items: [c1] }))
  }))
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  qc.setQueryData<InfiniteData<Page<Comment>>>(keys.comments('lunch'), { pages: [{ items: [c1] }], pageParams: [''] })
  const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={qc}>{children}</QueryClientProvider>
  const hook = renderHook(() => useReact('lunch', me), { wrapper })
  const shown = () => qc.getQueryData<InfiniteData<Page<Comment>>>(keys.comments('lunch'))!.pages[0].items[0].reactions
  return { calls, release, hook, shown }
}

test('a reaction shows at once and is sent as a PUT by name', async () => {
  const { calls, release, hook, shown } = setup(204)
  act(() => hook.result.current.mutate({ commentId: 'C1', emoji: 'heart', on: true }))
  await waitFor(() => expect(shown()).toEqual([{ emoji: 'heart', count: 1, mine: true, by: [me] }]))
  expect(calls).toContainEqual({ method: 'PUT', url: '/api/v1/drops/lunch/comments/C1/reactions/heart' })
  release()
  await waitFor(() => expect(hook.result.current.isSuccess).toBe(true))
})

test('a refused reaction is put back', async () => {
  const { release, hook, shown } = setup(403)
  act(() => hook.result.current.mutate({ commentId: 'C1', emoji: 'heart', on: true }))
  await waitFor(() => expect(shown()).toHaveLength(1))
  release()
  await waitFor(() => expect(hook.result.current.isError).toBe(true))
  expect(shown()).toEqual([])
})

test('taking one back is a DELETE', async () => {
  const { calls, release, hook } = setup(204)
  act(() => hook.result.current.mutate({ commentId: 'C1', emoji: 'tada', on: false }))
  release()
  await waitFor(() => expect(calls).toContainEqual({ method: 'DELETE', url: '/api/v1/drops/lunch/comments/C1/reactions/tada' }))
})

test('two quick toggles of one emoji go out one after the other, and the cache ends where the reader left it', async () => {
  const { calls, release, hook, shown } = setup(204)
  act(() => hook.result.current.mutate({ commentId: 'C1', emoji: 'heart', on: true }))
  act(() => hook.result.current.mutate({ commentId: 'C1', emoji: 'heart', on: false }))
  await waitFor(() => expect(shown()).toEqual([]))
  expect(calls.filter((c) => c.method !== 'GET')).toEqual([{ method: 'PUT', url: '/api/v1/drops/lunch/comments/C1/reactions/heart' }])
  release()
  await waitFor(() => expect(calls.filter((c) => c.method !== 'GET').map((c) => c.method)).toEqual(['PUT', 'DELETE']))
})

// A thread the server holds, two pages, with what each reaction did, for the tests that mount the
// comments query itself. holdPage1(n) can hold the nth read of the first page, holdPage2 the second
// page, and holdWrites every reaction request.
function threadServer(opts: { holdPage1?: (n: number) => Promise<void> | undefined; holdPage2?: Promise<void>; holdWrites?: Promise<void> } = {}) {
  const gets: string[] = []
  const given = new Set<string>()
  const c2: Comment = { ...c1, id: 'C2', body: 'older' }
  const withRx = (c: Comment): Comment => ({
    ...c,
    reactions: (['heart', 'tada'] as const).filter((e) => given.has(`${c.id}|${e}`)).map((emoji) => ({ emoji, count: 1, mine: true, by: [me] })),
  })
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = String(input).replace(/^https?:\/\/[^/]+/, '')
    if (init?.method === 'PUT' || init?.method === 'DELETE') {
      await opts.holdWrites
      const [, , , , , , id, , emoji] = url.split('/')
      if (init.method === 'PUT') given.add(`${id}|${emoji}`)
      else given.delete(`${id}|${emoji}`)
      return new Response(null, { status: 204 })
    }
    gets.push(url)
    if (url.includes('cursor=p2')) {
      await opts.holdPage2
      return new Response(JSON.stringify({ items: [withRx(c2)] }))
    }
    await opts.holdPage1?.(gets.filter((g) => !g.includes('cursor=')).length)
    return new Response(JSON.stringify({ items: [withRx(c1)], nextCursor: 'p2' }))
  }))
  // The test reads the result after render, so every change re-renders, not only the fields read in it.
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false, notifyOnChangeProps: 'all' } } })
  const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={qc}>{children}</QueryClientProvider>
  const hook = renderHook(() => ({ comments: useComments('lunch'), react: useReact('lunch', me) }), { wrapper })
  return { gets, hook }
}

const gate = () => {
  let release: () => void = () => {}
  const promise = new Promise<void>((r) => (release = r))
  return { promise, release }
}

test('a reaction does not cancel a Load more on its way', async () => {
  const page2 = gate()
  const { hook } = threadServer({ holdPage2: page2.promise })
  await waitFor(() => expect(hook.result.current.comments.data?.pages).toHaveLength(1))
  act(() => void hook.result.current.comments.fetchNextPage())
  await waitFor(() => expect(hook.result.current.comments.isFetchingNextPage).toBe(true))
  act(() => hook.result.current.react.mutate({ commentId: 'C1', emoji: 'heart', on: true }))
  page2.release()
  await waitFor(() => expect(hook.result.current.comments.data?.pages).toHaveLength(2))
  await waitFor(() => expect(hook.result.current.react.isSuccess).toBe(true))
  await waitFor(() => expect(hook.result.current.comments.data?.pages[0].items[0].reactions).toEqual([{ emoji: 'heart', count: 1, mine: true, by: [me] }]))
  expect(hook.result.current.comments.data?.pages[1].items[0].id).toBe('C2')
})

test('a reaction the server took does not reload the thread', async () => {
  const { gets, hook } = threadServer()
  await waitFor(() => expect(hook.result.current.comments.data?.pages).toHaveLength(1))
  const before = gets.length
  act(() => hook.result.current.react.mutate({ commentId: 'C1', emoji: 'heart', on: true }))
  await waitFor(() => expect(hook.result.current.react.isSuccess).toBe(true))
  await new Promise((r) => setTimeout(r, 20))
  expect(gets.length).toBe(before)
  expect(hook.result.current.comments.data?.pages[0].items[0].reactions).toHaveLength(1)
})

// The page a Load more brings is added to the pages it started from; the reaction made meanwhile is
// put back on top at once, so the pill does not go away while the request is still on its way.
test('a reaction made while a Load more is on its way stays in sight when the page lands', async () => {
  const page2 = gate()
  const writes = gate()
  const { hook } = threadServer({ holdPage2: page2.promise, holdWrites: writes.promise })
  await waitFor(() => expect(hook.result.current.comments.data?.pages).toHaveLength(1))
  act(() => void hook.result.current.comments.fetchNextPage())
  await waitFor(() => expect(hook.result.current.comments.isFetchingNextPage).toBe(true))
  act(() => hook.result.current.react.mutate({ commentId: 'C1', emoji: 'heart', on: true }))
  page2.release()
  await waitFor(() => expect(hook.result.current.comments.data?.pages).toHaveLength(2))
  expect(hook.result.current.comments.data?.pages[0].items[0].reactions).toEqual([{ emoji: 'heart', count: 1, mine: true, by: [me] }])
  writes.release()
  await waitFor(() => expect(hook.result.current.react.isSuccess).toBe(true))
})

// A refresh the first of two quick reactions cancelled is made again once both are done.
test('a refresh cancelled by quick reactions is made again after the last one', async () => {
  const refresh = gate()
  const { gets, hook } = threadServer({ holdPage1: (n) => (n === 2 ? refresh.promise : undefined) })
  await waitFor(() => expect(hook.result.current.comments.data?.pages).toHaveLength(1))
  act(() => void hook.result.current.comments.refetch())
  await waitFor(() => expect(gets).toHaveLength(2))
  act(() => hook.result.current.react.mutate({ commentId: 'C1', emoji: 'heart', on: true }))
  act(() => hook.result.current.react.mutate({ commentId: 'C1', emoji: 'tada', on: true }))
  await waitFor(() => expect(gets.filter((g) => !g.includes('cursor='))).toHaveLength(3))
  await waitFor(() => expect(hook.result.current.comments.data?.pages[0].items[0].reactions.map((r) => r.emoji)).toEqual(['heart', 'tada']))
  refresh.release()
})

// The reaction is done when the server took it; the reload that follows does not hold it, or the
// next reaction queued behind it.
test('a reaction is done once the server takes it, without waiting for the reload', async () => {
  const reads = gate()
  const { gets, hook } = threadServer({ holdPage1: (n) => (n >= 2 ? reads.promise : undefined) })
  await waitFor(() => expect(hook.result.current.comments.data?.pages).toHaveLength(1))
  act(() => void hook.result.current.comments.refetch())
  await waitFor(() => expect(gets).toHaveLength(2))
  act(() => hook.result.current.react.mutate({ commentId: 'C1', emoji: 'heart', on: true }))
  await waitFor(() => expect(hook.result.current.react.isSuccess).toBe(true))
  reads.release()
})
