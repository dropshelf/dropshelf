import { screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test, vi } from 'vitest'
import { Route, Routes } from 'react-router'
import Profile from './Profile'
import type { Instance, Profile as ProfileT, Site, User } from '../api/types'
import { renderApp } from '../test/render'

afterEach(() => vi.unstubAllGlobals())

const instance: Instance = {
  version: 't',
  authProvider: 'oidc',
  baseDomain: 'drop.example.com',
  retention: { default: '7d', presets: ['7d'], maxCustom: '365d', allowPinned: true },
  limits: { maxZipBytes: 1, maxFiles: 1, maxFileBytes: 1, maxTotalBytes: 1, maxSitesPerUser: 0 },
  tokens: { defaultTTL: '90d', maxTTL: '365d' },
  deploy: { keepHistory: 5 },
  social: { maxCommentBytes: 4096 },
  profiles: { maxAvatarBytes: 2097152, maxBioBytes: 1024 },
}
const me: User = { id: 'A', email: 'alice@example.com', name: 'Alice', admin: false, bio: 'Hi', avatarUrl: null }
const alice: ProfileT = { id: 'A', email: 'alice@example.com', name: 'Alice', avatarUrl: null, bio: 'Hi', siteCount: 1, createdAt: '2026-01-01T00:00:00Z' }
const bob: ProfileT = { ...alice, id: 'B', email: 'bob@example.com', name: 'Bob', bio: 'Bob here', avatarUrl: '/api/v1/users/B/avatar?v=abc' }
const site = (slug: string, owner: string): Site => ({
  slug,
  url: `https://${slug}.drop.example.com`,
  owner: { id: owner, email: `${owner}@x`, name: owner },
  visibility: 'public',
  retention: '7d',
  expiresAt: null,
  currentDeploy: null,
  createdAt: '',
  updatedAt: new Date().toISOString(),
  social: { likes: 0, comments: 0, likedByMe: false, bookmarkedByMe: true },
})

type Call = { url: string; method: string; type: string | null; body?: unknown }
/** An avatar PUT as the wire saw it: the exact bytes and the exact declared type. */
type Upload = { type: string | null; bytes: number[]; blob: boolean }

/**
 * server is the API as this page meets it, and it is stateful for the two things a member changes
 * about themselves: an upload, a removal and a saved bio are visible in what the next read answers
 * rather than only in what the component did with its own state. That is what makes "the picture is
 * gone afterwards" an assertion about the round trip and not about a local variable.
 *
 * avatarStatus turns the upload into a refusal, which is the other half of the upload path: the
 * server refuses PNGs that are not PNGs and images over the cap, and the member has to be told why.
 */
