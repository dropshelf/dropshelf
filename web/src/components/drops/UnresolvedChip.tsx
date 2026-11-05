import { MessageSquare } from 'lucide-react'
import type { Drop } from '../../api/types'
import { hearsOfComments } from '../../lib/roles'
import Badge from '../ui/Badge'
import { cn } from '../ui/cn'

/**
 * UnresolvedChip says how many change requests on a drop nobody has resolved yet (design 2026-10-24
 * sections 3.5 and 15), on the cards and rows of drops the reader owns or edits, the people told of comments. Nothing at
 * zero. A click opens the viewer at the comments.
 */
export default function UnresolvedChip({ drop, onOpen, className }: { drop: Drop; onOpen: () => void; className?: string }) {
  const n = drop.social.openChangeRequests
  if (n === 0 || !hearsOfComments(drop)) return null
  return (
    <button type="button" aria-label={`${n} unresolved ${n === 1 ? 'change request' : 'change requests'} on ${drop.slug}`} onClick={onOpen} className={cn('rounded-full focus-ring', className)}>
      <Badge icon={<MessageSquare aria-hidden="true" />} className="border-accent-line bg-accent-soft text-brand">
        {n} unresolved
      </Badge>
    </button>
  )
}
