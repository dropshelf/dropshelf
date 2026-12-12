import { act, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useEffect } from 'react'
import { afterEach, expect, test, vi } from 'vitest'
import type { Anchor } from '../../api/types'
import { renderApp } from '../../test/render'
import { useCommentDraft, type CommentDraft } from '../drop/useCommentDraft'
import PinBox from './PinBox'

afterEach(() => {
  vi.unstubAllGlobals()
})

const march: Anchor = { path: '/', selector: '#march', tag: 'p', text: 'March' }
const kari = { id: 'K', email: 'kari@example.com', name: 'Kari' }

type Sent = { body: string; changeRequest?: boolean; anchor?: Anchor; mentions?: string[] }
function server(opts: { max?: number; refuse?: string } = {}) {
  const posts: Sent[] = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input).replace(/^https?:\/\/[^/]+/, '')
      if (url === '/api/v1/instance') return new Response(JSON.stringify({ social: { maxCommentBytes: opts.max ?? 4096 } }))
      if (url.startsWith('/api/v1/drops/lunch/mentionable')) return new Response(JSON.stringify({ items: [kari] }))
      if (url === '/api/v1/drops/lunch/comments' && init?.method === 'POST') {
        if (opts.refuse) return new Response(JSON.stringify({ title: 'Refused', detail: opts.refuse }), { status: 422, headers: { 'Content-Type': 'application/problem+json' } })
        posts.push(JSON.parse(init.body as string) as Sent)
        return new Response(JSON.stringify({ id: 'C9', body: 'x', replies: [], mentions: [], reactions: [] }), { status: 201 })
      }
      return new Response(JSON.stringify({ items: [] }))
    }),
  )
  return posts
}

function Harness({ settling = false, onCancel, onPosted, onDraft }: { settling?: boolean; onCancel: () => void; onPosted: (a: Anchor) => void; onDraft: (d: CommentDraft) => void }) {
  const draft = useCommentDraft('lunch')
  useEffect(() => {
    onDraft(draft)
  })
  return <PinBox slug="lunch" draft={draft} spot={{ anchor: march, label: '"March"' }} settling={settling} onCancel={onCancel} onPosted={onPosted} />
}
function mount(opts: { settling?: boolean } = {}) {
  const got: { draft: CommentDraft | null } = { draft: null }
  const onCancel = vi.fn()
  const onPosted = vi.fn()
  renderApp(<Harness settling={opts.settling} onCancel={onCancel} onPosted={onPosted} onDraft={(d) => (got.draft = d)} />)
  const dialog = screen.getByRole('dialog', { name: 'Comment on the page' })
  return { draft: () => got.draft!, onCancel, onPosted, dialog, field: within(dialog).getByRole('textbox'), send: within(dialog).getByRole('button', { name: 'Send' }) }
}

test('it is a dialog named "Comment on the page" and takes the focus when it opens', () => {
  server()
  const { dialog, field } = mount()
  // One name, on the dialog; the form inside it has none of its own to be read out twice.
  expect(dialog.querySelector('form')).not.toHaveAttribute('aria-label')
  expect(field).toHaveFocus()
  expect(field).toHaveAttribute('placeholder', 'Comment on "March"')
  // The spot is already chosen, so there is no pin icon here.
  expect(within(dialog).queryByRole('button', { name: 'Pin to page' })).toBeNull()
})

test("shows the draft's text and writes to it", async () => {
  server()
  const { draft, field, dialog } = mount()
  act(() => {
    draft().setBody('Written in the sidebar')
    draft().setChangeRequest(true)
  })
  expect(field).toHaveValue('Written in the sidebar')
  expect(within(dialog).getByRole('button', { name: 'Change request' })).toHaveAttribute('aria-pressed', 'true')
  await userEvent.type(field, ', and here')
  expect(draft().body).toBe('Written in the sidebar, and here')
  await userEvent.click(within(dialog).getByRole('button', { name: 'Change request' }))
  expect(draft().changeRequest).toBe(false)
})

test('Send posts the text, the toggle, the mentions and the spot, then clears the draft and reports the spot', async () => {
  const posts = server()
  const { draft, field, send, dialog, onPosted } = mount()
  await userEvent.type(field, 'Wrong month @Ka')
  await userEvent.click(await screen.findByRole('option', { name: /Kari/ }))
  await userEvent.click(within(dialog).getByRole('button', { name: 'Change request' }))
  await userEvent.click(send)
  await waitFor(() => expect(posts).toEqual([{ body: 'Wrong month @Kari', changeRequest: true, anchor: march, mentions: ['K'] }]))
  await waitFor(() => expect(onPosted).toHaveBeenCalledWith(march))
  expect(draft().body).toBe('')
  expect(draft().changeRequest).toBe(false)
  expect(draft().picked).toEqual([])
})

