import { Link } from 'react-router'
import type { Drop, User } from '../../api/types'
import { updatedAgo } from '../../lib/expiry'
import { grantWord } from '../../lib/roles'
import Avatar from '../ui/Avatar'
import Comments, { type BoxPin, type ThreadPins } from '../drop/Comments'
import AgentHint from './AgentHint'
import ReactionButtons from '../drop/ReactionButtons'
import type { OpenWhere } from '../drops/state'

/**
 * Overview is the panel's first tab (design/components/drop-viewer.md, Overview): the name (renamed
 * in Settings, not from here), the description or an offer to add one, then who owns it and when it
 * changed, the like, comment and bookmark pills, then the comments with the box at the end.
 * A drop with no name leads with its slug. The address is in the header's field, not here.
 */
export default function Overview({ drop, me, focusBox, highlight, highlightKey, edit, onGo, boxPin, pins }: {
  drop: Drop
  me: User
  focusBox: boolean
  highlight?: string
  highlightKey?: string
  edit: boolean
  onGo: (w: OpenWhere) => void
  boxPin?: BoxPin
  pins?: ThreadPins
}) {
  const mine = drop.owner.id === me.id
  const role = grantWord(drop, me)
  const ago = updatedAgo(new Date(drop.updatedAt))
  return (
    <div className="space-y-4 p-4">
      <div className="min-w-0">
        <div className="flex items-start gap-2">
          <h3 className={drop.name ? 'min-w-0 flex-1 text-base leading-6 font-semibold' : 'min-w-0 flex-1 font-mono text-base leading-6 font-semibold'}>{drop.name ?? drop.slug}</h3>
        </div>
        {drop.description ? (
          <p className="mt-2 text-sm whitespace-pre-wrap break-words">{drop.description}</p>
        ) : edit ? (
          <p className="mt-2 text-sm text-muted-foreground">
            No description yet.{' '}
            <button type="button" onClick={() => onGo('name')} className="rounded-sm font-semibold text-brand underline underline-offset-[3px] focus-ring">
              Add one.
            </button>
          </p>
        ) : null}
        {/* "Kari Nordmann · Editor · updated on 9 Sep"; the name is a link to the owner's profile. */}
        <p className="mt-2 flex min-w-0 items-center gap-1.5 text-xs text-muted-foreground">
          <Avatar name={drop.owner.name} email={drop.owner.email} userId={drop.owner.id} src={mine ? (me.avatarUrl ?? me.picture) : undefined} size={20} />
          <Link to={`/users/${encodeURIComponent(drop.owner.id)}`} className="truncate rounded-sm font-semibold text-foreground underline-offset-2 hover:underline focus-ring">
            {mine ? 'You' : drop.owner.name || drop.owner.email}
          </Link>
          {role && <span className="shrink-0 whitespace-nowrap">· {role}</span>}
          {ago && <span className="shrink-0 whitespace-nowrap">· updated {ago}</span>}
        </p>
      </div>
      <div className="flex flex-wrap gap-2">
        <ReactionButtons drop={drop} variant="pill" />
      </div>
      <Comments drop={drop} me={me} focusBox={focusBox} highlight={highlight} highlightKey={highlightKey} aboveList={<AgentHint drop={drop} me={me} />} boxPin={boxPin} pins={pins} />
    </div>
  )
}
