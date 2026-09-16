import { screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test, vi } from 'vitest'
import Comments from './Comments'
import { useSites } from '../../api/queries'
import { renderApp } from '../../test/render'
import type { Comment, Site, User } from '../../api/types'

afterEach(() => vi.unstubAllGlobals())

const me: User = { id: 'B', email: 'bob@example.com', name: 'Bob', admin: false, bio: '', avatarUrl: null }
const site: Site = {
  slug: 'lunch',
  url: 'https://lunch.drop.example.com',
  owner: { id: 'A', email: 'ada@example.com', name: 'Ada' },
  visibility: 'public',
  social: { likes: 0, comments: 2, likedByMe: false, bookmarkedByMe: false },
  retention: '7d',
  expiresAt: null,
  currentDeploy: null,
  createdAt: '',
  updatedAt: '',
}
const mine: Comment = { id: 'C1', author: { id: 'B', email: 'bob@example.com', name: 'Bob' }, body: 'Mine', createdAt: new Date().toISOString() }
const theirs: Comment = { id: 'C2', author: { id: 'Z', email: 'zed@example.com', name: 'Zed' }, body: 'Theirs', createdAt: new Date().toISOString() }

type Call = { url: string; method: string; body: unknown }

/**
 * server is the thread as the API holds it, so a post and a delete are visible in what the next read
 * answers rather than only in what the component did with its own state. maxCommentBytes is a
 * parameter because the cap is the instance's, and the byte test needs one small enough to cross with
 * a word.
 */
function server(opts: { maxCommentBytes?: number; items?: Comment[] } = {}) {
  const calls: Call[] = []
  let items = opts.items ?? [mine, theirs]
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input).replace(/^https?:\/\/[^/]+/, '')
      const method = init?.method ?? 'GET'
      calls.push({ url, method, body: init?.body })
      if (url === '/api/v1/instance') return new Response(JSON.stringify({ social: { maxCommentBytes: opts.maxCommentBytes ?? 4096 } }))
      // The home list carries whole site representations, and the comment count is one of their
      // fields, so it answers with however many comments the thread holds at the time it is asked.
      if (url.split('?')[0] === '/api/v1/sites') {
        return new Response(JSON.stringify({ items: [{ ...site, social: { ...site.social, comments: items.length } }] }))
      }
      if (url === '/api/v1/sites/lunch/comments' && method === 'POST') {
        const sent = (JSON.parse(init?.body as string) as { body: string }).body
        const c: Comment = { id: 'C3', author: { id: me.id, email: me.email, name: me.name }, body: sent, createdAt: new Date().toISOString() }
        items = [...items, c]
        return new Response(JSON.stringify(c), { status: 201 })
      }
      if (url === '/api/v1/sites/lunch/comments') return new Response(JSON.stringify({ items }))
      if (url.startsWith('/api/v1/sites/lunch/comments/') && method === 'DELETE') {
        items = items.filter((c) => !url.endsWith(c.id))
        return new Response(null, { status: 204 })
      }
      return new Response(JSON.stringify({ title: 'Not found', status: 404 }), { status: 404 })
    }),
  )
  return calls
}

const writes = (calls: Call[]) => calls.filter((c) => c.method !== 'GET')

/**
 * Listed mounts the thread next to the home list, which is the other cache that holds this site's
 * comment count. Nothing on the list renders that number yet, so this probe prints it: the claim is
 * about the cache the hooks keep, and the cache is what exists now.
 */
function Listed({ me: reader }: { me: User }) {
  const list = useSites(false, '')
  const first = list.data?.pages.flatMap((p) => p.items)[0]
  return (
    <>
      <Comments site={site} me={reader} />
      <p>list {first === undefined ? 'unread' : String(first.social.comments)}</p>
    </>
  )
}
const box = () => screen.getByRole('textbox', { name: /add a comment/i })
const post = () => screen.getByRole('button', { name: 'Post' })

test('a member who may delete nothing but their own is offered exactly that', async () => {
  server()
  renderApp(<Comments site={site} me={me} />)
  expect(await screen.findByText('Theirs')).toBeInTheDocument()
  expect(screen.getByText('Mine')).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Delete comment by bob@example.com' })).toBeInTheDocument()
  // The server would answer 403 for this one, so the button is not there to be pressed.
  expect(screen.queryByRole('button', { name: 'Delete comment by zed@example.com' })).not.toBeInTheDocument()
})

