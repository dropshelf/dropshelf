import { act, fireEvent, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useEffect } from 'react'
import { afterEach, expect, test, vi } from 'vitest'
import type { Comment, Drop, User } from '../../api/types'
import { renderApp } from '../../test/render'
import { useCommentDraft, type CommentDraft } from '../drop/useCommentDraft'
import PinCard from './PinCard'

afterEach(() => {
  vi.unstubAllGlobals()
})

const arman: User = { id: 'A', email: 'arman@example.com', name: 'Arman', admin: false, bio: '', avatarUrl: null }
const drop: Drop = {
  name: null, description: null, slug: 'lunch', type: 'site', url: 'https://lunch.drop.example.com',
  owner: { id: 'A', email: 'arman@example.com', name: 'Arman' }, visibility: 'public', role: 'owner',
  social: { likes: 0, comments: 1, likedByMe: false, bookmarkedByMe: false, openChangeRequests: 0 },
  retention: '7d', expiresAt: null, currentDeploy: null, waitingVersion: null, createdAt: '', updatedAt: '',
}
const base = { parentId: null, version: 5, resolved: null, via: null, anchor: null, number: null, editedAt: null, reactions: [], changeRequest: false, mentions: [], replies: [] }
const kariO = { id: 'K', email: 'kari@example.com', name: 'Kari' }
const armanO = { id: 'A', email: 'arman@example.com', name: 'Arman' }
const reply = (id: string, body: string, minutes: number, extra: Partial<Comment> = {}): Comment => ({ ...base, id, author: armanO, body, createdAt: new Date(Date.now() - minutes * 60_000).toISOString(), parentId: 'C3', ...extra })
const comment: Comment = {
  ...base,
  id: 'C3',
  author: kariO,
  body: 'Wrong month, @Arman?',
  mentions: [armanO],
  createdAt: new Date(Date.now() - 2 * 3_600_000).toISOString(),
  number: 3,
  anchor: { path: '/', selector: '#march', tag: 'p', text: 'March' },
  reactions: [{ emoji: 'heart', count: 2, mine: false, users: [] }] as unknown as Comment['reactions'],
  replies: [reply('R1', 'Yes, fixing', 60), reply('R2', 'Done now', 5)],
}

type Sent = { body: string; parentId?: string; mentions?: string[] }
function server(opts: { unread?: boolean } = {}) {
  const posts: Sent[] = []
  const read: string[][] = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input).replace(/^https?:\/\/[^/]+/, '')
      if (url === '/api/v1/instance') return new Response(JSON.stringify({ social: { maxCommentBytes: 4096 } }))
      if (url.startsWith('/api/v1/drops/lunch/mentionable')) return new Response(JSON.stringify({ items: [kariO] }))
      if (url === '/api/v1/drops/lunch/comments' && init?.method === 'POST') {
        posts.push(JSON.parse(init.body as string) as Sent)
        return new Response(JSON.stringify(reply('R9', 'x', 0)), { status: 201 })
      }
      if (url.startsWith('/api/v1/me/notifications?')) {
        const line = (id: string, commentId: string, slug: string) => ({ id, kind: 'comment', drop: { slug, name: null }, commentId, actor: kariO, count: 1, excerpt: 'x', createdAt: new Date().toISOString(), read: false })
        if (!opts.unread) return new Response(JSON.stringify({ items: [], unread: 0 }))
        return new Response(JSON.stringify({ items: url.endsWith('limit=1') ? [] : [line('N1', 'C3', 'lunch'), line('N2', 'C4', 'lunch'), line('N3', 'C3', 'other')], unread: 3 }))
      }
      if (url === '/api/v1/me/notifications/read') {
        read.push((JSON.parse(init!.body as string) as { ids: string[] }).ids)
        return new Response(null, { status: 204 })
      }
      return new Response(JSON.stringify({ items: [] }))
    }),
  )
  return { posts, read }
}

