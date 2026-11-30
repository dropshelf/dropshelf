import { screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test, vi } from 'vitest'
import { CliTab, ManualTab } from './CliPanel'
import { instance as base } from '../../test/fixtures'
import { renderApp } from '../../test/render'

afterEach(() => vi.unstubAllGlobals())

const inst = (oauth: boolean, baseURL = 'https://drop.example.com') => ({ ...base, baseURL, version: 'v1.4.2', mcp: { url: `${baseURL}/mcp`, oauth } })
const line = 'Set me up on dropshelf: curl https://drop.example.com/start.md and follow it.'

test('the line for the agent names this instance, says what it does, and is one click to copy', async () => {
  const write = vi.fn().mockResolvedValue(undefined)
  vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText: write } })
  renderApp(<CliTab instance={inst(true)} />)
  expect(screen.getByText(line)).toBeInTheDocument()
  expect(screen.getByText('Paste the line below into Claude Code, Codex or any agent with a terminal.', { exact: false })).toBeInTheDocument()
  // What the line does is its own line, under the instruction.
  expect(screen.getByText('It installs the CLI and signs you in.')).toHaveClass('block')
  expect(screen.getByText(/Your browser opens to approve/)).toBeInTheDocument()
  const copy = screen.getByRole('button', { name: 'Copy the line for your agent' })
  expect(copy).toHaveTextContent('Copy')
  await userEvent.click(copy)
  expect(write).toHaveBeenCalledWith(line)
  expect(screen.getByRole('button', { name: 'Copied' })).toHaveTextContent('Copied')
})

test('without OAuth the tab asks for a token typed into the terminal, never a browser sign-in', () => {
  renderApp(<CliTab instance={inst(false)} />)
  expect(screen.getByRole('link', { name: 'Connections' })).toHaveAttribute('href', '/connections/tokens')
  expect(screen.getByText(/paste the token there, never into the chat/i)).toBeInTheDocument()
  expect(screen.queryByText(/browser/i)).toBeNull()
})

test('on an instance that connects company data, the manual tab says how to connect the data sources', () => {
  const on = { ...inst(true), platform: { ...base.platform, connectors: { enabled: true } } }
  // The agent's tab stays one line and its result: the agent offers the data sources itself.
  const { unmount } = renderApp(<CliTab instance={on} />)
  expect(screen.queryByText(/data sources/)).toBeNull()
  unmount()
  renderApp(<ManualTab instance={on} />)
  expect(screen.getByText('dropshelf sources')).toBeInTheDocument()
  expect(screen.getByText('dropshelf connections connect <source>')).toBeInTheDocument()
})

test('with connectors off, neither tab mentions data sources', () => {
  const off = { ...inst(true), platform: { ...base.platform, connectors: { enabled: false } } }
  const { unmount } = renderApp(<CliTab instance={off} />)
  expect(screen.queryByText(/data sources/)).toBeNull()
  unmount()
  renderApp(<ManualTab instance={off} />)
  expect(screen.queryByText('dropshelf sources')).toBeNull()
})

const unixLine = 'curl -fsSL https://drop.example.com/install.sh | sh'
const windowsLine = 'irm https://drop.example.com/install.ps1 | iex'

/** onSystem makes the browser report a platform, as a Mac, a Windows or a Linux machine does. */
function onSystem(platform: string) {
  vi.stubGlobal('navigator', { ...navigator, platform, userAgentData: undefined, userAgent: platform })
}

test('by hand: install and sign in from this instance, the system a dropdown that opens on the visitor\'s', async () => {
  onSystem('MacIntel')
  renderApp(<ManualTab instance={inst(true)} />)
  const system = screen.getByRole('combobox', { name: 'Your system' })
  expect(system).toHaveValue('unix')
  expect(screen.getByText(unixLine)).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Copy the install command' })).toHaveTextContent('Copy')
  expect(screen.getByText('dropshelf login https://drop.example.com')).toBeInTheDocument()
  await userEvent.selectOptions(system, 'windows')
  expect(screen.getByText(windowsLine)).toBeInTheDocument()
  expect(screen.getByText(/In PowerShell/)).toBeInTheDocument()
})

test.each([
  ['Win32', 'windows'],
  ['Linux x86_64', 'unix'],
])('a browser on %s opens the system dropdown on %s', (platform, value) => {
  onSystem(platform)
  renderApp(<ManualTab instance={inst(true)} />)
  expect(screen.getByRole('combobox', { name: 'Your system' })).toHaveValue(value)
})

test('without OAuth the login takes --token and says to paste it when asked', () => {
  onSystem('MacIntel')
  renderApp(<ManualTab instance={inst(false)} />)
  expect(screen.getByText('dropshelf login https://drop.example.com --token')).toBeInTheDocument()
  expect(screen.getByText('Paste your token when it asks.')).toBeInTheDocument()
})

test('a shell command shows a $ that is not part of what is copied', async () => {
  const write = vi.fn().mockResolvedValue(undefined)
  vi.stubGlobal('navigator', { ...navigator, platform: 'MacIntel', userAgentData: undefined, userAgent: 'MacIntel', clipboard: { writeText: write } })
  renderApp(<ManualTab instance={inst(true)} />)
  await userEvent.click(screen.getByRole('button', { name: 'Copy the install command' }))
  expect(write).toHaveBeenCalledWith(unixLine)
})
