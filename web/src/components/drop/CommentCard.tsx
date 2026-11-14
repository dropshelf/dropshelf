import { useEffect, useId, useRef, useState, type ReactNode } from 'react'
import { ChevronsDownUp, CircleCheck, MapPinOff, MessageSquareDiff, Reply, SmilePlus, Terminal, Trash2 } from 'lucide-react'
import { detailOf } from '../../api/client'
import { useDeleteComment, useReact, useResolveComment } from '../../api/queries'
import type { Comment, Drop, User } from '../../api/types'
import { agoCompact, relative } from '../../lib/expiry'
import type { ReactionName } from '../../lib/reactions'
import { canEdit } from '../../lib/roles'
import { cn } from '../ui/cn'
import Tooltip from '../ui/Tooltip'
import PinGlyph from './PinGlyph'
import ReactionPicker from './ReactionPicker'
import Reactions from './Reactions'
import { withMentions } from './useMentions'

const nameOf = (o: { name: string; email: string }) => o.name || o.email

/** bodyOf is a comment's text with the people it mentions picked out, each with their email in a tooltip (design 2026-10-24 section 17). */
const bodyOf = (c: Comment) =>
  withMentions(c.body, c.mentions, (o, text, key) => (
    <Tooltip key={key} label={o.email}>
      <span className="font-semibold text-emph">{text}</span>
    </Tooltip>
  ))

// The action icons (Fold, Delete, Reply, Resolve) hide until the card is hovered or holds the focus,
// by opacity so they keep their place and stay in the tab order: tabbing to one shows them all. A
// highlighted comment shows them too, and on a touch screen, with no hover, they always show. Only a
// resolved change request's check stays in sight, since it says the comment's state.
const hidden =
  'opacity-0 transition-opacity duration-[120ms] group-hover/cm:opacity-100 group-focus-within/cm:opacity-100 group-data-[highlight=true]/cm:opacity-100 motion-reduce:transition-none [@media(hover:none)]:opacity-100'
const iconButton = 'grid size-7 shrink-0 place-items-center rounded-md text-muted-foreground hover:bg-muted hover:text-foreground focus-ring [&_svg]:size-4'
// A reply's own icons (React, the divider, Delete) show when that reply is hovered or focused, not the
// whole card, so a thread with many replies does not light up at once.
const replyHidden =
  'opacity-0 transition-opacity duration-[120ms] group-hover/rp:opacity-100 group-focus-within/rp:opacity-100 group-data-[highlight=true]/cm:opacity-100 motion-reduce:transition-none [@media(hover:none)]:opacity-100'
// The divider between React and the other icons: 1px, 16px tall, the subtlest line in the system.
const divider = 'mx-1 h-4 w-px shrink-0 bg-border'

/**
 * ReactControl is React and the picker it opens (design 2026-11-09): an icon button like Reply that
 * stays pressed and in sight while the picker is open, and takes the focus back when a pick or Esc
 * closes it.
 */
function ReactControl({ id, label, mine, open, onOpen, onPick, className }: {
  id: string
  label: string
  mine: string[]
  open: boolean
  onOpen: (open: boolean) => void
  onPick: (emoji: ReactionName) => void
  className: string
}) {
  const button = useRef<HTMLButtonElement>(null)
  const pickerId = useId()
  return (
    <>
      <Tooltip label="React">
        <button
          ref={button}
          type="button"
          data-react-for={id}
          aria-label={label}
          aria-expanded={open}
          aria-controls={open ? pickerId : undefined}
          onClick={() => onOpen(!open)}
          className={cn(iconButton, className, 'aria-expanded:bg-muted aria-expanded:text-foreground aria-expanded:opacity-100')}
        >
          <SmilePlus aria-hidden="true" />
        </button>
      </Tooltip>
      {open && (
        <ReactionPicker
          id={pickerId}
          mine={mine}
          anchor={button}
          onClose={(refocus) => {
            onOpen(false)
            if (refocus) button.current?.focus()
          }}
          onPick={(emoji) => {
            onPick(emoji)
            onOpen(false)
            button.current?.focus()
          }}
        />
      )}
    </>
  )
}

