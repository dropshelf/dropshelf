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

/** LifeBar is the 4px bar along the picture's bottom edge showing how much time is left. Decorative. */
export function LifeBar({ drop }: { drop: Drop }) {
  const t = timeBadge(drop)
  if (!t) return null
  return (
    <div aria-hidden="true" className="absolute inset-x-0 bottom-0 h-1 bg-border/60">
      <div className={cn('h-full', t.tone === 'warning' ? 'bg-warning-strong' : 'bg-danger-strong')} style={{ width: `${Math.round(t.fraction * 100)}%` }} />
    </div>
  )
}
