import '../../test/extend'
import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test, vi } from 'vitest'
import DataSection from './DataSection'
import type { DropQuery } from '../../api/types'
import { drop, instance } from '../../test/fixtures'
import { renderApp } from '../../test/render'

afterEach(() => vi.unstubAllGlobals())

const on = { ...instance, platform: { ...instance.platform, connectors: { enabled: true } } }
const runs = { runs: 412, cacheHits: 3, errors: 3, avgMs: 180, maxMs: 900, lastRunAt: '2026-10-26T09:00:00Z' }
const q = (over: Partial<DropQuery>): DropQuery => ({ name: 'daily_signups', source: 'sales', state: 'approved', reason: '', cache: '1h', boundTo: [{ kind: 'crew', value: 'sales' }], runs7d: runs, columns: [], viewerParams: [], ...over })

function server(queries: DropQuery[]) {
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
    const url = String(input).replace(/^https?:\/\/[^/]+/, '')
    if (url === '/api/v1/drops/sales-dashboard/queries') return new Response(JSON.stringify({ queries }))
    return new Response('{}', { status: 404 })
  }))
}

test('the live version’s queries, what each runs under, and why one is not running', async () => {
  server([
    q({}),
    q({ name: 'spend', state: 'pending', cache: '', boundTo: [{ kind: 'crew', value: 'sales' }, { kind: 'crew', value: 'marketing' }], runs7d: { ...runs, runs: 0, errors: 0 } }),
    q({ name: 'costs', state: 'denied', reason: 'Costs are confidential.' }),
    q({ name: 'costs_raw', state: 'blocked', reason: 'runs under email:ana@example.com, which no longer covers marketing.costs', boundTo: [{ kind: 'role' }] }),
  ])
  renderApp(<DataSection drop={drop('sales-dashboard')} instance={on} />)
  // Collapsed by default: the row says how many queries and what needs attention.
  const row = await screen.findByRole('button', { name: /Connected sources/ })
  expect(row).toHaveAttribute('aria-expanded', 'false')
  await vi.waitFor(() => expect(row).toHaveTextContent('4 queries · 1 waiting for an admin · 1 blocked'))
  await userEvent.click(row)
  const section = screen.getByRole('region', { name: 'Data' })
  expect(within(section).getByText('The queries of the published version, v4. They change when you deploy.')).toBeInTheDocument()
  const signups = within(section).getByText('daily_signups').closest('li') as HTMLElement
  expect(signups).toHaveTextContent('sales · cached 1 h · 412 runs, 3 errors in 7 days')
  expect(signups).toHaveTextContent('Runs under: sales')
  const spend = within(section).getByText('spend').closest('li') as HTMLElement
  expect(spend).toHaveTextContent("sales · the source's cache time · no runs in 7 days")
  expect(spend).toHaveTextContent('Runs under: sales and marketing')
  expect(spend).toHaveTextContent('Waiting for an admin')
  expect(within(section).getByText('costs').closest('li')).toHaveTextContent('Denied by an admin:')
  const raw = within(section).getByText('costs_raw').closest('li') as HTMLElement
  expect(raw).toHaveTextContent('Blocked. It runs under email:ana@example.com, which no longer covers marketing.costs.')
  expect(raw).toHaveTextContent("Runs with the role's full access")
  expect(raw).toHaveTextContent('An admin can widen that grant, or someone the grants cover can deploy it again.')
})

test('absent without queries, without a live version, or with connectors off', async () => {
  server([])
  const a = renderApp(<DataSection drop={drop('sales-dashboard')} instance={on} />)
  await vi.waitFor(() => expect(fetch).toHaveBeenCalled())
  await vi.waitFor(() => expect(screen.queryByRole('region', { name: 'Data' })).not.toBeInTheDocument())
  a.unmount()
  server([q({})])
  const b = renderApp(<DataSection drop={drop('sales-dashboard', { currentDeploy: null })} instance={on} />)
  expect(screen.queryByRole('region', { name: 'Data' })).not.toBeInTheDocument()
  b.unmount()
  renderApp(<DataSection drop={drop('sales-dashboard')} instance={instance} />)
  expect(screen.queryByRole('region', { name: 'Data' })).not.toBeInTheDocument()
})

test('a notification’s query opens Connected sources and is ringed', async () => {
  server([q({})])
  renderApp(<DataSection drop={drop('sales-dashboard')} instance={on} />, { route: '/drops/sales-dashboard#query-daily_signups' })
  const row = (await screen.findByText('daily_signups')).closest('li') as HTMLElement
  expect(row).toHaveAttribute('data-ringed', 'true')
  vi.unstubAllGlobals()
})

test('a query gone from the live version is named', async () => {
  server([q({})])
  renderApp(<DataSection drop={drop('sales-dashboard')} instance={on} />, { route: '/drops/sales-dashboard#query-old_one' })
  expect(await screen.findByText('That query is no longer in the published version.')).toBeInTheDocument()
})

// Data (design system 1.16.0): one heading, one collapsed summary row per kind that applies.
test('saved data and uploaded assets each get a collapsed row with a summary, and open in place', async () => {
  const all = { ...instance, platform: { connectors: { enabled: false }, db: { enabled: true, limits: { maxCollectionsPerDrop: 50, maxDocsPerDrop: 10000, maxDocsPerMemberPerDrop: 5000, maxDocBytes: 65536, maxBytesPerDrop: 50_000_000, maxImportBytes: 1 << 20, writesPerMinutePerMember: 300, maxSubscribersPerDrop: 500, maxSubscribersPerMember: 20 } }, assets: { enabled: true } } } as typeof instance
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
    const url = String(input).replace(/^https?:\/\/[^/]+/, '')
    if (url === '/api/v1/drops/lunch/db') return new Response(JSON.stringify({ docs: 48, bytes: 12_000, collections: [{ name: 'pins', docs: 48, bytes: 12_000 }] }))
    if (url.startsWith('/api/v1/drops/lunch/assets')) return new Response(JSON.stringify({ items: [], next: null, usage: { usedBytes: 0, maxBytes: 100_000_000, maxFileBytes: 25_000_000 } }))
    return new Response('{}', { status: 404 })
  }))
  renderApp(<DataSection drop={drop('lunch')} instance={all} />)
  const saved = await screen.findByRole('button', { name: /Saved data/ })
  await vi.waitFor(() => expect(saved).toHaveTextContent('1 collection · 48 records · 12 kB of 50 MB'))
  const files = screen.getByRole('button', { name: /Uploaded assets/ })
  await vi.waitFor(() => expect(files).toHaveTextContent('No assets yet'))
  expect(screen.queryByRole('button', { name: /Connected sources/ })).not.toBeInTheDocument()
  expect(screen.queryByRole('listitem', { name: 'pins' })).not.toBeInTheDocument()
  await userEvent.click(saved)
  expect(saved).toHaveAttribute('aria-expanded', 'true')
  expect(await screen.findByRole('listitem', { name: 'pins' })).toBeInTheDocument()
})
