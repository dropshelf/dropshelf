import { screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test, vi } from 'vitest'
import ReactionButtons from './ReactionButtons'
import { useSite } from '../../api/queries'
import { renderApp } from '../../test/render'
import type { Site, Social } from '../../api/types'

afterEach(() => vi.unstubAllGlobals())

const base: Omit<Site, 'social'> = {
  slug: 'lunch',
  url: 'https://lunch.drop.example.com',
  owner: { id: 'A', email: 'a@example.com', name: 'Ada' },
  visibility: 'public',
  retention: '7d',
  expiresAt: null,
  currentDeploy: null,
  createdAt: '',
  updatedAt: '',
}

type Call = { url: string; method: string; body: unknown; contentType: string | null }

/**
 * server is the half of the API these buttons touch, holding the one social block it answers with.
 * The numbers it reports after a write are deliberately not the numbers a client could have guessed:
 * a like takes the count to 7 and an unlike to 5, neither of which is two plus or minus one, so a
 * count on screen that matches them can only have come from here.
 */
function server(social: Social) {
  const calls: Call[] = []
  let state = social
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input).replace(/^https?:\/\/[^/]+/, '')
      const method = init?.method ?? 'GET'
      calls.push({ url, method, body: init?.body, contentType: (init?.headers as Record<string, string> | undefined)?.['Content-Type'] ?? null })
      if (url === '/api/v1/sites/lunch' && method === 'GET') return new Response(JSON.stringify({ ...base, social: state }))
      if (url === '/api/v1/sites/lunch/like' && method === 'PUT') {
        state = { ...state, likes: 7, likedByMe: true }
        return new Response(null, { status: 204 })
      }
      if (url === '/api/v1/sites/lunch/like' && method === 'DELETE') {
        state = { ...state, likes: 5, likedByMe: false }
        return new Response(null, { status: 204 })
      }
      if (url === '/api/v1/sites/lunch/bookmark' && method === 'PUT') {
        state = { ...state, bookmarkedByMe: true }
        return new Response(null, { status: 204 })
      }
      if (url === '/api/v1/sites/lunch/bookmark' && method === 'DELETE') {
        state = { ...state, bookmarkedByMe: false }
        return new Response(null, { status: 204 })
      }
      return new Response(JSON.stringify({ title: 'Not found', status: 404 }), { status: 404 })
    }),
  )
  return calls
}

/**
 * Live mounts the buttons over the same read the dashboard itself uses, which is the point of the
 * harness: the site the buttons render is whatever the last GET answered, so a count that appears
 * after a toggle is the server's and cannot be a guess the component made locally.
 */
function Live() {
  const site = useSite('lunch')
  return site.data ? <ReactionButtons site={site.data} /> : <p>waiting</p>
}

const likeBtn = () => screen.getByRole('button', { name: 'Like lunch' })
const markBtn = () => screen.getByRole('button', { name: 'Bookmark lunch' })

const reads = (calls: Call[], path: string) => calls.filter((c) => c.url === path && c.method !== 'GET')

test('a like that is off is a bodyless PUT, and the count that follows is the server\'s own', async () => {
  const calls = server({ likes: 2, comments: 0, likedByMe: false, bookmarkedByMe: false })
  renderApp(<Live />)
  await vi.waitFor(() => expect(likeBtn()).toHaveTextContent('Like 2'))
  expect(likeBtn()).toHaveAttribute('aria-pressed', 'false')

  await userEvent.click(likeBtn())

  await vi.waitFor(() => expect(reads(calls, '/api/v1/sites/lunch/like')).toHaveLength(1))
  const put = reads(calls, '/api/v1/sites/lunch/like')[0]
  expect(put.method).toBe('PUT')
  // No body at all: the route takes none. The media type still has to be declared, because the CSRF
  // rule a session is checked by is about the method and not about whether anything was sent.
  expect(put.body).toBeUndefined()
  expect(put.contentType).toBe('application/json')

  // 7 is the server's number. An optimistic 2 + 1 would read 3 here, and a component that left the
  // count alone would read 2.
  await vi.waitFor(() => expect(likeBtn()).toHaveTextContent('Liked 7'))
  expect(likeBtn()).toHaveAttribute('aria-pressed', 'true')
})

