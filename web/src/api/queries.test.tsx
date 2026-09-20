import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test, vi } from 'vitest'
import { renderApp } from '../test/render'
import {
  keys,
  useAddViewer,
  useDeleteSite,
  useInstance,
  usePublishVersion,
  useRemoveViewer,
  useSite,
  useSiteVersions,
  useSites,
  useSlugAvailability,
  useUpdateRetention,
  useUpdateSite,
  useViewers,
} from './queries'

afterEach(() => vi.unstubAllGlobals())

const site = (retention: string) => ({
  slug: 'lunch-votes',
  url: 'http://lunch-votes.drop.localhost',
  owner: { id: 'A', email: 'a@example.com', name: 'Arman' },
  visibility: 'public',
  social: { likes: 0, comments: 0, likedByMe: false, bookmarkedByMe: false },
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
// is how a deleted site would otherwise still have a page. The thread is dropped beside it because
// the name is free again the moment the server answers, and a kept entry would show this site's
// comments under whatever is deployed at that address next.
test('deleting a site drops the detail cache a page like Update reads, and the thread with it', async () => {
  vi.stubGlobal('fetch', vi.fn(async () => new Response(null, { status: 204 })))
  const client = new QueryClient({ defaultOptions: { mutations: { retry: false } } })
  client.setQueryData(keys.site('lunch-votes'), site('7d'))
  client.setQueryData(keys.comments('lunch-votes'), { items: [comment] })
  render(
    <QueryClientProvider client={client}>
      <DeleteProbe />
    </QueryClientProvider>,
  )
  await userEvent.click(screen.getByRole('button', { name: 'delete' }))
  expect(await screen.findByRole('button', { name: 'deleted' })).toBeInTheDocument()
  expect(client.getQueryData(keys.site('lunch-votes'))).toBeUndefined()
  expect(client.getQueryData(keys.comments('lunch-votes'))).toBeUndefined()
})

/**
 * calls records every request a test made, as the three things a hook is responsible for: the
 * method, the path with whatever it encoded into it, and the body it chose to send. Asserting that
 * a mock was called says nothing about any of them, and these six hooks are almost entirely those
 * three decisions.
 */
type Call = { method: string; path: string; body: string | undefined; contentType: string | undefined }

function record(answer: (path: string, init?: RequestInit) => Response): Call[] {
  const calls: Call[] = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const path = String(input)
      calls.push({
        method: init?.method ?? 'GET',
        path,
        body: init?.body === undefined || init?.body === null ? undefined : String(init.body),
        contentType: (init?.headers as Record<string, string> | undefined)?.['Content-Type'],
      })
      return answer(path, init)
    }),
  )
  return calls
}

/**
 * quiet is renderApp's client without its gcTime of 0. The two cache assertions below are about
 * entries nothing is rendering, and a gcTime of 0 collects those the moment their last observer
 * goes, which would make "the old name was removed" true whatever the hook did.
 */
function quiet() {
  return new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
}

function mount(client: QueryClient, ui: React.ReactNode) {
  return render(<QueryClientProvider client={client}>{ui}</QueryClientProvider>)
}

function PatchProbe({ patch }: { patch: Parameters<ReturnType<typeof useUpdateSite>['mutate']>[0] }) {
  const update = useUpdateSite('lunch votes')
  return (
    <button type="button" onClick={() => update.mutate(patch)}>
      {update.isSuccess ? 'patched' : 'patch'}
    </button>
  )
}

test('useUpdateSite sends one PATCH carrying exactly the subset it was given', async () => {
  const calls = record(() => new Response(JSON.stringify(site('7d')), { status: 200 }))
  mount(quiet(), <PatchProbe patch={{ visibility: 'restricted' }} />)
  await userEvent.click(screen.getByRole('button', { name: 'patch' }))
  expect(await screen.findByRole('button', { name: 'patched' })).toBeInTheDocument()
  expect(calls[0]).toMatchObject({ method: 'PATCH', path: '/api/v1/sites/lunch%20votes', body: '{"visibility":"restricted"}' })
})

