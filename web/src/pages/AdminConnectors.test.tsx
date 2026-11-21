import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test, vi } from 'vitest'
import { Route, Routes } from 'react-router'
import AdminConnectors from './AdminConnectors'
import { connectorServer, mcpSource, salesSource } from '../test/connectorServer'
import { me } from '../test/fixtures'
import { renderApp } from '../test/render'

afterEach(() => vi.unstubAllGlobals())

/** opened is a source's page once its tabs are up: opened by its address it says it is loading first. */
async function opened(name = 'sales') {
  return screen.findByRole('tablist', { name })
}

function page(route = '/admin/connectors') {
  return renderApp(
    <Routes>
      <Route path="admin/connectors/*" element={<AdminConnectors />} />
    </Routes>,
    { route },
  )
}

test('Sources lists the databases with their counts, each a link into the source', async () => {
  connectorServer({ sources: [salesSource({ usage: { ...salesSource().usage!, blocked: 2 } }), salesSource({ id: 'SRC2', name: 'marketing', grants: [], usage: { grants: 0, drops: 0, waiting: 0, errorsDay: 2, grantQueries: [] } })] })
  page()
  const table = await screen.findByRole('table', { name: 'Databases' })
  const sales = within(table).getByRole('link', { name: 'sales' }).closest('tr') as HTMLElement
  expect(within(sales).getByRole('link', { name: 'sales' })).toHaveAttribute('href', '/admin/connectors/sources/sales')
  expect(within(sales).getByText('db.internal:5432/sales')).toBeInTheDocument()
  expect(within(sales).getByRole('link', { name: '3 grants on sales' })).toHaveAttribute('href', '/admin/connectors/sources/sales/grants')
  expect(within(sales).getByRole('link', { name: '1 waiting on sales' })).toHaveAttribute('href', '/admin/connectors/sources/sales/queries?state=pending')
  expect(within(sales).getByRole('link', { name: '2 blocked on sales' })).toHaveAttribute('href', '/admin/connectors/sources/sales/queries?state=blocked')
  const mkt = within(table).getByRole('link', { name: 'marketing' }).closest('tr') as HTMLElement
  expect(within(mkt).getByText(/Admins only/)).toBeInTheDocument()
  expect(within(mkt).getByRole('link', { name: '2 errors today on marketing' })).toBeInTheDocument()
  expect(screen.getByRole('tab', { name: 'Queries, 1 waiting, 2 blocked' })).toBeInTheDocument()
  // The global Grants tab is gone; every database's grants are one link away.
  expect(screen.queryByRole('tab', { name: 'Grants' })).not.toBeInTheDocument()
  expect(screen.getByRole('link', { name: 'All grants' })).toHaveAttribute('href', '/admin/connectors/grants')
  // A kind with no sources is not drawn.
  expect(screen.queryByRole('table', { name: 'MCP servers' })).not.toBeInTheDocument()
})

test('MCP servers are their own group, with how members sign in and which tools drops may call', async () => {
  connectorServer({ sources: [salesSource(), mcpSource(), mcpSource({ id: 'MCP2', name: 'crm', connections: 0, usage: undefined }, { auth: 'none', allow: 'listed', tools: [] })] })
  page()
  const table = await screen.findByRole('table', { name: 'MCP servers' })
  expect(within(table).getAllByRole('columnheader').map((h) => h.textContent)).toEqual(['', 'Name', 'Members sign in', 'Connected', 'Tools', 'Drops', 'Blocked', 'Errors today'])
  const tickets = within(table).getByRole('link', { name: 'tickets' }).closest('tr') as HTMLElement
  expect(within(tickets).getByRole('link', { name: 'tickets' })).toHaveAttribute('href', '/admin/connectors/sources/tickets')
  expect(within(tickets).getByText('https://mcp.example.com/mcp')).toBeInTheDocument()
  expect(within(tickets).getByText('OAuth')).toBeInTheDocument()
  expect(within(tickets).getByText('Read-only tools')).toBeInTheDocument()
  expect(within(tickets).getByRole('link', { name: '1 blocked on tickets' })).toBeInTheDocument()
  const crm = within(table).getByRole('link', { name: 'crm' }).closest('tr') as HTMLElement
  expect(within(crm).getByText('No sign-in')).toBeInTheDocument()
  expect(within(crm).getByText('None chosen')).toBeInTheDocument()
  // An MCP server is never listed among the databases.
  expect(within(screen.getByRole('table', { name: 'Databases' })).queryByRole('link', { name: 'tickets' })).not.toBeInTheDocument()
})

