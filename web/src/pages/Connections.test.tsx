import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import type { MemberSource } from '../api/connections'
import type { Connection } from '../api/types'
import { renderApp } from '../test/render'
import Connections from './Connections'

const crm: Connection = { source: 'crm', url: 'https://mcp.example.com/mcp', auth: 'token', state: '' }
const wiki: Connection = { source: 'wiki', url: 'https://wiki.example.com/mcp', auth: 'oauth', state: 'connected', connectedAt: '2026-11-02T10:00:00Z' }

const instance = {
  tokens: { defaultTTL: '90d', maxTTL: '180d' },
  platform: { connectors: { enabled: true } },
  mcp: { url: 'https://drop.example.com/mcp', oauth: true },
}

// A database a grant names the reader on, and a server that asks nobody to sign in: the sources that
// ask nothing of the member.
// The source's limits, which no test here reads.
const limits = { cacheDefault: '15m', cacheMin: '1m', maxRows: 10000 }
const warehouse: MemberSource = {
  name: 'warehouse',
  kind: 'sql',
  driver: 'postgres',
  scope: { all: false, scope: [{ schema: 'sales' }] },
  grants: [{ kind: 'email', value: 'me@example.com', all: false, scope: [{ schema: 'sales' }], policy: 'open', visibility: 'any' }],
  ...limits,
}
const status: MemberSource = { name: 'status', kind: 'mcp', driver: 'mcp', auth: 'none', connected: true, allow: 'listed', tools: ['list_incidents'], scope: { all: true }, grants: [], ...limits }

let list: Connection[]
let others: MemberSource[]
let on: boolean
let connectionsFail: boolean
// Every MCP server is a source every member may use, so the sources answer names each connection too.
const sources = (): MemberSource[] => [
  ...list.map((c): MemberSource => ({ name: c.source, kind: 'mcp', driver: 'mcp', auth: c.auth as MemberSource['auth'], connected: c.state === 'connected', allow: 'readonly', scope: { all: true }, grants: [], ...limits })),
  ...others,
]
let calls: { method: string; path: string; body: unknown }[]
const assign = vi.fn()

beforeEach(() => {
  list = [crm, wiki]
  others = [warehouse, status]
  on = true
  connectionsFail = false
  calls = []
  vi.stubGlobal('location', { ...window.location, assign })
  vi.stubGlobal(
    'fetch',
    vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
      const path = new URL(String(input), 'http://x').pathname
      const method = init?.method ?? 'GET'
      calls.push({ method, path, body: init?.body ? JSON.parse(String(init.body)) : undefined })
      if (path === '/api/v1/instance') return Promise.resolve(new Response(JSON.stringify({ ...instance, platform: { connectors: { enabled: on } } })))
      if (path === '/api/v1/connectors') return Promise.resolve(new Response(JSON.stringify({ sources: sources() })))
      if (path === '/api/v1/tokens') return Promise.resolve(new Response(JSON.stringify({ items: [] })))
      if (path === '/api/v1/connections' && connectionsFail) return Promise.resolve(new Response(JSON.stringify({ title: 'Unavailable', status: 503, detail: 'Try again.' }), { status: 503 }))
      if (path === '/api/v1/connections') return Promise.resolve(new Response(JSON.stringify({ connections: list })))
      if (method === 'POST' && path === '/api/v1/connections/crm/connect') return Promise.resolve(new Response(null, { status: 204 }))
      if (method === 'POST' && path === '/api/v1/connections/gh/connect') return Promise.resolve(new Response(JSON.stringify({ authorizeUrl: 'https://login.example.com/authorize?x=1' })))
      if (method === 'DELETE') return Promise.resolve(new Response(null, { status: 204 }))
      return Promise.resolve(new Response(JSON.stringify({ title: 'Not found', status: 404 }), { status: 404 }))
    }),
  )
})

afterEach(() => {
  vi.unstubAllGlobals()
  assign.mockReset()
})

test('each server shows its state and how it signs you in', async () => {
  renderApp(<Connections />)
  const row = (await screen.findByText('wiki')).closest('tr') as HTMLElement
  expect(row).toHaveTextContent('Connected 2 Nov 2026')
  expect(row).toHaveTextContent('OAuth')
  expect((screen.getByText('crm').closest('tr') as HTMLElement).textContent).toContain('Not connected')
})

