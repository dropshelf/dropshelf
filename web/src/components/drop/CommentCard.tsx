import { useEffect, useRef, useState, type ReactNode } from 'react'
import { CircleCheck, MapPin, MapPinOff, MessageSquareDiff, Terminal } from 'lucide-react'
import { detailOf } from '../../api/client'
import { useDeleteComment, useResolveComment } from '../../api/queries'
import type { Comment, Drop, User } from '../../api/types'
import { relative } from '../../lib/expiry'
import { canEdit } from '../../lib/roles'
import { cn } from '../ui/cn'
import Tooltip from '../ui/Tooltip'
import { withMentions } from './useMentions'

const nameOf = (o: { name: string; email: string }) => o.name || o.email

/** bodyOf is a comment's text with the people it mentions picked out, each with their email in a tooltip (design 2026-10-24 section 17). */
const bodyOf = (c: Comment) =>
  withMentions(c.body, c.mentions, (o, text, key) => (
    <Tooltip key={key} label={o.email}>
      <span className="font-semibold text-emph">{text}</span>
    </Tooltip>
  ))

/**
 * CommentCard is one top-level comment in the Overview's thread (design 2026-10-24 section 3.1): the
 * author and the time, a check at the top right that resolves it, the text, the replies indented
 * under it, and Reply and Delete. A resolved comment folds to one line where it was, with who
 * resolved it, and a click opens it again. The check is offered where the server would allow it, the
 * author and anyone who may edit the drop; anyone else sees a plain mark on a resolved comment and
 * nothing on an open one.
 *
 * The check stays the same element in both states, at the end of the card's first row, so a keyboard
 * user who resolves a comment keeps the focus on it, now named Reopen. It is never disabled while a
 * request runs, since disabling a focused button drops the focus; a second press waits instead.
 *
 * highlight is the comment a notification opened: it is opened if it was folded, scrolled into view
 * and given the focus, on its check or, for a reader who may not resolve, on Reply. The card does this
 * itself when it mounts, so it happens exactly when the thread has loaded.
 *
 * replyBox is the box the thread opens under this comment while someone replies to it; Comments owns
 * which one is open, since only one is at a time.
 *
 * Only a change request is work (design 2026-10-24 section 15): it carries a "Change request" tag and
 * the check. A comment, pinned or not, has neither, so it is never resolved or folded.
 *
 * pin is a pinned comment's chip (design 2026-10-24 sections 3.3 and 3.4): a button that shows the pin
 * on the website when onShow is given, a plain mark otherwise, and, when the pin's element is gone
 * from the live page, one quiet line saying so. onOpenChange tells the thread whether a resolved
 * comment is open, since only then is its pin drawn.
 */