const rootProps = () => ({ onPointerEnter: vi.fn(), onPointerLeave: vi.fn(), onFocus: vi.fn(), onBlur: vi.fn() })
function Harness({ c, focusReply = 0, settling = false, onClose, onShow, onDraft, props }: { c: Comment; focusReply?: number; settling?: boolean; onClose: () => void; onShow: () => void; onDraft: (d: CommentDraft) => void; props: ReturnType<typeof rootProps> }) {
  const draft = useCommentDraft('lunch')
  useEffect(() => {
    onDraft(draft)
  })
  return <PinCard comment={c} drop={drop} me={arman} draft={draft} focusReply={focusReply} settling={settling} rootProps={props} onClose={onClose} onShow={onShow} />
}
function mount(c: Comment = comment, opts: { focusReply?: number; settling?: boolean } = {}) {
  const got: { draft: CommentDraft | null } = { draft: null }
  const onClose = vi.fn()
  const onShow = vi.fn()
  const props = rootProps()
  const r = renderApp(<Harness c={c} {...opts} onClose={onClose} onShow={onShow} onDraft={(d) => (got.draft = d)} props={props} />)
  const card = screen.getByRole('dialog')
  return { card, draft: () => got.draft!, onClose, onShow, props, r, field: () => within(card).getByRole('textbox', { name: 'Reply to Kari' }) }
}

test('it is a dialog named "Comment 3 from Kari" with no focus trap', () => {
  server()
  const { card } = mount()
  expect(card).toHaveAccessibleName('Comment 3 from Kari')
  expect(card).not.toHaveAttribute('aria-modal')
  // Opening it does not move the focus: the pin was only hovered.
  expect(card.contains(document.activeElement)).toBe(false)
})

test('shows the number, the author, the time, the text with mentions and the replies oldest first', () => {
  server()
  const { card } = mount()
  expect(within(card).getByText('#3')).toBeInTheDocument()
  expect(within(card).getAllByText('Kari')[0]).toBeInTheDocument()
  expect(card.querySelector('time')).toHaveAttribute('datetime', comment.createdAt)
  expect(within(card).getByText('@Arman')).toHaveClass('text-accent-text')
  const replies = within(card).getByRole('list', { name: 'Replies' })
  expect(within(replies).getAllByRole('listitem').map((li) => li.querySelector('p')?.textContent)).toEqual(['Yes, fixing', 'Done now'])
})

test('shows the Change request tag, the via badge and "Resolved by Arman" when they apply', () => {
  server()
  const asked = { ...comment, changeRequest: true, via: 'Claude Code', replies: [reply('R1', 'By an agent', 3, { via: 'Cursor' })] }
  const open = mount(asked)
  expect(within(open.card).getByText('Change request')).toBeInTheDocument()
  expect(within(open.card).getByText('via Claude Code')).toBeInTheDocument()
  expect(within(open.card).getByText('via Cursor')).toBeInTheDocument()
  expect(within(open.card).queryByText(/^Resolved by/)).toBeNull()
  open.r.unmount()
  const { card, r } = mount({ ...asked, resolved: { by: armanO, at: new Date().toISOString(), version: 6 } })
  expect(within(card).getByText('Resolved by Arman')).toBeInTheDocument()
  expect(within(card).getByText('Resolved')).toBeInTheDocument()
  r.unmount()
  mount()
  expect(screen.queryByText('Change request')).toBeNull()
  expect(screen.queryByText(/^Resolved by/)).toBeNull()
  expect(screen.queryByText(/^via /)).toBeNull()
})

test('has no reactions, resolve, edit or delete', () => {
  server()
  const { card } = mount({ ...comment, author: armanO, changeRequest: true })
  expect(within(card).queryByRole('button', { name: /reaction|React/i })).toBeNull()
  expect(within(card).queryByRole('button', { name: /Resolve|Reopen/ })).toBeNull()
  expect(within(card).queryByRole('button', { name: /Edit/ })).toBeNull()
  expect(within(card).queryByRole('button', { name: /Delete/ })).toBeNull()
  expect(within(card).queryByRole('toolbar')).toBeNull()
  // Its buttons are Show in comments and the reply's Send, nothing else.
  expect(within(card).getAllByRole('button').map((b) => b.getAttribute('aria-label') ?? b.textContent)).toEqual(['Show in comments', 'Send'])
})

test("a reply posts with the parent's id and its mentions, and clears that reply draft", async () => {
  const { posts } = server()
  const { field, card, draft } = mount()
  await userEvent.type(field(), 'Thanks @Ka')
  await userEvent.click(await screen.findByRole('option', { name: /Kari/ }))
  expect(draft().replies.C3).toBe('Thanks @Kari ')
  await userEvent.click(within(card).getByRole('button', { name: 'Send' }))
  await waitFor(() => expect(posts).toEqual([{ body: 'Thanks @Kari', parentId: 'C3', mentions: ['K'] }]))
  await waitFor(() => expect(draft().replies.C3).toBe(''))
  await waitFor(() => expect(field()).toHaveValue(''))
})

