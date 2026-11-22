import type { Drop } from '../../api/types'
import Badge from '../ui/Badge'
import { stateWords, type CardState } from './state'

/** StateBadge draws stateWords as a dot and a word, or nothing. media frosts it for a place on a picture. */
export default function StateBadge({ drop, state, media = false, className }: { drop: Drop; state?: CardState; media?: boolean; className?: string }) {
  const s = stateWords(drop, state)
  if (!s) return null
  return (
    <Badge tone={s.tone} media={media} className={className}>
      {s.text}
    </Badge>
  )
}
