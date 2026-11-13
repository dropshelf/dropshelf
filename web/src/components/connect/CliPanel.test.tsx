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

test('by hand: one line per system that downloads and unpacks this release, then the login command', async () => {
  renderApp(<CliPanel instance={inst(true)} />)
  const unix = `P=$(uname -s | tr A-Z a-z)_$(uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/'); mkdir -p ~/.local/bin && curl -fsSL "https://github.com/dropshelf/dropshelf/releases/download/v1.4.2/dropshelf_v1.4.2_$P.tar.gz" | tar -xz -C ~/.local/bin --strip-components=1 "dropshelf_v1.4.2_$P/dropshelf"`
  const windows = 'curl.exe -fsSLo dropshelf.zip https://github.com/dropshelf/dropshelf/releases/download/v1.4.2/dropshelf_v1.4.2_windows_amd64.zip; tar -xf dropshelf.zip --strip-components=1 dropshelf_v1.4.2_windows_amd64/dropshelf.exe'
  expect(screen.queryByText(unix)).toBeNull()
  await userEvent.click(screen.getByRole('button', { name: 'Set it up by hand instead' }))
  expect(screen.getByRole('button', { name: 'Set it up by hand instead' })).toHaveAttribute('aria-expanded', 'true')
  expect(screen.getByText(unix)).toBeInTheDocument()
  expect(screen.getByText(windows)).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Copy the macOS and Linux command' })).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Copy the Windows command' })).toBeInTheDocument()
  expect(screen.queryByText(/xattr/)).toBeNull()
  expect(screen.getByRole('link', { name: /v1\.4\.2/ })).toHaveAttribute('href', 'https://github.com/dropshelf/dropshelf/releases/tag/v1.4.2')
  expect(screen.getByText('dropshelf login https://drop.example.com')).toBeInTheDocument()
})

test.each(['dev', 'v1.2.3-4-gabc1234', 'v1.2.3-dirty'])('a development build (%s) links the releases page, and without OAuth the login takes --token', async (version) => {
  renderApp(<CliPanel instance={{ ...inst(false), version }} />)
  await userEvent.click(screen.getByRole('button', { name: 'Set it up by hand instead' }))
  expect(screen.getByRole('link', { name: /releases/i })).toHaveAttribute('href', 'https://github.com/dropshelf/dropshelf/releases')
  expect(screen.queryByText(/curl -fsSL|curl\.exe/)).toBeNull()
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
