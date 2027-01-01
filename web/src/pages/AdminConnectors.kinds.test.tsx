import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test, vi } from 'vitest'
import { Route, Routes } from 'react-router'
import AdminConnectors from './AdminConnectors'
import { connectorServer, mcpSource, salesSource } from '../test/connectorServer'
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
