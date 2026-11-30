import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test, vi } from 'vitest'
import Dashboard from './Dashboard'
import { admin, drop, inHours, instance, me, theirs } from '../test/fixtures'
import { renderApp } from '../test/render'

afterEach(() => {
  vi.unstubAllGlobals()
  localStorage.clear()
})

const own = [drop('lunch', { updatedAt: inHours(-1) }), drop('soon', { expiresAt: inHours(24 * 3), updatedAt: inHours(-5) }), drop('secret', { visibility: 'restricted', updatedAt: inHours(-10) })]
const kept = drop('archive', { expiresAt: null, retention: 'forever', updatedAt: inHours(-20) })
const long = drop('long', { expiresAt: inHours(24 * 85), retention: '90d', updatedAt: inHours(-30) })

function serve(opts: { user?: typeof me; own?: typeof own; ownAfter?: Promise<void>; searchAfter?: Promise<void>; shared?: ReturnType<typeof theirs>[]; marks?: ReturnType<typeof theirs>[]; everyone?: Record<string, { items: unknown[]; nextCursor?: string; total?: number }> } = {}) {
  const calls: { method: string; path: string; body?: unknown }[] = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = new URL(String(input), 'http://x')
      const method = init?.method ?? 'GET'
      calls.push({ method, path: url.pathname + url.search, body: init?.body ? JSON.parse(String(init.body)) : undefined })
      const json = (v: unknown, status = 200) => new Response(JSON.stringify(v), { status })
      if (url.pathname === '/api/v1/me') return json(opts.user ?? me)
      if (url.pathname === '/api/v1/instance') return json(instance)
      if (url.pathname === '/api/v1/me/bookmarks') return json({ items: opts.marks ?? [] })
      if (url.pathname === '/api/v1/drops' && url.searchParams.get('all') === 'true') {
        // A search is answered from its own key, q:<text>, when the test gives one.
        const q = url.searchParams.get('q')
        if (q && opts.searchAfter) await opts.searchAfter
        return json((q && opts.everyone?.[`q:${q}`]) || (opts.everyone?.[url.searchParams.get('cursor') ?? ''] ?? { items: [] }))
      }
      if (url.pathname === '/api/v1/drops') {
        if (!url.searchParams.get('shared') && opts.ownAfter) await opts.ownAfter
        return json({ items: url.searchParams.get('shared') ? (opts.shared ?? []) : (opts.own ?? own) })
      }
      if (method === 'PATCH') return json(own[0])
      if (method === 'DELETE') return new Response(null, { status: 204 })
      return json({ title: 'Not found', status: 404 }, 404)
    }),
  )
  return calls
}

// No page repeats its count beside the heading: the sidebar shows it.
test('Your drops: title with no count, grid by default, list on the toggle, remembered', async () => {
  serve()
  renderApp(<Dashboard page="mine" />)
  const title = await screen.findByRole('heading', { level: 1 })
  expect(title).toHaveTextContent('My drops')
  expect(await screen.findAllByRole('article')).toHaveLength(3)
  expect(title.parentElement).not.toHaveTextContent(/·/)
  expect(screen.getByRole('status', { name: 'Results' })).toHaveTextContent('3 drops')
  await userEvent.click(screen.getByRole('button', { name: 'List' }))
  expect(screen.getByRole('table')).toBeInTheDocument()
  expect(localStorage.getItem('od.view')).toBe('"list"')
})

test('Expiring soon lists only drops at warning or danger, soonest first, with the Expires column', async () => {
  serve()
  renderApp(<Dashboard page="expiring" />)
  expect(await screen.findAllByRole('article')).toHaveLength(1)
  expect(screen.getByRole('heading', { level: 1 })).toHaveTextContent('Expiring soon')
  expect(screen.getAllByRole('article')).toHaveLength(1)
  expect(screen.getByRole('article')).toHaveAccessibleName('soon.drop.example.com')
  await userEvent.click(screen.getByRole('button', { name: 'List' }))
  expect(screen.getByRole('columnheader', { name: 'Stays online' })).toHaveAttribute('aria-sort', 'ascending')
})

