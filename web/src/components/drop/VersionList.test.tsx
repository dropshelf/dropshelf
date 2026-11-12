import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { afterEach, expect, test, vi } from 'vitest'
import type { Version } from '../../api/types'
import { renderApp } from '../../test/render'
import VersionList from './VersionList'

afterEach(() => vi.unstubAllGlobals())

const alice = { id: 'A', email: 'alice@example.com', name: 'Alice' }
const hour = 3_600_000
const at = (h: number) => new Date(Date.now() - h * hour).toISOString()
const liveV: Version = { id: 'D3', version: 3, status: 'live', fileCount: 3, totalBytes: 1500, source: 'web', createdAt: at(50), createdBy: alice, purged: false, live: true, previewUrl: 'https://v3--lunch.preview.example.com' }
const draftV: Version = { ...liveV, id: 'D4', version: 4, status: 'ready', live: false, createdAt: at(2), previewUrl: 'https://v4--lunch.preview.example.com' }
// The demo installer's own uploads: source demo, by its account.
const demoV = { ...liveV, id: 'D1', version: 1, status: 'superseded', live: false, source: 'demo', createdAt: at(24 * 5), createdBy: { id: 'S', email: 'demo@dropshelf.local', name: 'dropshelf demo' } } as unknown as Version

function server(items: Version[]) {
  vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ items }))))
}

function Harness({ open: start = false }: { open?: boolean }) {
  const [open, setOpen] = useState(start)
  return <VersionList slug="lunch" liveUrl="https://lunch.example.com" canManage keepHistory={5} keepDrafts={3} open={open} onOpenChange={setOpen} onNewVersion={() => {}} />
}

test('the versions fold under their heading, with the count, and open on a press', async () => {
  server([draftV, liveV])
  renderApp(<Harness />)
  const toggle = await screen.findByRole('button', { name: 'Versions, 2' })
  expect(toggle).toHaveAttribute('aria-expanded', 'false')
  expect(screen.queryByRole('list', { name: 'Versions' })).not.toBeInTheDocument()
  await userEvent.click(toggle)
  expect(toggle).toHaveAttribute('aria-expanded', 'true')
  expect(screen.getByRole('list', { name: 'Versions' })).toBeInTheDocument()
  // The section is still named by its title alone.
  expect(screen.getByRole('region', { name: 'Versions' })).toBeInTheDocument()
})

test('one short line says what is kept, and New version is a plus icon with its name', async () => {
  server([liveV])
  renderApp(<Harness open />)
  expect(await screen.findByText('The published version is kept, with the last 5 published before it and the newest 3 drafts.')).toBeInTheDocument()
  expect(screen.queryByText(/Preview opens a version/)).not.toBeInTheDocument()
  const add = screen.getByRole('button', { name: 'New version' })
  expect(add.textContent).toBe('')
  expect(add.querySelector('svg')).not.toBeNull()
})

test('a row: compact time, who, from where and size, with Preview and Publish in words only', async () => {
  server([draftV, liveV, demoV])
  renderApp(<Harness open />)
  const list = await screen.findByRole('list', { name: 'Versions' })
  const rows = within(list).getAllByRole('listitem')
  expect(rows[0]).toHaveTextContent('2h · Alice · Dashboard · 3 files, 1.5 kB')
  expect(rows[1]).toHaveTextContent('2d · Alice · Dashboard')
  // The demo installer's uploads say so, rather than leaving an empty slot.
  expect(rows[2]).toHaveTextContent('5d · dropshelf demo · Demo · 3 files')
  expect(rows[2].textContent).not.toMatch(/· ·/)
  const preview = within(rows[0]).getByRole('link', { name: 'Preview version v4' })
  const publish = within(rows[0]).getByRole('button', { name: 'Publish version v4' })
  expect(preview.querySelector('svg')).toBeNull()
  expect(publish.querySelector('svg')).toBeNull()
  expect(preview).toHaveTextContent('Preview')
  expect(publish).toHaveTextContent('Publish')
})

test('a refused publish opens the dialog, and Publish anyway sends force', async () => {
  const calls: string[] = []
  const refused = { title: 'Live version moved on', status: 409, detail: 'v7 was published after this version was started; bring its changes in first',
    live: { deploy: 'D3', version: 3, by: 'A', at: at(1), note: 'Theirs' }, root: 'D2', changed: [{ path: 'data.js', change: 'modified' }], yours: ['chart.js'] }
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = String(input).replace(/^https?:\/\/[^/]+/, '')
    calls.push(`${init?.method ?? 'GET'} ${url}`)
    if (url.includes('/publish?force=true')) return new Response(JSON.stringify({ slug: 'lunch' }))
    if (url.includes('/publish')) return new Response(JSON.stringify(refused), { status: 409, headers: { 'Content-Type': 'application/problem+json' } })
    if (url.startsWith('/api/v1/users/')) return new Response(JSON.stringify(alice))
    return new Response(JSON.stringify({ items: [{ ...draftV, publishable: false, note: 'Mine' }, liveV] }))
  }))
  renderApp(<Harness open />)
  await userEvent.click(await screen.findByRole('button', { name: 'Publish version v4' }))
  const dialog = await screen.findByRole('dialog', { name: 'Something was published since' })
  expect(dialog).toHaveTextContent('These files changed: data.js')
  await userEvent.click(within(dialog).getByRole('button', { name: 'Publish anyway' }))
  await vi.waitFor(() => expect(calls).toContain('POST /api/v1/drops/lunch/deploys/D4/publish?force=true'))
})

test('each version shows its note, and a draft that cannot go live now still has Publish', async () => {
  server([{ ...draftV, publishable: false, note: 'Fixed the header' } as Version, liveV])
  renderApp(<Harness open />)
  expect(await screen.findByText('Fixed the header')).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Publish version v4' })).toBeInTheDocument()
})

function refusing(calls: string[] = []) {
  const refused = { title: 'Live version moved on', status: 409, detail: 'v7 was published after this version was started; bring its changes in first',
    live: { deploy: 'D7', version: 7, by: 'A', at: at(1) }, root: 'D2', changed: [{ path: 'data.js', change: 'modified' }], yours: ['chart.js'] }
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = String(input).replace(/^https?:\/\/[^/]+/, '')
    calls.push(`${init?.method ?? 'GET'} ${url}`)
    if (url.includes('/publish')) return new Response(JSON.stringify(refused), { status: 409, headers: { 'Content-Type': 'application/problem+json' } })
    if (url.startsWith('/api/v1/users/')) return new Response(JSON.stringify(alice))
    // The list is stale: it still shows v3 as live, though v7 went live since.
    return new Response(JSON.stringify({ items: [draftV, liveV] }))
  }))
}

test('Open in the refusal opens the drop address, which serves what is live now, not a stale row', async () => {
  refusing()
  const opened = vi.fn()
  vi.stubGlobal('open', opened)
  renderApp(<Harness open />)
  await userEvent.click(await screen.findByRole('button', { name: 'Publish version v4' }))
  const dialog = await screen.findByRole('dialog', { name: 'Something was published since' })
  await userEvent.click(within(dialog).getByRole('button', { name: 'Open v7' }))
  expect(opened).toHaveBeenCalledWith('https://lunch.example.com', '_blank', 'noopener')
})

test('Cancel in the refusal leaves no error behind', async () => {
  refusing()
  renderApp(<Harness open />)
  await userEvent.click(await screen.findByRole('button', { name: 'Publish version v4' }))
  const dialog = await screen.findByRole('dialog', { name: 'Something was published since' })
  await userEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }))
  await vi.waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
  expect(screen.queryByRole('alert')).not.toBeInTheDocument()
})
