import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test, vi } from 'vitest'
import SitesList from './SitesList'
import { renderApp } from '../test/render'

afterEach(() => vi.unstubAllGlobals())

const me = { id: 'A', email: 'alice@example.com', name: 'Alice', admin: false, bio: '', avatarUrl: null }
const admin = { ...me, id: 'ADMIN', admin: true }
const soon = new Date(Date.now() + 3 * 3600_000).toISOString()
const site = (slug: string, ownerId = 'A') => ({
  slug,
  url: `https://${slug}.drop.example.com`,
  owner: { id: ownerId, email: `${ownerId.toLowerCase()}@example.com`, name: ownerId },
  social: { likes: 0, comments: 0, likedByMe: false, bookmarkedByMe: false },
  retention: '7d',
  expiresAt: soon,
  currentDeploy: { id: 'D', version: 1, status: 'live', fileCount: 3, totalBytes: 2048, source: 'web', createdAt: new Date().toISOString() },
  createdAt: '',
  updatedAt: new Date().toISOString(),
})

// The instance answer is here because the retention dialog this list owns reads it. Everything else
// is a page of sites, keyed by the three parameters the list can send.
const instance = {
  version: 't',
  authProvider: 'none',
  baseDomain: 'drop.example.com',
  retention: { default: '7d', presets: ['1d', '7d', '30d'], maxCustom: '365d', allowPinned: true },
  limits: { maxZipBytes: 1, maxFiles: 1, maxFileBytes: 1, maxTotalBytes: 1, maxSitesPerUser: 0 },
  tokens: { defaultTTL: '90d', maxTTL: '365d' },
  deploy: { keepHistory: 5 },
  social: { maxCommentBytes: 4096 },
  profiles: { maxAvatarBytes: 2097152, maxBioBytes: 1024 },
}

function stubSites(pages: Record<string, unknown>) {
  const calls: string[] = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)
      calls.push(url.replace(/^https?:\/\/[^/]+/, ''))
      if (url.includes('/api/v1/instance')) return new Response(JSON.stringify(instance))
      const q = new URL(url, 'http://x').searchParams
      const key = [q.get('all') ?? '', q.get('q') ?? '', q.get('cursor') ?? ''].join('|')
      return new Response(JSON.stringify(pages[key] ?? { items: [] }))
    }),
  )
  return calls
}

test('lists sites with expiry, actions, search and load more', async () => {
  const calls = stubSites({
    '||': { items: [site('lunch'), site('other', 'B')], nextCursor: 'c2' },
    '||c2': { items: [site('third')] },
    '|lun|': { items: [site('lunch')] },
  })
  renderApp(<SitesList all={false} me={me} />)
  const rows = await screen.findAllByRole('row')
  expect(rows).toHaveLength(3) // header + 2
  const lunch = within(rows[1])
  expect(lunch.getByRole('link', { name: 'lunch.drop.example.com' })).toHaveAttribute('target', '_blank')
  expect(lunch.getByText('Expires in 3 hours')).toBeInTheDocument()
  expect(lunch.getByText('3 files')).toBeInTheDocument()
  // Every row action names its object, so ten rows are ten distinct controls to a screen reader.
  expect(lunch.getByRole('link', { name: 'Update lunch' })).toHaveAttribute('href', '/sites/lunch/update')
  expect(lunch.getByRole('link', { name: 'Details of lunch' })).toHaveAttribute('href', '/sites/lunch')
  expect(lunch.getByRole('button', { name: 'Retention for lunch' })).toBeInTheDocument()
  expect(lunch.getByRole('button', { name: 'Delete lunch' })).toBeInTheDocument()
  const other = within(rows[2])
  expect(other.queryByRole('button', { name: 'Delete other' })).not.toBeInTheDocument()
  // The page behind Details withholds what only a manager may do, so the link itself is offered on
  // every row and not only on the reader's own.
  expect(other.getByRole('link', { name: 'Details of other' })).toHaveAttribute('href', '/sites/other')

  await userEvent.click(screen.getByRole('button', { name: 'Load more' }))
  expect(await screen.findByText('third.drop.example.com')).toBeInTheDocument()
  expect(calls).toContain('/api/v1/sites?cursor=c2')

  await userEvent.type(screen.getByRole('searchbox', { name: /search/i }), 'lun')
  await vi.waitFor(() => expect(calls).toContain('/api/v1/sites?q=lun'))
  await vi.waitFor(() => expect(screen.queryByText('other.drop.example.com')).not.toBeInTheDocument())
})

test('empty state explains a drop site', async () => {
  stubSites({})
  renderApp(<SitesList all={false} me={me} />)
  expect(await screen.findByText(/no sites yet/i)).toBeInTheDocument()
})

// A site whose only deploy failed has no current deploy either, so the row cannot say the site is
// publishing: it says there is nothing serving yet and leaves the reader to look.
test('a site with no deploy serving says only that', async () => {
  stubSites({ '||': { items: [{ ...site('empty'), currentDeploy: null }] } })
  renderApp(<SitesList all={false} me={me} />)
  const rows = await screen.findAllByRole('row')
  expect(within(rows[1]).getByText(/no deploy serving yet/i)).toBeInTheDocument()
  expect(within(rows[1]).queryByText(/publishing/i)).not.toBeInTheDocument()
})

