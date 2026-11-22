import { ChevronRight, Database, Image, Plug } from 'lucide-react'
import { useEffect, useRef, useState, type ReactNode } from 'react'
import { useLocation } from 'react-router'
import { useDropQueries } from '../../api/connectors'
import { useDropDB, useDropAssets } from '../../api/queries'
import type { Drop, DropQuery, Instance } from '../../api/types'
import DataCard from '../drop/DataCard'
import AssetsCard from '../drop/AssetsCard'
import { assetsSummary, savedSummary } from '../../lib/dataSummary'
import { listWords, plural } from '../../lib/connectors'
import Button from '../ui/Button'
import { cn } from '../ui/cn'
import StateChip from '../connectors/StateChip'
import { Slot } from '../Slot'
import { sectionHead, sectionTitle } from './box'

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
  if (q.tool) return `Calls ${q.tool} with each visitor's own access`
  if (q.boundTo.some((r) => r.kind === 'role')) return "Runs with the role's full access"
  return `Runs under: ${listWords(q.boundTo.map((r) => (r.kind === 'everyone' ? 'Everyone' : (r.value ?? ''))))}`
}

type Kind = 'saved' | 'assets' | 'src'

/**
 * Row is one kind of data as a summary row (design-system.html, Drop settings, .drows): a 28px tile
 * with the kind's icon, its name and a one-line summary, and a chevron. It is collapsed by default
 * and opens in place; the body mounts only while open, so a closed row costs nothing past its summary.
 */
function Row({ kind, icon, title, summary, open, onToggle, children }: { kind: Kind; icon: ReactNode; title: string; summary: ReactNode; open: boolean; onToggle: () => void; children: ReactNode }) {
  const id = `data-${kind}`
  return (
    <div>
      <button type="button" aria-expanded={open} aria-controls={id} onClick={onToggle} className="grid w-full cursor-pointer grid-cols-[28px_1fr_16px] items-center gap-2.5 px-3 py-2.5 text-left transition-colors duration-[120ms] hover:bg-hover focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-focus">
        <span aria-hidden="true" className={cn('grid size-7 place-items-center rounded-md [&_svg]:size-[15px]', kind === 'saved' ? 'bg-accent-soft text-accent-text' : 'bg-sunken text-text-muted shadow-[inset_0_0_0_1px_var(--line)]')}>
          {icon}
        </span>
        <span className="grid min-w-0">
          <span className="text-label font-medium">{title}</span>
          <span className="truncate text-xs text-text-muted">{summary}</span>
        </span>
        <ChevronRight aria-hidden="true" className={cn('size-4 text-faint transition-transform duration-[120ms] motion-reduce:transition-none', open && 'rotate-90')} />
      </button>
      <div id={id} hidden={!open} className="pr-3 pb-3 pl-[50px]">
        {open && children}
      </div>
    </div>
  )
}

/**
 * DataSection is Settings' Data (design-system.html, Drop settings; what each row shows is still
 * open, design/explorations/data-section-explorations.html): one
 * heading for everything the drop keeps or reads, and one collapsed summary row per kind that
 * applies. Saved data is the drop database, when the instance has it on; Uploaded assets, when uploaded
 * assets are on; Connected sources, the live version's queries, when connectors are on and there
 * are some. With none of them the section is absent. A notification opens it at #query-<name>,
 * which opens Connected sources and rings that query.
 */
export default function DataSection({ drop, instance, className = '' }: { drop: Drop; instance: Instance; className?: string }) {
  const location = useLocation()
  const limits = instance.platform?.db?.enabled ? instance.platform.db.limits : undefined
  const assetsOn = instance.platform?.assets?.enabled === true
  const srcOn = instance.platform?.connectors?.enabled === true && drop.currentDeploy !== null
  const db = useDropDB(drop.slug, !!limits)
  const assets = useDropAssets(drop.slug, assetsOn)
  const queries = useDropQueries(drop.slug, srcOn)
  const asked = /^#query-(.+)$/.exec(location.hash)?.[1]
  const wanted = asked ? safeDecode(asked) : undefined
  const [open, setOpen] = useState<Partial<Record<Kind, boolean>>>({})
  const isOpen = (k: Kind) => open[k] ?? (k === 'src' && !!wanted)
  const toggle = (k: Kind) => setOpen({ ...open, [k]: !isOpen(k) })

  const srcList = queries.data ?? []
  const showSrc = srcOn && (queries.isPending || queries.isError || srcList.length > 0)
  if (!limits && !assetsOn && !showSrc) return null

  const waiting = srcList.filter((q) => q.state === 'pending').length
  const blocked = srcList.filter((q) => q.state === 'blocked').length
  return (
    <section data-section="data" tabIndex={-1} aria-labelledby="data-heading" className={cn('outline-none', className)}>
      <div className={sectionHead}>
        <h3 id="data-heading" className={sectionTitle}>
          Data
        </h3>
      </div>
      <div className="overflow-hidden rounded-card shadow-[0_0_0_1px_var(--line)] [&>*+*]:shadow-[0_-1px_0_var(--line)]">
        {limits && (
          <Row kind="saved" icon={<Database />} title="Saved data" open={isOpen('saved')} onToggle={() => toggle('saved')}
            summary={db.isPending ? 'Loading' : db.isError ? 'Could not be loaded' : savedSummary(db.data, limits)}>
            <DataCard drop={drop} />
          </Row>
        )}
        {assetsOn && (
          <Row kind="assets" icon={<Image />} title="Uploaded assets" open={isOpen('assets')} onToggle={() => toggle('assets')}
            summary={assets.isPending ? 'Loading' : assets.isError ? 'Could not be loaded' : assetsSummary(assets.data.pages, assets.hasNextPage)}>
            <AssetsCard drop={drop} />
          </Row>
        )}
        {showSrc && (
          <Row kind="src" icon={<Plug />} title="Connected sources" open={isOpen('src')} onToggle={() => toggle('src')}
            summary={queries.isPending ? 'Loading' : queries.isError ? 'Could not be loaded' : (
              <>
                {plural(srcList.length, 'query', 'queries')}
                {waiting > 0 && ` · ${waiting} waiting for an admin`}
                {blocked > 0 && <span className="text-danger">{` · ${blocked} blocked`}</span>}
              </>
            )}>
            <QueryList drop={drop} queries={queries} wanted={wanted} />
            <Slot name="drop.data.sources" slug={drop.slug} />
          </Row>
        )}
      </div>
    </section>
  )
}

