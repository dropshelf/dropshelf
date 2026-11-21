import { act, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test, vi } from 'vitest'
import App from './App'
import { renderApp } from './test/render'

afterEach(() => {
  vi.unstubAllGlobals()
  window.history.pushState({}, '', '/')
  localStorage.clear()
  sessionStorage.clear()
})

type Route = () => Response | Promise<Response>

function fakeFetch(routes: Record<string, Route>) {
  return vi.fn(async (input: RequestInfo | URL) => {
    const url = typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url
    const path = url.replace(/^https?:\/\/[^/]+/, '').split('?')[0]
    const hit = routes[path]
    return hit ? await hit() : new Response(JSON.stringify({ title: 'Not found', status: 404 }), { status: 404 })
  })
}

const problem = (status: number, title: string, detail?: string): Route => () =>
  new Response(JSON.stringify({ type: 'about:blank', title, status, detail }), { status, headers: { 'Content-Type': 'application/problem+json' } })
const json = (v: unknown): Route => () => new Response(JSON.stringify(v), { status: 200 })
/** later answers after every immediate answer has been delivered, which fixes the order two queries settle in. */
const later = (v: unknown): Route => async () => {
  await new Promise((resolve) => setTimeout(resolve, 10))
  return new Response(JSON.stringify(v), { status: 200 })
}
/** onceThen answers with first the first time and with rest afterwards, so a retry can be shown to work rather than only to be offered. */
const onceThen = (first: Route, rest: Route): Route => {
  let used = false
  return () => {
    const hit = used ? rest : first
    used = true
    return hit()
  }
}
/** held keeps a request in flight until the returned release is called, which holds its query pending for as long as the test needs. */
function held(v: unknown): [Route, () => void] {
  let release = () => {}
  const route: Route = () =>
    new Promise<Response>((resolve) => {
      release = () => resolve(new Response(JSON.stringify(v), { status: 200 }))
    })
  return [route, () => release()]
}
/** settle lets every answer already delivered finish being processed and rendered. */
const settle = () => act(async () => new Promise((resolve) => setTimeout(resolve, 0)))
const arman = { id: 'A', email: 'a@example.com', name: 'Arman', admin: false, bio: '', avatarUrl: null, limits: { maxDrops: 100, maxLiveBytes: 1073741824 } }
const instance = { version: 't', types: ['site'], authProvider: 'none', baseDomain: 'drop.localhost', retention: { default: '7d', presets: ['1d', '7d'], maxCustom: '365d', allowForever: true }, limits: { maxZipBytes: 1, maxFiles: 1, maxFileBytes: 1, maxTotalBytes: 1, maxDropsPerUser: 0, maxLiveBytesPerUser: 0 }, tokens: { defaultTTL: '90d', maxTTL: '365d' }, deploy: { keepHistory: 5, keepDrafts: 5 }, visibility: { allowPrivate: true }, social: { maxCommentBytes: 4096 }, profiles: { maxAvatarBytes: 2097152, maxBioBytes: 1024 }, platform: { db: { enabled: false }, assets: { enabled: false } }, mcp: { url: 'https://drop.example.com/mcp', oauth: true } }

test('a 401 shows the signed-out screen with a login link back to here', async () => {
  vi.stubGlobal('fetch', fakeFetch({ '/api/v1/me': problem(401, 'Unauthorized') }))
  // SignedOut reads the browser's location, not the router's, because the server only accepts an
  // absolute same-origin return_to: ValidReturnTo in internal/auth/login.go compares its scheme,
  // port and host, and a path on its own is refused. jsdom is moved to the rendered route so the two
  // agree the way BrowserRouter makes them agree in the real app.
  const here = '/drops/lunch-votes/update?all=true'
  window.history.pushState({}, '', here)
  renderApp(<App />, { route: here })
  const link = await screen.findByRole('link', { name: 'Sign in' })
  const href = link.getAttribute('href') ?? ''
  expect(href.startsWith('/auth/login?return_to=')).toBe(true)
  const returnTo = new URL(href, window.location.origin).searchParams.get('return_to')
  expect(returnTo).toBe(`${window.location.origin}${here}`)
})

