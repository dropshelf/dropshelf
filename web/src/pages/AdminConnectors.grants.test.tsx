import '../test/extend'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test, vi } from 'vitest'
import { Route, Routes } from 'react-router'
import AdminConnectors from './AdminConnectors'
import type { SourceGrant } from '../api/types'
import { connectorServer, salesSource } from '../test/connectorServer'
import { renderApp } from '../test/render'

afterEach(() => vi.unstubAllGlobals())

function page(route = '/admin/connectors/grants') {
  return renderApp(
    <Routes>
      <Route path="admin/connectors/*" element={<AdminConnectors />} />
    </Routes>,
    { route },
  )
}

/** grantWindow is the grant overlay once its steps are up. */
async function grantWindow(name: string) {
  await screen.findByText(/^1\. Source/)
  return screen.getByRole('dialog', { name })
}

const patches = (s: ReturnType<typeof connectorServer>) => s.calls.filter((c) => c.method === 'PATCH' && !c.url.includes('dryRun'))
const dryRuns = (s: ReturnType<typeof connectorServer>) => s.calls.filter((c) => c.method === 'PATCH' && c.url.includes('dryRun'))

test('the Grants tab lists every grant with what it may read, its rules and its queries', async () => {
  connectorServer()
  page()
  const table = await screen.findByRole('table', { name: 'Grants' })
  const analytics = within(table).getByRole('button', { name: 'data-analytics on sales' }).closest('tr') as HTMLElement
  expect(within(analytics).getByText('Everything')).toBeInTheDocument()
  expect(within(analytics).getByText('Held')).toBeInTheDocument()
  expect(within(analytics).getByText('Any drop')).toBeInTheDocument()
  expect(within(analytics).getByRole('link', { name: '4 queries run under data-analytics on sales' })).toHaveAttribute('href', '/admin/connectors/queries?source=sales&under=crew%3Adata-analytics')
  expect(within(analytics).getByRole('button', { name: 'Note on data-analytics on sales' })).toHaveAccessibleDescription('The analysts run the board pack.')
  const kari = within(table).getByRole('button', { name: 'kari@example.com on sales' }).closest('tr') as HTMLElement
  expect(within(kari).getByText('1 schema, 1 table')).toBeInTheDocument()
  expect(within(kari).getByText('Restricted only')).toBeInTheDocument()
  expect(screen.getByText('3 grants')).toBeInTheDocument()
})

test('the filters narrow the table and live in the address', async () => {
  const user = userEvent.setup()
  connectorServer({ sources: [salesSource(), salesSource({ id: 'SRC2', name: 'marketing', grants: [{ kind: 'crew', value: 'growth', all: true, policy: 'open', visibility: 'any' }] })] })
  page('/admin/connectors/grants?source=marketing')
  const table = await screen.findByRole('table', { name: 'Grants' })
  expect(within(table).getAllByRole('row')).toHaveLength(2)
  expect(screen.getByText('1 grant matches')).toBeInTheDocument()
  await user.selectOptions(screen.getByRole('combobox', { name: 'Source' }), 'Any')
  expect(await screen.findByText('4 grants')).toBeInTheDocument()
})

test('a source with no grants says only admins can use it', async () => {
  connectorServer({ sources: [salesSource({ grants: [] })] })
  page('/admin/connectors/grants?source=sales')
  expect(await screen.findByText('sales has no grants yet')).toBeInTheDocument()
  expect(screen.getByText('Only admins can use sales until you add a grant.')).toBeInTheDocument()
})

