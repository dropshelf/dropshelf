import '../test/extend'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test, vi } from 'vitest'
import { Route, Routes } from 'react-router'
import AdminConnectors from './AdminConnectors'
import { approval, connectorServer, mcpSource, salesSource } from '../test/connectorServer'
import { renderApp } from '../test/render'

afterEach(() => vi.unstubAllGlobals())

function page(route = '/admin/connectors/queries') {
  return renderApp(
    <Routes>
      <Route path="admin/connectors/*" element={<AdminConnectors />} />
    </Routes>,
    { route },
  )
}

const blocked = approval({
  hash: 'H2',
  name: 'costs_raw',
  drop: { id: 'DROP2', slug: 'campaign-board' },
  state: 'blocked',
  reason: 'runs under crew:data-analytics, which no longer covers sales.revenue_by_region',
  priorState: 'approved',
  boundTo: [{ id: 'G2', kind: 'crew', value: 'data-analytics' }],
})
const approved = approval({ hash: 'H3', name: 'revenue', state: 'approved', decidedBy: 'admin@example.com', note: 'In the board pack every month.', stats7d: { runs: 0, cacheHits: 0, errors: 0, avgMs: 0, maxMs: 0, lastRunAt: null } })

test('the Queries tab lists what needs attention first, with what each runs under and its numbers', async () => {
  connectorServer({ queries: [approved, blocked, approval()] })
  page()
  const table = await screen.findByRole('table', { name: 'Queries' })
  const rows = within(table).getAllByRole('row').slice(1)
  expect(rows.map((r) => within(r).getAllByRole('button')[0].textContent)).toEqual(['daily_signups', 'costs_raw', 'revenue'])
  const waiting = rows[0]
  expect(within(waiting).getByText('Waiting')).toBeInTheDocument()
  expect(within(waiting).getByText('data-analytics')).toBeInTheDocument()
  expect(within(waiting).getByText('412')).toBeInTheDocument()
  // The drop is the query's second line, and the source says its kind in a word beside its icon.
  expect(within(waiting).getByText('sales-dashboard')).toBeInTheDocument()
  expect(within(waiting).getByText('sales')).toBeInTheDocument()
  expect(within(waiting).getByText('Database')).toBeInTheDocument()
  // Average, Slowest and Deployed by are in the query's window, so the table fits the page.
  expect(within(table).getAllByRole('columnheader').map((h) => h.textContent)).toEqual(['', 'Query', 'Source', 'State', 'Runs under', 'Runs, 7 d', 'Errors, 7 d', 'Last run', 'Actions'])
  expect(within(waiting).getByRole('button', { name: 'Approve daily_signups on sales-dashboard' })).toBeInTheDocument()
  expect(within(rows[1]).getByText(/which no longer covers sales\.revenue_by_region/)).toBeInTheDocument()
  expect(within(rows[1]).queryByRole('button', { name: /^Approve/ })).not.toBeInTheDocument()
  expect(within(rows[2]).getByRole('button', { name: 'Note on revenue on sales-dashboard' })).toBeInTheDocument()
  expect(screen.getByText('3 queries')).toBeInTheDocument()
})

test('the filters are in the address and reach the server, a source by its id', async () => {
  const s = connectorServer({ queries: [approval()] })
  page('/admin/connectors/queries?state=pending&source=sales&under=crew:data-analytics')
  await screen.findByRole('table', { name: 'Queries' })
  const list = s.calls.filter((c) => c.url.startsWith('/api/v1/admin/queries'))
  expect(list.at(-1)!.url).toBe('/api/v1/admin/queries?state=pending&source=SRC1&under=crew%3Adata-analytics')
  expect(within(screen.getByRole('group', { name: 'State' })).getByRole('button', { name: /^Waiting/ })).toHaveAttribute('aria-pressed', 'true')
  expect(screen.getByText('1 query matches')).toBeInTheDocument()
})

test('approving from the row tells the drop’s owner and editors', async () => {
  const user = userEvent.setup()
  const s = connectorServer()
  page()
  await user.click(await screen.findByRole('button', { name: 'Approve daily_signups on sales-dashboard' }))
  expect(await screen.findByText('Approved daily_signups on sales-dashboard. Its owner and editors are told.')).toBeInTheDocument()
  expect(s.calls.some((c) => c.method === 'POST' && c.url === '/api/v1/admin/queries/DROP1/SRC1/H1/approve')).toBe(true)
  await waitFor(() => expect(within(screen.getByRole('table', { name: 'Queries' })).getByText('Approved')).toBeInTheDocument())
})