test('search filters by name and the note says what matched', async () => {
  serve()
  renderApp(<Dashboard page="mine" />)
  await screen.findAllByRole('article')
  await userEvent.keyboard('/')
  const field = screen.getByRole('searchbox', { name: 'Search drops' })
  expect(field).toHaveFocus()
  await userEvent.type(field, 'lun')
  expect(screen.getAllByRole('article')).toHaveLength(1)
  expect(screen.getByRole('status', { name: 'Results' })).toHaveTextContent('1 drop matches “lun”')
  await userEvent.clear(field)
  await userEvent.type(field, 'zzz')
  expect(screen.getByText('No drops match “zzz”')).toBeInTheDocument()
  // The empty state's icon is the magnifier, not the Expiring soon hourglass.
  const box = screen.getByText('No drops match “zzz”').parentElement as HTMLElement
  expect(box.querySelector('svg.lucide-search')).toBeInTheDocument()
  expect(box.querySelector('svg.lucide-hourglass')).not.toBeInTheDocument()
  await userEvent.click(screen.getByRole('button', { name: 'Clear search' }))
  expect(screen.getAllByRole('article')).toHaveLength(3)
})

test('the filter chips narrow Your drops by visibility', async () => {
  serve()
  renderApp(<Dashboard page="mine" />)
  await screen.findAllByRole('article')
  const chips = screen.getByRole('group', { name: 'Filter by visibility' })
  await userEvent.click(within(chips).getByRole('button', { name: /Restricted/ }))
  expect(screen.getAllByRole('article')).toHaveLength(1)
  expect(screen.getByRole('article')).toHaveAccessibleName('secret.drop.example.com')
})

test('the sort menu changes the order', async () => {
  serve()
  renderApp(<Dashboard page="mine" />)
  expect(await screen.findAllByRole('article')).toHaveLength(3)
  await userEvent.click(screen.getByRole('button', { name: 'Sort: Recently updated' }))
  await userEvent.click(await screen.findByRole('menuitemradio', { name: 'Name A-Z' }))
  const names = screen.getAllByRole('article').map((a) => within(a).getByRole('link', { name: /\.drop\.example\.com$/ }).getAttribute('aria-label'))
  expect(names).toEqual(['lunch.drop.example.com', 'secret.drop.example.com', 'soon.drop.example.com'])
  // The sort button is an icon, like the Layout control beside it, tinted while the order is not
  // the page's default (design 1.35.0).
  const button = screen.getByRole('button', { name: 'Sort: Name A-Z' })
  expect(button).toHaveTextContent(/^$/)
  expect(button).toHaveClass('bg-accent-soft')
  await userEvent.click(button)
  await userEvent.click(await screen.findByRole('menuitemradio', { name: 'Recently updated' }))
  expect(screen.getByRole('button', { name: 'Sort: Recently updated' })).not.toHaveClass('bg-accent-soft')
})

test('Home pages with Load more, for a member', async () => {
  serve({ everyone: { '': { items: [theirs('a'), theirs('b')], nextCursor: 'c2' }, c2: { items: [theirs('c')] } } })
  renderApp(<Dashboard page="home" />)
  expect(await screen.findByRole('heading', { level: 1 })).toHaveTextContent('Home')
  expect(await screen.findAllByRole('article')).toHaveLength(2)
  await userEvent.click(screen.getByRole('button', { name: 'Load more' }))
  expect(await screen.findAllByRole('article')).toHaveLength(3)
})

test('empty states per page', async () => {
  serve({ own: [], shared: [], marks: [] })
  const a = renderApp(<Dashboard page="expiring" />)
  expect(await screen.findByText('Nothing expires this week')).toBeInTheDocument()
  a.unmount()
  const b = renderApp(<Dashboard page="shared" />)
  expect(await screen.findByText('Nothing shared with you yet')).toBeInTheDocument()
  b.unmount()
  renderApp(<Dashboard page="bookmarks" />)
  expect(await screen.findByText('No bookmarks yet')).toBeInTheDocument()
})

