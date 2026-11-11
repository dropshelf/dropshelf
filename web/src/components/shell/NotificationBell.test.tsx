import '../../test/extend'
import { screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { Route, Routes, useLocation } from 'react-router'
import { afterEach, expect, test, vi } from 'vitest'
import NotificationBell from './NotificationBell'
import { renderApp } from '../../test/render'
import type { Notification } from '../../api/types'

afterEach(() => vi.unstubAllGlobals())

const actor = (name: string) => ({ id: name.toUpperCase(), email: `${name.toLowerCase()}@example.com`, name })
const n = (id: string, kind: Notification['kind'], who: string, slug: string, over: Partial<Notification> = {}): Notification => ({
  id, kind, drop: { slug, name: null }, commentId: `C-${id}`, actor: actor(who), count: 1, excerpt: '', createdAt: new Date().toISOString(), read: false, threadIsMine: true, ...over,
})
const items: Notification[] = [
  n('N1', 'comment', 'Kari', 'sales-dashboard', { excerpt: 'Can March use the same blue as the other months?' }),
  n('N2', 'comment', 'Ola', 'sales-dashboard', { count: 2 }),
  n('N3', 'resolved', 'Mona', 'q3-report', { read: true }),
  n('N4', 'reply', 'Arman', 'lunch-votes', { read: true }),
  n('N5', 'reopened', 'Mona', 'q3-report', { read: true }),
  n('N6', 'mention', 'Kari', 'lunch-votes', { read: true }),
  n('N7', 'mention', 'Ola', 'lunch-votes', { read: true, count: 3 }),
]

function server(list: Notification[], unread: number) {
  const calls: { url: string; method: string; body?: unknown }[] = []
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = String(input).replace(/^https?:\/\/[^/]+/, '')
    calls.push({ url, method: init?.method ?? 'GET', body: init?.body ? JSON.parse(String(init.body)) : undefined })
    if (url.startsWith('/api/v1/me/notifications/read')) return new Response(null, { status: 204 })
    if (url.startsWith('/api/v1/me/notifications')) return new Response(JSON.stringify({ items: url.includes('limit=1') ? list.slice(0, 1) : list, unread }))
    return new Response('{}', { status: 404 })
  }))
  return calls
}

function Where() {
  const l = useLocation()
  return <p data-testid="where">{l.pathname + l.hash}</p>
}

function mount() {
  return renderApp(
    <Routes>
      <Route path="*" element={<><NotificationBell /><Where /></>} />
    </Routes>,
  )
}

test('the bell says how many are unread and shows the dot', async () => {
  server(items, 2)
  mount()
  expect(await screen.findByRole('button', { name: 'Notifications, 2 unread' })).toBeInTheDocument()
  expect(screen.getByTestId('unread-dot')).toBeInTheDocument()
})

test('nothing unread, no dot', async () => {
  server([], 0)
  mount()
  await vi.waitFor(() => expect(fetch).toHaveBeenCalled())
  expect(await screen.findByRole('button', { name: 'Notifications' })).toBeInTheDocument()
  expect(screen.queryByTestId('unread-dot')).not.toBeInTheDocument()
})

test('the list says what happened, in the design\'s words', async () => {
  server(items, 2)
  mount()
  await userEvent.click(await screen.findByRole('button', { name: 'Notifications, 2 unread' }))
  for (const sentence of [
    'Kari commented on sales-dashboard',
    'Ola left 2 comments on sales-dashboard',
    'Mona resolved your comment on q3-report',
    'Arman replied to your comment on lunch-votes',
    'Mona reopened your comment on q3-report',
    'Kari mentioned you on lunch-votes',
    'Ola mentioned you 3 times on lunch-votes',
  ]) {
    expect(await screen.findByRole('menuitem', { name: new RegExp(sentence) })).toHaveTextContent(sentence)
  }
  expect(screen.getByText(/Can March use the same blue/)).toBeInTheDocument()
})

test('clicking an item marks it read and opens the comment', async () => {
  const calls = server(items, 2)
  mount()
  await userEvent.click(await screen.findByRole('button', { name: 'Notifications, 2 unread' }))
  await userEvent.click(await screen.findByRole('menuitem', { name: /Kari commented on sales-dashboard/ }))
  await vi.waitFor(() => expect(calls).toContainEqual({ url: '/api/v1/me/notifications/read', method: 'POST', body: { ids: ['N1'] } }))
  expect(screen.getByTestId('where')).toHaveTextContent('/drops/sales-dashboard#comment-C-N1')
})

test('Mark all as read sends all', async () => {
  const calls = server(items, 2)
  mount()
  await userEvent.click(await screen.findByRole('button', { name: 'Notifications, 2 unread' }))
  await userEvent.click(await screen.findByRole('menuitem', { name: 'Mark all as read' }))
  await vi.waitFor(() => expect(calls).toContainEqual({ url: '/api/v1/me/notifications/read', method: 'POST', body: { all: true } }))
})