test('the query window denies with a reason, inline', async () => {
  const user = userEvent.setup()
  const s = connectorServer()
  page()
  await user.click(await screen.findByRole('button', { name: 'daily_signups' }))
  const dialog = await screen.findByRole('dialog', { name: 'daily_signups' })
  expect(within(dialog).getByText(/Waiting since .*, since the grant it runs under, data-analytics on sales, holds it for an admin\./)).toBeInTheDocument()
  expect(within(dialog).getByRole('region', { name: 'SQL of daily_signups' })).toHaveTextContent('FROM marketing.signups')
  await user.click(within(dialog).getByRole('button', { name: 'Deny…' }))
  expect(within(dialog).getByLabelText(/^Reason/)).toHaveFocus()
  await user.type(within(dialog).getByLabelText(/^Reason/), 'Costs are confidential.')
  await user.click(within(dialog).getByRole('button', { name: 'Deny query' }))
  await waitFor(() => expect(s.calls.some((c) => c.url.endsWith('/deny'))).toBe(true))
  expect(s.calls.find((c) => c.url.endsWith('/deny'))!.body).toEqual({ reason: 'Costs are confidential.' })
  expect(await within(dialog).findByText(/Denied by admin@example\.com/)).toBeInTheDocument()
})

test('a blocked query offers its grant, and Deny only', async () => {
  const user = userEvent.setup()
  connectorServer({ queries: [blocked] })
  page()
  await user.click(await screen.findByRole('button', { name: 'costs_raw' }))
  const dialog = await screen.findByRole('dialog', { name: 'costs_raw' })
  expect(within(dialog).getByText(/It runs under crew:data-analytics, which no longer covers sales\.revenue_by_region\./)).toBeInTheDocument()
  expect(within(dialog).getByRole('link', { name: 'Edit the grant of data-analytics' })).toHaveAttribute('href', '/admin/connectors/sources/sales/grants?open=sales%2Fcrew%3Adata-analytics')
  expect(within(dialog).queryByRole('button', { name: 'Approve' })).not.toBeInTheDocument()
  expect(within(dialog).getByRole('button', { name: 'Deny…' })).toBeInTheDocument()
})

test('a query note saves on its own, and leaving with an unsaved one asks first', async () => {
  const user = userEvent.setup()
  const s = connectorServer()
  page()
  await user.click(await screen.findByRole('button', { name: 'daily_signups' }))
  const dialog = await screen.findByRole('dialog', { name: 'daily_signups' })
  const note = within(dialog).getByLabelText(/^Note/)
  await user.type(note, 'Ask Kari before denying it.')
  expect(within(dialog).getByText('Unsaved changes')).toBeInTheDocument()
  await user.keyboard('{Escape}')
  expect(within(dialog).getByText('Your note is not saved.')).toBeInTheDocument()
  await user.click(within(dialog).getByRole('button', { name: 'Save note' }))
  await waitFor(() => expect(s.calls.some((c) => c.method === 'PUT' && c.url === '/api/v1/admin/queries/DROP1/SRC1/H1/note')).toBe(true))
  expect(s.calls.find((c) => c.method === 'PUT')!.body).toEqual({ note: 'Ask Kari before denying it.' })
  await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
  expect(await screen.findByRole('button', { name: 'Note on daily_signups on sales-dashboard' })).toBeInTheDocument()
})

// Fable review of Tasks 14-15, finding 2: under the Waiting filter a decision keeps the window open,
// showing the new state, and the row keeps its place.
test('approving in the window under Waiting keeps it open on the decided query', async () => {
  const user = userEvent.setup()
  connectorServer({ queries: [approval(), approval({ hash: 'H9', name: 'spend' })] })
  page('/admin/connectors/queries?state=pending')
  await user.click(await screen.findByRole('button', { name: 'daily_signups' }))
  const dialog = await screen.findByRole('dialog', { name: 'daily_signups' })
  await user.click(within(dialog).getByRole('button', { name: 'Approve' }))
  expect(await within(dialog).findByText('Approved')).toBeInTheDocument()
  expect(screen.getByRole('dialog', { name: 'daily_signups' })).toBeInTheDocument()
  expect(within(dialog).getByRole('button', { name: 'Next query' })).toBeEnabled()
})

