import { screen } from '@testing-library/react'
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
