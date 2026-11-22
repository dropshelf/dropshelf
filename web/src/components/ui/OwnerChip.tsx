import { Link } from 'react-router'
import type { Owner, User } from '../../api/types'
import { firstName } from '../../lib/people'
import Avatar from './Avatar'
import { cn } from './cn'

/**
 * OwnerChip is the same chip on every card, in every grid: "You" with your avatar on your drops, the
 * colleague's avatar and first name on theirs. It is the only thing that tells your drops from
 * theirs; there is no other style for your own. On a colleague's drop you were added to, your role
 * follows their name ("Bob · Editor"), from grantWord. It is a link to the owner's profile, and
 * stops its click there, so a chip on a card or a row never opens the drop as well.
 */
export default function OwnerChip({ owner, me, role = null, className = '' }: { owner: Owner; me: User; role?: string | null; className?: string }) {
  const mine = owner.id === me.id
  return (
    <Link
      to={`/users/${encodeURIComponent(owner.id)}`}
      aria-label={`${mine ? 'You' : firstName(owner)}${role ? `, ${role}` : ''}: profile of ${owner.name || owner.email}`}
      onClick={(e) => e.stopPropagation()}
      className={cn('pointer-events-auto relative z-10 inline-flex h-6 max-w-full items-center gap-1.5 rounded-full bg-surface py-0.5 pr-2.5 pl-0.5 text-xs font-medium text-text shadow-[var(--e1),0_0_0_1px_var(--line)] transition-colors duration-[120ms] hover:bg-hover focus-ring', className)}
    >
      <Avatar name={owner.name} email={owner.email} userId={owner.id} src={mine ? (me.avatarUrl ?? me.picture) : undefined} size={20} />
      <span className="truncate">{mine ? 'You' : firstName(owner)}</span>
      {/* Its own span, so a long name truncates and the role stays whole; the chip's gap is the space. */}
      {role && <span className="shrink-0 font-normal whitespace-nowrap text-text-muted"> · {role}</span>}
    </Link>
  )
}
