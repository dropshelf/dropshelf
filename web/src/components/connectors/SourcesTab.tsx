import TitleCount from '../ui/TitleCount'
import { titleCountName } from '../../lib/format'
import { AlertTriangle, Ban, ChevronRight, Clock, Database, Plus, RefreshCw, Trash2 } from 'lucide-react'
import { useEffect, useState, type ReactNode } from 'react'
import { Link, useLocation, useNavigate } from 'react-router'
import { detailOf } from '../../api/client'
import { RecheckStopped, useBulkConnectors, useSources, type Rechecked } from '../../api/connectors'
import { BatchStopped } from '../../api/queries'
import type { ConnectorSource, Impact } from '../../api/types'
import { configOf, driverName, httpConfigOf, httpSignInWord, kindWord, mcpConfigOf, plural, pointsTo, signInWord, sourceKind, sourcePath } from '../../lib/connectors'
import { Notice, SelectionBar } from '../admin/bits'
import { fold } from '../admin/fold'
import { useSelection, type Selection } from '../admin/useSelection'
import { barAction, stoppedSentence } from '../admin/words'
import Button from '../ui/Button'
import { buttonClass } from '../ui/buttonClass'
import Checkbox from '../ui/Checkbox'
import Dialog from '../ui/Dialog'
import { cn } from '../ui/cn'
import { EmptyState, KindTile, LoadFailed, SkeletonRows } from './bits'
import { AddDatabase } from './DatabaseForm'
import HttpAddPanel from './HttpAddPanel'
import { impactSentence } from './impact'
import McpAddPanel from './McpAddPanel'

const th = 'whitespace-nowrap px-3 py-2 font-medium'
const num = 'whitespace-nowrap px-3 py-2 text-right font-mono text-label tabular-nums'
const sources = (n: number) => plural(n, 'source')
const rowClass = cn(fold.row, fold.selectable, 'has-[:focus-visible]:outline-2 has-[:focus-visible]:-outline-offset-2 has-[:focus-visible]:outline-focus data-[selected]:bg-accent-soft')

/** rechecks sums what the checked sources did and names each one whose check could not run. */
function rechecks(rs: Rechecked[]): { impact: string; failed: string } {
  const total: Impact = { blocked: 0, restored: 0, unchecked: 0, drops: 0 }
  for (const r of rs) {
    total.blocked += r.impact.blocked
    total.restored += r.impact.restored
    total.unchecked += r.impact.unchecked
  }
  return {
    impact: impactSentence(total, 'checked'),
    failed: rs
      .filter((r) => r.recheckError)
      .map((r) => `${r.name}: ${r.recheckError}`)
      .join(' '),
  }
}

/**
 * SourcesTab is the landing: the sources grouped by kind, Databases then MCP servers, each group a
 * table with the columns its kind has. A database is described by its grants, an MCP server by how
 * members sign in and which tools drops may call. A source of a kind this version does not know
 * comes last, under Other sources, by its kind's own name. A group with no sources is not drawn. Every count
 * is a link to where it is acted on, and a source's name opens its page.
 *
 * One Add source button, in the first group's header, asks the kind first. /admin/connectors/new and /new-mcp open that kind's
 * form over the list.
 *
 * Sources of every group share one selection, for the two actions their routes allow one at a time
 * and that are safe to repeat: Check again, and Delete…, which asks once and leaves out a source kept
 * versions still read. Under 720px of a table's width each row folds to two lines.
 */
