import { CalendarPlus, Copy, ExternalLink, EyeOff, Hourglass, Lock, Radio, Settings } from 'lucide-react'
import { Fragment } from 'react'
import { Link } from 'react-router'
import type { Drop, User } from '../../api/types'
import { useDeploy } from '../../hooks/useDeploy'
import { useToast } from '../../hooks/useToast'
import { hostOf } from '../../lib/drops'
import { shortAgo, timeBadge, timeLeft } from '../../lib/expiry'
import { formatBytes } from '../../lib/format'
import { firstName } from '../../lib/people'
import { dateFormat } from '../../lib/retention'
import { canEdit, grantWord } from '../../lib/roles'
import ReactionButtons from '../drop/ReactionButtons'
import type { PageKey } from '../shell/pages'
import Avatar from '../ui/Avatar'
import Badge from '../ui/Badge'
import Button from '../ui/Button'
import Checkbox from '../ui/Checkbox'
import { cn } from '../ui/cn'
import DropPicture from '../ui/DropPicture'
import Tooltip from '../ui/Tooltip'
import { type Column } from './columns'
import { stateWords, type CardState, type OpenWhere } from './state'
import StateBadge from './StateBadge'
import UnresolvedChip from './UnresolvedChip'

const quick = 'relative z-10 grid size-[26px] place-items-center rounded-md text-muted-foreground hover:bg-muted hover:text-foreground active:bg-pressed focus-ring [&>svg]:size-4'

