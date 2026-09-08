import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test, vi } from 'vitest'
import { renderApp } from '../test/render'
import { keys, useDeleteSite, useInstance, useSite, useSites, useSlugAvailability, useUpdateRetention } from './queries'

afterEach(() => vi.unstubAllGlobals())

const site = (retention: string) => ({
  slug: 'lunch-votes',
  url: 'http://lunch-votes.drop.localhost',
  owner: { id: 'A', email: 'a@example.com', name: 'Arman' },
  retention,
  // The expiry the server derived from the policy travels with the retention, and it is the other
  // half of what a detail screen with a stale cache goes on showing.
  expiresAt: retention === '7d' ? '2026-09-08T00:00:00Z' : '2026-10-01T00:00:00Z',
  currentDeploy: null,
  createdAt: '2026-09-01T00:00:00Z',
  updatedAt: '2026-09-01T00:00:00Z',
})

/**
 * Probe holds both subscriptions at once, which is the arrangement the stale cache needs: the site
 * detail and a list are keyed differently, so a mutation that refreshes only the lists leaves this
 * component still showing the retention the server no longer has. Task 8 puts a retention dialog on
 * a screen shaped like this.
 */
function Probe() {
  const one = useSite('lunch-votes')
  const list = useSites(false, '')
  const update = useUpdateRetention('lunch-votes')
  return (
    <div>
      <p>{`one ${one.data?.retention ?? 'waiting'} until ${one.data?.expiresAt ?? 'waiting'}`}</p>
      <p>{`list ${list.data?.pages[0]?.items[0]?.retention ?? 'waiting'}`}</p>
      <button type="button" onClick={() => update.mutate('30d')}>
        Keep lunch-votes for 30 days
      </button>
    </div>
  )
}

test('updating retention refreshes the one site as well as the lists', async () => {
  // The stub keeps the retention the server holds, so a value on screen after the update can only
  // have come from a fresh read: a cache the mutation never touched still says 7d.
  let held = '7d'
  const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const path = String(input).split('?')[0]
    if (init?.method === 'PATCH') {
      held = (JSON.parse(String(init.body)) as { retention: string }).retention
      return new Response(JSON.stringify(site(held)), { status: 200 })
    }
    if (path === '/api/v1/sites/lunch-votes') return new Response(JSON.stringify(site(held)), { status: 200 })
    if (path === '/api/v1/sites') return new Response(JSON.stringify({ items: [site(held)] }), { status: 200 })
    return new Response(JSON.stringify({ title: 'Not found', status: 404 }), { status: 404 })
  })
  vi.stubGlobal('fetch', fetchMock)

  renderApp(<Probe />)
  expect(await screen.findByText('one 7d until 2026-09-08T00:00:00Z')).toBeInTheDocument()
  expect(await screen.findByText('list 7d')).toBeInTheDocument()

  await userEvent.click(screen.getByRole('button', { name: 'Keep lunch-votes for 30 days' }))
  expect(await screen.findByText('one 30d until 2026-10-01T00:00:00Z')).toBeInTheDocument()
  expect(await screen.findByText('list 30d')).toBeInTheDocument()
})

/** InstanceProbe reports the instance query's own state, with none of renderApp's test defaults. */
function InstanceProbe() {
  const instance = useInstance()
  return <p>{instance.isError ? `error ${instance.error.message}` : 'waiting'}</p>
}

test('a failed instance answer is an error at once, not a retry the reader waits behind', async () => {
  const fetchMock = vi.fn(
    async () =>
      new Response(JSON.stringify({ type: 'about:blank', title: 'Service unavailable', status: 503, detail: 'The store could not be reached. Try again in a moment.' }), {
        status: 503,
        headers: { 'Content-Type': 'application/problem+json' },
      }),
  )
  vi.stubGlobal('fetch', fetchMock)
  // A client with the production defaults, which are three retries with a growing delay. renderApp
  // turns retries off, so only a client like this one, or a real browser, shows what the reader gets:
  // the shell blocks on this answer, so every retry is another second of Loading before the error is
  // on screen, and in a background tab, where the retry timer is throttled, it is far longer than that.
  const client = new QueryClient()
  render(
    <QueryClientProvider client={client}>
      <InstanceProbe />
    </QueryClientProvider>,
  )
  expect(await screen.findByText(/^error /)).toHaveTextContent('The store could not be reached. Try again in a moment.')
  expect(fetchMock).toHaveBeenCalledTimes(1)
})

