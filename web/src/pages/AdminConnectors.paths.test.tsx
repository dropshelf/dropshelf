import '../test/extend'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test, vi } from 'vitest'
import { Route, Routes } from 'react-router'
import AdminConnectors from './AdminConnectors'
import type { SourceGrant } from '../api/types'
import { connectorServer, httpSource, salesSource } from '../test/connectorServer'
import { renderApp } from '../test/render'

afterEach(() => vi.unstubAllGlobals())

function page(route: string) {
  return renderApp(
    <Routes>
      <Route path="admin/connectors/*" element={<AdminConnectors />} />
    </Routes>,
    { route },
  )
}

async function grantWindow(name: string) {
  await screen.findByText(/^1\. Source/)
  return screen.getByRole('dialog', { name })
}

const patches = (s: ReturnType<typeof connectorServer>) => s.calls.filter((c) => c.method === 'PATCH' && !c.url.includes('dryRun'))
const dryRuns = (s: ReturnType<typeof connectorServer>) => s.calls.filter((c) => c.method === 'PATCH' && c.url.includes('dryRun'))

test("an API's grants say the paths they admit", async () => {
  connectorServer({ sources: [httpSource()] })
  page('/admin/connectors/sources/github/grants')
  const table = await screen.findByRole('table', { name: 'Grants' })
  expect(within(table).getByRole('columnheader', { name: 'What they may call' })).toBeInTheDocument()
  const everyone = within(table).getByRole('button', { name: 'Everyone on github' }).closest('tr') as HTMLElement
  expect(within(everyone).getByText('Every GET path')).toBeInTheDocument()
  const kari = within(table).getByRole('button', { name: 'kari@example.com on github' }).closest('tr') as HTMLElement
  expect(within(kari).getByText('2 paths')).toBeInTheDocument()
})

test('on every source together, a database grant reads and an API grant calls, each in its own words', async () => {
  connectorServer({ sources: [salesSource(), httpSource()] })
  page('/admin/connectors/grants')
  const table = await screen.findByRole('table', { name: 'Grants' })
  expect(within(table).getByRole('columnheader', { name: 'What they may read' })).toBeInTheDocument()
  expect(within(within(table).getByRole('button', { name: 'Everyone on github' }).closest('tr') as HTMLElement).getByText('Every GET path')).toBeInTheDocument()
  expect(within(within(table).getByRole('button', { name: 'data-analytics on sales' }).closest('tr') as HTMLElement).getByText('Everything')).toBeInTheDocument()
})

test('adding a grant on an API: who, the paths they may call, the rules, with the dry run before Save', async () => {
  const user = userEvent.setup()
  const s = connectorServer({ sources: [httpSource()] })
  page('/admin/connectors/grants?source=github&new')
  const dialog = await grantWindow('Add grant')
  expect(within(dialog).getByText('github · HTTP API')).toBeInTheDocument()
  const who = within(dialog).getByRole('combobox', { name: '2. Who' })
  await user.type(who, 'ola')
  await user.click(await within(dialog).findByRole('option', { name: /Ola Hansen/ }))
  expect(within(dialog).getByText('3. What ola@example.com may call')).toBeInTheDocument()
  expect(within(dialog).getByRole('radio', { name: /^These paths/ })).toBeChecked()
  expect(within(dialog).queryByRole('radio', { name: /Chosen schemas and tables/ })).toBeNull()

  // Nothing to call yet: Add grant says so and sends nothing.
  await user.click(within(dialog).getByRole('button', { name: 'Add grant' }))
  expect(within(dialog).getByText('Add a path ola@example.com may call first.')).toBeInTheDocument()
  expect(patches(s)).toHaveLength(0)

  await user.click(within(dialog).getByRole('button', { name: 'Add path' }))
  await user.type(within(dialog).getByLabelText('Path 1'), '/repos/acme/*/pulls')
  await user.click(within(dialog).getByRole('radio', { name: /^Held/ }))
  await waitFor(() => expect(dryRuns(s)).toHaveLength(1), { timeout: 2000 })
  // The dry run is asked about what they may call; the rules change nothing a re-check sees.
  expect((dryRuns(s)[0].body as { grants: SourceGrant[] }).grants.find((g) => g.value === 'ola@example.com')).toMatchObject({ all: false, scope: [{ method: 'GET', path: '/repos/acme/*/pulls' }] })
  await user.click(within(dialog).getByRole('button', { name: 'Add grant' }))
  expect(await screen.findByText('Added a grant for ola@example.com on github.')).toBeInTheDocument()
  const saved = patches(s)[0].body as { grants: SourceGrant[]; grantsVersion: number }
  expect(saved.grantsVersion).toBe(2)
  expect(saved.grants).toHaveLength(3)
  expect(saved.grants).toContainEqual({ kind: 'email', value: 'ola@example.com', all: false, scope: [{ method: 'GET', path: '/repos/acme/*/pulls' }], policy: 'held', visibility: 'any' })
  // An API has no catalog to read.
  expect(s.calls.some((c) => c.url.includes('/catalog'))).toBe(false)
})