test('a server that takes a token asks for it and sends it in the body', async () => {
  renderApp(<Connections />)
  const row = (await screen.findByText('crm')).closest('tr') as HTMLElement
  await userEvent.click(within(row).getByRole('button', { name: 'Connect' }))
  const dialog = await screen.findByRole('dialog', { name: 'Connect to crm' })
  await userEvent.type(within(dialog).getByLabelText('Token'), ' tok-1 ')
  await userEvent.click(within(dialog).getByRole('button', { name: 'Connect' }))
  await waitFor(() => expect(calls.find((c) => c.method === 'POST')).toEqual({ method: 'POST', path: '/api/v1/connections/crm/connect', body: { token: 'tok-1' } }))
  expect(await screen.findByText('Connected to crm.')).toHaveAttribute('role', 'status')
})

test('a server with its own sign-in page sends the browser there', async () => {
  list = [{ ...crm, source: 'gh', auth: 'oauth' }]
  renderApp(<Connections />, { route: '/connections?connect=gh&returnTo=/drops/lunch' })
  await waitFor(() => expect(assign).toHaveBeenCalledWith('https://login.example.com/authorize?x=1'))
  expect(calls.find((c) => c.method === 'POST')?.body).toEqual({ returnTo: '/drops/lunch' })
})

test('a return address on another site is not sent', async () => {
  list = [{ ...crm, source: 'gh', auth: 'oauth' }]
  renderApp(<Connections />, { route: '/connections?connect=gh&returnTo=//evil.example.com' })
  await waitFor(() => expect(assign).toHaveBeenCalled())
  expect(calls.find((c) => c.method === 'POST')?.body).toEqual({})
})

test('a return address a browser would read as another site is not followed after a token', async () => {
  // Browsers drop tabs and newlines from an address, so "/<tab>/evil" is "//evil".
  renderApp(<Connections />, { route: '/connections?connect=crm&returnTo=' + encodeURIComponent('/\t/evil.example.com') })
  const dialog = await screen.findByRole('dialog', { name: 'Connect to crm' })
  await userEvent.type(within(dialog).getByLabelText('Token'), 'tok-1')
  await userEvent.click(within(dialog).getByRole('button', { name: 'Connect' }))
  expect(await screen.findByText('Connected to crm.')).toHaveAttribute('role', 'status')
  expect(assign).not.toHaveBeenCalled()
})

test('what a sign-in came back with is shown as text', async () => {
  renderApp(<Connections />, { route: '/connections?error=' + encodeURIComponent('<b>denied</b>') })
  expect(await screen.findByText('<b>denied</b>')).toHaveAttribute('role', 'alert')
})

test('disconnecting asks nothing: the connection is the member\'s own', async () => {
  renderApp(<Connections />)
  const row = (await screen.findByText('wiki')).closest('tr') as HTMLElement
  await userEvent.click(within(row).getByRole('button', { name: 'Disconnect' }))
  await waitFor(() => expect(calls.some((c) => c.method === 'DELETE' && c.path === '/api/v1/connections/wiki')).toBe(true))
  expect(screen.queryByRole('dialog')).toBeNull()
})

test('the page has two tabs, data sources first, and the second has its own address', async () => {
  renderApp(<Connections />)
  expect(screen.getByRole('heading', { level: 1, name: 'Connections' })).toBeInTheDocument()
  const sourcesTab = await screen.findByRole('tab', { name: 'Data sources' })
  expect(sourcesTab).toHaveAttribute('aria-selected', 'true')
  const table = await screen.findByRole('table', { name: 'Data sources' })
  expect(within(table).getByRole('row', { name: 'wiki' })).toHaveAttribute('data-source', 'wiki')
  await userEvent.click(screen.getByRole('tab', { name: 'Apps and tokens' }))
  expect(await screen.findByRole('heading', { level: 2, name: 'Signed-in apps, 0' })).toBeInTheDocument()
  expect(screen.getByRole('heading', { level: 2, name: 'Tokens, 0' })).toBeInTheDocument()
  expect(screen.queryByRole('table', { name: 'Data sources' })).toBeNull()
})

test('the tokens address opens the second tab', async () => {
  renderApp(<Connections />, { route: '/connections/tokens' })
  expect(await screen.findByRole('tab', { name: 'Apps and tokens' })).toHaveAttribute('aria-selected', 'true')
  expect(await screen.findByRole('heading', { level: 2, name: 'Tokens, 0' })).toBeInTheDocument()
})

