import { Clock, Database, Plus, RefreshCw, Trash2 } from 'lucide-react'
import { useState } from 'react'
import { Link, useLocation, useNavigate } from 'react-router'
import { detailOf } from '../../api/client'
import { RecheckStopped, useBulkConnectors, useSources, type Rechecked } from '../../api/connectors'
import { BatchStopped } from '../../api/queries'
import type { ConnectorSource, Impact } from '../../api/types'
import { configOf, driverName, plural, pointsTo } from '../../lib/connectors'
import { Notice, SelectionBar } from '../admin/bits'
import { fold } from '../admin/fold'
import { useSelection } from '../admin/useSelection'
import { barAction, stoppedSentence } from '../admin/words'
import Button from '../ui/Button'
import Checkbox from '../ui/Checkbox'
import Dialog from '../ui/Dialog'
import { cn } from '../ui/cn'
import { EmptyState, LoadFailed, SkeletonRows } from './bits'
import { impactSentence } from './impact'
import SourceOverlay from './SourceOverlay'

const th = 'whitespace-nowrap px-3 py-2 font-medium'
const num = 'whitespace-nowrap px-3 py-2 text-right text-sm tabular-nums'
const sources = (n: number) => plural(n, 'source')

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
 * SourcesTab lists the sources with what each carries: its grants, the drops reading it, what waits
 * for an admin and today's errors, each count a link to where it is acted on. A source opens in the
 * source overlay, at its own address (/admin/connectors/sources/{name}), and /admin/connectors/new
 * opens the overlay empty.
 *
 * Sources can be selected for the two actions their routes allow one at a time and that are safe to
 * repeat (design components/connectors.md, Selection): Check again, and Delete…, which asks once and
 * leaves out a source kept versions still read, as the overlay refuses it. Under 720px of the table's
 * width each row folds to two lines, as the other admin tables do.
 */
