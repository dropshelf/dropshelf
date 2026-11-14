import { AtSign, Ban, Bell, CircleCheck, CircleX, Database, MessageSquare, RotateCcw } from 'lucide-react'
import { useState } from 'react'
import { useNavigate } from 'react-router'
import { detailOf } from '../../api/client'
import { useMarkNotificationsRead, useMe, useNotifications, useUnreadCount } from '../../api/queries'
import type { Notification } from '../../api/types'
import { agoShort } from '../../lib/expiry'
import { notificationUI } from '../../lib/extend'
import { cn } from '../ui/cn'
import * as Menu from '../ui/Menu'
import Tooltip from '../ui/Tooltip'

/**
 * sentence is what happened, in the design's words (design 2026-10-24 section 3.5). A grouped line
 * says how many events it stands for, whatever its kind, so five comments resolved in one agent run
 * do not read as one.
 */
function sentence(n: Notification): { who: string; rest: string; drop: string; after?: string } {
  const ui = notificationUI(n.kind)
  if (ui) return ui.sentence(n)
  const who = n.actor.name || n.actor.email
  const drop = n.drop.name ?? n.drop.slug
  const many = n.count > 1
  const query = n.query?.name ?? 'a query'
  switch (n.kind) {
    // The query lines (design connectors.md, Notifications) lead with the query, not the person.
    case 'query_decided':
      return { who, rest: `${n.excerpt.startsWith('denied') ? 'denied' : 'approved'} ${query} on`, drop }
    case 'query_blocked':
      return { who: '', rest: 'A query on', drop, after: "was blocked: its source's access changed" }
    case 'comment':
      return { who, rest: many ? `left ${n.count} comments on` : 'commented on', drop }
    case 'reply':
      // "your comment" only when it is: the owner of a drop hears of replies in colleagues' threads too.
      if (n.threadIsMine) return { who, rest: many ? `left ${n.count} replies to your comment on` : 'replied to your comment on', drop }
      return { who, rest: many ? `left ${n.count} replies on` : 'replied to a comment on', drop }
    case 'resolved':
      return { who, rest: many ? `resolved ${n.count} of your comments on` : 'resolved your comment on', drop }
    case 'mention':
      return { who, rest: many ? `mentioned you ${n.count} times on` : 'mentioned you on', drop }
    default:
      return { who, rest: many ? `reopened ${n.count} of your comments on` : 'reopened your comment on', drop }
  }
}

const icons: Record<string, typeof Database> = { comment: MessageSquare, reply: MessageSquare, resolved: CircleCheck, reopened: RotateCcw, mention: AtSign, query_decided: Database, query_blocked: Ban }

/**
 * whereTo is where a line opens: a comment's thread in the viewer; a decided or blocked query in the
 * drop's Data section; a registered kind where it says.
 */
function whereTo(n: Notification): string {
  const ui = notificationUI(n.kind)
  if (ui) return ui.href(n)
  const slug = encodeURIComponent(n.drop.slug)
  if (n.kind === 'query_decided' || n.kind === 'query_blocked') return `/drops/${slug}#query-${encodeURIComponent(n.query?.name ?? '')}`
  return `/drops/${slug}#comment-${n.commentId}`
}

/** secondLine is a line's quote or detail: a comment's start, a deny reason, or which query on which source. */
function secondLine(n: Notification): { text: string; mono?: boolean; quoted?: boolean } | null {
  const ui = notificationUI(n.kind)
  if (ui) return ui.secondLine(n)
  if (n.kind === 'query_blocked') return n.query ? { text: `${n.query.name} · source ${n.query.source}`, mono: true } : null
  if (n.kind === 'query_decided') {
    const reason = n.excerpt.startsWith('denied: ') ? n.excerpt.slice('denied: '.length) : ''
    return reason ? { text: reason, quoted: true } : null
  }
  return n.excerpt ? { text: n.excerpt, quoted: true } : null
}

/**
 * NotificationBell is the header's bell, just left of the Connect button: a red dot while anything
 * is unread, and a short list when opened. A click on a line marks it read and opens the drop's
 * viewer at that comment; Mark all as read, at the foot of the list, clears the dot. The newest line is
 * the menu's first item, so opening the bell with the keyboard lands on it. Unread lines say so in
 * words as well as by their tint. The count comes from its own small query, so the rest of the shell
 * is not refetched on its timer.
 *
 * It sits in the header, just left of the Connect button.
 */
