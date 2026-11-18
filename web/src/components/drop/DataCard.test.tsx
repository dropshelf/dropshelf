import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test, vi } from 'vitest'
import DataCard from './DataCard'
import { savedSummary } from '../../lib/dataSummary'
import { renderApp } from '../../test/render'
import type { Drop } from '../../api/types'

afterEach(() => vi.unstubAllGlobals())

const drop = { slug: 'lunch', type: 'site', url: 'https://lunch.drop.example.com' } as Drop
const limits = { maxCollectionsPerDrop: 50, maxDocsPerDrop: 20000, maxDocsPerMemberPerDrop: 5000, maxDocBytes: 65536, maxBytesPerDrop: 67108864, maxImportBytes: 16 << 20, writesPerMinutePerMember: 300, maxSubscribersPerDrop: 500, maxSubscribersPerMember: 20 }

function server() {
  const calls: string[] = []
  let docs = 4
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = String(input).replace(/^https?:\/\/[^/]+/, '')
    calls.push(`${init?.method ?? 'GET'} ${url}`)
    if (url === '/api/v1/drops/lunch/db') return new Response(JSON.stringify({ docs, bytes: 1234, limits, collections: docs ? [{ name: 'votes', docs: 3, bytes: 900 }, { name: 'config', docs: 1, bytes: 334 }] : [] }))
    if (url === '/api/v1/drops/lunch/db/votes' && init?.method === 'DELETE') { docs = 1; return new Response(null, { status: 204 }) }
    return new Response(JSON.stringify({ title: 'Not found', status: 404 }), { status: 404 })
  }))
  return calls
}

test('a row per collection with its records, Export, and Clear behind a confirmation', async () => {
  const calls = server()
  renderApp(<DataCard drop={drop} />)
  const row = await screen.findByRole('listitem', { name: 'votes' })
  expect(row).toHaveTextContent('3 records')
  expect(within(row).getByRole('link', { name: 'Export' })).toHaveAttribute('href', '/api/v1/drops/lunch/db/votes/export')
  await userEvent.click(within(row).getByRole('button', { name: 'Clear votes' }))
  const dialog = screen.getByRole('dialog', { name: 'Clear votes' })
  expect(dialog).toHaveTextContent('3 records')
  await userEvent.click(within(dialog).getByRole('button', { name: 'Clear votes' }))
  expect(calls).toContain('DELETE /api/v1/drops/lunch/db/votes')
})

// The closed row's summary (design system 1.16.0): records, not documents, against the drop's own
// byte cap when the server sends one (design 2026-10-04 section 14.1), the instance's otherwise.
test('the summary counts collections and records against the byte cap, the drop\'s own when set', () => {
  const d = { docs: 1204, bytes: 236_000, limits, collections: [{ name: 'pins', docs: 48, bytes: 12_000, shared: false }, { name: 'reactions', docs: 1156, bytes: 224_000, shared: false }] }
  expect(savedSummary(d, limits)).toBe('2 collections · 1,204 records · 236 kB of 67.1 MB')
  expect(savedSummary({ ...d, limits: { ...limits, maxBytesPerDrop: 2000000 } }, limits)).toMatch(/of 2 MB$/)
  expect(savedSummary({ ...d, collections: [] }, limits)).toBe('Nothing saved yet')
  // A collection anyone can edit is listed while it is still empty, and is not counted as saved data.
  const empty = { name: 'items', docs: 0, bytes: 0, shared: true }
  expect(savedSummary({ ...d, collections: [...d.collections, empty] }, limits)).toMatch(/^2 collections · /)
  expect(savedSummary({ ...d, docs: 0, bytes: 0, collections: [empty] }, limits)).toBe('Nothing saved yet')
})
