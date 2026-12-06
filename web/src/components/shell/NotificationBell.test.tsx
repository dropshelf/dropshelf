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

function server(list: Notification[], unread: number, unreadChangeRequests = 0) {
  const calls: { url: string; method: string; body?: unknown }[] = []
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = String(input).replace(/^https?:\/\/[^/]+/, '')
    calls.push({ url, method: init?.method ?? 'GET', body: init?.body ? JSON.parse(String(init.body)) : undefined })
    if (url.startsWith('/api/v1/me/notifications/read')) return new Response(null, { status: 204 })
    if (url.startsWith('/api/v1/me/notifications')) return new Response(JSON.stringify({ items: url.includes('limit=1') ? list.slice(0, 1) : list, unread, unreadChangeRequests }))
    return new Response('{}', { status: 404 })
  }))
  return calls
}

function Where() {
  const l = useLocation()
  const state = l.state as { addPerson?: { email: string } } | null
  return (
    <>
      <p data-testid="where">{l.pathname + l.hash}</p>
      <p data-testid="handed">{state?.addPerson?.email ?? ''}</p>
    </>
  )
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
  expect(screen.getByTestId('unread-dot')).toHaveAttribute('data-tone', 'unread')
  expect(screen.getByTestId('unread-dot')).toHaveClass('bg-accent')
})

