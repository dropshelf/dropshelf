import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test, vi } from 'vitest'
import { Route, Routes } from 'react-router'
import AdminConnectors from './AdminConnectors'
import { connectorServer, httpSource, mcpSource, salesSource } from '../test/connectorServer'
import { renderApp } from '../test/render'
import type { ConnectorSource } from '../api/types'

afterEach(() => vi.unstubAllGlobals())

function page(route = '/admin/connectors') {
  return renderApp(
    <Routes>
      <Route path="admin/connectors/*" element={<AdminConnectors />} />
    </Routes>,
    { route },
  )
}

/** vault is a source of a kind this app does not know, as a newer server would list it. */
const vault = (): ConnectorSource =>
  salesSource({
    id: 'FUT1',
    name: 'vault',
    kind: 'future' as ConnectorSource['kind'],
    driver: 'future' as ConnectorSource['driver'],
    config: { x: 1 } as unknown as ConnectorSource['config'],
    secret: '',
    grants: [],
    grantsVersion: 0,
    usage: { grants: 0, drops: 1, waiting: 0, errorsDay: 0, grantQueries: [] },
  })

test('a source of a kind the app does not know is listed under its own heading, by its kind', async () => {
  connectorServer({ sources: [salesSource(), mcpSource(), vault()] })
  page()
  const other = await screen.findByRole('table', { name: 'Other sources' })
  const row = within(other).getByRole('link', { name: 'vault' }).closest('tr') as HTMLElement
  expect(within(row).getByText('future')).toBeInTheDocument()
  // It is drawn as neither of the kinds the app knows.
  expect(within(screen.getByRole('table', { name: 'Databases' })).queryByRole('link', { name: 'vault' })).not.toBeInTheDocument()
  expect(within(screen.getByRole('table', { name: 'MCP servers' })).queryByRole('link', { name: 'vault' })).not.toBeInTheDocument()
})

test('with only kinds the app knows, there is no other group', async () => {
  connectorServer({ sources: [salesSource(), mcpSource()] })
  page()
  await screen.findByRole('table', { name: 'Databases' })
  expect(screen.queryByRole('table', { name: 'Other sources' })).not.toBeInTheDocument()
})

test('its page names it and offers nothing to edit', async () => {
  connectorServer({ sources: [salesSource(), vault()] })
  page('/admin/connectors/sources/vault')
  expect(await screen.findByRole('heading', { name: 'vault' })).toBeInTheDocument()
  expect(screen.getByText('future', { selector: 'p' })).toBeInTheDocument()
  expect(screen.getByText('This version of dropshelf does not know this kind of source. Another version added it.')).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Check the queries on vault again' })).not.toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Delete source…' })).toBeInTheDocument()
  expect(screen.queryByRole('tablist')).not.toBeInTheDocument()
  expect(screen.queryByRole('tab', { name: 'Grants' })).not.toBeInTheDocument()
})

test('grants are offered for a database only', async () => {
  connectorServer({ sources: [salesSource(), mcpSource(), vault()] })
  page('/admin/connectors/grants')
  const filter = await screen.findByRole('combobox', { name: 'Source' })
  expect(await within(filter).findByRole('option', { name: 'sales' })).toBeInTheDocument()
  expect(within(filter).queryByRole('option', { name: 'vault' })).not.toBeInTheDocument()
  expect(within(filter).queryByRole('option', { name: 'tickets' })).not.toBeInTheDocument()
})

test('a link to a tab of its page shows the same page, with no tab', async () => {
  connectorServer({ sources: [salesSource(), vault()] })
  page('/admin/connectors/sources/vault/grants')
  expect(await screen.findByRole('heading', { name: 'vault' })).toBeInTheDocument()
  expect(screen.getByText('Nothing to set here')).toBeInTheDocument()
  expect(screen.queryByRole('tablist')).not.toBeInTheDocument()
  expect(screen.queryByRole('table')).not.toBeInTheDocument()
})

test('Check again leaves out a source of a kind this version does not know', async () => {
  const server = connectorServer({ sources: [salesSource(), vault()] })
  page()
  const user = userEvent.setup()
  await user.click(await screen.findByRole('checkbox', { name: 'Select sales' }))
  await user.click(screen.getByRole('checkbox', { name: 'Select vault' }))
  await user.click(within(screen.getByRole('region', { name: 'Selection' })).getByRole('button', { name: 'Check again' }))
  expect(await screen.findByText(/Checked sales again\./)).toBeInTheDocument()
  expect(server.calls.filter((c) => c.method === 'POST' && c.url.includes('/recheck')).map((c) => c.url)).toEqual(['/api/v1/admin/connectors/SRC1/recheck'])
})