/**
 * CommentCard is one top-level comment in the Overview's thread (design components/drop-viewer.md,
 * Comments; variation A of explorations/comments-explorations.html): the pin when it has one, the
 * author, a dot and the compact time, the Change request tag at the top right, the text, the replies
 * indented under it, and the action icons at the bottom right: Fold on an opened resolved comment,
 * Delete, Reply and the Resolve check. A resolved comment folds to one line where it was, with who
 * resolved it, and a click opens it again. The check is offered where the server would allow it, the
 * author and anyone who may edit the drop; anyone else sees a plain mark on a resolved comment and
 * nothing on an open one.
 *
 * The check ends the action row on an open card and the one row of a folded one, so resolving moves it
 * to a new element; a keyboard user who resolves a comment gets the focus back on it, now named Reopen.
 * It is never disabled while a request runs, since disabling a focused button drops the focus; a
 * second press waits instead.
 *
 * highlight is the comment a notification opened: it is opened if it was folded, scrolled into view
 * and given the focus, on its check or, for a reader who may not resolve, on Reply. The card does this
 * itself when it mounts, so it happens exactly when the thread has loaded.
 *
 * replyBox is the box the thread opens under this comment while someone replies to it; Comments owns
 * which one is open, since only one is at a time.
 *
 * Reactions (design 2026-11-09, variation B of explorations/comment-reactions-explorations.html):
 * the comment's and each reply's emoji pills at the left of its action row, and React first in the
 * icon group, then a 1px divider, then the other icons. A reaction shows at once and is put back,
 * with the reason in a toast, if the server refuses it. A folded comment shows neither.
 *
 * Only a change request is work (design 2026-10-24 section 15): it carries a "Change request" tag and
 * the check. A comment, pinned or not, has neither, so it is never resolved or folded.
 *
 * pin makes the comment's number a pinned one (design 2026-10-24 sections 3.3 and 3.4, and the pin
 * numbers exploration of 2026-11-14): the thread is the drop's one numbered list, #1 to #6, and a
 * small solid pin after a number says that comment is also on the page, so a first pin reading 6 has
 * its 1 to 5 in sight. The number and its pin are one button that shows the pin on the website when
 * onShow is given, a plain mark otherwise, and, when the pin's element is gone from the live page,
 * one quiet line says so. The number is said once: no numbered badge beside it. onOpenChange tells the thread whether a resolved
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
  const react = useReact(drop.slug, { id: me.id, email: me.email, name: me.name })
  // The comment or reply whose picker is open, and the reaction just added, which pops once.
  const [picking, setPicking] = useState<string | null>(null)
  const [pop, setPop] = useState<{ id: string; emoji: string } | null>(null)
  const [opened, setOpened] = useState(highlight)
  const moderator = canEdit(drop, me)
  const mayResolve = moderator || c.author.id === me.id
  // Deleting is the author's or an admin's alone, as the server decides: the owner and editors
  // moderate by resolving, never by removing someone else's words.
  const mayDelete = (x: Comment) => x.author.id === me.id || me.admin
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

  // Resolving or reopening re-renders the check in the other row; the focus follows it there.
  const refocus = useRef(false)
  useEffect(() => {
    if (refocus.current) {
      refocus.current = false
      checkRef.current?.focus()
    }
  }, [isResolved])

  const openResolved = isResolved && opened
  useEffect(() => {
    onOpenChange?.(openResolved)
  }, [openResolved, onOpenChange])

  useEffect(() => {
    if (!highlight) return
    li.current?.scrollIntoView?.({ block: 'center' })
    ;(checkRef.current ?? replyRef.current)?.focus({ preventScroll: true })
  }, [highlight, highlightKey])

  const resolvedState = isResolved && c.changeRequest
  const check = !c.changeRequest ? null : mayResolve ? (
    <Tooltip label={isResolved ? 'Reopen' : 'Resolve'}>
      <button
        ref={checkRef}
        type="button"
        aria-label={`${isResolved ? 'Reopen' : 'Resolve'} ${who}'s comment`}
        aria-busy={resolve.isPending}
        onClick={() => {
          if (resolve.isPending) return
          refocus.current = document.activeElement === checkRef.current
          resolve.mutate({ id: c.id, resolved: !isResolved })
        }}
        // A resolved check stays in sight: it says the comment's state. Resolve hides with the rest.
        className={cn(iconButton, isResolved ? 'text-success hover:text-success' : cn('hover:text-success', hidden))}
      >
        <CircleCheck aria-hidden="true" className={cn(isResolved && 'fill-success-soft')} />
      </button>
    </Tooltip>
  ) : isResolved ? (
    <Tooltip label="Resolved">
      <span role="img" aria-label="Resolved" className="grid size-7 shrink-0 place-items-center text-success">
        <CircleCheck aria-hidden="true" className="size-4 fill-success-soft" />
      </span>
    </Tooltip>
  ) : null

  const via = (x: Comment) =>
    x.via && (
      <span className="inline-flex items-center gap-1 rounded-full bg-emph-soft px-1.5 text-[11px] leading-4 font-semibold text-emph">
        <Terminal aria-hidden="true" className="size-3" />
        via {x.via}
      </span>
    )
  const tag = c.changeRequest && (
    <span className="mt-px inline-flex shrink-0 items-center gap-1 rounded-full bg-warning-soft px-1.5 text-[11px] leading-4 font-semibold whitespace-nowrap text-warning">
      <MessageSquareDiff aria-hidden="true" className="size-3" />
      Change request
    </span>
  )
  // The time is compact on screen, "2h", the words for a screen reader, and the full date and time on hover.
  const time = (x: Comment) => {
    const at = new Date(x.createdAt)
    return (
      <time dateTime={x.createdAt} title={at.toLocaleString('en-GB', { day: 'numeric', month: 'short', year: 'numeric', hour: '2-digit', minute: '2-digit' })} className="text-xs leading-[18px] whitespace-nowrap text-muted-foreground tabular-nums">
        <span aria-hidden="true">{agoCompact(at)}</span>
        <span className="sr-only">{relative(new Date(), at)}</span>
      </time>
    )
  }
  // A top-level comment's number on the drop, the one people, pins, the CLI and agents use (#4);
  // a reply has none. A pinned one is teal with a small pin after it, grey once resolved.
  const number = (x: Comment) => {
    if (x.number === null) return null
    const plain = 'text-xs leading-[18px] tabular-nums'
    if (!pin || x !== c) return <span className={cn(plain, 'text-muted-foreground')}>#{x.number}</span>
    const tone = isResolved ? 'text-muted-foreground' : 'text-brand'
    const glyph = <PinGlyph filled mark="none" className="size-3 shrink-0" />
    return pin.onShow ? (
      <Tooltip label="Show on the page">
        <button
          type="button"
          aria-label={`Show #${x.number} on the page`}
          onClick={pin.onShow}
          className={cn(plain, tone, '-mx-1 inline-flex h-5 items-center gap-0.5 rounded-sm px-1 font-semibold hover:bg-accent-soft focus-ring')}
        >
          #{x.number}
          {glyph}
        </button>
      </Tooltip>
    ) : (
      <span className={cn(plain, tone, 'inline-flex items-center gap-0.5 font-semibold')}>
        #{x.number}
        <span role="img" aria-label={isResolved ? 'Pinned, resolved' : 'Pinned'}>
          {glyph}
        </span>
      </span>
    )
  }
  const byline = (x: Comment) => (
    <span className="flex min-w-0 flex-1 flex-wrap items-center gap-x-1.5">
      {number(x)}
      <span className="text-label leading-[18px] font-semibold">{nameOf(x.author)}</span>
      <span aria-hidden="true" className="text-xs text-muted-foreground">
        ·
      </span>
      {time(x)}
      {via(x)}
    </span>
  )
  const toggle = (x: Comment, emoji: ReactionName, on: boolean) => {
    setPop(on ? { id: x.id, emoji } : null)
    // Taking back the last of a reaction removes its pill, which may hold the focus: React takes it.
    const last = x.reactions.find((r) => r.emoji === emoji)
    if (!on && last?.mine && last.count === 1) li.current?.querySelector<HTMLElement>(`[data-react-for="${x.id}"]`)?.focus()
    // A refusal is put back and said in a toast by useReact itself, for every request, not only the last.
    react.mutate({ commentId: x.id, emoji, on })
  }
  const reactions = (x: Comment, size: 'card' | 'reply') => (
    <Reactions reactions={x.reactions} meId={me.id} size={size} pop={pop?.id === x.id ? pop.emoji : null} onPopEnd={() => setPop(null)} onToggle={(emoji, on) => toggle(x, emoji, on)} />
  )
  const reactControl = (x: Comment, kind: 'comment' | 'reply', className: string) => (
    <ReactControl
      id={x.id}
      label={`Add a reaction to ${nameOf(x.author)}'s ${kind}`}
      mine={x.reactions.filter((r) => r.mine).map((r) => r.emoji)}
      open={picking === x.id}
      onOpen={(open) => setPicking(open ? x.id : null)}
      onPick={(emoji) => toggle(x, emoji, !x.reactions.some((r) => r.emoji === emoji && r.mine))}
      className={className}
    />
  )
  const deleteButton = (x: Comment, hide = hidden) =>
    mayDelete(x) && (
      <Tooltip label="Delete">
        <button type="button" aria-label={`Delete comment by ${x.author.email}`} disabled={del.isPending} onClick={() => del.mutate(x.id)} className={cn(iconButton, 'hover:bg-danger-soft hover:text-danger', hide)}>
          <Trash2 aria-hidden="true" />
        </button>
      </Tooltip>
    )

  if (folded) {
    return (
      <li ref={li} data-comment-id={c.id} data-highlight={highlight} className={cn('group/cm rounded-card border border-dashed px-2 py-1.5 text-sm', highlight && 'ring-2 ring-ring')}>
        {/* One row, ending in the check, the same element as when it is open, so it is never remounted. */}
        <div className="flex items-center gap-2">
          {/* The visible words are the accessible name, with what a click does said first for screen
              readers, so a voice user can say what they see. */}
          <button type="button" onClick={() => setOpened(true)} className="flex min-w-0 flex-1 items-center gap-2 rounded-sm text-left focus-ring">
            <span className="sr-only">Open resolved comment:</span>{' '}
            {c.number !== null && (
              <span className="inline-flex shrink-0 items-center gap-0.5 text-xs leading-[18px] text-muted-foreground tabular-nums">
                #{c.number}
                {/* Decorative here: the open card names its pin. */}
                {pin && <PinGlyph filled mark="none" className="size-3 shrink-0" />}
              </span>
            )}{' '}
            <span className="shrink-0 text-label font-semibold">{who}</span>{' '}
            <span className="min-w-0 flex-1 truncate text-label text-muted-foreground">
              <span>Resolved by {c.resolved && nameOf(c.resolved.by)}</span> · {c.body}
            </span>
          </button>
          {check}
        </div>
        {(resolve.isError || del.isError) && <p role="alert" className="mt-1 text-sm text-danger">{detailOf(resolve.error ?? del.error)}</p>}
      </li>
    )
  }

  return (
    <li
      ref={li}
      data-comment-id={c.id}
      data-highlight={highlight}
      className={cn('group/cm rounded-card border bg-subtle p-3 text-sm', resolvedState && 'border-dashed', highlight && 'ring-2 ring-ring')}
    >
      <div className="mb-1 flex items-start gap-2">
        <div className="min-w-0 flex-1">
          {byline(c)}
          {c.resolved && <span className="block text-xs font-semibold text-success">Resolved by {nameOf(c.resolved.by)}</span>}
        </div>
        {tag}
      </div>
      <p className="whitespace-pre-wrap break-words">{bodyOf(c)}</p>
      {pin?.gone && (
        <p className="mt-1 flex items-center gap-1.5 text-xs text-muted-foreground">
          <MapPinOff aria-hidden="true" className="size-3.5" />
          Its spot is no longer on the page.
        </p>
      )}
      <div className="relative mt-1 -mr-1 -mb-1 flex items-center gap-2">
        {reactions(c, 'card')}
        <div data-actions className="ml-auto flex items-center gap-0.5">
          {reactControl(c, 'comment', hidden)}
          <span data-divider aria-hidden="true" className={cn(divider, hidden)} />
          {isResolved && (
            <Tooltip label="Fold">
              <button type="button" aria-label={`Fold ${who}'s resolved comment`} onClick={() => setOpened(false)} className={cn(iconButton, hidden)}>
                <ChevronsDownUp aria-hidden="true" />
              </button>
            </Tooltip>
          )}
          {deleteButton(c)}
          <Tooltip label="Reply">
            <button ref={replyRef} type="button" aria-label={`Reply to ${who}`} aria-expanded={replyBox != null} onClick={onReply} className={cn(iconButton, hidden)}>
              <Reply aria-hidden="true" />
            </button>
          </Tooltip>
          {check}
        </div>
      </div>
      {c.replies.length > 0 && (
        <ul aria-label="Replies" className="mt-2 space-y-2.5 border-l-2 border-border pl-3">
          {c.replies.map((r) => (
            <li key={r.id} className="group/rp">
              <div className="mb-0.5">{byline(r)}</div>
              <p className="whitespace-pre-wrap break-words">{bodyOf(r)}</p>
              <div className="relative -mr-1 -mb-1 flex items-center gap-2">
                {reactions(r, 'reply')}
                <div data-actions className="ml-auto flex items-center gap-0.5">
                  {reactControl(r, 'reply', replyHidden)}
                  {mayDelete(r) && (
                    <>
                      <span data-divider aria-hidden="true" className={cn(divider, replyHidden)} />
                      {deleteButton(r, replyHidden)}
                    </>
                  )}
                </div>
              </div>
            </li>
          ))}
        </ul>
      )}
      {replyBox}
      {(resolve.isError || del.isError) && <p role="alert" className="mt-1 text-sm text-danger">{detailOf(resolve.error ?? del.error)}</p>}
    </li>
  )
}