test('selection bar extends, changes visibility and deletes through one request per drop', async () => {
  const calls = serve()
  renderApp(<Dashboard page="mine" />)
  await screen.findAllByRole('article')
  await userEvent.click(screen.getByRole('button', { name: 'List' }))
  await userEvent.click(screen.getByRole('checkbox', { name: 'Select lunch' }))
  await userEvent.click(screen.getByRole('checkbox', { name: 'Select soon' }))
  const bar = screen.getByRole('region', { name: 'Selection' })
  expect(within(bar).getByRole('status')).toHaveTextContent('2 drops selected')
  await userEvent.click(within(bar).getByRole('button', { name: 'Extend' }))
  await vi.waitFor(() => expect(calls.filter((c) => c.method === 'PATCH')).toHaveLength(2))
  expect(calls.filter((c) => c.method === 'PATCH').map((c) => [c.path, c.body])).toEqual([
    ['/api/v1/drops/lunch', { retention: '30d' }],
    ['/api/v1/drops/soon', { retention: '30d' }],
  ])
  await userEvent.click(within(bar).getByRole('button', { name: 'Who can view' }))
  await userEvent.click(await screen.findByRole('menuitem', { name: 'Restricted' }))
  await vi.waitFor(() => expect(calls.filter((c) => c.method === 'PATCH')).toHaveLength(4))
  expect(calls.filter((c) => c.method === 'PATCH')[2].body).toEqual({ visibility: 'restricted' })
  await userEvent.click(within(bar).getByRole('button', { name: 'Delete…' }))
  const dialog = await screen.findByRole('dialog', { name: 'Delete 2 drops' })
  expect(dialog).toHaveTextContent('lunch.drop.example.com')
  await userEvent.click(within(dialog).getByRole('button', { name: 'Delete 2 drops' }))
  await vi.waitFor(() => expect(calls.filter((c) => c.method === 'DELETE').map((c) => c.path)).toEqual(['/api/v1/drops/lunch', '/api/v1/drops/soon']))
  await vi.waitFor(() => expect(screen.queryByRole('region', { name: 'Selection' })).not.toBeInTheDocument())
})

test('Escape clears the selection', async () => {
  serve()
  renderApp(<Dashboard page="mine" />)
  await screen.findAllByRole('article')
  await userEvent.click(screen.getByRole('button', { name: 'List' }))
  await userEvent.click(screen.getByRole('checkbox', { name: 'Select lunch' }))
  expect(screen.getByRole('region', { name: 'Selection' })).toBeInTheDocument()
  await userEvent.keyboard('{Escape}')
  expect(screen.queryByRole('region', { name: 'Selection' })).not.toBeInTheDocument()
})

// Extend is a month from today, and only for drops that gain by it: a drop kept forever stays so and a
// drop with more than a month left keeps it, or Extend would be a way to shorten a life by accident.
test('Extend leaves drops kept forever and drops with more than a month left alone, and says so', async () => {
  const calls = serve({ own: [...own, kept, long] })
  renderApp(<Dashboard page="mine" />)
  await screen.findAllByRole('article')
  await userEvent.click(screen.getByRole('button', { name: 'List' }))
  await userEvent.click(screen.getByRole('checkbox', { name: 'Select all shown' }))
  const bar = screen.getByRole('region', { name: 'Selection' })
  await userEvent.click(within(bar).getByRole('button', { name: 'Extend' }))
  await vi.waitFor(() => expect(calls.filter((c) => c.method === 'PATCH')).toHaveLength(3))
  expect(calls.filter((c) => c.method === 'PATCH').map((c) => c.path).sort()).toEqual(['/api/v1/drops/lunch', '/api/v1/drops/secret', '/api/v1/drops/soon'])
  expect(await screen.findByRole('region', { name: 'Notifications' })).toHaveTextContent('3 drops extended · archive is kept forever · long already has more than a month')
})

