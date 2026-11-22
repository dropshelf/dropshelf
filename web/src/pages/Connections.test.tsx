import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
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

let list: Connection[]
let calls: { method: string; path: string; body: unknown }[]
const assign = vi.fn()

beforeEach(() => {
  list = [crm, wiki]
  calls = []
  vi.stubGlobal('location', { ...window.location, assign })
  vi.stubGlobal(
    'fetch',
    vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
      const path = new URL(String(input), 'http://x').pathname
      const method = init?.method ?? 'GET'
      calls.push({ method, path, body: init?.body ? JSON.parse(String(init.body)) : undefined })
      if (path === '/api/v1/instance') return Promise.resolve(new Response(JSON.stringify(instance)))
      if (path === '/api/v1/tokens') return Promise.resolve(new Response(JSON.stringify({ items: [] })))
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

test('one page holds the servers, the signed-in apps and the tokens, each with its count', async () => {
  renderApp(<Connections />)
  expect(screen.getByRole('heading', { level: 1, name: 'Connections' })).toBeInTheDocument()
  expect(await screen.findByRole('heading', { level: 2, name: 'MCP servers, 2' })).toBeInTheDocument()
  expect(await screen.findByRole('heading', { level: 2, name: 'Signed-in apps, 0' })).toBeInTheDocument()
  expect(screen.getByRole('heading', { level: 2, name: 'Tokens, 0' })).toBeInTheDocument()
  const table = screen.getByRole('table', { name: 'MCP servers, 2' })
  expect(within(table).getByRole('row', { name: 'wiki' })).toHaveAttribute('data-connection', 'wiki')
})

test('a connection that needs its sign-in again comes first', async () => {
  list = [crm, wiki, { ...wiki, source: 'notes', state: 'needs_reauth' }]
  renderApp(<Connections />)
  await screen.findByRole('row', { name: 'notes' })
  const names = within(screen.getByRole('table', { name: 'MCP servers, 3' })).getAllByRole('row').slice(1).map((r) => r.getAttribute('data-connection'))
  expect(names).toEqual(['notes', 'crm', 'wiki'])
  // The status says the state and the button says what to do, so "Sign in again" shows once.
  const notes = screen.getByRole('row', { name: 'notes' })
  expect(within(notes).getByRole('button', { name: 'Sign in again' })).toBeInTheDocument()
  expect(within(notes).getAllByText('Signed out')[0]).toHaveAttribute('data-state', 'needs_reauth')
  expect(within(notes).getAllByText(/Sign in again/)).toHaveLength(1)
})

test('with no servers the section says so in one line', async () => {
  list = []
  renderApp(<Connections />)
  expect(await screen.findByText('No MCP servers yet. An admin adds them.')).toBeInTheDocument()
})
