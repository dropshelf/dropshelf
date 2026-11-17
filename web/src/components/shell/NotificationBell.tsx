import * as DM from '@radix-ui/react-dropdown-menu'
import { AtSign, Ban, Bell, CheckCheck, CircleCheck, CircleX, Database, MessageSquare, RotateCcw } from 'lucide-react'
import { createElement, useState } from 'react'
import { useNavigate } from 'react-router'
import { detailOf } from '../../api/client'
import { useMarkNotificationsRead, useMe, useNotifications, useUnreadCount } from '../../api/queries'
import type { Notification } from '../../api/types'
import { agoShort } from '../../lib/expiry'
import { notificationUI } from '../../lib/extend'
import Avatar from '../ui/Avatar'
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

type Filter = 'unread' | 'all'

/** iconOf is a line's kind as a glyph: the badge on the person's picture, or the tile of a line with no person. */
function iconOf(n: Notification) {
  return notificationUI(n.kind)?.icon ?? (n.kind === 'query_decided' ? (n.excerpt.startsWith('denied') ? CircleX : CircleCheck) : (icons[n.kind] ?? Bell))
}

const seg =
  'inline-flex h-[26px] cursor-pointer items-center gap-1 rounded-inner px-2.5 text-xs font-semibold text-muted-foreground outline-none select-none data-[highlighted]:text-foreground data-[state=checked]:bg-popover data-[state=checked]:text-foreground data-[state=checked]:shadow-sm focus-visible:ring-2 focus-visible:ring-ring dark:data-[state=checked]:bg-pressed'

/**
 * Line is one notification, people first (design components/sidebar.md, Notifications, 1.34.0): the
 * person's picture with a small badge for the kind on its corner, or a tile for a line with no person
 * (a blocked query); the sentence with the time after it; the quote under it; a dot at the right while
 * it is unread. A read line's words fall back to the muted grey, with the person still in full.
 */
function Line({ n, onOpen }: { n: Notification; onOpen: () => void }) {
  const s = sentence(n)
  const icon = iconOf(n)
  const second = secondLine(n)
  return (
    <Menu.Item onSelect={onOpen} className="items-start gap-3 rounded-md px-2.5 py-2.5 data-[highlighted]:bg-muted dark:data-[highlighted]:bg-pressed">
      {s.who ? (
        <span aria-hidden="true" className="relative mt-0.5 shrink-0">
          <Avatar name={n.actor.name} email={n.actor.email} userId={n.actor.id} size={32} />
          <span className="absolute -right-1 -bottom-1 grid size-[18px] place-items-center rounded-full bg-popover">
            <span className={cn('grid size-4 place-items-center rounded-full', n.read ? 'bg-muted text-muted-foreground dark:bg-pressed' : 'bg-accent-soft text-brand')}>
              {createElement(icon, { className: 'size-2.5', strokeWidth: 2.4 })}
            </span>
          </span>
        </span>
      ) : (
        <span aria-hidden="true" className="mt-0.5 grid size-8 shrink-0 place-items-center rounded-full bg-warning-soft text-warning">
          {createElement(icon, { className: 'size-4' })}
        </span>
      )}
      <span className="min-w-0 flex-1">
        <span className={cn('block text-[14px] leading-[20px] break-words', n.read && 'text-muted-foreground')}>
          {!n.read && <><span className="sr-only">Unread,</span>{' '}</>}
          {s.who && <><b className={cn('text-foreground', n.read ? 'font-medium' : 'font-semibold')}>{s.who}</b>{' '}</>}
          {s.rest} <b className={cn('text-foreground', n.read ? 'font-medium' : 'font-semibold')}>{s.drop}</b>
          {s.after && ` ${s.after}`}{' '}
          <time dateTime={n.createdAt} title={new Date(n.createdAt).toLocaleString('en-GB')} className="text-[12px] whitespace-nowrap text-muted-foreground tabular-nums">
            · {agoShort(new Date(n.createdAt))}
          </time>
        </span>
        {second && <span className={cn('mt-1 block truncate text-[12px] leading-4 text-muted-foreground', second.mono && 'font-mono')}>{second.quoted ? `“${second.text}”` : second.text}</span>}
      </span>
      <span aria-hidden="true" className={cn('mt-2 size-2 shrink-0 rounded-full bg-brand', n.read && 'invisible')} />
    </Menu.Item>
  )
}

/**
 * NotificationBell is the header's bell, just left of the Connect button: a red dot while anything
 * is unread, and a panel when opened (design components/sidebar.md, Notifications; chosen as C with
 * D's header in explorations/notifications-explorations.html). The header holds the title, a filter,
 * Unread or All, and Mark all as read as an icon. Lines lead with the person who acted. All splits
 * the list into New and Earlier. A click on a line marks it read and opens the drop's viewer at that
 * comment. The panel opens on Unread while anything is unread, else on All. The count comes from its
 * own small query, so the rest of the shell is not refetched on its timer.
 */