test('adding a grant: who, what they may read, the rules and a note, with the dry run before Save', async () => {
  const user = userEvent.setup()
  const s = connectorServer()
  page('/admin/connectors/grants?source=sales&new')
  const dialog = await grantWindow('Add grant')
  expect(within(dialog).getByText('sales · Postgres')).toBeInTheDocument()
  const who = within(dialog).getByRole('combobox', { name: '2. Who' })
  await user.type(who, 'ola')
  await user.click(await within(dialog).findByRole('option', { name: /Ola Hansen/ }))
  expect(within(dialog).getByText('3. What ola@example.com may read')).toBeInTheDocument()
  expect(within(dialog).getByRole('radio', { name: /Chosen schemas and tables/ })).toBeChecked()
  await user.click(await within(dialog).findByRole('checkbox', { name: 'marketing' }))
  await user.click(within(dialog).getByRole('radio', { name: /^Held/ }))
  await user.type(within(dialog).getByLabelText(/^Note/), 'Ola builds the campaign board.')
  await waitFor(() => expect(dryRuns(s)).toHaveLength(1), { timeout: 2000 })
  expect(dryRuns(s)[0].body).not.toHaveProperty('grantsVersion')
  expect(await within(dialog).findByText('Saving blocks no queries.')).toBeInTheDocument()
  await user.click(within(dialog).getByRole('button', { name: 'Add grant' }))
  expect(await screen.findByText('Added a grant for ola@example.com on sales.')).toBeInTheDocument()
  const saved = patches(s)[0].body as { grants: SourceGrant[]; grantsVersion: number }
  expect(saved.grantsVersion).toBe(3)
  expect(saved.grants).toHaveLength(4)
  expect(saved.grants).toContainEqual({ kind: 'email', value: 'ola@example.com', all: false, scope: [{ schema: 'marketing' }], policy: 'held', visibility: 'any', note: 'Ola builds the campaign board.' })
  expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
})

test('a grant needs who and something to read before Add grant', async () => {
  const user = userEvent.setup()
  const s = connectorServer()
  page('/admin/connectors/grants?source=sales&new')
  const dialog = await grantWindow('Add grant')
  await user.click(within(dialog).getByRole('button', { name: 'Add grant' }))
  expect(within(dialog).getByText('Choose who first.', { selector: 'p.text-danger, p[class*="danger"]' })).toBeInTheDocument()
  expect(patches(s)).toHaveLength(0)
})

test('picking someone who already has a grant there edits it', async () => {
  const user = userEvent.setup()
  connectorServer()
  page('/admin/connectors/grants?source=sales&new')
  const dialog = await grantWindow('Add grant')
  await user.type(within(dialog).getByRole('combobox', { name: '2. Who' }), 'kari')
  await user.click(await within(dialog).findByRole('option', { name: /Kari Nordmann/ }))
  expect(await within(dialog).findByText('kari@example.com already has a grant on sales, so you are editing it.')).toBeInTheDocument()
  expect(within(dialog).getByRole('heading', { name: 'Edit grant' })).toBeInTheDocument()
  expect(within(dialog).getByRole('radio', { name: /Restricted and private drops only/ })).toBeChecked()
})

test('editing a grant saves its rules in the whole list, at the version it was read', async () => {
  const user = userEvent.setup()
  const s = connectorServer()
  page()
  await user.click(await screen.findByRole('button', { name: 'data-analytics on sales' }))
  const dialog = await grantWindow('Edit grant')
  expect(within(dialog).getByText('data-analytics on sales')).toBeInTheDocument()
  const save = within(dialog).getByRole('button', { name: 'Save' })
  expect(save).toBeDisabled()
  await user.click(within(dialog).getByRole('radio', { name: /^Open/ }))
  await user.click(save)
  expect(await screen.findByText(/Saved the grant of data-analytics on sales\./)).toBeInTheDocument()
  const saved = patches(s)[0].body as { grants: SourceGrant[]; grantsVersion: number }
  expect(saved.grantsVersion).toBe(3)
  expect(saved.grants.find((g) => g.value === 'data-analytics')).toMatchObject({ policy: 'open', all: true })
  expect(saved).not.toHaveProperty('moves')
})

