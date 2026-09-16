import { act, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test, vi } from 'vitest'
import App from './App'
import { renderApp } from './test/render'

afterEach(() => {
  vi.unstubAllGlobals()
  window.history.pushState({}, '', '/')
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
const arman = { id: 'A', email: 'a@example.com', name: 'Arman', admin: false, bio: '', avatarUrl: null }
const instance = { version: 't', authProvider: 'none', baseDomain: 'drop.localhost', retention: { default: '7d', presets: ['1d', '7d'], maxCustom: '365d', allowPinned: true }, limits: { maxZipBytes: 1, maxFiles: 1, maxFileBytes: 1, maxTotalBytes: 1, maxSitesPerUser: 0 }, tokens: { defaultTTL: '90d', maxTTL: '365d' }, deploy: { keepHistory: 5 }, social: { maxCommentBytes: 4096 }, profiles: { maxAvatarBytes: 2097152, maxBioBytes: 1024 } }

test('a 401 shows the signed-out screen with a login link back to here', async () => {
  vi.stubGlobal('fetch', fakeFetch({ '/api/v1/me': problem(401, 'Unauthorized') }))
  // SignedOut reads the browser's location, not the router's, because the server only accepts an
  // absolute same-origin return_to: ValidReturnTo in internal/auth/login.go compares its scheme,
  // port and host, and a path on its own is refused. jsdom is moved to the rendered route so the two
  // agree the way BrowserRouter makes them agree in the real app.
  const here = '/sites/lunch-votes/update?all=true'
  window.history.pushState({}, '', here)
  renderApp(<App />, { route: here })
  const link = await screen.findByRole('link', { name: 'Sign in' })
  const href = link.getAttribute('href') ?? ''
  expect(href.startsWith('/auth/login?return_to=')).toBe(true)
  const returnTo = new URL(href, window.location.origin).searchParams.get('return_to')
  expect(returnTo).toBe(`${window.location.origin}${here}`)
})

test('a 503 reports the outage and offers a retry, never the sign-in screen', async () => {
  vi.stubGlobal('fetch', fakeFetch({ '/api/v1/me': problem(503, 'Service unavailable', 'The store could not be reached. Try again in a moment.') }))
  renderApp(<App />)
  const alert = await screen.findByRole('alert')
  expect(alert).toHaveTextContent('The store could not be reached. Try again in a moment.')
  expect(screen.queryByRole('link', { name: 'Sign in' })).not.toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Try again' })).toBeInTheDocument()
})

test('a signed-in user sees the header, and the open-access banner in none mode', async () => {
  vi.stubGlobal('fetch', fakeFetch({
    '/api/v1/me': json({ ...arman, admin: true }),
    '/api/v1/instance': json(instance),
    '/api/v1/sites': json({ items: [] }),
  }))
  renderApp(<App />)
  expect(await screen.findByText('Arman')).toBeInTheDocument()
  expect(await screen.findByRole('status', { name: /open access/i })).toBeInTheDocument()
})

test('the shell routes to each page, and an unknown path offers the way back', async () => {
  const lunch = { slug: 'lunch', url: 'https://lunch.drop.localhost', owner: arman, visibility: 'public', social: { likes: 0, comments: 0, likedByMe: false, bookmarkedByMe: false }, retention: '7d', expiresAt: null, currentDeploy: null, createdAt: '', updatedAt: '' }
  vi.stubGlobal('fetch', fakeFetch({
    '/api/v1/me': json(arman),
    '/api/v1/instance': json(instance),
    '/api/v1/sites/lunch': json(lunch),
    '/api/v1/sites/lunch/deploys': json({ items: [] }),
    '/api/v1/users/A': json({ ...arman, avatarUrl: null, siteCount: 0, createdAt: '' }),
    '/api/v1/users/A/sites': json({ items: [] }),
    '/api/v1/me/bookmarks': json({ items: [] }),
  }))
  const tokens = renderApp(<App />, { route: '/tokens' })
  expect(await screen.findByRole('heading', { name: 'Personal access tokens' })).toBeInTheDocument()
  tokens.unmount()
  // The draft result card links here, so this route existing is what keeps that link off the
  // unknown-path page.
  const detail = renderApp(<App />, { route: '/sites/lunch' })
  expect(await screen.findByRole('heading', { name: 'lunch' })).toBeInTheDocument()
  detail.unmount()
  const update = renderApp(<App />, { route: '/sites/lunch/update' })
  expect(await screen.findByRole('heading', { name: 'Update lunch' })).toBeInTheDocument()
  update.unmount()
  // The header's account menu and every owner cell link here, so this route existing is what keeps
  // those links off the unknown-path page.
  const profile = renderApp(<App />, { route: '/users/A' })
  expect(await screen.findByRole('heading', { name: 'Your bookmarks' })).toBeInTheDocument()
  profile.unmount()
  renderApp(<App />, { route: '/nope' })
  expect(await screen.findByText(/nothing here/i)).toBeInTheDocument()
  expect(screen.getByRole('link', { name: 'Back to your sites' })).toHaveAttribute('href', '/')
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
  expect(alert).toHaveTextContent('The instance settings could not be loaded.')
  expect(alert).toHaveTextContent('The store could not be reached. Try again in a moment.')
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
  expect(screen.getByRole('heading', { name: 'Your sites' })).toBeInTheDocument()
  expect(screen.queryByRole('status', { name: /open access/i })).not.toBeInTheDocument()
})
