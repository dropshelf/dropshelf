import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { Route, Routes, useLocation } from 'react-router'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { renderApp } from '../../test/render'
import McpAddPanel from './McpAddPanel'

type Step = { id: string; state: string; detail: string }
type Probe = { steps: Step[]; auth: string; issuer: string; registersClients: boolean }
const step = (id: string, state: string, detail = '') => ({ id, state, detail })
const found: Probe = { steps: [step('connect', 'ok', 'It answers, and asks members to sign in'), step('signin', 'ok', 'Members sign in at https://login.example.com'), step('provider', 'ok', 'It registers dropshelf by itself')], auth: 'oauth', issuer: 'https://login.example.com', registersClients: true }
const dead: Probe = { steps: [step('connect', 'failed', "Couldn't reach this address"), step('signin', 'skipped', 'Skipped'), step('provider', 'skipped', 'Skipped')], auth: '', issuer: '', registersClients: false }

let probe: Probe
let probed: string[]
let created: unknown[]

beforeEach(() => {
  probe = found
  probed = []
  created = []
  vi.stubGlobal(
    'fetch',
    vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
      const path = new URL(String(input), 'http://x').pathname
      const body = init?.body ? JSON.parse(String(init.body)) : undefined
      if (path === '/api/v1/admin/connectors/probe') {
        probed.push(body.url)
        return Promise.resolve(new Response(JSON.stringify(probe)))
      }
      if (path === '/api/v1/admin/connectors' && init?.method === 'POST') {
        created.push(body)
        return Promise.resolve(new Response(JSON.stringify({ id: 'S1', name: body.name }), { status: 201 }))
      }
      return Promise.resolve(new Response(JSON.stringify({ title: 'Not found', status: 404 }), { status: 404 }))
    }),
  )
})
afterEach(() => vi.unstubAllGlobals())

async function fill(url = 'https://mcp.example.com/mcp') {
  renderApp(<McpAddPanel />)
  const dialog = await screen.findByRole('dialog', { name: 'Add MCP server' })
  await userEvent.type(within(dialog).getByLabelText('Name'), 'tickets')
  await userEvent.type(within(dialog).getByLabelText('Address'), url)
  return dialog
}

test('it asks for a name and an address, and nothing else', async () => {
  renderApp(<McpAddPanel />)
  const dialog = await screen.findByRole('dialog', { name: 'Add MCP server' })
  expect(within(dialog).getAllByRole('textbox')).toHaveLength(2)
  expect(within(dialog).queryByRole('list', { name: 'Server check' })).toBeNull()
  expect(probed).toEqual([])
})

test('a server that signs members in and registers clients needs nothing more', async () => {
  const dialog = await fill()
  const steps = await within(dialog).findByRole('list', { name: 'Server check' })
  await waitFor(() => expect(within(steps).getByText('It registers dropshelf by itself')).toBeInTheDocument())
  expect(steps).toHaveTextContent('Connecting to the server')
  expect(steps).toHaveTextContent('Looking up sign-in settings')
  expect(steps).toHaveTextContent('Checking the sign-in provider')
  expect(probed.at(-1)).toBe('https://mcp.example.com/mcp')
  expect(within(dialog).queryByLabelText('Client id')).toBeNull()
  await userEvent.click(within(dialog).getByRole('button', { name: 'Add source' }))
  await waitFor(() => expect(created).toHaveLength(1))
  expect(created[0]).toEqual({ name: 'tickets', driver: 'mcp', config: { url: 'https://mcp.example.com/mcp', auth: 'oauth', allow: 'readonly', tools: [], drops: 'any' } })
})

test('a sign-in server that registers no clients asks for a client id, and saves where it signs in', async () => {
  probe = { ...found, registersClients: false, steps: [found.steps[0], found.steps[1], step('provider', 'ok', 'It does not register clients, so you enter a client id')] }
  const dialog = await fill()
  const id = await within(dialog).findByLabelText('Client id')
  expect(dialog).toHaveTextContent('/api/v1/connections/callback')
  expect(within(dialog).getByRole('button', { name: 'Add source' })).toBeDisabled()
  await userEvent.type(id, 'dropshelf-client')
  await userEvent.type(within(dialog).getByLabelText('Client secret'), 's3cret')
  await userEvent.click(within(dialog).getByRole('button', { name: 'Add source' }))
  await waitFor(() => expect(created).toHaveLength(1))
  expect(created[0]).toEqual({
    name: 'tickets', driver: 'mcp', secret: 's3cret',
    config: { url: 'https://mcp.example.com/mcp', auth: 'oauth', allow: 'readonly', tools: [], drops: 'any', oauthClientId: 'dropshelf-client', oauthIssuer: 'https://login.example.com' },
  })
})

