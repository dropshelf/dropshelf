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

/** mount opens the dialog; via is the choice remembered from an earlier visit, if any. */
function mount(oauth: boolean, via?: 'cli' | 'mcp') {
  if (via) localStorage.setItem('od.connect.via', JSON.stringify(via))
  const onOpenChange = vi.fn()
  renderApp(<ConnectDialog open onOpenChange={onOpenChange} instance={instance(oauth)} />)
  return { onOpenChange, dialog: screen.getByRole('dialog', { name: 'Connect an agent to DropShelf' }) }
}

test('Claude Code is a paste and a sign-in, with this instance’s address filled in', () => {
  const { dialog } = mount(true, 'mcp')
  expect(within(dialog).getByText('claude mcp add --transport http -s user dropshelf https://drop.example.com/mcp')).toBeInTheDocument()
  expect(within(dialog).getByText('claude mcp login dropshelf')).toBeInTheDocument()
  expect(within(dialog).getByRole('tab', { name: 'Claude Code' })).toHaveAttribute('aria-selected', 'true')
  expect(within(dialog).getByText(/Needs authentication/)).toBeInTheDocument()
  expect(within(dialog).queryByText(/Authorization: Bearer YOUR_TOKEN/)).not.toBeInTheDocument()
})

test('the clients are a vertical tablist and each Codex surface gets its own steps', async () => {
  const { dialog } = mount(true, 'mcp')
  const tabs = within(dialog).getByRole('tablist', { name: 'Your agent' })
  expect(['Claude Code', 'Codex app', 'Codex CLI', 'Other clients'].map((name) => within(tabs).getByRole('tab', { name }))).toHaveLength(4)
  expect(tabs).toHaveAttribute('aria-orientation', 'vertical')
  await userEvent.click(within(tabs).getByRole('tab', { name: 'Codex CLI' }))
  expect(within(dialog).getByText('codex mcp add dropshelf --url https://drop.example.com/mcp')).toBeInTheDocument()
  expect(within(dialog).getByText('codex mcp login dropshelf')).toBeInTheDocument()
  expect(within(dialog).getByText(/does not ask on its own/)).toBeInTheDocument()
  await userEvent.click(within(tabs).getByRole('tab', { name: 'Codex app' }))
  expect(within(dialog).getByText('Authenticate')).toBeInTheDocument()
})

test('without OAuth, every client is told to use a token', async () => {
  const { dialog } = mount(false, 'mcp')
  expect(within(dialog).getByText(/claude mcp add .* --header "Authorization: Bearer YOUR_TOKEN"/)).toBeInTheDocument()
  expect(within(dialog).queryByText('claude mcp login dropshelf')).not.toBeInTheDocument()
  expect(within(dialog).getAllByRole('link', { name: 'Tokens' })[0]).toHaveAttribute('href', '/tokens')
  await userEvent.click(within(dialog).getByRole('tab', { name: 'Codex CLI' }))
  expect(within(dialog).getByText('codex mcp add dropshelf --url https://drop.example.com/mcp --bearer-token-env-var DROPSHELF_TOKEN')).toBeInTheDocument()
})

test('a command and the MCP address are one click to copy', async () => {
  const writeText = vi.fn(async () => {})
  vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText } })
  const { dialog } = mount(true, 'mcp')
  await userEvent.click(within(dialog).getByRole('button', { name: 'Copy the add command' }))
  expect(writeText).toHaveBeenCalledWith('claude mcp add --transport http -s user dropshelf https://drop.example.com/mcp')
  await userEvent.click(within(dialog).getByRole('button', { name: 'Copy the MCP address' }))
  expect(writeText).toHaveBeenCalledWith('https://drop.example.com/mcp')
})

test('following a link inside the dialog closes it, so the page is not left under a modal', async () => {
  const { onOpenChange, dialog } = mount(false, 'mcp')
  await userEvent.click(within(dialog).getAllByRole('link', { name: 'Tokens' })[0])
  expect(onOpenChange).toHaveBeenCalledWith(false)
})