test('admins see the owner column and can disable another user', async () => {
  stubSites({ 'true||': { items: [site('lunch', 'B'), site('mine', 'ADMIN')] } })
  renderApp(<SitesList all={true} me={admin} />)
  const rows = await screen.findAllByRole('row')
  expect(within(rows[0]).getByRole('columnheader', { name: 'Owner' })).toBeInTheDocument()
  // The owner is a link to their profile, so an admin reading everyone's sites can get to the member.
  expect(within(rows[1]).getByRole('link', { name: 'b@example.com' })).toHaveAttribute('href', '/users/B')
  expect(within(rows[1]).getByRole('button', { name: 'Disable user b@example.com' })).toBeInTheDocument()
  expect(within(rows[2]).queryByRole('button', { name: /disable user/i })).not.toBeInTheDocument()
  expect(within(rows[1]).getByRole('button', { name: 'Delete lunch' })).toBeInTheDocument()
})

// The accessibility constraint the whole plan is written under: a dialog traps focus while it is up
// and gives it back to whatever opened it. Nothing else on this branch has a dialog to assert it on.
test('a dialog opened from a row traps focus and hands it back on Escape', async () => {
  stubSites({ '||': { items: [site('lunch')] } })
  renderApp(<SitesList all={false} me={me} />)
  const open = await screen.findByRole('button', { name: 'Retention for lunch' })
  await userEvent.click(open)
  const dialog = await screen.findByRole('dialog', { name: /retention for lunch/i })
  expect(dialog).toContainElement(document.activeElement as HTMLElement)

  // The trapping half of the constraint. Enough presses each way to walk past the panel's last
  // control and wrap, so a Tab that reached the search box or the row behind the dialog fails here.
  // The visited set is what keeps that from passing vacuously: the focus has to be moving.
  const visited = new Set<Element | null>()
  for (let i = 0; i < 12; i++) {
    await userEvent.tab()
    expect(dialog).toContainElement(document.activeElement as HTMLElement)
    visited.add(document.activeElement)
  }
  for (let i = 0; i < 12; i++) {
    await userEvent.tab({ shift: true })
    expect(dialog).toContainElement(document.activeElement as HTMLElement)
    visited.add(document.activeElement)
  }
  expect(visited.size).toBeGreaterThan(1)

  await userEvent.keyboard('{Escape}')
  await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
  // Awaited, because the focus is given back a tick after the panel goes rather than with it.
  await waitFor(() => expect(open).toHaveFocus())
})

// The other half of giving the focus back: a delete takes the row that held the opener with it, and
// these dialogs have no Radix trigger, so Radix has nothing to restore to and the focus would land
// on document.body, putting a keyboard reader back at the top of the document. Deleting the only
// site is the case that has to work, because the row and the whole table go with it: the list
// heading is on screen whatever the delete leaves behind, which is why it is the fallback.
test('deleting the only site hands the focus to the list heading, not the document', async () => {
  let items: unknown[] = [site('lunch')]
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      if (init?.method === 'DELETE') {
        items = []
        return new Response(null, { status: 204 })
      }
      if (String(input).includes('/api/v1/instance')) return new Response(JSON.stringify(instance))
      return new Response(JSON.stringify({ items }))
    }),
  )
  renderApp(<SitesList all={false} me={me} />)
  await userEvent.click(await screen.findByRole('button', { name: 'Delete lunch' }))
  const dialog = await screen.findByRole('dialog', { name: /delete lunch/i })
  await userEvent.click(within(dialog).getByRole('button', { name: 'Delete lunch' }))
  await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
  expect(await screen.findByText(/no sites yet/i)).toBeInTheDocument()
  await waitFor(() => expect(screen.getByRole('heading', { name: 'Your sites' })).toHaveFocus())
  expect(document.body).not.toHaveFocus()
})

// A source is which listing this is, and the three are three routes rather than one route filtered.
// The bookmarks listing is also the one with no search box: /api/v1/me/bookmarks takes no q, so a
// box that sent one would be a control with nothing behind it.
test('a bookmarks source asks the bookmarks route alone, and offers no search box', async () => {
  const calls = stubSites({ '||': { items: [site('saved', 'B')] } })
  renderApp(<SitesList all={false} me={me} source={{ kind: 'bookmarks' }} />)
  expect(await screen.findByText('saved.drop.example.com')).toBeInTheDocument()
  expect(screen.getByRole('heading', { name: 'Your bookmarks' })).toBeInTheDocument()
  expect(screen.queryByRole('searchbox', { name: 'Search sites' })).not.toBeInTheDocument()
  expect(calls).toContain('/api/v1/me/bookmarks')
  expect(calls.some((u) => u.split('?')[0] === '/api/v1/sites')).toBe(false)
})

// A member's listing is the server's answer about what this reader may see, so it is asked for by
// the member's own route and never by the caller's list narrowed here.
test('a user source asks that member route, with the same q the box sends', async () => {
  const calls = stubSites({ '||': { items: [site('theirs', 'B')] }, '|lun|': { items: [] } })
  renderApp(<SitesList all={false} me={me} source={{ kind: 'user', id: 'B' }} />)
  expect(await screen.findByText('theirs.drop.example.com')).toBeInTheDocument()
  expect(calls).toContain('/api/v1/users/B/sites')
  await userEvent.type(screen.getByRole('searchbox', { name: 'Search sites' }), 'lun')
  await waitFor(() => expect(calls).toContain('/api/v1/users/B/sites?q=lun'))
  expect(await screen.findByText('No sites match that name.')).toBeInTheDocument()
  expect(calls.some((u) => u.split('?')[0] === '/api/v1/sites')).toBe(false)
})
