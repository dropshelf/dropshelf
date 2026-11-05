import { Database, Filter } from 'lucide-react'
import { useMemo, useState } from 'react'
import { useSearchParams } from 'react-router'
import { detailOf } from '../../api/client'
import { useDecideQuery, useQueryApprovals, useSources } from '../../api/connectors'
import { useMe } from '../../api/queries'
import type { GrantRef, QueryApproval, QueryFilters, QueryStateName } from '../../api/types'
import { relative } from '../../lib/expiry'
import { bindingCell, bindingSentence, plural, queryKey, refKey, rowKeys, shortMs, sortGrants } from '../../lib/connectors'
import { grantKindUI } from '../../lib/extend'
import Button from '../ui/Button'
import { Input, Select } from '../ui/Input'
import { cn } from '../ui/cn'
import { EmptyState, LoadFailed, SkeletonRows } from './bits'
import { NoteMark } from './GrantsTab'
import QueryOverlay from './QueryOverlay'
import StateChip from './StateChip'

const th = 'whitespace-nowrap px-3 py-2 font-medium'
const num = 'whitespace-nowrap px-3 py-1.5 text-right text-sm tabular-nums'
const states: { value: '' | QueryStateName; word: string }[] = [
  { value: '', word: 'All' },
  { value: 'pending', word: 'Waiting' },
  { value: 'blocked', word: 'Blocked' },
  { value: 'denied', word: 'Denied' },
  { value: 'approved', word: 'Approved' },
]
const rank: Record<QueryStateName, number> = { pending: 0, blocked: 1, approved: 2, denied: 2 }

/** order puts what needs an admin first, Waiting then Blocked, then the most recently run. */
function order(a: QueryApproval, b: QueryApproval): number {
  return rank[a.state] - rank[b.state] || (b.stats7d.lastRunAt ?? '').localeCompare(a.stats7d.lastRunAt ?? '')
}

/**
 * QueriesTab is every query of every drop (design connectors.md, Queries): its state, what it runs
 * under and its last seven days, waiting ones first with Approve and Deny at hand. Every filter is in
 * the address; &open=drop/source/hash opens a query's overlay. A source is named in the address and
 * sent to the server by id.
 */