test('changing who gives the same grant, by its id, to someone else, with its queries', async () => {
  const user = userEvent.setup()
  const s = connectorServer()
  page()
  await user.click(await screen.findByRole('button', { name: 'kari@example.com on sales' }))
  const dialog = await grantWindow('Edit grant')
  await user.click(within(dialog).getByRole('button', { name: 'Change' }))
  await user.type(within(dialog).getByRole('combobox', { name: '2. Who' }), 'ola')
  await user.click(await within(dialog).findByRole('option', { name: /Ola Hansen/ }))
  expect(within(dialog).getByText(/Saving moves the grant to ola@example\.com, with what is set below and the queries that run under it\./)).toBeInTheDocument()
  expect(await within(dialog).findByText('Saving moves the grant of kari@example.com to ola@example.com, with the query that runs under it.', {}, { timeout: 2000 })).toBeInTheDocument()
  expect(dryRuns(s)[0].body).not.toHaveProperty('moves')
  await user.click(within(dialog).getByRole('button', { name: 'Save' }))
  expect(await screen.findByText('Moved the grant on sales from kari@example.com to ola@example.com, with the query that runs under it.')).toBeInTheDocument()
  const saved = patches(s)[0].body as { grants: SourceGrant[] }
  expect(saved.grants.map((g) => g.value)).toEqual(['', 'data-analytics', 'ola@example.com'])
  expect(saved.grants[2]).toMatchObject({ id: 'G3', kind: 'email', scope: [{ schema: 'marketing' }, { schema: 'sales', table: 'revenue' }], visibility: 'restricted' })
  expect(saved).not.toHaveProperty('moves')
})

test('moving a grant onto someone who has one is never merged', async () => {
  const user = userEvent.setup()
  connectorServer()
  page()
  await user.click(await screen.findByRole('button', { name: 'kari@example.com on sales' }))
  const dialog = await grantWindow('Edit grant')
  await user.click(within(dialog).getByRole('button', { name: 'Change' }))
  await user.type(within(dialog).getByRole('combobox', { name: '2. Who' }), 'data')
  await user.click(await within(dialog).findByRole('option', { name: /data-analytics/ }))
  expect(within(dialog).getByText(/data-analytics already has a grant on sales\. Each grantee has one grant on a source, so the two are not merged\./)).toBeInTheDocument()
  await user.click(within(dialog).getByRole('button', { name: 'Edit the grant of data-analytics' }))
  expect(within(dialog).getByText('data-analytics on sales')).toBeInTheDocument()
})

test('a save over another admin offers Reload, and the restricted refusal lists the drops', async () => {
  const user = userEvent.setup()
  connectorServer({ conflict: true })
  const first = page()
  await user.click(await screen.findByRole('button', { name: 'data-analytics on sales' }))
  let dialog = await grantWindow('Edit grant')
  await user.click(within(dialog).getByRole('radio', { name: /^Open/ }))
  await user.click(within(dialog).getByRole('button', { name: 'Save' }))
  expect(await within(dialog).findByRole('alert')).toHaveTextContent("Another admin changed this source's grants since you read them. Reload them and save again.")
  expect(within(dialog).getByRole('button', { name: 'Reload' })).toBeInTheDocument()
  first.unmount()
  vi.unstubAllGlobals()

  connectorServer({ restricted: ['sales-dashboard', 'campaign-board'] })
  page()
  await user.click(await screen.findByRole('button', { name: 'data-analytics on sales' }))
  dialog = await grantWindow('Edit grant')
  await user.click(within(dialog).getByRole('radio', { name: /Restricted and private drops only/ }))
  await user.click(within(dialog).getByRole('button', { name: 'Save' }))
  const alert = await within(dialog).findByRole('alert')
  expect(alert).toHaveTextContent('Queries in the published versions of these drops run under this grant, and everyone may see them.')
  expect(within(alert).getByText('sales-dashboard')).toBeInTheDocument()
  expect(within(dialog).getByRole('radio', { name: /^Any drop/ })).toBeChecked()
})