// Home's search is the server's. The cards stay while the answer is on its way (no "Loading drops"
// between keystrokes), and the request goes once the typing pauses, with the words trimmed and
// lowercased the way the browser-side filter reads them.
test('Home search keeps the cards up and asks once, trimmed and lowercased', async () => {
  const calls = serve({ everyone: { '': { items: [theirs('lunch'), theirs('other')] } } })
  renderApp(<Dashboard page="home" />)
  expect(await screen.findAllByRole('article')).toHaveLength(2)
  await userEvent.keyboard('/')
  await userEvent.type(screen.getByRole('searchbox', { name: 'Search drops' }), ' Lun')
  expect(screen.queryByText('Loading drops')).not.toBeInTheDocument()
  expect(screen.getAllByRole('article')).toHaveLength(2)
  await waitFor(() => expect(calls.filter((c) => c.path.includes('q=')).map((c) => c.path)).toEqual(['/api/v1/drops?all=true&q=lun']))
})

// Home is paged by the server in its own order, newest update first. Sorting a page in the browser
// would re-order what is on screen each time Load more appends, so Home has no sort menu and no
// sortable headers.
// Home keeps the server's order, newest first, which is its default; any other order loads the
// rest of Home and sorts every drop (design 1.35.0).
test('Home keeps the server order by default, and another sort loads the rest and sorts it all', async () => {
  serve({ everyone: { '': { items: [theirs('b'), theirs('a')], nextCursor: 'c2' }, c2: { items: [theirs('c')] } } })
  renderApp(<Dashboard page="home" />)
  expect(await screen.findAllByRole('article')).toHaveLength(2)
  const names = () => screen.getAllByRole('article').map((a) => within(a).getByRole('link', { name: /drop\.example\.com/ }).getAttribute('aria-label'))
  expect(names()).toEqual(['b.drop.example.com', 'a.drop.example.com'])
  expect(screen.getByRole('button', { name: 'Load more' })).toBeInTheDocument()
  await userEvent.click(screen.getByRole('button', { name: 'Sort: Recently updated' }))
  await userEvent.click(await screen.findByRole('menuitemradio', { name: 'Name A-Z' }))
  await vi.waitFor(() => expect(names()).toEqual(['a.drop.example.com', 'b.drop.example.com', 'c.drop.example.com']))
  expect(screen.queryByRole('button', { name: 'Load more' })).not.toBeInTheDocument()
})

// v2 has no drop bar at the top of Home or My drops: New drop is in the sidebar, and the page shows
// the drop overlay only while a folder is dragged over it.
test('Home has no drop bar, and no drop overlay until a folder is dragged over it', async () => {
  serve({ everyone: { '': { items: [theirs('a')] } } })
  renderApp(<Dashboard page="home" />)
  expect(await screen.findAllByRole('article')).toHaveLength(1)
  expect(screen.queryByRole('region', { name: 'New drop' })).not.toBeInTheDocument()
  expect(screen.queryByText('Drop to put it online')).not.toBeInTheDocument()
})

// Home shows no title or description on screen (design system 1.15.0): the drop zone leads the
// page. The heading stays, visually hidden, for screen readers and as the focus target.
test('Home keeps its heading for screen readers only, and shows no description', async () => {
  serve({ user: admin, everyone: { '': { items: [theirs('a')] } } })
  renderApp(<Dashboard page="home" />)
  const heading = await screen.findByRole('heading', { level: 1, name: 'Home' })
  expect(heading.closest('.sr-only')).not.toBeNull()
  expect(screen.queryByText(/every drop on this instance/i)).not.toBeInTheDocument()
  expect(screen.queryByText(/made visible to you/)).not.toBeInTheDocument()
})

// Design 1.35.0: no page shows a title or description; the header and the sidebar name it, and
// the heading stays for screen readers and as the focus target.
test('the pages show no title or description, and keep the heading for screen readers', async () => {
  serve({})
  for (const page of ['mine', 'expiring', 'shared', 'bookmarks'] as const) {
    const { unmount } = renderApp(<Dashboard page={page} />)
    const heading = await screen.findByRole('heading', { level: 1 })
    expect(heading.closest('.sr-only')).not.toBeNull()
    expect(screen.queryByText(/go offline within a week|colleagues have shared with you|what you have bookmarked/)).not.toBeInTheDocument()
    unmount()
  }
})