test("a reply typed and left is in the draft, and a draft from the sidebar's reply box is in the card", async () => {
  server()
  const first = mount()
  await userEvent.type(first.field(), 'Half a reply')
  expect(first.draft().replies.C3).toBe('Half a reply')
  first.r.unmount()
  // Written elsewhere before the card opens, it is there when it does.
  const got: { draft: CommentDraft | null } = { draft: null }
  function Seeded() {
    const draft = useCommentDraft('lunch')
    useEffect(() => {
      got.draft = draft
    })
    return draft.replies.C3 === undefined ? <button onClick={() => draft.setReply('C3', 'From the sidebar')}>Seed</button> : <PinCard comment={comment} drop={drop} me={arman} draft={draft} focusReply={0} settling={false} rootProps={rootProps()} onClose={() => {}} onShow={() => {}} />
  }
  renderApp(<Seeded />)
  await userEvent.click(screen.getByRole('button', { name: 'Seed' }))
  expect(screen.getByRole('textbox', { name: 'Reply to Kari' })).toHaveValue('From the sidebar')
})

test('Show in comments calls onShow', async () => {
  server()
  const { card, onShow } = mount()
  await userEvent.click(within(card).getByRole('button', { name: 'Show in comments' }))
  expect(onShow).toHaveBeenCalledTimes(1)
})

test('Esc closes with refocus, after the mentions list has had it', async () => {
  server()
  const { field, onClose } = mount()
  await userEvent.type(field(), '@Ka')
  await screen.findByRole('option', { name: /Kari/ })
  await userEvent.keyboard('{Escape}')
  await waitFor(() => expect(screen.queryByRole('listbox')).toBeNull())
  expect(onClose).not.toHaveBeenCalled()
  await userEvent.keyboard('{Escape}')
  expect(onClose).toHaveBeenCalledWith({ refocus: true })
})

test('focusReply puts the focus in the reply box, when it opens and when it is asked for later', () => {
  server()
  const first = mount(comment, { focusReply: 1 })
  expect(first.field()).toHaveFocus()
  first.r.unmount()
  const later = mount()
  expect(later.field()).not.toHaveFocus()
  later.r.rerender(<Harness c={comment} focusReply={1} onClose={() => {}} onShow={() => {}} onDraft={() => {}} props={rootProps()} />)
  expect(later.field()).toHaveFocus()
})

test('Send ignores a press while settling', async () => {
  const { posts } = server()
  const { field, card } = mount(comment, { settling: true })
  await userEvent.type(field(), 'Not yet')
  const send = within(card).getByRole('button', { name: 'Send' })
  expect(send).toHaveAttribute('aria-disabled', 'true')
  await userEvent.click(send)
  await new Promise((r) => setTimeout(r, 30))
  expect(posts).toEqual([])
})

test('the pointer and the focus in the card are told to whoever holds it', async () => {
  server()
  const { card, props, field } = mount()
  fireEvent.pointerEnter(card)
  expect(props.onPointerEnter).toHaveBeenCalled()
  fireEvent.pointerLeave(card)
  expect(props.onPointerLeave).toHaveBeenCalled()
  act(() => field().focus())
  expect(props.onFocus).toHaveBeenCalled()
  act(() => field().blur())
  expect(props.onBlur).toHaveBeenCalled()
})

test("a card marks its comment's notifications read when the reader moves the pointer in it, not when it opens", async () => {
  const { read } = server({ unread: true })
  const { card } = mount()
  await new Promise((r) => setTimeout(r, 60))
  expect(read).toEqual([])
  fireEvent.pointerMove(card)
  // Only this comment's lines on this drop, once.
  await waitFor(() => expect(read).toEqual([['N1']]))
  fireEvent.pointerMove(card)
  fireEvent.keyDown(within(card).getByRole('textbox'), { key: 'a' })
  await new Promise((r) => setTimeout(r, 30))
  expect(read).toEqual([['N1']])
})

test('a key pressed in the card marks its notifications read too', async () => {
  const { read } = server({ unread: true })
  const { card } = mount()
  await new Promise((r) => setTimeout(r, 60))
  fireEvent.keyDown(within(card).getByRole('textbox'), { key: 'a' })
  await waitFor(() => expect(read).toEqual([['N1']]))
})