test('removing a grant says what it blocks first, then saves the list without it', async () => {
  const user = userEvent.setup()
  const s = connectorServer({ impact: { blocked: 4, restored: 0, unchecked: 0, drops: 2 } })
  page()
  await user.click(await screen.findByRole('button', { name: 'data-analytics on sales' }))
  const dialog = await grantWindow('Edit grant')
  await user.click(within(dialog).getByRole('button', { name: 'Remove grant…' }))
  expect(await within(dialog).findByText('Removing blocks 4 queries in 2 drops.')).toBeInTheDocument()
  expect(within(dialog).getByRole('button', { name: 'Cancel' })).toHaveFocus()
  await user.click(within(dialog).getByRole('button', { name: 'Remove grant' }))
  expect(await screen.findByText(/Removed the grant of data-analytics on sales\./)).toBeInTheDocument()
  expect((patches(s)[0].body as { grants: SourceGrant[] }).grants.map((g) => g.value)).toEqual(['', 'kari@example.com'])
})

test('the scope tree: a schema is whole or mixed, and a view says what it reads', async () => {
  const user = userEvent.setup()
  connectorServer()
  page()
  await user.click(await screen.findByRole('button', { name: 'kari@example.com on sales' }))
  const dialog = await grantWindow('Edit grant')
  const marketing = await within(dialog).findByRole('checkbox', { name: 'marketing' })
  expect(marketing).toBeChecked()
  expect(within(dialog).getByRole('checkbox', { name: 'sales' })).toHaveAttribute('data-state', 'indeterminate')
  await user.click(within(dialog).getByRole('checkbox', { name: 'marketing.costs' }))
  expect(within(dialog).getByText('marketing is no longer ticked as a whole, so tables added to it later are not in this grant.')).toBeInTheDocument()
  expect(within(dialog).getByRole('checkbox', { name: 'marketing' })).toHaveAttribute('data-state', 'indeterminate')
  await user.click(within(dialog).getByRole('button', { name: 'Open reporting' }))
  await user.click(within(dialog).getByRole('checkbox', { name: 'reporting.revenue_by_month' }))
  expect(within(dialog).getByText('Reads sales.orders. This grant can read them only through the view.')).toBeInTheDocument()
})

test('closing a changed grant asks first, inside the window', async () => {
  const user = userEvent.setup()
  connectorServer()
  page()
  await user.click(await screen.findByRole('button', { name: 'data-analytics on sales' }))
  const dialog = await grantWindow('Edit grant')
  await user.click(within(dialog).getByRole('radio', { name: /^Open/ }))
  await user.keyboard('{Escape}')
  expect(within(dialog).getByText('Close without saving? Your changes to this grant are lost.')).toBeInTheDocument()
  expect(within(dialog).getByRole('button', { name: 'Keep editing' })).toHaveFocus()
})

// Fable review of Tasks 14-15, finding 1: a save after a 409 keeps the version it read, so it can
// never overwrite the other admin's change; Reload reads the grants afresh.
test('after another admin saved first, Save again keeps the old version until Reload', async () => {
  const user = userEvent.setup()
  const s = connectorServer({ conflict: true })
  page()
  await user.click(await screen.findByRole('button', { name: 'data-analytics on sales' }))
  const dialog = await grantWindow('Edit grant')
  await user.click(within(dialog).getByRole('radio', { name: /^Open/ }))
  await user.click(within(dialog).getByRole('button', { name: 'Save' }))
  await within(dialog).findByRole('alert')
  await waitFor(() => expect(s.state.sources[0].grantsVersion).toBe(4))
  await new Promise((r) => setTimeout(r, 50))
  await user.click(within(dialog).getByRole('button', { name: 'Save' }))
  await waitFor(() => expect(patches(s)).toHaveLength(2))
  expect((patches(s)[1].body as { grantsVersion: number }).grantsVersion).toBe(3)

  await user.click(within(dialog).getByRole('button', { name: 'Reload' }))
  await waitFor(() => expect(within(dialog).getByLabelText(/^Note/)).toHaveValue('Changed by B'))
  expect(within(dialog).getByRole('radio', { name: /^Held/ })).toBeChecked()
})

test('a grant that is gone from its source says so', async () => {
  connectorServer()
  page('/admin/connectors/grants?source=sales&open=sales%2Fcrew%3Agone')
  expect(await screen.findByText('That grant is no longer on sales.')).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Remove grant…' })).not.toBeInTheDocument()
})

