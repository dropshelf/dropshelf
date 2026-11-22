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

test('a row per collection with its records, Export, and Clear behind a confirmation', async () => {
  const calls = server()
  renderApp(<DataCard drop={drop} />)
  const row = await screen.findByRole('listitem', { name: 'votes' })
  expect(row).toHaveTextContent('3 records')
  expect(row).toHaveTextContent('900 B')
  expect(within(row).getByRole('link', { name: 'Export votes' })).toHaveAttribute('href', '/api/v1/drops/lunch/db/votes/export')
  await userEvent.click(within(row).getByRole('button', { name: 'Clear votes' }))
  const dialog = screen.getByRole('dialog', { name: 'Clear votes' })
  expect(dialog).toHaveTextContent('3 records')
  await userEvent.click(within(dialog).getByRole('button', { name: 'Clear votes' }))
  expect(calls).toContain('DELETE /api/v1/drops/lunch/db/votes')
})

test('a shared collection carries the people icon, named for a screen reader; an empty drop says how a page saves', async () => {
  vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ docs: 2, bytes: 640, limits, collections: [
    { name: 'customer-feedback-from-the-pricing-page-survey', docs: 2, bytes: 640, shared: true },
    { name: 'items', docs: 0, bytes: 0, shared: false },
  ] }))))
  const a = renderApp(<DataCard drop={drop} />)
  const long = await screen.findByRole('listitem', { name: 'customer-feedback-from-the-pricing-page-survey' })
  // The name is cut at 22 characters on screen; the whole name is its tooltip.
  expect(within(long).getByTitle('customer-feedback-from-the-pricing-page-survey')).toHaveClass('truncate')
  expect(long).toHaveTextContent('Anyone who can open the drop can change its records')
  expect(long).toHaveTextContent('2 records')
  expect(long).toHaveTextContent('640 B')
  expect(screen.getByRole('listitem', { name: 'items' })).not.toHaveTextContent('Anyone who can open')
  a.unmount()
  vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ docs: 0, bytes: 0, limits, collections: [] }))))
  renderApp(<DataCard drop={drop} />)
  expect(await screen.findByText('No data')).toBeInTheDocument()
})