/**
 * QueryList is the body of the Connected sources row (design connectors.md, Data section): the live
 * version's queries, read only, with what each runs under and why one that is not running is not.
 * The drop's managers see a blocked query's reason; the admins' notes never show here.
 */
function QueryList({ drop, queries, wanted }: { drop: Drop; queries: ReturnType<typeof useDropQueries>; wanted?: string }) {
  const ringRef = useRef<HTMLLIElement>(null)
  // The ringed query comes into view once the list has loaded, as a comment a notification opened does.
  useEffect(() => {
    if (!queries.data || !ringRef.current) return
    ringRef.current.scrollIntoView?.({ block: 'center' })
    ringRef.current.focus({ preventScroll: true })
  }, [queries.data, wanted])
  const version = drop.currentDeploy?.version

  if (queries.isPending) {
    return (
      <>
        <p role="status" className="sr-only">
          Loading queries
        </p>
        <div aria-hidden="true" className="h-12 rounded-md bg-sunken" />
      </>
    )
  }
  if (queries.isError) {
    return (
      <div className="space-y-2">
        <p className="text-label text-danger">The queries could not be loaded.</p>
        <Button size="sm" variant="secondary" onClick={() => void queries.refetch()}>
          Try again
        </Button>
      </div>
    )
  }
  const list = queries.data
  // A call that waits for a member's access can be run with the reader's own: they manage the drop.
  return (
    <div className="space-y-2">
      {wanted && !list.some((q) => q.name === wanted) && <p className="text-label text-text-muted">That query is no longer in the published version.</p>}
      <ul aria-label="Queries" className="[&>li+li]:shadow-[0_-1px_0_var(--line)]">
        {list.map((q) => {
          const ringed = q.name === wanted
          return (
            <li ref={ringed ? ringRef : undefined} key={q.name} id={`query-${q.name}`} data-ringed={ringed || undefined} tabIndex={ringed ? -1 : undefined} className={cn('space-y-0.5 rounded-sm py-2 outline-none', ringed && 'px-2 outline-2 -outline-offset-2 outline-focus')}>
              <div className="flex items-center gap-2">
                <span className="font-mono text-xs font-medium text-text">{q.name}</span>
                <StateChip state={q.state} />
              </div>
              <p className="text-xs text-text-muted">{`${q.source} · ${cacheWords(q.cache)} · ${runsWords(q)}`}</p>
              <p className="text-xs text-text-muted">{underWords(q)}</p>
              <StateLine q={q} />
            </li>
          )
        })}
      </ul>
      <p className="text-xs text-text-muted">{`The queries of the published version${version ? `, v${version}` : ''}. They change when you deploy.`}</p>
    </div>
  )
}

function StateLine({ q }: { q: DropQuery }) {
  switch (q.state) {
    case 'pending':
      return (
        <p className="text-xs">
          <span className="text-warning">Waiting for an admin.</span> <span className="text-text-muted">It runs on preview addresses meanwhile.</span>
        </p>
      )
    case 'denied':
      return q.reason ? (
        <div className="text-xs">
          <p>Denied by an admin:</p>
          <blockquote className="mt-1 rounded-sm bg-sunken px-2 py-1">{q.reason}</blockquote>
        </div>
      ) : (
        <p className="text-xs">Denied by an admin. No reason was given.</p>
      )
    case 'blocked':
      if (q.tool) return <p className="text-xs">Blocked. It {q.reason}.</p>
      return q.reason.startsWith(UNCHECKED) ? (
        <p className="text-xs">Blocked. It {q.reason}.</p>
      ) : (
        <p className="text-xs">
          Blocked. It {q.reason}. <span className="text-text-muted">The grant the query runs under no longer covers it. An admin can widen that grant, or someone the grants cover can deploy it again.</span>
        </p>
      )
    default:
      return null
  }
}

function safeDecode(s: string): string | undefined {
  try {
    return decodeURIComponent(s)
  } catch {
    return undefined
  }
}