// Finding 3: the focus comes back to what opened a window, and to the saved row.
test('closing the grant window gives the focus back to the row, and a save rings and focuses it', async () => {
  const user = userEvent.setup()
  connectorServer()
  page()
  const row = await screen.findByRole('button', { name: 'data-analytics on sales' })
  await user.click(row)
  await grantWindow('Edit grant')
  await user.keyboard('{Escape}')
  await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
  await waitFor(() => expect(screen.getByRole('button', { name: 'data-analytics on sales' })).toHaveFocus())

  await user.click(screen.getByRole('button', { name: 'data-analytics on sales' }))
  const dialog = await grantWindow('Edit grant')
  await user.click(within(dialog).getByRole('radio', { name: /^Open/ }))
  await user.click(within(dialog).getByRole('button', { name: 'Save' }))
  await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
  await waitFor(() => expect(screen.getByRole('button', { name: 'data-analytics on sales' })).toHaveFocus())
})

test('picking who moves the focus on: to what they may read when adding', async () => {
  const user = userEvent.setup()
  connectorServer()
  page('/admin/connectors/grants?source=sales&new')
  const dialog = await grantWindow('Add grant')
  await user.type(within(dialog).getByRole('combobox', { name: '2. Who' }), 'ola')
  await user.click(await within(dialog).findByRole('option', { name: /Ola Hansen/ }))
  await waitFor(() => expect(within(dialog).getByRole('radio', { name: /Chosen schemas and tables/ })).toHaveFocus())
})

// Finding 6: the scope tree does not claim to be an ARIA tree it does not behave like.
test('the scope is a set of named checkbox groups', async () => {
  const user = userEvent.setup()
  connectorServer()
  page()
  await user.click(await screen.findByRole('button', { name: 'kari@example.com on sales' }))
  const dialog = await grantWindow('Edit grant')
  await within(dialog).findByRole('checkbox', { name: 'marketing' })
  expect(within(dialog).queryByRole('tree')).not.toBeInTheDocument()
  expect(within(dialog).getByRole('group', { name: 'Scope of kari@example.com on sales' })).toBeInTheDocument()
})

// Deferred minors of the 14-15 review.
test('a save that blocks queries links them, and a failed re-check is an alert with Check again', async () => {
  const user = userEvent.setup()
  connectorServer({ impact: { blocked: 2, restored: 0, unchecked: 0, drops: 1 } })
  const first = page()
  await user.click(await screen.findByRole('button', { name: 'data-analytics on sales' }))
  let dialog = await grantWindow('Edit grant')
  await user.click(within(dialog).getByRole('radio', { name: /^Open/ }))
  await user.click(within(dialog).getByRole('button', { name: 'Save' }))
  expect(await screen.findByRole('link', { name: '2 queries were blocked' })).toHaveAttribute('href', '/admin/connectors/queries?state=blocked&source=sales')
  first.unmount()
  vi.unstubAllGlobals()

  connectorServer({ recheckError: true })
  page()
  await user.click(await screen.findByRole('button', { name: 'data-analytics on sales' }))
  dialog = await grantWindow('Edit grant')
  await user.click(within(dialog).getByRole('radio', { name: /^Open/ }))
  await user.click(within(dialog).getByRole('button', { name: 'Save' }))
  const alert = await screen.findByRole('alert')
  expect(alert).toHaveTextContent('The grants are saved, but their queries could not be checked again.')
  await waitFor(() => expect(alert).toHaveFocus())
  expect(within(alert).getByRole('button', { name: 'Check again' })).toBeInTheDocument()
})

test('the who list opens on typing, not on focus, and the window is described by its line', async () => {
  const user = userEvent.setup()
  connectorServer()
  page('/admin/connectors/grants?source=sales&open=sales%2Fcrew%3Adata-analytics')
  const dialog = await grantWindow('Edit grant')
  expect(dialog).toHaveAccessibleDescription('data-analytics on sales')
  await user.click(within(dialog).getByRole('button', { name: 'Change' }))
  expect(within(dialog).getByRole('listbox')).toBeInTheDocument()
  await user.keyboard('{Escape}')
  vi.unstubAllGlobals()
})