test('a member who is not an admin gets Not found, and connectors off say so', async () => {
  connectorServer({ me: { ...me } })
  const { unmount } = page()
  expect(await screen.findByRole('heading', { level: 1, name: 'Page not found' })).toBeInTheDocument()
  unmount()
  vi.unstubAllGlobals()
  connectorServer({ enabled: false })
  page()
  expect(await screen.findByText('Connectors are off')).toBeInTheDocument()
  expect(screen.queryByRole('tab', { name: 'Sources' })).not.toBeInTheDocument()
})

test('Add source asks the kind, with one line each, and leads to that kind\'s form', async () => {
  const user = userEvent.setup()
  connectorServer()
  page()
  await user.click(await screen.findByRole('button', { name: 'Add source' }))
  const ask = await screen.findByRole('dialog', { name: 'Add source' })
  expect(within(ask).getByRole('link', { name: 'Database Postgres or Snowflake, with grants' })).toHaveAttribute('href', '/admin/connectors/new')
  expect(within(ask).getByRole('link', { name: 'MCP server Each member signs in to it' })).toHaveAttribute('href', '/admin/connectors/new-mcp')
  await user.click(within(ask).getByRole('link', { name: /^MCP server/ }))
  expect(await screen.findByRole('dialog', { name: 'Add MCP server' })).toBeInTheDocument()
})

test('Add database tests the typed fields, adds the source and lands on its Grants tab', async () => {
  const user = userEvent.setup()
  const s = connectorServer({ sources: [] })
  page()
  await user.click(await screen.findByRole('button', { name: 'Add source' }))
  await user.click(within(await screen.findByRole('dialog', { name: 'Add source' })).getByRole('link', { name: /^Database/ }))
  const dialog = await screen.findByRole('dialog', { name: 'Add database' })
  expect(within(dialog).getByLabelText('Name')).toHaveFocus()
  await user.type(within(dialog).getByLabelText('Name'), 'warehouse')
  await user.type(within(dialog).getByLabelText('Host'), 'db.internal')
  await user.type(within(dialog).getByLabelText('Database'), 'sales')
  await user.type(within(dialog).getByLabelText('User'), 'dropshelf_reader')
  await user.type(within(dialog).getByLabelText('Password'), 'hunter2')

  await user.click(within(dialog).getByRole('button', { name: 'Test connection' }))
  expect(await within(dialog).findByText(/Connected as dropshelf_reader\. This role can read 214 tables and views\./)).toBeInTheDocument()
  const tested = s.find('POST', '/api/v1/admin/connectors/test')[0]
  expect(tested.url).toBe('/api/v1/admin/connectors/test')
  expect(tested.body).toMatchObject({ driver: 'postgres', secret: 'hunter2', config: { host: 'db.internal', port: 5432, database: 'sales', user: 'dropshelf_reader' } })
  expect(within(dialog).queryByText(/consider narrowing it/)).not.toBeInTheDocument()

  await user.click(within(dialog).getByRole('button', { name: 'Add source' }))
  expect(await screen.findByText('warehouse was added.')).toBeInTheDocument()
  const created = s.calls.find((c) => c.method === 'POST' && c.url === '/api/v1/admin/connectors')!
  expect(created.body).toMatchObject({ name: 'warehouse', driver: 'postgres', secret: 'hunter2' })
  // The limits are the instance's own until an admin changes them on the Limits tab.
  expect(created.body).not.toHaveProperty('maxRows')
  // It is a page now, on the tab where the next step is.
  expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  expect(screen.getByRole('heading', { name: 'warehouse' })).toBeInTheDocument()
  expect(within(await opened('warehouse')).getByRole('tab', { name: 'Grants' })).toHaveAttribute('aria-selected', 'true')
  expect(screen.getByText('Admins only until you add a grant')).toBeInTheDocument()
  await waitFor(() => expect(screen.getByRole('button', { name: 'Add grant' })).toHaveFocus())
})