test('a like that is on is a DELETE, and the count that follows is the server\'s own', async () => {
  const calls = server({ likes: 2, comments: 0, likedByMe: true, bookmarkedByMe: false })
  renderApp(<Live />)
  await vi.waitFor(() => expect(likeBtn()).toHaveTextContent('Liked 2'))
  expect(likeBtn()).toHaveAttribute('aria-pressed', 'true')

  await userEvent.click(likeBtn())

  await vi.waitFor(() => expect(reads(calls, '/api/v1/sites/lunch/like')).toHaveLength(1))
  const gone = reads(calls, '/api/v1/sites/lunch/like')[0]
  expect(gone.method).toBe('DELETE')
  expect(gone.body).toBeUndefined()
  // RFC 9110 ties a media type to content, and the middleware does not check a DELETE.
  expect(gone.contentType).toBeNull()

  // 5, not 1, which is what an optimistic subtraction would have shown.
  await vi.waitFor(() => expect(likeBtn()).toHaveTextContent('Like 5'))
  expect(likeBtn()).toHaveAttribute('aria-pressed', 'false')
})

test('a bookmark is a PUT then a DELETE, and it moves nothing anyone else can see', async () => {
  const calls = server({ likes: 2, comments: 0, likedByMe: false, bookmarkedByMe: false })
  renderApp(<Live />)
  await vi.waitFor(() => expect(markBtn()).toHaveTextContent('Bookmark'))
  expect(markBtn()).toHaveAttribute('aria-pressed', 'false')

  await userEvent.click(markBtn())
  await vi.waitFor(() => expect(markBtn()).toHaveAttribute('aria-pressed', 'true'))
  expect(reads(calls, '/api/v1/sites/lunch/bookmark').map((c) => c.method)).toEqual(['PUT'])
  expect(reads(calls, '/api/v1/sites/lunch/bookmark')[0].body).toBeUndefined()
  expect(reads(calls, '/api/v1/sites/lunch/bookmark')[0].contentType).toBe('application/json')

  // The shared half of the site is untouched by a bookmark: the like is still off and still says 2,
  // so nothing another member's screen shows has moved. Nothing was written to the like route either.
  expect(likeBtn()).toHaveTextContent('Like 2')
  expect(likeBtn()).toHaveAttribute('aria-pressed', 'false')
  expect(reads(calls, '/api/v1/sites/lunch/like')).toHaveLength(0)

  await vi.waitFor(() => expect(markBtn()).toBeEnabled())
  await userEvent.click(markBtn())
  await vi.waitFor(() => expect(markBtn()).toHaveAttribute('aria-pressed', 'false'))
  expect(reads(calls, '/api/v1/sites/lunch/bookmark').map((c) => c.method)).toEqual(['PUT', 'DELETE'])
  expect(likeBtn()).toHaveTextContent('Like 2')
})

test('the bookmark carries no number, so it says nothing about anybody but the reader', () => {
  server({ likes: 2, comments: 3, likedByMe: false, bookmarkedByMe: true })
  // Rendered from a fixture rather than from the read, because the claim is about what the markup
  // can ever contain and not about a round trip.
  renderApp(<ReactionButtons site={{ ...base, social: { likes: 2, comments: 3, likedByMe: false, bookmarkedByMe: true } }} />)
  expect(markBtn().textContent).toBe('Bookmarked')
  expect(markBtn().textContent).not.toMatch(/\d/)
  // The like's count is everyone's and is on screen, which is what makes the line above a claim
  // about the bookmark rather than about a component that prints no numbers at all.
  expect(likeBtn()).toHaveTextContent('Like 2')
})
