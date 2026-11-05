import type { CardState } from '../components/drops/state'
import { stateWords } from '../components/drops/state'
import Badge from '../components/ui/Badge'
import { cn } from '../components/ui/cn'
import DropPicture from '../components/ui/DropPicture'

/**
 * PendingCard stands first in the grid while an upload has no drop in the listing yet: the picture
 * of the name it asked for, its badge and its bar. When the server picks the name the picture waits
 * for it, since one drawn from the folder would change once the drop arrives. Its badge is the door to the
 * outcome once there is one. It is named "{name}, {badge}" so a screen reader hears both.
 */
export default function PendingCard({ slug, state, folder, onOpen, onCancel }: { slug: string | null; state: CardState; folder: string; onOpen: () => void; onCancel?: () => void }) {
  const name = slug ?? folder
  const words = stateWords({ currentDeploy: null } as never, state) ?? { text: 'Uploading', tone: 'neutral' as const }
  const outcome = state.kind === 'failed' || state.kind === 'unconfirmed' || state.kind === 'unwatched'
  return (
    <article aria-label={`${name}, ${words.text}`} className={cn('relative flex w-full min-w-0 flex-col overflow-hidden rounded-card border bg-card text-card-foreground', state.kind === 'failed' && 'grayscale')}>
      <div className="relative border-b bg-card">
        {slug ? <DropPicture slug={slug} /> : <div aria-hidden="true" className="aspect-[16/10] w-full" />}
        <div className="absolute inset-x-2 top-2 flex items-start gap-1.5">
          {outcome ? (
            <button type="button" onClick={onOpen} className="rounded-full focus-ring">
              <Badge tone={words.tone}>{words.text}</Badge>
            </button>
          ) : (
            <Badge tone={words.tone}>{words.text}</Badge>
          )}
        </div>
        {state.kind === 'uploading' && (
          <div aria-hidden="true" className="absolute inset-x-0 bottom-0 h-1 bg-border/60">
            <div className={cn('h-full bg-ring', state.percent === null && 'w-1/3 animate-pulse')} style={state.percent === null ? undefined : { width: `${state.percent}%` }} />
          </div>
        )}
      </div>
      <div className="flex min-w-0 flex-col gap-1 px-3.5 pt-3 pb-3">
        <p className="truncate font-mono text-label leading-5 font-semibold">{slug ?? <span className="text-muted-foreground">{folder}</span>}</p>
        <p className="flex items-center justify-between gap-2 text-xs text-muted-foreground">
          <span>{slug ? 'On its way' : 'The server picks the name'}</span>
          {onCancel && state.kind === 'uploading' && (
            <button type="button" aria-label="Cancel upload" onClick={onCancel} className="rounded-sm font-semibold text-brand hover:underline focus-ring">
              Cancel
            </button>
          )}
        </p>
      </div>
    </article>
  )
}
