import { screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test, vi } from 'vitest'
import { Link, Route, Routes } from 'react-router'
import Profile from './Profile'
import type { Instance, Profile as ProfileT, Drop, User } from '../api/types'
import { renderApp } from '../test/render'

// The Grid or List choice is remembered in localStorage, so each test starts from Grid.
afterEach(() => {
  vi.unstubAllGlobals()
  localStorage.clear()
})

const instance: Instance = {
  version: 't',
  types: ['site'],
  authProvider: 'oidc',
  baseDomain: 'drop.example.com',
  retention: { default: '7d', presets: ['7d'], maxCustom: '365d', allowForever: true },
  limits: { maxZipBytes: 1, maxFiles: 1, maxFileBytes: 1, maxTotalBytes: 1, maxDropsPerUser: 0, maxLiveBytesPerUser: 0 },
  tokens: { defaultTTL: '90d', maxTTL: '365d' },
  deploy: { keepHistory: 5 },
  visibility: { allowPrivate: true },
  social: { maxCommentBytes: 4096 },
  profiles: { maxAvatarBytes: 2097152, maxBioBytes: 1024 },
  platform: { connectors: { enabled: false }, db: { enabled: false }, files: { enabled: false } },
  mcp: { url: 'https://drop.example.com/mcp', oauth: true },
  features: ['connectors'],
}
const me: User = { id: 'A', email: 'alice@example.com', name: 'Alice', admin: false, bio: 'Hi', avatarUrl: null }
const alice: ProfileT = { id: 'A', email: 'alice@example.com', name: 'Alice', avatarUrl: null, bio: 'Hi', dropCount: 1, createdAt: '2026-01-01T00:00:00Z' }
const bob: ProfileT = { ...alice, id: 'B', email: 'bob@example.com', name: 'Bob', bio: 'Bob here', avatarUrl: '/api/v1/users/B/avatar?v=abc' }
const drop = (slug: string, owner: string): Drop => ({ name: null, description: null,
  slug,
  type: 'site',
  url: `https://${slug}.drop.example.com`,
  owner: { id: owner, email: `${owner}@x`, name: owner },
  visibility: 'public', role: 'owner',
  retention: '7d',
  expiresAt: null,
  currentDeploy: null,
  waitingVersion: null,
  createdAt: '',
  updatedAt: new Date().toISOString(),
  social: { likes: 0, comments: 0, likedByMe: false, bookmarkedByMe: true, openChangeRequests: 0 },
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
 *
 * hold keeps the avatar PUT in flight until release is called, which is the only way to look at what
 * the page shows while an upload is running rather than after it.
 */
function server(opts: { avatar?: string | null; avatarStatus?: number; avatarDetail?: string; bobDrops?: Drop[]; aliceDrops?: Drop[]; bio?: string; hold?: boolean } = {}) {
  const calls: Call[] = []
  const uploads: Upload[] = []
  let avatar: string | null = opts.avatar ?? null
  let bio = opts.bio ?? alice.bio
  let release = () => {}
  const gate = opts.hold ? new Promise<void>((resolve) => { release = resolve }) : null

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
        if (gate) await gate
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
      // right one" an assertion worth making: /users/B/drops is B's drops as A may see them, and
      // /drops is A's own list, which must never be what a profile of B renders.
      if (path === '/api/v1/users/A/drops') return new Response(JSON.stringify({ items: opts.aliceDrops ?? [drop('mine', 'A')] }))
      if (path === '/api/v1/users/B/drops') return new Response(JSON.stringify({ items: opts.bobDrops ?? [drop('bobs', 'B')] }))
      if (path === '/api/v1/drops') return new Response(JSON.stringify({ items: [drop('own-list', 'A')] }))
      if (path === '/api/v1/me/bookmarks') return new Response(JSON.stringify({ items: [drop('saved', 'B')] }))
      return new Response(JSON.stringify({ title: 'Not found', status: 404 }), { status: 404 })
    }),
  )
  return { calls, uploads, release: () => release() }
}

function mount(route: string) {
  return renderApp(
    <Routes>
      <Route path="users/:id" element={<Profile />} />
    </Routes>,
    { route },
  )
}