test('a path that is wrong keeps the grant from being saved', async () => {
  const user = userEvent.setup()
  const s = connectorServer({ sources: [httpSource()] })
  page('/admin/connectors/grants?source=github&new')
  const dialog = await grantWindow('Add grant')
  await user.type(within(dialog).getByRole('combobox', { name: '2. Who' }), 'ola')
  await user.click(await within(dialog).findByRole('option', { name: /Ola Hansen/ }))
  await user.click(within(dialog).getByRole('button', { name: 'Add path' }))
  await user.type(within(dialog).getByLabelText('Path 1'), 'repos')
  await user.click(within(dialog).getByRole('button', { name: 'Add grant' }))
  expect(within(dialog).getByText('Fix the paths first.')).toBeInTheDocument()
  expect(patches(s)).toHaveLength(0)
  // Past the wait before a dry run: a grant that cannot be saved is not asked about.
  await new Promise((r) => setTimeout(r, 700))
  expect(dryRuns(s)).toHaveLength(0)
})

test('a grant kind and a policy a registry adds are offered on an API as on a database', async () => {
  const user = userEvent.setup()
  const s = connectorServer({ sources: [httpSource()] })
  page('/admin/connectors/grants?source=github&new')
  const dialog = await grantWindow('Add grant')
  await user.type(within(dialog).getByRole('combobox', { name: '2. Who' }), 'sales-ops')
  await user.click(await within(dialog).findByRole('option', { name: /sales-ops/ }))
  await user.click(within(dialog).getByRole('radio', { name: /Every GET path/ }))
  await user.click(within(dialog).getByRole('radio', { name: /^Held/ }))
  await user.click(within(dialog).getByRole('button', { name: 'Add grant' }))
  await waitFor(() => expect(patches(s)).toHaveLength(1))
  expect((patches(s)[0].body as { grants: SourceGrant[] }).grants).toContainEqual({ kind: 'crew', value: 'sales-ops', all: true, policy: 'held', visibility: 'any' })
})

test('editing an API grant opens its paths, and a change of them is what is saved', async () => {
  const user = userEvent.setup()
  const s = connectorServer({ sources: [httpSource()] })
  page('/admin/connectors/sources/github/grants')
  await user.click(await screen.findByRole('button', { name: 'kari@example.com on github' }))
  const dialog = await grantWindow('Edit grant')
  expect(within(dialog).getByLabelText('Path 1')).toHaveValue('/repos/acme/*/issues')
  expect(within(dialog).getByLabelText('Path 2 method')).toHaveValue('POST')
  await user.click(within(dialog).getByRole('button', { name: 'Remove path 2' }))
  await user.click(within(dialog).getByRole('button', { name: 'Save' }))
  await waitFor(() => expect(patches(s)).toHaveLength(1))
  const saved = (patches(s)[0].body as { grants: SourceGrant[] }).grants.find((g) => g.value === 'kari@example.com')
  expect(saved).toMatchObject({ id: 'H2', all: false, scope: [{ method: 'GET', path: '/repos/acme/*/issues' }] })
})

test('with one source chosen in the filter, the column says what that kind admits', async () => {
  connectorServer({ sources: [salesSource(), httpSource()] })
  page('/admin/connectors/grants?source=github')
  const table = await screen.findByRole('table', { name: 'Grants' })
  expect(within(table).getByRole('columnheader', { name: 'What they may call' })).toBeInTheDocument()
})

