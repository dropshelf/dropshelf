import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test, vi } from 'vitest'
import AssetsCard from './AssetsCard'
import { assetsSummary } from '../../lib/dataSummary'
import { renderApp } from '../../test/render'
import type { Drop } from '../../api/types'

afterEach(() => vi.unstubAllGlobals())

const drop = { slug: 'lunch', type: 'site', url: 'https://lunch.drop.example.com' } as Drop
const file = (id: string, name: string, size: number, createdBy = 'BOB') => ({ id, url: `/_dropshelf/assets/${id}`, name, type: 'image/png', size, createdBy, createdAt: '2026-10-01T00:00:00Z' })

function server() {
  const calls: string[] = []
  let items = [file('f1', 'menu.png', 1_000_000), file('f2', 'map.png', 150_000), file('f3', 'logo.png', 50_000, 'ALICE')]
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = String(input).replace(/^https?:\/\/[^/]+/, '')
    calls.push(`${init?.method ?? 'GET'} ${url}`)
    if (url.startsWith('/api/v1/drops/lunch/assets') && (init?.method ?? 'GET') === 'GET') {
      const used = items.reduce((n, f) => n + f.size, 0)
      return new Response(JSON.stringify({ items, next: null, usage: { usedBytes: used, maxBytes: 500_000_000, maxFileBytes: 25_000_000 } }))
    }
    if (url === '/api/v1/drops/lunch/assets/f1' && init?.method === 'DELETE') { items = items.filter((f) => f.id !== 'f1'); return new Response(null, { status: 204 }) }
    if (url === '/api/v1/users/BOB') return new Response(JSON.stringify({ id: 'BOB', name: 'Bob', email: 'bob@example.com' }))
    if (url === '/api/v1/users/ALICE') return new Response(JSON.stringify({ id: 'ALICE', name: 'Alice', email: 'alice@example.com' }))
    return new Response(JSON.stringify({ title: 'Not found', status: 404 }), { status: 404 })
  }))
  return calls
}

test('shows usage against the cap, a row per asset with an open link, and deletes behind a confirmation', async () => {
  const calls = server()
  renderApp(<AssetsCard drop={drop} />)
  expect(await screen.findByText('An asset is at most 25 MB.')).toBeInTheDocument()
  expect(screen.getByRole('progressbar', { name: 'Assets storage used' })).toHaveAttribute('aria-valuenow', '1200000')
  const row = screen.getByRole('listitem', { name: 'menu.png' })
  expect(within(row).getByRole('link', { name: 'Open menu.png' })).toHaveAttribute('href', 'https://lunch.drop.example.com/_dropshelf/assets/f1')
  await vi.waitFor(() => expect(row).toHaveTextContent('Bob'))
  expect(row).toHaveTextContent('1 MB')
  await userEvent.click(within(row).getByRole('button', { name: 'Delete menu.png' }))
  const dialog = screen.getByRole('dialog', { name: 'Delete menu.png' })
  await userEvent.click(within(dialog).getByRole('button', { name: 'Delete' }))
  await vi.waitFor(() => expect(screen.queryByRole('listitem', { name: 'menu.png' })).not.toBeInTheDocument())
  expect(calls).toContain('DELETE /api/v1/drops/lunch/assets/f1')
})

test('an empty drop says how a page uploads', async () => {
  vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ items: [], next: null, usage: { usedBytes: 0, maxBytes: 500_000_000, maxFileBytes: 25_000_000 } }))))
  renderApp(<AssetsCard drop={drop} />)
  expect(await screen.findByText(/No assets yet/)).toBeInTheDocument()
  expect(screen.getByText('dropshelf.assets.upload(file)')).toBeInTheDocument()
})

test('more pages load on request', async () => {
  const calls: string[] = []
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
    const url = String(input).replace(/^https?:\/\/[^/]+/, '')
    calls.push(url)
    if (url.includes('after=p2')) return new Response(JSON.stringify({ items: [file('f9', 'last.png', 10)], next: null, usage: { usedBytes: 20, maxBytes: 100, maxFileBytes: 10 } }))
    if (url.startsWith('/api/v1/drops/lunch/assets')) return new Response(JSON.stringify({ items: [file('f8', 'first.png', 10)], next: 'p2', usage: { usedBytes: 20, maxBytes: 100, maxFileBytes: 10 } }))
    return new Response(JSON.stringify({ id: 'BOB', name: 'Bob' }))
  }))
  renderApp(<AssetsCard drop={drop} />)
  await screen.findByRole('listitem', { name: 'first.png' })
  await userEvent.click(await screen.findByRole('button', { name: 'Load more' }))
  expect(await screen.findByRole('listitem', { name: 'last.png' })).toBeInTheDocument()
  expect(calls).toContain('/api/v1/drops/lunch/assets?after=p2')
})

test('an asset someone else deleted first leaves the list, with the refusal shown', async () => {
  let gone = false
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = String(input).replace(/^https?:\/\/[^/]+/, '')
    if (init?.method === 'DELETE') { gone = true; return new Response(JSON.stringify({ title: 'Not found', detail: 'No asset with this id on this drop.', status: 404 }), { status: 404 }) }
    if (url.startsWith('/api/v1/drops/lunch/assets')) return new Response(JSON.stringify({ items: gone ? [] : [file('f1', 'menu.png', 10)], next: null, usage: { usedBytes: 10, maxBytes: 100, maxFileBytes: 10 } }))
    return new Response(JSON.stringify({ id: 'BOB', name: 'Bob' }))
  }))
  renderApp(<AssetsCard drop={drop} />)
  await userEvent.click(await screen.findByRole('button', { name: 'Delete menu.png' }))
  await userEvent.click(within(screen.getByRole('dialog', { name: 'Delete menu.png' })).getByRole('button', { name: 'Delete' }))
  expect(await screen.findByRole('alert')).toHaveTextContent('No asset with this id on this drop.')
  expect(await screen.findByText(/No assets yet/)).toBeInTheDocument()
})

test('the first five show, then Show all; the summary counts assets against the cap', async () => {
  const many = Array.from({ length: 7 }, (_, i) => file(`f${i}`, `photo-${i}.jpg`, 1_000_000))
  const page = { items: many, next: null, usage: { usedBytes: 7_000_000, maxBytes: 100_000_000, maxFileBytes: 25_000_000 } }
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
    const url = String(input).replace(/^https?:\/\/[^/]+/, '')
    if (url.startsWith('/api/v1/drops/lunch/assets')) return new Response(JSON.stringify(page))
    return new Response(JSON.stringify({ id: 'BOB', name: 'Bob' }))
  }))
  renderApp(<AssetsCard drop={drop} />)
  const list = await screen.findByRole('list', { name: 'Uploaded assets' })
  expect(within(list).getAllByRole('listitem')).toHaveLength(5)
  await userEvent.click(screen.getByRole('button', { name: 'Show all 7 assets' }))
  expect(within(list).getAllByRole('listitem')).toHaveLength(7)
  expect(assetsSummary([page], false)).toBe('7 assets · 7 MB of 100 MB')
  expect(assetsSummary([page], true)).toBe('7+ assets · 7 MB of 100 MB')
  expect(assetsSummary([{ ...page, items: [] }], false)).toBe('No assets yet')
})

test('says how long ago each asset was uploaded, not how long until', async () => {
  server()
  renderApp(<AssetsCard drop={drop} />)
  const row = await screen.findByRole('listitem', { name: 'menu.png' })
  expect(row).toHaveTextContent(/ago/)
  expect(row).not.toHaveTextContent(/\bin \d+ days?\b/)
})