export default function QueriesTab() {
  const sources = useSources()
  const [params, setParams] = useSearchParams()
  const decide = useDecideQuery()
  const [notice, setNotice] = useState<{ text: string; alert?: boolean } | null>(null)
  const sourceName = params.get('source') ?? ''
  const source = sources.data?.find((s) => s.name === sourceName)
  const filters: QueryFilters = {
    state: (params.get('state') as QueryStateName | null) ?? undefined,
    source: source?.id,
    under: params.get('under') ?? undefined,
    drop: params.get('drop') ?? undefined,
  }
  const ready = !sourceName || !!source
  const list = useQueryApprovals(filters, ready)
  const me = useMe()
  // Rows keep their place until the filters change, so a decision never moves the row under the
  // pointer, and a query decided out of the filter (approved under Waiting) stays, showing what was
  // decided, with its window open. seen is every row last read; decided is what this admin did.
  const [decided, setDecided] = useState<Record<string, Partial<QueryApproval>>>({})
  const filterKey = JSON.stringify(filters)
  const [placed, setPlaced] = useState<{ data: unknown; filters: string; keys: string[]; seen: Record<string, QueryApproval> }>({ data: undefined, filters: '', keys: [], seen: {} })
  let now = placed
  // Adjusted while rendering when an answer or the filters change, as React advises for state derived from props.
  if (placed.data !== list.data || placed.filters !== filterKey) {
    const fresh = (list.data?.pages.flatMap((p) => p.items) ?? []).slice().sort(order)
    const seen = { ...placed.seen, ...Object.fromEntries(fresh.map((q) => [queryKey(q), q])) }
    const keys = placed.filters === filterKey ? [...placed.keys, ...fresh.map(queryKey).filter((k) => !placed.keys.includes(k))] : fresh.map(queryKey)
    now = { data: list.data, filters: filterKey, keys, seen }
    setPlaced(now)
  }
  const items = useMemo(() => {
    const fresh = new Set((list.data?.pages.flatMap((p) => p.items) ?? []).map(queryKey))
    return now.keys.flatMap((k) => {
      const q = now.seen[k]
      if (!q) return []
      return [fresh.has(k) ? q : { ...q, ...decided[k] }]
    })
  }, [now, list.data, decided])
  const filtered = !!(filters.state || sourceName || filters.under || filters.drop)
  const waiting = (sources.data ?? []).reduce((n, s) => n + (s.usage?.waiting ?? 0), 0)

  const bindings = useMemo(() => {
    if (source) return [...sortGrants(source.grants).map((g) => ({ kind: g.kind, value: g.value }) as GrantRef), { kind: 'role' } as GrantRef]
    const seen = new Map<string, GrantRef>()
    for (const q of items) for (const r of q.boundTo) seen.set(refKey(r), r)
    return sortGrants([...seen.values()])
  }, [source, items])

  const setFilter = (k: string, v: string) => {
    const p = new URLSearchParams(params)
    if (v) p.set(k, v)
    else p.delete(k)
    // A new filter closes the overlay; opening one is a filter of its own.
    if (k !== 'open') p.delete('open')
    p.delete('focus')
    setParams(p)
  }
  const openKey = params.get('open')
  const open = openKey ? items.find((q) => queryKey(q) === openKey) : undefined

  async function approve(q: QueryApproval) {
    setNotice(null)
    try {
      await decide.mutateAsync({ q: { drop: q.drop.id, source: q.source.id, hash: q.hash }, approve: true })
      setDecided((d) => ({ ...d, [queryKey(q)]: { state: 'approved', decidedBy: me.data?.email, decidedAt: new Date().toISOString(), reason: '' } }))
      setNotice({ text: `Approved ${q.name} on ${q.drop.slug}. Its owner and editors are told.` })
    } catch (e) {
      setNotice({ text: `${q.name} could not be approved. ${detailOf(e as Error)}`, alert: true })
    }
  }

  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center gap-3">
        <div role="radiogroup" aria-label="State" className="flex flex-wrap gap-1.5">
          {states.map((s) => {
            const on = (filters.state ?? '') === s.value
            return (
              <label key={s.word} className={cn('inline-flex h-8 cursor-pointer items-center gap-1.5 rounded-full border px-3 text-sm focus-within:outline-2 focus-within:outline-ring', on ? 'border-accent-line bg-accent-soft font-semibold text-brand-strong' : 'border-input')}>
                <input type="radio" name="query-state" aria-label={s.word} className="sr-only" checked={on} onChange={() => setFilter('state', s.value)} />
                {s.word}
                {s.value === 'pending' && waiting > 0 && <span className="font-mono text-[11px] tabular-nums">{waiting}</span>}
              </label>
            )
          })}
        </div>
        <div className="ml-auto flex flex-wrap items-center gap-2">
          <Select aria-label="Source" className="h-8" value={sourceName} onChange={(e) => setFilter('source', e.target.value)}>
            <option value="">Source: Any</option>
            {(sources.data ?? []).map((s) => (
              <option key={s.id} value={s.name}>{`Source: ${s.name}`}</option>
            ))}
          </Select>
          <Select aria-label="Runs under" className="h-8" value={filters.under ?? ''} onChange={(e) => setFilter('under', e.target.value)}>
            <option value="">Runs under: Any</option>
            {bindings.map((r) => (
              <option key={refKey(r)} value={refKey(r)}>
                {`Runs under: ${r.kind === 'role' ? 'Role' : r.kind === 'email' ? r.value : grantKindUI(r.kind).short(r.value ?? '')}`}
              </option>
            ))}
          </Select>
          <Input aria-label="Filter by drop" placeholder="Filter by drop" className="h-8 w-[220px]" value={params.get('drop') ?? ''} onChange={(e) => setFilter('drop', e.target.value)} />
        </div>
      </div>
      <p className="text-sm text-muted-foreground">{list.data ? (filtered ? `${plural(items.length, 'query', 'queries')} ${items.length === 1 ? 'matches' : 'match'}` : plural(items.length, 'query', 'queries')) : ''}</p>
      <p role={notice?.alert ? 'alert' : 'status'} className={cn('text-sm empty:hidden', notice?.alert && 'text-danger')}>
        {notice?.text}
      </p>
      {(list.isPending || !ready) && !list.isError && <SkeletonRows label="Loading queries" rows={5} />}
      {list.isError && <LoadFailed what="The queries could not be loaded." onRetry={() => void list.refetch()} />}
      {list.data && items.length === 0 &&
        (filtered ? (
          <EmptyState icon={<Filter aria-hidden="true" />} title="No queries match these filters" action={<Button variant="outline" onClick={() => setParams(new URLSearchParams())}>Clear filters</Button>} />
        ) : (
          <EmptyState icon={<Database aria-hidden="true" />} title="No queries yet" help="Queries appear here once a drop that reads a source is deployed." />
        ))}
      {items.length > 0 && (
        <div className="overflow-x-auto rounded-card border bg-card">
          <table aria-label="Queries" className="w-full min-w-[1400px] text-left">
            <thead className="text-xs text-muted-foreground uppercase">
              <tr>
                <th scope="col" className={th}>Drop</th>
                <th scope="col" className={th}>Source</th>
                <th scope="col" className={th}>Query</th>
                <th scope="col" className={th}>State</th>
                <th scope="col" className={th}>Runs under</th>
                <th scope="col" className={`${th} text-right`}>Runs, 7 d</th>
                <th scope="col" className={`${th} text-right`}>Errors, 7 d</th>
                <th scope="col" className={`${th} text-right`}>Average</th>
                <th scope="col" className={`${th} text-right`}>Slowest</th>
                <th scope="col" className={th}>Last run</th>
                <th scope="col" className={th}>Deployed by</th>
                <th scope="col" className={th}>
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {items.map((q) => {
                const st = q.stats7d
                const k = queryKey(q)
                const line2 = q.state === 'blocked' || q.state === 'denied' ? q.reason : ''
                return (
                  <tr key={k} className="relative h-[52px] border-t hover:bg-subtle">
                    <td className="px-3 py-1.5 font-mono text-[13px]">{q.drop.slug}</td>
                    <td className="px-3 py-1.5 font-mono text-[13px]">{q.source.name}</td>
                    <td className="max-w-[320px] px-3 py-1.5">
                      <span className="flex items-center gap-1">
                        <button type="button" data-query={k} onKeyDown={rowKeys('data-query')} onClick={() => setFilter('open', k)} className="truncate font-mono text-[13px] font-semibold outline-none after:absolute after:inset-0 after:content-[''] focus-visible:after:outline-2 focus-visible:after:-outline-offset-2 focus-visible:after:outline-ring">
                          {q.name}
                        </button>
                        {q.note && <NoteMark name={`${q.name} on ${q.drop.slug}`} note={q.note} onOpen={() => setParams(new URLSearchParams({ ...Object.fromEntries(params), open: k, focus: 'note' }))} />}
                      </span>
                      {line2 && <span className="block truncate text-xs text-muted-foreground">{line2}</span>}
                    </td>
                    <td className="px-3 py-1.5">
                      <StateChip state={q.state} />
                    </td>
                    <td className="max-w-[140px] px-3 py-1.5 text-sm">
                      <span className="sr-only">{q.boundTo.some((r) => r.kind === 'role') ? "Runs with the role's full access" : `Runs under ${bindingSentence(q.boundTo)}`}</span>
                      <span aria-hidden="true" className="flex items-center gap-1 truncate" title={q.boundTo.some((r) => r.kind === 'role') ? "Runs with the role's full access" : `Runs under ${bindingSentence(q.boundTo)}`}>
                          {q.boundTo.length === 1 && <KindIcon kind={q.boundTo[0].kind} />}
                          <span className="truncate">{bindingCell(q.boundTo)}</span>
                        </span>
                    </td>
                    <td className={num}>{st.runs}</td>
                    <td className={cn(num, st.errors > 0 && 'text-danger')}>{st.errors}</td>
                    <td className={num}>{st.runs ? shortMs(st.avgMs) : <span className="sr-only">No runs</span>}</td>
                    <td className={num}>{st.runs ? shortMs(st.maxMs) : <span className="sr-only">No runs</span>}</td>
                    <td className="px-3 py-1.5 text-sm whitespace-nowrap">{st.lastRunAt ? <span title={st.lastRunAt}>{relative(new Date(), new Date(st.lastRunAt))}</span> : <span className="text-muted-foreground">Never</span>}</td>
                    <td className="max-w-[180px] truncate px-3 py-1.5 text-sm" title={q.deployedBy}>
                      {q.deployedBy}
                    </td>
                    <td className="relative z-10 px-3 py-1.5 whitespace-nowrap">
                      {q.state === 'pending' && (
                        <span className="flex gap-1.5">
                          <Button size="sm" aria-label={`Approve ${q.name} on ${q.drop.slug}`} disabled={decide.isPending} onClick={() => void approve(q)}>
                            Approve
                          </Button>
                          <Button size="sm" variant="outline" aria-label={`Deny ${q.name} on ${q.drop.slug}…`} onClick={() => setParams(new URLSearchParams({ ...Object.fromEntries(params), open: k, focus: 'deny' }))}>
                            Deny…
                          </Button>
                        </span>
                      )}
                    </td>
                  </tr>
                )
              })}
            </tbody>
          </table>
        </div>
      )}
      {list.hasNextPage && (
        <Button variant="outline" loading={list.isFetchingNextPage} onClick={() => void list.fetchNextPage()}>
          Load more
        </Button>
      )}
      {open && (
        <QueryOverlay
          key={openKey}
          query={open}
          sources={sources.data ?? []}
          items={items}
          focus={params.get('focus') as 'note' | 'deny' | null}
          onOpen={(q) => setFilter('open', queryKey(q))}
          onDecided={(q, state, reason) => setDecided((d) => ({ ...d, [queryKey(q)]: { state, reason, decidedBy: me.data?.email, decidedAt: new Date().toISOString() } }))}
          returnFocus={() => document.querySelector<HTMLElement>(`[data-query="${CSS.escape(openKey ?? '')}"]`)}
          onClose={() => {
            const p = new URLSearchParams(params)
            p.delete('open')
            p.delete('focus')
            setParams(p)
          }}
        />
      )}
    </div>
  )
}

/** KindIcon is a registered kind's icon beside a binding, nothing for a person or the role. */
function KindIcon({ kind }: { kind: string }) {
  const Icon = grantKindUI(kind).icon
  return Icon ? <Icon className="size-3.5 shrink-0" aria-hidden="true" /> : null
}