test('a server that describes no sign-in becomes one members paste a token for', async () => {
  probe = { steps: [found.steps[0], step('signin', 'none', 'None found, so each member pastes a token'), step('provider', 'skipped', 'Skipped')], auth: 'token', issuer: '', registersClients: false }
  const dialog = await fill()
  await within(dialog).findByText('None found, so each member pastes a token')
  await userEvent.click(within(dialog).getByRole('button', { name: 'Add source' }))
  await waitFor(() => expect(created).toHaveLength(1))
  expect((created[0] as { config: { auth: string } }).config.auth).toBe('token')
})

test('when nothing answers it says so, and Continue anyway opens the fields by hand', async () => {
  probe = dead
  const dialog = await fill()
  expect(await within(dialog).findByRole('alert')).toHaveTextContent('No MCP server answered at this address. Check it for typos before continuing.')
  expect(within(dialog).queryByRole('button', { name: 'Add source' })).toBeNull()
  await userEvent.click(within(dialog).getByRole('button', { name: 'Continue anyway' }))
  // Continuing opens the fields. It does not add the source by itself.
  await new Promise((r) => setTimeout(r, 50))
  expect(created).toEqual([])
  expect(screen.getByRole('dialog', { name: 'Add MCP server' })).toBeInTheDocument()
  // By hand, the check and its message step aside for the fields, with a way back to it.
  expect(within(dialog).queryByRole('list', { name: 'Server check' })).toBeNull()
  expect(within(dialog).queryByText(/No MCP server answered/)).toBeNull()
  expect(dialog).toHaveTextContent('You are setting this source up by hand')
  await userEvent.click(within(dialog).getByRole('button', { name: 'Check the server again' }))
  expect(within(dialog).getByRole('list', { name: 'Server check' })).toBeInTheDocument()
  await userEvent.click(within(dialog).getByRole('button', { name: 'Continue anyway' }))
  await userEvent.selectOptions(within(dialog).getByLabelText('How members sign in'), 'token')
  await userEvent.click(within(dialog).getByRole('button', { name: 'Add source' }))
  await waitFor(() => expect(created).toHaveLength(1))
  expect((created[0] as { config: { auth: string } }).config.auth).toBe('token')
})

test('half an address is not checked', async () => {
  await fill('https://')
  await new Promise((r) => setTimeout(r, 700))
  expect(probed).toEqual([])
})

test('what was typed for one address is not saved for another', async () => {
  probe = { ...found, registersClients: false }
  const dialog = await fill('https://old.example.com/mcp')
  await userEvent.type(await within(dialog).findByLabelText('Client id'), 'old-client')
  await userEvent.type(within(dialog).getByLabelText('Client secret'), 'old-secret')
  probe = found
  const address = within(dialog).getByLabelText('Address')
  await userEvent.clear(address)
  await userEvent.type(address, 'https://new.example.com/mcp')
  await waitFor(() => expect(probed.at(-1)).toBe('https://new.example.com/mcp'))
  await waitFor(() => expect(within(dialog).queryByLabelText('Client id')).toBeNull())
  await userEvent.click(within(dialog).getByRole('button', { name: 'Add source' }))
  await waitFor(() => expect(created).toHaveLength(1))
  expect(created[0]).toEqual({ name: 'tickets', driver: 'mcp', config: { url: 'https://new.example.com/mcp', auth: 'oauth', allow: 'readonly', tools: [], drops: 'any' } })
})