test('an empty list says so', async () => {
  server([], 0)
  mount()
  await userEvent.click(await screen.findByRole('button', { name: 'Notifications' }))
  expect(await screen.findByText('Nothing new. Comments on your drops and replies to yours show up here.')).toBeInTheDocument()
})

test('a grouped resolution says how many', async () => {
  server([n('N9', 'resolved', 'Mona', 'q3-report', { count: 3 })], 1)
  mount()
  await userEvent.click(await screen.findByRole('button', { name: 'Notifications, 1 unread' }))
  expect(await screen.findByRole('menuitem', { name: /Mona resolved 3 of your comments on q3-report/ })).toBeInTheDocument()
})

test('opening the bell with the keyboard lands on the newest line, not on Mark all read', async () => {
  server(items, 2)
  mount()
  const bell = await screen.findByRole('button', { name: 'Notifications, 2 unread' })
  bell.focus()
  await userEvent.keyboard('{Enter}')
  await screen.findByRole('menuitem', { name: /Kari commented on sales-dashboard/ })
  await userEvent.keyboard('{ArrowDown}')
  await vi.waitFor(() => expect(document.activeElement).toHaveAccessibleName(/Kari commented on sales-dashboard/))
})

test('unread lines say so in words, read lines do not', async () => {
  server(items, 2)
  mount()
  await userEvent.click(await screen.findByRole('button', { name: 'Notifications, 2 unread' }))
  expect(await screen.findByRole('menuitem', { name: /^Unread, Kari commented on sales-dashboard/ })).toBeInTheDocument()
  expect(screen.getByRole('menuitem', { name: /^Mona resolved your comment on q3-report/ })).toBeInTheDocument()
})

test("a reply in someone else's thread does not say your comment", async () => {
  server([n('N7', 'reply', 'Bob', 'sales', { threadIsMine: false }), n('N8', 'reply', 'Bob', 'sales', { threadIsMine: false, count: 2 })], 2)
  mount()
  await userEvent.click(await screen.findByRole('button', { name: 'Notifications, 2 unread' }))
  expect(await screen.findByRole('menuitem', { name: /Bob replied to a comment on sales/ })).toBeInTheDocument()
  expect(screen.getByRole('menuitem', { name: /Bob left 2 replies on sales/ })).toBeInTheDocument()
})

function Search() {
  const l = useLocation()
  return <p data-testid="search">{l.search}</p>
}

test('query lines: waiting for an admin, decided, and blocked, each opening where it is acted on', async () => {
  const user = userEvent.setup()
  const q = (id: string, kind: Notification['kind'], slug: string, over: Partial<Notification>) => n(id, kind, 'Ada', slug, { commentId: '', query: { name: 'daily_signups', source: 'sales' }, ...over })
  server(
    [
      q('Q1', 'query_held', 'sales-dashboard', { excerpt: 'sales' }),
      q('Q2', 'query_held', 'q3-report', { count: 3, excerpt: 'sales' }),
      q('Q3', 'query_decided', 'sales-dashboard', { excerpt: 'approved', read: true }),
      q('Q4', 'query_decided', 'sales-dashboard', { excerpt: 'denied: Costs are confidential.', read: true }),
      q('Q5', 'query_blocked', 'campaign-board', { query: { name: 'costs_raw', source: 'marketing' }, excerpt: 'marketing', read: true }),
    ],
    2,
  )
  renderApp(
    <Routes>
      <Route path="*" element={<><NotificationBell /><Where /><Search /></>} />
    </Routes>,
  )
  await user.click(await screen.findByRole('button', { name: 'Notifications, 2 unread' }))
  expect(await screen.findByRole('menuitem', { name: /A query on sales-dashboard is held for an admin/ })).toHaveTextContent('daily_signups · source sales')
  expect(screen.getByRole('menuitem', { name: /3 queries on q3-report are held for an admin/ })).toBeInTheDocument()
  expect(screen.getByRole('menuitem', { name: /Ada approved daily_signups on sales-dashboard/ })).toBeInTheDocument()
  expect(screen.getByRole('menuitem', { name: /Ada denied daily_signups on sales-dashboard/ })).toHaveTextContent('“Costs are confidential.”')
  const blocked = screen.getByRole('menuitem', { name: /A query on campaign-board was blocked: its source's access changed/ })
  expect(blocked).toHaveTextContent('costs_raw · source marketing')
  await user.click(blocked)
  expect(screen.getByTestId('where')).toHaveTextContent('/drops/campaign-board#query-costs_raw')

  await user.click(screen.getByRole('button', { name: /Notifications/ }))
  await user.click(await screen.findByRole('menuitem', { name: /A query on sales-dashboard is held for an admin/ }))
  expect(screen.getByTestId('where')).toHaveTextContent('/admin/connectors/queries')
  expect(screen.getByTestId('search')).toHaveTextContent('?drop=sales-dashboard&source=sales&state=pending')
})