// Two columns (the clients, then numbered steps with a command each) need the widest dialog: at
// the large size the command block was a few characters wide.
test('the dialog is the extra-wide size, so a command fits beside the client list', () => {
  const { dialog } = mount(true, 'mcp')
  expect(dialog).toHaveClass('w-[56rem]')
})

test('the dialog asks how the agent should use dropshelf, the CLI first', () => {
  const { dialog } = mount(true)
  const group = within(dialog).getByRole('radiogroup', { name: 'How should your agent use dropshelf?' })
  expect(within(group).getByRole('radio', { name: 'The dropshelf CLI' })).toBeChecked()
  expect(within(group).getByRole('radio', { name: 'MCP' })).not.toBeChecked()
  expect(within(dialog).queryByRole('tablist', { name: 'Your agent' })).toBeNull()
  expect(screen.queryByRole('button', { name: 'Copy the MCP address' })).toBeNull()
})

test("choosing MCP shows today's clients and the address, and the choice is remembered", async () => {
  const { dialog } = mount(true)
  await userEvent.click(within(dialog).getByRole('radio', { name: 'MCP' }))
  expect(within(dialog).getByRole('tablist', { name: 'Your agent' })).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Copy the MCP address' })).toBeInTheDocument()
  expect(within(dialog).queryByText(/start\.md/)).toBeNull()
  expect(localStorage.getItem('od.connect.via')).toBe('"mcp"')
})

test('arrow keys move between the two choices', async () => {
  const { dialog } = mount(true)
  within(dialog).getByRole('radio', { name: 'The dropshelf CLI' }).focus()
  await userEvent.keyboard('{ArrowRight}')
  expect(within(dialog).getByRole('radio', { name: 'MCP' })).toBeChecked()
})

test.each(['"web"', '42', '{not json'])('a stored %s opens on the CLI', (stored) => {
  localStorage.setItem('od.connect.via', stored)
  const { dialog } = mount(true)
  expect(within(dialog).getByRole('radio', { name: 'The dropshelf CLI' })).toBeChecked()
})

test('the description names agents in general', () => {
  mount(true)
  expect(screen.getByText('Use dropshelf from your coding agent: it can list, deploy, publish and share your drops for you.')).toBeInTheDocument()
})

test('each choice carries its advantage as a badge, and the hint says who it is for', () => {
  const { dialog } = mount(true)
  const cli = within(dialog).getByRole('radio', { name: 'The dropshelf CLI' })
  const mcp = within(dialog).getByRole('radio', { name: 'MCP' })
  expect(within(dialog).getByText('Fastest')).toBeInTheDocument()
  expect(within(dialog).getByText('Nothing to install')).toBeInTheDocument()
  expect(within(dialog).getByText('For any agent with a terminal.')).toBeInTheDocument()
  expect(within(dialog).getByText('For Claude Code, Codex and other MCP clients.')).toBeInTheDocument()
  expect(cli).toHaveAccessibleDescription('Fastest. For any agent with a terminal.')
  expect(mcp).toHaveAccessibleDescription('Nothing to install. For Claude Code, Codex and other MCP clients.')
})

test('every copy button in the dialog is an icon, named for what it copies', async () => {
  const { dialog } = mount(true, 'mcp')
  const tabs = within(dialog).getByRole('tablist', { name: 'Your agent' })
  for (const client of ['Claude Code', 'Codex app', 'Codex CLI', 'Other clients']) {
    await userEvent.click(within(tabs).getByRole('tab', { name: client }))
    // The footer's address is shown as it is, with its own copy icon beside it.
    for (const b of within(dialog).getAllByRole('button', { name: /^Copy (?!the MCP address)/ })) expect(b).toHaveTextContent('')
  }
  await userEvent.click(within(dialog).getByRole('radio', { name: 'The dropshelf CLI' }))
  await userEvent.click(within(dialog).getByRole('button', { name: 'Set it up by hand instead' }))
  const copies = within(dialog).getAllByRole('button', { name: /^Copy/ })
  expect(copies.length).toBeGreaterThanOrEqual(3)
  for (const b of copies) expect(b).toHaveTextContent('')
})