test('correcting the address after Continue anyway goes back to what the check finds', async () => {
  probe = dead
  const dialog = await fill('https://typo.example.com/mcp')
  await userEvent.click(await within(dialog).findByRole('button', { name: 'Continue anyway' }))
  expect(within(dialog).getByLabelText('How members sign in')).toBeInTheDocument()
  probe = { steps: [found.steps[0], step('signin', 'none', 'None found, so each member pastes a token'), step('provider', 'skipped', 'Skipped')], auth: 'token', issuer: '', registersClients: false }
  const address = within(dialog).getByLabelText('Address')
  await userEvent.clear(address)
  await userEvent.type(address, 'https://right.example.com/mcp')
  await waitFor(() => expect(within(dialog).queryByLabelText('How members sign in')).toBeNull())
  await within(dialog).findByText('None found, so each member pastes a token')
  await waitFor(() => expect(within(dialog).getByRole('button', { name: 'Add source' })).toBeEnabled())
  await userEvent.click(within(dialog).getByRole('button', { name: 'Add source' }))
  await waitFor(() => expect(created).toHaveLength(1))
  expect((created[0] as { config: { auth: string } }).config.auth).toBe('token')
})

test('a host inside the network with one name is an address, and half of one says what is missing', async () => {
  const dialog = await fill('https://tickets/mcp')
  await waitFor(() => expect(probed.at(-1)).toBe('https://tickets/mcp'))
  const address = within(dialog).getByLabelText('Address')
  await userEvent.clear(address)
  await userEvent.type(address, 'tickets.example.com/mcp')
  expect(dialog).toHaveTextContent('Start the address with https://')
})

test('the check waits for the typing to stop', async () => {
  await fill('https://mcp.example.com/mcp')
  await waitFor(() => expect(probed.length).toBeGreaterThan(0))
  expect(probed).toEqual(['https://mcp.example.com/mcp'])
})

test('a server that asks nobody to sign in is added as one, and says nobody connects', async () => {
  probe = { steps: [step('connect', 'ok', 'It answers without asking anyone to sign in'), step('signin', 'none', 'None found, and the server asks for none'), step('provider', 'skipped', 'Skipped')], auth: 'none', issuer: '', registersClients: false }
  const dialog = await fill()
  await within(dialog).findByText('None found, and the server asks for none')
  expect(dialog).toHaveTextContent('Nobody signs in to this server')
  await waitFor(() => expect(within(dialog).getByRole('button', { name: 'Add source' })).toBeEnabled())
  await userEvent.click(within(dialog).getByRole('button', { name: 'Add source' }))
  await waitFor(() => expect(created).toHaveLength(1))
  expect((created[0] as { config: { auth: string } }).config.auth).toBe('none')
})

test('it says which tools drops may call, since nobody is asked to choose', async () => {
  const dialog = await fill()
  await within(dialog).findByText('It registers dropshelf by itself')
  expect(dialog).toHaveTextContent('Drops may call every tool that says it only reads')
})

test('a server none of whose tools says it only reads is said to need its tools chosen', async () => {
  probe = { steps: [step('connect', 'ok', 'It answers without asking anyone to sign in'), step('signin', 'none', 'None found, and the server asks for none'), step('provider', 'skipped', 'Skipped')], auth: 'none', issuer: '', registersClients: false, tools: { offered: 3, readOnly: 0 } } as Probe
  const dialog = await fill()
  expect(await within(dialog).findByText(/None of its 3 tools says that it only reads/)).toBeInTheDocument()
  expect(dialog).not.toHaveTextContent('Drops may call every tool that says it only reads')
})

function Landed() {
  return <p>at {useLocation().pathname}</p>
}

test('after adding, it lands on the new server\'s Tools tab, where the next step is', async () => {
  renderApp(
    <Routes>
      <Route path="/" element={<McpAddPanel />} />
      <Route path="*" element={<Landed />} />
    </Routes>,
  )
  const dialog = await screen.findByRole('dialog', { name: 'Add MCP server' })
  await userEvent.type(within(dialog).getByLabelText('Name'), 'tickets')
  await userEvent.type(within(dialog).getByLabelText('Address'), 'https://mcp.example.com/mcp')
  await waitFor(() => expect(within(dialog).getByRole('button', { name: 'Add source' })).toBeEnabled())
  await userEvent.click(within(dialog).getByRole('button', { name: 'Add source' }))
  expect(await screen.findByText('at /admin/connectors/sources/tickets/tools')).toBeInTheDocument()
})