export default function SourcesTab() {
  const list0 = useSources()
  const bulk = useBulkConnectors()
  const [said, setSaid] = useState<{ text?: string; alert?: string }>({})
  // sent is how many the last delete sent, once a refusal has shrunk the question to the sources left.
  const [asking, setAsking] = useState<{ chosen: ConnectorSource[]; sent?: number } | null>(null)
  const [choosing, setChoosing] = useState(false)
  const location = useLocation()
  const rest = location.pathname.replace(/^\/admin\/connectors\/?/, '')
  // What the page the reader came from did: it says so here, where the reader now is.
  const { deleted, saved, savedNote, next } = (location.state as { deleted?: string; saved?: string; savedNote?: string; next?: string } | null) ?? {}
  const notice = deleted ? `${deleted} was deleted.` : saved ? `${saved} was saved.${savedNote ? ` ${savedNote}` : ''}` : ''

  const byName = [...(list0.data ?? [])].sort((a, b) => a.name.localeCompare(b.name))
  const databases = byName.filter((s) => sourceKind(s) === 'sql' || sourceKind(s) === 'documents')
  const servers = byName.filter((s) => sourceKind(s) === 'mcp')
  const apis = byName.filter((s) => sourceKind(s) === 'http')
  // A kind this version does not know, added by another one: listed by its own name.
  const others = byName.filter((s) => sourceKind(s) === 'other')
  const list = [...databases, ...servers, ...apis, ...others]
  const sel = useSelection(
    list.map((s) => s.id),
    'sources',
  )
  const chosen = sel.selected.map((id) => list.find((s) => s.id === id)).filter((s): s is ConnectorSource => !!s)
  const busy = bulk.recheck.isPending || bulk.removeSources.isPending

  // After a delete the focus goes to the source that followed the deleted one.
  const loaded = !!list0.data
  useEffect(() => {
    if (next && loaded) document.querySelector<HTMLElement>(`a[href="${sourcePath(next)}"]`)?.focus()
  }, [next, loaded])

  // Nothing here can check the queries of a kind this version does not know, so such a source is
  // left out of the check and of what the check says it did.
  const checkable = chosen.filter((s) => sourceKind(s) !== 'other')

  function checkAgain() {
    const them = checkable
    setSaid({})
    bulk.recheck.mutate(
      { sources: them },
      {
        onSuccess: (rs) => {
          const { impact, failed } = rechecks(rs)
          setSaid({ text: `Checked ${them.length === 1 ? them[0].name : sources(them.length)} again. ${impact}`, alert: failed })
        },
        onError: (e) => {
          // The sources before the refusal were checked all the same, and what that did is said too.
          const done = e instanceof RecheckStopped && e.rechecked.length > 0 ? rechecks(e.rechecked) : null
          const stopped = stoppedSentence(e, them.length, (d, n) => (d ? `Checked ${d} of ${sources(n)} again.` : 'Nothing was checked.'))
          setSaid({ alert: [stopped, done?.impact, done?.failed].filter(Boolean).join(' ') })
        },
      },
    )
  }

  const add = (
    <Button data-add-source="" onClick={() => setChoosing(true)}>
      <Plus aria-hidden="true" />
      Add source
    </Button>
  )

  return (
    <div className="space-y-3">
      <p role="status" className="text-label empty:hidden">
        {notice}
      </p>
      <Notice text={said.text} alert={said.alert} />
      {list0.isPending && <SkeletonRows label="Loading sources" rows={3} />}
      {list0.isError && <LoadFailed what="The sources could not be loaded." detail={detailOf(list0.error)} onRetry={() => void list0.refetch()} />}
      {list0.data && list.length === 0 && <EmptyState icon={<Database aria-hidden="true" />} title="No sources yet" help="Connect a database, an MCP server or an HTTP API." action={add} />}
      {databases.length > 0 && (
        <Group
          title="Databases"
          list={databases}
          sel={sel}
          aside={
            <>
              <Link to="/admin/connectors/grants" className={buttonClass({ variant: 'ghost' })}>
                All grants
              </Link>
              {add}
            </>
          }
          head={
            <>
              <th scope="col" className={th}>Driver</th>
              <th scope="col" className={`${th} text-right`}>Grants</th>
              <th scope="col" className={`${th} text-right`}>Drops</th>
              <th scope="col" className={`${th} text-right`}>Waiting</th>
              <th scope="col" className={`${th} text-right`}>Blocked</th>
              <th scope="col" className={`${th} text-right`}>Errors today</th>
            </>
          }
          row={(s) => <GrantedRow s={s} first={driverName(s.driver)} />}
        />
      )}
      {servers.length > 0 && (
        <Group
          title="MCP servers"
          list={servers}
          sel={sel}
          aside={databases.length === 0 ? add : undefined}
          head={
            <>
              <th scope="col" className={th}>Members sign in</th>
              <th scope="col" className={`${th} text-right`}>Connected</th>
              <th scope="col" className={th}>Tools</th>
              <th scope="col" className={`${th} text-right`}>Drops</th>
              <th scope="col" className={`${th} text-right`}>Blocked</th>
              <th scope="col" className={`${th} text-right`}>Errors today</th>
            </>
          }
          row={(s) => {
            const c = mcpConfigOf(s)
            const open = c.auth === 'none'
            const picked = c.tools?.length ?? 0
            const listed = c.allow === 'listed' || (c.allow === undefined && picked > 0)
            return (
              <>
                <NameCell s={s} />
                <td className={cn('px-3 py-1.5 text-label', fold.meta)}>{signInWord(c.auth)}</td>
                <td className={cn(num, open ? fold.hide : fold.meta)}>
                  {open ? (
                    <span className="text-faint">
                      <span aria-hidden="true">–</span>
                      <span className="sr-only">Nobody signs in</span>
                    </span>
                  ) : (
                    <>
                      <span className={s.connections ? '' : 'text-faint'}>{s.connections ?? 0}</span>
                      <span className={fold.onPhone}> connected</span>
                    </>
                  )}
                </td>
                <td className={cn('px-3 py-1.5 text-label whitespace-nowrap', fold.meta)}>
                  {c.allow === 'all' ? (
                    'All tools'
                  ) : !listed ? (
                    'Read-only tools'
                  ) : picked > 0 ? (
                    `${picked} chosen`
                  ) : (
                    <span className="inline-flex items-center gap-1 font-medium text-warning @max-[720px]:text-warning">
                      <AlertTriangle className="size-3.5" aria-hidden="true" />
                      None chosen
                    </span>
                  )}
                </td>
                <DropsCell s={s} />
                <BlockedCell s={s} />
                <ErrorsCell s={s} />
              </>
            )
          }}
        />
      )}
      {apis.length > 0 && (
        <Group
          title="HTTP APIs"
          list={apis}
          sel={sel}
          aside={databases.length === 0 && servers.length === 0 ? add : undefined}
          head={
            <>
              <th scope="col" className={th}>Sign-in</th>
              <th scope="col" className={`${th} text-right`}>Grants</th>
              <th scope="col" className={`${th} text-right`}>Drops</th>
              <th scope="col" className={`${th} text-right`}>Waiting</th>
              <th scope="col" className={`${th} text-right`}>Blocked</th>
              <th scope="col" className={`${th} text-right`}>Errors today</th>
            </>
          }
          row={(s) => <GrantedRow s={s} first={httpSignInWord(httpConfigOf(s).auth)} />}
        />
      )}
      {others.length > 0 && (
        <Group
          title="Other sources"
          list={others}
          sel={sel}
          aside={databases.length === 0 && servers.length === 0 && apis.length === 0 ? add : undefined}
          head={
            <>
              <th scope="col" className={th}>Kind</th>
              <th scope="col" className={`${th} text-right`}>Drops</th>
            </>
          }
          row={(s) => (
            <>
              <NameCell s={s} />
              <td className={cn('px-3 py-1.5 text-label', fold.meta)}>{kindWord(s.kind)}</td>
              <DropsCell s={s} />
            </>
          )}
        />
      )}
      <SelectionBar count={sel.count} noun="source" onClear={sel.clear}>
        <button type="button" className={barAction} disabled={busy || checkable.length === 0} onClick={checkAgain}>
          <RefreshCw aria-hidden="true" />
          Check again
        </button>
        <button type="button" className={barAction} disabled={busy} onClick={() => setAsking({ chosen })}>
          <Trash2 aria-hidden="true" />
          Delete…
        </button>
      </SelectionBar>
      {asking && (
        <DeleteSources
          chosen={asking.chosen}
          sent={asking.sent}
          pending={bulk.removeSources.isPending}
          error={bulk.removeSources.error}
          onCancel={() => {
            bulk.removeSources.reset()
            setAsking(null)
          }}
          onConfirm={(them) => {
            setAsking((a) => a && { chosen: a.chosen })
            bulk.removeSources.mutate(
              { sources: them },
              {
                onSuccess: () => {
                  setAsking(null)
                  sel.clear()
                  setSaid({ text: them.length === 1 ? `${them[0].name} was deleted.` : `${sources(them.length)} were deleted.` })
                },
                onError: (e) => {
                  // The sources before the refusal are gone, so the question shrinks to the ones left
                  // and asking again goes on from the one it stopped at.
                  if (!(e instanceof BatchStopped)) return
                  const gone = new Set(them.slice(0, e.done).map((s) => s.id))
                  setAsking((a) => a && { chosen: a.chosen.filter((s) => !gone.has(s.id)), sent: them.length })
                },
              },
            )
          }}
        />
      )}
      {choosing && <AddSource onClose={() => setChoosing(false)} />}
      {rest === 'new-mcp' && <McpAddPanel />}
      {rest === 'new' && <AddDatabase />}
      {rest === 'new-http' && <HttpAddPanel />}
    </div>
  )
}

