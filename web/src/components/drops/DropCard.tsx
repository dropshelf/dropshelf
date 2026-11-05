import { Copy, ExternalLink, EyeOff, Lock, Settings } from 'lucide-react'
import { useId } from 'react'
import { Link } from 'react-router'
import type { Drop, User } from '../../api/types'
import { useDeploy } from '../../hooks/useDeploy'
import { useToast } from '../../hooks/useToast'
import { hostOf } from '../../lib/drops'
import { shortAgo } from '../../lib/expiry'
import { canEdit, grantWord } from '../../lib/roles'
import { dateFormat } from '../../lib/retention'
import ReactionButtons from '../drop/ReactionButtons'
import type { PageKey } from '../shell/pages'
import { cn } from '../ui/cn'
import DropPicture from '../ui/DropPicture'
import OwnerChip from '../ui/OwnerChip'
import Tooltip from '../ui/Tooltip'
import StateBadge from './StateBadge'
import { LifeBar, TimeBadge } from './TimeBadge'
import UnresolvedChip from './UnresolvedChip'
import type { CardState, OpenWhere } from './state'

const quick = 'relative z-10 grid size-[26px] place-items-center rounded-md text-muted-foreground hover:bg-muted hover:text-foreground active:bg-pressed focus-ring [&>svg]:size-4'

// ROLL is how the name and the address trade places: 260ms in the card's own easing, and with reduced
// motion a plain swap.
const ROLL = 'transition-[translate,opacity] duration-260 ease-[cubic-bezier(.2,.8,.2,1)] motion-reduce:transition-none'

/**
 * DropCard shows one drop in every grid, built to design/components/drop-card.md: the picture first
 * (DropPicture, drawn from the address), the owner chip and the state badges on it, the time badge
 * and life bar when fewer than 7 days are left, then two lines: the name, and one row of actions with
 * the visibility and the time.
 *
 * The name is a link that stretches over the card, so a click anywhere opens the viewer; every other
 * control is a button above it, never a link inside a link. A named drop shows its name, and hover or
 * keyboard focus rolls the address in its place; a drop with no name shows its slug, and hover or
 * focus adds the rest of the address. Hover and focus also show copy, open and settings, and on touch
 * those and the suffix are always shown. The suffix is display:none at rest, not transparent, so it
 * takes no width and never truncates a name that fits.
 */