test('a 503 says the sign-in could not be checked and offers a retry, never the sign-in screen', async () => {
  vi.stubGlobal('fetch', fakeFetch({ '/api/v1/me': onceThen(problem(503, 'Service unavailable', 'The store could not be reached. Try again in a moment.'), json(arman)), '/api/v1/instance': json(instance) }))
  renderApp(<App />)
  const alert = await screen.findByRole('alert')
  expect(screen.getByRole('heading', { level: 1 })).toHaveTextContent('Dropshelf can’t check your sign-in')
  expect(alert).toHaveTextContent('You’re still signed in. The server didn’t answer, so try again in a moment.')
  expect(screen.queryByRole('link', { name: /sign in/i })).not.toBeInTheDocument()
  await userEvent.click(screen.getByRole('button', { name: 'Try again' }))
  expect(await screen.findByText('Arman')).toBeInTheDocument()
})

test('no answer at all asks the reader to check their connection, without the fetch error text', async () => {
  vi.stubGlobal('fetch', vi.fn(async () => {
    throw new TypeError('Failed to fetch')
  }))
  renderApp(<App />)
  const alert = await screen.findByRole('alert')
  expect(alert).toHaveTextContent('Dropshelf didn’t answer')
  expect(alert).toHaveTextContent('Check your connection, then try again.')
  expect(alert).not.toHaveTextContent('Failed to fetch')
  expect(screen.queryByRole('link', { name: /sign in/i })).not.toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Try again' })).toBeInTheDocument()
})

test('an answer from /api/me is remembered, so a later 401 in this browser reads as a session that ended', async () => {
  vi.stubGlobal('fetch', fakeFetch({ '/api/v1/me': json(arman), '/api/v1/instance': json(instance) }))
  renderApp(<App />)
  expect(await screen.findByText('Arman')).toBeInTheDocument()
  expect(localStorage.getItem('od.session')).toBe('true')
})

test('a signed-in user sees the shell, and the open-access banner in none mode', async () => {
  vi.stubGlobal('fetch', fakeFetch({
    '/api/v1/me': json({ ...arman, admin: true }),
    '/api/v1/instance': json(instance),
    '/api/v1/drops': json({ items: [] }),
    '/api/v1/me/bookmarks': json({ items: [] }),
  }))
  renderApp(<App />)
  expect(await screen.findByText('Arman')).toBeInTheDocument()
  expect(screen.getByRole('complementary', { name: 'Sidebar' })).toBeInTheDocument()
  expect(screen.getByRole('heading', { level: 1, name: 'Home' })).toBeInTheDocument()
  expect(await screen.findByRole('status', { name: /open access/i })).toBeInTheDocument()
})

// Home is the root for every member: every drop they can see, read with all=true. Your drops has
// its own address, and the old Everyone's address is nothing.
test('Home is the root for a member, My drops is at /mine, and /everyone is gone', async () => {
  const spy = fakeFetch({ '/api/v1/me': json(arman), '/api/v1/instance': json(instance), '/api/v1/drops': json({ items: [] }), '/api/v1/me/bookmarks': json({ items: [] }) })
  vi.stubGlobal('fetch', spy)
  const a = renderApp(<App />, { route: '/' })
  expect(await screen.findByRole('heading', { level: 1, name: 'Home' })).toBeInTheDocument()
  await waitFor(() => expect(spy.mock.calls.map((c) => String(c[0]))).toContainEqual(expect.stringContaining('/api/v1/drops?all=true')))
  a.unmount()
  const b = renderApp(<App />, { route: '/mine' })
  expect(await screen.findByRole('heading', { level: 1, name: 'My drops' })).toBeInTheDocument()
  b.unmount()
  renderApp(<App />, { route: '/everyone' })
  expect(await screen.findByRole('heading', { level: 1, name: 'Page not found' })).toBeInTheDocument()
})