test('with only such sources chosen there is nothing to check', async () => {
  connectorServer({ sources: [salesSource(), vault()] })
  page()
  const user = userEvent.setup()
  await user.click(await screen.findByRole('checkbox', { name: 'Select vault' }))
  expect(within(screen.getByRole('region', { name: 'Selection' })).getByRole('button', { name: 'Check again' })).toBeDisabled()
})

test('Add source offers an HTTP API beside a database and an MCP server, and opens its form', async () => {
  connectorServer({ sources: [salesSource()] })
  page()
  await userEvent.click(await screen.findByRole('button', { name: 'Add source' }))
  const dialog = screen.getByRole('dialog', { name: 'Add source' })
  expect(within(dialog).getAllByRole('link').map((l) => l.textContent)).toEqual(['Database Postgres or Snowflake, with grants', 'MCP server Each member signs in to it', 'HTTP API A JSON API behind one credential, with grants'])
  await userEvent.click(within(dialog).getByRole('link', { name: /HTTP API/ }))
  expect(await screen.findByRole('dialog', { name: 'Add HTTP API' })).toBeInTheDocument()
})

test('APIs are listed in a group of their own, by how they sign in and what they hold', async () => {
  connectorServer({ sources: [salesSource(), mcpSource(), httpSource(), httpSource({ id: 'API2', name: 'status-page', grants: [], usage: { grants: 0, drops: 0, waiting: 0, errorsDay: 0, grantQueries: [] } }, { auth: 'none', baseUrl: 'https://status.example.com' })] })
  page()
  const apis = await screen.findByRole('table', { name: 'HTTP APIs' })
  expect(within(apis).getAllByRole('columnheader').map((h) => h.textContent).filter(Boolean)).toEqual(['Name', 'Sign-in', 'Grants', 'Drops', 'Waiting', 'Blocked', 'Errors today'])
  const row = within(apis).getByRole('link', { name: 'github' }).closest('tr') as HTMLElement
  expect(within(row).getByText('Bearer token')).toBeInTheDocument()
  expect(within(row).getByRole('link', { name: '2 grants on github' })).toHaveAttribute('href', '/admin/connectors/sources/github/grants')
  const open = within(apis).getByRole('link', { name: 'status-page' }).closest('tr') as HTMLElement
  expect(within(open).getByText('No sign-in')).toBeInTheDocument()
  expect(within(open).getByText(/Admins only/)).toBeInTheDocument()
  expect(within(screen.getByRole('table', { name: 'Databases' })).queryByRole('link', { name: 'github' })).not.toBeInTheDocument()
  expect(screen.queryByRole('table', { name: 'Other sources' })).not.toBeInTheDocument()
})

test("an API's page has a database's tabs, and says how it signs in and where it is", async () => {
  connectorServer({ sources: [httpSource()] })
  page('/admin/connectors/sources/github')
  expect(await screen.findByRole('heading', { name: 'github' })).toBeInTheDocument()
  expect(screen.getByText('HTTP API', { selector: 'p' })).toBeInTheDocument()
  expect(screen.getByText('Bearer token · https://api.github.com')).toBeInTheDocument()
  expect(screen.getAllByRole('tab').map((t) => t.textContent)).toEqual(['Grants', 'Queries', 'Connection', 'Limits'])
  expect(screen.getByRole('button', { name: 'Check the queries on github again' })).toBeInTheDocument()
  await userEvent.click(screen.getByRole('tab', { name: 'Connection' }))
  expect(await screen.findByLabelText('Base address')).toHaveValue('https://api.github.com')
  await userEvent.click(screen.getByRole('tab', { name: 'Limits' }))
  expect(await screen.findByLabelText('Calls at once')).toHaveValue('4')
})

test("deleting an API says its credential and grants go with it", async () => {
  connectorServer({ sources: [httpSource({ usage: { grants: 2, drops: 0, waiting: 0, errorsDay: 0, grantQueries: [] } })] })
  page('/admin/connectors/sources/github')
  await userEvent.click(await screen.findByRole('button', { name: 'Delete source…' }))
  expect(within(screen.getByRole('dialog')).getByText('Its credential and grants go with it. This cannot be undone.')).toBeInTheDocument()
})
