import { ChevronRight, Database, Image, Plug } from 'lucide-react'
import { useState, type ReactNode } from 'react'
import { useLocation } from 'react-router'
import { useDropQueries } from '../../api/connectors'
import { useDropDB, useDropAssets } from '../../api/queries'
import type { Drop, DropQuery, Instance } from '../../api/types'
import DataCard, { Size } from '../drop/DataCard'
import AssetsCard from '../drop/AssetsCard'
import { assetKinds, bytesByKind } from '../drop/assetKinds'
import { formatBinary, formatLimit } from '../../lib/format'
import { cn } from '../ui/cn'
import { Slot } from '../Slot'
import QuerySources from './QuerySources'
import { sectionHead, sectionTitle } from './box'

type Kind = 'saved' | 'assets' | 'src'

// At this share of its limit a row's numbers turn amber: it needs attention soon.
const NEAR = 0.8

/**
 * Row is one kind of data as a smart row (design explorations/data-section-explorations.html): a
 * grey 28px tile with the kind's icon, its name with its numbers at the right, an optional meter
 * under them, and a chevron. It is collapsed by default and opens in place; the body mounts only
 * while open, so a closed row costs nothing past its numbers.
 */
function Row({ kind, icon, title, value, meter, empty, open, onToggle, children }: { kind: Kind; icon: ReactNode; title: string; value: ReactNode; meter?: ReactNode; empty?: string; open: boolean; onToggle: () => void; children: ReactNode }) {
  const id = `data-${kind}`
  // Nothing in it: one quiet word at the right, and nothing to open.
  if (empty) {
    return (
      <div className="grid grid-cols-[28px_minmax(0,1fr)_16px] items-center gap-2.5 p-3">
        <span aria-hidden="true" className="grid size-7 place-items-center rounded-md bg-sunken text-text-muted shadow-[inset_0_0_0_1px_var(--line)] [&_svg]:size-[15px]">
          {icon}
        </span>
        <span className="flex min-w-0 items-center gap-2">
          <span className="text-label font-medium">{title}</span>
          <span className="ml-auto text-xs text-faint">{empty}</span>
        </span>
        <span />
      </div>
    )
  }
  return (
    <div>
      <button type="button" aria-expanded={open} aria-controls={id} onClick={onToggle} className="grid w-full cursor-pointer grid-cols-[28px_minmax(0,1fr)_16px] items-center gap-2.5 p-3 text-left transition-colors duration-[120ms] hover:bg-hover focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-focus">
        <span aria-hidden="true" className="grid size-7 place-items-center rounded-md bg-sunken text-text-muted shadow-[inset_0_0_0_1px_var(--line)] [&_svg]:size-[15px]">
          {icon}
        </span>
        <span className="grid min-w-0 gap-[7px]">
          <span className="flex min-w-0 items-center gap-2">
            <span className="text-label font-medium">{title}</span>
            <span className="ml-auto flex min-w-0 items-center gap-1 font-mono text-xs whitespace-nowrap text-text-muted tabular-nums [&_b]:font-semibold [&_b]:text-text">{value}</span>
          </span>
          {meter}
        </span>
        <ChevronRight aria-hidden="true" className={cn('size-4 text-faint transition-transform duration-[120ms] motion-reduce:transition-none', open && 'rotate-90')} />
      </button>
      <div id={id} hidden={!open} className="px-3 pb-3">
        {open && children}
      </div>
    </div>
  )
}

/** Meter is a row's 4px bar: parts of a whole, each a share of max. It is a picture of the numbers beside it. */
function Meter({ parts, max, label }: { parts: { fill: string; bytes: number }[]; max: number; label: string }) {
  return (
    <span aria-hidden="true" title={label} className="flex h-1 overflow-hidden rounded-full bg-line-strong">
      {parts.map((p, i) =>
        p.bytes > 0 ? <i key={i} className={cn('block h-full first:rounded-l-full', p.fill)} style={{ width: `${Math.max(1, Math.min(100, max > 0 ? (p.bytes / max) * 100 : 0))}%` }} /> : null,
      )}
    </span>
  )
}

/** Used is "<b>642</b> kB / 50 MB", amber near the limit. */
function Used({ used, max }: { used: number; max: number }) {
  return (
    <span className={cn(max > 0 && used / max >= NEAR && 'text-warning [&_b]:text-warning')}>
      <Size n={used} format={formatBinary} /> / {formatLimit(max)}
    </span>
  )
}

