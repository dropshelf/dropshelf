import { ChevronRight, Search } from 'lucide-react'
import { useMemo, useState } from 'react'
import type { CatalogRelation, ScopeEntry } from '../../api/types'
import { listWords, plural } from '../../lib/connectors'
import Checkbox from '../ui/Checkbox'
import { Input } from '../ui/Input'
import { cn } from '../ui/cn'

const LIMIT = 200

type Schema = { db?: string; name: string; rels: CatalogRelation[] }

const schemaKey = (db: string | undefined, schema: string) => `${db ?? ''}|${schema}`
const relName = (r: { schema: string; name: string }) => `${r.schema}.${r.name}`

function isSchemaEntry(e: ScopeEntry, db: string | undefined, schema: string) {
  return !e.table && (e.database ?? '') === (db ?? '') && e.schema === schema
}
function isTableEntry(e: ScopeEntry, r: CatalogRelation) {
  return !!e.table && (e.database ?? '') === (r.database ?? '') && e.schema === r.schema && e.table === r.name
}
function entry(db: string | undefined, schema: string, table?: string): ScopeEntry {
  return { ...(db ? { database: db } : {}), schema, ...(table ? { table } : {}) }
}

/** ChangedWord follows a line that differs from what was saved. */
function ChangedWord() {
  return <span className="text-xs font-medium text-accent-text">Changed</span>
}

/**
 * ScopeTree is one grant's scope over what the role can read: Postgres in schemas and their tables,
 * Snowflake in databases first. A schema is ticked whole (which includes tables added later), mixed
 * when tables are ticked one by one, or not at all; a ticked view says what it reads, since a query
 * may read those tables only through it. Entries the catalog no longer lists stay at the end until
 * unticked. saved, when editing, marks the lines that changed since: a soft teal fill and the word
 * Changed, so the colour is not the only sign.
 *
 * It is a named group of checkboxes, each schema's tables a group of their own, rather than an ARIA
 * tree: a tree promises arrow-key navigation, which this does not have yet, and every box is
 * reachable with Tab.
 */
