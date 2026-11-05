import { Plug } from 'lucide-react'
import { useLocation, useNavigate } from 'react-router'
import { useSources } from '../api/connectors'
import { useInstance } from '../api/queries'
import AdminPage from '../components/AdminPage'
import GrantsTab from '../components/connectors/GrantsTab'
import QueriesTab from '../components/connectors/QueriesTab'
import SourcesTab from '../components/connectors/SourcesTab'
import * as Tabs from '../components/ui/Tabs'

type Tab = 'sources' | 'grants' | 'queries'

/** tabOf is the tab an address shows: a source's own address and /new are the Sources tab with its overlay. */
function tabOf(pathname: string): Tab {
  const rest = pathname.replace(/^\/admin\/connectors\/?/, '')
  if (rest.startsWith('grants')) return 'grants'
  if (rest.startsWith('queries')) return 'queries'
  return 'sources'
}

const paths: Record<Tab, string> = { sources: '/admin/connectors', grants: '/admin/connectors/grants', queries: '/admin/connectors/queries' }

/**
 * AdminConnectors is the admin's Connectors page (design components/connectors.md): Sources, Grants and
 * Queries, each tab at its own address, in the order of the work: connect a source, give people grants
 * on it, then watch what they deploy. With connectors off it says how to turn them on and nothing else.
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
      <div className="grid place-items-center gap-2 rounded-card border border-dashed border-input p-10 text-center">
        <span className="grid size-10 place-items-center rounded-full bg-accent-soft text-brand">
          <Plug className="size-5" aria-hidden="true" />
        </span>
        <h2 className="text-base font-semibold">Connectors are off</h2>
        <p className="max-w-md text-sm text-muted-foreground">Set connectors.enabled to true and give connectors.secrets a sealing key in the configuration, then restart the server.</p>
      </div>
    )
  }

  const tab = tabOf(location.pathname)
  const waiting = (sources.data ?? []).reduce((n, s) => n + (s.usage?.waiting ?? 0), 0)
  return (
    <Tabs.Root value={tab} onValueChange={(v) => navigate(paths[v as Tab])}>
      <Tabs.List aria-label="Connectors" className="px-0">
        <Tabs.Trigger value="sources">Sources</Tabs.Trigger>
        <Tabs.Trigger value="grants">Grants</Tabs.Trigger>
        <Tabs.Trigger value="queries" aria-label={waiting > 0 ? `Queries, ${waiting} waiting` : undefined}>
          Queries
          {waiting > 0 && (
            <span aria-hidden="true" className="ml-1.5 inline-grid h-[18px] min-w-[18px] place-items-center rounded-full border border-warning-line bg-warning-soft px-1 font-mono text-[11px] text-warning tabular-nums">
              {waiting}
            </span>
          )}
        </Tabs.Trigger>
      </Tabs.List>
      <Tabs.Content value={tab} className="pt-4 outline-none">
        {tab === 'sources' && <SourcesTab />}
        {tab === 'grants' && <GrantsTab />}
        {tab === 'queries' && <QueriesTab />}
      </Tabs.Content>
    </Tabs.Root>
  )
}