// A rename leaves the old name unreadable, so its detail entry is dropped rather than refetched: a
// refetch of it answers 404, and the page the caller navigates to is keyed by the new name.
//
// The history and the invitations are dropped with it, because the old address is free the moment
// the server answers: another site may take that name, and its page would otherwise open on this
// site's versions and invited addresses. The two availability answers go the same way, one for a
// name that has just become free and one for a name that has just been taken.
test('useUpdateSite on a rename drops everything keyed by the old name and keeps the new one fresh', async () => {
  record(() => new Response(JSON.stringify({ ...site('7d'), slug: 'dinner' }), { status: 200 }))
  const client = quiet()
  client.setQueryData(keys.site('lunch votes'), site('7d'))
  client.setQueryData(keys.versions('lunch votes'), { items: [version] })
  client.setQueryData(keys.viewers('lunch votes'), { items: [{ email: 'b@example.com', user: null, addedAt: '' }] })
  client.setQueryData(keys.comments('lunch votes'), { items: [comment] })
  client.setQueryData(keys.slug('lunch votes'), { available: false, reason: 'taken' })
  client.setQueryData(keys.slug('dinner'), { available: true })
  client.setQueryData(keys.site('dinner'), site('7d'))
  mount(client, <PatchProbe patch={{ slug: 'dinner' }} />)
  await userEvent.click(screen.getByRole('button', { name: 'patch' }))
  expect(await screen.findByRole('button', { name: 'patched' })).toBeInTheDocument()
  expect(client.getQueryData(keys.site('lunch votes'))).toBeUndefined()
  expect(client.getQueryData(keys.versions('lunch votes'))).toBeUndefined()
  expect(client.getQueryData(keys.viewers('lunch votes'))).toBeUndefined()
  expect(client.getQueryData(keys.comments('lunch votes'))).toBeUndefined()
  expect(client.getQueryData(keys.slug('lunch votes'))).toBeUndefined()
  expect(client.getQueryData(keys.slug('dinner'))).toBeUndefined()
  expect(client.getQueryState(keys.site('dinner'))?.isInvalidated).toBe(true)
})

// A change that is not a rename keeps the name's own entries: the history and the invitations are
// still this site's, and dropping them would make every visibility change a refetch of both.
test('useUpdateSite on a change of visibility leaves the name\'s other entries alone', async () => {
  record(() => new Response(JSON.stringify({ ...site('7d'), slug: 'lunch votes' }), { status: 200 }))
  const client = quiet()
  client.setQueryData(keys.versions('lunch votes'), { items: [version] })
  client.setQueryData(keys.viewers('lunch votes'), { items: [] })
  client.setQueryData(keys.comments('lunch votes'), { items: [comment] })
  mount(client, <PatchProbe patch={{ visibility: 'restricted' }} />)
  await userEvent.click(screen.getByRole('button', { name: 'patch' }))
  expect(await screen.findByRole('button', { name: 'patched' })).toBeInTheDocument()
  expect(client.getQueryData(keys.versions('lunch votes'))).toBeDefined()
  expect(client.getQueryData(keys.viewers('lunch votes'))).toBeDefined()
  expect(client.getQueryData(keys.comments('lunch votes'))).toBeDefined()
})

function VersionsProbe() {
  const versions = useSiteVersions('lunch votes')
  const publish = usePublishVersion('lunch votes')
  return (
    <div>
      <p>{versions.data ? `preview ${versions.data.items[0]?.previewUrl ?? 'none'} ${versions.data.items[0]?.live ? 'live' : 'draft'}` : 'waiting'}</p>
      <button type="button" onClick={() => publish.mutate('D 1')}>
        {publish.isSuccess ? 'published' : 'publish'}
      </button>
    </div>
  )
}

const comment = { id: 'C1', author: { id: 'A', email: 'a@example.com', name: 'Arman' }, body: 'looks right', createdAt: '' }
const version = { id: 'D 1', version: 7, status: 'ready', fileCount: 1, totalBytes: 1, source: 'web', createdAt: '', createdBy: { id: 'A', email: 'a@example.com', name: 'Arman' }, purged: false, live: false, previewUrl: 'https://v7--lunch-votes.drop.example.com' }

// The preview address is the server's: a host of the version's own, v<n>--<slug> under the base
// domain, where n is the version rather than the deploy id. Nothing here builds it, so the test
// asserts it arrives whole. The id keeps its space, because it is still what the publish path is
// built from and that path is what needs escaping.
test('useSiteVersions reads the history and hands the server preview address through unchanged', async () => {
  const calls = record(() => new Response(JSON.stringify({ items: [version] }), { status: 200 }))
  mount(quiet(), <VersionsProbe />)
  expect(await screen.findByText(`preview ${version.previewUrl} draft`)).toBeInTheDocument()
  expect(calls[0]).toMatchObject({ method: 'GET', path: '/api/v1/sites/lunch%20votes/deploys' })
})