export default function CommentCard({ comment: c, drop, me, highlight, highlightKey, onReply, replyBox, pin, onOpenChange }: {
  comment: Comment
  drop: Drop
  me: User
  highlight: boolean
  /** highlightKey changes when the same comment is highlighted again, so it comes back into view. */
  highlightKey?: string
  onReply: () => void
  replyBox?: ReactNode
  pin?: { number: number; gone: boolean; onShow?: () => void }
  onOpenChange?: (open: boolean) => void
}) {
  const li = useRef<HTMLLIElement>(null)
  const checkRef = useRef<HTMLButtonElement>(null)
  const replyRef = useRef<HTMLButtonElement>(null)
  const resolve = useResolveComment(drop.slug)
  const del = useDeleteComment(drop.slug)
  const [opened, setOpened] = useState(highlight)
  const moderator = canEdit(drop, me)
  const mayResolve = moderator || c.author.id === me.id
  const mayDelete = (x: Comment) => moderator || x.author.id === me.id
  const isResolved = c.resolved !== null
  const folded = isResolved && !opened
  const who = nameOf(c.author)

  // Adjusted during render rather than in an effect.
  const [seen, setSeen] = useState({ highlight, isResolved })
  if (seen.highlight !== highlight || seen.isResolved !== isResolved) {
    setSeen({ highlight, isResolved })
    if (highlight && !seen.highlight) setOpened(true)
    // Resolving folds the comment however the reader got here, a notification included; reopening
    // forgets that it was opened, so resolving it again folds it again.
    if (isResolved !== seen.isResolved) setOpened(false)
  }

  const openResolved = isResolved && opened
  useEffect(() => {
    onOpenChange?.(openResolved)
  }, [openResolved, onOpenChange])

  useEffect(() => {
    if (!highlight) return
    li.current?.scrollIntoView?.({ block: 'center' })
    ;(checkRef.current ?? replyRef.current)?.focus({ preventScroll: true })
  }, [highlight, highlightKey])

  const check = !c.changeRequest ? null : mayResolve ? (
    <button
      ref={checkRef}
      type="button"
      aria-label={`${isResolved ? 'Reopen' : 'Resolve'} ${who}'s comment`}
      aria-busy={resolve.isPending}
      onClick={() => {
        if (!resolve.isPending) resolve.mutate({ id: c.id, resolved: !isResolved })
      }}
      className={cn('-my-1 grid size-7 shrink-0 place-items-center rounded-sm hover:bg-muted focus-ring', isResolved ? 'text-success' : 'text-muted-foreground hover:text-success')}
    >
      <CircleCheck aria-hidden="true" className={cn('size-4', isResolved && 'fill-success-soft')} />
    </button>
  ) : isResolved ? (
    <span role="img" aria-label="Resolved" className="grid size-7 shrink-0 place-items-center text-success">
      <CircleCheck aria-hidden="true" className="size-4 fill-success-soft" />
    </span>
  ) : null

  const resolvedBy = c.resolved && <span className="shrink-0 text-xs font-semibold text-success">Resolved by {nameOf(c.resolved.by)}</span>
  const via = (x: Comment) =>
    x.via && (
      <span className="inline-flex items-center gap-1 rounded-full bg-emph-soft px-1.5 text-[11px] font-semibold text-emph">
        <Terminal aria-hidden="true" className="size-3" />
        via {x.via}
      </span>
    )
  const tag = c.changeRequest && (
    <span className="inline-flex items-center gap-1 rounded-full bg-warning-soft px-1.5 text-[11px] font-semibold text-warning">
      <MessageSquareDiff aria-hidden="true" className="size-3" />
      Change request
    </span>
  )
  const chip =
    pin &&
    (pin.onShow ? (
      <button type="button" aria-label={`Show pin ${pin.number} on the page`} onClick={pin.onShow} className="inline-flex items-center gap-0.5 rounded-full bg-emph-soft px-1.5 text-[11px] font-semibold text-emph hover:bg-emph-line focus-ring">
        <MapPin aria-hidden="true" className="size-3" />
        {pin.number}
      </button>
    ) : (
      <span role="img" aria-label={`Pin ${pin.number}`} className="inline-flex items-center gap-0.5 rounded-full bg-muted px-1.5 text-[11px] font-semibold text-muted-foreground">
        <MapPin aria-hidden="true" className="size-3" />
        <span aria-hidden="true">{pin.number}</span>
      </span>
    ))
  const line = (x: Comment, extra?: ReactNode) => (
    <p className="flex flex-wrap items-center gap-x-2 text-xs text-muted-foreground">
      <span>{nameOf(x.author)}, {relative(new Date(), new Date(x.createdAt))}</span>
      {via(x)}
      {extra}
    </p>
  )
  const deleteButton = (x: Comment) =>
    mayDelete(x) && (
      <button type="button" aria-label={`Delete comment by ${x.author.email}`} className="text-xs text-danger underline" disabled={del.isPending} onClick={() => del.mutate(x.id)}>
        Delete
      </button>
    )

  return (
    <li
      ref={li}
      data-comment-id={c.id}
      data-highlight={highlight}
      className={cn('rounded-md border text-sm', folded ? 'border-dashed px-3 py-1.5' : 'bg-subtle p-3', !folded && isResolved && 'border-dashed', highlight && 'ring-2 ring-ring')}
    >
      {/* One row in both states, ending in the check, so the check is never remounted. */}
      <div className="flex items-start gap-2">
        {folded ? (
          // The visible words are the accessible name, with what a click does said first for screen
          // readers, so a voice user can say what they see.
          <button type="button" onClick={() => setOpened(true)} className="flex min-w-0 flex-1 items-center gap-2 rounded-sm text-left focus-ring">
            <span className="sr-only">Open resolved comment:</span>{' '}
            <span className="shrink-0 font-semibold">{who}</span>{' '}
            <span className="min-w-0 flex-1 truncate text-muted-foreground">{c.body}</span>{' '}
            {resolvedBy}
          </button>
        ) : (
          <div className="min-w-0 flex-1">
            {line(
              c,
              <>
                {tag}
                {chip}
              </>,
            )}
            {resolvedBy}
          </div>
        )}
        {check}
      </div>
      {!folded && (
        <>
          <p className="whitespace-pre-wrap break-words">{bodyOf(c)}</p>
          {pin?.gone && (
            <p className="mt-1 flex items-center gap-1.5 text-xs text-muted-foreground">
              <MapPinOff aria-hidden="true" className="size-3.5" />
              Its spot is no longer on the page.
            </p>
          )}
          <div className="mt-1 flex flex-wrap items-center gap-3">
            <button ref={replyRef} type="button" aria-label={`Reply to ${who}`} aria-expanded={replyBox != null} className="rounded-sm text-xs font-semibold text-brand underline underline-offset-[3px] focus-ring" onClick={onReply}>
              Reply
            </button>
            {deleteButton(c)}
            {isResolved && (
              <button type="button" className="rounded-sm text-xs font-semibold text-muted-foreground focus-ring" onClick={() => setOpened(false)}>
                Fold
              </button>
            )}
          </div>
          {c.replies.length > 0 && (
            <ul aria-label="Replies" className="mt-2 space-y-2 border-l-2 border-border pl-3">
              {c.replies.map((r) => (
                <li key={r.id}>
                  {line(r)}
                  <p className="whitespace-pre-wrap break-words">{bodyOf(r)}</p>
                  <div className="mt-1">{deleteButton(r)}</div>
                </li>
              ))}
            </ul>
          )}
          {replyBox}
        </>
      )}
      {(resolve.isError || del.isError) && <p role="alert" className="mt-1 text-sm text-danger">{detailOf(resolve.error ?? del.error)}</p>}
    </li>
  )
}