/**
 * GrantedRow is the row of a source that takes grants, a database or an API: its name, what kind of
 * thing it is in one word (its driver, or how it signs in), and the counts its grants and queries give.
 */
function GrantedRow({ s, first }: { s: ConnectorSource; first: string }) {
  const u = s.usage
  const grants = u?.grants ?? s.grants.length
  return (
    <>
      <NameCell s={s} extra={grants === 0 ? 'Admins only' : ''} />
      <td className={cn('px-3 py-1.5 text-label', fold.meta)}>{first}</td>
      <td className={cn(num, fold.meta)}>
        {grants > 0 ? (
          <Link to={sourcePath(s.name, 'grants')} aria-label={`${plural(grants, 'grant')} on ${s.name}`} className="relative z-10 underline-offset-2 hover:underline focus-ring">
            {grants}
          </Link>
        ) : (
          <span className="text-faint">0</span>
        )}
        <span className={fold.onPhone}> {grants === 1 ? 'grant' : 'grants'}</span>
      </td>
      <DropsCell s={s} />
      <td className={cn(num, u?.waiting ? fold.meta : fold.hide)}>
        {u?.waiting ? (
          <Link to={`${sourcePath(s.name, 'queries')}?state=pending`} aria-label={`${u.waiting} waiting on ${s.name}`} className="relative z-10 inline-flex items-center gap-1 text-warning underline-offset-2 hover:underline focus-ring">
            <Clock className="size-3.5" aria-hidden="true" />
            {u.waiting}
            <span className={fold.onPhone}> waiting</span>
          </Link>
        ) : (
          <span className="text-faint">0</span>
        )}
      </td>
      <BlockedCell s={s} />
      <ErrorsCell s={s} />
    </>
  )
}