// The 415 this guards against: internal/auth/middleware.go refuses a POST from a session that
// declares no media type, and this POST has no body to carry one.
test('usePublishVersion posts to the version with a media type and no body, and refreshes both reads', async () => {
  // The stub holds what the server would now say, so the history on screen after the publish can
  // only have come from a second read: a list the mutation never refreshed still says draft.
  let live = false
  const calls = record((path) => {
    if (path.endsWith('/publish')) {
      live = true
      return new Response(JSON.stringify(site('7d')), { status: 200 })
    }
    return new Response(JSON.stringify({ items: [{ ...version, live }] }), { status: 200 })
  })
  const client = quiet()
  client.setQueryData(keys.site('lunch votes'), site('7d'))
  mount(client, <VersionsProbe />)
  expect(await screen.findByText(/draft$/)).toBeInTheDocument()
  await userEvent.click(screen.getByRole('button', { name: 'publish' }))
  expect(await screen.findByRole('button', { name: 'published' })).toBeInTheDocument()
  const post = calls.find((c) => c.method === 'POST')
  expect(post).toMatchObject({ path: '/api/v1/sites/lunch%20votes/deploys/D%201/publish', body: undefined, contentType: 'application/json' })
  expect(await screen.findByText(/live$/)).toBeInTheDocument()
  // The site detail has no observer here, so an invalidation it never gets a refetch for is still
  // recorded against it, which is what the page in task 14 reads it back through.
  expect(client.getQueryState(keys.site('lunch votes'))?.isInvalidated).toBe(true)
})

function ViewersProbe({ enabled }: { enabled: boolean }) {
  const viewers = useViewers('lunch votes', enabled)
  const add = useAddViewer('lunch votes')
  const remove = useRemoveViewer('lunch votes')
  return (
    <div>
      <p>{`viewers ${viewers.data ? viewers.data.items.map((v) => v.email).join(',') : viewers.fetchStatus}`}</p>
      <button type="button" onClick={() => add.mutate('New@Example.com')}>add</button>
      <button type="button" onClick={() => remove.mutate('a b@example.com')}>remove</button>
    </div>
  )
}

// The route answers 403 to anyone but the owner or an admin, and it is only asked about a restricted
// site, so the caller's flag has to stop the request being made rather than hide its answer.
test('useViewers asks for nothing while it is disabled', async () => {
  const calls = record(() => new Response(JSON.stringify({ items: [] }), { status: 200 }))
  mount(quiet(), <ViewersProbe enabled={false} />)
  expect(await screen.findByText('viewers idle')).toBeInTheDocument()
  expect(calls).toHaveLength(0)
})

test('useAddViewer posts the address and useRemoveViewer puts it in the path, both refreshing the list', async () => {
  let held = ['old@example.com']
  const calls = record((path, init) => {
    if (init?.method === 'POST') {
      held = [...held, (JSON.parse(String(init.body)) as { email: string }).email]
      return new Response(JSON.stringify({ email: held[held.length - 1], user: null, addedAt: '' }), { status: 201 })
    }
    if (init?.method === 'DELETE') {
      held = held.filter((e) => e !== decodeURIComponent(path.split('/viewers/')[1] ?? ''))
      return new Response(null, { status: 204 })
    }
    return new Response(JSON.stringify({ items: held.map((email) => ({ email, user: null, addedAt: '' })) }), { status: 200 })
  })
  mount(quiet(), <ViewersProbe enabled />)
  expect(await screen.findByText('viewers old@example.com')).toBeInTheDocument()

  await userEvent.click(screen.getByRole('button', { name: 'add' }))
  // The list on screen can only say this after a refetch: the mutation never writes the cache.
  expect(await screen.findByText('viewers old@example.com,New@Example.com')).toBeInTheDocument()
  expect(calls.find((c) => c.method === 'POST')).toMatchObject({ path: '/api/v1/sites/lunch%20votes/viewers', body: '{"email":"New@Example.com"}' })

  held = ['old@example.com', 'a b@example.com']
  await userEvent.click(screen.getByRole('button', { name: 'remove' }))
  expect(await screen.findByText('viewers old@example.com')).toBeInTheDocument()
  expect(calls.find((c) => c.method === 'DELETE')).toMatchObject({ path: '/api/v1/sites/lunch%20votes/viewers/a%20b%40example.com' })
})
