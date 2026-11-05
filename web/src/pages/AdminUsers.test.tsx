import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test, vi } from 'vitest'
import { Route, Routes } from 'react-router'
import AdminUsers from './AdminUsers'
import type { AdminUser, Instance, User } from '../api/types'
import { renderApp } from '../test/render'

afterEach(() => vi.unstubAllGlobals())

const instance = {
  version: 't',
  types: ['site'],
  authProvider: 'oidc',
  baseDomain: 'drop.example.com',
  retention: { default: '7d', presets: ['7d'], maxCustom: '365d', allowForever: true },
  limits: { maxZipBytes: 1, maxFiles: 1, maxFileBytes: 1, maxTotalBytes: 1, maxDropsPerUser: 100, maxLiveBytesPerUser: 5 * 2 ** 30 },
  tokens: { defaultTTL: '90d', maxTTL: '365d' },
  deploy: { keepHistory: 5 },
  visibility: { allowPrivate: true },
  social: { maxCommentBytes: 4096 },
  profiles: { maxAvatarBytes: 1, maxBioBytes: 1 },
  platform: { connectors: { enabled: false }, db: { enabled: false }, files: { enabled: false } },
  mcp: { url: 'https://drop.example.com/mcp', oauth: true },
  features: ['connectors'],
} satisfies Instance
const me: User = { id: 'ADMIN', email: 'admin@example.com', name: 'Admin', admin: true, bio: '', avatarUrl: null }
const bob: AdminUser = {
  id: 'BOB',
  email: 'bob@example.com',
  name: 'Bob',
  admin: false,
  disabledAt: null,
  createdAt: '2026-01-01T00:00:00Z',
  lastLoginAt: '2026-09-01T00:00:00Z',
  stats: { drops: 3, liveBytes: 1536 },
}
const carol: AdminUser = { ...bob, id: 'CAROL', email: 'carol@example.com', name: 'Carol', stats: { drops: 0, liveBytes: 0 } }
// The signed-in admin is in the listing, as they are on a real instance, so the check that their own
// row offers no Disable has a row to fail on.
const self: AdminUser = { ...bob, id: 'ADMIN', email: 'admin@example.com', name: 'Admin', admin: true, stats: { drops: 0, liveBytes: 0 } }

function server(caller: User = me, opts: { transferFailsAfter?: number } = {}) {
  const patches: unknown[] = []
  const transfers: { url: string; body: unknown }[] = []
  const calls: string[] = []
  let users = [self, bob, carol]
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input).replace(/^https?:\/\/[^/]+/, '')
      const method = init?.method ?? 'GET'
      calls.push(`${method} ${url}`)
      if (url === '/api/v1/instance') return new Response(JSON.stringify(instance))
      if (url === '/api/v1/me') return new Response(JSON.stringify(caller))
      if (url === '/api/v1/admin/users' && method === 'GET') return new Response(JSON.stringify({ items: users }))
      if (url === '/api/v1/admin/users/BOB' && method === 'PATCH') {
        const body = JSON.parse(init?.body as string) as { disabled?: boolean }
        patches.push(body)
        const was = users[1]
        const disabledAt = body.disabled === undefined ? was.disabledAt : body.disabled ? '2026-09-25T00:00:00Z' : null
        users = [self, { ...was, disabledAt }, carol]
        return new Response(JSON.stringify(users[1]))
      }
      if (url === '/api/v1/admin/users/BOB/transfer' && method === 'POST') {
        transfers.push({ url, body: JSON.parse(init?.body as string) })
        // As the route does: one drop at a time, and a failure partway answers with the error after
        // the drops before it have already moved.
        const n = opts.transferFailsAfter
        if (n !== undefined) {
          users = [self, { ...bob, stats: { drops: 3 - n, liveBytes: 512 } }, { ...carol, stats: { drops: n, liveBytes: 1024 } }]
          return new Response(JSON.stringify({ title: 'Service unavailable', status: 503, detail: 'The store could not be reached.' }), { status: 503 })
        }
        return new Response(JSON.stringify({ moved: ['lunch', 'notes', 'deck'] }))
      }
      return new Response(JSON.stringify({ title: 'Not found', status: 404 }), { status: 404 })
    }),
  )
  // setBob changes Bob's row behind the screen, as another admin's write would.
  const setBob = (change: Partial<AdminUser>) => {
    users = [self, { ...users[1], ...change }, carol]
  }
  return { patches, transfers, calls, setBob }
}

function render() {
  renderApp(
    <Routes>
      <Route path="/admin/users" element={<AdminUsers />} />
    </Routes>,
    { route: '/admin/users' },
  )
}

