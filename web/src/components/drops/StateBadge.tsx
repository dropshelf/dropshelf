import type { Drop } from '../../api/types'
import Badge from '../ui/Badge'
import { cn } from '../ui/cn'
import { stateWords, type CardState } from './state'

/** StateBadge draws stateWords as a dot and a word, or nothing. media frosts it for a place on a picture. */
export default function StateBadge({ drop, state, media = false, hoverable = false, className }: { drop: Drop; state?: CardState; media?: boolean; hoverable?: boolean; className?: string }) {
  const s = stateWords(drop, state)
  if (!s) return null
  return (
    <Badge tone={s.tone} media={media} hoverable={hoverable} className={className}>
      {s.text}
    </Badge>
  )
}

/**
 * StateButton is a StateBadge that opens something (a draft opens Versions, a failed upload its
 * outcome): the pointer and the badge's hover state say it can be clicked. Its name is the words.
 */
export function StateButton({ drop, state, media = false, onClick, className }: { drop: Drop; state?: CardState; media?: boolean; onClick: () => void; className?: string }) {
  const s = stateWords(drop, state)
  if (!s) return null
  return (
    <button type="button" aria-label={s.text} onClick={onClick} className={cn('group/pill cursor-pointer rounded-sm focus-ring', className)}>
      <StateBadge drop={drop} state={state} media={media} hoverable />
    </button>
  )
}
