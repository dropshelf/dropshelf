import { Terminal } from 'lucide-react'
import type { Comment, User } from '../../api/types'
import { agoCompact, relative } from '../../lib/expiry'
import Avatar from '../ui/Avatar'
import Badge from '../ui/Badge'
import Tooltip from '../ui/Tooltip'
import { nameOf, shortName } from './names'
import { withMentions } from './useMentions'

// How a comment or a reply reads wherever it is shown: in the thread, and in the card beside its pin.

/** CommentText is a comment's text with the people it mentions picked out, each with their email in a tooltip (design 2026-10-24 section 17). */
export function CommentText({ comment: c }: { comment: Comment }) {
  return withMentions(c.body, c.mentions, (o, text, key) => (
    <Tooltip key={key} label={o.email}>
      <span className="font-semibold text-accent-text">{text}</span>
    </Tooltip>
  ))
}

const fullDate = (iso: string) => new Date(iso).toLocaleString('en-GB', { day: 'numeric', month: 'short', year: 'numeric', hour: '2-digit', minute: '2-digit' })

/**
 * Byline is who wrote a comment or a reply and when: a 16px avatar, the short name, the time,
 * "edited" once its author has changed it, and the "via" badge when it was written through an agent.
 * The reader's own picture is the one they see everywhere else.
 */
export function Byline({ comment: x, me }: { comment: Comment; me: User }) {
  const at = new Date(x.createdAt)
  return (
    <>
      <Avatar name={x.author.name} email={x.author.email} userId={x.author.id} src={x.author.id === me.id ? (me.avatarUrl ?? me.picture) : undefined} size={16} />
      <span className="min-w-0 truncate text-label font-medium text-text" title={nameOf(x.author)}>
        {shortName(x.author)}
      </span>
      {/* The time is compact on screen, "2h", the words for a screen reader, and the full date and time on hover. */}
      <time dateTime={x.createdAt} title={fullDate(x.createdAt)} className="shrink-0 text-xs whitespace-nowrap text-text-muted tabular-nums">
        <span aria-hidden="true">· {agoCompact(at)}</span>
        <span className="sr-only">{relative(new Date(), at)}</span>
      </time>
      {/* "edited" after the time once the author has changed the comment, the date of the edit on hover. */}
      {x.editedAt && (
        <span title={`Edited ${fullDate(x.editedAt)}`} className="shrink-0 text-xs whitespace-nowrap text-text-muted">
          <span aria-hidden="true">· </span>edited
        </span>
      )}
      {x.via && (
        <Badge tone="ai" icon={<Terminal aria-hidden="true" />} className="h-5 shrink-0">
          via {x.via}
        </Badge>
      )}
    </>
  )
}
