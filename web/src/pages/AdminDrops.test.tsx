import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test, vi } from 'vitest'
import { Route, Routes } from 'react-router'
import AdminDrops from './AdminDrops'
import type { AdminUser, Instance, Drop, User } from '../api/types'
import { renderApp } from '../test/render'

afterEach(() => vi.unstubAllGlobals())

const instance = {
  version: 't',
  types: ['site'],
  authProvider: 'oidc',
  baseDomain: 'drop.example.com',
  retention: { default: '7d', presets: ['7d'], maxCustom: '365d', allowForever: true },
  limits: { maxZipBytes: 1, maxFiles: 1, maxFileBytes: 1, maxTotalBytes: 1, maxDropsPerUser: 100, maxLiveBytesPerUser: 0 },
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
  stats: { drops: 1, liveBytes: 2048 },
}
const carol: AdminUser = { ...bob, id: 'CAROL', email: 'carol@example.com', name: 'Carol Berg', stats: { drops: 0, liveBytes: 0 } }
const soon = new Date(Date.now() + 3 * 86_400_000 + 3_600_000).toISOString()
const lunch: Drop = {
  name: null,
  description: null,
  slug: 'lunch',
  type: 'site',
  url: 'https://lunch.drop.example.com',
  owner: { id: 'BOB', email: 'bob@example.com', name: 'Bob' },
  visibility: 'public', role: 'owner',
  social: { likes: 0, comments: 0, likedByMe: false, bookmarkedByMe: false, openChangeRequests: 0 },
  retention: '7d',
  expiresAt: soon,
  currentDeploy: { id: 'D', version: 1, status: 'live', fileCount: 3, totalBytes: 2048, source: 'web', createdAt: '2026-09-20T00:00:00Z' },
  waitingVersion: null,
  createdAt: '2026-09-20T00:00:00Z',
  updatedAt: '2026-09-20T00:00:00Z',
}

function server() {
  const lists: string[] = []
  const transfers: { url: string; body: unknown }[] = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input).replace(/^https?:\/\/[^/]+/, '')
      const method = init?.method ?? 'GET'
      if (url === '/api/v1/instance') return new Response(JSON.stringify(instance))
      if (url === '/api/v1/me') return new Response(JSON.stringify(me))
      if (url === '/api/v1/admin/users') return new Response(JSON.stringify({ items: [bob, carol] }))
      if (url.startsWith('/api/v1/admin/drops') && method === 'GET') {
        lists.push(url)
        return new Response(JSON.stringify({ items: [lunch] }))
      }
      if (url === '/api/v1/admin/drops/lunch/transfer' && method === 'POST') {
        const body = JSON.parse(init?.body as string) as { email: string }
        transfers.push({ url, body })
        return new Response(JSON.stringify({ ...lunch, owner: { id: 'CAROL', email: body.email, name: 'Carol' } }))
      }
      return new Response(JSON.stringify({ title: 'Not found', status: 404 }), { status: 404 })
    }),
  )
  return { lists, transfers }
}

function render() {
  renderApp(
    <Routes>
      <Route path="/admin/drops" element={<AdminDrops />} />
    </Routes>,
    { route: '/admin/drops' },
  )
}

