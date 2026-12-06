import * as DM from '@radix-ui/react-dropdown-menu'
import { AtSign, Ban, Bell, CheckCheck, CircleCheck, CircleX, Database, MessageCircle, MessageSquareDiff, RotateCcw, UserCheck, UserPlus } from 'lucide-react'
import { createElement, useState, type ReactNode } from 'react'
import { useNavigate } from 'react-router'
import { detailOf } from '../../api/client'
import { useMarkNotificationsRead, useMe, useNotifications, useUnreadChangeRequests, useUnreadCount } from '../../api/queries'
import type { Notification } from '../../api/types'
import { agoShort } from '../../lib/expiry'
import { notificationUI } from '../../lib/extend'
import Avatar from '../ui/Avatar'
import { cn } from '../ui/cn'
import * as Menu from '../ui/Menu'
import { segCount, segItem, segTrack } from '../ui/Segmented'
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
    // The design's words for a change request (dashboard prototype, Notifications).
    case 'change_request':
      return { who, rest: many ? `asked for ${n.count} changes on` : 'asked for a change on', drop }
    case 'reply':
      // "your comment" only when it is: the owner of a drop hears of replies in colleagues' threads too.
      if (n.threadIsMine) return { who, rest: many ? `left ${n.count} replies to your comment on` : 'replied to your comment on', drop }
      return { who, rest: many ? `left ${n.count} replies on` : 'replied to a comment on', drop }
    case 'resolved':
      return { who, rest: many ? `resolved ${n.count} of your comments on` : 'resolved your comment on', drop }
    case 'mention':
      return { who, rest: many ? `mentioned you ${n.count} times on` : 'mentioned you on', drop }
    // The ask for access and its answer (design 2026-12-06): never grouped, so no count.
    case 'access_request':
      return { who, rest: 'asked for access to', drop }
    case 'access_added':
      return { who, rest: 'shared', drop, after: 'with you' }
    default:
      return { who, rest: many ? `reopened ${n.count} of your comments on` : 'reopened your comment on', drop }
  }
}

const icons: Record<string, typeof Database> = { comment: MessageCircle, change_request: MessageSquareDiff, reply: MessageCircle, resolved: CircleCheck, reopened: RotateCcw, mention: AtSign, query_decided: Database, query_blocked: Ban, access_request: UserPlus, access_added: UserCheck }

/**
 * whereTo is where a line opens: a comment's thread in the viewer; a decided or blocked query in the
 * drop's Data section; an ask for access at the drop's people door; being added at the drop itself;
 * a registered kind where it says.
 */
