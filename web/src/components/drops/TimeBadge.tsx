import { Hourglass } from 'lucide-react'
import type { Drop } from '../../api/types'
import { timeBadge } from '../../lib/expiry'
import Badge from '../ui/Badge'
import { cn } from '../ui/cn'

/** TimeBadge is the hourglass and "5d" as a button that opens Keep online, top right of the picture; its name is the words, "5 days left". */
export function TimeBadge({ drop, onClick, className }: { drop: Drop; onClick?: () => void; className?: string }) {
  const t = timeBadge(drop)
  if (!t) return null
  return (
    <button type="button" aria-label={t.text} title={t.text} onClick={onClick} className={cn('rounded-full focus-ring', className)}>
      <Badge tone={t.tone} icon={<Hourglass aria-hidden="true" />}>
        {t.short}
      </Badge>
    </button>
  )
}
