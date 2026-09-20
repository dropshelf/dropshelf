import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test, vi } from 'vitest'
import { Route, Routes } from 'react-router'
import Site from './Site'
import type { Instance, Site as SiteT, Version, Viewer } from '../api/types'
import { renderApp } from '../test/render'

afterEach(() => vi.unstubAllGlobals())

const instance: Instance = {
  version: 't', authProvider: 'oidc', baseDomain: 'drop.example.com',
  retention: { default: '7d', presets: ['7d'], maxCustom: '365d', allowPinned: true },
  limits: { maxZipBytes: 1, maxFiles: 1, maxFileBytes: 1, maxTotalBytes: 1, maxSitesPerUser: 0 },
  tokens: { defaultTTL: '90d', maxTTL: '365d' }, deploy: { keepHistory: 5 },
  social: { maxCommentBytes: 4096 }, profiles: { maxAvatarBytes: 2097152, maxBioBytes: 1024 },
}
const me = { id: 'A', email: 'alice@example.com', name: 'Alice', admin: false, bio: '', avatarUrl: null }
const alice = { id: 'A', email: 'alice@example.com', name: 'Alice' }

// The preview addresses are the server's, printed as they arrived. They are deliberately under a
// base domain no fixture on this page supplies: the instance answers drop.example.com, so a table
// that assembled the link from the version, the slug and the base domain could not produce these
// and fails on contact. That device is the test's own, and it holds however much of the page a
// future refactor gives the table access to. The three versions are distinct and descend with the
// rows on purpose too: a column off by one, or a row whose link points at its neighbour's address,
// would pass every assertion below if two rows shared a number.
const newest: Version = { id: 'D2', version: 3, status: 'live', fileCount: 3, totalBytes: 1500, source: 'web', createdAt: '2026-09-14T10:00:00Z', createdBy: alice, purged: false, live: true, previewUrl: 'https://v3--lunch.preview.example.com' }
const draft: Version = { ...newest, id: 'D1', version: 2, status: 'ready', source: 'api', live: false, createdAt: '2026-09-13T10:00:00Z', previewUrl: 'https://v2--lunch.preview.example.com' }
const gone: Version = { ...newest, id: 'D0', version: 1, status: 'superseded', live: false, purged: true, createdAt: '2026-09-12T10:00:00Z', previewUrl: undefined }
const site: SiteT = { slug: 'lunch', url: 'https://lunch.drop.example.com', owner: alice, visibility: 'public', social: { likes: 0, comments: 0, likedByMe: false, bookmarkedByMe: false }, retention: '7d', expiresAt: null, currentDeploy: newest, createdAt: '', updatedAt: '' }

/** history is what the server would answer once liveId is the live one, so the table after a publish can only be a fresh read. */
function history(liveId: string): Version[] {
  return [newest, draft, gone].map((v) => {
    if (v.purged) return v
    if (v.id === liveId) return { ...v, live: true, status: 'live' }
    return { ...v, live: false, status: v.status === 'live' ? 'superseded' : v.status }
  })
}

type Call = { method: string; url: string; body?: string }

function server(opts: { site?: SiteT; me?: typeof me; viewers?: Viewer[] } = {}) {
  const calls: Call[] = []
  let current = opts.site ?? site
  let viewers = opts.viewers ?? []
  let liveId = 'D2'
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = String(input).replace(/^https?:\/\/[^/]+/, '')
    const method = init?.method ?? 'GET'
    calls.push({ method, url, body: init?.body as string | undefined })
    if (url === '/api/v1/instance') return new Response(JSON.stringify(instance))
    if (url === '/api/v1/me') return new Response(JSON.stringify(opts.me ?? me))
    if (url === '/api/v1/slugs/dinner') return new Response(JSON.stringify({ available: true }))
    if (url === '/api/v1/slugs/taken') return new Response(JSON.stringify({ available: false, reason: 'taken', suggestions: ['lunch-2', 'lunch-7'] }))
    // The page carries a comments section for every reader, and an empty thread is what this suite's
    // fixtures are about: without it the page would render a comments failure under every assertion
    // here, which is one more alert on screen than any of these tests means to put there.
    if (url === `/api/v1/sites/${current.slug}/comments`) return new Response(JSON.stringify({ items: [] }))
    if (url === `/api/v1/sites/${current.slug}/deploys`) return new Response(JSON.stringify({ items: history(liveId) }))
    if (url === `/api/v1/sites/${current.slug}/viewers` && method === 'POST') {
      const v: Viewer = { email: (JSON.parse(init?.body as string) as { email: string }).email.toLowerCase(), user: null, addedAt: '' }
      viewers = [...viewers, v]
      return new Response(JSON.stringify(v), { status: 201 })
    }
    if (url === `/api/v1/sites/${current.slug}/viewers`) return new Response(JSON.stringify({ items: viewers }))
    if (url.startsWith(`/api/v1/sites/${current.slug}/viewers/`) && method === 'DELETE') {
      viewers = viewers.filter((v) => !url.endsWith(encodeURIComponent(v.email)))
      return new Response(null, { status: 204 })
    }
    const publish = url.match(new RegExp(`^/api/v1/sites/${current.slug}/deploys/([^/]+)/publish$`))
    if (publish && method === 'POST') {
      liveId = publish[1]
      current = { ...current, currentDeploy: { ...draft, status: 'live' } }
      return new Response(JSON.stringify(current))
    }
    if (url === `/api/v1/sites/${current.slug}` && method === 'PATCH') {
      const patch = JSON.parse(init?.body as string) as { slug?: string; visibility?: SiteT['visibility'] }
      current = { ...current, slug: patch.slug ?? current.slug, visibility: patch.visibility ?? current.visibility, url: `https://${patch.slug ?? current.slug}.drop.example.com` }
      return new Response(JSON.stringify(current))
    }
    if (url === `/api/v1/sites/${current.slug}`) return new Response(JSON.stringify(current))
    return new Response(JSON.stringify({ title: 'Not found', status: 404 }), { status: 404 })
  }))
  return calls
}