test('the shell routes to each page, and an unknown path offers the way back', async () => {
  const lunch = { name: null, description: null, slug: 'lunch', type: 'site', url: 'https://lunch.drop.localhost', owner: arman, visibility: 'public', role: 'owner' as const, social: { likes: 0, comments: 0, likedByMe: false, bookmarkedByMe: false, openChangeRequests: 0 }, retention: '7d', expiresAt: null, currentDeploy: null, createdAt: '', updatedAt: '' }
  vi.stubGlobal('fetch', fakeFetch({
    '/api/v1/me': json(arman),
    '/api/v1/instance': json(instance),
    '/api/v1/drops/lunch': json(lunch),
    '/api/v1/drops/lunch/deploys': json({ items: [] }),
    '/api/v1/users/A': json({ ...arman, avatarUrl: null, dropCount: 0, createdAt: '' }),
    '/api/v1/users/A/drops': json({ items: [] }),
    '/api/v1/me/bookmarks': json({ items: [] }),
  }))
  const tokens = renderApp(<App />, { route: '/tokens' })
  // The old Tokens address lands on the page that took the tokens in.
  expect(await screen.findByRole('heading', { level: 1, name: 'Connections' })).toBeInTheDocument()
  tokens.unmount()
  // A drop's address opens the viewer over the dashboard.
  const detail = renderApp(<App />, { route: '/drops/lunch' })
  expect(await screen.findByRole('dialog', { name: 'lunch.drop.localhost' })).toBeInTheDocument()
  detail.unmount()
  // The old update address lands on the drop, where a new version is uploaded from Versions.
  const update = renderApp(<App />, { route: '/drops/lunch/update' })
  expect(await screen.findByRole('dialog', { name: 'lunch.drop.localhost' })).toBeInTheDocument()
  update.unmount()
  // The header's account menu and every owner cell link here, so this route existing is what keeps
  // those links off the unknown-path page.
  const profile = renderApp(<App />, { route: '/users/A' })
  expect(await screen.findByRole('heading', { level: 2 })).toHaveAccessibleName('Drops, 0')
  profile.unmount()
  renderApp(<App />, { route: '/nope' })
  expect(await screen.findByRole('heading', { level: 1, name: 'Page not found' })).toBeInTheDocument()
  expect(screen.getByRole('link', { name: 'Go to Home' })).toHaveAttribute('href', '/')
})

// The header links an admin to the first of these, and each screen links to the other two, so the
// three routes existing is what keeps those links off the unknown-path page. A member who is not an
// admin gets that page at the same address.
test('the admin screens are routed for an admin, and are not there for anyone else', async () => {
  const admin = { ...arman, admin: true }
  vi.stubGlobal('fetch', fakeFetch({
    '/api/v1/me': json(admin),
    '/api/v1/instance': json(instance),
    '/api/v1/admin/users': json({ items: [] }),
    '/api/v1/admin/drops': json({ items: [] }),
    '/api/v1/admin/settings': json({ config: 'listen: :8080\n', version: 't', reaperLastRun: null }),
  }))
  for (const [route, heading] of [['/admin/users', 'Users'], ['/admin/drops', 'Drops'], ['/admin/settings', 'Settings']]) {
    const page = renderApp(<App />, { route })
    expect(await screen.findByRole('heading', { name: heading })).toBeInTheDocument()
    expect(screen.getByRole('navigation', { name: 'Admin' })).toBeInTheDocument()
    page.unmount()
  }

  vi.stubGlobal('fetch', fakeFetch({ '/api/v1/me': json(arman), '/api/v1/instance': json(instance) }))
  renderApp(<App />, { route: '/admin/users' })
  expect(await screen.findByRole('heading', { level: 1, name: 'Page not found' })).toBeInTheDocument()
  expect(screen.queryByRole('heading', { name: 'Users' })).not.toBeInTheDocument()
})