const bobRow = () => screen.findByRole('row', { name: /bob@example.com/ })

test('lists members with live drops and bytes, disables one and re-enables them', async () => {
  const { patches } = server()
  render()
  const row = await bobRow()
  expect(within(row).getByText('3')).toBeInTheDocument()
  // Decimal, as every other size on the dashboard is.
  expect(within(row).getByText('1.5 kB')).toBeInTheDocument()
  expect(within(row).getByText('Active')).toBeInTheDocument()
  // The admin looking at the list is in it, and their own row never offers to disable them.
  const own = await screen.findByRole('row', { name: /admin@example.com/ })
  expect(within(own).getByText('Active')).toBeInTheDocument()
  expect(within(own).queryByRole('button', { name: 'Disable admin@example.com' })).not.toBeInTheDocument()

  await userEvent.click(within(row).getByRole('button', { name: 'Disable bob@example.com' }))
  const confirm = await screen.findByRole('dialog', { name: 'Disable bob@example.com' })
  expect(within(confirm).getByText(/re-enable them from Admin/)).toBeInTheDocument()
  await userEvent.click(within(confirm).getByRole('button', { name: 'Disable bob@example.com' }))
  await waitFor(() => expect(patches[0]).toEqual({ disabled: true }))
  expect(await within(await bobRow()).findByText('Disabled')).toBeInTheDocument()
  expect(screen.getByRole('status')).toHaveTextContent('bob@example.com is disabled.')

  // Re-enabling needs no confirmation: it takes nothing away from anyone.
  await userEvent.click(within(await bobRow()).getByRole('button', { name: 'Enable bob@example.com' }))
  await waitFor(() => expect(patches[1]).toEqual({ disabled: false }))
  expect(await within(await bobRow()).findByText('Active')).toBeInTheDocument()
})

test('transfer all resolves the address to a member and moves everything to them', async () => {
  const { transfers } = server()
  render()
  await userEvent.click(within(await bobRow()).getByRole('button', { name: 'Transfer all drops of bob@example.com' }))
  const dialog = await screen.findByRole('dialog', { name: 'Transfer all drops of bob@example.com' })

  // An address nobody has is refused here, before anything is sent.
  await userEvent.type(within(dialog).getByLabelText('Email of the new owner'), 'nobody@example.com')
  await userEvent.click(within(dialog).getByRole('button', { name: 'Transfer' }))
  expect(await within(dialog).findByRole('alert')).toHaveTextContent('No member has that address.')
  expect(transfers).toHaveLength(0)

  await userEvent.clear(within(dialog).getByLabelText('Email of the new owner'))
  await userEvent.type(within(dialog).getByLabelText('Email of the new owner'), 'Carol@Example.com')
  await userEvent.click(within(dialog).getByRole('button', { name: 'Transfer' }))
  await waitFor(() => expect(transfers).toEqual([{ url: '/api/v1/admin/users/BOB/transfer', body: { to: 'CAROL' } }]))
  expect(await screen.findByRole('status')).toHaveTextContent('Moved 3 drops from bob@example.com to carol@example.com.')
})

test('a transfer that fails partway still refreshes the counts, and shows why it stopped', async () => {
  server(me, { transferFailsAfter: 2 })
  render()
  await userEvent.click(within(await bobRow()).getByRole('button', { name: 'Transfer all drops of bob@example.com' }))
  const dialog = await screen.findByRole('dialog', { name: 'Transfer all drops of bob@example.com' })
  await userEvent.type(within(dialog).getByLabelText('Email of the new owner'), 'carol@example.com')
  await userEvent.click(within(dialog).getByRole('button', { name: 'Transfer' }))
  expect(await within(dialog).findByRole('alert')).toHaveTextContent('The store could not be reached.')

  // Two drops moved before the refusal, and the listing behind the dialog says so already.
  await userEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }))
  await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
  expect(within(await bobRow()).getByText('1')).toBeInTheDocument()
  expect(within(await bobRow()).getByText('512 B')).toBeInTheDocument()
  const carolRow = await screen.findByRole('row', { name: /carol@example.com/ })
  expect(within(carolRow).getByText('2')).toBeInTheDocument()
  expect(within(carolRow).getByText('1 kB')).toBeInTheDocument()
})

test('a member who is not an admin gets the page that is not there, and no admin request is made', async () => {
  const { calls } = server({ ...me, id: 'BOB', email: 'bob@example.com', admin: false })
  render()
  expect(await screen.findByText(/Nothing here/)).toBeInTheDocument()
  expect(calls.filter((c) => c.includes('/api/v1/admin/'))).toEqual([])
})