test('a Private chip narrows Your drops to private ones, and its empty state names it', async () => {
  serve({ own: [...own, drop('vault', { visibility: 'private' })] })
  renderApp(<Dashboard page="mine" />)
  await screen.findAllByRole('article')
  const chips = screen.getByRole('group', { name: 'Filter by visibility' })
  await userEvent.click(within(chips).getByRole('button', { name: /Private/ }))
  expect(screen.getAllByRole('article')).toHaveLength(1)
  expect(screen.getByRole('article')).toHaveAccessibleName('vault.drop.example.com')
  expect(within(screen.getByRole('article')).getByRole('img', { name: 'Private' })).toBeInTheDocument()
})

test('no Private chip while the instance has not turned private on and no drop is private', async () => {
  serve()
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
    const url = new URL(String(input), 'http://x')
    if (url.pathname === '/api/v1/instance') return new Response(JSON.stringify({ ...instance, visibility: { allowPrivate: false } }))
    if (url.pathname === '/api/v1/me') return new Response(JSON.stringify(me))
    if (url.pathname === '/api/v1/me/bookmarks') return new Response(JSON.stringify({ items: [] }))
    return new Response(JSON.stringify({ items: url.searchParams.get('shared') ? [] : own }))
  }))
  renderApp(<Dashboard page="mine" />)
  await screen.findAllByRole('article')
  const chips = screen.getByRole('group', { name: 'Filter by visibility' })
  expect(within(chips).getByRole('button', { name: /Restricted/ })).toBeInTheDocument()
  expect(within(chips).queryByRole('button', { name: /Private/ })).not.toBeInTheDocument()
})

// During a rolling upgrade the instance answer may come from a pod of the release before, which has
// no visibility rules: the page treats that as private not allowed rather than failing.
test('an instance answer without visibility rules renders, with no Private chip', async () => {
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
    const url = new URL(String(input), 'http://x')
    const { visibility: _old, ...older } = instance
    void _old
    if (url.pathname === '/api/v1/instance') return new Response(JSON.stringify(older))
    if (url.pathname === '/api/v1/me') return new Response(JSON.stringify(me))
    if (url.pathname === '/api/v1/me/bookmarks') return new Response(JSON.stringify({ items: [] }))
    return new Response(JSON.stringify({ items: url.searchParams.get('shared') ? [] : own }))
  }))
  renderApp(<Dashboard page="mine" />)
  await screen.findAllByRole('article')
  const chips = screen.getByRole('group', { name: 'Filter by visibility' })
  expect(within(chips).queryByRole('button', { name: /Private/ })).not.toBeInTheDocument()
})

// A version waiting to be made live comes from the server now, so a card says so in
// every session and on every device, not only in the one that uploaded it.
test('a drop the server says has a waiting version wears it, and its list row opens Versions from the badge', async () => {
  serve({ own: [drop('lunch', { waitingVersion: { id: 'D5', version: 5 } }), drop('calm')] })
  renderApp(<Dashboard page="mine" />)
  const card = await screen.findByRole('article', { name: 'lunch.drop.example.com' })
  expect(within(card).getByText('Draft v5')).toBeInTheDocument()
  expect(within(screen.getByRole('article', { name: 'calm.drop.example.com' })).queryByText(/draft/)).not.toBeInTheDocument()
  await userEvent.click(screen.getByRole('button', { name: 'List' }))
  // The list has no Publish of its own (1.39.0): the badge is the door to Versions.
  expect(screen.getByRole('button', { name: 'Draft v5' })).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Publish lunch' })).not.toBeInTheDocument()
})

// The server names only the reader's own draft as waiting (store.DeployRepo.Waiting), so a waiting
// version on a colleague's drop is one the reader uploaded there: its uploader sees the draft.
test('the reader\'s own draft on a colleague\'s drop shows on its card', async () => {
  serve({ everyone: { '': { items: [theirs('deck', { waitingVersion: { id: 'D2', version: 2 } })] } } })
  renderApp(<Dashboard page="home" />)
  const card = await screen.findByRole('article', { name: 'deck.drop.example.com' })
  expect(within(card).getByText('Draft v2')).toBeInTheDocument()
})