test('a new database names what is missing before adding', async () => {
  const user = userEvent.setup()
  const s = connectorServer({ sources: [] })
  page('/admin/connectors/new')
  const dialog = await screen.findByRole('dialog', { name: 'Add database' })
  await user.type(within(dialog).getByLabelText('Name'), 'warehouse')
  await user.click(within(dialog).getByRole('button', { name: 'Add source' }))
  expect(within(dialog).getByText('Add a host, a database, a user and a password first.')).toBeInTheDocument()
  expect(within(dialog).getByLabelText('Host')).toHaveFocus()
  expect(s.calls.filter((c) => c.method === 'POST' && c.url === '/api/v1/admin/connectors')).toHaveLength(0)
})

test('a database opens as a page with its own tabs, the first of them Grants', async () => {
  const user = userEvent.setup()
  connectorServer()
  page()
  await user.click(await screen.findByRole('link', { name: 'sales' }))
  const tabs = await opened()
  expect(within(tabs).getAllByRole('tab').map((t) => t.textContent)).toEqual(['Grants', 'Queries', 'Connection', 'Limits'])
  expect(within(tabs).getByRole('tab', { name: 'Grants' })).toHaveAttribute('aria-selected', 'true')
  expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  expect(screen.getByRole('heading', { name: 'sales' })).toBeInTheDocument()
  expect(screen.getByText('Database')).toBeInTheDocument()
  expect(screen.getByText('Postgres · db.internal:5432/sales')).toBeInTheDocument()
  expect(screen.getByRole('link', { name: 'Sources' })).toHaveAttribute('href', '/admin/connectors')
  // Its grants, and nobody else's: the source is the page, so the table has no Source column.
  const grants = await screen.findByRole('table', { name: 'Grants' })
  expect(within(grants).getAllByRole('columnheader').map((h) => h.textContent)).toEqual(['Who', 'What they may read', 'Rules', 'Queries'])
  await user.click(within(tabs).getByRole('tab', { name: 'Queries' }))
  expect(await screen.findByRole('table', { name: 'Queries' })).toBeInTheDocument()
  expect(screen.queryByRole('combobox', { name: 'Source' })).not.toBeInTheDocument()
})

test('a grant opens over its database, and closing it returns to the page', async () => {
  const user = userEvent.setup()
  connectorServer()
  page('/admin/connectors/sources/sales/grants')
  await user.click(await screen.findByRole('button', { name: 'kari@example.com on sales' }))
  const dialog = await screen.findByRole('dialog', { name: 'Edit grant' })
  await user.click(within(dialog).getByRole('button', { name: 'Close' }))
  await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
  expect(within(await opened()).getByRole('tab', { name: 'Grants' })).toHaveAttribute('aria-selected', 'true')
  // A new grant here is for this database: the source is said, not chosen.
  await user.click(screen.getByRole('button', { name: 'Add grant' }))
  const adding = await screen.findByRole('dialog', { name: 'Add grant' })
  expect(within(adding).queryByRole('combobox', { name: '1. Source' })).not.toBeInTheDocument()
  expect(within(adding).getByText('sales')).toBeInTheDocument()
})

test('All grants keeps every database\'s grants in one table, with a way back', async () => {
  connectorServer()
  page('/admin/connectors/grants')
  expect(await screen.findByRole('heading', { name: 'All grants' })).toBeInTheDocument()
  expect(within(await screen.findByRole('table', { name: 'Grants' })).getAllByRole('columnheader')[0]).toHaveTextContent('Source')
  expect(screen.getByRole('link', { name: 'Sources' })).toHaveAttribute('href', '/admin/connectors')
})

