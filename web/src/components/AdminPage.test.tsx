import { screen } from '@testing-library/react'
import { afterEach, expect, test, vi } from 'vitest'
import { Route, Routes } from 'react-router'
import AdminPage from './AdminPage'
import type { Instance, User } from '../api/types'
import { admin, instance as baseInstance, me } from '../test/fixtures'
import { renderApp } from '../test/render'

afterEach(() => vi.unstubAllGlobals())

function server(caller: User, inst: Instance = baseInstance) {
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input).replace(/^https?:\/\/[^/]+/, '')
      if (url === '/api/v1/me') return new Response(JSON.stringify(caller))
      if (url === '/api/v1/instance') return new Response(JSON.stringify(inst))
      return new Response(JSON.stringify({ title: 'Not found', status: 404 }), { status: 404 })
    }),
  )
}

function render() {
  renderApp(
    <Routes>
      <Route path="/admin/users" element={<AdminPage title="Users">{() => <p>Panel body</p>}</AdminPage>} />
    </Routes>,
    { route: '/admin/users' },
  )
}

test('shows the instance version at the foot of the admin panel', async () => {
  server(admin, { ...baseInstance, version: 'v1.4.0' })
  render()
  const ver = await screen.findByText('v1.4.0')
  expect(ver.closest('footer')).toHaveTextContent('dropshelf v1.4.0')
})

test('omits the version footer when the instance answer has no version', async () => {
  server(admin, { ...baseInstance, version: '', platform: { ...baseInstance.platform, connectors: { enabled: true } } })
  render()
  // Connectors only appears once /api/v1/instance has resolved and rendered.
  expect(await screen.findByRole('link', { name: 'Connectors' })).toBeInTheDocument()
  expect(document.querySelector('footer')).toBeNull()
})

test('does not show the admin panel or version to a non-admin', async () => {
  server(me, { ...baseInstance, version: 'v1.4.0' })
  render()
  expect(await screen.findByRole('heading', { name: 'Page not found' })).toBeInTheDocument()
  expect(screen.queryByText('v1.4.0')).not.toBeInTheDocument()
})