function server(opts: { avatar?: string | null; avatarStatus?: number; avatarDetail?: string; bobSites?: Site[] } = {}) {
  const calls: Call[] = []
  const uploads: Upload[] = []
  let avatar: string | null = opts.avatar ?? null
  let bio = alice.bio

  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input).replace(/^https?:\/\/[^/]+/, '')
      const method = init?.method ?? 'GET'
      const headers = new Headers(init?.headers)
      calls.push({ url, method, type: headers.get('Content-Type'), body: init?.body })
      const path = url.split('?')[0]

      if (path === '/api/v1/instance') return new Response(JSON.stringify(instance))

      if (path === '/api/v1/me' && method === 'PATCH') {
        bio = (JSON.parse(init?.body as string) as { bio: string }).bio
        return new Response(JSON.stringify({ ...me, bio, avatarUrl: avatar }))
      }
      if (path === '/api/v1/me/avatar' && method === 'PUT') {
        const sent = init?.body
        const blob = sent instanceof Blob
        const bytes = blob ? [...new Uint8Array(await sent.arrayBuffer())] : []
        uploads.push({ type: headers.get('Content-Type'), bytes, blob })
        if (opts.avatarStatus) {
          return new Response(JSON.stringify({ title: 'Image too large', status: opts.avatarStatus, detail: opts.avatarDetail }), { status: opts.avatarStatus })
        }
        avatar = '/api/v1/users/A/avatar?v=new'
        return new Response(JSON.stringify({ ...me, bio, avatarUrl: avatar }))
      }
      if (path === '/api/v1/me/avatar' && method === 'DELETE') {
        avatar = null
        return new Response(null, { status: 204 })
      }
      if (path === '/api/v1/me') return new Response(JSON.stringify({ ...me, bio, avatarUrl: avatar }))
      if (path === '/api/v1/users/A') return new Response(JSON.stringify({ ...alice, bio, avatarUrl: avatar }))
      if (path === '/api/v1/users/B') return new Response(JSON.stringify(bob))
      // Two different routes with two different answers, which is what makes "the page asked the
      // right one" an assertion worth making: /users/B/sites is B's sites as A may see them, and
      // /sites is A's own list, which must never be what a profile of B renders.
      if (path === '/api/v1/users/A/sites') return new Response(JSON.stringify({ items: [site('mine', 'A')] }))
      if (path === '/api/v1/users/B/sites') return new Response(JSON.stringify({ items: opts.bobSites ?? [site('bobs', 'B')] }))
      if (path === '/api/v1/sites') return new Response(JSON.stringify({ items: [site('own-list', 'A')] }))
      if (path === '/api/v1/me/bookmarks') return new Response(JSON.stringify({ items: [site('saved', 'B')] }))
      return new Response(JSON.stringify({ title: 'Not found', status: 404 }), { status: 404 })
    }),
  )
  return { calls, uploads }
}

function mount(route: string) {
  return renderApp(
    <Routes>
      <Route path="users/:id" element={<Profile />} />
    </Routes>,
    { route },
  )
}

const urls = (calls: Call[]) => calls.map((c) => c.url)

test('my own page: bio form, avatar upload and bookmarks', async () => {
  const { calls, uploads } = server()
  mount('/users/A')
  expect(await screen.findByRole('heading', { name: 'Alice' })).toBeInTheDocument()
  expect(await screen.findByText('mine.drop.example.com')).toBeInTheDocument()
  expect(await screen.findByText('saved.drop.example.com')).toBeInTheDocument()
  // The bookmarks are asked for by the one route that reads the member off the session.
  expect(urls(calls)).toContain('/api/v1/me/bookmarks')
  expect(screen.getByRole('heading', { name: 'Your bookmarks' })).toBeInTheDocument()

  const bio = screen.getByRole('textbox', { name: /bio/i })
  await userEvent.clear(bio)
  await userEvent.type(bio, 'New bio')
  await userEvent.click(screen.getByRole('button', { name: 'Save bio' }))
  await vi.waitFor(() => expect(calls).toContainEqual(expect.objectContaining({ url: '/api/v1/me', method: 'PATCH', body: '{"bio":"New bio"}' })))
  // And the saved text is what comes back: Save goes idle again only once the field is showing the
  // server's own answer rather than what was typed into it.
  await waitFor(() => expect(screen.getByRole('button', { name: 'Save bio' })).toBeDisabled())
  expect(screen.getByRole('textbox', { name: /bio/i })).toHaveValue('New bio')

  const file = new File([new Uint8Array([137, 80, 78, 71])], 'me.png', { type: 'image/png' })
  await userEvent.upload(screen.getByLabelText(/upload a picture/i), file)
  await vi.waitFor(() => expect(uploads).toHaveLength(1))
  // The bytes themselves, with the image's own type: not a form post, not JSON, not re-encoded.
  expect(uploads[0]).toEqual({ type: 'image/png', bytes: [137, 80, 78, 71], blob: true })
  // And the picture afterwards is the URL the server answered with, hash and all.
  const img = await screen.findByAltText('')
  expect(img).toHaveAttribute('src', '/api/v1/users/A/avatar?v=new')
})