test('Connection and Limits save together, stay on the page and never send the grants or a secret', async () => {
  const user = userEvent.setup()
  const s = connectorServer()
  page('/admin/connectors/sources/sales/limits')
  const tabs = await opened()
  const save = screen.getByRole('button', { name: 'Save' })
  expect(save).toBeDisabled()
  const rows = screen.getByLabelText('Rows per answer')
  await user.clear(rows)
  await user.type(rows, '500')
  expect(screen.getByText('Unsaved changes to Limits.')).toBeInTheDocument()
  // What was typed on one tab is kept while the admin looks at another.
  await user.click(within(tabs).getByRole('tab', { name: 'Connection' }))
  expect(screen.getByText('Set')).toBeInTheDocument()
  const host = screen.getByLabelText('Host')
  await user.clear(host)
  await user.type(host, 'db2.internal')
  expect(screen.getByText('Unsaved changes to Connection and Limits.')).toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Save' }))
  expect(await screen.findByText('Saved.')).toBeInTheDocument()
  // It stays on the source's page, and what was saved is the new baseline.
  expect(within(tabs).getByRole('tab', { name: 'Connection' })).toHaveAttribute('aria-selected', 'true')
  expect(screen.getByLabelText('Host')).toHaveValue('db2.internal')
  expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled()
  expect(screen.queryByText(/Unsaved changes/)).not.toBeInTheDocument()
  const patch = s.find('PATCH', '/api/v1/admin/connectors/SRC1')[0]
  expect(patch.body).toMatchObject({ maxRows: 500, config: { host: 'db2.internal' } })
  expect(patch.body).not.toHaveProperty('grants')
  expect(patch.body).not.toHaveProperty('secret')
})

test('testing an added source sends its typed fields over the saved one', async () => {
  const user = userEvent.setup()
  const s = connectorServer({ test: { ok: false, error: 'password authentication failed for user "dropshelf_reader"' } })
  page('/admin/connectors/sources/sales/connection')
  await opened()
  const host = screen.getByLabelText('Host')
  await user.clear(host)
  await user.type(host, 'db2.internal')
  await user.click(screen.getByRole('button', { name: 'Test connection' }))
  expect(await screen.findByText(/Could not connect to sales\./)).toBeInTheDocument()
  expect(screen.getByText('password authentication failed for user "dropshelf_reader"')).toBeInTheDocument()
  const tested = s.find('POST', '/api/v1/admin/connectors/test')[0]
  expect(tested.url).toBe('/api/v1/admin/connectors/test?source=SRC1')
  expect(tested.body).toMatchObject({ config: { host: 'db2.internal' } })
  expect(tested.body).not.toHaveProperty('secret')
  expect(screen.getByRole('button', { name: 'Replace the password of sales' })).toBeInTheDocument()
})

test('leaving a source with changes asks first, and Discard puts the saved values back', async () => {
  const user = userEvent.setup()
  connectorServer()
  page('/admin/connectors/sources/sales/limits')
  await opened()
  const rows = screen.getByLabelText('Rows per answer')
  await user.clear(rows)
  await user.type(rows, '50')
  await user.click(screen.getByRole('link', { name: 'Sources' }))
  const ask = await screen.findByRole('dialog', { name: 'Leave without saving?' })
  expect(ask).toHaveTextContent('Changes to Limits are not saved.')
  await user.click(within(ask).getByRole('button', { name: 'Keep editing' }))
  await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
  expect(screen.getByLabelText('Rows per answer')).toHaveValue('50')
  await user.click(screen.getByRole('button', { name: 'Discard' }))
  expect(screen.getByLabelText('Rows per answer')).toHaveValue('10000')
  await user.click(screen.getByRole('link', { name: 'Sources' }))
  expect(await screen.findByRole('table', { name: 'Databases' })).toBeInTheDocument()

  await user.click(screen.getByRole('link', { name: 'sales' }))
  await opened()
  await user.click(screen.getByRole('tab', { name: 'Limits' }))
  await user.type(screen.getByLabelText('Rows per answer'), '0')
  await user.click(screen.getByRole('link', { name: 'Sources' }))
  await user.click(within(await screen.findByRole('dialog', { name: 'Leave without saving?' })).getByRole('button', { name: 'Leave without saving' }))
  expect(await screen.findByRole('table', { name: 'Databases' })).toBeInTheDocument()
})