test('the shell waits for the instance answer rather than rendering without it', async () => {
  const [instanceRoute, release] = held(instance)
  vi.stubGlobal('fetch', fakeFetch({ '/api/v1/me': json(arman), '/api/v1/instance': instanceRoute }))
  renderApp(<App />)
  // The me answer has been delivered and processed by now, so a shell that renders on me alone would
  // already have the name on screen with the settings its screens read their bounds from still missing.
  await settle()
  expect(screen.getByRole('status')).toHaveTextContent('Loading')
  expect(screen.queryByText('Arman')).not.toBeInTheDocument()
  release()
  expect(await screen.findByText('Arman')).toBeInTheDocument()
})

test('a failed instance answer reports the reason and retries, instead of a shell with no settings', async () => {
  vi.stubGlobal('fetch', fakeFetch({
    '/api/v1/me': json(arman),
    '/api/v1/instance': onceThen(problem(503, 'Service unavailable', 'The store could not be reached. Try again in a moment.'), json(instance)),
  }))
  renderApp(<App />)
  const alert = await screen.findByRole('alert')
  expect(alert).toHaveTextContent('Dropshelf can’t load its settings')
  expect(alert).toHaveTextContent('The server didn’t answer, so try again in a moment.')
  expect(screen.queryByText('Arman')).not.toBeInTheDocument()
  // A 503 is the server failing to answer, so it must not offer the sign-in screen from either query.
  expect(screen.queryByRole('link', { name: 'Sign in' })).not.toBeInTheDocument()
  await userEvent.click(screen.getByRole('button', { name: 'Try again' }))
  expect(await screen.findByText('Arman')).toBeInTheDocument()
  expect(await screen.findByRole('status', { name: /open access/i })).toBeInTheDocument()
})

test('a 401 on the instance answer is still a signed-out user', async () => {
  // Both routes sit behind one authenticator (auth.Require wraps the whole mux in internal/api/router.go),
  // so a session that ends between the two answers arrives as a 401 on whichever answered second.
  vi.stubGlobal('fetch', fakeFetch({
    '/api/v1/me': json(arman),
    '/api/v1/instance': problem(401, 'Unauthorized', 'Log in or present a bearer token.'),
  }))
  renderApp(<App />)
  expect(await screen.findByRole('link', { name: 'Sign in' })).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Try again' })).not.toBeInTheDocument()
})

test('an instance with sign-in shows no open-access banner', async () => {
  // me answers last, so the instance answer is already rendered by the time the name appears and
  // the missing banner is a decision rather than a query still in flight.
  vi.stubGlobal('fetch', fakeFetch({
    '/api/v1/me': later(arman),
    '/api/v1/instance': json({ ...instance, authProvider: 'oidc' }),
  }))
  renderApp(<App />)
  expect(await screen.findByText('Arman')).toBeInTheDocument()
  expect(screen.getByRole('heading', { name: 'Home' })).toBeInTheDocument()
  expect(screen.queryByRole('status', { name: /open access/i })).not.toBeInTheDocument()
})

// Old dashboard addresses are not redirected (design 2026-10-02 section 4.9): a bookmarked /sites/...
// is the unknown-path page, inside the shell, with the way back.
test('an old /sites address is the unknown-path page, with the header and the way back', async () => {
  vi.stubGlobal('fetch', fakeFetch({ '/api/v1/me': json(arman), '/api/v1/instance': json(instance) }))
  renderApp(<App />, { route: '/sites/lunch' })
  expect(await screen.findByRole('heading', { level: 1, name: 'Page not found' })).toBeInTheDocument()
  expect(screen.getByRole('banner')).toBeInTheDocument()
  expect(screen.getByRole('link', { name: 'Go to Home' })).toHaveAttribute('href', '/')
})