/**
 * mountWithNav is the same page with a way to walk from one member to another inside the running
 * app, which is the only way to reach the thing a cache key is for: both profiles are the same route
 * and the same mounted component, so what separates them is the id in the key and nothing else.
 *
 * The cache is given a lifetime here, unlike everywhere else in this file. With the default gcTime of
 * 0 an entry is dropped the instant the screen stops reading it, so every arrival on a profile is a
 * fresh fetch and a key shared between two members would never be observed being shared: the bug
 * would be invisible precisely because the test threw the evidence away. The real app keeps entries
 * for five minutes, and that is the condition under which one member's answer can be handed to
 * another.
 */
function mountWithNav(route: string) {
  return renderApp(
    <>
      <Link to="/users/A">To Alice</Link>
      <Link to="/users/B">To Bob</Link>
      <Routes>
        <Route path="users/:id" element={<Profile />} />
      </Routes>
    </>,
    { route, gcTime: 60_000 },
  )
}

const urls = (calls: Call[]) => calls.map((c) => c.url)
/** picture is the profile's own image, the one in the header, not a card's owner chip. */
const picture = () => (screen.getByRole('heading', { level: 1 }).closest('section') as HTMLElement).querySelector('img')

test('my own page: the bio edited in place, the picture through its menu, and my drops', async () => {
  const { calls, uploads } = server()
  mount('/users/A')
  expect(await screen.findByRole('heading', { name: 'Alice', level: 1 })).toBeInTheDocument()
  expect(await screen.findByRole('article', { name: 'mine.drop.example.com' })).toBeInTheDocument()
  // The reader's bookmarks live on the Bookmarks page, not on their profile: never asked for here.
  expect(urls(calls)).not.toContain('/api/v1/me/bookmarks')
  expect(screen.queryByRole('heading', { name: 'Your bookmarks' })).not.toBeInTheDocument()

  // The bio reads as colleagues see it, and nothing is a form until Edit bio.
  expect(screen.getByText('Hi')).toBeInTheDocument()
  expect(screen.queryByRole('textbox', { name: /bio/i })).not.toBeInTheDocument()
  await userEvent.click(screen.getByRole('button', { name: 'Edit bio' }))
  const bio = screen.getByRole('textbox', { name: /bio/i })
  expect(bio).toHaveFocus()
  // Save waits for a change, and so does the count.
  expect(screen.getByRole('button', { name: 'Save bio' })).toBeDisabled()
  expect(screen.queryByText(/bytes left/)).not.toBeInTheDocument()
  await userEvent.clear(bio)
  await userEvent.type(bio, 'New bio')
  expect(screen.getByText('1017 bytes left.')).toBeInTheDocument()
  await userEvent.click(screen.getByRole('button', { name: 'Save bio' }))
  await vi.waitFor(() => expect(calls).toContainEqual(expect.objectContaining({ url: '/api/v1/me', method: 'PATCH', body: '{"bio":"New bio"}' })))
  // And the saved text is what comes back: the box closes once the page shows the server's answer,
  // and focus goes back to Edit bio.
  await waitFor(() => expect(screen.queryByRole('textbox', { name: /bio/i })).not.toBeInTheDocument())
  expect(screen.getByText('New bio')).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Edit bio' })).toHaveFocus()

  // The picture menu: Upload picture and the rule; no Remove picture, since nothing is uploaded yet.
  await userEvent.click(screen.getByRole('button', { name: 'Change picture' }))
  expect(await screen.findByRole('menuitem', { name: 'Upload picture' })).toBeInTheDocument()
  expect(screen.queryByRole('menuitem', { name: 'Remove picture' })).not.toBeInTheDocument()
  expect(screen.getByText('PNG, JPEG or WebP, up to 2 MB.')).toBeInTheDocument()
  await userEvent.keyboard('{Escape}')

  const file = new File([new Uint8Array([137, 80, 78, 71])], 'me.png', { type: 'image/png' })
  await userEvent.upload(screen.getByLabelText('Upload picture'), file)
  await vi.waitFor(() => expect(uploads).toHaveLength(1))
  // The bytes themselves, with the image's own type: not a form post, not JSON, not re-encoded.
  expect(uploads[0]).toEqual({ type: 'image/png', bytes: [137, 80, 78, 71], blob: true })
  // And the picture afterwards is the URL the server answered with, hash and all.
  await waitFor(() => expect(picture()).toHaveAttribute('src', '/api/v1/users/A/avatar?v=new'))
})