test('deleting a source drops still read is refused, and names them', async () => {
  const user = userEvent.setup()
  connectorServer()
  page('/admin/connectors/sources/sales')
  await opened()
  await user.click(screen.getByRole('button', { name: 'Delete source…' }))
  const dialog = await screen.findByRole('dialog', { name: 'sales is still in use' })
  expect(await within(dialog).findByText('sales-dashboard')).toBeInTheDocument()
  expect(within(dialog).queryByRole('button', { name: 'Delete source' })).not.toBeInTheDocument()
})

test('deleting an unused source asks once, returns to Sources and says so, with the focus on the next source', async () => {
  const user = userEvent.setup()
  const unused = (id: string, name: string) => salesSource({ id, name, usage: { grants: 0, drops: 0, waiting: 0, errorsDay: 0, grantQueries: [] } })
  const s = connectorServer({ sources: [unused('S1', 'alpha'), unused('S2', 'beta'), unused('S3', 'gamma')] })
  page('/admin/connectors/sources/beta')
  await opened('beta')
  await user.click(screen.getByRole('button', { name: 'Delete source…' }))
  const dialog = await screen.findByRole('dialog', { name: 'Delete beta?' })
  await user.keyboard('{Escape}')
  await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
  expect(screen.getByRole('button', { name: 'Delete source…' })).toHaveFocus()
  expect(dialog).not.toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Delete source…' }))
  await user.click(within(await screen.findByRole('dialog', { name: 'Delete beta?' })).getByRole('button', { name: 'Delete source' }))
  expect(await screen.findByText('beta was deleted.')).toBeInTheDocument()
  expect(s.find('DELETE', '/api/v1/admin/connectors/S2')).toHaveLength(1)
  expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  // A full run on a busy machine can take longer than waitFor's default second to delete and route back.
  await waitFor(() => expect(screen.getByRole('link', { name: 'gamma' })).toHaveFocus(), { timeout: 5000 })
})

test('Check again on a source says what it did', async () => {
  const user = userEvent.setup()
  const s = connectorServer({ impact: { blocked: 1, restored: 0, unchecked: 0, drops: 1 } })
  page('/admin/connectors/sources/sales')
  await opened()
  await user.click(screen.getByRole('button', { name: 'Check the queries on sales again' }))
  expect(await screen.findByText('Checked again. 1 query was blocked.')).toBeInTheDocument()
  expect(s.find('POST', '/api/v1/admin/connectors/SRC1/recheck')).toHaveLength(1)
})

test('an untouched new database closes without asking', async () => {
  const user = userEvent.setup()
  connectorServer({ sources: [] })
  page('/admin/connectors/new')
  await screen.findByRole('dialog', { name: 'Add database' })
  await user.keyboard('{Escape}')
  await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
})

test('a source that is gone says so, with the way back', async () => {
  connectorServer()
  page('/admin/connectors/sources/nothing')
  expect(await screen.findByText('That source is no longer here.')).toBeInTheDocument()
  expect(screen.getByRole('link', { name: 'Sources' })).toHaveAttribute('href', '/admin/connectors')
})

test('an MCP server opens with Tools, Members, Queries and Connection, and no grants or limits', async () => {
  const user = userEvent.setup()
  connectorServer({ sources: [salesSource(), mcpSource()] })
  page('/admin/connectors/sources/tickets')
  const tabs = await opened('tickets')
  expect(within(tabs).getAllByRole('tab').map((t) => t.textContent)).toEqual(['Tools', 'Members', 'Queries', 'Connection'])
  expect(within(tabs).getByRole('tab', { name: 'Tools' })).toHaveAttribute('aria-selected', 'true')
  expect(screen.getByText('MCP server')).toBeInTheDocument()
  expect(screen.getByText('OAuth · https://mcp.example.com/mcp')).toBeInTheDocument()
  expect(screen.getByRole('radio', { name: 'Read-only tools' })).toBeChecked()

  await user.click(within(tabs).getByRole('tab', { name: 'Members' }))
  const table = await screen.findByRole('table', { name: 'Members' })
  const kari = within(table).getByText('Kari Nordmann').closest('tr') as HTMLElement
  expect(within(kari).getByText('kari@example.com')).toBeInTheDocument()
  expect(within(kari).getByText('Connected')).toBeInTheDocument()
  const ola = within(table).getByText('Ola Hansen').closest('tr') as HTMLElement
  expect(within(ola).getByText('Sign-in ran out')).toBeInTheDocument()
  expect(within(ola).getByText('The sign-in ran out.')).toBeInTheDocument()
})

