import { screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test, vi } from 'vitest'
import CommentCard from './CommentCard'
import { renderApp } from '../../test/render'
import type { Comment, Drop, User } from '../../api/types'

afterEach(() => {
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

const arman: User = { id: 'A', email: 'arman@example.com', name: 'Arman', admin: true, bio: '', avatarUrl: null }
const kari: User = { id: 'K', email: 'kari@example.com', name: 'Kari', admin: false, bio: '', avatarUrl: null }
const drop: Drop = {
  name: null, description: null, slug: 'sales', type: 'site', url: 'https://sales.drop.example.com',
  owner: { id: 'A', email: 'arman@example.com', name: 'Arman' }, visibility: 'public', role: 'owner',
  social: { likes: 0, comments: 1, likedByMe: false, bookmarkedByMe: false, openChangeRequests: 1 },
  retention: '7d', expiresAt: null, currentDeploy: null, waitingVersion: null, createdAt: '', updatedAt: '',
}
const vic = { id: 'V', email: 'vic@example.com', name: 'Vic' }
const reply: Comment = {
  id: 'R1', author: { id: 'A', email: 'arman@example.com', name: 'Arman' }, body: 'Fixed in v6.', createdAt: new Date().toISOString(), parentId: 'C1', replies: [],
  version: 6, resolved: null, via: null, anchor: null, number: null, editedAt: null, reactions: [], changeRequest: false, mentions: [],
}
const comment: Comment = {
  id: 'C1', author: { id: 'K', email: 'kari@example.com', name: 'Kari' }, body: '@Vic can March use the same blue?',
  createdAt: new Date().toISOString(), parentId: null, version: 5, resolved: null, via: null, anchor: null, number: 4, editedAt: null, reactions: [], changeRequest: true,
  mentions: [vic], replies: [reply],
}

type Sent = { body: string; mentions: string[]; changeRequest?: boolean }

// server answers a PATCH with the comment as the server would store it.
function server() {
  const calls: { url: string; method: string; sent?: Sent }[] = []
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = String(input).replace(/^https?:\/\/[^/]+/, '')
    const method = init?.method ?? 'GET'
    const sent = init?.body ? (JSON.parse(init.body as string) as Sent) : undefined
    calls.push({ url, method, sent })
    if (method === 'PATCH' && sent) {
      const was = url.endsWith('/R1') ? reply : comment
      const saved: Comment = { ...was, body: sent.body, changeRequest: sent.changeRequest ?? was.changeRequest, mentions: sent.mentions.includes('V') ? [vic] : [], editedAt: new Date().toISOString() }
      return new Response(JSON.stringify(saved))
    }
    if (url === '/api/v1/instance') return new Response(JSON.stringify({ social: { maxCommentBytes: 4000 } }))
    return new Response(JSON.stringify({ items: [] }))
  }))
  return calls
}

const noop = () => {}
const patches = (calls: ReturnType<typeof server>) => calls.filter((c) => c.method === 'PATCH')

test('Edit is offered on your own comment and reply only, not to the owner or an admin on someone else’s', () => {
  server()
  const { unmount } = renderApp(<CommentCard comment={comment} drop={drop} me={arman} highlight={false} onReply={noop} />)
  expect(screen.queryByRole('button', { name: 'Edit your comment' })).not.toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Edit your reply' })).toBeInTheDocument()
  unmount()
  renderApp(<CommentCard comment={comment} drop={drop} me={kari} highlight={false} onReply={noop} />)
  expect(screen.getByRole('button', { name: 'Edit your comment' })).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Edit your reply' })).not.toBeInTheDocument()
})

test('Edit sits after Reply and before Delete in the bar', () => {
  server()
  renderApp(<CommentCard comment={comment} drop={drop} me={kari} highlight={false} onReply={noop} />)
  const bar = screen.getByRole('toolbar', { name: 'Comment actions' })
  const names = [...bar.querySelectorAll('button')].map((b) => b.getAttribute('aria-label'))
  expect(names.indexOf('Edit your comment')).toBe(names.indexOf('Reply to Kari') + 1)
  expect(names.indexOf('Delete comment by kari@example.com')).toBe(names.indexOf('Edit your comment') + 1)
})

