import { useCallback, useEffect, useId, useMemo, useRef, useState, type FormEvent, type KeyboardEvent, type ReactNode } from 'react'
import { detailOf } from '../../api/client'
import { useAddComment, useComments, useInstance, useMarkNotificationsRead, useUnreadComments } from '../../api/queries'
import type { Anchor, Comment, Drop, User } from '../../api/types'
import { byteLength } from '../../lib/format'
import { MapPin, X } from 'lucide-react'
import Button from '../ui/Button'
import { cn } from '../ui/cn'
import Tooltip from '../ui/Tooltip'
import ChangeRequestToggle from './ChangeRequestToggle'
import CommentCard from './CommentCard'
import { useMentions } from './useMentions'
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
 * boxPin, given in the viewer on a drop with a website, puts a pin icon in the comment box's bottom
 * right corner (design 2026-10-24 section 16): grey while off, purple (--emph) while picking a spot,
 * and faded, with a tooltip saying why, when the drop cannot take comments on the page. An attached
 * spot takes the icon's place as a green chip naming it, with a × that drops it; the box takes the
 * focus, and the spot is posted with the comment.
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
  const clearBox = () => {
    setBody('')
    setChangeRequest(false)
  }
  // The one open reply box, by the comment it answers.
  const [replyTo, setReplyTo] = useState<string | null>(null)
  const items = useMemo(() => comments.data?.pages.flatMap((p) => p.items) ?? [], [comments.data])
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
        <h2 id={`${id}-heading`} className="text-sm font-semibold">
          Comments · {drop.social.comments}
        </h2>
      </div>
      {aboveList}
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
            replyBox={replyTo === c.id ? <ReplyBox slug={drop.slug} parent={c} who={c.author.name || c.author.email} max={max} onClose={() => setReplyTo(null)} /> : undefined}
          />
        ))}
      </ul>
      {comments.hasNextPage && (
        <Button variant="outline" onClick={() => void comments.fetchNextPage()} disabled={comments.isFetchingNextPage}>
          Load more
        </Button>
      )}
      <form onSubmit={submit} className="space-y-2">
        <label htmlFor={`${id}-body`} className="block text-sm font-medium">Add a comment</label>
        <div className="relative max-w-xl">
          <textarea
            id={`${id}-body`}
            ref={box}
            data-comment-box
            value={body}
            onChange={(e) => setBody(e.target.value)}
            {...mentions.textareaProps}
            onKeyDown={mentions.onKeyDown}
            // While the @ list is up, Esc closes it and leaves the viewer open.
            data-escape-stays={mentions.open || undefined}
            rows={3}
            className={cn('block w-full rounded-sm border border-input bg-card px-3 py-2 text-sm hover:border-input-hover focus-ring', boxPin?.attachment ? 'pb-10' : boxPin ? 'pr-[4.5rem]' : 'pr-10')}
          />
          <div className="absolute right-1.5 bottom-1.5 flex max-w-[calc(100%-0.75rem)] items-center gap-0.5">
            <ChangeRequestToggle pressed={changeRequest} onToggle={() => setChangeRequest(!changeRequest)} />
            {boxPin?.attachment ? (
              <span className="inline-flex h-7 min-w-0 items-center gap-1 rounded-full bg-success-soft pr-1 pl-2 text-xs font-semibold text-success">
                <MapPin aria-hidden="true" className="size-3.5 shrink-0 fill-success-soft" />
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
                        ? 'cursor-not-allowed text-muted-foreground opacity-40'
                        : boxPin.state === 'picking'
                          ? 'bg-emph-soft text-emph'
                          : 'text-muted-foreground hover:bg-emph-soft hover:text-emph',
                    )}
                  >
                    <MapPin aria-hidden="true" className="size-4" />
                  </button>
                </Tooltip>
              )
            )}
          </div>
          {mentions.list}
        </div>
        {tooLong && <p role="alert" className="text-sm text-danger">Too long, at most {max} bytes</p>}
        {add.isError && <p role="alert" className="text-sm text-danger">{detailOf(add.error)}</p>}
        {/* Post ends the box, under its right edge, where writing ends (design system 1.22.0). */}
        <div className="flex max-w-xl justify-end">
          <Button type="submit" disabled={add.isPending || text === '' || tooLong}>Post</Button>
        </div>
      </form>
    </section>
  )
}

/**
 * ReplyBox is the box under a comment's last reply: focused when it opens, Post reply sends the
 * trimmed body with the parent's id, Cancel and Escape close it, and the focus goes back to the
 * Reply button that opened it.
 */
function ReplyBox({ slug, parent, who, max, onClose }: { slug: string; parent: Comment; who: string; max: number | undefined; onClose: () => void }) {
  const id = useId()
  const box = useRef<HTMLTextAreaElement>(null)
  const add = useAddComment(slug)
  const [body, setBody] = useState('')
  const mentions = useMentions(slug, box, body, setBody)
  useEffect(() => {
    box.current?.focus()
  }, [])
  const text = body.trim()
  const tooLong = max !== undefined && byteLength(text) > max

  function close() {
    const li = box.current?.closest('li')
    onClose()
    li?.querySelector<HTMLElement>('button[aria-label^="Reply to"]')?.focus()
  }
  function submit(e: FormEvent) {
    e.preventDefault()
    if (text === '' || tooLong) return
    add.mutate({ body: text, parentId: parent.id, mentions: mentions.ids(text) }, { onSuccess: close })
  }
  function onKey(e: KeyboardEvent<HTMLTextAreaElement>) {
    // The @ list takes its keys first, Esc included: it closes the list and not the reply box.
    if (mentions.onKeyDown(e)) return
    if (e.key === 'Escape') {
      e.stopPropagation()
      close()
    }
  }

  return (
    <form onSubmit={submit} data-escape-stays className="mt-2 space-y-2 border-l-2 border-border pl-3">
      <label htmlFor={`${id}-reply`} className="sr-only">
        Reply to {who}
      </label>
      <div className="relative max-w-xl">
        <textarea id={`${id}-reply`} ref={box} value={body} onChange={(e) => setBody(e.target.value)} {...mentions.textareaProps} onKeyDown={onKey} rows={2} className="block w-full rounded-sm border border-input bg-card px-3 py-2 text-sm hover:border-input-hover focus-ring" />
        {mentions.list}
      </div>
      {tooLong && <p role="alert" className="text-sm text-danger">Too long, at most {max} bytes</p>}
      {add.isError && <p role="alert" className="text-sm text-danger">{detailOf(add.error)}</p>}
      <div className="flex max-w-xl justify-end gap-2">
        <Button variant="ghost" size="sm" onClick={close}>Cancel</Button>
        <Button type="submit" size="sm" disabled={add.isPending || text === '' || tooLong}>Post reply</Button>
      </div>
    </form>
  )
}
