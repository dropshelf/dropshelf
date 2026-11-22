import { Fragment } from 'react'
import { Link } from 'react-router'
import type { Drop, User } from '../../api/types'
import { useDeploy } from '../../hooks/useDeploy'
import { hostOf } from '../../lib/drops'
import { shortAgo, timeLeft } from '../../lib/expiry'
import { firstName } from '../../lib/people'
import { dateFormat } from '../../lib/retention'
import { grantWord } from '../../lib/roles'
import ReactionButtons from '../drop/ReactionButtons'
import type { PageKey } from '../shell/pages'
import Avatar from '../ui/Avatar'
import Checkbox from '../ui/Checkbox'
import { cn } from '../ui/cn'
import DropPicture from '../ui/DropPicture'
import { type Column } from './columns'
import DropMenu from './DropMenu'
import { stateWords, type CardState, type OpenWhere } from './state'
import StateBadge from './StateBadge'
import { TimeBadge } from './TimeBadge'
import { useCommentDot } from './commentDot'
import { VisibilityIcon } from './VisibilityIcon'

// Row actions wait for hover or focus, stay while their menu is open, and always show on touch.
const QUIET = 'opacity-0 transition-opacity duration-[120ms] group-hover/row:opacity-100 group-focus-within/row:opacity-100 has-[[data-state=open]]:opacity-100 [@media(hover:none)]:opacity-100 motion-reduce:transition-none'

/**
 * DropRow is one row of the list, built to v2's table (design-system.html, Lists and tables): the
 * picture as a small thumbnail, the name with the address under it, then the columns the page asks
 * for: Owner, Status, Updated (Expires on Expiring soon) and Activity, and the actions menu on hover.
 * The name is the row's one link and covers it; every other control is a button above it.
 */
