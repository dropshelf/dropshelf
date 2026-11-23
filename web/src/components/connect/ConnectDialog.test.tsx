import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test, vi } from 'vitest'
import ConnectDialog from './ConnectDialog'
import { instance as base } from '../../test/fixtures'
import { renderApp } from '../../test/render'

afterEach(() => {
  vi.unstubAllGlobals()
  localStorage.clear()
})

const instance = (oauth: boolean) => ({ ...base, mcp: { url: 'https://drop.example.com/mcp', oauth } })

/** serveTokens answers the tokens listing, which the dialog's foot reads; nothing else is served. */
function serveTokens(items: unknown[] = []) {
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL) => {
      if (String(input).endsWith('/api/v1/tokens')) return new Response(JSON.stringify({ items }))
      return new Response('{}', { status: 404 })
    }),
  )
}

/** mount opens the dialog; via is the tab remembered from an earlier visit, if any. */
function mount(oauth: boolean, via?: 'cli' | 'mcp' | 'manual') {
  if (via) localStorage.setItem('od.connect.via', JSON.stringify(via))
  const onOpenChange = vi.fn()
  renderApp(<ConnectDialog open onOpenChange={onOpenChange} instance={instance(oauth)} />)
  return { onOpenChange, dialog: screen.getByRole('dialog', { name: 'Connect your agent' }) }
}

test('the dialog names itself in a few words, under an iris tile, wide enough for a command on one or two lines', () => {
  serveTokens()
  const { dialog } = mount(true)
  expect(screen.getByText('Your coding agent can deploy and share drops for you.')).toBeInTheDocument()
  expect(dialog).toHaveClass('w-[35rem]')
  expect(dialog.querySelector('.bg-ai-soft')).not.toBeNull()
})

test('three tabs, the CLI first and marked fastest, and it is the one open', () => {
  serveTokens()
  const { dialog } = mount(true)
  const tabs = within(dialog).getByRole('tablist', { name: 'How your agent connects' })
  const names = within(tabs).getAllByRole('tab').map((t) => t.textContent)
  expect(names).toEqual(['CLIFastest', 'MCP', 'CLI (manual)'])
  expect(within(tabs).getByRole('tab', { name: 'CLI, Fastest' })).toHaveAttribute('aria-selected', 'true')
  expect(within(dialog).getByText(/start\.md/)).toBeInTheDocument()
})

test('the chosen tab is remembered, and an old or foreign value opens on the CLI', async () => {
  serveTokens()
  const { dialog } = mount(true)
  await userEvent.click(within(dialog).getByRole('tab', { name: 'MCP' }))
  expect(localStorage.getItem('od.connect.via')).toBe('"mcp"')
})

test.each(['"web"', '42', '{not json'])('a stored %s opens on the CLI', (stored) => {
  serveTokens()
  localStorage.setItem('od.connect.via', stored)
  const { dialog } = mount(true)
  expect(within(dialog).getByRole('tab', { name: 'CLI, Fastest' })).toHaveAttribute('aria-selected', 'true')
})

test('arrow keys move between the tabs', async () => {
  serveTokens()
  const { dialog } = mount(true)
  within(dialog).getByRole('tab', { name: 'CLI, Fastest' }).focus()
  await userEvent.keyboard('{ArrowRight}')
  expect(within(dialog).getByRole('tab', { name: 'MCP' })).toHaveAttribute('aria-selected', 'true')
})

test('MCP: the client is one dropdown, and Claude Code is Add and Sign in with this address', async () => {
  serveTokens()
  const { dialog } = mount(true, 'mcp')
  const client = within(dialog).getByRole('combobox', { name: 'Your client' })
  expect([...client.querySelectorAll('option')].map((o) => o.textContent)).toEqual(['Claude Code', 'Codex CLI', 'Codex app', 'Other'])
  expect(within(dialog).getByText('claude mcp add --transport http -s user dropshelf https://drop.example.com/mcp')).toBeInTheDocument()
  expect(within(dialog).getByText('claude mcp login dropshelf')).toBeInTheDocument()
  await userEvent.selectOptions(client, 'codex-cli')
  expect(within(dialog).getByText('codex mcp add dropshelf --url https://drop.example.com/mcp')).toBeInTheDocument()
  expect(within(dialog).getByText('codex mcp login dropshelf')).toBeInTheDocument()
  await userEvent.selectOptions(client, 'codex-app')
  expect(within(dialog).getByText(/then Authenticate/)).toBeInTheDocument()
  await userEvent.selectOptions(client, 'other')
  expect(within(dialog).getByText('https://drop.example.com/mcp')).toBeInTheDocument()
})

