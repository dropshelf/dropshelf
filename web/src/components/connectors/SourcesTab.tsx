import { Clock, Database, Plus } from 'lucide-react'
import { Link, useLocation, useNavigate } from 'react-router'
import { detailOf } from '../../api/client'
import { useSources } from '../../api/connectors'
import { configOf, driverName, plural, pointsTo } from '../../lib/connectors'
import Button from '../ui/Button'
import { EmptyState, LoadFailed, SkeletonRows } from './bits'
import SourceOverlay from './SourceOverlay'

const th = 'whitespace-nowrap px-3 py-2 font-medium'
const num = 'whitespace-nowrap px-3 py-2 text-right text-sm tabular-nums'

/**
 * SourcesTab lists the sources with what each carries: its grants, the drops reading it, what waits
 * for an admin and today's errors, each count a link to where it is acted on. A source opens in the
 * source overlay, at its own address (/admin/connectors/sources/{name}), and /admin/connectors/new
 * opens the overlay empty.
 */
export default function SourcesTab() {
  const sources = useSources()
  const location = useLocation()
  const navigate = useNavigate()
  const rest = location.pathname.replace(/^\/admin\/connectors\/?/, '')
  const openName = rest.startsWith('sources/') ? decodeURIComponent(rest.slice('sources/'.length)) : null
  const adding = rest === 'new'
  // The notice of a delete arrives with the address the overlay closes to.
  const deleted = (location.state as { deleted?: string } | null)?.deleted
  const notice = deleted ? `${deleted} was deleted.` : ''

  const list = sources.data ?? []
  return (
    <div className="space-y-3">
      <div className="flex items-center justify-between gap-3">
        <p className="text-sm text-muted-foreground">{sources.data ? plural(list.length, 'source') : ''}</p>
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
      {sources.isPending && <SkeletonRows label="Loading sources" rows={3} />}
      {sources.isError && <LoadFailed what="The sources could not be loaded." detail={detailOf(sources.error)} onRetry={() => void sources.refetch()} />}
      {sources.data && list.length === 0 && (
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
        <div className="overflow-x-auto rounded-card border bg-card">
          <table aria-label="Sources" className="w-full min-w-3xl text-left">
            <thead className="text-xs text-muted-foreground uppercase">
              <tr>
                <th scope="col" className={th}>Name</th>
                <th scope="col" className={th}>Driver</th>
                <th scope="col" className={`${th} text-right`}>Grants</th>
                <th scope="col" className={`${th} text-right`}>Drops</th>
                <th scope="col" className={`${th} text-right`}>Waiting</th>
                <th scope="col" className={`${th} text-right`}>Errors today</th>
              </tr>
            </thead>
            <tbody>
              {[...list]
                .sort((a, b) => a.name.localeCompare(b.name))
                .map((s) => {
                  const u = s.usage
                  const grants = u?.grants ?? s.grants.length
                  return (
                    <tr key={s.id} className="relative h-[52px] border-t hover:bg-subtle focus-within:outline-2 focus-within:-outline-offset-2 focus-within:outline-ring">
                      <td className="px-3 py-1.5">
                        <Link to={`/admin/connectors/sources/${encodeURIComponent(s.name)}`} className="font-mono text-[13px] font-semibold outline-none after:absolute after:inset-0 after:content-['']">
                          {s.name}
                        </Link>
                        <span className="block text-xs text-muted-foreground">
                          <span>{pointsTo(s.driver, configOf(s))}</span>
                          {grants === 0 && <span> · Admins only</span>}
                        </span>
                      </td>
                      <td className="px-3 py-1.5 text-sm">{driverName(s.driver)}</td>
                      <td className={num}>
                        {grants > 0 ? (
                          <Link to={`/admin/connectors/grants?source=${encodeURIComponent(s.name)}`} aria-label={`${plural(grants, 'grant')} on ${s.name}`} className="relative z-10 underline-offset-2 hover:underline focus-ring">
                            {grants}
                          </Link>
                        ) : (
                          <span className="text-muted-foreground">0</span>
                        )}
                      </td>
                      <td className={num}>
                        <span className={u?.drops ? '' : 'text-muted-foreground'}>{u?.drops ?? 0}</span>
                      </td>
                      <td className={num}>
                        {u?.waiting ? (
                          <Link
                            to={`/admin/connectors/queries?source=${encodeURIComponent(s.name)}&state=pending`}
                            aria-label={`${u.waiting} waiting on ${s.name}`}
                            className="relative z-10 inline-flex items-center gap-1 text-warning underline-offset-2 hover:underline focus-ring"
                          >
                            <Clock className="size-3.5" aria-hidden="true" />
                            {u.waiting}
                          </Link>
                        ) : (
                          <span className="text-muted-foreground">0</span>
                        )}
                      </td>
                      <td className={num}>
                        {u?.errorsDay ? (
                          <Link to={`/admin/connectors/queries?source=${encodeURIComponent(s.name)}`} aria-label={`${plural(u.errorsDay, 'error')} today on ${s.name}`} className="relative z-10 text-danger underline-offset-2 hover:underline focus-ring">
                            {u.errorsDay}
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
      {(adding || openName !== null) && <SourceOverlay key={openName ?? 'new'} name={openName} />}
    </div>
  )
}
