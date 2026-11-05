import { useEffect, useRef } from 'react'
import { useLocation } from 'react-router'
import { useDropQueries } from '../../api/connectors'
import type { Drop, DropQuery, Instance } from '../../api/types'
import { listWords, plural } from '../../lib/connectors'
import Button from '../ui/Button'
import { cn } from '../ui/cn'
import StateChip from '../connectors/StateChip'

const UNCHECKED = 'could not be checked'

/** cacheWords is a query's own cache time as the row says it: "cached 1 h", or the source's. */
function cacheWords(cache: string): string {
  const m = cache.match(/^(\d+)([smhd])$/)
  if (!m) return "the source's cache time"
  const unit = { s: 's', m: 'min', h: 'h', d: 'd' }[m[2] as 's' | 'm' | 'h' | 'd']
  return `cached ${m[1]} ${unit}`
}

/** runsWords is the last seven days in one phrase. */
function runsWords(q: DropQuery): string {
  const r = q.runs7d
  if (!r.runs && !r.errors) return 'no runs in 7 days'
  return `${plural(r.runs, 'run')}${r.errors ? `, ${plural(r.errors, 'error')}` : ''} in 7 days`
}

/** underWords is what a query runs under, in a sentence without icons. */
function underWords(q: DropQuery): string {
  if (q.boundTo.some((r) => r.kind === 'role')) return "Runs with the role's full access"
  return `Runs under: ${listWords(q.boundTo.map((r) => (r.kind === 'everyone' ? 'Everyone' : (r.value ?? ''))))}`
}

/**
 * DataSection is the last section of a drop's Settings (design connectors.md, Data section): the
 * live version's queries, read only, with what each runs under and why one that is not running is
 * not. The drop's managers see a blocked query's reason; the admins' notes never show here. It is
 * absent when connectors are off, nothing is live, or the live version has no queries. A
 * notification opens it at #query-<name>, ringing that query.
 */
export default function DataSection({ drop, instance }: { drop: Drop; instance: Instance }) {
  const location = useLocation()
  const on = instance.platform?.connectors?.enabled === true && drop.currentDeploy !== null
  const queries = useDropQueries(drop.slug, on)
  const asked = /^#query-(.+)$/.exec(location.hash)?.[1]
  const wanted = asked ? safeDecode(asked) : undefined
  const ringRef = useRef<HTMLLIElement>(null)
  // The ringed query comes into view once the list has loaded, as a comment a notification opened does.
  useEffect(() => {
    if (!queries.data || !ringRef.current) return
    ringRef.current.scrollIntoView?.({ block: 'center' })
    ringRef.current.focus({ preventScroll: true })
  }, [queries.data, wanted])
  if (!on) return null

  if (queries.isPending) {
    return (
      <Shell version={drop.currentDeploy?.version}>
        <p role="status" className="sr-only">
          Loading queries
        </p>
        <div aria-hidden="true" className="h-12 rounded-md bg-muted" />
      </Shell>
    )
  }
  if (queries.isError) {
    return (
      <Shell version={drop.currentDeploy?.version}>
        <p className="text-sm text-danger">The queries could not be loaded.</p>
        <Button size="sm" variant="outline" onClick={() => void queries.refetch()}>
          Try again
        </Button>
      </Shell>
    )
  }
  const list = queries.data
  if (list.length === 0) return null
  return (
    <Shell version={drop.currentDeploy?.version}>
      {wanted && !list.some((q) => q.name === wanted) && <p className="text-sm text-muted-foreground">That query is no longer in the live version.</p>}
      <ul className="divide-y rounded-md border">
        {list.map((q) => {
          const ringed = q.name === wanted
          return (
            <li ref={ringed ? ringRef : undefined} key={q.name} id={`query-${q.name}`} data-ringed={ringed || undefined} tabIndex={ringed ? -1 : undefined} className={cn('space-y-0.5 px-3 py-2 outline-none', ringed && 'outline-2 -outline-offset-2 outline-ring')}>
              <div className="flex items-center gap-2">
                <span className="font-mono text-[13px] font-semibold">{q.name}</span>
                <StateChip state={q.state} />
              </div>
              <p className="text-xs text-muted-foreground">{`${q.source} · ${cacheWords(q.cache)} · ${runsWords(q)}`}</p>
              <p className="text-xs text-muted-foreground">{underWords(q)}</p>
              <StateLine q={q} />
            </li>
          )
        })}
      </ul>
    </Shell>
  )
}

function StateLine({ q }: { q: DropQuery }) {
  switch (q.state) {
    case 'pending':
      return (
        <p className="text-xs">
          <span className="text-warning">Waiting for an admin.</span> <span className="text-muted-foreground">It runs on preview addresses meanwhile.</span>
        </p>
      )
    case 'denied':
      return q.reason ? (
        <div className="text-xs">
          <p>Denied by an admin:</p>
          <blockquote className="mt-1 border-l-2 bg-subtle px-2 py-1">{q.reason}</blockquote>
        </div>
      ) : (
        <p className="text-xs">Denied by an admin. No reason was given.</p>
      )
    case 'blocked':
      return q.reason.startsWith(UNCHECKED) ? (
        <p className="text-xs">Blocked. It {q.reason}.</p>
      ) : (
        <p className="text-xs">
          Blocked. It {q.reason}. <span className="text-muted-foreground">The grant the query runs under no longer covers it. An admin can widen that grant, or someone the grants cover can deploy it again.</span>
        </p>
      )
    default:
      return null
  }
}

function Shell({ version, children }: { version?: number; children: React.ReactNode }) {
  return (
    <section data-section="data" tabIndex={-1} aria-labelledby="data-heading" className="space-y-2 outline-none">
      <h3 id="data-heading" className="text-sm font-semibold">
        Data
      </h3>
      <p className="text-xs text-muted-foreground">{`The queries of the live version${version ? `, v${version}` : ''}. They change when you deploy.`}</p>
      {children}
    </section>
  )
}

function safeDecode(s: string): string | undefined {
  try {
    return decodeURIComponent(s)
  } catch {
    return undefined
  }
}