test('without OAuth, every MCP client is told to use a token', async () => {
  serveTokens()
  const { dialog } = mount(false, 'mcp')
  expect(within(dialog).getByText(/claude mcp add .* --header "Authorization: Bearer YOUR_TOKEN"/)).toBeInTheDocument()
  expect(within(dialog).queryByText('claude mcp login dropshelf')).not.toBeInTheDocument()
  expect(within(dialog).getAllByRole('link', { name: 'Connections' })[0]).toHaveAttribute('href', '/connections/tokens')
  await userEvent.selectOptions(within(dialog).getByRole('combobox', { name: 'Your client' }), 'codex-cli')
  expect(within(dialog).getByText('codex mcp add dropshelf --url https://drop.example.com/mcp --bearer-token-env-var DROPSHELF_TOKEN')).toBeInTheDocument()
})

test('every command is in the same box, with a Copy named for what it copies', async () => {
  const writeText = vi.fn(async () => {})
  serveTokens()
  vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText } })
  const { dialog } = mount(true, 'mcp')
  const add = within(dialog).getByRole('button', { name: 'Copy the add command' })
  expect(add).toHaveTextContent('Copy')
  await userEvent.click(add)
  expect(writeText).toHaveBeenCalledWith('claude mcp add --transport http -s user dropshelf https://drop.example.com/mcp')
  await userEvent.click(within(dialog).getByRole('tab', { name: 'CLI (manual)' }))
  expect(within(dialog).getByRole('combobox', { name: 'Your system' })).toBeInTheDocument()
  for (const b of within(dialog).getAllByRole('button', { name: /^Copy the/ })) expect(b).toHaveTextContent('Copy')
})

test('the foot lists the sign-ins with when each was last used, and Manage goes to Connections', async () => {
  const hour = 3_600_000
  serveTokens([
    { id: 't1', name: 'Claude Code', prefix: 'od_', createdAt: '', expiresAt: '', lastUsedAt: new Date(Date.now() - 2 * hour).toISOString(), oauth: { client: 'Claude Code', renewsUntil: '' } },
    { id: 't2', name: 'dropshelf CLI', prefix: 'od_', createdAt: '', expiresAt: '', lastUsedAt: null, oauth: { client: 'dropshelf CLI', renewsUntil: '' } },
    { id: 't3', name: 'CI', prefix: 'od_', createdAt: '', expiresAt: '', lastUsedAt: new Date().toISOString() },
  ])
  const { dialog, onOpenChange } = mount(true)
  const list = await within(dialog).findByRole('list', { name: 'Signed in' })
  const rows = within(list).getAllByRole('listitem')
  expect(rows.map((r) => r.textContent)).toEqual(['Claude Code · active 2 hours ago', 'dropshelf CLI · not used yet'])
  expect(within(dialog).queryByText(/CI/)).toBeNull()
  const manage = within(dialog).getByRole('link', { name: 'Manage' })
  expect(manage).toHaveAttribute('href', '/connections/tokens')
  await userEvent.click(manage)
  expect(onOpenChange).toHaveBeenCalledWith(false)
})

test('with no sign-ins the dialog has no foot', async () => {
  serveTokens([])
  const { dialog } = mount(true)
  await new Promise((r) => setTimeout(r, 20))
  expect(within(dialog).queryByRole('list', { name: 'Signed in' })).toBeNull()
  expect(within(dialog).queryByRole('link', { name: 'Manage' })).toBeNull()
})

test('following a link inside a tab closes the dialog, so the page is not left under a modal', async () => {
  serveTokens()
  const { onOpenChange, dialog } = mount(false, 'mcp')
  await userEvent.click(within(dialog).getAllByRole('link', { name: 'Connections' })[0])
  expect(onOpenChange).toHaveBeenCalledWith(false)
})
