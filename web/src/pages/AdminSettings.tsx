import { useId, useRef, useState } from 'react'
import { detailOf } from '../api/client'
import { useSettings } from '../api/queries'
import AdminPage from '../components/AdminPage'
import { Fact, Facts } from '../components/admin/bits'
import { LoadFailed } from '../components/connectors/bits'
import CopyButton from '../components/ui/CopyButton'
import { cn } from '../components/ui/cn'
import { relative } from '../lib/expiry'

/** AdminSettings is the admin panel's settings screen. */
export default function AdminSettings() {
  return <AdminPage title="Settings">{() => <Configuration />}</AdminPage>
}

const replicaHelp = 'Read from the replica that answered. Behind a load balancer, the next read may come from another, with its own reaper clock.'
const reaperHelp = 'The reaper takes expired drops offline, removes the files of deleted ones and clears stuck uploads. It runs every minute on each replica.'
const configHelp = 'What this instance runs with, as YAML. Secrets are redacted by the server. To change it, edit the configuration file or the environment, then restart the server.'

/**
 * Configuration is what this instance runs with, read only (design components/admin.md, Settings):
 * This replica as a facts list, the build and when the reaper last ran, then the effective
 * configuration with its secrets redacted by the server. There is no write route, and the page says
 * so and where it changes instead of offering a form. All of it is about the replica that answered,
 * because behind a load balancer the next read may be a different replica with a different reaper
 * clock.
 *
 * The reaper's run is a relative time, which is the question an admin brings here ("is it running?"),
 * with the server's own timestamp in the title for matching against a log line. The configuration is
 * a pre, whitespace kept, because it is YAML and the indentation is the structure; each line carries
 * its number for the eye only (generated content with empty alternative text, so assistive tech and a
 * copy leave it out), and the outline beside it jumps to each top-level section and tints that
 * section's lines, with a brand bar at their left edge, until another is chosen.
 */
function Configuration() {
  const settings = useSettings()
  const replicaId = useId()
  const configId = useId()
  const pre = useRef<HTMLPreElement>(null)
  const [at, setAt] = useState('')

  if (settings.isPending) {
    return (
      <div className="space-y-4">
        <p role="status" className="sr-only">
          Loading settings
        </p>
        <div aria-hidden="true" className="h-24 rounded-card bg-muted" />
        <div aria-hidden="true" className="h-72 rounded-card bg-muted" />
      </div>
    )
  }
  if (settings.isError) {
    return <LoadFailed what="The settings could not be loaded." detail={detailOf(settings.error)} onRetry={() => void settings.refetch()} />
  }

  const s = settings.data
  const lines = s.config.endsWith('\n') ? s.config.slice(0, -1).split('\n') : s.config.split('\n')
  const starts = lines.flatMap((l, i) => (/^[A-Za-z_]/.test(l) ? [{ key: l.replace(/:.*/, ''), line: i }] : []))
  // Each section runs to the line before the next one, less any blank lines at its end.
  const sections = starts.map((sec, n) => {
    let end = (starts[n + 1]?.line ?? lines.length) - 1
    while (end > sec.line && !lines[end].trim()) end--
    return { ...sec, end }
  })
  const chosen = sections.find((sec) => sec.key === at)

  function jump(key: string, line: number) {
    setAt(key)
    const box = pre.current
    const el = box?.querySelector<HTMLElement>(`[data-line="${line}"]`)
    // The pre is the line's offsetParent, so offsetTop is already measured from its top; less its own
    // top padding, the section's first line lands where the first line of the file sits.
    if (box && el) box.scrollTop = Math.max(0, el.offsetTop - (parseFloat(getComputedStyle(box).paddingTop) || 0))
  }

  return (
    <div className="space-y-8">
      <section aria-labelledby={replicaId}>
        <h3 id={replicaId} className="text-base leading-6 font-semibold">
          This replica
        </h3>
        <p className="mt-1 mb-4 max-w-[72ch] text-sm text-muted-foreground">{replicaHelp}</p>
        <div className="rounded-card border bg-card p-5">
          <Facts label="This replica">
            <Fact term="Version">
              <code className="font-mono text-[13px]">{s.version}</code>
            </Fact>
            <Fact term="Reaper last ran">
              {s.reaperLastRun ? (
                <time dateTime={s.reaperLastRun} title={s.reaperLastRun}>
                  {relative(new Date(), new Date(s.reaperLastRun))}
                </time>
              ) : (
                'The reaper has not run yet on this replica.'
              )}
              <p className="mt-0.5 text-xs text-muted-foreground">{reaperHelp}</p>
            </Fact>
          </Facts>
        </div>
      </section>
      <section aria-labelledby={configId}>
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div>
            <h3 id={configId} className="flex items-center gap-2 text-base leading-6 font-semibold">
              Configuration
              <span className="inline-flex h-[22px] items-center rounded-full border bg-muted px-2 text-xs font-semibold text-muted-foreground">Read only</span>
            </h3>
            <p className="mt-1 max-w-[72ch] text-sm text-muted-foreground">{configHelp}</p>
          </div>
          <CopyButton text={s.config} label="Copy configuration" />
        </div>
        <div className="mt-4 grid items-start gap-4 min-[900px]:grid-cols-[176px_minmax(0,1fr)]">
          {sections.length > 1 && (
            <ul aria-label="Sections of the configuration" className="flex gap-1.5 overflow-x-auto pb-1 min-[900px]:sticky min-[900px]:top-4 min-[900px]:grid min-[900px]:gap-0.5 min-[900px]:overflow-visible min-[900px]:pb-0">
              {sections.map((sec) => (
                <li key={sec.key} className="shrink-0">
                  <button
                    type="button"
                    aria-current={at === sec.key || undefined}
                    onClick={() => jump(sec.key, sec.line)}
                    className={cn(
                      'flex h-7 w-full items-center justify-between gap-3 rounded-full border px-2.5 text-left font-mono text-[13px] font-medium text-muted-foreground hover:bg-muted hover:text-foreground focus-ring min-[900px]:h-8 min-[900px]:rounded-sm min-[900px]:border-0',
                      at === sec.key && 'bg-accent-soft text-brand-strong',
                    )}
                  >
                    {sec.key}
                    <small aria-hidden="true" className="font-mono text-[11px] text-muted-foreground">
                      {sec.line + 1}
                    </small>
                  </button>
                </li>
              ))}
            </ul>
          )}
          <pre ref={pre} aria-label="Configuration" className="relative max-h-[480px] overflow-auto rounded-card border bg-subtle py-3 font-mono text-xs leading-5">
            {/* As wide as the longest line, so a chosen section's tint runs under all of it when the pre scrolls sideways. */}
            <span className="block w-max min-w-full">
              {lines.map((l, i) => {
                const inChosen = chosen !== undefined && i >= chosen.line && i <= chosen.end
                return (
                  <span
                    key={i}
                    data-line={i}
                    data-n={i + 1}
                    className={cn(
                      "block pr-4 pl-14 transition-colors duration-[120ms] before:absolute before:left-0 before:w-10 before:pr-2 before:text-right before:text-muted-foreground before:content-[attr(data-n)_/_''] before:select-none",
                      inChosen && 'bg-accent-soft shadow-[inset_2px_0_0_var(--brand)] before:text-brand-strong',
                    )}
                  >
                    {l}
                    {i < lines.length - 1 || s.config.endsWith('\n') ? '\n' : ''}
                  </span>
                )
              })}
            </span>
          </pre>
        </div>
      </section>
    </div>
  )
}
