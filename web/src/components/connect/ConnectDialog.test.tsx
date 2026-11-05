import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test, vi } from 'vitest'
import ConnectDialog from './ConnectDialog'
import { instance as base } from '../../test/fixtures'
import { renderApp } from '../../test/render'

afterEach(() => vi.unstubAllGlobals())

const instance = (oauth: boolean) => ({ ...base, mcp: { url: 'https://drop.example.com/mcp', oauth } })

function mount(oauth: boolean) {
  const onOpenChange = vi.fn()
  renderApp(<ConnectDialog open onOpenChange={onOpenChange} instance={instance(oauth)} />)
  return { onOpenChange, dialog: screen.getByRole('dialog', { name: 'Connect an agent to DropShelf' }) }
}

test('Claude Code is a paste and a sign-in, with this instance’s address filled in', () => {
  const { dialog } = mount(true)
  expect(within(dialog).getByText('claude mcp add --transport http -s user dropshelf https://drop.example.com/mcp')).toBeInTheDocument()
  expect(within(dialog).getByText('claude mcp login dropshelf')).toBeInTheDocument()
  expect(within(dialog).getByRole('tab', { name: 'Claude Code' })).toHaveAttribute('aria-selected', 'true')
  expect(within(dialog).getByText(/Needs authentication/)).toBeInTheDocument()
  expect(within(dialog).queryByText(/Authorization: Bearer YOUR_TOKEN/)).not.toBeInTheDocument()
})

test('the clients are a vertical tablist and each Codex surface gets its own steps', async () => {
  const { dialog } = mount(true)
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
  const { dialog } = mount(false)
  expect(within(dialog).getByText(/claude mcp add .* --header "Authorization: Bearer YOUR_TOKEN"/)).toBeInTheDocument()
  expect(within(dialog).queryByText('claude mcp login dropshelf')).not.toBeInTheDocument()
  expect(within(dialog).getAllByRole('link', { name: 'Tokens' })[0]).toHaveAttribute('href', '/tokens')
  await userEvent.click(within(dialog).getByRole('tab', { name: 'Codex CLI' }))
  expect(within(dialog).getByText('codex mcp add dropshelf --url https://drop.example.com/mcp --bearer-token-env-var DROPSHELF_TOKEN')).toBeInTheDocument()
})

test('a command and the MCP address are one click to copy', async () => {
  const writeText = vi.fn(async () => {})
  vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText } })
  const { dialog } = mount(true)
  await userEvent.click(within(dialog).getByRole('button', { name: 'Copy the add command' }))
  expect(writeText).toHaveBeenCalledWith('claude mcp add --transport http -s user dropshelf https://drop.example.com/mcp')
  await userEvent.click(within(dialog).getByRole('button', { name: 'Copy the MCP address' }))
  expect(writeText).toHaveBeenCalledWith('https://drop.example.com/mcp')
})

test('following a link inside the dialog closes it, so the page is not left under a modal', async () => {
  const { onOpenChange, dialog } = mount(false)
  await userEvent.click(within(dialog).getAllByRole('link', { name: 'Tokens' })[0])
  expect(onOpenChange).toHaveBeenCalledWith(false)
})

// Two columns (the clients, then numbered steps with a command each) need the widest dialog: at
// the large size the command block was a few characters wide.
test('the dialog is the extra-wide size, so a command fits beside the client list', () => {
  const { dialog } = mount(true)
  expect(dialog).toHaveClass('w-[56rem]')
})