test('the add window opens with the who list closed', async () => {
  const user = userEvent.setup()
  connectorServer()
  page('/admin/connectors/grants?source=sales&new')
  const dialog = await grantWindow('Add grant')
  expect(within(dialog).queryByRole('listbox')).not.toBeInTheDocument()
  await user.keyboard('{ArrowDown}')
  expect(within(dialog).getByRole('listbox')).toBeInTheDocument()
})

test('Esc in the table filter clears it and keeps the window', async () => {
  const user = userEvent.setup()
  connectorServer()
  page()
  await user.click(await screen.findByRole('button', { name: 'kari@example.com on sales' }))
  const dialog = await grantWindow('Edit grant')
  const filter = await within(dialog).findByLabelText('Filter tables')
  await user.type(filter, 'rev')
  await user.keyboard('{Escape}')
  expect(filter).toHaveValue('')
  expect(screen.getByRole('dialog', { name: 'Edit grant' })).toBeInTheDocument()
})

test('↓ and ↑ move between grant rows', async () => {
  const user = userEvent.setup()
  connectorServer()
  page()
  const first = await screen.findByRole('button', { name: 'Everyone on sales' })
  first.focus()
  await user.keyboard('{ArrowDown}')
  expect(screen.getByRole('button', { name: 'data-analytics on sales' })).toHaveFocus()
  await user.keyboard('{ArrowUp}')
  expect(first).toHaveFocus()
})

// A grant may carry a policy the server no longer offers (written while it did): editing it keeps that
// policy on screen as the choice it has, beside the ones offered.
test('a grant keeps a policy the server does not offer as its current choice', async () => {
  const user = userEvent.setup()
  const src = salesSource()
  src.grants = src.grants.map((g) => (g.id === 'G3' ? { ...g, policy: 'legacy' } : g))
  connectorServer({ sources: [src] })
  page()
  await user.click(await screen.findByRole('button', { name: 'kari@example.com on sales' }))
  const dialog = await grantWindow('Edit grant')
  expect(within(dialog).getByRole('radio', { name: /^legacy/ })).toBeChecked()
  expect(within(dialog).getByRole('radio', { name: /^Open/ })).not.toBeChecked()
  expect(within(dialog).getByRole('button', { name: 'Save' })).toBeDisabled()
})

test('an MCP server is not offered for grants: it decides what each member sees itself', async () => {
  const mcp = salesSource({ id: 'SRC9', name: 'tickets', kind: 'mcp', driver: 'mcp', grants: [], config: { url: 'https://mcp.example.com/mcp', auth: 'oauth', tools: [] } as never })
  connectorServer({ sources: [salesSource(), mcp] })
  page()
  const source = await screen.findByRole('combobox', { name: 'Source' })
  await waitFor(() => expect(within(source).getByRole('option', { name: 'sales' })).toBeInTheDocument())
  expect(within(source).queryByRole('option', { name: 'tickets' })).toBeNull()
})

test('on a database\'s page a save that blocks queries links to that database\'s blocked queries', async () => {
  const user = userEvent.setup()
  connectorServer({ impact: { blocked: 2, restored: 0, unchecked: 0, drops: 1 } })
  page('/admin/connectors/sources/sales/grants')
  await user.click(await screen.findByRole('button', { name: 'kari@example.com on sales' }))
  const dialog = await screen.findByRole('dialog', { name: 'Edit grant' })
  await user.click(within(dialog).getByRole('radio', { name: /^Everything/ }))
  await user.click(within(dialog).getByRole('button', { name: 'Save' }))
  expect(await screen.findByRole('link', { name: '2 queries were blocked' })).toHaveAttribute('href', '/admin/connectors/sources/sales/queries?state=blocked')
  // Its counts lead to the same page's Queries tab.
  expect(screen.getByRole('link', { name: '4 queries run under data-analytics on sales' })).toHaveAttribute('href', '/admin/connectors/sources/sales/queries?under=crew%3Adata-analytics')
})