// The bell's dot is all the lines' dots at once: amber while a change request is among the unread,
// and that line's own dot is amber, while the other unread lines keep the teal one.
test('a change request turns its line\'s dot and the bell\'s dot amber', async () => {
  server([n('R1', 'change_request', 'Kari', 'design-review', { excerpt: 'The heading wraps at tablet width.' }), ...items], 3, 1)
  mount()
  const bell = await screen.findByRole('button', { name: 'Notifications, 3 unread, 1 change request' })
  expect(screen.getByTestId('unread-dot')).toHaveAttribute('data-tone', 'request')
  expect(screen.getByTestId('unread-dot')).toHaveClass('bg-warning')
  await userEvent.click(bell)
  const line = await screen.findByRole('menuitem', { name: /Kari asked for a change on design-review/ })
  expect(line.querySelector('[data-testid="unread-line"]')).toHaveClass('bg-warning')
  const plain = screen.getByRole('menuitem', { name: /Kari commented on sales-dashboard/ })
  expect(plain.querySelector('[data-testid="unread-line"]')).toHaveClass('bg-accent')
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
  await userEvent.click(await screen.findByRole('menuitemradio', { name: 'All' }))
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

test('with the keyboard, the header comes first, then the newest line', async () => {
  server(items, 2)
  mount()
  const bell = await screen.findByRole('button', { name: 'Notifications, 2 unread' })
  bell.focus()
  await userEvent.keyboard('{Enter}')
  await screen.findByRole('menuitem', { name: /Kari commented on sales-dashboard/ })
  // Unread, All, Mark all as read, then the lines, top to bottom as they are drawn.
  await userEvent.keyboard('{ArrowDown}{ArrowDown}{ArrowDown}')
  await vi.waitFor(() => expect(document.activeElement).toHaveAccessibleName(/Kari commented on sales-dashboard/))
})

test('unread lines say so in words, read lines do not', async () => {
  server(items, 2)
  mount()
  await userEvent.click(await screen.findByRole('button', { name: 'Notifications, 2 unread' }))
  await userEvent.click(await screen.findByRole('menuitemradio', { name: 'All' }))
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
  await user.click(await screen.findByRole('menuitemradio', { name: 'All' }))
  expect(await screen.findByRole('menuitem', { name: /A query on sales-dashboard is held for an admin/ })).toHaveTextContent('daily_signups · source sales')
  expect(screen.getByRole('menuitem', { name: /3 queries on q3-report are held for an admin/ })).toBeInTheDocument()
  expect(screen.getByRole('menuitem', { name: /Ada approved daily_signups on sales-dashboard/ })).toBeInTheDocument()
  expect(screen.getByRole('menuitem', { name: /Ada denied daily_signups on sales-dashboard/ })).toHaveTextContent('Costs are confidential.')
  const blocked = screen.getByRole('menuitem', { name: /A query on campaign-board was blocked: its source's access changed/ })
  expect(blocked).toHaveTextContent('costs_raw · source marketing')
  await user.click(blocked)
  expect(screen.getByTestId('where')).toHaveTextContent('/drops/campaign-board#query-costs_raw')

  await user.click(screen.getByRole('button', { name: /Notifications/ }))
  await user.click(await screen.findByRole('menuitem', { name: /A query on sales-dashboard is held for an admin/ }))
  expect(screen.getByTestId('where')).toHaveTextContent('/admin/connectors/queries')
  expect(screen.getByTestId('search')).toHaveTextContent('?drop=sales-dashboard&source=sales&state=pending')
})

// Design 1.34.0: a filter in the header, Unread or All, opening on Unread while anything is unread.
test('the panel opens on Unread while anything is unread, with the count, and All splits New and Earlier', async () => {
  server(items, 2)
  mount()
  await userEvent.click(await screen.findByRole('button', { name: 'Notifications, 2 unread' }))
  const unreadTab = await screen.findByRole('menuitemradio', { name: 'Unread 2' })
  expect(unreadTab).toHaveAttribute('aria-checked', 'true')
  expect(await screen.findByRole('menuitem', { name: /Kari commented on sales-dashboard/ })).toBeInTheDocument()
  expect(screen.queryByRole('menuitem', { name: /Mona resolved your comment/ })).not.toBeInTheDocument()
  await userEvent.click(screen.getByRole('menuitemradio', { name: 'All' }))
  expect(screen.getByRole('group', { name: 'New' })).toBeInTheDocument()
  expect(screen.getByRole('group', { name: 'Earlier' })).toBeInTheDocument()
  expect(screen.getByRole('menuitem', { name: /Mona resolved your comment/ })).toBeInTheDocument()
})

test('with nothing unread the panel opens on All, Mark all as read waits, and Unread says Nothing unread', async () => {
  server(items.map((x) => ({ ...x, read: true })), 0)
  mount()
  await userEvent.click(await screen.findByRole('button', { name: 'Notifications' }))
  expect(await screen.findByRole('menuitemradio', { name: 'All' })).toHaveAttribute('aria-checked', 'true')
  expect(screen.getByRole('menuitem', { name: 'Mark all as read' })).toHaveAttribute('aria-disabled', 'true')
  await userEvent.click(screen.getByRole('menuitemradio', { name: 'Unread' }))
  expect(await screen.findByText('Nothing unread')).toBeInTheDocument()
})

// The kind badge belongs to the picture, so it stays on its lower right corner however tall the line grows.
test('the kind badge sits on the picture, green for a resolution and grey for a comment', async () => {
  server(items, 2)
  mount()
  await userEvent.click(await screen.findByRole('button', { name: 'Notifications, 2 unread' }))
  await userEvent.click(await screen.findByRole('menuitemradio', { name: 'All' }))
  const badge = (name: RegExp) => screen.getByRole('menuitem', { name }).querySelector('.size-8 > .absolute')
  await screen.findByRole('menuitem', { name: /Mona resolved your comment/ })
  expect(badge(/Mona resolved your comment/)).toHaveClass('text-success', '-right-1', '-bottom-1')
  expect(badge(/Kari commented on sales-dashboard/)).toHaveClass('text-text-muted')
})

// An ask is the owner's to answer where they add people: the drop's people door, with the person
// handed over in the navigation's state and never in the address. It is not a change request, so
// the bell's dot stays teal.
test('an ask for access says who asked and opens the people door', async () => {
  const calls = server([n('A1', 'access_request', 'Kari', 'design-review', { commentId: '', threadIsMine: false, drop: { slug: 'design-review', name: 'Design review' } })], 1)
  mount()
  const bell = await screen.findByRole('button', { name: 'Notifications, 1 unread' })
  expect(screen.getByTestId('unread-dot')).toHaveAttribute('data-tone', 'unread')
  await userEvent.click(bell)
  const line = await screen.findByRole('menuitem', { name: /Kari asked for access to Design review/ })
  expect(line.querySelector('.size-8 > .absolute')).toHaveClass('text-warning')
  expect(line.querySelector('.size-8 > .absolute svg')).toHaveClass('lucide-user-plus')
  await userEvent.click(line)
  await vi.waitFor(() => expect(calls).toContainEqual({ url: '/api/v1/me/notifications/read', method: 'POST', body: { ids: ['A1'] } }))
  expect(screen.getByTestId('where')).toHaveTextContent('/drops/design-review#access')
  expect(screen.getByTestId('handed')).toHaveTextContent('kari@example.com')
})

test('a shared line says who shared it and opens the drop', async () => {
  server([n('S1', 'access_added', 'Ola', 'design-review', { commentId: '', threadIsMine: false, drop: { slug: 'design-review', name: 'Design review' } })], 1)
  mount()
  await userEvent.click(await screen.findByRole('button', { name: 'Notifications, 1 unread' }))
  const line = await screen.findByRole('menuitem', { name: /Ola shared Design review with you/ })
  // Green, as being given access is in design-system.html's bell.
  expect(line.querySelector('.size-8 > .absolute')).toHaveClass('text-success')
  expect(line.querySelector('.size-8 > .absolute svg')).toHaveClass('lucide-user-check')
  await userEvent.click(line)
  expect(screen.getByTestId('where').textContent).toBe('/drops/design-review')
  expect(screen.getByTestId('handed').textContent).toBe('')
})