test('what was chosen on a database never goes to an API, nor the other way', async () => {
  const user = userEvent.setup()
  const s = connectorServer({ sources: [salesSource(), httpSource()] })
  page('/admin/connectors/grants?source=sales&new')
  const dialog = await grantWindow('Add grant')
  await user.type(within(dialog).getByRole('combobox', { name: '2. Who' }), 'ola')
  await user.click(await within(dialog).findByRole('option', { name: /Ola Hansen/ }))
  await user.click(await within(dialog).findByRole('checkbox', { name: 'marketing' }))
  // Everything keeps the tick behind it; the source then changes to an API.
  await user.click(within(dialog).getByRole('radio', { name: /^Everything/ }))
  await user.selectOptions(within(dialog).getByRole('combobox', { name: /Source/ }), 'github')
  await user.click(within(dialog).getByRole('radio', { name: /^These paths/ }))
  await user.type(within(dialog).getByLabelText('Path 1'), '/items')
  await user.click(within(dialog).getByRole('button', { name: 'Add grant' }))
  await waitFor(() => expect(patches(s)).toHaveLength(1))
  expect((patches(s)[0].body as { grants: SourceGrant[] }).grants.find((g) => g.value === 'ola@example.com')).toEqual({ kind: 'email', value: 'ola@example.com', all: false, scope: [{ method: 'GET', path: '/items' }], policy: 'open', visibility: 'any' })
})

test('paths typed for an API are cleared, and said so, when the source becomes a database', async () => {
  const user = userEvent.setup()
  connectorServer({ sources: [salesSource(), httpSource()] })
  page('/admin/connectors/grants?source=github&new')
  const dialog = await grantWindow('Add grant')
  await user.type(within(dialog).getByRole('combobox', { name: '2. Who' }), 'ola')
  await user.click(await within(dialog).findByRole('option', { name: /Ola Hansen/ }))
  await user.click(within(dialog).getByRole('button', { name: 'Add path' }))
  await user.type(within(dialog).getByLabelText('Path 1'), '/items')
  await user.selectOptions(within(dialog).getByRole('combobox', { name: /Source/ }), 'sales')
  expect(await within(dialog).findByText('What was chosen on github was cleared: sales has its own tables.')).toBeInTheDocument()
  expect(within(dialog).getByText('3. What ola@example.com may read')).toBeInTheDocument()
  expect(await within(dialog).findByRole('checkbox', { name: 'marketing' })).not.toBeChecked()
})

test('a grant for every GET path opens as that, and saving a rule sends no paths', async () => {
  const user = userEvent.setup()
  const s = connectorServer({ sources: [httpSource()] })
  page('/admin/connectors/sources/github/grants')
  await user.click(await screen.findByRole('button', { name: 'Everyone on github' }))
  const dialog = await grantWindow('Edit grant')
  expect(within(dialog).getByRole('radio', { name: /Every GET path/ })).toBeChecked()
  expect(within(dialog).queryByLabelText('Path 1')).toBeNull()
  await user.click(within(dialog).getByRole('radio', { name: /^Held/ }))
  await user.click(within(dialog).getByRole('button', { name: 'Save' }))
  await waitFor(() => expect(patches(s)).toHaveLength(1))
  expect((patches(s)[0].body as { grants: SourceGrant[] }).grants.find((g) => g.kind === 'everyone')).toEqual({ id: 'H1', kind: 'everyone', value: '', all: true, policy: 'held', visibility: 'any' })
})

test('a row left empty is not sent with the rows that are filled', async () => {
  const user = userEvent.setup()
  const s = connectorServer({ sources: [httpSource()] })
  page('/admin/connectors/grants?source=github&new')
  const dialog = await grantWindow('Add grant')
  await user.type(within(dialog).getByRole('combobox', { name: '2. Who' }), 'ola')
  await user.click(await within(dialog).findByRole('option', { name: /Ola Hansen/ }))
  await user.click(within(dialog).getByRole('button', { name: 'Add path' }))
  await user.type(within(dialog).getByLabelText('Path 1'), '/items')
  await user.click(within(dialog).getByRole('button', { name: 'Add path' }))
  await user.click(within(dialog).getByRole('button', { name: 'Add grant' }))
  await waitFor(() => expect(patches(s)).toHaveLength(1))
  expect((patches(s)[0].body as { grants: SourceGrant[] }).grants.find((g) => g.value === 'ola@example.com')?.scope).toEqual([{ method: 'GET', path: '/items' }])
})