/** SlugProbe reports the availability query's own state, with none of renderApp's test defaults. */
function SlugProbe() {
  const check = useSlugAvailability('lunch', true)
  return <p>{check.isError ? `error ${check.error.message}` : `waiting ${check.status}`}</p>
}

test('a failed availability check is an error at once, not three retries under a field being typed into', async () => {
  const fetchMock = vi.fn(
    async () =>
      new Response(JSON.stringify({ type: 'about:blank', title: 'Service unavailable', status: 503, detail: 'The store could not be reached. Try again in a moment.' }), {
        status: 503,
        headers: { 'Content-Type': 'application/problem+json' },
      }),
  )
  vi.stubGlobal('fetch', fetchMock)
  // The production defaults are three retries with 1s, 2s and 4s of backoff, and status stays
  // pending throughout, so a failure would be invisible for about seven seconds while the reader
  // goes on typing. renderApp turns retries off and so cannot see any of that: only a client with
  // the real defaults, or a browser, can. The indicator is a courtesy next to a field, and the
  // server is the authority on the name either way, so the answer the form wants is the first one.
  const client = new QueryClient()
  render(
    <QueryClientProvider client={client}>
      <SlugProbe />
    </QueryClientProvider>,
  )
  expect(await screen.findByText(/^error /)).toHaveTextContent('The store could not be reached. Try again in a moment.')
  expect(fetchMock).toHaveBeenCalledTimes(1)
})

/** ListProbe reports the two list reads' own state, with none of renderApp's test defaults. */
function ListProbe() {
  const list = useSites(false, '')
  const one = useSite('lunch-votes')
  return <p>{`list ${list.status} one ${one.status}`}</p>
}

// The lists and the site detail are read with retries off, for the reason their neighbours are: the
// screen blocks on the answer, and while a retry is pending the query stays pending, so the reader
// sits at Loading for seconds with nothing to act on instead of reading the reason. Both screens
// offer Try again.
test('a failed list or site read is an error at once, not three retries behind a Loading line', async () => {
  const fetchMock = vi.fn(
    async () =>
      new Response(JSON.stringify({ type: 'about:blank', title: 'Service unavailable', status: 503, detail: 'The store could not be reached. Try again in a moment.' }), {
        status: 503,
        headers: { 'Content-Type': 'application/problem+json' },
      }),
  )
  vi.stubGlobal('fetch', fetchMock)
  const client = new QueryClient()
  render(
    <QueryClientProvider client={client}>
      <ListProbe />
    </QueryClientProvider>,
  )
  expect(await screen.findByText('list error one error')).toBeInTheDocument()
  expect(fetchMock).toHaveBeenCalledTimes(2)
})

/** DeleteProbe is the delete mutation on its own, so the assertion is about the cache and not a screen. */
function DeleteProbe() {
  const del = useDeleteSite('lunch-votes')
  return (
    <button type="button" onClick={() => del.mutate()}>
      {del.isSuccess ? 'deleted' : 'delete'}
    </button>
  )
}

// A delete is the one change no refetch can answer: the detail read for a site that is gone answers
// 404, so its cache entry is dropped rather than invalidated. Update reads exactly that entry, which
// is how a deleted site would otherwise still have a page.
test('deleting a site drops the detail cache a page like Update reads', async () => {
  vi.stubGlobal('fetch', vi.fn(async () => new Response(null, { status: 204 })))
  const client = new QueryClient({ defaultOptions: { mutations: { retry: false } } })
  client.setQueryData(keys.site('lunch-votes'), site('7d'))
  render(
    <QueryClientProvider client={client}>
      <DeleteProbe />
    </QueryClientProvider>,
  )
  await userEvent.click(screen.getByRole('button', { name: 'delete' }))
  expect(await screen.findByRole('button', { name: 'deleted' })).toBeInTheDocument()
  expect(client.getQueryData(keys.site('lunch-votes'))).toBeUndefined()
})
