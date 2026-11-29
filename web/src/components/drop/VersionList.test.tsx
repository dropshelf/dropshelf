import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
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

function Harness({ open = false }: { open?: boolean }) {
  return <VersionList slug="lunch" liveUrl="https://lunch.example.com" canManage revealed={open} onNewVersion={() => {}} />
}

// No heading, the tab says it: the top row is the note on what the address serves, with New version.
// The published version is always shown, and a draft newer than it waits behind the top fold, which names it.
test('the published version shows, and a fold above it names the draft and opens it', async () => {
  server([draftV, liveV])
  renderApp(<Harness />)
  const list = await screen.findByRole('list', { name: 'Versions' })
  expect(screen.queryByRole('heading')).not.toBeInTheDocument()
  expect(screen.getByText('Visitors see the published version.')).toBeInTheDocument()
  expect(within(list).getByText('Published')).toBeInTheDocument()
  expect(within(list).queryByRole('button', { name: 'Publish version v4' })).not.toBeInTheDocument()
  const fold = within(list).getByRole('button', { name: '1 newer · Draft v4' })
  expect(fold).toHaveAttribute('aria-expanded', 'false')
  await userEvent.click(fold)
  expect(within(list).getByRole('button', { name: 'Publish version v4' })).toBeInTheDocument()
  // Open, the fold keeps its words; the chevron and aria-expanded say it is open.
  expect(fold).toHaveAttribute('aria-expanded', 'true')
  expect(fold).toHaveAccessibleName('1 newer · Draft v4')
  await userEvent.click(fold)
  expect(within(list).queryByRole('button', { name: 'Publish version v4' })).not.toBeInTheDocument()
})

test('a fold below the published version opens the earlier ones', async () => {
  server([liveV, demoV])
  renderApp(<Harness />)
  const fold = await screen.findByRole('button', { name: '1 earlier version' })
  expect(screen.queryByText('v1')).not.toBeInTheDocument()
  await userEvent.click(fold)
  expect(screen.getByText('v1')).toBeInTheDocument()
  expect(screen.getByRole('button', { name: '1 earlier version' })).toHaveAttribute('aria-expanded', 'true')
})

// The dots between a version's facts are padded, since the font's space is narrow beside them; the
// text still reads with one space on each side.
test('a version row parts its facts with a padded dot', async () => {
  server([liveV, demoV])
  renderApp(<Harness />)
  const list = await screen.findByRole('list', { name: 'Versions' })
  const dot = within(list).getAllByText('·')[0]
  expect(dot).toHaveClass('px-[3px]')
  expect(dot.parentElement?.textContent).toMatch(/^\S.* · .*\S$/)
})

test('arriving at the versions opens both folds, and New version is a button with its word and icon', async () => {
  server([draftV, liveV, demoV])
  renderApp(<Harness open />)
  expect(await screen.findByRole('button', { name: 'Publish version v4' })).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Publish version v1' })).toBeInTheDocument()
  expect(screen.queryByText(/is kept/)).not.toBeInTheDocument()
  const add = screen.getByRole('button', { name: 'New version' })
  expect(add).toHaveTextContent('New version')
  expect(add.querySelector('svg')).not.toBeNull()
})

test('a drop with nothing published shows every version, with no folds', async () => {
  server([draftV, { ...draftV, id: 'D2', version: 2, status: 'superseded' } as Version])
  renderApp(<Harness />)
  expect(await screen.findByRole('button', { name: 'Publish version v4' })).toBeInTheDocument()
  expect(screen.queryByRole('button', { expanded: false })).not.toBeInTheDocument()
})

test('a row: compact time, who, size; Preview is an eye, Publish a word', async () => {
  server([draftV, liveV, demoV])
  renderApp(<Harness open />)
  const list = await screen.findByRole('list', { name: 'Versions' })
  const rows = within(list).getAllByRole('listitem').filter((r) => r.querySelector('.font-mono'))
  expect(rows[0]).toHaveTextContent('2h · Alice · 1.5 kB')
  expect(rows[1]).toHaveTextContent('2d · Alice · 1.5 kB')
  // The demo installer's account keeps its whole name. No row says where a version came from.
  expect(rows[2]).toHaveTextContent('5d · dropshelf demo · 1.5 kB')
  expect(list).not.toHaveTextContent(/ via /)
  const preview = within(rows[0]).getByRole('link', { name: 'Preview version v4' })
  expect(preview.querySelector('svg')).not.toBeNull()
  expect(preview.textContent).toBe('')
  expect(within(rows[0]).getByRole('button', { name: 'Publish version v4' })).toHaveTextContent('Publish')
  // A previous version's actions show on hover or focus; a draft's are always there.
  expect(within(rows[2]).getByRole('button', { name: 'Publish version v1' }).parentElement).toHaveClass('opacity-0')
  expect(within(rows[0]).getByRole('button', { name: 'Publish version v4' }).parentElement).not.toHaveClass('opacity-0')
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

// A version's note opens from an icon on its row; Escape closes it.
test('a note opens from its icon, and a draft that cannot go live now still has Publish', async () => {
  server([{ ...draftV, publishable: false, note: 'Fixed the header (#2)' } as Version, liveV])
  renderApp(<Harness open />)
  const icon = await screen.findByRole('button', { name: 'Note on v4' })
  expect(screen.queryByText('Fixed the header (#2)')).not.toBeInTheDocument()
  await userEvent.click(icon)
  expect(icon).toHaveAttribute('aria-expanded', 'true')
  expect(screen.getByRole('note')).toHaveTextContent('Alice · 2hFixed the header (#2)')
  await userEvent.keyboard('{Escape}')
  expect(screen.queryByRole('note')).not.toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Publish version v4' })).toBeInTheDocument()
  // Resting the pointer on the icon shows the note too, and moving away hides it.
  await userEvent.hover(icon)
  expect(await screen.findByRole('note')).toHaveTextContent('Fixed the header (#2)')
  await userEvent.unhover(icon)
  await vi.waitFor(() => expect(screen.queryByRole('note')).not.toBeInTheDocument())
  // Note, Preview, Publish: the note comes first on the row's line.
  expect(icon.closest('span.relative')?.previousElementSibling).toBeNull()
  expect(icon.closest('span.relative')?.nextElementSibling).toContainElement(screen.getByRole('button', { name: 'Publish version v4' }))
  // The published version carries no note here, so it has no icon.
  expect(screen.queryByRole('button', { name: 'Note on v3' })).not.toBeInTheDocument()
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

// A version whose files are gone takes no storage, so its row shows no size; the tooltip keeps what it was.
test('a version whose files are removed shows no size, and its tooltip says what it was', async () => {
  const gone = { ...liveV, id: 'D2', version: 2, status: 'superseded', live: false, purged: true, previewUrl: undefined, createdAt: at(60) } as Version
  server([liveV, gone])
  renderApp(<Harness open />)
  const row = (await screen.findByText('Files removed')).closest('li') as HTMLElement
  expect(row).not.toHaveTextContent('1.5 kB')
  expect(row.getAttribute('title')).toMatch(/was 1\.5 kB$/)
  const live = screen.getByText('Published').closest('li') as HTMLElement
  expect(live).toHaveTextContent('1.5 kB')
})