function whereTo(n: Notification): string {
  const ui = notificationUI(n.kind)
  if (ui) return ui.href(n)
  const slug = encodeURIComponent(n.drop.slug)
  if (n.kind === 'access_request') return `/drops/${slug}#access`
  if (n.kind === 'access_added') return `/drops/${slug}`
  if (n.kind.startsWith('query_')) return `/drops/${slug}#query-${encodeURIComponent(n.query?.name ?? '')}`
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

/**
 * toneOf is the colour of a line's kind badge (design-system.html, Status colours): green for done
 * and for access given, amber for a change request, an ask for access and something reopened or
 * blocked, red for a denied query, grey for the rest.
 */
function toneOf(n: Notification) {
  if (n.kind === 'resolved' || n.kind === 'access_added' || (n.kind === 'query_decided' && !n.excerpt.startsWith('denied'))) return 'text-success'
  if (n.kind === 'query_decided') return 'text-danger'
  if (n.kind === 'change_request' || n.kind === 'reopened' || n.kind === 'query_blocked' || n.kind === 'access_request') return 'text-warning'
  return 'text-text-muted'
}

/**
 * Line is one notification, people first (design-system.html, Notifications): the person's picture
 * with a small badge for the kind on its lower right corner, which stays on the picture however tall
 * the line grows, or a tile for a line with no person (a blocked query); the sentence in muted grey
 * with the person and the drop in full; the quote under it behind a thin bar; the time at the right in
 * mono; and a dot at the bottom right while it is unread: amber on a change request, which needs
 * the reader, teal on everything else (the same two colours as the dot on a drop's comment count).
 */
function Line({ n, onOpen }: { n: Notification; onOpen: () => void }) {
  const s = sentence(n)
  const icon = iconOf(n)
  const second = secondLine(n)
  return (
    <Menu.Item onSelect={onOpen} className="relative grid! h-auto! grid-cols-[32px_minmax(0,1fr)_auto] items-start! gap-2.5 rounded-md! p-2.5!">
      {s.who ? (
        <span aria-hidden="true" className="relative grid size-8 self-start">
          <Avatar name={n.actor.name} email={n.actor.email} userId={n.actor.id} size={32} />
          <span className={cn('absolute -right-1 -bottom-1 grid size-[18px] place-items-center rounded-full bg-raised shadow-[0_0_0_1px_var(--line)] [&_svg]:size-[11px]! [&_svg]:text-inherit!', toneOf(n))}>
            {createElement(icon, { strokeWidth: 2.4 })}
          </span>
        </span>
      ) : (
        <span aria-hidden="true" className="grid size-8 place-items-center self-start rounded-full bg-warning-soft text-warning [&_svg]:size-[15px]! [&_svg]:text-warning!">
          {createElement(icon)}
        </span>
      )}
      <span className="min-w-0">
        <span className="block text-label break-words text-text-muted">
          {!n.read && <><span className="sr-only">Unread,</span>{' '}</>}
          {s.who && <><b className="font-medium text-text">{s.who}</b>{' '}</>}
          {s.rest} <b className="font-medium text-text">{s.drop}</b>
          {s.after && ` ${s.after}`}
        </span>
        {second && (
          <span className={cn('mt-[3px] line-clamp-2 pl-2 text-label break-words text-text shadow-[inset_2px_0_0_var(--line-strong)]', second.mono && 'font-mono text-xs leading-5 text-text-muted')}>
            {second.text}
          </span>
        )}
      </span>
      <time dateTime={n.createdAt} title={new Date(n.createdAt).toLocaleString('en-GB')} className="font-mono text-micro leading-5 font-medium whitespace-nowrap text-faint">
        <span className="sr-only">, </span>
        {agoShort(new Date(n.createdAt))}
      </time>
      {!n.read && <span aria-hidden="true" data-testid="unread-line" data-tone={n.kind === 'change_request' ? 'request' : 'unread'} className={cn('absolute right-3 bottom-3.5 size-[7px] rounded-full', n.kind === 'change_request' ? 'bg-warning' : 'bg-accent')} />}
    </Menu.Item>
  )
}

/** Empty is the panel with nothing to list: a bell tile and the sentence (design-system.html, Empty states). */
function Empty({ title, text }: { title?: string; text?: string }) {
  return (
    <div className="grid place-items-center gap-1.5 px-6 py-8 text-center">
      <span aria-hidden="true" className="mb-2 grid size-10 place-items-center rounded-card bg-sunken text-text-muted shadow-[inset_0_0_0_1px_var(--line)]">
        <Bell className="size-[18px]" />
      </span>
      {title && <p className="text-label font-semibold">{title}</p>}
      {text && <p className="max-w-72 text-label text-text-muted">{text}</p>}
    </div>
  )
}

const group = (label: string, first: boolean, lines: ReactNode) => (
  <DM.Group aria-label={label}>
    <DM.Label className={cn('px-2.5 pb-1.5 text-xs font-medium text-faint', first ? 'pt-1' : 'pt-2.5')}>{label}</DM.Label>
    {lines}
  </DM.Group>
)

/**
 * NotificationBell is the header's bell, first on the right and just before Connect agent: a dot
 * while anything is unread, amber while a change request is among the unread and teal otherwise, and a panel when opened (design-system.html, Notifications). The panel's
 * head holds the title, a segmented filter, Unread or All, and Mark all as read as an icon. Lines lead with the person who acted. All splits
 * the list into New and Earlier. A click on a line marks it read and opens the drop's viewer at that
 * comment. The panel opens on Unread while anything is unread, else on All. The count comes from its
 * own small query, so the rest of the shell is not refetched on its timer.
 */
export default function NotificationBell() {
  const [open, setOpen] = useState(false)
  const [filter, setFilter] = useState<Filter>('unread')
  const unread = useUnreadCount().data ?? 0
  const requests = useUnreadChangeRequests().data ?? 0
  const list = useNotifications(open)
  const mark = useMarkNotificationsRead()
  const navigate = useNavigate()
  const me = useMe()
  const items = list.data?.items ?? []
  const fresh = items.filter((n) => !n.read)
  const label = unread > 0 ? `Notifications, ${unread} unread${requests > 0 ? `, ${requests === 1 ? '1 change request' : `${requests} change requests`}` : ''}` : 'Notifications'
  const shown = filter === 'unread' ? fresh : items

  const trigger = (
    <Menu.Trigger
      aria-label={label}
      className="relative grid size-8 shrink-0 place-items-center rounded-md text-text-muted transition-colors duration-[120ms] hover:bg-hover hover:text-text focus-ring aria-expanded:bg-hover aria-expanded:text-text"
    >
      <Bell aria-hidden="true" className="size-4" />
      {unread > 0 && (
        <span data-testid="unread-dot" data-tone={requests > 0 ? 'request' : 'unread'} aria-hidden="true" className={cn('absolute top-[7px] right-2 size-[7px] rounded-full ring-2 ring-surface', requests > 0 ? 'bg-warning' : 'bg-accent')} />
      )}
    </Menu.Trigger>
  )

  const opened = (n: Notification) => () => {
    if (!n.read) mark.mutate({ ids: [n.id] })
    // The person who asked is handed to the people field in the navigation's state, so their address
    // never lands in the address bar or the history's URLs.
    void navigate(whereTo(n), n.kind === 'access_request' ? { state: { addPerson: n.actor } } : undefined)
  }

  let body
  if (list.isPending) body = <p role="status" className="px-4 py-3 text-label text-text-muted">Loading</p>
  else if (list.isError) body = <p role="alert" className="px-4 py-3 text-label text-danger">Notifications could not be loaded. {detailOf(list.error)}</p>
  else if (items.length === 0)
    body = <Empty text={me.data?.admin ? 'Nothing new. Comments on your drops, replies to yours and queries waiting for approval show up here.' : 'Nothing new. Comments on your drops and replies to yours show up here.'} />
  else if (shown.length === 0) body = <Empty title="Nothing unread" />
  else if (filter === 'unread') body = <div className="px-1.5 pb-1.5">{shown.map((n) => <Line key={n.id} n={n} onOpen={opened(n)} />)}</div>
  else {
    const earlier = items.filter((n) => n.read)
    body = (
      <div className="px-1.5 pb-1.5">
        {fresh.length > 0 && group('New', true, fresh.map((n) => <Line key={n.id} n={n} onOpen={opened(n)} />))}
        {earlier.length > 0 &&
          (fresh.length > 0 ? (
            group('Earlier', false, earlier.map((n) => <Line key={n.id} n={n} onOpen={opened(n)} />))
          ) : (
            <DM.Group aria-label="Earlier">{earlier.map((n) => <Line key={n.id} n={n} onOpen={opened(n)} />)}</DM.Group>
          ))}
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
      <Menu.Content align="end" side="bottom" sideOffset={6} className="w-[380px] max-w-[calc(100vw-16px)] overflow-hidden p-0!">
        <div className="flex items-center gap-2 pt-3 pr-3 pb-2.5 pl-4">
          <DM.Label className="flex-1 text-base font-semibold text-text">Notifications</DM.Label>
          <DM.RadioGroup aria-label="Show" value={filter} onValueChange={(v) => setFilter(v as Filter)} className={cn(segTrack, 'h-7')}>
            <DM.RadioItem value="unread" onSelect={(e) => e.preventDefault()} className={cn(segItem, 'cursor-pointer outline-none select-none')}>
              Unread
              {fresh.length > 0 && (
                <>
                  {' '}
                  <span className={segCount}>{fresh.length}</span>
                </>
              )}
            </DM.RadioItem>
            <DM.RadioItem value="all" onSelect={(e) => e.preventDefault()} className={cn(segItem, 'cursor-pointer outline-none select-none')}>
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
              className="grid size-7 cursor-pointer place-items-center rounded-md text-text-muted outline-none focus-visible:ring-2 focus-visible:ring-focus data-[disabled]:pointer-events-none data-[disabled]:text-faint data-[highlighted]:bg-hover data-[highlighted]:text-text"
            >
              <CheckCheck aria-hidden="true" className="size-4" />
            </DM.Item>
          </Tooltip>
        </div>
        <div className="max-h-[420px] overflow-y-auto">{body}</div>
      </Menu.Content>
    </Menu.Root>
  )
}