// Finding 4: Deny… on a row puts the focus in the reason, inside the window.
test('Deny… on a row opens the window with the focus in the reason', async () => {
  const user = userEvent.setup()
  connectorServer()
  page()
  await user.click(await screen.findByRole('button', { name: 'Deny daily_signups on sales-dashboard…' }))
  const dialog = await screen.findByRole('dialog', { name: 'daily_signups' })
  await waitFor(() => expect(within(dialog).getByLabelText(/^Reason/)).toHaveFocus())
})

test('closing the query window gives the focus back to its row', async () => {
  const user = userEvent.setup()
  connectorServer()
  page()
  await user.click(await screen.findByRole('button', { name: 'daily_signups' }))
  await screen.findByRole('dialog', { name: 'daily_signups' })
  await user.keyboard('{Escape}')
  await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
  await waitFor(() => expect(screen.getByRole('button', { name: 'daily_signups' })).toHaveFocus())
})

test('→ opens the next query, and a row tells what it runs under in words', async () => {
  const user = userEvent.setup()
  connectorServer({ queries: [approval(), approval({ hash: 'H9', name: 'spend' })] })
  page()
  expect((await screen.findAllByText('Runs under the crew data-analytics', { selector: '.sr-only' })).length).toBeGreaterThan(0)
  await user.click(screen.getByRole('button', { name: 'daily_signups' }))
  await screen.findByRole('dialog', { name: 'daily_signups' })
  await user.keyboard('{ArrowRight}')
  expect(await screen.findByRole('dialog', { name: 'spend' })).toBeInTheDocument()
})

test('selected queries are denied together with one reason, and Approve is offered only for waiting ones', async () => {
  const user = userEvent.setup()
  const s = connectorServer({ queries: [approved, blocked, approval()] })
  page()
  const table = await screen.findByRole('table', { name: 'Queries' })
  await user.click(within(table).getByRole('checkbox', { name: 'Select costs_raw on campaign-board' }))
  await user.click(within(table).getByRole('checkbox', { name: 'Select revenue on sales-dashboard' }))
  const bar = screen.getByRole('region', { name: 'Selection' })
  expect(within(bar).queryByRole('button', { name: 'Approve' })).not.toBeInTheDocument()
  await user.click(within(bar).getByRole('button', { name: 'Deny…' }))
  const dialog = await screen.findByRole('dialog', { name: 'Deny 2 queries' })
  await user.type(within(dialog).getByLabelText(/^Reason/), 'Not needed')
  await user.click(within(dialog).getByRole('button', { name: 'Deny 2 queries' }))
  await waitFor(() => expect(s.find('POST', '/api/v1/admin/queries/').map((c) => [c.url.split('/').at(-1), c.body])).toEqual([
    ['deny', { reason: 'Not needed' }],
    ['deny', { reason: 'Not needed' }],
  ]))
  expect(await screen.findByText(/Denied 2 queries\./)).toBeInTheDocument()
  await user.keyboard('{Escape}')
  expect(screen.queryByRole('region', { name: 'Selection' })).not.toBeInTheDocument()
})

test('a refused batch Approve stays in its notice and never opens the Deny question with it', async () => {
  const user = userEvent.setup()
  connectorServer({ queries: [approval(), approval({ hash: 'H4', name: 'weekly_orders' })] })
  const base = globalThis.fetch
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) =>
      String(input).endsWith('/approve') ? new Response(JSON.stringify({ title: 'Conflict', status: 409, detail: 'The query is blocked.' }), { status: 409 }) : base(input, init),
    ),
  )
  page()
  const table = await screen.findByRole('table', { name: 'Queries' })
  await user.click(within(table).getByRole('checkbox', { name: 'Select all shown' }))
  await user.click(within(screen.getByRole('region', { name: 'Selection' })).getByRole('button', { name: 'Approve' }))
  expect(await screen.findByRole('alert')).toHaveTextContent('Nothing was approved. It stopped at')
  await user.click(within(screen.getByRole('region', { name: 'Selection' })).getByRole('button', { name: 'Deny…' }))
  const dialog = await screen.findByRole('dialog', { name: 'Deny 2 queries' })
  expect(within(dialog).queryByRole('alert')).not.toBeInTheDocument()
})