function mount(route = '/sites/lunch') {
  return renderApp(
    <Routes>
      <Route path="sites/:slug" element={<Site />} />
    </Routes>,
    { route },
  )
}

const rowsOf = async () => within(await screen.findByRole('table', { name: /versions/i })).getAllByRole('row').slice(1)

test('shows the versions with the server preview addresses and makes an older one live', async () => {
  const calls = server()
  mount()
  const rows = await rowsOf()
  expect(rows).toHaveLength(3)
  expect(within(rows[0]).getByText('Live')).toBeInTheDocument()
  // The column is named, because rowsOf drops the header row and every assertion below reads the
  // body: without this, deleting the header leaves a data column a screen reader cannot name and
  // the suite green.
  expect(within(await screen.findByRole('table', { name: /versions/i }))
    .getByRole('columnheader', { name: 'Version' })).toBeInTheDocument()
  // The version is what the preview address names, so the row and the URL are recognisably the
  // same thing. The controls are labelled by it too: they used to announce a 26-character ULID.
  expect(within(rows[0]).getByText('v3')).toBeInTheDocument()
  expect(within(rows[1]).getByText('v2')).toBeInTheDocument()
  expect(within(rows[2]).getByText('v1')).toBeInTheDocument()
  // The label and the address have to name the same version, which is why the fixtures use three
  // distinct numbers: with two rows sharing one URL, a crossed link passes.
  expect(within(rows[0]).getByRole('link', { name: 'Preview version v3' }))
    .toHaveAttribute('href', 'https://v3--lunch.preview.example.com')
  expect(within(rows[1]).getByRole('link', { name: 'Preview version v2' }))
    .toHaveAttribute('href', 'https://v2--lunch.preview.example.com')
  expect(within(rows[1]).getByRole('button', { name: 'Make live version v2' })).toBeInTheDocument()
  // Where each upload came from, which is a column of its own: the live one was dropped on the
  // dashboard and the draft was sent with a token.
  expect(within(rows[0]).getByText('Dashboard')).toBeInTheDocument()
  expect(within(rows[1]).getByText('API')).toBeInTheDocument()
  // A preview is a different address rather than a mode this site's address is put into, so there is
  // nothing to switch off and the page offers no way to: the site's own address always serves live.
  expect(screen.queryByRole('link', { name: /stop previewing/i })).not.toBeInTheDocument()
  // A version whose objects are gone has no previewUrl from the server, so it is offered neither
  // preview nor publish: both would be a 404 at the site host.
  expect(within(rows[2]).getByText(/no longer available/i)).toBeInTheDocument()
  // Not only the link role: an anchor rendered with an undefined href is not a link to a screen
  // reader either, and it would still put the word in the row with nothing behind it.
  expect(within(rows[2]).queryByRole('link', { name: /preview/i })).not.toBeInTheDocument()
  expect(within(rows[2]).queryByText('Preview')).not.toBeInTheDocument()
  expect(within(rows[2]).queryByRole('button', { name: /make live/i })).not.toBeInTheDocument()

  await userEvent.click(within(rows[1]).getByRole('button', { name: /make live/i }))
  await vi.waitFor(() => expect(calls).toContainEqual(expect.objectContaining({ method: 'POST', url: '/api/v1/sites/lunch/deploys/D1/publish' })))
  expect(calls.filter((c) => c.method === 'POST').map((c) => c.url)).toEqual(['/api/v1/sites/lunch/deploys/D1/publish'])

  // The publish is only done when the table says so, and one version is live at a time.
  const table = await screen.findByRole('table', { name: /versions/i })
  await vi.waitFor(() => expect(within(within(table).getAllByRole('row')[2]).getByText('Live')).toBeInTheDocument())
  expect(within(table).getAllByText('Live')).toHaveLength(1)
  expect(within(within(table).getAllByRole('row')[1]).getByText('Previous')).toBeInTheDocument()
})