test("someone else's page: read only, their sites, their picture", async () => {
  const { calls } = server()
  const { container } = mount('/users/B')
  expect(await screen.findByRole('heading', { name: 'Bob' })).toBeInTheDocument()
  expect(screen.getByText('Bob here')).toBeInTheDocument()
  expect(container.querySelector('img')).toHaveAttribute('src', '/api/v1/users/B/avatar?v=abc')
  expect(await screen.findByText('bobs.drop.example.com')).toBeInTheDocument()

  // Nothing here is editable: no bio form, no upload, no remove.
  expect(screen.queryByRole('textbox', { name: /bio/i })).not.toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Save bio' })).not.toBeInTheDocument()
  expect(screen.queryByLabelText(/upload a picture/i)).not.toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Remove picture' })).not.toBeInTheDocument()

  // Bookmarks are private. Not merely hidden: never asked for.
  expect(screen.queryByRole('heading', { name: 'Your bookmarks' })).not.toBeInTheDocument()
  expect(screen.queryByText('saved.drop.example.com')).not.toBeInTheDocument()
  expect(urls(calls).filter((u) => u.includes('bookmark'))).toEqual([])

  // The sites are B's as A may see them, which is a different route from A's own list. A page that
  // read /api/v1/sites and filtered here would show A's sites and would have been handed sites the
  // server never meant B's profile to carry.
  expect(urls(calls).some((u) => u.startsWith('/api/v1/users/B/sites'))).toBe(true)
  expect(urls(calls).some((u) => u.split('?')[0] === '/api/v1/sites')).toBe(false)
  expect(screen.queryByText('own-list.drop.example.com')).not.toBeInTheDocument()
})

test('a refused upload says why, and leaves the picture alone', async () => {
  const { calls } = server({ avatarStatus: 413, avatarDetail: 'The limit is 2097152 bytes.' })
  const { container } = mount('/users/A')
  expect(await screen.findByRole('heading', { name: 'Alice' })).toBeInTheDocument()
  const file = new File([new Uint8Array(new Array(10).fill(65))], 'big.png', { type: 'image/png' })
  await userEvent.upload(screen.getByLabelText(/upload a picture/i), file)
  expect(await screen.findByRole('alert')).toHaveTextContent('The limit is 2097152 bytes.')
  // And nothing pretends the upload worked.
  expect(container.querySelector('img')).toBeNull()
  expect(calls.filter((c) => c.url === '/api/v1/me/avatar' && c.method === 'PUT')).toHaveLength(1)
})

test('removing the picture sends the delete and leaves the page showing none', async () => {
  const { calls } = server({ avatar: '/api/v1/users/A/avatar?v=abc' })
  const { container } = mount('/users/A')
  expect(await screen.findByAltText('')).toHaveAttribute('src', '/api/v1/users/A/avatar?v=abc')
  await userEvent.click(screen.getByRole('button', { name: 'Remove picture' }))
  await vi.waitFor(() => expect(calls).toContainEqual(expect.objectContaining({ url: '/api/v1/me/avatar', method: 'DELETE' })))
  await waitFor(() => expect(container.querySelector('img')).toBeNull())
  expect(screen.queryByRole('button', { name: 'Remove picture' })).not.toBeInTheDocument()
  // The initials stand in, so the reader is not left looking at a gap.
  expect(screen.getByText('AL')).toBeInTheDocument()
})

test('a member who does not exist is a not-found sentence, not an empty profile', async () => {
  server()
  mount('/users/ZZZ')
  expect(await screen.findByRole('alert')).toHaveTextContent('There is no member with that id.')
  expect(screen.queryByRole('heading', { name: 'Sites' })).not.toBeInTheDocument()
  expect(screen.queryByLabelText(/upload a picture/i)).not.toBeInTheDocument()
})

test('a member with nothing this reader may see says so, rather than claiming they have none', async () => {
  server({ bobSites: [] })
  mount('/users/B')
  expect(await screen.findByText('This member has no sites you can see.')).toBeInTheDocument()
})

// The member's name is the page, so the two listings under it are sections. Three h1s on one page is
// what the alternative would be.
test('the sites section on a profile is a section heading, not a second page heading', async () => {
  server()
  mount('/users/B')
  expect((await screen.findByRole('heading', { name: 'Sites' })).tagName).toBe('H2')
  expect(screen.getByRole('heading', { name: 'Bob' }).tagName).toBe('H1')
})