test('with connectors off the page is the apps and tokens alone, with no tabs', async () => {
  on = false
  renderApp(<Connections />)
  expect(await screen.findByRole('heading', { level: 2, name: 'Tokens, 0' })).toBeInTheDocument()
  expect(screen.queryByRole('tablist')).toBeNull()
  expect(calls.some((c) => c.path === '/api/v1/connectors')).toBe(false)
})

test('databases and servers with no sign-in are listed with how they are read, and ask for nothing', async () => {
  renderApp(<Connections />)
  const db = await screen.findByRole('row', { name: 'warehouse' })
  expect(db).toHaveTextContent('Postgres database')
  expect(db).toHaveTextContent('Granted by an admin')
  expect(db).toHaveTextContent('1 schema · Open')
  expect(within(db).getAllByText('Ready')[0]).toHaveAttribute('data-state', 'ready')
  // The only button is the name, which opens the details.
  expect(within(db).getAllByRole('button').map((b) => b.textContent)).toEqual(['warehouse'])
  const open = screen.getByRole('row', { name: 'status' })
  expect(open).toHaveTextContent('No sign-in')
  expect(within(open).getAllByRole('button')).toHaveLength(1)
})

test('a database opens what you may read and the grant that names you', async () => {
  renderApp(<Connections />)
  await userEvent.click(await screen.findByRole('button', { name: 'warehouse' }))
  const dialog = await screen.findByRole('dialog', { name: 'warehouse' })
  expect(within(dialog).getByText('Your drops read it with a read-only login an admin set up. Everyone who opens a drop sees the same rows.')).toBeInTheDocument()
  expect(within(dialog).getByRole('list', { name: 'What you may read' })).toHaveTextContent('sales')
  expect(dialog).toHaveTextContent('You1 schema · Open · Any drop')
  // Nothing in it names anyone else.
  expect(dialog).not.toHaveTextContent('me@example.com')
  // Close, as in every source's dialog, whether or not an action sits beside it; the last one is the
  // footer's, after the corner's.
  expect(within(dialog).queryByRole('button', { name: 'Done' })).toBeNull()
  await userEvent.click(within(dialog).getAllByRole('button', { name: 'Close' }).at(-1)!)
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
})

test('a server that asks nobody to sign in opens its tools', async () => {
  renderApp(<Connections />)
  await userEvent.click(await screen.findByRole('button', { name: 'status' }))
  const dialog = await screen.findByRole('dialog', { name: 'status' })
  expect(within(dialog).getByRole('list', { name: 'Tools your drops may call' })).toHaveTextContent('list_incidents')
  expect(within(dialog).queryByText('Your sign-in')).toBeNull()
})

test('a signed-out server\'s details start its sign-in again', async () => {
  list = [{ ...crm, source: 'gh', auth: 'oauth', state: 'needs_reauth' }]
  renderApp(<Connections />)
  await userEvent.click(await screen.findByRole('button', { name: 'gh' }))
  const dialog = await screen.findByRole('dialog', { name: 'gh' })
  expect(within(dialog).getByText('Every tool that says it only reads')).toBeInTheDocument()
  await userEvent.click(within(dialog).getByRole('button', { name: 'Sign in again' }))
  await waitFor(() => expect(assign).toHaveBeenCalledWith('https://login.example.com/authorize?x=1'))
})

test('the filter shows one kind, and offers Needs you only when something does', async () => {
  renderApp(<Connections />)
  await screen.findByRole('row', { name: 'warehouse' })
  const show = screen.getByRole('group', { name: 'Show' })
  expect(within(show).getAllByRole('button').map((b) => b.textContent)).toEqual(['All 4', 'Databases 1', 'MCP servers 3'])
  await userEvent.click(within(show).getByRole('button', { name: 'Databases 1' }))
  const names = within(screen.getByRole('table', { name: 'Data sources' })).getAllByRole('row').slice(1).map((r) => r.getAttribute('data-source'))
  expect(names).toEqual(['warehouse'])
})

test('a connection that needs its sign-in again comes first, and the tab says so', async () => {
  list = [crm, wiki, { ...wiki, source: 'notes', state: 'needs_reauth' }]
  renderApp(<Connections />)
  await screen.findByRole('row', { name: 'notes' })
  expect(await screen.findByRole('tab', { name: 'Data sources, 1 needs you' })).toBeInTheDocument()
  const names = within(screen.getByRole('table', { name: 'Data sources' })).getAllByRole('row').slice(1).map((r) => r.getAttribute('data-source'))
  expect(names).toEqual(['notes', 'crm', 'status', 'warehouse', 'wiki'])
  // The status says the state and the button says what to do, so "Sign in again" shows once.
  const notes = screen.getByRole('row', { name: 'notes' })
  expect(within(notes).getByRole('button', { name: 'Sign in again' })).toBeInTheDocument()
  expect(within(notes).getAllByText('Signed out')[0]).toHaveAttribute('data-state', 'needs_reauth')
  expect(within(notes).getAllByText(/Sign in again/)).toHaveLength(1)
  expect(within(screen.getByRole('group', { name: 'Show' })).getByRole('button', { name: 'Needs you 1' })).toBeInTheDocument()
})