test('lists every drop and sends the filters in the configuration vocabulary', async () => {
  const { lists } = server()
  render()
  const row = await screen.findByRole('row', { name: /lunch/ })
  expect(within(row).getByText('bob@example.com')).toBeInTheDocument()
  expect(within(row).getByText('public')).toBeInTheDocument()
  expect(within(row).getByText('7d')).toBeInTheDocument()
  expect(within(row).getByText('2 kB')).toBeInTheDocument()
  expect(lists[0]).toBe('/api/v1/admin/drops')

  await userEvent.selectOptions(screen.getByLabelText('Expiring'), 'Expiring within 7 days')
  await waitFor(() => expect(lists.at(-1)).toBe('/api/v1/admin/drops?expiring=7d'))
  await userEvent.selectOptions(screen.getByLabelText('Size'), 'Larger than 100MB')
  await waitFor(() => expect(lists.at(-1)).toBe('/api/v1/admin/drops?expiring=7d&larger=100MB'))

  // The owner is typed as an address and sent as the member's id, which is what the route filters by.
  await userEvent.type(screen.getByLabelText('Owner'), 'bob@example.com')
  await waitFor(() => expect(lists.at(-1)).toBe('/api/v1/admin/drops?expiring=7d&larger=100MB&owner=BOB'))

  // An address nobody has is said so, and no listing is asked for in its place.
  const asked = lists.length
  await userEvent.clear(screen.getByLabelText('Owner'))
  await userEvent.type(screen.getByLabelText('Owner'), 'nobody@example.com')
  expect(await screen.findByText('No member has that address.')).toBeInTheDocument()
  expect(screen.queryByRole('row', { name: /lunch/ })).not.toBeInTheDocument()
  await userEvent.clear(screen.getByLabelText('Owner'))

  await userEvent.type(screen.getByLabelText('Search drops'), 'lun')
  await waitFor(() => expect(lists.at(-1)).toBe('/api/v1/admin/drops?expiring=7d&larger=100MB&q=lun'))
  expect(lists.slice(asked).some((u) => u.includes('owner='))).toBe(false)
})

test('transfer posts the address of the new owner for that one drop', async () => {
  const { transfers } = server()
  render()
  const row = await screen.findByRole('row', { name: /lunch/ })
  await userEvent.click(within(row).getByRole('button', { name: 'Transfer lunch' }))
  const dialog = await screen.findByRole('dialog', { name: 'Transfer lunch' })
  await userEvent.type(within(dialog).getByLabelText('Email of the new owner'), 'carol@example.com')
  await userEvent.click(within(dialog).getByRole('button', { name: 'Transfer' }))
  await waitFor(() => expect(transfers).toEqual([{ url: '/api/v1/admin/drops/lunch/transfer', body: { email: 'carol@example.com' } }]))
  await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
})

// The new owner's field suggests members by name or address as it is typed, leaving out the drop's
// owner; the arrows and Enter pick one, which fills in the address.
test('transfer suggests members as the address is typed, without the current owner', async () => {
  const { transfers } = server()
  render()
  const row = await screen.findByRole('row', { name: /lunch/ })
  await userEvent.click(within(row).getByRole('button', { name: 'Transfer lunch' }))
  const dialog = await screen.findByRole('dialog', { name: 'Transfer lunch' })
  const field = within(dialog).getByRole('combobox', { name: 'Email of the new owner' })
  await userEvent.type(field, 'b')
  // "b" is in Bob's name and in Carol Berg's, but Bob owns the drop.
  const options = await within(dialog).findAllByRole('option')
  expect(options.map((o) => o.textContent)).toEqual(['Carol Bergcarol@example.com'])
  await userEvent.keyboard('{ArrowDown}{Enter}')
  expect(field).toHaveValue('carol@example.com')
  expect(within(dialog).queryByRole('option')).not.toBeInTheDocument()
  expect(dialog).toBeInTheDocument()
  await userEvent.click(within(dialog).getByRole('button', { name: 'Transfer' }))
  await waitFor(() => expect(transfers).toEqual([{ url: '/api/v1/admin/drops/lunch/transfer', body: { email: 'carol@example.com' } }]))
})

test('retention and delete are offered on every row, through the dialogs the drops list uses', async () => {
  server()
  render()
  const row = await screen.findByRole('row', { name: /lunch/ })
  await userEvent.click(within(row).getByRole('button', { name: 'Retention for lunch' }))
  expect(await screen.findByRole('dialog', { name: 'Retention for lunch' })).toBeInTheDocument()
  await userEvent.keyboard('{Escape}')
  await userEvent.click(within(await screen.findByRole('row', { name: /lunch/ })).getByRole('button', { name: 'Delete lunch' }))
  expect(await screen.findByRole('dialog', { name: 'Delete lunch' })).toBeInTheDocument()
})

