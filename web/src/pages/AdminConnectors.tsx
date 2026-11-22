import { ArrowLeft, Plug } from 'lucide-react'
import { Link, useLocation, useNavigate } from 'react-router'
import { useSources } from '../api/connectors'
import { useInstance } from '../api/queries'
import AdminPage from '../components/AdminPage'
import GrantsTab from '../components/connectors/GrantsTab'
import QueriesTab from '../components/connectors/QueriesTab'
import SourcePage from '../components/connectors/SourcePage'
import SourcesTab from '../components/connectors/SourcesTab'
import * as Tabs from '../components/ui/Tabs'
import { EmptyState, backLink } from '../components/connectors/bits'

type View = 'sources' | 'queries'

const paths: Record<View, string> = { sources: '/admin/connectors', queries: '/admin/connectors/queries' }

/**
 * AdminConnectors is the admin's Connectors section. The source is its unit, and a source's kind
 * decides what its page shows:
 *
 * - /admin/connectors is Sources, the landing, grouped by kind; /new and /new-mcp open a kind's form over it.
 * - /admin/connectors/queries is Queries, one list across every source.
 * - /admin/connectors/sources/{name}/{tab} is one source as a page, with the tabs of its kind.
 * - /admin/connectors/grants is All grants, every database's grants in one table, reached from Sources.
 *
 * With connectors off it says how to turn them on and nothing else.
 */
export default function AdminConnectors() {
  return <AdminPage title="Connectors">{() => <Connectors />}</AdminPage>
}

function Connectors() {
  const instance = useInstance()
  const location = useLocation()
  const navigate = useNavigate()
  const on = instance.data?.platform.connectors.enabled ?? false
  const sources = useSources(on)

  if (instance.isPending) return null
  if (!on) {
    return (
      <EmptyState
        icon={<Plug aria-hidden="true" />}
        title="Connectors are off"
        help="Set connectors.enabled to true and give connectors.secrets a sealing key in the configuration, then restart the server."
      />
    )
  }

  const rest = location.pathname.replace(/^\/admin\/connectors\/?/, '')
  if (rest.startsWith('sources/')) {
    const [name, tab] = rest.slice('sources/'.length).split('/')
    return <SourcePage name={decodeURIComponent(name)} tab={tab} />
  }
  if (rest.startsWith('grants')) {
    return (
      <div className="space-y-4">
        <Link to="/admin/connectors" className={backLink}>
          <ArrowLeft aria-hidden="true" />
          Sources
        </Link>
        <h3 className="text-base leading-6 font-semibold">All grants</h3>
        <GrantsTab />
      </div>
    )
  }

  const view: View = rest.startsWith('queries') ? 'queries' : 'sources'
  const waiting = (sources.data ?? []).reduce((n, s) => n + (s.usage?.waiting ?? 0), 0)
  const blocked = (sources.data ?? []).reduce((n, s) => n + (s.usage?.blocked ?? 0), 0)
  const counts = [waiting > 0 && `${waiting} waiting`, blocked > 0 && `${blocked} blocked`].filter(Boolean)
  return (
    <Tabs.Root value={view} onValueChange={(v) => navigate(paths[v as View])}>
      <Tabs.List aria-label="Connectors">
        <Tabs.Trigger value="sources">Sources</Tabs.Trigger>
        <Tabs.Trigger value="queries" aria-label={counts.length ? `Queries, ${counts.join(', ')}` : undefined}>
          Queries
          {/* Words with the numbers, so colour never carries the meaning alone (design-system.html, rule-status-words). */}
          {waiting > 0 && (
            <span aria-hidden="true" className="text-xs font-medium text-warning">
              <span className="font-mono">{waiting}</span> waiting
            </span>
          )}
          {blocked > 0 && (
            <span aria-hidden="true" className="text-xs font-medium text-danger">
              <span className="font-mono">{blocked}</span> blocked
            </span>
          )}
        </Tabs.Trigger>
      </Tabs.List>
      <Tabs.Content value={view} className="pt-4 outline-none">
        {view === 'sources' && <SourcesTab />}
        {view === 'queries' && <QueriesTab />}
      </Tabs.Content>
    </Tabs.Root>
  )
}
