import { useCallback, useEffect, useId, useLayoutEffect, useMemo, useRef, useState, type FormEvent, type KeyboardEvent, type ReactNode } from 'react'
import { detailOf } from '../../api/client'
import { useAddComment, useComments, useInstance, useMarkNotificationsRead, useUnreadComments } from '../../api/queries'
import type { Anchor, Comment, Drop, User } from '../../api/types'
import { byteLength, titleCountName } from '../../lib/format'
import { ArrowUp, X } from 'lucide-react'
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
 * The box leads the section, above the threads, which come newest activity first. It is the text and,
 * under a subtle rule, its tools: Change request and Pin to page on the left, Post (an arrow up) on
 * the right (design components/drop-viewer.md, Comments 8). Empty and unfocused it is one line with
 * the tools folded away and Post still in sight, inactive; focus opens it, animated, and it stays
 * open while it holds words, a change request, a spot or a pick under way.
 *
 * boxPin, given in the viewer on a drop with a website, is Pin to page (design 2026-10-24 section 16):
 * the page pin as a line icon, muted while off like Change request, teal on hover, filled teal with no
 * background while picking a spot, and faded, with a tooltip saying why, when the drop cannot take
 * comments on the page. An attached spot takes its place as a green chip naming it, with a × that
 * drops it; the box takes the focus, and the spot is posted with the comment.
 *
 * The change-request icon beside it makes the comment a change request (section 15), off again after each post.
 *
 * pins draws this thread's pins on the website (sections 3.3 and 3.4): those made on the frame's page,
 * unresolved ones always and resolved ones while they are open. While pins are shown, the thread reads
 * all its pages, so a pinned comment past the first page is drawn too. A pin chip on another
 * page moves the frame there first and focuses the pin once the page has answered. A pin the page no
 * longer has says so under its comment; one hidden at this width shows neither the line nor a pin.
 */
