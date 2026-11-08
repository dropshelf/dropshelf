import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test, vi } from 'vitest'
import { Route, Routes } from 'react-router'
import AdminConnectors from './AdminConnectors'
import { connectorServer, salesSource } from '../test/connectorServer'
import { me } from '../test/fixtures'
import { renderApp } from '../test/render'

afterEach(() => vi.unstubAllGlobals())

/** opened is the source overlay once its form is up: opened by its address it says it is loading first. */
async function opened(name = 'sales') {
  await screen.findByRole('button', { name: 'Test connection' })
  return screen.getByRole('dialog', { name })
}

function page(route = '/admin/connectors') {
  return renderApp(
    <Routes>
      <Route path="admin/connectors/*" element={<AdminConnectors />} />
    </Routes>,
    { route },
  )
}

test('the Sources tab lists each source with its counts', async () => {
  connectorServer({ sources: [salesSource(), salesSource({ id: 'SRC2', name: 'marketing', grants: [], usage: { grants: 0, drops: 0, waiting: 0, errorsDay: 2, grantQueries: [] } })] })
  page()
  const table = await screen.findByRole('table', { name: 'Sources' })
  const sales = within(table).getByRole('link', { name: 'sales' }).closest('tr') as HTMLElement
  expect(within(sales).getByRole('link', { name: 'sales' })).toHaveAttribute('href', '/admin/connectors/sources/sales')
  expect(within(sales).getByText('db.internal:5432/sales')).toBeInTheDocument()
  expect(within(sales).getByRole('link', { name: '3 grants on sales' })).toHaveAttribute('href', '/admin/connectors/grants?source=sales')
  expect(within(sales).getByRole('link', { name: '1 waiting on sales' })).toBeInTheDocument()
  const mkt = within(table).getByRole('link', { name: 'marketing' }).closest('tr') as HTMLElement
  expect(within(mkt).getByText(/Admins only/)).toBeInTheDocument()
  expect(within(mkt).getByRole('link', { name: '2 errors today on marketing' })).toBeInTheDocument()
  expect(screen.getByRole('tab', { name: /Queries, 1 waiting/ })).toBeInTheDocument()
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

test('Add source tests the typed fields, adds the source and leads to Add grant', async () => {
  const user = userEvent.setup()
  const s = connectorServer({ sources: [] })
  page()
  await user.click(await screen.findByRole('button', { name: 'Add source' }))
  const dialog = await screen.findByRole('dialog', { name: 'Add source' })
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
  const added = screen.getByRole('dialog', { name: 'warehouse' })
  const created = s.calls.find((c) => c.method === 'POST' && c.url === '/api/v1/admin/connectors')!
  expect(created.body).toMatchObject({ name: 'warehouse', driver: 'postgres', secret: 'hunter2' })
  expect(within(added).getByRole('heading', { name: 'warehouse' })).toBeInTheDocument()
  expect(within(added).getByText('Admins only until you add a grant')).toBeInTheDocument()
  await waitFor(() => expect(within(added).getByRole('button', { name: 'Add grant' })).toHaveFocus())
  expect(within(added).getByText('Set')).toBeInTheDocument()
  expect(within(added).queryByDisplayValue('hunter2')).not.toBeInTheDocument()
})

test('a new source names what is missing before adding', async () => {
  const user = userEvent.setup()
  const s = connectorServer({ sources: [] })
  page('/admin/connectors/new')
  const dialog = await screen.findByRole('dialog', { name: 'Add source' })
  await user.type(within(dialog).getByLabelText('Name'), 'warehouse')
  await user.click(within(dialog).getByRole('button', { name: 'Add source' }))
  expect(within(dialog).getByText('Add a host, a database, a user and a password first.')).toBeInTheDocument()
  expect(within(dialog).getByLabelText('Host')).toHaveFocus()
  expect(s.calls.filter((c) => c.method === 'POST' && c.url === '/api/v1/admin/connectors')).toHaveLength(0)
})

test('editing a source saves Connection and Limits together and never the grants or a secret', async () => {
  const user = userEvent.setup()
  const s = connectorServer()
  page()
  await user.click(await screen.findByRole('link', { name: 'sales' }))
  const dialog = await opened()
  expect(within(dialog).getByRole('button', { name: 'Close' })).toHaveFocus()
  expect(within(dialog).getByText('Postgres · db.internal:5432/sales')).toBeInTheDocument()
  expect(within(dialog).getByText('Set')).toBeInTheDocument()
  expect(within(dialog).getByText(/3 grants: Everyone, data-analytics and kari@example\.com\./)).toBeInTheDocument()
  const save = within(dialog).getByRole('button', { name: 'Save' })
  expect(save).toBeDisabled()
  const rows = within(dialog).getByLabelText('Rows per answer')
  await user.clear(rows)
  await user.type(rows, '500')
  expect(within(dialog).getByText('Unsaved changes to Limits.')).toBeInTheDocument()
  await user.click(save)
  expect(await within(dialog).findByText('Saved')).toBeInTheDocument()
  const patch = s.find('PATCH', '/api/v1/admin/connectors/SRC1')[0]
  expect(patch.body).toMatchObject({ maxRows: 500 })
  expect(patch.body).not.toHaveProperty('grants')
  expect(patch.body).not.toHaveProperty('secret')
})

test('testing an added source sends its typed fields over the saved one', async () => {
  const user = userEvent.setup()
  const s = connectorServer({ test: { ok: false, error: 'password authentication failed for user "dropshelf_reader"' } })
  page('/admin/connectors/sources/sales')
  const dialog = await opened()
  const host = within(dialog).getByLabelText('Host')
  await user.clear(host)
  await user.type(host, 'db2.internal')
  await user.click(within(dialog).getByRole('button', { name: 'Test connection' }))
  expect(await within(dialog).findByText(/Could not connect to sales\./)).toBeInTheDocument()
  expect(within(dialog).getByText('password authentication failed for user "dropshelf_reader"')).toBeInTheDocument()
  const tested = s.find('POST', '/api/v1/admin/connectors/test')[0]
  expect(tested.url).toBe('/api/v1/admin/connectors/test?source=SRC1')
  expect(tested.body).toMatchObject({ config: { host: 'db2.internal' } })
  expect(tested.body).not.toHaveProperty('secret')
})

test('closing with changes asks inside the window first', async () => {
  const user = userEvent.setup()
  connectorServer()
  page('/admin/connectors/sources/sales')
  const dialog = await opened()
  const rows = within(dialog).getByLabelText('Rows per answer')
  await user.clear(rows)
  await user.type(rows, '50')
  await user.keyboard('{Escape}')
  expect(within(dialog).getByText('Close without saving? Changes to Limits are not saved.')).toBeInTheDocument()
  expect(within(dialog).getByRole('button', { name: 'Keep editing' })).toHaveFocus()
  await user.click(within(dialog).getByRole('button', { name: 'Close without saving' }))
  await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
})

test('deleting a source drops still read is refused before anything is asked', async () => {
  const user = userEvent.setup()
  connectorServer()
  page('/admin/connectors/sources/sales')
  const dialog = await opened()
  await user.click(within(dialog).getByRole('button', { name: 'Delete source…' }))
  expect(within(dialog).getByText('sales is still in use.')).toBeInTheDocument()
  expect(within(dialog).queryByRole('button', { name: 'Delete source' })).not.toBeInTheDocument()
})

test('deleting an unused source confirms inside the window and says so on the tab', async () => {
  const user = userEvent.setup()
  const unused = salesSource({ usage: { grants: 3, drops: 0, waiting: 0, errorsDay: 0, grantQueries: [] } })
  const s = connectorServer({ sources: [unused] })
  page('/admin/connectors/sources/sales')
  const dialog = await opened()
  await user.click(within(dialog).getByRole('button', { name: 'Delete source…' }))
  expect(within(dialog).getByText('Delete sales?')).toBeInTheDocument()
  expect(within(dialog).getByRole('button', { name: 'Cancel' })).toHaveFocus()
  await user.click(within(dialog).getByRole('button', { name: 'Delete source' }))
  expect(await screen.findByText('sales was deleted.')).toBeInTheDocument()
  expect(s.find('DELETE', '/api/v1/admin/connectors/SRC1')).toHaveLength(1)
  expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
})

// Fable review of Tasks 14-15, finding 5: after Save the saved values are the new baseline.
test('after Save the source window has nothing unsaved', async () => {
  const user = userEvent.setup()
  connectorServer()
  page('/admin/connectors/sources/sales')
  const dialog = await opened()
  const rows = within(dialog).getByLabelText('Rows per answer')
  await user.clear(rows)
  await user.type(rows, '500')
  await user.click(within(dialog).getByRole('button', { name: 'Save' }))
  expect(await within(dialog).findByText('Saved')).toBeInTheDocument()
  expect(within(dialog).getByRole('button', { name: 'Save' })).toBeDisabled()
  await user.keyboard('{Escape}')
  await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
})

test('an untouched new source closes without asking', async () => {
  const user = userEvent.setup()
  connectorServer({ sources: [] })
  page('/admin/connectors/new')
  await screen.findByRole('dialog', { name: 'Add source' })
  await user.keyboard('{Escape}')
  await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
})

test('after a delete the focus moves to the next source, and Esc on the question returns to Delete source', async () => {
  const user = userEvent.setup()
  const unused = (id: string, name: string) => salesSource({ id, name, usage: { grants: 0, drops: 0, waiting: 0, errorsDay: 0, grantQueries: [] } })
  connectorServer({ sources: [unused('S1', 'alpha'), unused('S2', 'beta'), unused('S3', 'gamma')] })
  page('/admin/connectors/sources/beta')
  const dialog = await opened('beta')
  expect(dialog).toHaveAccessibleDescription(/Postgres · db\.internal:5432\/sales/)
  await user.click(within(dialog).getByRole('button', { name: 'Delete source…' }))
  await user.keyboard('{Escape}')
  expect(within(dialog).getByRole('button', { name: 'Delete source…' })).toHaveFocus()
  await user.click(within(dialog).getByRole('button', { name: 'Delete source…' }))
  await user.click(within(dialog).getByRole('button', { name: 'Delete source' }))
  expect(await screen.findByText('beta was deleted.')).toBeInTheDocument()
  // A full run on a busy machine can take longer than waitFor's default second to delete, close and route back.
  await waitFor(() => expect(screen.getByRole('link', { name: 'gamma' })).toHaveFocus(), { timeout: 5000 })
})

test('a source drops read lists them when asked to delete', async () => {
  const user = userEvent.setup()
  connectorServer()
  page('/admin/connectors/sources/sales')
  const dialog = await opened()
  await user.click(within(dialog).getByRole('button', { name: 'Delete source…' }))
  expect(await within(dialog).findByText('sales-dashboard')).toBeInTheDocument()
  expect(within(dialog).getByRole('button', { name: 'Replace the password of sales' })).toBeInTheDocument()
})

test('selected sources are checked again together, and a delete leaves out a source drops still read', async () => {
  const user = userEvent.setup()
  const s = connectorServer({ sources: [salesSource(), salesSource({ id: 'SRC2', name: 'marketing', grants: [], usage: { grants: 0, drops: 0, waiting: 0, errorsDay: 0, grantQueries: [] } })] })
  page()
  const table = await screen.findByRole('table', { name: 'Sources' })
  await user.click(within(table).getByRole('checkbox', { name: 'Select all shown' }))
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
  const table = await screen.findByRole('table', { name: 'Sources' })
  await user.click(within(table).getByRole('checkbox', { name: 'Select all shown' }))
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
  const table = await screen.findByRole('table', { name: 'Sources' })
  await user.click(within(table).getByRole('checkbox', { name: 'Select all shown' }))
  await user.click(within(screen.getByRole('region', { name: 'Selection' })).getByRole('button', { name: 'Check again' }))
  expect(await screen.findByRole('alert')).toHaveTextContent('Checked 1 of 2 sources again. It stopped at sales: The store could not be reached. 1 query was blocked.')
})
