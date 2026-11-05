import { AlertTriangle, CircleDashed, PenLine, Upload } from 'lucide-react'
import type { Drop } from '../../api/types'
import Badge from '../ui/Badge'
import { stateWords, type CardState } from './state'

const icons = { pen: PenLine, upload: Upload, alert: AlertTriangle, dashed: CircleDashed }

/** StateBadge draws stateWords, or nothing. */
export default function StateBadge({ drop, state, className }: { drop: Drop; state?: CardState; className?: string }) {
  const s = stateWords(drop, state)
  if (!s) return null
  const Icon = icons[s.icon]
  return (
    <Badge tone={s.tone} icon={<Icon aria-hidden="true" />} className={className}>
      {s.text}
    </Badge>
  )
}
