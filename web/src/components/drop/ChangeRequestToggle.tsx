import { MessageSquareDiff } from 'lucide-react'
import { cn } from '../ui/cn'
import Tooltip from '../ui/Tooltip'

/**
 * ChangeRequestToggle is the change-request icon (a speech bubble with plus and minus) in a comment box's corner that makes the comment a change request:
 * something to fix, which can be resolved, rather than conversation (design 2026-10-24 section 15).
 * Muted while off and amber while on, so it never reads as the pin beside it.
 */
export default function ChangeRequestToggle({ pressed, onToggle }: { pressed: boolean; onToggle: () => void }) {
  return (
    <Tooltip label={pressed ? 'This is a change request' : 'Request a change'}>
      <button
        type="button"
        aria-label="Request a change"
        aria-pressed={pressed}
        onClick={onToggle}
        className={cn('grid size-7 place-items-center rounded-sm focus-ring', pressed ? 'bg-warning-soft text-warning' : 'text-muted-foreground hover:bg-warning-soft hover:text-warning')}
      >
        <MessageSquareDiff aria-hidden="true" className="size-4" />
      </button>
    </Tooltip>
  )
}
