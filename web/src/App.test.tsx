import { screen } from '@testing-library/react'
import { afterEach, expect, test, vi } from 'vitest'
import App from './App'
import { renderApp } from './test/render'

afterEach(() => vi.unstubAllGlobals())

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
const arman = { id: 'A', email: 'a@example.com', name: 'Arman', admin: false }
const instance = { version: 't', authProvider: 'none', baseDomain: 'drop.localhost', retention: { default: '7d', presets: ['1d', '7d'], maxCustom: '365d', allowPinned: true }, limits: { maxZipBytes: 1, maxFiles: 1, maxFileBytes: 1, maxTotalBytes: 1, maxSitesPerUser: 0 }, tokens: { defaultTTL: '90d', maxTTL: '365d' } }

test('a 401 shows the signed-out screen with a login link back to here', async () => {
  vi.stubGlobal('fetch', fakeFetch({ '/api/v1/me': problem(401, 'Unauthorized') }))
  renderApp(<App />, { route: '/tokens' })
  const link = await screen.findByRole('link', { name: 'Sign in' })
  expect(link.getAttribute('href')).toMatch(/^\/auth\/login\?return_to=/)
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
  vi.stubGlobal('fetch', fakeFetch({ '/api/v1/me': json(arman), '/api/v1/instance': json(instance) }))
  const tokens = renderApp(<App />, { route: '/tokens' })
  expect(await screen.findByRole('heading', { name: 'Personal access tokens' })).toBeInTheDocument()
  tokens.unmount()
  const update = renderApp(<App />, { route: '/sites/lunch/update' })
  expect(await screen.findByRole('heading', { name: 'Update lunch' })).toBeInTheDocument()
  update.unmount()
  renderApp(<App />, { route: '/nope' })
  expect(await screen.findByText(/nothing here/i)).toBeInTheDocument()
  expect(screen.getByRole('link', { name: 'Back to your sites' })).toHaveAttribute('href', '/')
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
