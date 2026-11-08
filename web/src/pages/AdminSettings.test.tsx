import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test, vi } from 'vitest'
import { Route, Routes } from 'react-router'
import AdminSettings from './AdminSettings'
import type { Settings, User } from '../api/types'
import { renderApp } from '../test/render'

afterEach(() => vi.unstubAllGlobals())

const me: User = { id: 'ADMIN', email: 'admin@example.com', name: 'Admin', admin: true, bio: '', avatarUrl: null }
const config = 'listen: :8080\nauth:\n  oidc:\n    clientSecret: <redacted>\n'

function server(settings: Settings) {
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input).replace(/^https?:\/\/[^/]+/, '')
      if (url === '/api/v1/me') return new Response(JSON.stringify(me))
      if (url === '/api/v1/admin/settings') return new Response(JSON.stringify(settings))
      return new Response(JSON.stringify({ title: 'Not found', status: 404 }), { status: 404 })
    }),
  )
}

function render() {
  renderApp(
    <Routes>
      <Route path="/admin/settings" element={<AdminSettings />} />
    </Routes>,
    { route: '/admin/settings' },
  )
}

test('shows the version, the reaper run as a relative time and the configuration as it is', async () => {
  const ran = new Date(Date.now() - 5 * 60_000)
  server({ config, version: 'v1.4.0', reaperLastRun: ran.toISOString() })
  render()
  expect(await screen.findByText('v1.4.0')).toBeInTheDocument()
  const when = screen.getByText('5 minutes ago')
  // The absolute time is one hover away, for a reader matching this against a log line.
  expect(when).toHaveAttribute('title', ran.toISOString())
  const pre = document.querySelector('pre')
  expect(pre).not.toBeNull()
  // As YAML, whitespace and all: indentation is the structure.
  expect(pre?.textContent).toBe(config)
  expect(screen.getByRole('button', { name: 'Copy configuration' })).toBeInTheDocument()
})

test('a reaper that has not run yet says so rather than showing a time', async () => {
  server({ config, version: 'v1.4.0', reaperLastRun: null })
  render()
  expect(await screen.findByText(/has not run yet/)).toBeInTheDocument()
})

test('says the configuration is read only and where it changes, with an outline of its sections', async () => {
  server({ config, version: 'v1.4.0', reaperLastRun: null })
  render()
  expect(await screen.findByText('Read only')).toBeInTheDocument()
  expect(screen.getByText(/edit the configuration file or the environment, then restart the server/)).toBeInTheDocument()
  const outline = screen.getByRole('list', { name: 'Sections of the configuration' })
  expect(within(outline).getAllByRole('button').map((b) => b.textContent)).toEqual(['listen1', 'auth2'])
  expect(screen.queryByRole('textbox')).not.toBeInTheDocument()
})

test('the outline scrolls the code block to its section, measured from the block itself', async () => {
  server({ config, version: 'v1.4.0', reaperLastRun: null })
  render()
  const outline = await screen.findByRole('list', { name: 'Sections of the configuration' })
  const pre = document.querySelector('pre') as HTMLPreElement
  // jsdom lays nothing out, so the layout is given: the block sits 600px down the page with 12px of
  // top padding, and the auth line, its child, 32px from its top.
  pre.style.paddingTop = '12px'
  Object.defineProperty(pre, 'offsetTop', { value: 600 })
  Object.defineProperty(pre.querySelector('[data-line="1"]') as HTMLElement, 'offsetTop', { value: 32 })
  await userEvent.click(within(outline).getByRole('button', { name: /auth/ }))
  expect(pre.scrollTop).toBe(20)
  expect(within(outline).getByRole('button', { name: /auth/ })).toHaveAttribute('aria-current', 'true')
})