export default function SourcesTab() {
  const list0 = useSources()
  const bulk = useBulkConnectors()
  const [said, setSaid] = useState<{ text?: string; alert?: string }>({})
  // sent is how many the last delete sent, once a refusal has shrunk the question to the sources left.
  const [asking, setAsking] = useState<{ chosen: ConnectorSource[]; sent?: number } | null>(null)
  const location = useLocation()
  const navigate = useNavigate()
  const rest = location.pathname.replace(/^\/admin\/connectors\/?/, '')
  const openName = rest.startsWith('sources/') ? decodeURIComponent(rest.slice('sources/'.length)) : null
  const adding = rest === 'new'
  // The notice of a delete arrives with the address the overlay closes to.
  const deleted = (location.state as { deleted?: string } | null)?.deleted
  const notice = deleted ? `${deleted} was deleted.` : ''

  const list = [...(list0.data ?? [])].sort((a, b) => a.name.localeCompare(b.name))
  const sel = useSelection(
    list.map((s) => s.id),
    'sources',
  )
  const chosen = sel.selected.map((id) => list.find((s) => s.id === id)).filter((s): s is ConnectorSource => !!s)
  const busy = bulk.recheck.isPending || bulk.removeSources.isPending

  function checkAgain() {
    const them = chosen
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

  return (
    <div className="space-y-3">
      <div className="flex items-center justify-between gap-3">
        <p className="text-sm text-muted-foreground">{list0.data ? plural(list.length, 'source') : ''}</p>
        {list.length > 0 && (
          <Button data-add-source="" onClick={() => navigate('/admin/connectors/new')}>
            <Plus aria-hidden="true" />
            Add source
          </Button>
        )}
      </div>
      <p role="status" className="text-sm empty:hidden">
        {notice}
      </p>
      <Notice text={said.text} alert={said.alert} />
      {list0.isPending && <SkeletonRows label="Loading sources" rows={3} />}
      {list0.isError && <LoadFailed what="The sources could not be loaded." detail={detailOf(list0.error)} onRetry={() => void list0.refetch()} />}
      {list0.data && list.length === 0 && (
        <EmptyState
          icon={<Database aria-hidden="true" />}
          title="No sources yet"
          help="Connect a Postgres or Snowflake database, then give people grants on it. Drops then read it through named queries."
          action={
            <Button onClick={() => navigate('/admin/connectors/new')}>
              <Plus aria-hidden="true" />
              Add source
            </Button>
          }
        />
      )}
      {list.length > 0 && (
        <div className={fold.wrap}>
          <table aria-label="Sources" className={cn(fold.table, 'min-w-3xl')}>
            <thead className={fold.thead}>
              <tr>
                <th scope="col" className="w-10 py-2 pr-0 pl-3">
                  <Checkbox label="Select all shown" hideLabel checked={sel.all} onCheckedChange={(on) => sel.setAll(on === true)} />
                </th>
                <th scope="col" className={th}>Name</th>
                <th scope="col" className={th}>Driver</th>
                <th scope="col" className={`${th} text-right`}>Grants</th>
                <th scope="col" className={`${th} text-right`}>Drops</th>
                <th scope="col" className={`${th} text-right`}>Waiting</th>
                <th scope="col" className={`${th} text-right`}>Errors today</th>
              </tr>
            </thead>
            <tbody className={fold.tbody}>
              {list.map((s) => {
                  const u = s.usage
                  const grants = u?.grants ?? s.grants.length
                  const on = sel.has(s.id)
                  return (
                    <tr key={s.id} data-selected={on || undefined} className={cn(fold.row, fold.selectable, 'focus-within:outline-2 focus-within:-outline-offset-2 focus-within:outline-ring data-[selected]:bg-accent-soft')}>
                      <td className={cn('py-1.5 pr-0 pl-3', fold.select)}>
                        <Checkbox label={`Select ${s.name}`} hideLabel checked={on} onClick={(e) => sel.toggle(s.id, !on, e.shiftKey)} className="relative z-10" />
                      </td>
                      <td className={cn('px-3 py-1.5', fold.main)}>
                        <Link to={`/admin/connectors/sources/${encodeURIComponent(s.name)}`} className="font-mono text-[13px] font-semibold outline-none after:absolute after:inset-0 after:content-['']">
                          {s.name}
                        </Link>
                        <span className="block text-xs text-muted-foreground">
                          <span>{pointsTo(s.driver, configOf(s))}</span>
                          {grants === 0 && <span> · Admins only</span>}
                        </span>
                      </td>
                      <td className={cn('px-3 py-1.5 text-sm', fold.meta)}>{driverName(s.driver)}</td>
                      <td className={cn(num, fold.meta)}>
                        {grants > 0 ? (
                          <Link to={`/admin/connectors/grants?source=${encodeURIComponent(s.name)}`} aria-label={`${plural(grants, 'grant')} on ${s.name}`} className="relative z-10 underline-offset-2 hover:underline focus-ring">
                            {grants}
                          </Link>
                        ) : (
                          <span className="text-muted-foreground">0</span>
                        )}
                        <span className={fold.onPhone}> {grants === 1 ? 'grant' : 'grants'}</span>
                      </td>
                      <td className={cn(num, fold.meta)}>
                        <span className={u?.drops ? '' : 'text-muted-foreground'}>{u?.drops ?? 0}</span>
                        <span className={fold.onPhone}> {u?.drops === 1 ? 'drop' : 'drops'}</span>
                      </td>
                      <td className={cn(num, u?.waiting ? fold.meta : fold.hide)}>
                        {u?.waiting ? (
                          <Link
                            to={`/admin/connectors/queries?source=${encodeURIComponent(s.name)}&state=pending`}
                            aria-label={`${u.waiting} waiting on ${s.name}`}
                            className="relative z-10 inline-flex items-center gap-1 text-warning underline-offset-2 hover:underline focus-ring"
                          >
                            <Clock className="size-3.5" aria-hidden="true" />
                            {u.waiting}
                            <span className={fold.onPhone}> waiting</span>
                          </Link>
                        ) : (
                          <span className="text-muted-foreground">0</span>
                        )}
                      </td>
                      <td className={cn(num, u?.errorsDay ? fold.meta : fold.hide)}>
                        {u?.errorsDay ? (
                          <Link to={`/admin/connectors/queries?source=${encodeURIComponent(s.name)}`} aria-label={`${plural(u.errorsDay, 'error')} today on ${s.name}`} className="relative z-10 text-danger underline-offset-2 hover:underline focus-ring">
                            {u.errorsDay}
                            <span className={fold.onPhone}> {u.errorsDay === 1 ? 'error' : 'errors'} today</span>
                          </Link>
                        ) : (
                          <span className="text-muted-foreground">0</span>
                        )}
                      </td>
                    </tr>
                  )
                })}
            </tbody>
          </table>
        </div>
      )}
      <SelectionBar count={sel.count} noun="source" onClear={sel.clear}>
        <button type="button" className={barAction} disabled={busy} onClick={checkAgain}>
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
      {(adding || openName !== null) && <SourceOverlay key={openName ?? 'new'} name={openName} />}
    </div>
  )
}

/**
 * DeleteSources asks once for the selected sources, naming each. A source kept versions still read is
 * left out and named, as the source overlay refuses it before asking: delete those versions or drops
 * first. After a refusal partway it asks about the sources not yet deleted.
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
      title={them.length ? `Delete ${sources(them.length)}` : 'Nothing to delete'}
      description={them.length ? 'This cannot be undone. Their connections, credentials and grants go with them.' : 'Kept versions of drops read every selected source. Delete those versions or drops first.'}
      footer={
        <>
          <Button variant="outline" onClick={onCancel}>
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
        <p className="text-sm text-muted-foreground">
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
