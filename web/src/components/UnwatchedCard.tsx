import type { Deploy, Site } from '../api/types'
import Button from './ui/Button'

/**
 * UnwatchedCard is neither a failure nor a result: the server took the deploy and this page stopped
 * being able to read how it is getting on. So the card says exactly that and nothing more. The deploy
 * id and the site are named because they are how the reader goes and looks, and Check again asks
 * about that same deploy rather than sending the files a second time.
 *
 * `meanwhile` is the one sentence that differs between the two pages that render this. Updating a
 * live site means its address is still answering with the version it answered with before, which is
 * worth saying; a first deploy has no such version and passes nothing.
 */
export default function UnwatchedCard({
  deploy,
  site,
  reason,
  meanwhile,
  onCheckAgain,
  onStartOver,
}: {
  deploy: Deploy
  site: Site
  reason: string
  meanwhile?: string
  onCheckAgain: () => void
  onStartOver: () => void
}) {
  return (
    <div className="space-y-3 rounded-xl border border-amber-200 bg-amber-50 p-6">
      <div role="alert" className="space-y-1">
        <p className="font-medium text-amber">Still publishing</p>
        <p className="text-sm">The server accepted this deploy and owns it from here. This page stopped being able to read how it is getting on: {reason}</p>
        <p className="text-sm text-muted">
          Deploy <span className="font-mono">{deploy.id}</span> of{' '}
          <a href={site.url} target="_blank" rel="noopener noreferrer" className="break-all text-brand underline">
            {site.url}
          </a>
        </p>
        {meanwhile && <p className="text-sm text-muted">{meanwhile}</p>}
      </div>
      {/* Never a card with one door: looking again is the first offer, and giving up on it is the
          second. */}
      <div className="flex flex-wrap gap-2">
        <Button variant="secondary" onClick={onCheckAgain}>
          Check again
        </Button>
        <Button variant="secondary" onClick={onStartOver}>
          Start over
        </Button>
      </div>
    </div>
  )
}
