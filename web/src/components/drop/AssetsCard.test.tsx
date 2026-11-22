import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test, vi } from 'vitest'
import AssetsCard from './AssetsCard'
import { renderApp } from '../../test/render'
import type { Drop } from '../../api/types'

afterEach(() => vi.unstubAllGlobals())

const drop = { slug: 'lunch', type: 'site', url: 'https://lunch.drop.example.com' } as Drop
const file = (id: string, name: string, size: number, type = 'image/png') => ({ id, url: `/_dropshelf/assets/${id}`, name, type, size, createdBy: 'BOB', createdAt: '2026-10-01T00:00:00Z' })

function server() {
  const calls: string[] = []
  let items = [file('f1', 'menu.png', 1_000_000), file('f2', 'map.png', 150_000), file('f3', 'walkthrough.mp4', 5_000_000, 'video/mp4')]
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = String(input).replace(/^https?:\/\/[^/]+/, '')
    calls.push(`${init?.method ?? 'GET'} ${url}`)
    if (url.startsWith('/api/v1/drops/lunch/assets') && (init?.method ?? 'GET') === 'GET') {
      const used = items.reduce((n, f) => n + f.size, 0)
      return new Response(JSON.stringify({ items, next: null, usage: { usedBytes: used, maxBytes: 500_000_000, maxFileBytes: 25_000_000 } }))
    }
    if (url === '/api/v1/drops/lunch/assets/f1' && init?.method === 'DELETE') { items = items.filter((f) => f.id !== 'f1'); return new Response(null, { status: 204 }) }
    return new Response(JSON.stringify({ title: 'Not found', status: 404 }), { status: 404 })
  }))
  return calls
}

test('a tile per asset, biggest first, an image showing itself, and Delete behind a confirmation', async () => {
  const calls = server()
  renderApp(<AssetsCard drop={drop} />)
  const list = await screen.findByRole('list', { name: 'Uploaded assets' })
  expect(within(list).getAllByRole('listitem').map((li) => li.getAttribute('aria-label'))).toEqual(['walkthrough.mp4', 'menu.png', 'map.png'])
  const row = screen.getByRole('listitem', { name: 'menu.png' })
  const open = within(row).getByRole('link', { name: 'Open menu.png' })
  expect(open).toHaveAttribute('href', 'https://lunch.drop.example.com/_dropshelf/assets/f1')
  expect(open).toHaveAttribute('title', expect.stringMatching(/^menu\.png · 1 MB · uploaded .* ago$/))
  // An image is its own thumbnail; a video is its type's icon.
  expect(row.querySelector('img')).toHaveAttribute('src', 'https://lunch.drop.example.com/_dropshelf/assets/f1')
  expect(screen.getByRole('listitem', { name: 'walkthrough.mp4' }).querySelector('img')).toBeNull()
  expect(row).toHaveTextContent('1MB')
  await userEvent.click(within(row).getByRole('button', { name: 'Delete menu.png' }))
  const dialog = screen.getByRole('dialog', { name: 'Delete menu.png' })
  await userEvent.click(within(dialog).getByRole('button', { name: 'Delete' }))
  await vi.waitFor(() => expect(screen.queryByRole('listitem', { name: 'menu.png' })).not.toBeInTheDocument())
  expect(calls).toContain('DELETE /api/v1/drops/lunch/assets/f1')
})

test('the legend by type is also the filter', async () => {
  server()
  renderApp(<AssetsCard drop={drop} />)
  const legend = await screen.findByRole('group', { name: 'Filter by type' })
  const video = within(legend).getByRole('button', { name: /Video/ })
  const images = within(legend).getByRole('button', { name: /Images/ })
  expect(video).toHaveTextContent('Video5 MB')
  expect(images).toHaveTextContent('Images1.1 MB')
  expect(within(legend).queryByRole('button', { name: /Other/ })).not.toBeInTheDocument()
  await userEvent.click(images)
  expect(images).toHaveAttribute('aria-pressed', 'true')
  const list = screen.getByRole('list', { name: 'Uploaded assets' })
  expect(within(list).getAllByRole('listitem').map((li) => li.getAttribute('aria-label'))).toEqual(['menu.png', 'map.png'])
  await userEvent.click(images)
  expect(images).toHaveAttribute('aria-pressed', 'false')
  expect(within(list).getAllByRole('listitem')).toHaveLength(3)
})

test('Open in a new tab opens the asset on the drop', async () => {
  server()
  renderApp(<AssetsCard drop={drop} />)
  const open = await screen.findByRole('link', { name: 'Open map.png in a new tab' })
  expect(open).toHaveAttribute('href', 'https://lunch.drop.example.com/_dropshelf/assets/f2')
  expect(open).toHaveAttribute('target', '_blank')
})

test('an empty drop says there are no assets', async () => {
  vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ items: [], next: null, usage: { usedBytes: 0, maxBytes: 500_000_000, maxFileBytes: 25_000_000 } }))))
  renderApp(<AssetsCard drop={drop} />)
  expect(await screen.findByText('No assets')).toBeInTheDocument()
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
  expect(await screen.findByText('No assets')).toBeInTheDocument()
})

test('the first eight show, then All', async () => {
  const many = Array.from({ length: 10 }, (_, i) => file(`f${i}`, `photo-${i}.jpg`, 1_000_000 + i))
  const page = { items: many, next: null, usage: { usedBytes: 10_000_000, maxBytes: 100_000_000, maxFileBytes: 25_000_000 } }
  vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify(page))))
  renderApp(<AssetsCard drop={drop} />)
  const list = await screen.findByRole('list', { name: 'Uploaded assets' })
  expect(within(list).getAllByRole('listitem')).toHaveLength(8)
  expect(within(list).getAllByRole('listitem')[0]).toHaveAccessibleName('photo-9.jpg')
  await userEvent.click(screen.getByRole('button', { name: 'All 10' }))
  expect(within(list).getAllByRole('listitem')).toHaveLength(10)
  await userEvent.click(screen.getByRole('button', { name: 'Show fewer' }))
  expect(within(list).getAllByRole('listitem')).toHaveLength(8)
})

test('says how long ago each asset was uploaded, not how long until', async () => {
  server()
  renderApp(<AssetsCard drop={drop} />)
  const open = await screen.findByRole('link', { name: 'Open menu.png' })
  expect(open.title).toMatch(/ago$/)
  expect(open.title).not.toMatch(/\bin \d+ days?\b/)
})
