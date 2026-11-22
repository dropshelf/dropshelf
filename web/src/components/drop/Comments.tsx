import { useCallback, useEffect, useId, useLayoutEffect, useMemo, useRef, useState, type FormEvent, type KeyboardEvent, type ReactNode } from 'react'
import { detailOf } from '../../api/client'
import { useAddComment, useComments, useInstance, useMarkNotificationsRead, useUnreadComments } from '../../api/queries'
import type { Anchor, Comment, Drop, User } from '../../api/types'
import { byteLength, titleCountName } from '../../lib/format'
import { ArrowUp, MessageCircle, X } from 'lucide-react'
import Button from '../ui/Button'
import { cn } from '../ui/cn'
import PinGlyph from './PinGlyph'
import Tooltip from '../ui/Tooltip'
import ChangeRequestToggle from './ChangeRequestToggle'
import CommentCard from './CommentCard'
import { useMentions } from './useMentions'
import TitleCount from '../ui/TitleCount'
import type { Located, PinSpec } from '../viewer/usePinBridge'

/**
 * ThreadPins is what the thread needs from the frame, given only while the viewer can show pins: the
 * frame's page, what the pin script found, and the ways to draw, focus and reach a pin.
 */
export type ThreadPins = {
  path: string | null
  located: Map<string, Located>
  setPins: (pins: PinSpec[]) => void
  focus: (id: string) => void
  moveTo: (path: string) => void
  /** unreachable are pages a chip moved the frame to that never answered, gone since the pin was made. */
  unreachable: ReadonlySet<string>
}

/**
 * BoxPin is the comment box's pin icon and the spot it attached (design 2026-10-24 section 16): off,
 * picking a spot on the website, or a spot attached that the next comment is posted with. onClick does
 * what M does (off and attached pick, picking stops); onClear drops the spot (the chip's ×); onPosted
 * is called with the spot a comment was posted with, once that post lands.
 */
export type BoxPin = {
  state: 'off' | 'picking' | 'attached'
  unavailable: string | null
  attachment: { anchor: Anchor; label: string } | null
  onClick: () => void
  onClear: () => void
  onPosted: (anchor: Anchor) => void
}

/** reducedMotion is the reader's wish for less motion, so a scroll into view jumps rather than glides. */
const reducedMotion = () => typeof window !== 'undefined' && !!window.matchMedia?.('(prefers-reduced-motion: reduce)').matches

/**
 * Comments is the thread under a drop: every comment as text, oldest first, each with its replies
 * indented under it (one level deep, design 2026-10-18 section 3) and a Reply that opens a box
 * there, a delete on the ones this reader may actually remove, and the form for a new comment at the
 * end. Bodies are rendered as text by React and nothing here interprets them.
 *
 * Each top-level comment is a CommentCard, which offers delete and the resolved check exactly where the
 * server would allow them. aboveList is the viewer's agent hint, and highlight is the comment a notification opened.
 *
 * The form's cap is the instance's own social.maxCommentBytes, counted in bytes rather than in
 * characters because that is what the server counts: a Norwegian comment is two bytes per accented
 * letter, so a form that counted characters would say a body was fine and then watch it be refused.
 * There is no running count under the box (design 2026-10-24 section 3.1): only a body over the cap
 * says so. The cap is only advisory here, and deliberately so: the server enforces it, and while the
 * instance settings are still loading this form refuses nothing on their behalf.
 *
 * The box leads the section, above the threads, which come newest activity first (design-system.html,
 * Comments). Closed it is one line with only Post at its right end, inactive; focus opens it, and it
 * stays open while it holds words, a change request, a spot or a pick under way. Open, Change request
 * and Pin to page show below the text with Post. An empty thread says only "No comments yet".
 *
 * boxPin, given in the viewer on a drop with a website, is Pin to page (design 2026-10-24 section 16):
 * the page pin as a line icon, muted while off like Change request, teal on hover, filled teal with no
 * background while picking a spot, and faded, with a tooltip saying why, when the drop cannot take
 * comments on the page. An attached spot takes its place as a teal chip naming it, with a × that drops
 * it; the box takes the focus, and the spot is posted with the comment.
 *
 * The change-request icon beside it makes the comment a change request (section 15), off again after each post.
 *
 * pins draws this thread's pins on the website (sections 3.3 and 3.4): those made on the frame's page,
 * unresolved ones always and resolved ones while they are open. While pins are shown, the thread reads
 * all its pages, so a pinned comment past the first page is drawn too. A pin chip on another
 * page moves the frame there first and focuses the pin once the page has answered. A pin the page no
 * longer has says so under its comment; one hidden at this width shows neither the line nor a pin.
 */