test('with no sources the tab says so in one line', async () => {
  list = []
  others = []
  renderApp(<Connections />)
  expect(await screen.findByText('No data sources yet. An admin connects them.')).toBeInTheDocument()
})

test('when your sign-ins cannot be read, the page says so and ?connect= still starts', async () => {
  connectionsFail = true
  renderApp(<Connections />, { route: '/connections?connect=crm' })
  expect(await screen.findByText(/Your sign-ins could not be loaded/)).toHaveAttribute('role', 'alert')
  expect(await screen.findByRole('dialog', { name: 'Connect to crm' })).toBeInTheDocument()
  expect(screen.getByRole('row', { name: 'warehouse', hidden: true })).toBeInTheDocument()
})

test('an admin a grant also names still reads the source whole', async () => {
  others = [{ ...warehouse, scope: { all: true } }]
  renderApp(<Connections />)
  const db = await screen.findByRole('row', { name: 'warehouse' })
  expect(db).toHaveTextContent('As an admin')
  expect(db).toHaveTextContent('Everything')
})

test('the row opens a dialog, and its own button does not', async () => {
  renderApp(<Connections />)
  const row = await screen.findByRole('row', { name: 'wiki' })
  expect(within(row).getByRole('button', { name: 'wiki' })).toHaveAttribute('aria-haspopup', 'dialog')
  await userEvent.click(within(row).getByRole('button', { name: 'Disconnect' }))
  await waitFor(() => expect(calls.some((c) => c.method === 'DELETE')).toBe(true))
  expect(screen.queryByRole('dialog')).toBeNull()
})

// A source of a kind this version does not know, which a newer server may list during an upgrade,
// is not drawn as a database the member reads whole: it is left out, as the server leaves it out.
test('a source of a kind this version does not know is left out', async () => {
  others = [warehouse, { name: 'vault', kind: 'future' as MemberSource['kind'], driver: 'future' as MemberSource['driver'], scope: { all: false }, grants: [], ...limits }]
  renderApp(<Connections />)
  expect(await screen.findByText('warehouse')).toBeInTheDocument()
  expect(screen.queryByText('vault')).not.toBeInTheDocument()
  expect(screen.queryByText('As an admin')).not.toBeInTheDocument()
})

// An API behind the company's credential: granted as a database is, and it asks the member for nothing.
const github: MemberSource = {
  name: 'github',
  kind: 'http',
  driver: 'http',
  baseUrl: 'https://api.github.com',
  note: 'Issues and pull requests.',
  docs: 'https://docs.github.com/rest',
  scope: { all: false, scope: [{ method: 'GET', path: '/repos/acme/*/issues' }, { method: 'POST', path: '/search' }] },
  grants: [{ kind: 'email', value: 'me@example.com', all: false, scope: [{ method: 'GET', path: '/repos/acme/*/issues' }, { method: 'POST', path: '/search' }], policy: 'open', visibility: 'any' }],
  ...limits,
}

test('an API is listed with its address and the paths its grant admits, and asks for nothing', async () => {
  others = [warehouse, status, github]
  renderApp(<Connections />)
  const row = await screen.findByRole('row', { name: 'github' })
  expect(row).toHaveTextContent('https://api.github.com')
  expect(row).toHaveTextContent('Granted by an admin')
  expect(row).toHaveTextContent('2 paths · Open')
  expect(within(row).getAllByText('Ready')[0]).toHaveAttribute('data-state', 'ready')
  expect(within(row).getAllByRole('button').map((b) => b.textContent)).toEqual(['github'])
})

