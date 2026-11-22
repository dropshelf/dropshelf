import { Bookmark, Heart, MessageCircle } from 'lucide-react'
import type { ReactElement } from 'react'
import { detailOf } from '../../api/client'
import { useSetBookmark, useSetLike } from '../../api/queries'
import type { Drop } from '../../api/types'
import { useToast } from '../../hooks/useToast'
import { formatCount } from '../../lib/format'
import type { CommentDot } from '../drops/commentDot'
import { cn } from '../ui/cn'
import Tooltip from '../ui/Tooltip'

// The card's stat buttons (design-system.html, Drop card): 24px, 14px icons, the count in 12px mono,
// pressed in the text colour with the icon filled, so colour is never the only signal.
const stat = 'relative z-10 inline-flex h-6 min-w-6 items-center gap-1 rounded-sm px-1.5 font-mono text-xs font-medium text-text-muted tabular-nums transition-colors duration-[120ms] hover:bg-hover hover:text-text active:bg-press focus-ring disabled:opacity-60 aria-pressed:text-text aria-pressed:[&>svg]:fill-current [&>svg]:size-3.5'
// The viewer's pills (design-system.html, Drop viewer): 28px, a hairline ring, the icon and the like's
// count in mono; pressed is the sunken fill with the icon filled. The words are their names and
// tooltips. The bookmark has no count, so its pill is a 28px circle.
const pill = 'inline-flex h-7 items-center gap-1.5 rounded-full bg-surface px-2.5 font-mono text-xs font-medium text-text-muted shadow-[inset_0_0_0_1px_var(--line-strong)] transition-colors duration-[120ms] hover:bg-hover hover:text-text focus-ring disabled:opacity-60 aria-pressed:bg-sunken aria-pressed:text-text aria-pressed:[&>svg]:fill-current [&>svg]:size-3.5'

/**
 * ReactionButtons are the like and the bookmark for one drop: two toggles, each naming the drop so a
 * grid of them does not announce twenty buttons called "Like" with nothing to tell them apart, and
 * each reporting its state through aria-pressed and a filled icon rather than through color alone.
 *
 * The count next to the like is everyone's and comes from the drop the caller was handed, which is
 * the server's answer: nothing here adds one on a click, because two people can like at once and a
 * guessed number is a number no other screen agrees with. The bookmark carries no count at all,
 * because it is the reader's own and appears in nobody else's answer.
 *
 * A refusal goes to the toast. Both writes are silent on success, so without this a like the server
 * would not take, a drop that has just been restricted, or a browser that is offline, all leave the
 * button in its old state with nothing to say the request did not land.
 *
 * On the card the comment count sits between them and is the caller's: it is a door into the viewer
 * and not a reaction, so `comments` renders it here only to keep the three in one row. dot is the
 * bell's dot on the icon's corner: amber for unresolved change requests, teal for unread comments.
 * hideZero (the card) shows a count only above zero; the button's name still says "0 likes".
 */
export default function ReactionButtons({ drop, variant = 'pill', onComments, dot = null, hideZero = false }: { drop: Drop; variant?: 'card' | 'pill'; onComments?: () => void; dot?: CommentDot; hideZero?: boolean }) {
  const like = useSetLike(drop.slug)
  const mark = useSetBookmark(drop.slug)
  const toast = useToast()
  const s = drop.social
  const cls = variant === 'card' ? stat : pill
  const refused = (e: Error) => toast.show(detailOf(e), [], { role: 'alert' })
  return (
    <>
      {tipped(
        variant,
        s.likedByMe ? 'Unlike' : 'Like',
        <button
          type="button"
          aria-pressed={s.likedByMe}
          aria-label={`${s.likedByMe ? 'Liked' : 'Like'} ${drop.slug}, ${formatCount(s.likes, 'like')}`}
          disabled={like.isPending}
          onClick={() => like.mutate(!s.likedByMe, { onError: refused })}
          className={cls}
        >
          <Heart aria-hidden="true" />
          {!(hideZero && s.likes === 0) && <span aria-hidden="true">{s.likes}</span>}
        </button>,
      )}
      {onComments && (
        <button
          type="button"
          aria-label={`${formatCount(s.comments, 'comment')} on ${drop.slug}${dot === 'request' ? `, ${formatCount(s.openChangeRequests, 'unresolved change request')}` : dot === 'new' ? ', new comments' : ''}`}
          onClick={onComments}
          className={cls}
        >
          {/* The dot sits on the icon's top right corner, not on the count. */}
          <span className="relative inline-flex">
            <CommentIcon />
            {dot && <span aria-hidden="true" data-dot={dot} className={cn('absolute -top-0.5 -right-0.5 size-1.5 rounded-full ring-2 ring-surface', dot === 'request' ? 'bg-warning' : 'bg-accent')} />}
          </span>
          {!(hideZero && s.comments === 0) && <span aria-hidden="true">{variant === 'pill' ? `Comments ${s.comments}` : s.comments}</span>}
        </button>
      )}
      {tipped(
        variant,
        s.bookmarkedByMe ? 'Remove bookmark' : 'Bookmark',
        <button
          type="button"
          aria-pressed={s.bookmarkedByMe}
          aria-label={`${s.bookmarkedByMe ? 'Bookmarked' : 'Bookmark'} ${drop.slug}`}
          disabled={mark.isPending}
          onClick={() => mark.mutate(!s.bookmarkedByMe, { onError: refused })}
          className={cn(
            cls,
            variant === 'pill' && 'w-7 justify-center px-0!',
            // On a card the bookmark waits for hover or focus, unless it is set; always shown on touch (rule-quiet).
            variant === 'card' && !s.bookmarkedByMe && 'opacity-0 transition-opacity duration-[120ms] group-hover/card:opacity-100 group-focus-within/card:opacity-100 focus-visible:opacity-100 [@media(hover:none)]:opacity-100',
          )}
        >
          <Bookmark aria-hidden="true" />
        </button>,
      )}
    </>
  )
}

/** tipped gives the viewer's icon pills a tooltip with their word; the card's buttons have none (drop-card.md). */
function tipped(variant: 'card' | 'pill', label: string, button: ReactElement) {
  return variant === 'pill' ? <Tooltip label={label}>{button}</Tooltip> : button
}

// Open comments use lucide's message-circle (design-system.html, Icons).
function CommentIcon() {
  return <MessageCircle aria-hidden="true" className="size-3.5 shrink-0" />
}