export default function DropRow({
  drop,
  me,
  page,
  columns,
  state,
  selected,
  onSelect,
  onOpen,
  dragTarget = 'idle',
  bind,
  onKey,
}: {
  drop: Drop
  me: User
  page: PageKey
  columns: Column[]
  /** onKey is the list's row navigation, on the name link: ↑ ↓ between rows, X to select. */
  onKey?: (e: React.KeyboardEvent<HTMLElement>) => void
  state?: CardState
  selected: boolean
  onSelect: (checked: boolean, shift: boolean) => void
  onOpen: (where: OpenWhere) => void
  dragTarget?: 'idle' | 'possible' | 'over'
  bind?: Record<string, unknown>
}) {
  const deploy = useDeploy()
  const host = hostOf(drop)
  const mine = drop.owner.id === me.id
  const dot = useCommentDot(drop)
  const updated = new Date(drop.updatedAt)
  // A state of the reader's own (their draft, their upload) shows on anyone's drop; Not published is the owner's.
  const words = mine || state ? stateWords(drop, state) : null

  const when = (
    <time dateTime={drop.updatedAt} title={`Updated ${dateFormat.format(updated)}`} className="text-xs text-text-muted tabular-nums">
      {shortAgo(updated)}
    </time>
  )

  // Status: the one thing the drop needs, in words, or nothing. A waiting version opens Versions;
  // time left opens Stays online.
  let status: React.ReactNode = null
  if (words && (state?.kind === 'waiting' || state?.kind === 'uploading')) {
    status = (
      <button type="button" aria-label={words.text} onClick={() => onOpen('versions')} className="relative z-10 rounded-sm focus-ring">
        <StateBadge drop={drop} state={state} />
      </button>
    )
  } else if (words && (state?.kind === 'failed' || state?.kind === 'unconfirmed' || state?.kind === 'unwatched')) {
    status = (
      <button type="button" aria-label={words.text} onClick={deploy.showOutcome} className="relative z-10 rounded-sm focus-ring">
        <StateBadge drop={drop} state={state} />
      </button>
    )
  } else if (words) {
    status = <StateBadge drop={drop} state={state} />
  } else if (mine) {
    status = <TimeBadge drop={drop} onClick={() => onOpen('keep')} className="relative z-10" />
  }

  const owner = (
    // The owner opens their profile, above the row's own link.
    <Link
      to={`/users/${encodeURIComponent(drop.owner.id)}`}
      aria-label={`${mine ? 'You' : firstName(drop.owner)}: profile of ${drop.owner.name || drop.owner.email}`}
      onClick={(e) => e.stopPropagation()}
      className="relative z-10 inline-flex max-w-full items-center gap-2 rounded-sm text-text-muted hover:underline focus-ring"
    >
      <Avatar name={drop.owner.name} email={drop.owner.email} userId={drop.owner.id} src={mine ? (me.avatarUrl ?? me.picture) : undefined} size={20} />
      <span className="truncate font-medium text-text">{mine ? 'You' : firstName(drop.owner)}</span>
      {grantWord(drop, me) && <span className="shrink-0">· {grantWord(drop, me)}</span>}
    </Link>
  )

  const thumb = "relative block h-10 w-16 overflow-hidden rounded-sm bg-sunken after:pointer-events-none after:absolute after:inset-0 after:rounded-[inherit] after:shadow-[inset_0_0_0_1px_var(--line)] after:content-['']"

  const cells: Record<Column, React.ReactNode> = {
    select: (
      <td className="relative w-[84px] py-2 pr-0 pl-2.5">
        <span className={thumb}>
          <DropPicture slug={drop.slug} className="h-10 w-16" />
          <span className={cn('absolute inset-0 z-[1] grid place-items-center bg-surface/80 opacity-0 transition-opacity duration-[120ms] group-hover/row:opacity-100 group-focus-within/row:opacity-100 has-[:focus-visible]:opacity-100 [@media(hover:none)]:opacity-100', selected && 'opacity-100')}>
            {/* One handler, on the click, so a Shift-click is one range and not a toggle as well: a
                Space on the checkbox arrives as a click too, so the keyboard loses nothing. */}
            <Checkbox label={`Select ${drop.slug}`} hideLabel checked={selected} onClick={(e) => onSelect(!selected, e.shiftKey)} className="relative z-10" />
          </span>
        </span>
      </td>
    ),
    picture: (
      <td className="w-[84px] py-2 pr-0 pl-2.5">
        <span className={thumb}>
          <DropPicture slug={drop.slug} className="h-10 w-16" />
        </span>
      </td>
    ),
    // w-full with max-w-0 gives the name whatever the other columns leave, and lets it truncate.
    name: (
      <td className="w-full max-w-0 px-2.5 py-2">
        <span className="grid min-w-0 gap-px">
          <span className="flex min-w-0 items-center gap-1.5">
            <Link
              to={`/drops/${encodeURIComponent(drop.slug)}`}
              state={{ page }}
              aria-label={drop.name ?? host}
              aria-describedby={drop.name ? `${host}-address` : undefined}
              title={drop.name ?? host}
              data-host={host}
              onKeyDown={onKey}
              className={cn('row-link truncate text-label font-medium text-text no-underline outline-none after:absolute after:inset-0 after:content-[""] hover:underline hover:underline-offset-[3px]', !drop.name && 'font-mono')}
            >
              {drop.name ?? drop.slug}
            </Link>
            <VisibilityIcon visibility={drop.visibility} />
          </span>
          {/* The address under the name; on a phone the owner and the time take its place, since
              their columns are gone. The owner is words there; its profile link is the Owner column's. */}
          <span id={`${host}-address`} aria-hidden="true" className="truncate font-mono text-xs text-text-muted @max-[720px]:hidden">
            {host}
          </span>
          <span className="hidden min-w-0 items-center gap-1.5 text-xs text-text-muted @max-[720px]:flex">
            {page !== 'mine' && page !== 'expiring' && <span className="truncate font-medium text-text">{mine ? 'You' : firstName(drop.owner)}</span>}
            {when}
          </span>
        </span>
      </td>
    ),
    owner: <td className="w-[168px] max-w-[168px] px-2.5 py-2 text-label @max-[860px]:hidden">{owner}</td>,
    updated: <td className="w-[88px] px-2.5 py-2 whitespace-nowrap @max-[720px]:hidden">{when}</td>,
    expires: (
      <td className="w-[112px] px-2.5 py-2 text-xs whitespace-nowrap text-text-muted" title={drop.expiresAt ? `Until ${dateFormat.format(new Date(drop.expiresAt))}` : undefined}>
        {drop.expiresAt && drop.retention !== 'forever' ? (timeLeft(drop) ?? '').replace(/ left$/, '').replace(/^(\d+ \w+)$/, 'in $1') : 'Forever'}
      </td>
    ),
    status: <td className="w-[148px] px-2.5 py-2 whitespace-nowrap @max-[720px]:w-auto">{status}</td>,
    likes: (
      <td className="w-[132px] px-1.5 py-2 whitespace-nowrap">
        <span className="flex items-center gap-0.5">
          <ReactionButtons drop={drop} variant="card" onComments={() => onOpen('comments')} dot={dot} hideZero />
        </span>
      </td>
    ),
    actions: (
      <td className="w-12 px-2.5 py-2 text-right @max-[720px]:hidden">
        <span className={cn('relative z-10 inline-flex', QUIET)}>
          <DropMenu drop={drop} me={me} onOpen={onOpen} className="size-7" />
        </span>
      </td>
    ),
  }

  return (
    <tr
      aria-label={host}
      data-selected={selected || undefined}
      data-drag={dragTarget === 'idle' ? undefined : dragTarget}
      data-dropped={state?.kind === 'dropped' || undefined}
      {...bind}
      className={cn(
        'group/row relative border-b border-line transition-colors duration-[120ms] hover:bg-hover has-[.row-link:focus-visible]:outline-2 has-[.row-link:focus-visible]:-outline-offset-2 has-[.row-link:focus-visible]:outline-focus data-[selected]:bg-accent-soft',
        'data-[drag=possible]:outline-[1.5px] data-[drag=possible]:-outline-offset-2 data-[drag=possible]:outline-line-field data-[drag=possible]:outline-dashed data-[drag=over]:bg-accent-soft data-[drag=over]:outline-2 data-[drag=over]:-outline-offset-2 data-[drag=over]:outline-accent',
        'data-[dropped]:shadow-[inset_3px_0_0_var(--accent)]',
      )}
    >
      {columns.map((c) => (
        <Fragment key={c}>{cells[c]}</Fragment>
      ))}
    </tr>
  )
}