// The viewer sits over the page it was opened from, which the card put in the location state, and
// the breadcrumb names that page, not Home.
test('the breadcrumb inside the viewer names the page it opened over', async () => {
  const lunch = { name: null, description: null, slug: 'lunch', type: 'site', url: 'https://lunch.drop.localhost', owner: { ...arman, id: 'B' }, visibility: 'public', role: 'viewer' as const, social: { likes: 0, comments: 0, likedByMe: false, bookmarkedByMe: true, openChangeRequests: 0 }, retention: '7d', expiresAt: null, currentDeploy: null, createdAt: '2026-10-01T00:00:00Z', updatedAt: '2026-10-01T00:00:00Z' }
  vi.stubGlobal('fetch', fakeFetch({
    '/api/v1/me': json(arman),
    '/api/v1/instance': json(instance),
    '/api/v1/drops': json({ items: [] }),
    '/api/v1/drops/lunch': json(lunch),
    '/api/v1/drops/lunch/deploys': json({ items: [] }),
    '/api/v1/me/bookmarks': json({ items: [lunch] }),
  }))
  renderApp(<App />, { route: '/bookmarks' })
  await userEvent.click(await screen.findByRole('link', { name: 'lunch.drop.localhost' }))
  await screen.findByRole('dialog', { name: 'lunch.drop.localhost' })
  const crumbs = within(screen.getByRole('navigation', { name: 'Breadcrumb', hidden: true })).getAllByRole('listitem', { hidden: true }).map((li) => li.textContent)
  expect(crumbs).toEqual(['Bookmarks', '/', 'lunch'])
})

// Home has no count in the sidebar: it is every drop the reader can see, a number that says little,
// and the sidebar reads no listing just to count it.
test('the sidebar shows no count on Home and reads no Home listing for one', async () => {
  const spy = fakeFetch({ '/api/v1/me': json(arman), '/api/v1/instance': json(instance), '/api/v1/drops': json({ items: [], total: 42 }), '/api/v1/me/bookmarks': json({ items: [] }) })
  vi.stubGlobal('fetch', spy)
  renderApp(<App />, { route: '/mine' })
  const browse = await screen.findByRole('list', { name: 'Browse' })
  expect(await within(browse).findByRole('link', { name: 'Home' })).toHaveAttribute('href', '/')
  expect(within(browse).queryByText('42')).toBeNull()
  const homeReads = spy.mock.calls.map((c) => String(c[0])).filter((u) => u.includes('all=true'))
  expect(homeReads).toEqual([])
})

/** notFoundScreen is everything Not found says around and inside the page, apart from the address. */
async function notFoundScreen() {
  const h1 = await screen.findByRole('heading', { level: 1 })
  const crumbs = within(screen.getByRole('navigation', { name: 'Breadcrumb' })).getAllByRole('listitem').map((li) => li.textContent)
  const region = h1.parentElement as HTMLElement
  return {
    heading: h1.textContent,
    crumbs,
    title: document.title,
    words: region.textContent?.replace(/Address: .*?(?=Go to Home)/, 'Address: …'),
    actions: within(region).queryAllByRole('link').concat(within(region).queryAllByRole('button')).map((el) => el.textContent),
  }
}

// The breadcrumb used to answer Admin for any address under /admin before the admin check, which told a
// member that /admin/users exists. A member must see exactly what an unknown address shows, bar the
// address echoed back, which they typed.
test('an admin address reads to a member exactly like an address that is not there', async () => {
  vi.stubGlobal('fetch', fakeFetch({ '/api/v1/me': json(arman), '/api/v1/instance': json(instance) }))
  const unknown = renderApp(<App />, { route: '/setings' })
  const typo = await notFoundScreen()
  unknown.unmount()
  for (const route of ['/admin/users', '/admin/drops', '/admin/settings', '/admin/connectors', '/admin/connectors/sales', '/admin']) {
    const page = renderApp(<App />, { route })
    expect(await notFoundScreen()).toEqual(typo)
    expect(screen.getByText(route)).toBeInTheDocument()
    page.unmount()
  }
  expect(typo).toMatchObject({ heading: 'Page not found', crumbs: ['Not found'], title: 'Not found · Dropshelf', actions: ['Go to Home'] })
})