test('a failed send keeps the box and the text and says why', async () => {
  server({ refuse: 'Comments are closed on this drop' })
  const { field, send, dialog, onPosted, draft } = mount()
  await userEvent.type(field, 'Wrong month')
  await userEvent.click(send)
  expect(await within(dialog).findByRole('alert')).toHaveTextContent('Comments are closed on this drop')
  expect(field).toHaveValue('Wrong month')
  expect(draft().body).toBe('Wrong month')
  expect(onPosted).not.toHaveBeenCalled()
})

test('Cancel drops the spot and keeps the text', async () => {
  server()
  const { field, dialog, onCancel, draft } = mount()
  await userEvent.type(field, 'Half a thought')
  await userEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }))
  expect(onCancel).toHaveBeenCalledTimes(1)
  expect(draft().body).toBe('Half a thought')
})

test('Esc closes the mentions list first, then the box', async () => {
  server()
  const { field, onCancel } = mount()
  await userEvent.type(field, 'Ask @Ka')
  await screen.findByRole('option', { name: /Kari/ })
  // While the list is up the field keeps Esc from whoever is around it.
  expect(field).toHaveAttribute('data-escape-stays')
  await userEvent.keyboard('{Escape}')
  await waitFor(() => expect(screen.queryByRole('listbox')).toBeNull())
  expect(onCancel).not.toHaveBeenCalled()
  expect(field).not.toHaveAttribute('data-escape-stays')
  // With no list, Esc is the box's: the spot goes.
  await userEvent.keyboard('{Escape}')
  expect(onCancel).toHaveBeenCalledTimes(1)
})

test('over the limit Send is disabled and the line says "Too long, at most 4096 bytes"', async () => {
  server()
  const { draft, send, dialog } = mount()
  await waitFor(() => expect(send).toBeDisabled())
  act(() => draft().setBody('å'.repeat(2049)))
  expect(await within(dialog).findByRole('alert')).toHaveTextContent('Too long, at most 4096 bytes')
  expect(send).toBeDisabled()
  act(() => draft().setBody('å'.repeat(2048)))
  await waitFor(() => expect(send).toBeEnabled())
  expect(within(dialog).queryByRole('alert')).toBeNull()
})

test('Send ignores a press while settling', async () => {
  const posts = server()
  const { field, send } = mount({ settling: true })
  await userEvent.type(field, 'Wrong month')
  expect(send).toHaveAttribute('aria-disabled', 'true')
  await userEvent.click(send)
  await userEvent.type(field, '{Enter}')
  await new Promise((r) => setTimeout(r, 30))
  expect(posts).toEqual([])
})

test('when it closes, the focus goes back to where it was', async () => {
  server()
  const before = document.body.appendChild(document.createElement('button'))
  before.focus()
  const r = renderApp(<Harness onCancel={() => {}} onPosted={() => {}} onDraft={() => {}} />)
  expect(screen.getByRole('textbox')).toHaveFocus()
  r.unmount()
  expect(before).toHaveFocus()
  before.remove()
})

test('while the draft is being sent from another box, Send waits', async () => {
  server()
  const { draft, field, send } = mount()
  await userEvent.type(field, 'Wrong month')
  expect(send).toBeEnabled()
  act(() => draft().setSending(true))
  expect(send).toBeDisabled()
  act(() => draft().setSending(false))
  expect(send).toBeEnabled()
})

test('Send and Cancel are the icon buttons the panel has: an arrow and a cross, named for a screen reader, with no words', () => {
  const { dialog, send } = mount()
  const cancel = within(dialog).getByRole('button', { name: 'Cancel' })
  for (const b of [send, cancel]) {
    expect(b).toHaveTextContent('')
    expect(b.querySelector('svg')).toHaveAttribute('aria-hidden', 'true')
  }
  expect(send).toHaveClass('rounded-full')
  expect(send.querySelector('svg')).toHaveClass('lucide-arrow-up')
  expect(cancel.querySelector('svg')).toHaveClass('lucide-x')
})