/** StateCount is one of Connected sources' closed chips: a dot and a count, its meaning in words for a screen reader and on hover. */
function StateCount({ n, tone, words }: { n: number; tone: 'danger' | 'warning' | 'success'; words: string }) {
  const tones = { danger: 'bg-danger-soft text-danger', warning: 'bg-warning-soft text-warning', success: 'bg-success-soft text-success' }
  return (
    <span title={`${n} ${words}`} className={cn("inline-flex h-5 items-center gap-[5px] rounded-sm px-[7px] font-sans text-[11px] font-medium before:size-1.5 before:shrink-0 before:rounded-full before:bg-current before:content-['']", tones[tone])}>
      {n}
      <span className="sr-only">{` ${words}`}</span>
    </span>
  )
}

function SourceCounts({ list }: { list: DropQuery[] }) {
  const n = (...s: DropQuery['state'][]) => list.filter((q) => s.includes(q.state)).length
  const bad = n('blocked', 'denied')
  const waiting = n('pending')
  const running = n('approved')
  return (
    <>
      {bad > 0 && <StateCount n={bad} tone="danger" words="blocked or denied" />}
      {waiting > 0 && <StateCount n={waiting} tone="warning" words="waiting for an admin" />}
      {running > 0 && <StateCount n={running} tone="success" words="running" />}
    </>
  )
}

/**
 * DataSection is Settings' Data (design explorations/data-section-explorations.html, the final
 * pick): one heading for everything the drop keeps or reads, and one smart row per kind that applies,
 * in one rounded group. Saved data, when the instance has the drop database on, says its size against
 * its limit; Uploaded assets, when uploaded assets are on, its storage against its limit split by
 * type; Connected sources, when connectors are on and the live version has queries, a chip per state
 * with its count. With none of them the section is absent. A notification opens it at #query-<name>,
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

  const loading = (q: { isPending: boolean; isError: boolean }) => (q.isPending ? 'Loading' : 'Could not be loaded')

  let savedValue: ReactNode = loading(db)
  let savedMeter: ReactNode = null
  if (limits && db.data) {
    const max = db.data.limits?.maxBytesPerDrop ?? limits.maxBytesPerDrop
    savedValue = <Used used={db.data.bytes} max={max} />
    savedMeter = <Meter parts={[{ fill: 'bg-accent', bytes: db.data.bytes }]} max={max} label={`${formatBinary(db.data.bytes)} of ${formatLimit(max)} used`} />
  }
  let assetsValue: ReactNode = loading(assets)
  let assetsMeter: ReactNode = null
  if (assets.data) {
    const usage = assets.data.pages[0].usage
    const by = bytesByKind(assets.data.pages.flatMap((p) => p.items))
    // What is stored but not listed yet (a later page, an upload in progress) is drawn plain.
    const rest = Math.max(0, usage.usedBytes - by.video - by.image - by.other)
    const parts = [...assetKinds.map((k) => ({ fill: k.fill, bytes: by[k.key] })), { fill: 'bg-faint', bytes: rest }]
    assetsValue = <Used used={usage.usedBytes} max={usage.maxBytes} />
    assetsMeter = <Meter parts={parts} max={usage.maxBytes} label={`${formatBinary(usage.usedBytes)} of ${formatLimit(usage.maxBytes)} used. An asset is at most ${formatLimit(usage.maxFileBytes)}.`} />
  }
  const srcValue: ReactNode = queries.data ? <SourceCounts list={srcList} /> : loading(queries)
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
            value={savedValue} meter={savedMeter} empty={db.data && db.data.collections.length === 0 ? 'No data' : undefined}>
            <DataCard drop={drop} />
          </Row>
        )}
        {assetsOn && (
          <Row kind="assets" icon={<Image />} title="Uploaded assets" open={isOpen('assets')} onToggle={() => toggle('assets')}
            value={assetsValue} meter={assetsMeter} empty={assets.data && assets.data.pages[0].usage.usedBytes === 0 && assets.data.pages[0].items.length === 0 ? 'No assets' : undefined}>
            <AssetsCard drop={drop} />
          </Row>
        )}
        {showSrc && (
          <Row kind="src" icon={<Plug />} title="Connected sources" open={isOpen('src')} onToggle={() => toggle('src')}
            value={srcValue}>
            <QuerySources drop={drop} queries={queries} wanted={wanted} />
            <Slot name="drop.data.sources" slug={drop.slug} />
          </Row>
        )}
      </div>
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