// A click the page reports can be made up by the page. It may open the card with the focus in the
// reply box, and that alone, with nothing done by the reader, marks nothing read.
test('the focus put in the reply box as the card opens marks nothing read', async () => {
  const { read } = server({ unread: true })
  const { field } = mount(comment, { focusReply: 1 })
  expect(field()).toHaveFocus()
  await new Promise((r) => setTimeout(r, 120))
  expect(read).toEqual([])
  // The unread lines were there to mark: the reader's own key does it.
  fireEvent.keyDown(field(), { key: 'a' })
  await waitFor(() => expect(read).toEqual([['N1']]))
})

test('the reply field says Reply… while it is empty', () => {
  server()
  const { field } = mount()
  expect(field()).toHaveAttribute('placeholder', 'Reply…')
})

test('after a reply is sent from the card, the focus is in the empty box that takes its place', async () => {
  const { posts } = server()
  const { field, card } = mount()
  await userEvent.type(field(), 'Thanks')
  await userEvent.click(within(card).getByRole('button', { name: 'Send' }))
  await waitFor(() => expect(posts).toHaveLength(1))
  await waitFor(() => expect(field()).toHaveValue(''))
  await waitFor(() => expect(field()).toHaveFocus())
})

test('a 4096-byte body and 40 replies scroll inside a card no taller than its max height, with the reply box still in view', () => {
  server()
  const long: Comment = { ...comment, body: 'å'.repeat(2048), mentions: [], replies: Array.from({ length: 40 }, (_, i) => reply(`R${i}`, `Reply ${i}`, 100 - i)) }
  const { card } = mount(long)
  expect(card).toHaveClass('max-w-[360px]', 'w-[360px]', 'flex', 'flex-col')
  expect(card.style.maxHeight).toBe('calc(var(--stage-h, 100vh) * 0.6)')
  const scroller = card.querySelector('[data-card-scroll]')!
  expect(scroller).toHaveClass('overflow-y-auto', 'min-h-0')
  expect(within(scroller as HTMLElement).getAllByRole('listitem')).toHaveLength(40)
  const form = within(card).getByRole('textbox', { name: 'Reply to Kari' }).closest('form')!
  expect(scroller.contains(form)).toBe(false)
  expect(form.parentElement).toHaveClass('shrink-0')
  // Long words wrap rather than widen the card.
  expect(within(scroller as HTMLElement).getByText('å'.repeat(2048))).toHaveClass('[overflow-wrap:anywhere]')
})

// The card's reply box is one line with Send at its end, as the panel's comment box is while it is
// closed. A click or the focus opens it, and it stays open while it holds words.
test('the reply box is one line until it is clicked into, and stays open while it holds words', async () => {
  server()
  const { field, card } = mount()
  const frame = () => field().parentElement!
  expect(frame()).toHaveAttribute('data-expanded', 'false')
  expect(within(card).getByRole('button', { name: 'Send' })).toBeInTheDocument()
  await userEvent.click(field())
  expect(frame()).toHaveAttribute('data-expanded', 'true')
  await userEvent.type(field(), 'Hello')
  act(() => field().blur())
  expect(frame()).toHaveAttribute('data-expanded', 'true')
  await userEvent.clear(field())
  act(() => field().blur())
  expect(frame()).toHaveAttribute('data-expanded', 'false')
})

test('asked a second time, the focus goes into the reply box again', () => {
  server()
  const { field, r } = mount(comment, { focusReply: 1 })
  expect(field()).toHaveFocus()
  act(() => field().blur())
  expect(field()).not.toHaveFocus()
  r.rerender(<Harness c={comment} focusReply={2} onClose={() => {}} onShow={() => {}} onDraft={() => {}} props={rootProps()} />)
  expect(field()).toHaveFocus()
})

test('a reply written meanwhile in the thread shows in the card, so the card never sends older words', async () => {
  server()
  const { field, draft } = mount()
  await userEvent.type(field(), 'First')
  act(() => draft().setReply('C3', 'First, then more from the thread'))
  expect(field()).toHaveValue('First, then more from the thread')
})

// While the card has just moved, the pointer moving in it may be the card moving under the pointer.
test('the pointer moving in a card that is settling marks nothing read', async () => {
  const { read } = server({ unread: true })
  const { card } = mount(comment, { settling: true })
  await new Promise((r) => setTimeout(r, 60))
  fireEvent.pointerMove(card)
  await new Promise((r) => setTimeout(r, 60))
  expect(read).toEqual([])
  fireEvent.keyDown(within(card).getByRole('textbox'), { key: 'a' })
  await waitFor(() => expect(read).toEqual([['N1']]))
})
