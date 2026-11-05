import { useId } from 'react'
import { detailOf } from '../api/client'
import { useSettings } from '../api/queries'
import AdminPage from '../components/AdminPage'
import Button from '../components/ui/Button'
import CopyButton from '../components/ui/CopyButton'
import { relative } from '../lib/expiry'

/** AdminSettings is the admin panel's settings screen. */
export default function AdminSettings() {
  return <AdminPage title="Settings">{() => <Configuration />}</AdminPage>
}

/**
 * Configuration is what this instance runs with, read-only: the build, when the reaper last ran, and
 * the effective configuration with its secrets redacted by the server. All three are about the
 * replica that answered, which is what the page says, because behind a load balancer the next read
 * may be a different replica with a different reaper clock.
 *
 * The reaper's run is a relative time, which is the question an admin brings here ("is it running?"),
 * with the server's own timestamp in the title for matching against a log line. The configuration is
 * a pre, whitespace kept, because it is YAML and the indentation is the structure.
 */
function Configuration() {
  const settings = useSettings()
  const configId = useId()

  if (settings.isPending) {
    return (
      <p role="status" className="text-sm text-muted-foreground">
        Loading settings
      </p>
    )
  }
  if (settings.isError) {
    return (
      <div className="space-y-2 rounded-card border border-danger-line bg-danger-soft p-4">
        <p role="alert" className="text-sm text-danger">
          The settings could not be loaded. {detailOf(settings.error)}
        </p>
        <Button variant="outline" onClick={() => void settings.refetch()}>
          Try again
        </Button>
      </div>
    )
  }

  const s = settings.data
  return (
    <div className="space-y-4">
      <p className="text-sm text-muted-foreground">As the replica that answered runs it.</p>
      <dl className="grid gap-4 sm:grid-cols-2">
        <div className="rounded-card border bg-card p-4">
          <dt className="text-xs uppercase text-muted-foreground">Version</dt>
          <dd className="mt-1 font-mono text-sm">{s.version}</dd>
        </div>
        <div className="rounded-card border bg-card p-4">
          <dt className="text-xs uppercase text-muted-foreground">Reaper last ran</dt>
          <dd className="mt-1 text-sm">
            {s.reaperLastRun ? (
              <time dateTime={s.reaperLastRun} title={s.reaperLastRun}>
                {relative(new Date(), new Date(s.reaperLastRun))}
              </time>
            ) : (
              'The reaper has not run yet on this replica.'
            )}
          </dd>
        </div>
      </dl>
      <section aria-labelledby={configId} className="space-y-2 rounded-card border bg-card p-4">
        <div className="flex items-center justify-between gap-4">
          <h2 id={configId} className="text-sm font-medium">
            Configuration
          </h2>
          <CopyButton text={s.config} label="Copy configuration" />
        </div>
        <pre className="overflow-x-auto rounded bg-subtle p-3 font-mono text-xs">{s.config}</pre>
      </section>
    </div>
  )
}
