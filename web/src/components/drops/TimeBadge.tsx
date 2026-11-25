import { Hourglass } from 'lucide-react'
import type { Drop } from '../../api/types'
import { timeBadge } from '../../lib/expiry'
import Badge from '../ui/Badge'
import { cn } from '../ui/cn'
import { leftTone } from './state'

/**
 * TimeBadge is days left as the hourglass and "5d", a button that opens Stays online; its name and
 * tooltip are the words, "5 days left". On a card it is a frosted pill on the picture (media); in a
 * list row it is the icon and the short form in the tone's colour, with no fill. Both take the
 * pointer and a hover state (Badge, hoverable; the hover fill in the row) so they read as buttons.
 */
export function TimeBadge({ drop, onClick, media = false, className }: { drop: Drop; onClick?: () => void; media?: boolean; className?: string }) {
  const t = timeBadge(drop)
  if (!t) return null
  const tone = leftTone(t)
  return (
    <button type="button" aria-label={t.text} title={t.text} onClick={onClick} className={cn('group/pill cursor-pointer rounded-sm focus-ring', className)}>
      {media ? (
        <Badge tone={tone} media hoverable icon={<Hourglass aria-hidden="true" />} className="font-mono">
          {t.short}
        </Badge>
      ) : (
        <span className={cn('-mx-1 inline-flex h-[22px] items-center gap-1 rounded-sm px-1 font-mono text-xs font-medium transition-colors duration-[120ms] group-hover/pill:bg-hover motion-reduce:transition-none [&_svg]:size-3', tone === 'danger' ? 'text-danger' : 'text-warning')}>
          <Hourglass aria-hidden="true" />
          {t.short}
        </span>
      )}
    </button>
  )
}