test('Cancel closes the bio box without saving, and a bio over the cap cannot be saved', async () => {
  const { calls } = server()
  mount('/users/A')
  await userEvent.click(await screen.findByRole('button', { name: 'Edit bio' }))
  const bio = screen.getByRole('textbox', { name: /bio/i })
  await userEvent.clear(bio)
  await userEvent.click(bio)
  await userEvent.paste('å'.repeat(513))
  expect(screen.getByRole('alert')).toHaveTextContent('This bio is too long by 2 bytes.')
  expect(screen.getByRole('button', { name: 'Save bio' })).toBeDisabled()
  await userEvent.clear(bio)
  await userEvent.paste('Hå')
  expect(screen.getByText('1021 bytes left. Accented and non-Latin letters count as more than one.')).toBeInTheDocument()
  await userEvent.click(screen.getByRole('button', { name: 'Cancel' }))
  expect(screen.queryByRole('textbox', { name: /bio/i })).not.toBeInTheDocument()
  expect(screen.getByText('Hi')).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Edit bio' })).toHaveFocus()
  expect(calls.filter((c) => c.method === 'PATCH')).toEqual([])
})

test('the header shows the facts the profile answer carries', async () => {
  server()
  mount('/users/B')
  expect(await screen.findByRole('heading', { name: 'Bob', level: 1 })).toBeInTheDocument()
  expect(screen.getByRole('link', { name: 'bob@example.com' })).toHaveAttribute('href', 'mailto:bob@example.com')
  // On a colleague's page the count is what this reader may see, and says so to a screen reader.
  expect(screen.getByText('1 drop', { exact: false }).textContent).toBe('1 drop you can see')
  expect(screen.queryByText(/member since/i)).not.toBeInTheDocument()
})

test("someone else's page: read only, their drops, their picture", async () => {
  const { calls } = server()
  mount('/users/B')
  expect(await screen.findByRole('heading', { name: 'Bob' })).toBeInTheDocument()
  expect(screen.getByText('Bob here')).toBeInTheDocument()
  expect(picture()).toHaveAttribute('src', '/api/v1/users/B/avatar?v=abc')
  expect(await screen.findByRole('article', { name: 'bobs.drop.example.com' })).toBeInTheDocument()

  // Nothing here is editable: no bio box, no Edit bio, no picture menu.
  expect(screen.queryByRole('textbox', { name: /bio/i })).not.toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Save bio' })).not.toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Edit bio' })).not.toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Change picture' })).not.toBeInTheDocument()
  expect(screen.queryByLabelText('Upload picture')).not.toBeInTheDocument()

  // Bookmarks are private. Not merely hidden: never asked for.
  expect(screen.queryByRole('heading', { name: 'Your bookmarks' })).not.toBeInTheDocument()
  expect(screen.queryByText('saved.drop.example.com')).not.toBeInTheDocument()
  expect(urls(calls).filter((u) => u.includes('bookmark'))).toEqual([])

  // The drops are B's as A may see them, which is a different route from A's own list. A page that
  // read /api/v1/drops and filtered here would show A's drops and would have been handed drops the
  // server never meant B's profile to carry.
  expect(urls(calls).some((u) => u.startsWith('/api/v1/users/B/drops'))).toBe(true)
  expect(urls(calls).some((u) => u.split('?')[0] === '/api/v1/drops')).toBe(false)
  expect(screen.queryByText('own-list.drop.example.com')).not.toBeInTheDocument()
})

test('a refused upload says why, and leaves the picture alone', async () => {
  const { calls } = server({ avatarStatus: 413, avatarDetail: 'The limit is 2097152 bytes.' })
  mount('/users/A')
  expect(await screen.findByRole('heading', { name: 'Alice' })).toBeInTheDocument()
  const file = new File([new Uint8Array(new Array(10).fill(65))], 'big.png', { type: 'image/png' })
  await userEvent.upload(screen.getByLabelText('Upload picture'), file)
  expect(await screen.findByRole('alert')).toHaveTextContent('The limit is 2097152 bytes.')
  // And nothing pretends the upload worked.
  expect(picture()).toBeNull()
  expect(calls.filter((c) => c.url === '/api/v1/me/avatar' && c.method === 'PUT')).toHaveLength(1)
})

