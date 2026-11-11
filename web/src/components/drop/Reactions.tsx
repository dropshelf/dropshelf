import type { Reaction } from '../../api/types'
import { glyphOf, reactedBy, reactionLabel, type ReactionName } from '../../lib/reactions'
import { cn } from '../ui/cn'
import Tooltip from '../ui/Tooltip'

/**
 * Reactions is a comment's or a reply's emoji pills (design 2026-11-09; variation B of
 * explorations/comment-reactions-explorations.html): one per emoji, in the picker's order, the emoji
 * and its count, yours in the like colours. Pressing one adds yours or takes it back; hovering says
 * who gave it. Nothing renders when there are none, so a card looks as it always did.
 *
 * pop is the emoji you just added, which pops once (not with reduced motion); onPopEnd says the pop is
 * over, so a pill that is drawn again later does not pop again.
 */
export default function Reactions({ reactions, meId, onToggle, size, pop, onPopEnd }: {
  reactions: Reaction[]
  meId: string
  onToggle: (emoji: ReactionName, on: boolean) => void
  size: 'card' | 'reply'
  pop?: string | null
  onPopEnd?: () => void
}) {
  if (reactions.length === 0) return null
  return (
    <div role="group" aria-label="Reactions" className="flex min-w-0 flex-wrap items-center gap-1">
      {reactions.map((r) => (
        <Tooltip key={r.emoji} label={reactedBy(r, meId)}>
          <button
            type="button"
            aria-pressed={r.mine}
            aria-label={reactionLabel(r)}
            onClick={() => onToggle(r.emoji, !r.mine)}
            onAnimationEnd={pop === r.emoji ? onPopEnd : undefined}
            className={cn(
              'inline-flex items-center gap-[5px] rounded-full border border-border bg-card font-mono font-semibold text-muted-foreground tabular-nums transition-colors duration-[120ms] hover:border-input focus-ring aria-pressed:border-emph-line aria-pressed:bg-emph-soft aria-pressed:text-like motion-reduce:transition-none',
              size === 'card' ? 'h-6 pr-[9px] pl-[7px] text-xs' : 'h-[22px] pr-2 pl-1.5 text-[11.5px]',
              pop === r.emoji && 'motion-safe:animate-[reaction-pop_260ms_cubic-bezier(.2,.8,.2,1)]',
            )}
          >
            <span aria-hidden="true" className={cn('leading-none font-normal', size === 'card' ? 'text-sm' : 'text-[13px]')}>
              {glyphOf(r.emoji)}
            </span>
            <span aria-hidden="true">{r.count}</span>
          </button>
        </Tooltip>
      ))}
    </div>
  )
}