test('the author edits the text and makes a change request a plain comment, keeping the mention', async () => {
  const calls = server()
  renderApp(<CommentCard comment={comment} drop={drop} me={kari} highlight={false} onReply={noop} />)
  await userEvent.click(screen.getByRole('button', { name: 'Edit your comment' }))
  const box = screen.getByRole('textbox', { name: 'Edit your comment' })
  expect(box).toHaveValue('@Vic can March use the same blue?')
  expect(box).toHaveFocus()
  expect(screen.queryByRole('toolbar', { name: 'Comment actions' })).not.toBeInTheDocument()
  // Nothing covers the pill while the bar is gone, so it stays.
  expect(screen.getByText('Change request').className).not.toMatch(/group-focus-within\/main:opacity-0/)
  await userEvent.type(box, ' And April.')
  await userEvent.click(screen.getByRole('button', { name: 'Change request', pressed: true }))
  await userEvent.click(screen.getByRole('button', { name: 'Save' }))
  await vi.waitFor(() => expect(patches(calls)).toHaveLength(1))
  expect(patches(calls)[0]).toEqual({
    url: '/api/v1/drops/sales/comments/C1', method: 'PATCH',
    sent: { body: '@Vic can March use the same blue? And April.', mentions: ['V'], changeRequest: false },
  })
  await vi.waitFor(() => expect(screen.queryByRole('textbox', { name: 'Edit your comment' })).not.toBeInTheDocument())
  expect(screen.getByRole('button', { name: 'Edit your comment' })).toHaveFocus()
})

test('Esc cancels the edit without a request and gives the focus back to Edit', async () => {
  const calls = server()
  renderApp(<CommentCard comment={comment} drop={drop} me={kari} highlight={false} onReply={noop} />)
  await userEvent.click(screen.getByRole('button', { name: 'Edit your comment' }))
  await userEvent.type(screen.getByRole('textbox', { name: 'Edit your comment' }), ' never mind')
  await userEvent.keyboard('{Escape}')
  expect(screen.queryByRole('textbox', { name: 'Edit your comment' })).not.toBeInTheDocument()
  expect(screen.getByText('@Vic')).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Edit your comment' })).toHaveFocus()
  expect(patches(calls)).toHaveLength(0)
})

test('Cancel puts the text back as it was', async () => {
  const calls = server()
  renderApp(<CommentCard comment={comment} drop={drop} me={kari} highlight={false} onReply={noop} />)
  await userEvent.click(screen.getByRole('button', { name: 'Edit your comment' }))
  await userEvent.clear(screen.getByRole('textbox', { name: 'Edit your comment' }))
  await userEvent.click(screen.getByRole('button', { name: 'Cancel' }))
  expect(screen.getByText(/can March use the same blue\?/)).toBeInTheDocument()
  expect(patches(calls)).toHaveLength(0)
})

test('saving the text as it stands sends nothing', async () => {
  const calls = server()
  renderApp(<CommentCard comment={comment} drop={drop} me={kari} highlight={false} onReply={noop} />)
  await userEvent.click(screen.getByRole('button', { name: 'Edit your comment' }))
  await userEvent.click(screen.getByRole('button', { name: 'Save' }))
  expect(screen.queryByRole('textbox', { name: 'Edit your comment' })).not.toBeInTheDocument()
  expect(patches(calls)).toHaveLength(0)
})

test('a reply is edited without the change request toggle and sends no change request', async () => {
  const calls = server()
  renderApp(<CommentCard comment={comment} drop={drop} me={arman} highlight={false} onReply={noop} />)
  await userEvent.click(screen.getByRole('button', { name: 'Edit your reply' }))
  const box = screen.getByRole('textbox', { name: 'Edit your reply' })
  expect(screen.queryByRole('button', { name: 'Change request', pressed: false })).not.toBeInTheDocument()
  await userEvent.clear(box)
  await userEvent.type(box, 'Fixed in v7.')
  await userEvent.click(screen.getByRole('button', { name: 'Save' }))
  await vi.waitFor(() => expect(patches(calls)).toHaveLength(1))
  expect(patches(calls)[0].sent).toEqual({ body: 'Fixed in v7.', mentions: [] })
})

test('an emptied box cannot be saved', async () => {
  server()
  renderApp(<CommentCard comment={comment} drop={drop} me={kari} highlight={false} onReply={noop} />)
  await userEvent.click(screen.getByRole('button', { name: 'Edit your comment' }))
  await userEvent.clear(screen.getByRole('textbox', { name: 'Edit your comment' }))
  expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled()
})

test('an edited comment says so after its time', () => {
  server()
  renderApp(<CommentCard comment={{ ...comment, editedAt: new Date().toISOString(), replies: [] }} drop={drop} me={kari} highlight={false} onReply={noop} />)
  expect(screen.getAllByText('edited')).toHaveLength(1)
})

test('someone tagged before under another name stays tagged after an edit', async () => {
  const calls = server()
  const renamed = { id: 'V', email: 'vic@example.com', name: 'Vic Nordmann' }
  renderApp(<CommentCard comment={{ ...comment, mentions: [renamed], replies: [] }} drop={drop} me={kari} highlight={false} onReply={noop} />)
  await userEvent.click(screen.getByRole('button', { name: 'Edit your comment' }))
  await userEvent.type(screen.getByRole('textbox', { name: 'Edit your comment' }), ' And April.')
  await userEvent.click(screen.getByRole('button', { name: 'Save' }))
  await vi.waitFor(() => expect(patches(calls)).toHaveLength(1))
  expect(patches(calls)[0].sent?.mentions).toEqual(['V'])
})