test('an API opens how drops call it, what you may call, and what the admin wrote', async () => {
  others = [warehouse, github]
  renderApp(<Connections />)
  await userEvent.click(await screen.findByRole('button', { name: 'github' }))
  const dialog = await screen.findByRole('dialog', { name: 'github' })
  expect(within(dialog).getByText('Your drops call it the way an admin set it up. Nobody who opens a drop signs in to it.')).toBeInTheDocument()
  expect(within(dialog).getByText('How your drops call it')).toBeInTheDocument()
  const paths = within(dialog).getByRole('list', { name: 'What you may call' })
  expect(within(paths).getAllByRole('listitem').map((l) => l.textContent)).toEqual(['GET /repos/acme/*/issues', 'POST /search'])
  expect(dialog).toHaveTextContent('You2 paths · Open · Any drop')
  expect(within(dialog).getByText('Issues and pull requests.')).toBeInTheDocument()
  expect(within(dialog).getByRole('link', { name: 'https://docs.github.com/rest' })).toHaveAttribute('href', 'https://docs.github.com/rest')
  expect(within(dialog).queryByRole('button', { name: /Connect|Sign in/ })).toBeNull()
  expect(within(dialog).queryByText('Your sign-in')).toBeNull()
  expect(dialog).not.toHaveTextContent('schema')
})

test('an API with every GET path says so, and the filter offers APIs as a kind', async () => {
  others = [warehouse, { ...github, scope: { all: true }, grants: [{ kind: 'everyone', value: '', all: true, policy: 'open', visibility: 'any' }] }]
  renderApp(<Connections />)
  const row = await screen.findByRole('row', { name: 'github' })
  expect(row).toHaveTextContent('Every GET path · Open')
  const show = screen.getByRole('group', { name: 'Show' })
  expect(within(show).getAllByRole('button').map((b) => b.textContent?.replace(/\s*\d+$/, ''))).toEqual(['All', 'Databases', 'MCP servers', 'APIs'])
  await userEvent.click(within(show).getByRole('button', { name: /APIs/ }))
  expect(screen.getAllByRole('row').slice(1).map((r) => within(r).getAllByRole('button')[0].textContent)).toEqual(['github'])
  await userEvent.click(await screen.findByRole('button', { name: 'github' }))
  expect(within(await screen.findByRole('dialog', { name: 'github' })).getByText('Every path with GET')).toBeInTheDocument()
})

test('the kinds are counted apart: an API is neither a database nor an MCP server', async () => {
  others = [warehouse, status, github]
  renderApp(<Connections />)
  await screen.findByRole('row', { name: 'github' })
  const show = screen.getByRole('group', { name: 'Show' })
  const counts = Object.fromEntries(within(show).getAllByRole('button').map((b) => [b.textContent?.replace(/\s*\d+$/, ''), Number(b.textContent?.match(/\d+$/)?.[0])]))
  expect(counts).toMatchObject({ Databases: 1, 'MCP servers': 3, APIs: 1 })
  await userEvent.click(within(show).getByRole('button', { name: /MCP servers/ }))
  const names = screen.getAllByRole('row').slice(1).map((r) => within(r).getAllByRole('button')[0].textContent)
  expect(names).not.toContain('github')
  expect(names).not.toContain('warehouse')
  expect(names).toContain('status')
})

test('an admin no grant names may call every path with GET, and a POST a grant names', async () => {
  others = [{ ...github, scope: { all: true, scope: [{ method: 'POST', path: '/search' }] }, grants: [] }]
  renderApp(<Connections />)
  const row = await screen.findByRole('row', { name: 'github' })
  expect(row).toHaveTextContent('As an admin')
  expect(row).toHaveTextContent('Every GET path, 1 more')
  await userEvent.click(screen.getByRole('button', { name: 'github' }))
  const dialog = await screen.findByRole('dialog', { name: 'github' })
  expect(within(dialog).getByText('Every path with GET')).toBeInTheDocument()
  expect(within(dialog).getByRole('list', { name: 'What you may call' })).toHaveTextContent('POST /search')
  expect(within(dialog).getByText('No grant names you. As an admin you may call every path with GET.')).toBeInTheDocument()
})

test('a path two grants both name is said once', async () => {
  const twice = [{ method: 'GET' as const, path: '/items' }, { method: 'GET' as const, path: '/items' }, { method: 'POST' as const, path: '/search' }]
  others = [{ ...github, scope: { all: false, scope: twice } }]
  renderApp(<Connections />)
  const row = await screen.findByRole('row', { name: 'github' })
  expect(row).toHaveTextContent('2 paths')
  await userEvent.click(screen.getByRole('button', { name: 'github' }))
  const dialog = await screen.findByRole('dialog', { name: 'github' })
  expect(within(within(dialog).getByRole('list', { name: 'What you may call' })).getAllByRole('listitem').map((l) => l.textContent)).toEqual(['GET /items', 'POST /search'])
})