test('a server that asks nobody to sign in has no Members tab', async () => {
  connectorServer({ sources: [mcpSource({}, { auth: 'none' })] })
  page('/admin/connectors/sources/tickets/members')
  const tabs = await opened('tickets')
  expect(within(tabs).getAllByRole('tab').map((t) => t.textContent)).toEqual(['Tools', 'Queries', 'Connection'])
  // An address of a tab it does not have opens its first.
  expect(within(tabs).getByRole('tab', { name: 'Tools' })).toHaveAttribute('aria-selected', 'true')
})

test('nobody connected yet is one title and one line', async () => {
  connectorServer({ sources: [mcpSource()], members: [] })
  page('/admin/connectors/sources/tickets/members')
  expect(await screen.findByText('Nobody has connected yet')).toBeInTheDocument()
})

test('an MCP server saves its tools and its connection together and stays on the page', async () => {
  const user = userEvent.setup()
  const s = connectorServer({ sources: [mcpSource()] })
  page('/admin/connectors/sources/tickets/tools')
  const tabs = await opened('tickets')
  await user.click(screen.getByRole('radio', { name: 'Chosen tools' }))
  const tools = await screen.findByRole('list', { name: 'Tools' })
  await user.click(within(tools.querySelector('li[data-tool="whoami"]') as HTMLElement).getByRole('checkbox'))
  await user.click(within(tabs).getByRole('tab', { name: 'Connection' }))
  expect(screen.getByLabelText('Address')).toHaveValue('https://mcp.example.com/mcp')
  await user.selectOptions(screen.getByLabelText('Which drops may use it'), 'restricted')
  await user.click(screen.getByRole('button', { name: 'Save' }))
  expect(await screen.findByText('Saved.')).toBeInTheDocument()
  expect(within(tabs).getByRole('tab', { name: 'Connection' })).toHaveAttribute('aria-selected', 'true')
  const patch = s.find('PATCH', '/api/v1/admin/connectors/MCP1')[0]
  expect(patch.body).toMatchObject({ driver: 'mcp', config: { allow: 'listed', tools: ['whoami'], drops: 'restricted', auth: 'oauth' } })
})

test('?tools=choose presets the tools an admin chooses, on the Tools tab, and leaves the address', async () => {
  connectorServer({ sources: [mcpSource()] })
  window.history.replaceState(null, '', '/admin/connectors/sources/tickets/tools?tools=choose')
  page('/admin/connectors/sources/tickets/tools?tools=choose')
  await opened('tickets')
  expect(screen.getByRole('radio', { name: 'Chosen tools' })).toBeChecked()
  expect(window.location.search).toBe('')
  window.history.replaceState(null, '', '/')
})

