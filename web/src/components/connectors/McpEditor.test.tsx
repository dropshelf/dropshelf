import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import type { ConnectorSource } from '../../api/types'
import { registerSlot } from '../../lib/extend'
import { renderApp } from '../../test/render'
import McpEditor from './McpEditor'

const source = {
  id: 'S1', name: 'crm', kind: 'mcp', driver: 'mcp',
  config: { url: 'https://mcp.example.com/mcp', auth: 'token', allow: 'listed', tools: ['notes', 'whoami'], drops: 'any', access: 'shared' },
} as unknown as ConnectorSource

// What an extension adds to an MCP server's rules: a control over the access the source saves.
registerSlot('source.mcp.rules', ({ access, onAccess }: { access: string; onAccess: (v: string) => void }) => (
  <button type="button" onClick={() => onAccess('viewer')}>
    Access: {access}
  </button>
))

let patched: unknown[]
const saved = vi.fn()

beforeEach(() => {
  patched = []
  saved.mockClear()
  vi.stubGlobal(
    'fetch',
    vi.fn((_input: RequestInfo | URL, init?: RequestInit) => {
      if (init?.method === 'PATCH') {
        patched.push(JSON.parse(String(init.body)))
        return Promise.resolve(new Response(JSON.stringify({ source: source })))
      }
      return Promise.resolve(
        new Response(
          JSON.stringify({
            ok: true,
            tools: [
              { name: 'whoami', description: 'Who you are.', readOnly: true, writes: false },
              // Chosen while it said nothing about itself; it now says it writes.
              { name: 'notes', description: 'Notes.', readOnly: false, writes: true },
              { name: 'create_note', description: 'Adds a note.', readOnly: false, writes: true },
            ],
          }),
        ),
      )
    }),
  )
})
afterEach(() => vi.unstubAllGlobals())

const config = () => (patched[0] as { config: { allow: string; tools: string[]; url: string; access: string } }).config

test('a tool that writes cannot be chosen, and one already chosen can still be removed', async () => {
  renderApp(<McpEditor source={source} tab="tools" onSaved={saved} />)
  const tools = await screen.findByRole('list', { name: 'Tools' })
  const box = (name: string) => within(tools.querySelector(`li[data-tool="${name}"]`) as HTMLElement).getByRole('checkbox')
  expect(box('whoami')).toBeChecked()
  expect(box('create_note')).toBeDisabled()
  expect(box('notes')).toBeChecked()
  expect(box('notes')).toBeEnabled()
})

test('a source takes every read-only tool unless the admin chooses to list them', async () => {
  const open = { ...source, config: { ...(source.config as object), allow: 'readonly', tools: [] } } as unknown as ConnectorSource
  renderApp(<McpEditor source={open} tab="tools" onSaved={saved} />)
  const every = await screen.findByRole('radio', { name: 'Read-only tools' })
  expect(every).toBeChecked()
  // Nothing to connect for and nothing to tick.
  expect(screen.queryByRole('list', { name: 'Tools' })).toBeNull()
  await userEvent.click(screen.getByRole('radio', { name: 'Chosen tools' }))
  const tools = await screen.findByRole('list', { name: 'Tools' })
  await userEvent.click(within(tools.querySelector('li[data-tool="whoami"]') as HTMLElement).getByRole('checkbox'))
  await userEvent.click(screen.getByRole('button', { name: 'Save' }))
  await waitFor(() => expect(patched).toHaveLength(1))
  expect(config()).toMatchObject({ allow: 'listed', tools: ['whoami'] })
})

test('going back to every read-only tool saves no list', async () => {
  renderApp(<McpEditor source={source} tab="tools" onSaved={saved} />)
  await userEvent.click(await screen.findByRole('radio', { name: 'Read-only tools' }))
  await userEvent.click(screen.getByRole('button', { name: 'Save' }))
  await waitFor(() => expect(patched).toHaveLength(1))
  expect(config()).toMatchObject({ allow: 'readonly', tools: [] })
})

test('all tools saves no list and says that tools that write are included', async () => {
  renderApp(<McpEditor source={source} tab="tools" onSaved={saved} />)
  const all = await screen.findByRole('radio', { name: 'All tools' })
  expect(all).not.toBeChecked()
  await userEvent.click(all)
  expect(all).toHaveAccessibleDescription('Includes tools that write.')
  expect(screen.queryByRole('list', { name: 'Tools' })).toBeNull()
  await userEvent.click(screen.getByRole('button', { name: 'Save' }))
  await waitFor(() => expect(patched).toHaveLength(1))
  expect(config()).toMatchObject({ allow: 'all', tools: [] })
})

test('a source that takes all tools opens on that choice', async () => {
  const all = { ...source, config: { ...(source.config as object), allow: 'all', tools: [] } } as unknown as ConnectorSource
  renderApp(<McpEditor source={all} tab="tools" onSaved={saved} />)
  expect(await screen.findByRole('radio', { name: 'All tools' })).toBeChecked()
  expect(screen.getByRole('radio', { name: 'Read-only tools' })).not.toBeChecked()
})

test('Save tells the page, and a plain save has nothing to add', async () => {
  renderApp(<McpEditor source={source} tab="tools" onSaved={saved} />)
  await userEvent.click(await screen.findByRole('button', { name: 'Save' }))
  await waitFor(() => expect(saved).toHaveBeenCalledWith(undefined))
})

test('another address forgets the members and the tools, and the save says what members now do', async () => {
  renderApp(<McpEditor source={source} tab="connection" onSaved={saved} />)
  const address = await screen.findByLabelText('Address')
  await userEvent.clear(address)
  await userEvent.type(address, 'https://other.example.com/mcp')
  expect(screen.getByText(/forgets every member's connection to crm/)).toBeInTheDocument()
  await userEvent.click(screen.getByRole('button', { name: 'Save' }))
  await waitFor(() => expect(saved).toHaveBeenCalledWith('Every member connects again, and you choose its tools again.'))
  expect(config()).toMatchObject({ url: 'https://other.example.com/mcp', tools: [] })
})

test('what an extension adds to the rules is on the Connection tab, and what it sets is saved', async () => {
  renderApp(<McpEditor source={source} tab="connection" onSaved={saved} />)
  await userEvent.click(await screen.findByRole('button', { name: 'Access: shared' }))
  await userEvent.click(screen.getByRole('button', { name: 'Save' }))
  await waitFor(() => expect(patched).toHaveLength(1))
  expect(config()).toMatchObject({ access: 'viewer' })
})

test('the tabs it has no part in show nothing of it', () => {
  renderApp(<McpEditor source={source} tab="members" onSaved={saved} />)
  expect(screen.queryByRole('button', { name: 'Save' })).toBeNull()
  expect(screen.queryByRole('radio')).toBeNull()
})