test("the site's owner is offered the delete on somebody else's comment", async () => {
  server()
  renderApp(<Comments site={site} me={{ ...me, id: 'A', email: 'ada@example.com' }} />)
  await screen.findByText('Theirs')
  expect(screen.getByRole('button', { name: 'Delete comment by zed@example.com' })).toBeInTheDocument()
})

test("an admin is offered the delete on somebody else's comment", async () => {
  server()
  renderApp(<Comments site={site} me={{ ...me, id: 'Q', email: 'quinn@example.com', admin: true }} />)
  await screen.findByText('Theirs')
  expect(screen.getByRole('button', { name: 'Delete comment by zed@example.com' })).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Delete comment by bob@example.com' })).toBeInTheDocument()
})

test('posting sends the trimmed body and the thread that follows is the server\'s', async () => {
  const calls = server()
  renderApp(<Comments site={site} me={me} />)
  await screen.findByText('Theirs')

  await userEvent.type(box(), '  Hello there  ')
  await userEvent.click(post())

  await vi.waitFor(() => expect(writes(calls)).toHaveLength(1))
  // The server trims before it stores, so the dashboard sends what the server would have kept.
  expect(writes(calls)[0]).toEqual({ url: '/api/v1/sites/lunch/comments', method: 'POST', body: '{"body":"Hello there"}' })
  // On screen because the invalidated read answered with it, not because the form put it there.
  expect(await screen.findByText('Hello there')).toBeInTheDocument()
  // And the box is empty again, so a second Post cannot repeat the first.
  await vi.waitFor(() => expect(box()).toHaveValue(''))
})

test('deleting names the comment in the path and the comment goes', async () => {
  const calls = server()
  renderApp(<Comments site={site} me={me} />)
  await screen.findByText('Mine')

  await userEvent.click(screen.getByRole('button', { name: 'Delete comment by bob@example.com' }))

  await vi.waitFor(() => expect(writes(calls)).toHaveLength(1))
  expect(writes(calls)[0]).toEqual({ url: '/api/v1/sites/lunch/comments/C1', method: 'DELETE', body: undefined })
  await vi.waitFor(() => expect(screen.queryByText('Mine')).not.toBeInTheDocument())
  expect(screen.getByText('Theirs')).toBeInTheDocument()
})

test('a comment posted or deleted moves the count in the list cache too', async () => {
  server()
  renderApp(<Listed me={me} />)
  await vi.waitFor(() => expect(screen.getByText('list 2')).toBeInTheDocument())
  await screen.findByText('Mine')

  await userEvent.type(box(), 'Three')
  await userEvent.click(post())
  await vi.waitFor(() => expect(screen.getByText('list 3')).toBeInTheDocument())

  // Two of the three are Bob's by now, so this is the first of them, which is the one he wrote first.
  await userEvent.click(screen.getAllByRole('button', { name: 'Delete comment by bob@example.com' })[0])
  await vi.waitFor(() => expect(screen.getByText('list 2')).toBeInTheDocument())
})

test('the cap counts bytes the way the server counts them, not characters', async () => {
  // Five bytes, which is four characters of Norwegian: the first takes two.
  const calls = server({ maxCommentBytes: 5, items: [] })
  renderApp(<Comments site={site} me={me} />)
  await screen.findByText('Nobody has commented yet.')

  await userEvent.type(box(), 'ærlig')
  // Five characters, six bytes. A form that counted characters would call this exactly at the cap
  // and let it go, and the server would then refuse it.
  await vi.waitFor(() => expect(screen.getByText(/6 of 5 bytes/)).toBeInTheDocument())
  expect(post()).toBeDisabled()
  expect(screen.getByRole('alert')).toHaveTextContent('too long by 1 bytes')

  await userEvent.type(box(), '{backspace}')
  await vi.waitFor(() => expect(screen.getByText(/5 of 5 bytes/)).toBeInTheDocument())
  expect(post()).toBeEnabled()

  // Nothing was sent while it was over the cap: the only write is the one that follows.
  expect(writes(calls)).toHaveLength(0)
  await userEvent.click(post())
  await vi.waitFor(() => expect(writes(calls)).toHaveLength(1))
  expect(writes(calls)[0].body).toBe('{"body":"ærli"}')
})