test('the breadcrumb names Admin for an admin on an admin screen, and Not found under /admin otherwise', async () => {
  vi.stubGlobal('fetch', fakeFetch({ '/api/v1/me': json({ ...arman, admin: true }), '/api/v1/instance': json(instance), '/api/v1/admin/users': json({ items: [] }) }))
  const users = renderApp(<App />, { route: '/admin/users' })
  expect(await screen.findByRole('heading', { name: 'Users' })).toBeInTheDocument()
  expect(within(screen.getByRole('navigation', { name: 'Breadcrumb' })).getByText('Admin')).toBeInTheDocument()
  users.unmount()
  renderApp(<App />, { route: '/admin/nope' })
  expect(await screen.findByRole('heading', { level: 1, name: 'Page not found' })).toBeInTheDocument()
  expect(within(screen.getByRole('navigation', { name: 'Breadcrumb' })).getAllByRole('listitem').map((li) => li.textContent)).toEqual(['Not found'])
})

test('Not found echoes the address, offers Go back only within Dropshelf, and gives the tab title back', async () => {
  vi.stubGlobal('fetch', fakeFetch({ '/api/v1/me': json(arman), '/api/v1/instance': json(instance), '/api/v1/drops': json({ items: [] }), '/api/v1/me/bookmarks': json({ items: [] }) }))
  document.title = 'Dropshelf'
  renderApp(<App />, { route: '/setings?x=1' })
  expect(await screen.findByRole('heading', { level: 1, name: 'Page not found' })).toBeInTheDocument()
  expect(screen.getByText('There’s nothing at this address. Check it for a typo, or start again from Home.')).toBeInTheDocument()
  expect(screen.getByText(/Address:/).parentElement).toHaveTextContent(/\/setings\?x=1$/)
  // A direct load: Back would leave Dropshelf, so it is not offered.
  expect(screen.queryByRole('button', { name: 'Go back' })).not.toBeInTheDocument()
  expect(document.title).toBe('Not found · Dropshelf')
  await userEvent.click(screen.getByRole('link', { name: 'Go to Home' }))
  expect(await screen.findByRole('heading', { level: 1, name: 'Home' })).toBeInTheDocument()
  expect(document.title).toBe('Dropshelf')
})

test('a member who is not there is Not found in the shell, breadcrumb and all', async () => {
  vi.stubGlobal('fetch', fakeFetch({ '/api/v1/me': json(arman), '/api/v1/instance': json(instance) }))
  renderApp(<App />, { route: '/users/ZZZ' })
  expect(await screen.findByRole('heading', { level: 1, name: 'Page not found' })).toBeInTheDocument()
  expect(screen.getByText('There’s no member at this address. Check the link you followed, or start again from Home.')).toBeInTheDocument()
  expect(within(screen.getByRole('navigation', { name: 'Breadcrumb' })).getAllByRole('listitem').map((li) => li.textContent)).toEqual(['Not found'])
  expect(screen.queryByRole('alert')).not.toBeInTheDocument()
})

// The old address of My drops still works: it redirects.
test('/yours redirects to /mine', async () => {
  vi.stubGlobal('fetch', fakeFetch({ '/api/v1/me': json(arman), '/api/v1/instance': json(instance), '/api/v1/drops': json({ items: [] }), '/api/v1/me/bookmarks': json({ items: [] }) }))
  for (const [from, name] of [['/yours', 'My drops']] as const) {
    const { unmount } = renderApp(<App />, { route: from })
    expect(await screen.findByRole('heading', { level: 1, name })).toBeInTheDocument()
    unmount()
  }
})
