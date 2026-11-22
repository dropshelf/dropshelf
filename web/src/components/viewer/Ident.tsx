import { Link } from 'react-router'
import type { Drop, User } from '../../api/types'
import { updatedAgo } from '../../lib/expiry'
import { grantWord } from '../../lib/roles'
import Avatar from '../ui/Avatar'
import ReactionButtons from '../drop/ReactionButtons'
import type { OpenWhere } from '../drops/state'

/**
 * Ident is the top of the viewer's panel, above the tabs (design-system.html, Viewer header and
 * panel, .ident): the name (renamed in Settings, not from here), the description or an offer to add
 * one, who owns it, the reader's role and when it changed, then the like and bookmark pills. A drop
 * with no name leads with its slug in mono. The address is in the header's bar, not here.
 */
export default function Ident({ drop, me, edit, onGo }: { drop: Drop; me: User; edit: boolean; onGo: (w: OpenWhere) => void }) {
  const mine = drop.owner.id === me.id
  const role = grantWord(drop, me)
  const ago = updatedAgo(new Date(drop.updatedAt))
  return (
    <div className="grid shrink-0 gap-2 px-4 pt-4 pb-3">
      <h3 className={drop.name ? 'text-base leading-6 font-semibold tracking-[-0.008em] break-words' : 'font-mono text-[15px] leading-6 font-semibold break-words'}>{drop.name ?? drop.slug}</h3>
      {drop.description ? (
        <p className="text-label whitespace-pre-wrap break-words text-text-muted">{drop.description}</p>
      ) : edit ? (
        <p className="text-label text-text-muted">
          No description yet.{' '}
          <button type="button" onClick={() => onGo('name')} className="cursor-pointer rounded-sm font-medium text-accent-text underline underline-offset-[3px] focus-ring">
            Add one.
          </button>
        </p>
      ) : null}
      {/* "Kari Nordmann · Editor · updated 2h ago"; the name is a link to the owner's profile. */}
      <p className="flex min-w-0 items-center gap-1.5 text-xs whitespace-nowrap text-text-muted">
        <Avatar name={drop.owner.name} email={drop.owner.email} userId={drop.owner.id} src={mine ? (me.avatarUrl ?? me.picture) : undefined} size={20} />
        <Link to={`/users/${encodeURIComponent(drop.owner.id)}`} className="truncate rounded-sm font-medium text-text underline-offset-2 hover:underline focus-ring">
          {mine ? 'You' : drop.owner.name || drop.owner.email}
        </Link>
        {role && <span className="shrink-0">· {role}</span>}
        {ago && <span className="shrink-0">· updated {ago}</span>}
      </p>
      <div className="mt-0.5 flex flex-wrap gap-1.5">
        <ReactionButtons drop={drop} variant="pill" />
      </div>
    </div>
  )
}