/** Group is one kind's sources: its heading with the count in mono (v2's section header), and its table. */
function Group({ title, list, sel, aside, head, row }: { title: string; list: ConnectorSource[]; sel: Selection; aside?: ReactNode; head: ReactNode; row: (s: ConnectorSource) => ReactNode }) {
  const ids = list.map((s) => s.id)
  const picked = ids.filter((id) => sel.has(id)).length
  return (
    <section aria-label={title} className="space-y-2.5 pt-3">
      <div className="flex min-h-7 items-center gap-2.5">
        <h3 className="text-base leading-6 font-semibold" aria-label={titleCountName(title, list.length)}>
          <TitleCount title={title} count={list.length} />
        </h3>
        {aside && <span className="ml-auto flex items-center gap-2">{aside}</span>}
      </div>
      <div className={fold.wrap}>
        <table aria-label={title} className={cn(fold.table, 'min-w-3xl')}>
          <thead className={fold.thead}>
            <tr>
              <th scope="col" className="w-10 py-2 pr-0 pl-3">
                <Checkbox
                  label={`Select all ${title === 'Databases' ? 'databases' : title}`}
                  hideLabel
                  checked={picked === ids.length ? true : picked > 0 ? 'indeterminate' : false}
                  onCheckedChange={(on) => sel.setMany(ids, on === true)}
                />
              </th>
              <th scope="col" className={th}>Name</th>
              {head}
            </tr>
          </thead>
          <tbody className={fold.tbody}>
            {list.map((s) => {
              const on = sel.has(s.id)
              return (
                <tr key={s.id} data-selected={on || undefined} className={rowClass}>
                  <td className={cn('py-1.5 pr-0 pl-3', fold.select)}>
                    <Checkbox label={`Select ${s.name}`} hideLabel checked={on} onClick={(e) => sel.toggle(s.id, !on, e.shiftKey)} className="relative z-10" />
                  </td>
                  {row(s)}
                </tr>
              )
            })}
          </tbody>
        </table>
      </div>
    </section>
  )
}

