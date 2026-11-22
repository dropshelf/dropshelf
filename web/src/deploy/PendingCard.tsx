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
  const words = stateWords({ currentDeploy: null } as never, state) ?? { text: 'Uploading', tone: 'accent' as const }
  const outcome = state.kind === 'failed' || state.kind === 'unconfirmed' || state.kind === 'unwatched'
  return (
    <article aria-label={`${name}, ${words.text}`} className="relative flex w-full min-w-0 flex-col rounded-card bg-surface text-text shadow-[0_0_0_1px_var(--line),var(--e1)]">
      <div className={cn("relative overflow-hidden rounded-t-card bg-sunken after:pointer-events-none after:absolute after:inset-0 after:shadow-[inset_0_-1px_0_var(--line)] after:content-['']", state.kind === 'failed' && '[&_.drop-picture]:opacity-70 [&_.drop-picture]:grayscale')}>
        {slug ? <DropPicture slug={slug} /> : <div aria-hidden="true" className="aspect-[16/10] w-full" />}
        <div className="absolute top-2.5 right-2.5 left-2.5 flex items-start gap-1">
          {outcome ? (
            <button type="button" onClick={onOpen} className="rounded-sm focus-ring">
              <Badge tone={words.tone} media>
                {words.text}
              </Badge>
            </button>
          ) : (
            <Badge tone={words.tone} media>
              {words.text}
            </Badge>
          )}
        </div>
        {state.kind === 'uploading' && (
          <div aria-hidden="true" className="absolute inset-x-0 bottom-0 h-[3px] bg-surface/60">
            <div className={cn('h-full bg-accent', state.percent === null && 'w-1/3 animate-pulse motion-reduce:animate-none')} style={state.percent === null ? undefined : { width: `${state.percent}%` }} />
          </div>
        )}
      </div>
      <div className="grid min-w-0 gap-0.5 px-3 pt-3 pb-2.5">
        <p className="truncate font-mono text-label leading-[22px] font-medium">{slug ?? <span className="text-text-muted">{folder}</span>}</p>
        <p className="mt-1.5 flex h-[30px] items-center justify-between gap-2 text-xs text-text-muted">
          <span>{slug ? 'On its way' : 'The server picks the name'}</span>
          {onCancel && state.kind === 'uploading' && (
            <button type="button" aria-label="Cancel upload" onClick={onCancel} className="rounded-sm font-medium text-accent-text hover:underline focus-ring">
              Cancel
            </button>
          )}
        </p>
      </div>
    </article>
  )
}