test('renames the site and follows the new name', async () => {
  const calls = server()
  mount()
  await userEvent.click(await screen.findByRole('button', { name: /rename/i }))
  const field = await screen.findByRole('textbox', { name: /new name/i })
  await userEvent.clear(field)
  await userEvent.type(field, 'dinner')
  await screen.findByText('Available')
  expect(calls).toContainEqual(expect.objectContaining({ method: 'GET', url: '/api/v1/slugs/dinner' }))
  await userEvent.click(screen.getByRole('button', { name: 'Save' }))
  await vi.waitFor(() => expect(calls).toContainEqual(expect.objectContaining({ method: 'PATCH', url: '/api/v1/sites/lunch', body: '{"slug":"dinner"}' })))
  expect(await screen.findByRole('heading', { name: 'dinner' })).toBeInTheDocument()
  // The reader is looking at the renamed site, not at a page still reading the old name.
  expect(screen.getByRole('link', { name: 'dinner.drop.example.com' })).toBeInTheDocument()
  expect(screen.queryByRole('heading', { name: 'lunch' })).not.toBeInTheDocument()
})

test('a taken name cannot be saved and the server\'s free names are offered instead', async () => {
  const calls = server()
  mount()
  await userEvent.click(await screen.findByRole('button', { name: /rename/i }))
  const field = await screen.findByRole('textbox', { name: /new name/i })
  await userEvent.clear(field)
  await userEvent.type(field, 'taken')
  expect(await screen.findByText(/already in use/i)).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled()
  expect(calls.filter((c) => c.method === 'PATCH')).toEqual([])
  // The alternatives are the server's, and picking one fills the field so the check runs again.
  expect(screen.getByRole('button', { name: 'Use lunch-7' })).toBeInTheDocument()
  await userEvent.click(screen.getByRole('button', { name: 'Use lunch-2' }))
  expect(field).toHaveValue('lunch-2')
})

test('the visibility choice is sent and only a restricted site asks for viewers', async () => {
  const calls = server()
  mount()
  const select = await screen.findByRole('combobox', { name: /visibility/i })
  expect(select).toHaveValue('public')
  expect(screen.queryByRole('textbox', { name: /invite/i })).not.toBeInTheDocument()
  await userEvent.selectOptions(select, 'restricted')
  await vi.waitFor(() => expect(calls).toContainEqual(expect.objectContaining({ method: 'PATCH', url: '/api/v1/sites/lunch', body: '{"visibility":"restricted"}' })))
  expect(await screen.findByRole('textbox', { name: /invite/i })).toBeInTheDocument()
})

test('restricted shows the viewers list, adds one and removes that one', async () => {
  const calls = server({ site: { ...site, visibility: 'restricted' }, viewers: [{ email: 'carol@example.com', user: null, addedAt: '' }] })
  mount()
  const select = await screen.findByRole('combobox', { name: /visibility/i })
  expect(select).toHaveValue('restricted')
  expect(await screen.findByText('carol@example.com')).toBeInTheDocument()

  await userEvent.type(screen.getByRole('textbox', { name: /invite/i }), 'Bob@Example.com')
  await userEvent.click(screen.getByRole('button', { name: /add viewer/i }))
  // The address as it was typed: folding it to lower case is the server's decision, not this form's.
  await vi.waitFor(() => expect(calls).toContainEqual(expect.objectContaining({ method: 'POST', url: '/api/v1/sites/lunch/viewers', body: '{"email":"Bob@Example.com"}' })))
  expect(await screen.findByText('bob@example.com')).toBeInTheDocument()

  await userEvent.click(screen.getByRole('button', { name: 'Remove bob@example.com' }))
  await vi.waitFor(() => expect(screen.queryByText('bob@example.com')).not.toBeInTheDocument())
  expect(calls.filter((c) => c.method === 'DELETE').map((c) => c.url)).toEqual(['/api/v1/sites/lunch/viewers/bob%40example.com'])
  expect(screen.getByText('carol@example.com')).toBeInTheDocument()
})

test('someone who can see the site but not manage it is offered nothing that would be refused', async () => {
  const calls = server({ me: { ...me, id: 'Z', email: 'z@example.com' } })
  mount()
  const rows = await rowsOf()
  expect(rows).toHaveLength(3)
  expect(screen.queryByRole('button', { name: /rename/i })).not.toBeInTheDocument()
  expect(screen.queryByRole('button', { name: /make live/i })).not.toBeInTheDocument()
  expect(screen.queryByRole('combobox', { name: /visibility/i })).not.toBeInTheDocument()
  expect(screen.queryByRole('textbox', { name: /invite/i })).not.toBeInTheDocument()
  // Both preview paths are the manager's at the site host, so neither is offered here.
  expect(screen.queryByRole('link', { name: /preview/i })).not.toBeInTheDocument()
  expect(screen.queryByRole('link', { name: /stop previewing/i })).not.toBeInTheDocument()
  expect(calls.map((c) => c.url)).not.toContain('/api/v1/sites/lunch/viewers')
})

test('a name the reader may not see is the same answer as a name that is gone', async () => {
  server()
  mount('/sites/secret')
  expect(await screen.findByRole('alert')).toHaveTextContent(/no site called secret/i)
  expect(screen.queryByRole('table', { name: /versions/i })).not.toBeInTheDocument()
})
