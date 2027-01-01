import '../test/extend'
import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test, vi } from 'vitest'
import { Route, Routes } from 'react-router'
import AdminConnectors from './AdminConnectors'
import { approval, connectorServer, httpSource, salesSource } from '../test/connectorServer'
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

const issues = approval({
  hash: 'C1',
  name: 'open_issues',
  drop: { id: 'DROP3', slug: 'release-notes' },
  source: { id: 'API1', name: 'github' },
  sql: '',
  request: { method: 'GET', path: '/repos/acme/site/issues', query: { state: 'open', labels: ['bug', 'p1'] }, pick: 'items', fields: ['number', 'title'] } as never,
  state: 'approved',
  decidedBy: 'admin@example.com',
  boundTo: [{ id: 'H1', kind: 'everyone' }],
})
const search = approval({
  hash: 'C2',
  name: 'find',
  drop: { id: 'DROP3', slug: 'release-notes' },
  source: { id: 'API1', name: 'github' },
  sql: '',
  request: { method: 'POST', path: '/search', body: { q: '{{term}}', per_page: 20 } } as never,
  state: 'pending',
  boundTo: [{ id: 'H2', kind: 'email', value: 'kari@example.com' }],
})

test('a call is listed by its method and path, its source by its kind, and the grant it runs under', async () => {
  connectorServer({ sources: [salesSource(), httpSource()], queries: [issues, search] })
  page()
  const table = await screen.findByRole('table', { name: 'Queries' })
  const row = within(table).getByRole('button', { name: 'open_issues' }).closest('tr') as HTMLElement
  expect(row).toHaveTextContent('on release-notes, GET /repos/acme/site/issues')
  expect(within(row).getByText('github')).toBeInTheDocument()
  expect(within(row).getByText('HTTP API')).toBeInTheDocument()
  expect(within(row).getByText('Runs under Everyone')).toBeInTheDocument()
  const post = within(table).getByRole('button', { name: 'find' }).closest('tr') as HTMLElement
  expect(post).toHaveTextContent('on release-notes, POST /search')
  expect(within(post).getByText('Runs under kari@example.com')).toBeInTheDocument()
})

test("the query window shows a call's request where a statement shows its SQL", async () => {
  connectorServer({ sources: [httpSource()], queries: [issues, search] })
  page('/admin/connectors/queries?open=release-notes%2Fgithub%2FC1')
  const dialog = await screen.findByRole('dialog')
  const call = within(dialog).getByRole('region', { name: 'Call of open_issues' })
  expect(call).toHaveTextContent('GET /repos/acme/site/issues')
  const query = within(dialog).getByRole('region', { name: 'Query of open_issues' })
  expect(query.textContent).toBe(JSON.stringify({ state: 'open', labels: ['bug', 'p1'] }, null, 2))
  expect(within(dialog).getByText('Pick')).toBeInTheDocument()
  expect(within(dialog).getByText('items')).toBeInTheDocument()
  expect(within(dialog).getByText('Fields')).toBeInTheDocument()
  expect(within(dialog).getByText('number, title')).toBeInTheDocument()
  expect(within(dialog).queryByRole('region', { name: 'Body of open_issues' })).toBeNull()
  // Each Copy says what it copies.
  expect(within(dialog).getByRole('button', { name: 'Copy call' })).toBeInTheDocument()
  expect(within(dialog).getByRole('button', { name: 'Copy query' })).toBeInTheDocument()
  expect(within(dialog).queryByRole('heading', { name: 'SQL' })).toBeNull()
  expect(within(dialog).queryByRole('heading', { name: 'Tool' })).toBeNull()
  expect(dialog).toHaveTextContent('Runs under: Everyone')
  expect(dialog).not.toHaveTextContent('Runs with')
})

test('a POST shows the body it sends, and waits for an admin as any query does', async () => {
  const user = userEvent.setup()
  const s = connectorServer({ sources: [httpSource()], queries: [issues, search] })
  page('/admin/connectors/queries?open=release-notes%2Fgithub%2FC2')
  const dialog = await screen.findByRole('dialog')
  expect(within(dialog).getByRole('region', { name: 'Call of find' })).toHaveTextContent('POST /search')
  expect(within(dialog).getByRole('region', { name: 'Body of find' }).textContent).toBe(JSON.stringify({ q: '{{term}}', per_page: 20 }, null, 2))
  expect(dialog).toHaveTextContent('Runs under: kari@example.com')
  await user.click(within(dialog).getByRole('button', { name: 'Approve' }))
  expect(s.calls.some((c) => c.method === 'POST' && c.url.endsWith('/approve'))).toBe(true)
})

test("an API's own page filters its queries by the grant they run under, as a database's does", async () => {
  connectorServer({ sources: [httpSource()], queries: [issues, search] })
  page('/admin/connectors/sources/github/queries')
  await screen.findByRole('table', { name: 'Queries' })
  const under = screen.getByRole('combobox', { name: /Runs under/ })
  expect(within(under).getAllByRole('option').map((o) => o.textContent)).toEqual(expect.arrayContaining([expect.stringContaining('Everyone'), expect.stringContaining('kari@example.com')]))
})

test('a POST that sends an empty body shows it: an approver sees what is sent', async () => {
  const empty = approval({ hash: 'C3', name: 'refresh', drop: { id: 'DROP3', slug: 'release-notes' }, source: { id: 'API1', name: 'github' }, sql: '', request: { method: 'POST', path: '/search', body: {} } as never, state: 'pending', boundTo: [{ id: 'H2', kind: 'email', value: 'kari@example.com' }] })
  connectorServer({ sources: [httpSource()], queries: [empty] })
  page('/admin/connectors/queries?open=release-notes%2Fgithub%2FC3')
  const dialog = await screen.findByRole('dialog')
  expect(within(dialog).getByRole('region', { name: 'Body of refresh' }).textContent).toBe('{}')
})

test('a number wider than a browser holds is shown as the queries file wrote it', async () => {
  // JSON.parse rounds 12345678901234567 to ...568: the server also sends the query and the body as text.
  const wide = approval({
    hash: 'C4',
    name: 'by_id',
    drop: { id: 'DROP3', slug: 'release-notes' },
    source: { id: 'API1', name: 'github' },
    sql: '',
    request: {
      method: 'POST',
      path: '/search',
      query: { id: 12345678901234568 },
      queryText: '{\n  "id": 12345678901234567\n}',
      body: { ids: [12345678901234568] },
      bodyText: '{\n  "ids": [\n    12345678901234567\n  ]\n}',
    } as never,
    state: 'pending',
    boundTo: [{ id: 'H2', kind: 'email', value: 'kari@example.com' }],
  })
  connectorServer({ sources: [httpSource()], queries: [wide] })
  page('/admin/connectors/queries?open=release-notes%2Fgithub%2FC4')
  const dialog = await screen.findByRole('dialog')
  expect(within(dialog).getByRole('region', { name: 'Query of by_id' }).textContent).toBe('{\n  "id": 12345678901234567\n}')
  expect(within(dialog).getByRole('region', { name: 'Body of by_id' }).textContent).toBe('{\n  "ids": [\n    12345678901234567\n  ]\n}')
})
