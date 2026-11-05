import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test, vi } from 'vitest'
import DataCard from './DataCard'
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

test('shows usage against the limits, an export link per collection, and wipes behind a confirmation', async () => {
  const calls = server()
  renderApp(<DataCard drop={drop} limits={limits} />)
  expect(await screen.findByText(/4 of 20,000 documents/)).toBeInTheDocument()
  const row = screen.getByRole('row', { name: /votes/ })
  expect(within(row).getByRole('link', { name: 'Export' })).toHaveAttribute('href', '/api/v1/drops/lunch/db/votes/export')
  await userEvent.click(within(row).getByRole('button', { name: 'Wipe' }))
  const dialog = screen.getByRole('dialog', { name: 'Wipe votes' })
  expect(dialog).toHaveTextContent('3 documents')
  await userEvent.click(within(dialog).getByRole('button', { name: 'Wipe votes' }))
  expect(await screen.findByText(/1 of 20,000 documents/)).toBeInTheDocument()
  expect(calls).toContain('DELETE /api/v1/drops/lunch/db/votes')
})

// An admin can give one drop its own byte cap (design 2026-10-04 section 14.1), and the server's
// answer for the drop carries it; the card shows that one, not the instance's.
test('the byte cap is the drop\'s own when the server says so', async () => {
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
    const url = String(input).replace(/^https?:\/\/[^/]+/, '')
    if (url === '/api/v1/drops/lunch/db') return new Response(JSON.stringify({ docs: 1, bytes: 10, limits: { ...limits, maxBytesPerDrop: 2000000 }, collections: [] }))
    return new Response(JSON.stringify({ title: 'Not found', status: 404 }), { status: 404 })
  }))
  renderApp(<DataCard drop={drop} limits={limits} />)
  expect(await screen.findByText(/of 2 MB\./)).toBeInTheDocument()
})