test('a query that calls an MCP server shows its tool, and no statement', async () => {
  const user = userEvent.setup()
  connectorServer({ queries: [approval({ name: 'open_tickets', sql: '', tool: 'search_tickets', state: 'approved' } as never)] })
  page('/admin/connectors/queries')
  await user.click(await screen.findByRole('button', { name: 'open_tickets' }))
  const dialog = await screen.findByRole('dialog', { name: 'open_tickets' })
  expect(dialog).toHaveTextContent('Calls search_tickets on the MCP server')
  expect(within(dialog).queryByRole('region', { name: 'SQL of open_tickets' })).toBeNull()
})

test('a query that calls an MCP server says its kind, its tool and that it runs with each visitor\'s own access', async () => {
  const user = userEvent.setup()
  const tool = (over: object) => approval({ source: { id: 'MCP1', name: 'tickets' }, sql: '', tool: 'search_tickets', state: 'approved', boundTo: [], ...over })
  connectorServer({
    sources: [salesSource(), mcpSource(), mcpSource({ id: 'MCP2', name: 'status-feed' }, { auth: 'none' })],
    queries: [
      tool({ hash: 'T1', name: 'open_tickets' }),
      tool({ hash: 'T2', name: 'my_tickets' }),
      tool({ hash: 'T3', name: 'uptime', source: { id: 'MCP2', name: 'status-feed' }, tool: 'status' }),
    ],
  })
  page()
  const table = await screen.findByRole('table', { name: 'Queries' })
  const row = (name: string) => within(table).getByRole('button', { name }).closest('tr') as HTMLElement
  const kari = row('open_tickets')
  expect(within(kari).getByText('MCP server')).toBeInTheDocument()
  expect(within(kari).getByText('search_tickets')).toBeInTheDocument()
  expect(within(kari).getByText("Runs with each visitor's own access")).toBeInTheDocument()
  // Each visitor's own access, or nobody's where the server asks for no sign-in.
  expect(within(row('my_tickets')).getByText("Runs with each visitor's own access")).toBeInTheDocument()
  expect(within(row('uptime')).getByText("Runs with nobody's access")).toBeInTheDocument()
  expect(within(row('uptime')).getByText('No sign-in')).toBeInTheDocument()

  await user.click(within(table).getByRole('button', { name: 'open_tickets' }))
  expect(await screen.findByRole('dialog', { name: 'open_tickets' })).toHaveTextContent("Runs with: each visitor's own access")
})

test('Blocked carries its count beside Waiting, from what the sources report', async () => {
  connectorServer({ sources: [salesSource({ usage: { ...salesSource().usage!, blocked: 2 } })] })
  page()
  await screen.findByRole('table', { name: 'Queries' })
  const state = screen.getByRole('group', { name: 'State' })
  expect(within(state).getByRole('button', { name: /^Waiting/ })).toHaveTextContent('Waiting 1')
  expect(within(state).getByRole('button', { name: /^Blocked/ })).toHaveTextContent('Blocked 2')
})

test('a source\'s Queries tab is that source\'s queries, filtered in its own address', async () => {
  const user = userEvent.setup()
  const s = connectorServer({
    sources: [salesSource(), mcpSource()],
    queries: [approval(), approval({ hash: 'T1', name: 'open_tickets', source: { id: 'MCP1', name: 'tickets' }, sql: '', tool: 'search_tickets', state: 'approved', boundTo: [] })],
  })
  page('/admin/connectors/sources/tickets/queries?state=approved')
  const table = await screen.findByRole('table', { name: 'Queries' })
  expect(s.calls.filter((c) => c.url.startsWith('/api/v1/admin/queries')).at(-1)!.url).toBe('/api/v1/admin/queries?state=approved&source=MCP1')
  expect(within(table).getAllByRole('columnheader').map((h) => h.textContent)).not.toContain('Source')
  expect(within(table).queryByRole('button', { name: 'daily_signups' })).not.toBeInTheDocument()
  // An MCP server takes no grants, so there is nothing to run under to filter by.
  expect(screen.queryByRole('combobox', { name: 'Runs under' })).not.toBeInTheDocument()
  // The query opens over the source's page, and closing it returns there.
  await user.click(within(table).getByRole('button', { name: 'open_tickets' }))
  const dialog = await screen.findByRole('dialog', { name: 'open_tickets' })
  await user.click(within(dialog).getByRole('button', { name: 'Close' }))
  await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
  expect(within(screen.getByRole('tablist', { name: 'tickets' })).getByRole('tab', { name: 'Queries' })).toHaveAttribute('aria-selected', 'true')
})
