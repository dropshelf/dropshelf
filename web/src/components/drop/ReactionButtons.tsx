import { Bookmark, Heart } from 'lucide-react'
import type { ReactElement } from 'react'
import { detailOf } from '../../api/client'
import { useSetBookmark, useSetLike } from '../../api/queries'
import type { Drop } from '../../api/types'
import { useToast } from '../../hooks/useToast'
import { formatCount } from '../../lib/format'
import type { CommentDot } from '../drops/commentDot'
import { cn } from '../ui/cn'
import Tooltip from '../ui/Tooltip'

// One class for the card's stat buttons: 30px high, 16px icons, the count in 13px semibold with
// tabular numbers, pressed in --like with the icon filled, so color is never the only signal.
const stat = 'relative z-10 inline-flex h-[30px] min-w-[30px] items-center gap-1.5 rounded-md px-2 text-label font-semibold text-muted-foreground tabular-nums transition-colors duration-[120ms] hover:bg-muted hover:text-foreground active:bg-pressed focus-ring disabled:opacity-60 aria-pressed:text-like aria-pressed:[&>svg]:fill-current [&>svg]:size-4'
// The viewer's outline pills: the icon alone, with the like's count; the words are their names and
// tooltips. The bookmark has no count, so its pill is a 32px circle.
const pill = 'inline-flex h-8 items-center gap-1.5 rounded-full border border-input bg-card px-3 text-label font-semibold text-foreground hover:bg-subtle focus-ring disabled:opacity-60 aria-pressed:border-emph-line aria-pressed:bg-emph-soft aria-pressed:text-like aria-pressed:[&>svg]:fill-current [&>svg]:size-4'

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
 * bell's dot on the icon's corner: amber for unresolved change requests, the like purple for unread comments.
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
            {dot && <span aria-hidden="true" data-dot={dot} className={cn('absolute -top-1 -right-1 size-2 rounded-full ring-2 ring-card', dot === 'request' ? 'bg-warning-strong' : 'bg-like')} />}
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
          className={cn(cls, variant === 'card' ? 'px-1.5' : 'w-8 justify-center px-0!')}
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

function CommentIcon() {
  return (
    <svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" className="size-4 shrink-0">
      <path d="M21 15a2 2 0 0 1-2 2H7l-4 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2z" />
    </svg>
  )
}
