import type { Deploy, Drop } from '../api/types'
import Button from './ui/Button'

/**
 * UnwatchedCard is neither a failure nor a result: the server took the deploy and this page stopped
 * being able to read how it is getting on. So the card says exactly that and nothing more. The deploy
 * id and the drop are named because they are how the reader goes and looks, and Check again asks
 * about that same deploy rather than sending the files a second time.
 *
 * `meanwhile` is the one sentence that differs between the two pages that render this. Updating a
 * live drop means its address is still answering with the version it answered with before, which is
 * worth saying; a first deploy has no such version and passes nothing.
 */
export default function UnwatchedCard({
  deploy,
  drop,
  reason,
  meanwhile,
  onCheckAgain,
  onStartOver,
}: {
  deploy: Deploy
  drop: Drop
  reason: string
  meanwhile?: string
  onCheckAgain: () => void
  onStartOver: () => void
}) {
  return (
    <div className="space-y-3 rounded-card border border-warning-line bg-warning-soft p-4">
      <div role="alert" className="space-y-1">
        <p className="font-medium text-warning">Still publishing</p>
        <p className="text-sm">The server accepted this deploy and owns it from here. This page stopped being able to read how it is getting on: {reason}</p>
        <p className="text-sm text-muted-foreground">
          Deploy <span className="font-mono">{deploy.id}</span> of{' '}
          <a href={drop.url} target="_blank" rel="noopener noreferrer" className="break-all text-brand underline">
            {drop.url}
          </a>
        </p>
        {meanwhile && <p className="text-sm text-muted-foreground">{meanwhile}</p>}
      </div>
      {/* Never a card with one door: looking again is the first offer, and giving up on it is the
          second. */}
      <div className="flex flex-wrap gap-2">
        <Button variant="outline" onClick={onCheckAgain}>
          Check again
        </Button>
        <Button variant="outline" onClick={onStartOver}>
          Start over
        </Button>
      </div>
    </div>
  )
}
