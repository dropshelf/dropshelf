import type { Drop } from '../api/types'
import Button from './ui/Button'

/**
 * FailedCard is the server saying a deploy did not happen: its own sentence, and one try more. Both
 * pages that run a deploy render it, and the only thing that differs between them is the heading,
 * because "the deploy failed" and "the update failed" are different events to the reader.
 *
 * The previous version is named only when there is one. A redeploy that failed changed nothing, and
 * the version still being served is the one thing that reader needs; a first deploy that failed
 * leaves a drop with nothing serving, whose address shows the server's holding page, so there is no
 * version to link to and nothing is said.
 */
export default function FailedCard({ title, message, drop, onRetry }: { title: string; message: string; drop?: Drop; onRetry: () => void }) {
  const previous = drop?.currentDeploy ? drop : null
  return (
    <div className="space-y-3 rounded-card border border-danger-line bg-danger-soft p-4">
      {/* The region covers the heading, the reason and the previous-version sentence, so a screen
          reader is not told that something failed without being told what or what is still up. */}
      <div role="alert" className="space-y-1">
        <p className="font-medium text-danger">{title}</p>
        <p className="text-sm">{message}</p>
        {previous && (
          <p className="text-sm text-muted-foreground">
            The drop is still serving its previous version:{' '}
            <a href={previous.url} target="_blank" rel="noopener noreferrer" className="break-all text-brand underline">
              {previous.url}
            </a>
          </p>
        )}
      </div>
      <Button variant="outline" onClick={onRetry}>
        Try again
      </Button>
    </div>
  )
}