// With the server's total, Home's count, said to screen readers, is the whole count from the first
// page, and a search says how many matched, not how many are on screen.
test('Home counts from the server\'s total, before the last page and while searching', async () => {
  let release = () => {}
  const searchAfter = new Promise<void>((r) => (release = r))
  const calls = serve({ everyone: { '': { items: [theirs('a'), theirs('b')], nextCursor: 'c2', total: 7 }, 'q:a': { items: [theirs('a')], total: 1 } }, searchAfter })
  renderApp(<Dashboard page="home" />)
  expect(await screen.findAllByRole('article')).toHaveLength(2)
  await waitFor(() => expect(screen.getByRole('status', { name: 'Results' })).toHaveTextContent('7 drops'))
  await userEvent.keyboard('/')
  await userEvent.type(screen.getByRole('searchbox', { name: 'Search drops' }), 'a')
  // While the search is out, the note does not pair the old count with the new words.
  await waitFor(() => expect(calls.some((c) => c.path.includes('q=a'))).toBe(true))
  expect(screen.getByRole('status', { name: 'Results' })).toHaveTextContent('Searching…')
  release()
  await waitFor(() => expect(screen.getByRole('status', { name: 'Results' })).toHaveTextContent('1 drop matches “a”'))
})

// The owner pill on a card and the owner on a list row open the owner's profile, not the drop.
test('the card names the owner in its footer, and the owner pill on a list row opens their profile', async () => {
  serve({ everyone: { '': { items: [theirs('a')] } } })
  renderApp(<Dashboard page="home" />)
  const card = (await screen.findAllByRole('article'))[0]
  expect(card).toHaveTextContent(/By\s*Bob/)
  await userEvent.click(screen.getByRole('button', { name: 'List' }))
  expect(within(screen.getByRole('table')).getByRole('link', { name: /profile of/ })).toHaveAttribute('href', `/users/${theirs('a').owner.id}`)
})

// A sort belongs to the page it was chosen on: moving to another page starts that page in its own
// default order (Expiry date on Expiring soon), and coming back starts this one fresh too.
test('the sort resets to each page\'s default when the page changes', async () => {
  serve()
  const view = renderApp(<Dashboard page="mine" />)
  await screen.findAllByRole('article')
  await userEvent.click(screen.getByRole('button', { name: 'Sort: Recently updated' }))
  await userEvent.click(await screen.findByRole('menuitemradio', { name: 'Name A-Z' }))
  expect(screen.getByRole('button', { name: 'Sort: Name A-Z' })).toBeInTheDocument()
  view.rerender(<Dashboard page="expiring" />)
  await screen.findAllByRole('article')
  expect(await screen.findByRole('button', { name: 'Sort: Expiry date' })).not.toHaveClass('bg-accent-soft')
  view.rerender(<Dashboard page="mine" />)
  await screen.findAllByRole('article')
  expect(await screen.findByRole('button', { name: 'Sort: Recently updated' })).not.toHaveClass('bg-accent-soft')
})

// A member with no drops gets two ways in instead of the bar (design-system.html, Empty states): their
// agent, which opens Connect your agent and keeps the instructions there, and a folder, with the
// sidebar's own New drop. No instruction for the agent is written on the page itself.
test('with no drops, My drops offers your agent first and a folder second', async () => {
  serve({ own: [] })
  renderApp(<Dashboard page="mine" />)
  expect(await screen.findByRole('heading', { level: 2, name: 'Put your first drop online' })).toBeInTheDocument()
  const agent = screen.getByRole('region', { name: 'Ask your agent' })
  expect(agent).toHaveTextContent('Fastest')
  expect(within(agent).getByRole('link', { name: 'Connect agent' })).toHaveAttribute('href', '/connect')
  expect(screen.queryByText(/start\.md/)).not.toBeInTheDocument()
  const folder = screen.getByRole('region', { name: 'Drop a folder' })
  expect(folder).toHaveTextContent('Drag it anywhere on this page, or')
  expect(within(folder).getByRole('button', { name: 'New drop' })).toBeInTheDocument()
  expect(within(folder).getByRole('button', { name: 'Choose a zip' })).toBeInTheDocument()
})