export default function ScopeTree({ label, catalog, entries, saved, onChange }: { label: string; catalog: CatalogRelation[]; entries: ScopeEntry[]; saved?: ScopeEntry[]; onChange: (e: ScopeEntry[]) => void }) {
  const [filter, setFilter] = useState('')
  const [open, setOpen] = useState<Set<string>>(() => new Set(entries.map((e) => schemaKey(e.database, e.schema ?? ''))))
  const [more, setMore] = useState<Set<string>>(new Set())
  const [split, setSplit] = useState('')

  const schemas = useMemo(() => {
    const by = new Map<string, Schema>()
    for (const r of catalog) {
      const k = schemaKey(r.database, r.schema)
      if (!by.has(k)) by.set(k, { db: r.database, name: r.schema, rels: [] })
      by.get(k)!.rels.push(r)
    }
    for (const s of by.values()) s.rels.sort((a, b) => a.name.localeCompare(b.name))
    return [...by.values()].sort((a, b) => (a.db ?? '').localeCompare(b.db ?? '') || a.name.localeCompare(b.name))
  }, [catalog])

  const q = filter.trim().toLowerCase()
  const matching = (s: Schema) => (q ? s.rels.filter((r) => r.name.toLowerCase().includes(q) || relName(r).toLowerCase().includes(q)) : s.rels)
  const shownSchemas = q ? schemas.filter((s) => s.name.toLowerCase().includes(q) || matching(s).length > 0) : schemas
  const matchCount = q ? shownSchemas.reduce((n, s) => n + matching(s).length, 0) : 0

  const missing = entries.filter((e) => (e.table ? !catalog.some((r) => isTableEntry(e, r)) : !schemas.some((s) => isSchemaEntry(e, s.db, s.name))))
  const isOpen = (s: Schema) => !!q || open.has(schemaKey(s.db, s.name))
  const changed = (has: boolean, had: boolean) => saved !== undefined && has !== had
  const dbs = new Set(schemas.map((s) => s.db).filter(Boolean))

  function tickSchema(s: Schema, on: boolean) {
    const rest = entries.filter((e) => (e.database ?? '') !== (s.db ?? '') || e.schema !== s.name)
    onChange(on ? [...rest, entry(s.db, s.name)] : rest)
    setSplit('')
  }

  function tickTable(s: Schema, r: CatalogRelation, on: boolean) {
    const whole = entries.some((e) => isSchemaEntry(e, s.db, s.name))
    if (whole && !on) {
      // Unticking one table of a whole schema keeps the others, one by one.
      const rest = entries.filter((e) => !isSchemaEntry(e, s.db, s.name))
      onChange([...rest, ...s.rels.filter((x) => x !== r).map((x) => entry(x.database, x.schema, x.name))])
      setSplit(s.name)
      return
    }
    onChange(on ? [...entries, entry(r.database, r.schema, r.name)] : entries.filter((e) => !isTableEntry(e, r)))
  }

  const viewLine = (r: CatalogRelation) => {
    const deps = r.dependsOn ?? []
    if (deps.length === 0) return 'Which tables this view reads is not known. Queries can still read the view.'
    const ticked = (d: string) => entries.some((e) => (e.table ? `${e.schema}.${e.table}` === d : d.startsWith(`${e.schema}.`)))
    const through = deps.filter((d) => !ticked(d))
    const reads = `Reads ${listWords(deps)}.`
    return through.length ? `${reads} This grant can read them only through the view.` : reads
  }

  return (
    <div className="space-y-2">
      <div className="relative">
        <Search className="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-faint" aria-hidden="true" />
        <Input
          aria-label="Filter tables"
          placeholder="Filter tables"
          className="w-full pl-8"
          value={filter}
          // Esc empties a filter that has text before it closes the window.
          data-escape-stays={filter ? '' : undefined}
          onKeyDown={(e) => {
            if (e.key === 'Escape' && filter) setFilter('')
          }}
          onChange={(e) => setFilter(e.target.value)}
        />
      </div>
      {q && (
        <p role="status" className="font-mono text-xs text-text-muted">
          {matchCount} match
        </p>
      )}
      <div role="group" aria-label={label} className="max-h-[360px] overflow-y-auto rounded-card py-1 shadow-[0_0_0_1px_var(--line)]">
        {shownSchemas.map((s, i) => {
          const k = schemaKey(s.db, s.name)
          const whole = entries.some((e) => isSchemaEntry(e, s.db, s.name))
          const some = !whole && s.rels.some((r) => entries.some((e) => isTableEntry(e, r)))
          const wasWhole = saved?.some((e) => isSchemaEntry(e, s.db, s.name)) ?? false
          const rels = matching(s)
          const limited = more.has(k) ? rels : rels.slice(0, LIMIT)
          const firstOfDb = dbs.size > 0 && (i === 0 || shownSchemas[i - 1].db !== s.db)
          return (
            <div key={k}>
              {firstOfDb && (
                <div className="flex h-8 items-center gap-2 px-2 font-mono text-label font-semibold">
                  {s.db}
                  <span className="ml-auto font-sans text-xs font-normal text-text-muted">{plural(schemas.filter((x) => x.db === s.db).length, 'schema')}</span>
                </div>
              )}
              <div className={cn('flex h-8 items-center gap-2 pr-2', changed(whole, wasWhole) ? 'bg-accent-soft' : 'hover:bg-hover', dbs.size ? 'pl-7' : 'pl-2')}>
                <button
                  type="button"
                  aria-label={`${isOpen(s) ? 'Close' : 'Open'} ${s.name}`}
                  aria-expanded={isOpen(s)}
                  onClick={() => setOpen((o) => (o.has(k) ? new Set([...o].filter((x) => x !== k)) : new Set([...o, k])))}
                  className="grid size-5 place-items-center rounded-sm text-text-muted hover:text-text focus-ring"
                >
                  <ChevronRight className={cn('size-4 transition-transform', isOpen(s) && 'rotate-90')} aria-hidden="true" />
                </button>
                <Checkbox label={s.name} className="font-mono text-label" checked={whole ? true : some ? 'indeterminate' : false} onCheckedChange={(c) => tickSchema(s, c === true)} />
                {changed(whole, wasWhole) && <ChangedWord />}
                <span className="ml-auto text-xs text-text-muted">{plural(s.rels.length, 'table')}</span>
              </div>
              {isOpen(s) &&
                limited.map((r) => {
                  const one = entries.some((e) => isTableEntry(e, r))
                  const has = whole || one
                  const had = (saved ?? []).some((e) => isSchemaEntry(e, s.db, s.name) || isTableEntry(e, r))
                  return (
                    <div key={r.name} className={changed(has, had) ? 'bg-accent-soft' : 'hover:bg-hover'}>
                      <div className={cn('flex h-8 items-center gap-2 pr-2', dbs.size ? 'pl-[68px]' : 'pl-12')}>
                        <Checkbox label={relName(r)} hideLabel checked={has} onCheckedChange={(c) => tickTable(s, r, c === true)} />
                        <span className="font-mono text-label">{r.name}</span>
                        {changed(has, had) && <ChangedWord />}
                        <span className="ml-auto text-xs text-text-muted">{r.view ? 'view' : whole ? 'with the schema' : ''}</span>
                      </div>
                      {r.view && has && <p className={cn('pb-1.5 text-xs text-text-muted', dbs.size ? 'pl-[92px]' : 'pl-[72px]')}>{viewLine(r)}</p>}
                    </div>
                  )
                })}
              {isOpen(s) && rels.length > limited.length && (
                <button type="button" onClick={() => setMore((m) => new Set([...m, k]))} className="ml-12 h-8 rounded-sm text-xs font-medium text-accent-text hover:underline focus-ring">
                  Show {rels.length - limited.length} more
                </button>
              )}
            </div>
          )
        })}
        {missing.length > 0 && (
          <div className="border-t border-line py-1">
            {missing.map((e) => {
              const name = e.table ? `${e.schema}.${e.table}` : (e.schema ?? '')
              return (
                <div key={name} className="flex items-start gap-2 px-2 py-1 text-xs text-text-muted">
                  <Checkbox label={name} hideLabel checked onCheckedChange={() => onChange(entries.filter((x) => x !== e))} />
                  <span>
                    <span className="font-mono line-through">{name}</span> is not in the catalog any more. It stays in this grant until you untick it.
                  </span>
                </div>
              )
            })}
          </div>
        )}
      </div>
      <p role="status" className="text-xs text-warning empty:hidden">
        {split && `${split} is no longer ticked as a whole, so tables added to it later are not in this grant.`}
      </p>
    </div>
  )
}