test('selected sources are checked again together, and a delete leaves out a source drops still read', async () => {
  const user = userEvent.setup()
  const s = connectorServer({ sources: [salesSource(), salesSource({ id: 'SRC2', name: 'marketing', grants: [], usage: { grants: 0, drops: 0, waiting: 0, errorsDay: 0, grantQueries: [] } })] })
  page()
  const table = await screen.findByRole('table', { name: 'Databases' })
  await user.click(within(table).getByRole('checkbox', { name: 'Select all databases' }))
  expect(screen.getByRole('status', { name: 'Selection count' })).toHaveTextContent('2 sources selected')
  const bar = screen.getByRole('region', { name: 'Selection' })
  await user.click(within(bar).getByRole('button', { name: 'Check again' }))
  await waitFor(() => expect(s.find('POST', '/api/v1/admin/connectors/').map((c) => c.url)).toEqual(['/api/v1/admin/connectors/SRC2/recheck', '/api/v1/admin/connectors/SRC1/recheck']))
  expect(await screen.findByText('Checked 2 sources again. No queries were blocked.')).toBeInTheDocument()

  await user.click(within(bar).getByRole('button', { name: 'Delete…' }))
  const dialog = await screen.findByRole('dialog', { name: 'Delete 1 source' })
  expect(within(dialog).getByText(/sales stays: kept versions of drops read it/)).toBeInTheDocument()
  await user.click(within(dialog).getByRole('button', { name: 'Delete 1 source' }))
  await waitFor(() => expect(s.find('DELETE', '/api/v1/admin/connectors/').map((c) => c.url)).toEqual(['/api/v1/admin/connectors/SRC2']))
  expect(await screen.findByText('marketing was deleted.')).toBeInTheDocument()
  // A delete clears the selection.
  expect(screen.queryByRole('region', { name: 'Selection' })).not.toBeInTheDocument()
})

/** refuseOnce makes the first request that matches answer a 503, and passes every other to the stub. */
function refuseOnce(method: string, path: string) {
  const base = globalThis.fetch
  let used = false
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input).replace(/^https?:\/\/[^/]+/, '')
      if (!used && (init?.method ?? 'GET') === method && url === path) {
        used = true
        return new Response(JSON.stringify({ title: 'Service unavailable', status: 503, detail: 'The store could not be reached.' }), { status: 503 })
      }
      return base(input, init)
    }),
  )
}

const unused = (id: string, name: string) => salesSource({ id, name, grants: [], usage: { grants: 0, drops: 0, waiting: 0, errorsDay: 0, grantQueries: [] } })

test('a batch delete that stops partway asks again about the sources left, and asking again finishes', async () => {
  const user = userEvent.setup()
  const s = connectorServer({ sources: [unused('SRC2', 'marketing'), unused('SRC3', 'ops')] })
  refuseOnce('DELETE', '/api/v1/admin/connectors/SRC3')
  page()
  const table = await screen.findByRole('table', { name: 'Databases' })
  await user.click(within(table).getByRole('checkbox', { name: 'Select all databases' }))
  await user.click(within(screen.getByRole('region', { name: 'Selection' })).getByRole('button', { name: 'Delete…' }))
  await user.click(within(await screen.findByRole('dialog', { name: 'Delete 2 sources' })).getByRole('button', { name: 'Delete 2 sources' }))
  const left = await screen.findByRole('dialog', { name: 'Delete 1 source' })
  expect(within(left).getByRole('alert')).toHaveTextContent('Deleted 1 of 2 sources. It stopped at ops: The store could not be reached.')
  expect(within(left).getByRole('list', { name: 'Sources to delete' })).toHaveTextContent(/^ops$/)
  await user.click(within(left).getByRole('button', { name: 'Delete 1 source' }))
  await waitFor(() => expect(s.find('DELETE', '/api/v1/admin/connectors/').map((c) => c.url)).toEqual(['/api/v1/admin/connectors/SRC2', '/api/v1/admin/connectors/SRC3']))
  expect(await screen.findByText('ops was deleted.')).toBeInTheDocument()
})

test('a batch Check again that stops partway still says what the sources before it did', async () => {
  const user = userEvent.setup()
  connectorServer({ sources: [salesSource(), unused('SRC2', 'marketing')], impact: { blocked: 1, restored: 0, unchecked: 0, drops: 1 } })
  refuseOnce('POST', '/api/v1/admin/connectors/SRC1/recheck')
  page()
  const table = await screen.findByRole('table', { name: 'Databases' })
  await user.click(within(table).getByRole('checkbox', { name: 'Select all databases' }))
  await user.click(within(screen.getByRole('region', { name: 'Selection' })).getByRole('button', { name: 'Check again' }))
  expect(await screen.findByRole('alert')).toHaveTextContent('Checked 1 of 2 sources again. It stopped at sales: The store could not be reached. 1 query was blocked.')
})