function NameCell({ s, extra }: { s: ConnectorSource; extra?: string }) {
  return (
    <td className={cn('px-3 py-1.5', fold.main)}>
      <Link to={sourcePath(s.name)} className="font-mono text-label font-medium outline-none after:absolute after:inset-0 after:content-['']">
        {s.name}
      </Link>
      <span className="block truncate text-xs text-text-muted">
        <span>{pointsTo(s.driver, configOf(s))}</span>
        {extra && <span> · {extra}</span>}
      </span>
    </td>
  )
}

function DropsCell({ s }: { s: ConnectorSource }) {
  const drops = s.usage?.drops ?? 0
  return (
    <td className={cn(num, fold.meta)}>
      <span className={drops ? '' : 'text-faint'}>{drops}</span>
      <span className={fold.onPhone}> {drops === 1 ? 'drop' : 'drops'}</span>
    </td>
  )
}

/** BlockedCell is the source's blocked queries: a breakage nobody chose, so it is loud, with its icon and word. */
function BlockedCell({ s }: { s: ConnectorSource }) {
  const blocked = s.usage?.blocked ?? 0
  return (
    <td className={cn(num, blocked ? fold.meta : fold.hide)}>
      {blocked ? (
        <Link to={`${sourcePath(s.name, 'queries')}?state=blocked`} aria-label={`${blocked} blocked on ${s.name}`} className="relative z-10 inline-flex items-center gap-1 text-danger underline-offset-2 hover:underline focus-ring">
          <Ban className="size-3.5" aria-hidden="true" />
          {blocked}
          <span className={fold.onPhone}> blocked</span>
        </Link>
      ) : (
        <span className="text-faint">0</span>
      )}
    </td>
  )
}

function ErrorsCell({ s }: { s: ConnectorSource }) {
  const errors = s.usage?.errorsDay ?? 0
  return (
    <td className={cn(num, errors ? fold.meta : fold.hide)}>
      {errors ? (
        <Link to={sourcePath(s.name, 'queries')} aria-label={`${plural(errors, 'error')} today on ${s.name}`} className="relative z-10 text-danger underline-offset-2 hover:underline focus-ring">
          {errors}
          <span className={fold.onPhone}> {errors === 1 ? 'error' : 'errors'} today</span>
        </Link>
      ) : (
        <span className="text-faint">0</span>
      )}
    </td>
  )
}