/**
 * DropRow is one row of the list, built to design/components/drop-list.md: two lines, 64px, with
 * the columns the page asks for. The name is the row's one link and covers it; every other control
 * is a button above it. Hover-only actions also show on focus within the row, and always on touch.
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
  onAction,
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
  onAction: (action: 'make-live' | 'extend') => void
  dragTarget?: 'idle' | 'possible' | 'over'
  bind?: Record<string, unknown>
}) {
  const toast = useToast()
  const deploy = useDeploy()
  const host = hostOf(drop)
  const mine = drop.owner.id === me.id
  const updated = new Date(drop.updatedAt)
  const live = drop.currentDeploy
  const words = mine ? stateWords(drop, state) : null
  const time = mine ? timeBadge(drop) : null

  async function copy() {
    try {
      await navigator.clipboard.writeText(drop.url)
      toast.show('Address copied')
    } catch {
      toast.show('Copy did not work')
    }
  }

  const visibility =
    drop.visibility === 'restricted' ? (
      <span role="img" aria-label="Restricted" title="Restricted" className="inline-flex">
        <Lock aria-hidden="true" className="size-3.5" />
      </span>
    ) : drop.visibility === 'private' ? (
      <span role="img" aria-label="Private" title="Private" className="inline-flex">
        <EyeOff aria-hidden="true" className="size-3.5" />
      </span>
    ) : null
  const when = (
    <span className="inline-flex items-center gap-1 text-xs text-muted-foreground tabular-nums">
      {visibility}
      <time dateTime={drop.updatedAt} title={`Updated ${dateFormat.format(updated)}`}>
        {shortAgo(updated)}
      </time>
    </span>
  )

  // Status: the one thing the drop needs, in words, or nothing. A waiting version opens Versions;
  // time left opens Keep online, with a decorative life bar under it.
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
      <span className="flex flex-col gap-1">
        <button type="button" aria-label={time.text} onClick={() => onOpen('keep')} className="self-start rounded-full focus-ring">
          <Badge tone={time.tone} icon={<Hourglass aria-hidden="true" />}>
            {time.text}
          </Badge>
        </button>
        <span aria-hidden="true" className={cn('h-1 w-[72px] overflow-hidden rounded-full', time.tone === 'warning' ? 'bg-warning-soft' : 'bg-danger-soft')}>
          <span className={cn('block h-full', time.tone === 'warning' ? 'bg-warning-strong' : 'bg-danger-strong')} style={{ width: `${Math.max(4, Math.round(time.fraction * 100))}%` }} />
        </span>
      </span>
    )
  }

  // At rest, the one action the drop needs: Make live for a waiting version, Extend when expiring.
  const rest =
    mine && state?.kind === 'waiting' ? (
      <Button variant="outline" size="sm" aria-label={`Make live ${drop.slug}`} onClick={() => onAction('make-live')} className="relative z-10">
        <Radio aria-hidden="true" />
        Make live
      </Button>
    ) : mine && time && live ? (
      <Button variant="outline" size="sm" aria-label={`Extend ${drop.slug}`} onClick={() => onAction('extend')} className="relative z-10">
        <CalendarPlus aria-hidden="true" />
        Extend
      </Button>
    ) : null

  const cells: Record<Column, React.ReactNode> = {
    select: (
      <td className="relative w-16 p-2 pr-0">
        <span className="relative block h-10 w-16 overflow-hidden rounded-sm border bg-card">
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
        <span className="block h-10 w-16 overflow-hidden rounded-sm border bg-card">
          <DropPicture slug={drop.slug} className="h-10 w-16" />
        </span>
      </td>
    ),
    name: (
      <td className="min-w-0 px-3 py-2">
        <Link
          to={`/drops/${encodeURIComponent(drop.slug)}`}
          state={{ page }}
          aria-label={host}
          title={host}
          data-host={host}
          onKeyDown={onKey}
          className="row-link block truncate font-mono text-label leading-5 font-semibold text-muted-foreground no-underline outline-none after:absolute after:inset-0 after:content-['']"
        >
          <span className="text-foreground">{drop.slug}</span>
          <span aria-hidden="true" className="hidden font-normal group-hover/row:inline group-focus-within/row:inline [@media(hover:none)]:inline">
            {host.slice(drop.slug.length)}
          </span>
        </Link>
        <span className="flex flex-wrap items-center gap-x-1.5 gap-y-0.5 text-xs text-muted-foreground">
          {page === 'yours' || page === 'expiring' ? (
            <span>{live ? `v${live.version} live · ${formatBytes(live.totalBytes)}` : 'Not live yet'}</span>
          ) : (
            // The owner opens their profile, above the row's own link.
            <Link
              to={`/users/${encodeURIComponent(drop.owner.id)}`}
              aria-label={`${mine ? 'You' : firstName(drop.owner)}: profile of ${drop.owner.name || drop.owner.email}`}
              onClick={(e) => e.stopPropagation()}
              className="relative z-10 inline-flex items-center gap-1 rounded-sm hover:underline focus-ring"
            >
              <Avatar name={drop.owner.name} email={drop.owner.email} userId={drop.owner.id} src={mine ? (me.avatarUrl ?? me.picture) : undefined} size={20} className="size-4 text-[7px]" />
              <span className="font-semibold text-foreground">{mine ? 'You' : firstName(drop.owner)}</span>
            </Link>
          )}
          {page !== 'yours' && page !== 'expiring' && grantWord(drop, me) && <span>· {grantWord(drop, me)}</span>}
          <UnresolvedChip drop={drop} onOpen={() => onOpen('comments')} className="relative z-10" />
          {/* On a phone the time joins line 2, since its column is gone. */}
          <span className="hidden @max-[720px]:inline-flex">· {when}</span>
        </span>
      </td>
    ),
    updated: <td className="w-[84px] px-2 py-2 whitespace-nowrap @max-[720px]:hidden">{when}</td>,
    expires: (
      <td className="w-[112px] px-2 py-2 text-xs whitespace-nowrap text-muted-foreground" title={drop.expiresAt ? `Until ${dateFormat.format(new Date(drop.expiresAt))}` : undefined}>
        {drop.expiresAt && drop.retention !== 'forever' ? (timeLeft(drop) ?? '').replace(/ left$/, '').replace(/^(\d+ \w+)$/, 'in $1') : 'Forever'}
      </td>
    ),
    status: <td className="w-[168px] px-2 py-2 @max-[720px]:w-auto">{status}</td>,
    likes: (
      <td className="w-[104px] px-1 py-2 whitespace-nowrap">
        <span className="flex items-center gap-0.5">
          <ReactionButtons drop={drop} variant="card" onComments={() => onOpen('comments')} />
        </span>
      </td>
    ),
    actions: (
      <td className={cn('px-2 py-2 text-right whitespace-nowrap @max-[720px]:hidden', mine ? 'w-[212px]' : 'w-[140px]')}>
        <span className="flex items-center justify-end gap-1">
          {rest}
          <span className="hidden items-center gap-0.5 group-hover/row:flex group-focus-within/row:flex [@media(hover:none)]:flex">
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