export default function NotificationBell() {
  const [open, setOpen] = useState(false)
  const unread = useUnreadCount().data ?? 0
  const list = useNotifications(open)
  const mark = useMarkNotificationsRead()
  const navigate = useNavigate()
  const me = useMe()
  const items = list.data?.items ?? []
  const label = unread > 0 ? `Notifications, ${unread} unread` : 'Notifications'

  const trigger = (
    <Menu.Trigger
      aria-label={label}
      className="relative grid size-9 shrink-0 place-items-center rounded-md border bg-card text-foreground hover:bg-muted focus-ring aria-expanded:bg-muted"
    >
      <Bell aria-hidden="true" className="size-4" />
      {unread > 0 && <span data-testid="unread-dot" aria-hidden="true" className="absolute top-1 right-1.5 size-2 rounded-full bg-danger ring-2 ring-card" />}
    </Menu.Trigger>
  )

  return (
    <Menu.Root open={open} onOpenChange={setOpen}>
      {/* The tooltip is the count alone; the button's name still says what it is. */}
      <Tooltip label={unread > 0 ? `${unread} unread` : 'No unread notifications'} side="bottom">
        {trigger}
      </Tooltip>
      {/* No inset: the rows, their tint and the rules run to the panel's edges, and everything starts
          16px in (design components/sidebar.md, Notifications). */}
      <Menu.Content align="end" side="bottom" className="w-[360px] max-w-[calc(100vw-16px)] overflow-hidden p-0!">
        <Menu.Label className="border-b px-4! py-3! text-sm! text-foreground!">Notifications</Menu.Label>
        <div className="max-h-[420px] overflow-y-auto">
          {list.isPending && <p role="status" className="px-4 py-3 text-sm text-muted-foreground">Loading</p>}
          {list.isError && <p role="alert" className="px-4 py-3 text-sm text-danger">Notifications could not be loaded. {detailOf(list.error)}</p>}
          {list.isSuccess && items.length === 0 && <p className="px-4 py-3 text-sm text-muted-foreground">{me.data?.admin ? 'Nothing new. Comments on your drops, replies to yours and queries waiting for approval show up here.' : 'Nothing new. Comments on your drops and replies to yours show up here.'}</p>}
          {items.map((n) => {
            const s = sentence(n)
            const Icon = notificationUI(n.kind)?.icon ?? (n.kind === 'query_decided' ? (n.excerpt.startsWith('denied') ? CircleX : CircleCheck) : (icons[n.kind] ?? Bell))
            const second = secondLine(n)
            return (
              <Menu.Item
                key={n.id}
                onSelect={() => {
                  if (!n.read) mark.mutate({ ids: [n.id] })
                  void navigate(whereTo(n))
                }}
                // Rows 12px by 16px, flush, no radius; the rule between two rows starts at the text
                // (16px in, a 30px icon and a 12px gap), so the icons stand in a clean column.
                className={cn(
                  'relative items-start gap-3 rounded-none! px-4 py-3 not-first:before:absolute not-first:before:top-0 not-first:before:right-0 not-first:before:left-[58px] not-first:before:h-px not-first:before:bg-border',
                  !n.read && 'bg-accent-soft',
                )}
              >
                <span aria-hidden="true" className={cn('grid size-7.5 shrink-0 place-items-center rounded-full', n.read ? 'bg-muted text-muted-foreground' : 'bg-card text-brand')}>
                  <Icon className="size-[15px]" />
                </span>
                <span className="min-w-0 flex-1">
                  {/* The time sits on the right of the first line, so each row is the sentence and at most one more line. */}
                  <span className="flex items-start gap-3">
                    <span className="min-w-0 flex-1 text-[14px] leading-[20px] break-words">
                      {!n.read && <><span className="sr-only">Unread,</span>{' '}</>}
                      {s.who && <><b className="font-semibold">{s.who}</b>{' '}</>}
                      {s.rest} <b className="font-semibold">{s.drop}</b>
                      {s.after && ` ${s.after}`}
                    </span>
                    <time dateTime={n.createdAt} title={new Date(n.createdAt).toLocaleString('en-GB')} className="shrink-0 text-[12px] leading-[20px] whitespace-nowrap text-muted-foreground tabular-nums">
                      {agoShort(new Date(n.createdAt))}
                    </time>
                  </span>
                  {second && <span className={cn('mt-1 block truncate text-[12px] leading-4 text-muted-foreground', second.mono && 'font-mono')}>{second.quoted ? `“${second.text}”` : second.text}</span>}
                </span>
              </Menu.Item>
            )
          })}
        </div>
        {items.some((n) => !n.read) && (
          <>
            <Menu.Separator className="my-0!" />
            <Menu.Item onSelect={(e) => { e.preventDefault(); mark.mutate({ all: true }) }} className="justify-center rounded-none! py-3 text-xs font-semibold text-brand">
              Mark all as read
            </Menu.Item>
          </>
        )}
      </Menu.Content>
    </Menu.Root>
  )
}