test('removing the picture sends the delete and leaves the page showing none', async () => {
  const { calls } = server({ avatar: '/api/v1/users/A/avatar?v=abc' })
  mount('/users/A')
  await waitFor(() => expect(picture()).toHaveAttribute('src', '/api/v1/users/A/avatar?v=abc'))
  await userEvent.click(screen.getByRole('button', { name: 'Change picture' }))
  await userEvent.click(await screen.findByRole('menuitem', { name: 'Remove picture' }))
  await vi.waitFor(() => expect(calls).toContainEqual(expect.objectContaining({ url: '/api/v1/me/avatar', method: 'DELETE' })))
  await waitFor(() => expect(picture()).toBeNull())
  await userEvent.click(screen.getByRole('button', { name: 'Change picture' }))
  expect(await screen.findByRole('menuitem', { name: 'Upload picture' })).toBeInTheDocument()
  expect(screen.queryByRole('menuitem', { name: 'Remove picture' })).not.toBeInTheDocument()
  await userEvent.keyboard('{Escape}')
  // The initials stand in, so the reader is not left looking at a gap.
  expect(screen.getByText('AL')).toBeInTheDocument()
})

test('a member who does not exist is Not found, not an empty profile', async () => {
  server()
  mount('/users/ZZZ')
  expect(await screen.findByRole('heading', { level: 1, name: 'Page not found' })).toBeInTheDocument()
  expect(screen.getByText('There’s no member at this address. Check the link you followed, or start again from Home.')).toBeInTheDocument()
  expect(screen.getByRole('link', { name: 'Go to Home' })).toHaveAttribute('href', '/')
  expect(screen.queryByRole('alert')).not.toBeInTheDocument()
  expect(screen.queryByRole('heading', { name: 'Drops' })).not.toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Change picture' })).not.toBeInTheDocument()
})

test('a member with nothing this reader may see says so, rather than claiming they have none', async () => {
  server({ bobDrops: [] })
  mount('/users/B')
  expect(await screen.findByText('Bob has no drops you can see.')).toBeInTheDocument()
  expect(screen.getByText("Private drops, and drops shared with other people only, don't show here.")).toBeInTheDocument()
})

test('the drops search asks the member route with q, and a search with no match says so', async () => {
  const { calls } = server({ bobDrops: [] })
  mount('/users/B')
  // Bob has a drop by his count, so the tools show, though this answer is empty.
  await userEvent.click(await screen.findByRole('button', { name: 'Search drops' }))
  await userEvent.type(screen.getByRole('searchbox', { name: 'Search drops' }), 'zzz')
  expect(await screen.findByText('No drops match “zzz”')).toBeInTheDocument()
  expect(screen.getByText('Search looks at drop addresses.')).toBeInTheDocument()
  expect(urls(calls)).toContain('/api/v1/users/B/drops?q=zzz')
  await userEvent.click(screen.getByRole('button', { name: 'Clear search' }))
  expect(await screen.findByText('Bob has no drops you can see.')).toBeInTheDocument()
})

test('Grid or List: the list shows the same drops as rows', async () => {
  server()
  mount('/users/B')
  expect(await screen.findByRole('article', { name: 'bobs.drop.example.com' })).toBeInTheDocument()
  await userEvent.click(screen.getByRole('button', { name: 'List' }))
  expect(screen.getByRole('button', { name: 'List' })).toHaveAttribute('aria-pressed', 'true')
  expect(screen.queryByRole('article', { name: 'bobs.drop.example.com' })).not.toBeInTheDocument()
  expect(screen.getByRole('link', { name: 'bobs.drop.example.com' })).toBeInTheDocument()
})

test('my own page with no drops points to Your drops', async () => {
  server({ aliceDrops: [] })
  mount('/users/A')
  expect(await screen.findByText('You have no drops yet.')).toBeInTheDocument()
  expect(screen.getByRole('link', { name: 'Go to Your drops' })).toHaveAttribute('href', '/yours')
})

test('an empty bio on my own page is a prompt that opens the box', async () => {
  server({ bio: '' })
  mount('/users/A')
  await userEvent.click(await screen.findByRole('button', { name: /^Add a bio/ }))
  expect(screen.getByRole('textbox', { name: /bio/i })).toHaveFocus()
  expect(screen.queryByRole('button', { name: 'Edit bio' })).not.toBeInTheDocument()
})

// The member's name is the page, so the two listings under it are sections. Three h1s on one page is
// what the alternative would be.
test('the drops section on a profile is a section heading, not a second page heading', async () => {
  server()
  mount('/users/B')
  expect((await screen.findByRole('heading', { name: 'Drops' })).tagName).toBe('H2')
  expect(screen.getByRole('heading', { name: 'Bob' }).tagName).toBe('H1')
})

