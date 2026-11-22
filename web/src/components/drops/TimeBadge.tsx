import { Hourglass } from 'lucide-react'
import type { Drop } from '../../api/types'
import { timeBadge } from '../../lib/expiry'
import Badge from '../ui/Badge'
import { cn } from '../ui/cn'
import { leftTone } from './state'

/**
 * TimeBadge is days left as the hourglass and "5d", a button that opens Stays online; its name and
 * tooltip are the words, "5 days left". On a card it is a frosted pill on the picture (media); in a
 * list row it is the icon and the short form in the tone's colour, with no fill.
 */
export function TimeBadge({ drop, onClick, media = false, className }: { drop: Drop; onClick?: () => void; media?: boolean; className?: string }) {
  const t = timeBadge(drop)
  if (!t) return null
  const tone = leftTone(t)
  return (
    <button type="button" aria-label={t.text} title={t.text} onClick={onClick} className={cn('rounded-sm focus-ring', className)}>
      {media ? (
        <Badge tone={tone} media icon={<Hourglass aria-hidden="true" />} className="font-mono">
          {t.short}
        </Badge>
      ) : (
        <span className={cn('inline-flex items-center gap-1 font-mono text-xs font-medium [&_svg]:size-3', tone === 'danger' ? 'text-danger' : 'text-warning')}>
          <Hourglass aria-hidden="true" />
          {t.short}
        </span>
      )}
    </button>
  )
}