const kinds = [
  { kind: 'sql', to: '/admin/connectors/new', name: 'Database', line: 'Postgres or Snowflake, with grants' },
  { kind: 'mcp', to: '/admin/connectors/new-mcp', name: 'MCP server', line: 'Each member signs in to it' },
  { kind: 'http', to: '/admin/connectors/new-http', name: 'HTTP API', line: 'A JSON API behind one credential, with grants' },
]

/** AddSource asks which kind of source to add: each kind is its icon, its name and one line, and a link to its form. */
function AddSource({ onClose }: { onClose: () => void }) {
  const navigate = useNavigate()
  return (
    <Dialog open onOpenChange={(o) => !o && onClose()} title="Add source" icon={<Plus aria-hidden="true" />}>
      <ul className="overflow-hidden rounded-card shadow-[0_0_0_1px_var(--line)]">
        {kinds.map((k) => (
          <li key={k.kind} className="border-t border-line first:border-t-0">
            <Link
              to={k.to}
              // The question goes before the form opens, so the form's window is the only one.
              onClick={(e) => {
                e.preventDefault()
                onClose()
                navigate(k.to)
              }}
              className="flex items-center gap-3.5 px-3.5 py-3 hover:bg-hover focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-focus"
            >
              <KindTile kind={k.kind} size="lg" />
              <span className="min-w-0 flex-1">
                <span className="block text-label font-medium">{k.name}</span>{' '}
                <span className="block text-xs text-text-muted">{k.line}</span>
              </span>
              <ChevronRight className="size-4 shrink-0 text-faint" aria-hidden="true" />
            </Link>
          </li>
        ))}
      </ul>
    </Dialog>
  )
}

/**
 * DeleteSources asks once for the selected sources, naming each. A source kept versions still read is
 * left out and named, as the source's own page refuses it: delete those versions or drops first.
 * After a refusal partway it asks about the sources not yet deleted.
 */
function DeleteSources({
  chosen,
  sent,
  pending,
  error,
  onCancel,
  onConfirm,
}: {
  chosen: ConnectorSource[]
  /** sent is how many the last attempt sent, when a refusal has shrunk chosen since. */
  sent?: number
  pending: boolean
  error: Error | null
  onCancel: () => void
  onConfirm: (them: ConnectorSource[]) => void
}) {
  const inUse = chosen.filter((s) => (s.usage?.drops ?? 0) > 0)
  const them = chosen.filter((s) => (s.usage?.drops ?? 0) === 0)
  return (
    <Dialog
      open
      onOpenChange={(o) => {
        if (!o) onCancel()
      }}
      icon={<Trash2 aria-hidden="true" />}
      title={them.length ? `Delete ${sources(them.length)}` : 'Nothing to delete'}
      description={them.length ? 'This cannot be undone. Their connections, credentials and grants go with them.' : 'Kept versions of drops read every selected source. Delete those versions or drops first.'}
      footer={
        <>
          <Button variant="secondary" onClick={onCancel}>
            {them.length ? 'Cancel' : 'Close'}
          </Button>
          {them.length > 0 && (
            <Button variant="danger" loading={pending} onClick={() => onConfirm(them)}>
              Delete {sources(them.length)}
            </Button>
          )}
        </>
      }
    >
      {them.length > 0 && (
        <ul aria-label="Sources to delete" className="max-h-48 overflow-auto font-mono text-label">
          {them.map((s) => (
            <li key={s.id}>{s.name}</li>
          ))}
        </ul>
      )}
      {inUse.length > 0 && them.length > 0 && (
        <p className="text-label text-text-muted">
          {inUse.map((s) => s.name).join(', ')} {inUse.length === 1 ? 'stays' : 'stay'}: kept versions of drops read {inUse.length === 1 ? 'it' : 'them'}.
        </p>
      )}
      {error && (
        <p role="alert" className="text-sm text-danger">
          {stoppedSentence(error, sent ?? them.length, (d, n) => (d ? `Deleted ${d} of ${sources(n)}.` : 'Nothing was deleted.'))}
        </p>
      )}
    </Dialog>
  )
}