/**
 * The cache keys are what keep two members apart. Both profiles are the same route and the same
 * mounted component, so an entry keyed without the member id would be one entry shared by everybody,
 * and the second profile opened would be handed the first one's answer: their name, their bio and
 * their drops, under somebody else's address, with nothing on screen to say so. Walking from one
 * profile to another inside the running app is the only thing that reaches that, because a reload
 * throws the cache away and hides it.
 */
test('walking from one member to another shows the second member, not the first one over again', async () => {
  server()
  mountWithNav('/users/A')
  expect(await screen.findByRole('heading', { name: 'Alice' })).toBeInTheDocument()
  expect(await screen.findByRole('article', { name: 'mine.drop.example.com' })).toBeInTheDocument()

  await userEvent.click(screen.getByRole('link', { name: 'To Bob' }))

  expect(await screen.findByRole('heading', { name: 'Bob' })).toBeInTheDocument()
  expect(screen.getByText('Bob here')).toBeInTheDocument()
  expect(await screen.findByRole('article', { name: 'bobs.drop.example.com' })).toBeInTheDocument()

  // And nothing of Alice's is left behind: not her name, not her bio, not her drops, and not the
  // bookmarks or the edit form that only her own page may carry.
  expect(screen.queryByRole('heading', { name: 'Alice' })).not.toBeInTheDocument()
  expect(screen.queryByRole('article', { name: 'mine.drop.example.com' })).not.toBeInTheDocument()
  expect(screen.queryByRole('textbox', { name: /bio/i })).not.toBeInTheDocument()

  // And back, and across again. The second arrival is the one that matters: this member's answers
  // are in the cache by now, so the page renders them without a Loading pass, the listing under it is
  // never unmounted, and an entry keyed without the member id would simply go on showing whoever it
  // last held. The first crossing hides that, because the Loading pass takes the listing off the
  // screen and the next mount fetches again whatever the key says.
  await userEvent.click(screen.getByRole('link', { name: 'To Alice' }))
  expect(await screen.findByRole('heading', { name: 'Alice' })).toBeInTheDocument()
  expect(await screen.findByRole('article', { name: 'mine.drop.example.com' })).toBeInTheDocument()
  expect(screen.queryByRole('article', { name: 'bobs.drop.example.com' })).not.toBeInTheDocument()

  await userEvent.click(screen.getByRole('link', { name: 'To Bob' }))
  expect(await screen.findByRole('heading', { name: 'Bob' })).toBeInTheDocument()
  expect(await screen.findByRole('article', { name: 'bobs.drop.example.com' })).toBeInTheDocument()
  await waitFor(() => expect(screen.queryByRole('article', { name: 'mine.drop.example.com' })).not.toBeInTheDocument())
  expect(screen.queryByText('Hi')).not.toBeInTheDocument()
  expect(screen.getByText('Bob here')).toBeInTheDocument()
})

// An upload is seconds of nothing on a slow link, and a file input left enabled through it invites a
// second overlapping PUT. The page says it is working and takes the control away while it is.
test('an upload in flight is said out loud, and the input is not offered again until it lands', async () => {
  const { release, uploads } = server({ hold: true })
  mount('/users/A')
  expect(await screen.findByRole('heading', { name: 'Alice' })).toBeInTheDocument()
  const input = screen.getByLabelText('Upload picture')
  const file = new File([new Uint8Array([137, 80, 78, 71])], 'me.png', { type: 'image/png' })
  await userEvent.upload(input, file)

  expect(await screen.findByText('Uploading your picture')).toBeInTheDocument()
  expect(input).toBeDisabled()
  // The menu item is disabled too, so the menu cannot start a second one.
  await userEvent.click(screen.getByRole('button', { name: 'Change picture' }))
  expect(await screen.findByRole('menuitem', { name: 'Upload picture' })).toHaveAttribute('data-disabled')
  await userEvent.keyboard('{Escape}')
  // A second choice while the first is running reaches nothing, which is the point of disabling it.
  await userEvent.upload(input, file)
  expect(uploads).toHaveLength(1)

  release()
  await waitFor(() => expect(screen.queryByText('Uploading your picture')).not.toBeInTheDocument())
  expect(screen.getByLabelText('Upload picture')).toBeEnabled()
  await waitFor(() => expect(picture()).toHaveAttribute('src', '/api/v1/users/A/avatar?v=new'))
})
