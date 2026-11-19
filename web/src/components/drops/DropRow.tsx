import { Copy, ExternalLink, EyeOff, Hourglass, Lock, Settings } from 'lucide-react'
import { Fragment } from 'react'
import { Link } from 'react-router'
import type { Drop, User } from '../../api/types'
import { useDeploy } from '../../hooks/useDeploy'
import { useToast } from '../../hooks/useToast'
import { hostOf } from '../../lib/drops'
import { shortAgo, timeBadge, timeLeft } from '../../lib/expiry'
import { firstName } from '../../lib/people'
import { dateFormat } from '../../lib/retention'
import { canEdit, grantWord } from '../../lib/roles'
import ReactionButtons from '../drop/ReactionButtons'
import type { PageKey } from '../shell/pages'
import Avatar from '../ui/Avatar'
import Badge from '../ui/Badge'
import Checkbox from '../ui/Checkbox'
import { cn } from '../ui/cn'
import DropPicture from '../ui/DropPicture'
import Tooltip from '../ui/Tooltip'
import { type Column } from './columns'
import { stateWords, type CardState, type OpenWhere } from './state'
import StateBadge from './StateBadge'
import { useCommentDot } from './commentDot'

// The name rolls up and away and the address rolls in from below, as on the card (DropCard's ROLL).
const ROLL = 'transition-[translate,opacity] duration-260 ease-[cubic-bezier(.2,.8,.2,1)] motion-reduce:transition-none'

const quick = 'relative z-10 grid size-[26px] place-items-center rounded-md text-muted-foreground hover:bg-muted hover:text-foreground active:bg-pressed focus-ring [&>svg]:size-4'