export default function Comments({ drop, me, focusBox = false, highlight, highlightKey, aboveList, boxPin, pins }: {
  drop: Drop
  me: User
  focusBox?: boolean
  highlight?: string
  /** highlightKey changes each time highlight is asked for, so the same comment can be brought back into view. */
  highlightKey?: string
  aboveList?: ReactNode
  boxPin?: BoxPin
  pins?: ThreadPins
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
            .filter((c) => c.anchor && c.pinNumber !== null && c.anchor.path === path && (c.resolved === null || open.has(c.id)))
            .map((c): PinSpec => ({ id: c.id, number: c.pinNumber!, resolved: c.resolved !== null, selector: c.anchor!.selector, tag: c.anchor!.tag, text: c.anchor!.text, point: c.anchor!.point }))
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
    if (c.pinNumber === null || !c.anchor) return undefined
    if (!pins) return { number: c.pinNumber, gone: false }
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
    return { number: c.pinNumber, gone, onShow: gone || hidden ? undefined : onShow }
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
      <div className="flex flex-wrap items-baseline gap-2">
        {/* The same "title | count" as every heading with a count (ui/TitleCount). */}
        <h2 id={`${id}-heading`} aria-label={titleCountName('Comments', drop.social.comments)} className="text-sm font-semibold">
          <TitleCount title="Comments" count={drop.social.comments} />
        </h2>
      </div>
      {aboveList}
      {/* The box leads the section: new threads land right under it, newest first. */}
      <form onSubmit={submit} className="space-y-2">
        {/* The field's name, but not a <label>: a click on a label focuses its field, which would open
            the box. The box opens only from a click (or Tab) into the field itself. */}
        <p id={`${id}-body-label`} className="text-sm font-medium">
          Add a comment
        </p>
        {/* One box: the text, then under a subtle rule its tools on the left (Change request, Pin to
            page) and Post on the right. Empty and unfocused it is one line with the tools folded away;
            it opens, animated, on focus, and stays open while it holds anything to post. */}
        <div
          ref={frame}
          onFocus={() => setFocused(true)}
          onBlur={(e) => {
            if (!e.currentTarget.contains(e.relatedTarget as Node | null)) setFocused(false)
          }}
          className="relative max-w-xl rounded-sm border border-input bg-card hover:border-input-hover has-[textarea:focus]:border-ring!"
        >
          <textarea
            id={`${id}-body`}
            aria-labelledby={`${id}-body-label`}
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
              'block w-full resize-none rounded-sm bg-transparent py-2 pr-10 pl-3 text-sm leading-5 outline-none',
              'transition-[height] duration-200 ease-[cubic-bezier(.2,.8,.2,1)] motion-reduce:transition-none',
              expanded ? 'h-[76px]' : 'h-9',
            )}
          />
          {/* The tools fold away with a grid row from 0fr to 1fr, so the open box grows rather than jumps;
              folded, they are inert, out of the tab order. */}
          <div className={cn('grid transition-[grid-template-rows] duration-200 ease-[cubic-bezier(.2,.8,.2,1)] motion-reduce:transition-none', expanded ? 'grid-rows-[1fr]' : 'grid-rows-[0fr]')}>
            <div className="min-h-0 overflow-hidden" inert={!expanded}>
              <div className="flex items-center gap-0.5 border-t border-border/70 py-1 pr-10 pl-1.5">
                <ChangeRequestToggle pressed={changeRequest} onToggle={() => setChangeRequest(!changeRequest)} />
                {boxPin?.attachment ? (
                  <span className="inline-flex h-7 min-w-0 items-center gap-1.5 rounded-full bg-success-soft pr-1 pl-1.5 text-xs font-semibold text-success">
                    {/* A spot already picked: the teardrop filled, with a dot. */}
                    <PinGlyph filled mark="dot" className="size-4 shrink-0 text-brand" />
                    <span className="sr-only">Pinned to</span> <span className="truncate">{boxPin.attachment.label}</span>
                    <button
                      type="button"
                      aria-label="Remove the spot"
                      onClick={() => {
                        boxPin.onClear()
                        box.current?.focus()
                      }}
                      className="grid size-5 shrink-0 place-items-center rounded-full hover:bg-success-line focus-ring"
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
                          'grid size-7 shrink-0 place-items-center rounded-sm focus-ring',
                          boxPin.unavailable !== null
                            ? 'cursor-not-allowed text-muted-foreground opacity-50'
                            : boxPin.state === 'picking'
                              ? 'text-brand'
                              : 'text-muted-foreground hover:bg-accent-soft hover:text-brand',
                        )}
                      >
                        <PinGlyph filled={boxPin.state === 'picking'} />
                      </button>
                    </Tooltip>
                  )
                )}
              </div>
            </div>
          </div>
          {/* Post stays in sight in both states, at the box's bottom right: inactive while there is
              nothing to post, on the one line when folded and at the end of the tools row when open. */}
          <div className="absolute right-1.5 bottom-1">
            <Tooltip label="Post">
              <Button type="submit" size="icon-sm" aria-label="Post" disabled={add.isPending || text === '' || tooLong}>
                <ArrowUp aria-hidden="true" />
              </Button>
            </Tooltip>
          </div>
          {mentions.list}
        </div>
        {tooLong && <p role="alert" className="text-sm text-danger">Too long, at most {max} bytes</p>}
        {add.isError && <p role="alert" className="text-sm text-danger">{detailOf(add.error)}</p>}
      </form>
      {gone && <p role="status" className="text-sm text-muted-foreground">That comment is no longer here.</p>}
      {comments.isPending && <p role="status" className="text-sm text-muted-foreground">Loading comments</p>}
      {comments.isError && <p role="alert" className="text-sm text-danger">The comments could not be loaded. {detailOf(comments.error)}</p>}
      {comments.isSuccess && items.length === 0 && <p className="text-sm text-muted-foreground">Nobody has commented yet.</p>}
      <ul className="space-y-2">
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
        <Button variant="outline" onClick={() => void comments.fetchNextPage()} disabled={comments.isFetchingNextPage}>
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
    <form onSubmit={submit} data-escape-stays className="mt-2 space-y-2 border-l-2 border-border pl-3">
      <label htmlFor={`${id}-reply`} className="sr-only">
        Reply to {who}
      </label>
      {/* The same box as the comment's: the text, then under a subtle rule Post reply on the right; no
          Cancel, since a click away or Esc puts it away. A reply is neither a change request nor pinned, so it has no tools on the left. While
          it is written in, its own border turns teal, as the comment box's does. */}
      <div ref={frame} className="relative max-w-xl rounded-sm border border-input bg-card hover:border-input-hover has-[textarea:focus]:border-ring!">
        {/* One line to start, growing with what is typed up to eight lines, then scrolling. */}
        <textarea
          id={`${id}-reply`}
          ref={box}
          value={body}
          onChange={(e) => setBody(e.target.value)}
          {...mentions.textareaProps}
          onKeyDown={onKey}
          rows={1}
          className="block h-9 max-h-[180px] w-full resize-none rounded-sm bg-transparent px-3 py-2 text-sm leading-5 outline-none"
        />
        <div className="flex items-center justify-end gap-0.5 border-t border-border/70 px-1.5 py-1">
          <Tooltip label="Post reply">
            <Button type="submit" size="icon-sm" aria-label="Post reply" disabled={add.isPending || text === '' || tooLong}>
              <ArrowUp aria-hidden="true" />
            </Button>
          </Tooltip>
        </div>
        {mentions.list}
      </div>
      {tooLong && <p role="alert" className="text-sm text-danger">Too long, at most {max} bytes</p>}
      {add.isError && <p role="alert" className="text-sm text-danger">{detailOf(add.error)}</p>}
    </form>
  )
}
