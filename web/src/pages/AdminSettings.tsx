import { useId, useRef, useState } from 'react'
import { detailOf } from '../api/client'
import { useSettings } from '../api/queries'
import AdminPage, { Tools } from '../components/AdminPage'
import { Fact, Facts } from '../components/admin/bits'
import { DotWord, LoadFailed } from '../components/connectors/bits'
import Badge from '../components/ui/Badge'
import CopyButton from '../components/ui/CopyButton'
import { cn } from '../components/ui/cn'
import { relative } from '../lib/expiry'

/** AdminSettings is the admin panel's settings screen. */
export default function AdminSettings() {
  return <AdminPage title="Settings">{(_me, _heading, tools) => <Configuration tools={tools} />}</AdminPage>
}

const replicaHelp = 'Read from the replica that answered. Behind a load balancer, the next read may come from another, with its own reaper clock.'
const reaperHelp = 'The reaper takes expired drops offline, removes the files of deleted ones and clears stuck uploads. It runs every minute on each replica.'
const configHelp = 'What this instance runs with, as YAML. Secrets are redacted by the server. To change it, edit the configuration file or the environment, then restart the server.'
// The reaper runs every minute, so a run within the last two is a reaper keeping time.
const onTime = 2 * 60_000

/**
 * Configuration is what this instance runs with, read only (design components/admin.md, Settings;
 * dashboard.js, adminSettings): Read only on the admin bar, then This replica as a facts list, the
 * build and when the reaper last ran, then the effective configuration with its secrets redacted by
 * the server. There is no write route, and the page says so and where it changes instead of offering
 * a form. All of it is about the replica that answered, because behind a load balancer the next read
 * may be a different replica with a different reaper clock.
 *
 * The reaper's run is a relative time, which is the question an admin brings here ("is it running?"),
 * green while it is keeping time and amber once it has missed a run, with the server's own timestamp
 * in the title for matching against a log line. The configuration is v2's YAML view: an outline of the
 * top-level sections on the sunken fill beside a pre, whitespace kept, because it is YAML and the
 * indentation is the structure. Each line carries its number for the eye only (generated content with
 * empty alternative text, so assistive tech and a copy leave it out), and a section chosen in the
 * outline is scrolled to and its lines tinted, with a teal bar at their left edge, until another is
 * chosen.
 */
function Configuration({ tools }: { tools: HTMLElement | null }) {
  const settings = useSettings()
  const replicaId = useId()
  const configId = useId()
  const pre = useRef<HTMLPreElement>(null)
  const [at, setAt] = useState('')

  if (settings.isPending) {
    return (
      <div className="space-y-8">
        <p role="status" className="sr-only">
          Loading settings
        </p>
        <div aria-hidden="true" className="h-24 rounded-card bg-sunken" />
        <div aria-hidden="true" className="h-72 rounded-card bg-sunken" />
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

  const ran = s.reaperLastRun ? new Date(s.reaperLastRun) : null
  const now = new Date()

  return (
    <div className="space-y-8">
      <Tools at={tools}>
        <Badge>Read only</Badge>
      </Tools>
      <section aria-labelledby={replicaId}>
        <h3 id={replicaId} className="text-base leading-6 font-semibold tracking-[-.008em]">
          This replica
        </h3>
        <p className="mt-1 mb-3 max-w-[72ch] text-xs text-text-muted">{replicaHelp}</p>
        <Facts label="This replica">
          <Fact term="Version">
            <code className="font-mono text-xs">{s.version}</code>
          </Fact>
          <Fact term="Reaper last ran">
            {ran ? (
              <DotWord tone={now.getTime() - ran.getTime() <= onTime ? 'success' : 'warning'}>
                <time dateTime={s.reaperLastRun ?? undefined} title={s.reaperLastRun ?? undefined}>
                  {relative(now, ran)}
                </time>
              </DotWord>
            ) : (
              'The reaper has not run yet on this replica.'
            )}
            <p className="mt-0.5 text-xs text-text-muted">{reaperHelp}</p>
          </Fact>
        </Facts>
      </section>
      <section aria-labelledby={configId}>
        <div className="flex items-center gap-2.5">
          <h3 id={configId} className="text-base leading-6 font-semibold tracking-[-.008em]">
            Configuration
          </h3>
          <span className="flex-1" />
          <CopyButton text={s.config} label="Copy configuration" variant="secondary" short />
        </div>
        <p className="mt-1 mb-3 max-w-[72ch] text-xs text-text-muted">{configHelp}</p>
        <div className="grid overflow-hidden rounded-card shadow-[0_0_0_1px_var(--line)] min-[900px]:grid-cols-[168px_minmax(0,1fr)]">
          {sections.length > 1 && (
            <ul
              aria-label="Sections of the configuration"
              className="flex gap-0.5 overflow-x-auto bg-sunken p-2 shadow-[inset_0_-1px_0_var(--line)] min-[900px]:grid min-[900px]:content-start min-[900px]:overflow-visible min-[900px]:shadow-[inset_-1px_0_0_var(--line)]"
            >
              {sections.map((sec) => (
                <li key={sec.key} className="shrink-0">
                  <button
                    type="button"
                    aria-current={at === sec.key || undefined}
                    onClick={() => jump(sec.key, sec.line)}
                    className={cn(
                      'flex h-8 w-full items-center rounded-md px-2.5 text-left text-label font-medium text-text-muted transition-colors duration-[120ms] hover:bg-hover hover:text-text focus-ring',
                      'aria-[current=true]:bg-[var(--lift-bg)] aria-[current=true]:text-text aria-[current=true]:shadow-lift',
                    )}
                  >
                    {sec.key}
                  </button>
                </li>
              ))}
            </ul>
          )}
          <pre ref={pre} aria-label="Configuration" className={cn('relative max-h-[480px] overflow-auto py-3 font-mono text-xs leading-5', sections.length <= 1 && 'min-[900px]:col-span-2')}>
            {/* As wide as the longest line, so a chosen section's tint runs under all of it when the pre scrolls sideways. */}
            <span className="block w-max min-w-full">
              {lines.map((l, i) => {
                const inChosen = chosen !== undefined && i >= chosen.line && i <= chosen.end
                const key = /^(\s*)([\w.-]+):/.exec(l)
                return (
                  <span
                    key={i}
                    data-line={i}
                    data-n={i + 1}
                    className={cn(
                      "block pr-4 pl-14 transition-colors duration-[120ms] before:absolute before:left-0 before:w-10 before:text-right before:text-faint before:content-[attr(data-n)_/_''] before:select-none",
                      inChosen && 'bg-accent-soft shadow-[inset_2px_0_0_var(--accent)] before:text-accent-text',
                    )}
                  >
                    {key ? (
                      <>
                        {key[1]}
                        <b className="font-normal text-accent-text">{key[2]}</b>
                        {l.slice(key[0].length - 1)}
                      </>
                    ) : (
                      l
                    )}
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