/**
 * DropRow is one row of the list, built to design/components/drop-list.md: 64px, with the columns the
 * page asks for: Name, Owner, Status, Updated (Expires on Expiring soon) and Activity, then copy, open
 * and settings on hover. The name is the row's one link and covers it; every other control is a
 * button above it. The name rolls to the address on hover or focus, as on the card. Hover-only
 * actions also show on focus within the row, and always on touch.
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
  const toast = useToast()
  const deploy = useDeploy()
  const host = hostOf(drop)
  const mine = drop.owner.id === me.id
  const dot = useCommentDot(drop)
  const updated = new Date(drop.updatedAt)
  // A state of the reader's own (their draft, their upload) shows on anyone's drop; Not published is the owner's.
  const words = mine || state ? stateWords(drop, state) : null
  const time = mine ? timeBadge(drop) : null

  async function copy() {
    try {
      await navigator.clipboard.writeText(drop.url)
      toast.show('Address copied')
    } catch {
      toast.show('Copy did not work')
    }
  }

  // Restricted or Private follows the name, inside the row's link, which says it in its name.
  const visWord = drop.visibility === 'restricted' ? 'Restricted' : drop.visibility === 'private' ? 'Private' : null
  const visibility =
    drop.visibility === 'restricted' ? (
      <span role="img" aria-label="Restricted" title="Restricted" className="inline-flex shrink-0 text-muted-foreground">
        <Lock aria-hidden="true" className="size-3.5" />
      </span>
    ) : drop.visibility === 'private' ? (
      <span role="img" aria-label="Private" title="Private" className="inline-flex shrink-0 text-muted-foreground">
        <EyeOff aria-hidden="true" className="size-3.5" />
      </span>
    ) : null
  const when = (
    <span className="inline-flex items-center gap-1 text-xs text-muted-foreground tabular-nums">
      <time dateTime={drop.updatedAt} title={`Updated ${dateFormat.format(updated)}`}>
        {shortAgo(updated)}
      </time>
    </span>
  )

  // Status: the one thing the drop needs, in words, or nothing. A waiting version opens Versions;
  // time left opens Stays online.
  let status: React.ReactNode = null
  if (words && (state?.kind === 'waiting' || state?.kind === 'uploading')) {
    status = (
      <button type="button" aria-label={words.text} onClick={() => onOpen('versions')} className="rounded-full focus-ring">
        <StateBadge drop={drop} state={state} />
      </button>
    )
  } else if (words && (state?.kind === 'failed' || state?.kind === 'unconfirmed' || state?.kind === 'unwatched')) {
    status = (
      <button type="button" aria-label={words.text} onClick={deploy.showOutcome} className="rounded-full focus-ring">
        <StateBadge drop={drop} state={state} />
      </button>
    )
  } else if (words) {
    status = <StateBadge drop={drop} state={state} />
  } else if (time) {
    status = (
      <button type="button" aria-label={time.text} title={time.text} onClick={() => onOpen('keep')} className="rounded-full focus-ring">
        <Badge tone={time.tone} icon={<Hourglass aria-hidden="true" />}>
          {time.short}
        </Badge>
      </button>
    )
  }

  const owner = (
    // The owner opens their profile, above the row's own link.
    <Link
      to={`/users/${encodeURIComponent(drop.owner.id)}`}
      aria-label={`${mine ? 'You' : firstName(drop.owner)}: profile of ${drop.owner.name || drop.owner.email}`}
      onClick={(e) => e.stopPropagation()}
      className="relative z-10 inline-flex max-w-full items-center gap-1.5 rounded-sm text-xs hover:underline focus-ring"
    >
      <Avatar name={drop.owner.name} email={drop.owner.email} userId={drop.owner.id} src={mine ? (me.avatarUrl ?? me.picture) : undefined} size={20} />
      <span className="truncate font-semibold text-foreground">{mine ? 'You' : firstName(drop.owner)}</span>
      {grantWord(drop, me) && <span className="shrink-0 text-muted-foreground">· {grantWord(drop, me)}</span>}
    </Link>
  )

  const cells: Record<Column, React.ReactNode> = {
    select: (
      <td className="relative w-16 p-2 pr-0">
        <span className="relative block h-10 w-16 overflow-hidden rounded-md border bg-card">
          <DropPicture slug={drop.slug} className="h-10 w-16" />
          <span className={cn('absolute inset-0 grid place-items-center bg-card/80 opacity-0 transition-opacity duration-[120ms] group-hover/row:opacity-100 group-focus-within/row:opacity-100 has-[:focus-visible]:opacity-100 [@media(hover:none)]:opacity-100', selected && 'opacity-100')}>
            {/* One handler, on the click, so a Shift-click is one range and not a toggle as well: a
                Space on the checkbox arrives as a click too, so the keyboard loses nothing. */}
            <Checkbox label={`Select ${drop.slug}`} hideLabel checked={selected} onClick={(e) => onSelect(!selected, e.shiftKey)} className="relative z-10" />
          </span>
        </span>
      </td>
    ),
    picture: (
      <td className="w-16 p-2 pr-0">
        <span className="block h-10 w-16 overflow-hidden rounded-md border bg-card">
          <DropPicture slug={drop.slug} className="h-10 w-16" />
        </span>
      </td>
    ),
    name: (
      <td className="min-w-0 px-3 py-2">
        <Link
          to={`/drops/${encodeURIComponent(drop.slug)}`}
          state={{ page }}
          aria-label={`${drop.name ?? host}${visWord ? `, ${visWord}` : ''}`}
          aria-describedby={drop.name ? `${host}-address` : undefined}
          title={drop.name ?? host}
          data-host={host}
          onKeyDown={onKey}
          className="row-link block truncate font-mono text-label leading-5 font-semibold text-muted-foreground no-underline outline-none after:absolute after:inset-0 after:content-['']"
        >
          {drop.name ? (
            // The name, then Restricted or Private; on hover or focus both roll up and away and the address
            // rolls in from below, across the whole cell, as on the card.
            <span className="relative block h-5 overflow-hidden">
              <span className={cn('flex min-w-0 items-center gap-1.5 font-sans text-sm leading-5 text-foreground group-hover/row:-translate-y-full group-hover/row:opacity-0 group-focus-within/row:-translate-y-full group-focus-within/row:opacity-0', ROLL)}>
                <span className="truncate">{drop.name}</span>
                {visibility}
              </span>
              <span id={`${host}-address`} aria-hidden="true" className={cn('absolute inset-0 block translate-y-full truncate opacity-0 group-hover/row:translate-y-0 group-hover/row:opacity-100 group-focus-within/row:translate-y-0 group-focus-within/row:opacity-100', ROLL)}>
                <span className="text-foreground">{drop.slug}</span>
                <span className="font-normal">{host.slice(drop.slug.length)}</span>
              </span>
            </span>
          ) : (
            <span className="flex min-w-0 items-center gap-1.5">
              <span className="truncate">
                <span className="text-foreground">{drop.slug}</span>
                <span aria-hidden="true" className="hidden font-normal group-hover/row:inline group-focus-within/row:inline [@media(hover:none)]:inline">
                  {host.slice(drop.slug.length)}
                </span>
              </span>
              {visibility}
            </span>
          )}
        </Link>
        {/* On a phone the owner and the time join a second line, since their columns are gone. The owner is
            words here; its profile link is the Owner column's. */}
        <span className="hidden flex-wrap items-center gap-x-1.5 gap-y-0.5 text-xs text-muted-foreground @max-[720px]:flex">
          {page !== 'mine' && page !== 'expiring' && <span className="font-semibold text-foreground">{mine ? 'You' : firstName(drop.owner)}</span>}
          {when}
        </span>
      </td>
    ),
    owner: <td className="w-[168px] min-w-0 px-2 py-2 @max-[720px]:hidden">{owner}</td>,
    updated: <td className="w-[84px] px-2 py-2 whitespace-nowrap @max-[720px]:hidden">{when}</td>,
    expires: (
      <td className="w-[112px] px-2 py-2 text-xs whitespace-nowrap text-muted-foreground" title={drop.expiresAt ? `Until ${dateFormat.format(new Date(drop.expiresAt))}` : undefined}>
        {drop.expiresAt && drop.retention !== 'forever' ? (timeLeft(drop) ?? '').replace(/ left$/, '').replace(/^(\d+ \w+)$/, 'in $1') : 'Forever'}
      </td>
    ),
    status: <td className="w-[168px] px-2 py-2 @max-[720px]:w-auto">{status}</td>,
    likes: (
      <td className="w-[128px] px-1 py-2 whitespace-nowrap">
        <span className="flex items-center gap-0.5">
          <ReactionButtons drop={drop} variant="card" onComments={() => onOpen('comments')} dot={dot} hideZero />
        </span>
      </td>
    ),
    actions: (
      <td className="w-[104px] px-2 py-2 text-right whitespace-nowrap @max-[720px]:hidden">
        <span className="hidden items-center justify-end gap-0.5 group-hover/row:flex group-focus-within/row:flex [@media(hover:none)]:flex">
          <Tooltip label="Copy address">
            <button type="button" aria-label="Copy address" onClick={() => void copy()} className={quick}>
              <Copy aria-hidden="true" />
            </button>
          </Tooltip>
          <Tooltip label="Open in new tab">
            <a href={drop.url} target="_blank" rel="noopener noreferrer" aria-label="Open in new tab" className={quick}>
              <ExternalLink aria-hidden="true" />
            </a>
          </Tooltip>
          {canEdit(drop, me) && (
            <Tooltip label="Settings">
              <button type="button" aria-label={`Settings for ${drop.slug}`} onClick={() => onOpen('settings')} className={quick}>
                <Settings aria-hidden="true" />
              </button>
            </Tooltip>
          )}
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
        'group/row relative h-16 border-t hover:bg-subtle has-[.row-link:focus-visible]:outline-2 has-[.row-link:focus-visible]:-outline-offset-2 has-[.row-link:focus-visible]:outline-ring data-[selected]:bg-accent-soft',
        'data-[drag=possible]:outline-1 data-[drag=possible]:outline-dashed data-[drag=possible]:-outline-offset-1 data-[drag=possible]:outline-input data-[drag=over]:bg-emph-soft data-[drag=over]:outline-2 data-[drag=over]:outline-emph',
        'data-[dropped]:shadow-[inset_3px_0_0_var(--ring)]',
      )}
    >
      {columns.map((c) => (
        <Fragment key={c}>{cells[c]}</Fragment>
      ))}
    </tr>
  )
}