export default function Comments({ drop, me, focusBox = false, highlight, highlightKey, aboveList, boxPin, pins, heading = true }: {
  drop: Drop
  me: User
  focusBox?: boolean
  highlight?: string
  /** highlightKey changes each time highlight is asked for, so the same comment can be brought back into view. */
  highlightKey?: string
  aboveList?: ReactNode
  boxPin?: BoxPin
  pins?: ThreadPins
  /** heading shows the "Comments | N" heading; false keeps it for screen readers only, where a tab already says it. */
  heading?: boolean
}) {
  const id = useId()
  const box = useRef<HTMLTextAreaElement>(null)
  // The comment-count door lands here with the box focused, and so does attaching a spot on the page.
  const attachedKey = boxPin?.attachment ? JSON.stringify(boxPin.attachment.anchor) : ''
  useEffect(() => {
    if (focusBox || attachedKey) box.current?.focus()
  }, [focusBox, attachedKey])
  const comments = useComments(drop.slug)
  const instance = useInstance()
  // Showing the thread reads it: the reader's unread comment lines on this drop are marked read, which
  // takes the purple dot off its comment count and the lines off the bell's unread number. Each id is
  // sent once, however often the list refreshes.
  const unreadHere = useUnreadComments().data?.filter((n) => n.drop.slug === drop.slug)
  const markRead = useMarkNotificationsRead()
  const sent = useRef(new Set<string>())
  const toMark = (unreadHere ?? []).map((n) => n.id).filter((i) => !sent.current.has(i))
  const markKey = toMark.join(',')
  useEffect(() => {
    if (!markKey) return
    const ids = markKey.split(',')
    ids.forEach((i) => sent.current.add(i))
    markRead.mutate({ ids })
    // markRead is a new object each render; the ids are what change.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [markKey])
  const add = useAddComment(drop.slug)
  const [body, setBody] = useState('')
  const mentions = useMentions(drop.slug, box, body, setBody)
  const [changeRequest, setChangeRequest] = useState(false)
  const [focused, setFocused] = useState(false)
  // Replies typed and left by clicking away, by the comment they answer, so Reply brings them back.
  const [replyDrafts, setReplyDrafts] = useState<Record<string, string>>({})
  const clearBox = () => {
    setBody('')
    setChangeRequest(false)
  }
  // The one open reply box, by the comment it answers.
  const [replyTo, setReplyTo] = useState<string | null>(null)
  // The server's order: open threads newest activity first, then resolved change requests, across
  // every page. The same split is kept here so a change request resolved just now moves down at once,
  // before the list is fetched again; on the server's own order it changes nothing.
  const items = useMemo(() => {
    const all = comments.data?.pages.flatMap((p) => p.items) ?? []
    const done = (c: Comment) => c.changeRequest && c.resolved !== null
    return [...all.filter((c) => !done(c)), ...all.filter(done)]
  }, [comments.data])
  // Resolved comments the reader has open, whose pins are drawn grey.
  const [open, setOpen] = useState<ReadonlySet<string>>(() => new Set())
  const openChanged = useCallback((id: string, on: boolean) => {
    setOpen((prev) => (prev.has(id) === on ? prev : on ? new Set([...prev, id]) : new Set([...prev].filter((x) => x !== id))))
  }, [])
  const withPins = pins !== undefined
  const path = pins?.path ?? null
  const specs = useMemo(
    () =>
      withPins
        ? items
            .filter((c) => c.anchor && c.number !== null && c.anchor.path === path && (c.resolved === null || open.has(c.id)))
            .map((c): PinSpec => ({ id: c.id, number: c.number!, resolved: c.resolved !== null, selector: c.anchor!.selector, tag: c.anchor!.tag, text: c.anchor!.text, point: c.anchor!.point }))
        : [],
    [withPins, items, path, open],
  )
  // The specs as a value, so the frame is told again only when they change.
  const specsKey = JSON.stringify(specs)
  const setPins = pins?.setPins
  const focusPin = pins?.focus
  const unreachable = pins?.unreachable
  // A pin whose chip moved the frame, focused once its page's pins are drawn. It survives the frame
  // being between pages (no pins while it loads) and is forgotten when the frame ends up anywhere but
  // the page it left or the page it was sent to, or when that page never answered.
  const pending = useRef<{ id: string; from: string | null; to: string } | null>(null)
  useEffect(() => {
    if (!setPins) return
    const list = JSON.parse(specsKey) as PinSpec[]
    setPins(list)
    const p = pending.current
    if (p && ((path !== p.from && path !== p.to) || unreachable?.has(p.to))) pending.current = null
    else if (p && path === p.to && list.some((s) => s.id === p.id)) {
      pending.current = null
      focusPin?.(p.id)
    }
  }, [specsKey, path, setPins, focusPin, unreachable])
  const pinOf = (c: Comment) => {
    if (c.number === null || !c.anchor) return undefined
    if (!pins) return { number: c.number, gone: false }
    const target = c.anchor.path
    const seen = target === pins.path ? pins.located.get(c.id) : undefined
    const gone = seen?.found === false || pins.unreachable.has(target)
    const hidden = seen?.found === true && !seen.visible
    const onShow = () => {
      if (target === pins.path) pins.focus(c.id)
      else {
        pending.current = { id: c.id, from: pins.path, to: target }
        pins.moveTo(target)
      }
    }
    return { number: c.number, gone, onShow: gone || hidden ? undefined : onShow }
  }
  // A comment a notification opened may be on a later page: read on until it is found or the thread
  // ends, and say so when it is no longer there.
  const found = highlight === undefined || items.some((c) => c.id === highlight)
  const { hasNextPage, isFetchingNextPage, fetchNextPage, isSuccess } = comments
  useEffect(() => {
    if ((!found || withPins) && isSuccess && hasNextPage && !isFetchingNextPage) void fetchNextPage()
  }, [found, withPins, isSuccess, hasNextPage, isFetchingNextPage, fetchNextPage])
  const gone = !found && isSuccess && !hasNextPage

  const max = instance.data?.social.maxCommentBytes
  // Trimmed before it is counted, because the server trims before it counts.
  const text = body.trim()
  // Open while it has focus or holds anything to post: words, a change request, a spot or a pick under way.
  const expanded = focused || body !== '' || changeRequest || !!boxPin?.attachment || boxPin?.state === 'picking'
  // Opening on focus grows the box downwards, which can push its tools out of the panel's view; once it
  // has grown, the whole box is brought into view.
  const frame = useRef<HTMLDivElement>(null)
  const wasOpen = useRef(expanded)
  useEffect(() => {
    const opened = expanded && !wasOpen.current
    wasOpen.current = expanded
    if (!opened || !focused) return
    const t = setTimeout(() => frame.current?.scrollIntoView?.({ block: 'nearest', behavior: reducedMotion() ? 'auto' : 'smooth' }), 210)
    return () => clearTimeout(t)
  }, [expanded, focused])
  const tooLong = max !== undefined && byteLength(text) > max

  function submit(e: FormEvent) {
    e.preventDefault()
    if (text === '' || tooLong) return
    const anchor = boxPin?.attachment?.anchor
    add.mutate(
      { body: text, changeRequest, anchor, mentions: mentions.ids(text) },
      {
        onSuccess: () => {
          clearBox()
          mentions.reset()
          if (anchor) boxPin?.onPosted(anchor)
        },
      },
    )
  }

  return (
    <section aria-labelledby={`${id}-heading`} className="space-y-3">
      {/* The same "title | count" as every heading with a count (ui/TitleCount); hidden when a tab
          around the thread already says it. */}
      <h2 id={`${id}-heading`} aria-label={titleCountName('Comments', drop.social.comments)} className={heading ? 'text-sm font-semibold' : 'sr-only'}>
        <TitleCount title="Comments" count={drop.social.comments} />
      </h2>
      {aboveList}
      {/* The box leads the section: new threads land right under it, newest first. */}
      <form onSubmit={submit} className="space-y-2">
        {/* One box (design-system.html, Comments). Closed, it is one line with only Post at its right
            end; open, Change request and Pin to page show below the text, under a hairline, with Post.
            It opens on focus and stays open while it holds anything to post. */}
        <div
          ref={frame}
          onFocus={() => setFocused(true)}
          onBlur={(e) => {
            if (!e.currentTarget.contains(e.relatedTarget as Node | null)) setFocused(false)
          }}
          className={cn(
            'relative rounded-card bg-surface shadow-[inset_0_0_0_1px_var(--line-field)] transition-shadow duration-[120ms]',
            'focus-within:shadow-[inset_0_0_0_1px_var(--focus),0_0_0_3px_color-mix(in_srgb,var(--focus)_22%,transparent)]',
            !expanded && 'flex items-center',
          )}
        >
          <textarea
            id={`${id}-body`}
            aria-label="Add a comment"
            placeholder={boxPin?.attachment ? `Comment on ${boxPin.attachment.label}` : 'Add a comment, @ to mention'}
            ref={box}
            data-comment-box
            value={body}
            onChange={(e) => setBody(e.target.value)}
            {...mentions.textareaProps}
            onKeyDown={mentions.onKeyDown}
            // While the @ list is up, Esc closes it and leaves the viewer open.
            data-escape-stays={mentions.open || undefined}
            rows={expanded ? 3 : 1}
            className={cn(
              'block w-full min-w-0 resize-none bg-transparent px-3 py-2.5 text-label leading-5 text-text outline-none placeholder:text-faint',
              'transition-[height] duration-200 ease-[cubic-bezier(.2,.8,.2,1)] motion-reduce:transition-none',
              expanded ? 'h-[72px]' : 'h-10 flex-1',
            )}
          />
          <div className={cn('flex items-center gap-1', expanded ? 'px-1.5 pt-1 pb-1.5 shadow-[inset_0_1px_0_var(--line)]' : 'shrink-0 pr-1.5')}>
            {expanded && (
              <>
                <ChangeRequestToggle pressed={changeRequest} onToggle={() => setChangeRequest(!changeRequest)} />
                {boxPin?.attachment ? (
                  <span className="inline-flex h-6 min-w-0 items-center gap-1 rounded-sm bg-accent-soft pr-1 pl-2 text-xs font-medium text-accent-text">
                    {/* A spot already picked: the teardrop with a dot. */}
                    <PinGlyph mark="dot" className="size-[13px] shrink-0" />
                    <span className="sr-only">Pinned to</span> <span className="truncate">{boxPin.attachment.label}</span>
                    <button
                      type="button"
                      aria-label="Remove the spot"
                      onClick={() => {
                        boxPin.onClear()
                        box.current?.focus()
                      }}
                      className="grid size-[18px] shrink-0 place-items-center rounded-sm hover:bg-[color-mix(in_srgb,var(--accent)_15%,transparent)] focus-ring"
                    >
                      <X aria-hidden="true" className="size-3" />
                    </button>
                  </span>
                ) : (
                  boxPin && (
                    <Tooltip label={boxPin.unavailable ?? (boxPin.state === 'picking' ? 'Stop picking' : 'Pin to page')}>
                      {/* The page's pin as a line icon, muted like Change request at rest, teal on hover,
                          and filled teal with no background while picking; faded when unavailable. */}
                      <button
                        type="button"
                        aria-label="Pin to page"
                        aria-pressed={boxPin.state === 'picking'}
                        aria-disabled={boxPin.unavailable !== null}
                        data-state={boxPin.state}
                        onClick={() => boxPin.unavailable === null && boxPin.onClick()}
                        className={cn(
                          'grid size-7 shrink-0 place-items-center rounded-md transition-colors duration-[120ms] focus-ring',
                          boxPin.unavailable !== null
                            ? 'cursor-not-allowed text-faint'
                            : boxPin.state === 'picking'
                              ? 'text-accent-text'
                              : 'text-text-muted hover:bg-hover hover:text-accent-text',
                        )}
                      >
                        <PinGlyph filled={boxPin.state === 'picking'} />
                      </button>
                    </Tooltip>
                  )
                )}
                <span className="flex-1" />
              </>
            )}
            {/* Post is the one element in both states, so it keeps the focus as the box opens. */}
            <Tooltip label="Post">
              <Button type="submit" size="icon-sm" aria-label="Post" disabled={add.isPending || text === '' || tooLong} className="rounded-full shadow-none [&_svg]:size-[15px]">
                <ArrowUp aria-hidden="true" />
              </Button>
            </Tooltip>
          </div>
          {mentions.list}
        </div>
        {tooLong && <p role="alert" className="text-label text-danger">Too long, at most {max} bytes</p>}
        {add.isError && <p role="alert" className="text-label text-danger">{detailOf(add.error)}</p>}
      </form>
      {gone && <p role="status" className="text-label text-text-muted">That comment is no longer here.</p>}
      {comments.isPending && <p role="status" className="text-label text-text-muted">Loading comments</p>}
      {comments.isError && <p role="alert" className="text-label text-danger">The comments could not be loaded. {detailOf(comments.error)}</p>}
      {comments.isSuccess && items.length === 0 && (
        <div className="grid place-items-center gap-1.5 px-4 py-9 text-center">
          <span aria-hidden="true" className="mb-2 grid size-10 place-items-center rounded-card bg-sunken text-text-muted shadow-[inset_0_0_0_1px_var(--line)]">
            <MessageCircle className="size-[18px]" />
          </span>
          <p className="text-label font-medium">No comments yet</p>
        </div>
      )}
      {/* The thread is one flat list, a hairline between comments; each comment's own 8px side padding
          is taken back so its text lines up with the box. */}
      <ul className="-mx-2">
        {items.map((c) => (
          <CommentCard
            key={c.id}
            comment={c}
            drop={drop}
            me={me}
            highlight={c.id === highlight}
            highlightKey={highlightKey}
            pin={pinOf(c)}
            onOpenChange={(on) => openChanged(c.id, on)}
            onReply={() => setReplyTo(c.id)}
            replyBox={
              replyTo === c.id ? (
                <ReplyBox
                  slug={drop.slug}
                  parent={c}
                  who={c.author.name || c.author.email}
                  max={max}
                  draft={replyDrafts[c.id] ?? ''}
                  onClose={(draft) => {
                    setReplyDrafts((d) => ({ ...d, [c.id]: draft }))
                    setReplyTo(null)
                  }}
                />
              ) : undefined
            }
          />
        ))}
      </ul>
      {comments.hasNextPage && (
        <Button variant="secondary" size="sm" onClick={() => void comments.fetchNextPage()} disabled={comments.isFetchingNextPage}>
          Load more
        </Button>
      )}
    </section>
  )
}

/**
 * ReplyBox is the box under a comment's last reply: focused when it opens, Post reply sends the
 * trimmed body with the parent's id. There is no Cancel: Esc or a click anywhere outside the box puts
 * it away, keeping what was typed, which comes back when Reply is pressed again. After a post or Esc
 * the focus goes back to the Reply button that opened it.
 */
function ReplyBox({ slug, parent, who, max, draft, onClose }: { slug: string; parent: Comment; who: string; max: number | undefined; draft: string; onClose: (draft: string) => void }) {
  const id = useId()
  const box = useRef<HTMLTextAreaElement>(null)
  const add = useAddComment(slug)
  // A reply left by clicking away comes back when Reply is pressed again.
  const [body, setBody] = useState(draft)
  const mentions = useMentions(slug, box, body, setBody)
  const frame = useRef<HTMLDivElement>(null)
  // The box grows with its text, a picked mention included, from one line up to eight.
  useLayoutEffect(() => {
    const el = box.current
    if (!el) return
    el.style.height = 'auto'
    el.style.height = `${Math.min(Math.max(el.scrollHeight, 36), 180)}px`
  }, [body])
  // Focused when it opens, and brought whole into view, its Post reply included.
  useEffect(() => {
    box.current?.focus({ preventScroll: true })
    frame.current?.scrollIntoView?.({ block: 'nearest', behavior: reducedMotion() ? 'auto' : 'smooth' })
  }, [])
  const text = body.trim()
  const tooLong = max !== undefined && byteLength(text) > max

  // A click away puts the box away, keeping what was typed for next time. Not while it is posting, and
  // not when the whole window loses the focus (another app or tab), which is no choice about the reply.
  const latest = useRef({ body, pending: add.isPending, onClose })
  // Set once the box is being put away (posted or Esc), so the focus moving to Reply is not read as a
  // click away that would save the text again as a draft.
  const closing = useRef(false)
  useLayoutEffect(() => {
    latest.current = { body, pending: add.isPending, onClose }
  })
  useEffect(() => {
    const el = frame.current
    if (!el) return
    const away = (e: FocusEvent) => {
      if (closing.current || el.contains(e.relatedTarget as Node | null) || latest.current.pending) return
      setTimeout(() => {
        if (closing.current || !el.isConnected) return
        if (document.hasFocus() && !el.contains(document.activeElement)) latest.current.onClose(latest.current.body)
      })
    }
    el.addEventListener('focusout', away)
    return () => el.removeEventListener('focusout', away)
  }, [])

  // Posted or put away with Esc, the focus goes back to Reply; a click elsewhere leaves it where it went.
  function close(keep: string) {
    closing.current = true
    const li = box.current?.closest('li')
    onClose(keep)
    li?.querySelector<HTMLElement>('button[aria-label^="Reply to"]')?.focus()
  }
  function submit(e: FormEvent) {
    e.preventDefault()
    if (text === '' || tooLong) return
    add.mutate({ body: text, parentId: parent.id, mentions: mentions.ids(text) }, { onSuccess: () => close('') })
  }
  function onKey(e: KeyboardEvent<HTMLTextAreaElement>) {
    // The @ list takes its keys first, Esc included: it closes the list and not the reply box.
    if (mentions.onKeyDown(e)) return
    if (e.key === 'Escape') {
      e.stopPropagation()
      close(body)
    }
  }

  return (
    <form onSubmit={submit} data-escape-stays className="mt-3 space-y-2">
      <label htmlFor={`${id}-reply`} className="sr-only">
        Reply to {who}
      </label>
      {/* The same box as the comment's: the text, then under a subtle rule Post reply on the right; no
          Cancel, since a click away or Esc puts it away. A reply is neither a change request nor pinned,
          so it has no tools on the left. While it is written in, it takes the comment box's focus ring. */}
      <div
        ref={frame}
        className="relative rounded-md bg-surface shadow-[inset_0_0_0_1px_var(--line-field)] transition-shadow duration-[120ms] focus-within:shadow-[inset_0_0_0_1px_var(--focus),0_0_0_3px_color-mix(in_srgb,var(--focus)_22%,transparent)]"
      >
        {/* One line to start, growing with what is typed up to eight lines, then scrolling. */}
        <textarea
          id={`${id}-reply`}
          ref={box}
          value={body}
          onChange={(e) => setBody(e.target.value)}
          {...mentions.textareaProps}
          onKeyDown={onKey}
          rows={1}
          className="block h-9 max-h-[180px] w-full resize-none bg-transparent px-3 py-2 text-label leading-5 text-text outline-none placeholder:text-faint"
        />
        <div className="flex items-center justify-end gap-0.5 px-1.5 pt-1 pb-1.5 shadow-[inset_0_1px_0_var(--line)]">
          <Tooltip label="Post reply">
            <Button type="submit" size="icon-sm" aria-label="Post reply" disabled={add.isPending || text === '' || tooLong} className="rounded-full shadow-none [&_svg]:size-[15px]">
              <ArrowUp aria-hidden="true" />
            </Button>
          </Tooltip>
        </div>
        {mentions.list}
      </div>
      {tooLong && <p role="alert" className="text-label text-danger">Too long, at most {max} bytes</p>}
      {add.isError && <p role="alert" className="text-label text-danger">{detailOf(add.error)}</p>}
    </form>
  )
}