export default function NotificationBell() {
  const [open, setOpen] = useState(false)
  const [filter, setFilter] = useState<Filter>('unread')
  const unread = useUnreadCount().data ?? 0
  const list = useNotifications(open)
  const mark = useMarkNotificationsRead()
  const navigate = useNavigate()
  const me = useMe()
  const items = list.data?.items ?? []
  const fresh = items.filter((n) => !n.read)
  const label = unread > 0 ? `Notifications, ${unread} unread` : 'Notifications'
  const shown = filter === 'unread' ? fresh : items

  const trigger = (
    <Menu.Trigger
      aria-label={label}
      className="relative grid size-9 shrink-0 place-items-center rounded-md border bg-card text-foreground hover:bg-muted focus-ring aria-expanded:bg-muted"
    >
      <Bell aria-hidden="true" className="size-4" />
      {unread > 0 && <span data-testid="unread-dot" aria-hidden="true" className="absolute top-1 right-1.5 size-2 rounded-full bg-danger ring-2 ring-card" />}
    </Menu.Trigger>
  )

  const opened = (n: Notification) => () => {
    if (!n.read) mark.mutate({ ids: [n.id] })
    void navigate(whereTo(n))
  }

  let body
  if (list.isPending) body = <p role="status" className="px-4 py-3 text-sm text-muted-foreground">Loading</p>
  else if (list.isError) body = <p role="alert" className="px-4 py-3 text-sm text-danger">Notifications could not be loaded. {detailOf(list.error)}</p>
  else if (items.length === 0)
    body = <p className="px-4 py-6 text-center text-sm text-muted-foreground">{me.data?.admin ? 'Nothing new. Comments on your drops, replies to yours and queries waiting for approval show up here.' : 'Nothing new. Comments on your drops and replies to yours show up here.'}</p>
  else if (shown.length === 0)
    body = (
      <div className="px-4 py-6 text-center text-sm">
        <span aria-hidden="true" className="mx-auto mb-2 grid size-10 place-items-center rounded-full bg-accent-soft text-brand">
          <CircleCheck className="size-5" />
        </span>
        <p className="font-semibold">You’re all caught up</p>
        <p className="text-muted-foreground">Nothing unread.</p>
      </div>
    )
  else if (filter === 'unread') body = <div className="p-1.5">{shown.map((n) => <Line key={n.id} n={n} onOpen={opened(n)} />)}</div>
  else {
    const earlier = items.filter((n) => n.read)
    body = (
      <div className="p-1.5">
        {fresh.length > 0 && (
          <DM.Group aria-label="New">
            <DM.Label className="px-2.5 pt-1.5 pb-1 text-xs font-semibold text-muted-foreground">New</DM.Label>
            {fresh.map((n) => <Line key={n.id} n={n} onOpen={opened(n)} />)}
          </DM.Group>
        )}
        {earlier.length > 0 && (
          <DM.Group aria-label="Earlier">
            {fresh.length > 0 && <DM.Label className="px-2.5 pt-3 pb-1 text-xs font-semibold text-muted-foreground">Earlier</DM.Label>}
            {earlier.map((n) => <Line key={n.id} n={n} onOpen={opened(n)} />)}
          </DM.Group>
        )}
      </div>
    )
  }

  return (
    <Menu.Root
      open={open}
      onOpenChange={(o) => {
        // Open on what needs the reader; once open, their choice holds.
        if (o) setFilter(unread > 0 ? 'unread' : 'all')
        setOpen(o)
      }}
    >
      {/* The tooltip is the count alone; the button's name still says what it is. */}
      <Tooltip label={unread > 0 ? `${unread} unread` : 'No unread notifications'} side="bottom">
        {trigger}
      </Tooltip>
      <Menu.Content align="end" side="bottom" className="w-[380px] max-w-[calc(100vw-16px)] overflow-hidden p-0!">
        <div className="flex items-center gap-2 border-b py-2 pr-2 pl-4">
          <DM.Label className="flex-1 text-sm font-semibold text-foreground">Notifications</DM.Label>
          <DM.RadioGroup aria-label="Show" value={filter} onValueChange={(v) => setFilter(v as Filter)} className="flex gap-0.5 rounded-md border bg-muted p-0.5">
            <DM.RadioItem value="unread" onSelect={(e) => e.preventDefault()} className={seg}>
              Unread{fresh.length > 0 && <span className="tabular-nums">{fresh.length}</span>}
            </DM.RadioItem>
            <DM.RadioItem value="all" onSelect={(e) => e.preventDefault()} className={seg}>
              All
            </DM.RadioItem>
          </DM.RadioGroup>
          {/* Mark all as read is an icon, named and tooltipped; it waits while nothing is unread. */}
          <Tooltip label="Mark all as read" side="bottom">
            <DM.Item
              aria-label="Mark all as read"
              disabled={fresh.length === 0}
              onSelect={(e) => {
                e.preventDefault()
                mark.mutate({ all: true })
              }}
              className="grid size-7 cursor-pointer place-items-center rounded-md text-muted-foreground outline-none data-[disabled]:pointer-events-none data-[disabled]:opacity-40 data-[highlighted]:bg-muted data-[highlighted]:text-foreground dark:data-[highlighted]:bg-pressed focus-visible:ring-2 focus-visible:ring-ring"
            >
              <CheckCheck aria-hidden="true" className="size-4" />
            </DM.Item>
          </Tooltip>
        </div>
        <div className="max-h-[460px] overflow-y-auto">{body}</div>
      </Menu.Content>
    </Menu.Root>
  )
}