export default function DropCard({
  drop,
  me,
  page,
  state,
  dragTarget = 'idle',
  onOpen,
  bind,
}: {
  drop: Drop
  me: User
  page: PageKey
  state?: CardState
  dragTarget?: 'idle' | 'possible' | 'over'
  onOpen: (where: OpenWhere) => void
  /** bind is the drag-target handlers from useFolderDrop, on the reader's own cards. */
  bind?: Record<string, unknown>
}) {
  const id = useId()
  const toast = useToast()
  const deploy = useDeploy()
  const host = hostOf(drop)
  const mine = drop.owner.id === me.id
  const updated = new Date(drop.updatedAt)
  const suffix = host.slice(drop.slug.length)

  async function copy() {
    try {
      await navigator.clipboard.writeText(drop.url)
      toast.show('Address copied')
    } catch {
      toast.show('Copy did not work')
    }
  }

  return (
    <article
      aria-labelledby={`${id}-name`}
      data-drag={dragTarget === 'idle' ? undefined : dragTarget}
      data-dropped={state?.kind === 'dropped' || undefined}
      {...bind}
      className={cn(
        'group/card relative flex w-full min-w-0 flex-col overflow-hidden rounded-card border bg-card text-card-foreground transition-[transform,box-shadow,border-color] duration-200 ease-[cubic-bezier(.2,.8,.2,1)] hover:-translate-y-0.5 hover:border-input hover:shadow-md motion-reduce:hover:translate-y-0 focus-within:-translate-y-0.5 focus-within:border-input focus-within:shadow-md',
        'has-[.card-link:focus-visible]:ring-2 has-[.card-link:focus-visible]:ring-ring has-[.card-link:focus-visible]:ring-offset-2',
        'data-[drag=possible]:border-dashed data-[drag=possible]:border-input data-[drag=over]:-translate-y-[3px] data-[drag=over]:border-solid data-[drag=over]:ring-2 data-[drag=over]:ring-emph data-[drag=over]:shadow-md',
        'data-[dropped]:ring-2 data-[dropped]:ring-ring data-[dropped]:ring-offset-2',
      )}
    >
      <div className="flex min-w-0 flex-1 flex-col gap-1 px-3.5 pt-3 pb-2">
        <h2 id={`${id}-name`} className="min-w-0">
          <Link
            to={`/drops/${encodeURIComponent(drop.slug)}`}
            state={{ page }}
            aria-label={drop.name ?? host}
            aria-describedby={drop.name ? `${id}-address` : undefined}
            // The whole name, which a long one needs once the line cuts it short and hover shows the address.
            title={drop.name ?? host}
            data-host={host}
            onClick={(e) => {
              // cmd or ctrl click opens the website, because the card is a real link; the viewer is the plain click.
              if (e.metaKey || e.ctrlKey) {
                e.preventDefault()
                window.open(drop.url, '_blank', 'noopener')
              }
            }}
            // The link's own colour is the muted one, so the ellipsis a truncated address ends in
            // matches the suffix; the slug inside it is the foreground.
            className="card-link block truncate font-mono text-label leading-5 font-semibold text-muted-foreground no-underline outline-none after:absolute after:inset-0 after:rounded-[inherit] after:content-['']"
          >
            {drop.name ? (
              // A named drop shows its name; on hover or focus it rolls up and away and the address rolls
              // in from below, on the same line. The line is its own box so the link's stretched ::after
              // still covers the whole card.
              <span className="relative block h-5 overflow-hidden">
                <span className={cn('block truncate font-sans text-sm leading-5 text-foreground group-hover/card:-translate-y-full group-hover/card:opacity-0 group-focus-within/card:-translate-y-full group-focus-within/card:opacity-0', ROLL)}>{drop.name}</span>
                <span id={`${id}-address`} data-address aria-hidden="true" className={cn('absolute inset-0 block translate-y-full truncate opacity-0 group-hover/card:translate-y-0 group-hover/card:opacity-100 group-focus-within/card:translate-y-0 group-focus-within/card:opacity-100', ROLL)}>
                  <span className="text-foreground">{drop.slug}</span>
                  <span className="font-normal">{suffix}</span>
                </span>
              </span>
            ) : (
              <>
                <span className="text-foreground">{drop.slug}</span>
                <span aria-hidden="true" className="hidden font-normal group-hover/card:inline group-focus-within/card:inline [@media(hover:none)]:inline">
                  {suffix}
                </span>
              </>
            )}
          </Link>
        </h2>
        <div className="-mx-2 mt-auto flex items-center gap-0.5 pt-1.5">
          <ReactionButtons drop={drop} variant="card" onComments={() => onOpen('comments')} />
          <span className="ml-auto flex min-w-0 items-center gap-0.5">
            {drop.visibility === 'restricted' && (
              <span role="img" aria-label="Restricted" title="Restricted" className="relative z-10 inline-flex px-1 text-muted-foreground">
                <Lock aria-hidden="true" className="size-3.5" />
              </span>
            )}
            {drop.visibility === 'private' && (
              <span role="img" aria-label="Private" title="Private" className="relative z-10 inline-flex px-1 text-muted-foreground">
                <EyeOff aria-hidden="true" className="size-3.5" />
              </span>
            )}
            {/* Every drop shows the time since its update, kept forever or not: "no time" on a drop
                kept forever is the time badge (drop-card.md), not this. Hover and focus swap it for
                the actions. */}
            <time
              dateTime={drop.updatedAt}
              title={`Updated ${dateFormat.format(updated)}`}
              className="relative z-10 inline-flex items-center gap-1 px-1 text-xs whitespace-nowrap text-muted-foreground tabular-nums group-hover/card:hidden group-focus-within/card:hidden [@media(hover:none)]:inline-flex"
            >
              {shortAgo(updated)}
            </time>
            <span className="hidden items-center gap-0.5 group-hover/card:flex group-focus-within/card:flex">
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
                  <button type="button" aria-label={`Settings for ${drop.slug}`} onClick={() => onOpen('settings')} className={cn(quick, '[@media(hover:none)]:flex')}>
                    <Settings aria-hidden="true" />
                  </button>
                </Tooltip>
              )}
            </span>
          </span>
        </div>
      </div>
      {/* After the body in the DOM so Tab reaches the name first, first on screen by order. */}
      <div className={cn('pointer-events-none relative order-first border-b bg-card', state?.kind === 'failed' && 'grayscale')}>
        <DropPicture slug={drop.slug} drift />
        <div className="absolute inset-x-2 top-2 flex items-start justify-between gap-1.5">
          <div className="flex min-w-0 flex-wrap gap-1">
            <OwnerChip owner={drop.owner} me={me} role={grantWord(drop, me)} />
            {mine &&
              (state?.kind === 'failed' || state?.kind === 'unconfirmed' || state?.kind === 'unwatched' ? (
                <button type="button" onClick={deploy.showOutcome} className="pointer-events-auto rounded-full focus-ring">
                  <StateBadge drop={drop} state={state} />
                </button>
              ) : state?.kind === 'waiting' ? (
                <button type="button" onClick={() => onOpen('versions')} className="pointer-events-auto rounded-full focus-ring">
                  <StateBadge drop={drop} state={state} />
                </button>
              ) : (
                <StateBadge drop={drop} state={state} />
              ))}
          </div>
          <div className="flex shrink-0 gap-1">
            <UnresolvedChip drop={drop} onOpen={() => onOpen('comments')} className="pointer-events-auto" />
            {mine && <TimeBadge drop={drop} onClick={() => onOpen('keep')} className="pointer-events-auto" />}
          </div>
        </div>
        {state?.kind === 'uploading' && deploy.canCancel && (
          <button type="button" aria-label={`Cancel upload to ${drop.slug}`} onClick={deploy.cancel} className="pointer-events-auto absolute right-2 bottom-3 rounded-full border bg-card px-2 py-0.5 text-xs font-semibold text-foreground shadow-sm focus-ring">
            Cancel
          </button>
        )}
        {state?.kind === 'uploading' ? (
          <div aria-hidden="true" className="absolute inset-x-0 bottom-0 h-1 bg-border/60">
            <div className={cn('h-full bg-ring', state.percent === null && 'w-1/3 animate-pulse')} style={state.percent === null ? undefined : { width: `${state.percent}%` }} />
          </div>
        ) : (
          mine && <LifeBar drop={drop} />
        )}
      </div>
      {dragTarget === 'over' && (
        <span aria-hidden="true" className="pointer-events-none absolute inset-0 z-20 grid place-items-center bg-emph-soft/90 px-4 text-center text-sm font-semibold text-emph-strong">
          Drop for a new version of {drop.slug}
        </span>
      )}
    </article>
  )
}
