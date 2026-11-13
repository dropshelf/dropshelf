import { screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test, vi } from 'vitest'
import CliPanel from './CliPanel'
import { instance as base } from '../../test/fixtures'
import { renderApp } from '../../test/render'

afterEach(() => vi.unstubAllGlobals())

const inst = (oauth: boolean, baseURL = 'https://drop.example.com') => ({ ...base, baseURL, version: 'v1.4.2', mcp: { url: `${baseURL}/mcp`, oauth } })

test('the line for the agent names this instance and is one click to copy', async () => {
  const write = vi.fn().mockResolvedValue(undefined)
  vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText: write } })
  renderApp(<CliPanel instance={inst(true)} />)
  const line = 'Fetch https://drop.example.com/start.md with curl and follow it to set me up on dropshelf.'
  expect(screen.getByText(line)).toBeInTheDocument()
  await userEvent.click(screen.getByRole('button', { name: 'Copy the line for your agent' }))
  expect(write).toHaveBeenCalledWith(line)
  expect(screen.getByText(/approve the sign-in when your browser opens/i)).toBeInTheDocument()
})

test('without OAuth the panel asks for a token typed into the terminal, never a browser sign-in', () => {
  renderApp(<CliPanel instance={inst(false)} />)
  expect(screen.getByRole('link', { name: 'Tokens' })).toHaveAttribute('href', '/tokens')
  expect(screen.getByText(/never into the chat/i)).toBeInTheDocument()
  expect(screen.queryByText(/browser/i)).toBeNull()
})

const unixLine = 'curl -fsSL https://drop.example.com/install.sh | sh'
const windowsLine = 'irm https://drop.example.com/install.ps1 | iex'

/** onSystem makes the browser report a platform, as a Mac, a Windows or a Linux machine does. */
function onSystem(platform: string) {
  vi.stubGlobal('navigator', { ...navigator, platform, userAgentData: undefined, userAgent: platform })
}

test('by hand: one short line per system, from this instance, on tabs that open on the visitor\'s system', async () => {
  onSystem('MacIntel')
  renderApp(<CliPanel instance={inst(true)} />)
  expect(screen.queryByText(unixLine)).toBeNull()
  await userEvent.click(screen.getByRole('button', { name: 'Set it up by hand instead' }))
  expect(screen.getByRole('button', { name: 'Set it up by hand instead' })).toHaveAttribute('aria-expanded', 'true')
  expect(screen.getByRole('tab', { name: 'macOS and Linux' })).toHaveAttribute('aria-selected', 'true')
  expect(screen.getByText(unixLine)).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Copy the macOS and Linux command' })).toHaveTextContent('')
  expect(screen.getByText(/checks it and signs you in/i)).toBeInTheDocument()
  await userEvent.click(screen.getByRole('tab', { name: 'Windows' }))
  expect(screen.getByText(windowsLine)).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Copy the Windows command' })).toHaveTextContent('')
  expect(screen.queryByText(/xattr|tar -x|curl\.exe/)).toBeNull()
  expect(screen.getByRole('link', { name: /v1\.4\.2/ })).toHaveAttribute('href', 'https://github.com/dropshelf/dropshelf/releases/tag/v1.4.2')
  expect(screen.getByText('dropshelf login https://drop.example.com')).toBeInTheDocument()
})

test.each([
  ['Win32', 'Windows'],
  ['Linux x86_64', 'macOS and Linux'],
])('a browser on %s opens the by-hand tabs on %s', async (platform, tab) => {
  onSystem(platform)
  renderApp(<CliPanel instance={inst(true)} />)
  await userEvent.click(screen.getByRole('button', { name: 'Set it up by hand instead' }))
  expect(screen.getByRole('tab', { name: tab })).toHaveAttribute('aria-selected', 'true')
})

test.each(['dev', 'v1.2.3-4-gabc1234', 'v1.2.3-dirty'])('a development build (%s) still gets the short lines, links the releases page, and without OAuth the login takes --token', async (version) => {
  onSystem('MacIntel')
  renderApp(<CliPanel instance={{ ...inst(false), version }} />)
  await userEvent.click(screen.getByRole('button', { name: 'Set it up by hand instead' }))
  expect(screen.getByText(unixLine)).toBeInTheDocument()
  expect(screen.getByRole('link', { name: /releases/i })).toHaveAttribute('href', 'https://github.com/dropshelf/dropshelf/releases')
  expect(screen.getByText('dropshelf login https://drop.example.com --token')).toBeInTheDocument()
})

// From the branch review: the CLI asks for the token, and the line for the agent is read whole.
test('without OAuth the member pastes the token when the login asks for it', () => {
  renderApp(<CliPanel instance={inst(false)} />)
  expect(screen.getByText(/paste the token when it asks, never into the chat/i)).toBeInTheDocument()
})

test('the line for the agent wraps, so it reads whole; commands stay on one line', async () => {
  renderApp(<CliPanel instance={inst(true)} />)
  const line = 'Fetch https://drop.example.com/start.md with curl and follow it to set me up on dropshelf.'
  expect(screen.getByText(line).closest('pre')).toHaveClass('whitespace-pre-wrap')
  await userEvent.click(screen.getByRole('button', { name: 'Set it up by hand instead' }))
  expect(screen.getByText('dropshelf login https://drop.example.com').closest('pre')).not.toHaveClass('whitespace-pre-wrap')
})

test("the line for the agent is copied with an icon button, not a sentence-long one", () => {
  renderApp(<CliPanel instance={inst(true)} />)
  expect(screen.getByRole('button', { name: 'Copy the line for your agent' })).toHaveTextContent('')
})
