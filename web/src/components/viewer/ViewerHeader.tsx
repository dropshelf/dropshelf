import { Copy, ExternalLink, Hourglass, Monitor, PanelRight, PenLine, RotateCw, Smartphone, Tablet, X } from 'lucide-react'
import type { Drop, User, Version, Visibility } from '../../api/types'
import { timeBadge } from '../../lib/expiry'
import { waitingVersion } from '../../lib/versions'
import { cn } from '../ui/cn'
import Badge from '../ui/Badge'
import Button from '../ui/Button'
import Segmented from '../ui/Segmented'
import Tooltip from '../ui/Tooltip'
import type { OpenWhere } from '../drops/state'
import type { Width } from './Stage'

const visWord: Record<Visibility, string> = { public: 'Public', restricted: 'Restricted', private: 'Private' }

/**
 * ViewerHeader is the viewer's 56px top row, drawn as a browser draws its own
 * (design/components/drop-viewer.md, Header), in two parts that sit over the two columns below.
 * Over the website: Close and Reload, then the field, which reaches the right edge of the website's
 * frame and holds who can view, the address the stage shows, a status pill only when something needs
 * attention, and Copy address. The field is the only place the viewer shows the address; the owner
 * and the time since the update are in the Overview. Over the panel, at its right: the device widths,
 * Open website (the one filled button) and the panel toggle. No previous and next buttons: the arrow
 * keys do that.
 *
 * Who can view leads the field as a word, with no icon, where a browser shows its padlock. For anyone
 * with Settings it is a button to Who can view there; for everyone else it is a label. Below 560px
 * Open website keeps only its icon, so the field keeps the address.
 */
export default function ViewerHeader({
  drop,
  me,
  versions,
  url,
  edit,
  canReload,
  onReload,
  onCopy,
  width,
  onWidth,
  panel,
  onPanel,
  onClose,
  onGo,
}: {
  drop: Drop
  me: User
  versions: Version[]
  /** url is the address the stage shows: the drop's, a page of it, or a version's preview. */
  url: string
  /** edit says whether the reader has Settings, where Who can view is changed. */
  edit: boolean
  canReload: boolean
  onReload: () => void
  onCopy: (url: string) => void
  width: Width
  onWidth: (w: Width) => void
  panel: boolean
  onPanel: () => void
  onClose: () => void
  onGo: (w: OpenWhere) => void
}) {
  const mine = drop.owner.id === me.id
  // The server names only the reader's own draft as waiting, so its uploader sees the pill on anyone's drop.
  const waiting = waitingVersion(drop, versions)
  const time = mine ? timeBadge(drop) : null
  const shown = url.replace(/^https?:\/\//, '')
  // The drop's name in bold when the address starts with it, the rest greyed.
  const named = shown.startsWith(`${drop.slug}.`)
  const vis = visWord[drop.visibility]
  const chip = 'inline-flex h-7 shrink-0 items-center rounded-inner bg-card px-2 text-xs font-semibold whitespace-nowrap text-foreground shadow-sm'
  return (
    <header className="flex h-14 shrink-0 items-center border-b">
      {/* Over the website: its right padding is the stage's, so the field ends where the frame does. */}
      <div className="flex min-w-0 flex-1 items-center gap-2 pr-4 pl-3">
        <Tooltip label="Close" side="bottom">
          <Button variant="ghost" size="icon" aria-label="Close" onClick={onClose}>
            <X aria-hidden="true" />
          </Button>
        </Tooltip>
        <Tooltip label="Reload" side="bottom">
          <Button variant="ghost" size="icon" aria-label="Reload" onClick={onReload} disabled={!canReload}>
            <RotateCw aria-hidden="true" />
          </Button>
        </Tooltip>
        <div className="flex h-9 min-w-0 flex-1 items-center gap-2 rounded-md border bg-subtle pr-0.5 pl-[3px]">
          {edit ? (
            <Tooltip label="Who can view" side="bottom">
              <button type="button" aria-label={`${vis}. Change who can view`} onClick={() => onGo('access')} className={cn(chip, 'hover:bg-muted focus-ring')}>
                {vis}
              </button>
            </Tooltip>
          ) : (
            <span className={chip}>{vis}</span>
          )}
          <h2 className="min-w-0 flex-1 truncate font-mono text-label leading-5 text-muted-foreground">
            {named ? (
              <>
                <span className="font-semibold text-foreground">{drop.slug}</span>
                {shown.slice(drop.slug.length)}
              </>
            ) : (
              shown
            )}
          </h2>
          {waiting ? (
            <button type="button" aria-label={`Draft v${waiting.version}. Open versions`} onClick={() => onGo('versions')} className="hidden shrink-0 rounded-full focus-ring md:inline-flex">
              <Badge icon={<PenLine aria-hidden="true" />}>
                Draft v{waiting.version}
              </Badge>
            </button>
          ) : time ? (
            <button type="button" aria-label={time.text} title={time.text} onClick={() => onGo('keep')} className="hidden shrink-0 rounded-full focus-ring md:inline-flex">
              <Badge tone={time.tone} icon={<Hourglass aria-hidden="true" />}>
                {time.short}
              </Badge>
            </button>
          ) : null}
          <Tooltip label="Copy address" side="bottom">
            <button type="button" aria-label="Copy address" onClick={() => onCopy(url)} className="grid size-7 shrink-0 place-items-center rounded-inner text-muted-foreground hover:bg-muted hover:text-foreground focus-ring [&_svg]:size-3.5">
              <Copy aria-hidden="true" />
            </button>
          </Tooltip>
        </div>
      </div>
      {/* Over the panel, as wide as it is while it shows, so the tools sit above it. */}
      <div className={cn('flex shrink-0 items-center justify-end gap-2 pr-3', panel && 'min-[760px]:w-[320px] min-[900px]:w-[380px]')}>
        <Segmented
          label="Width"
          value={width}
          onChange={(v) => onWidth(v as Width)}
          className="hidden lg:inline-flex"
          options={[
            { value: 'desktop', label: 'Desktop', icon: <Monitor aria-hidden="true" />, hideLabel: true },
            { value: 'tablet', label: 'Tablet', icon: <Tablet aria-hidden="true" />, hideLabel: true },
            { value: 'phone', label: 'Phone', icon: <Smartphone aria-hidden="true" />, hideLabel: true },
          ]}
        />
        <a href={drop.url} target="_blank" rel="noopener noreferrer" className="inline-flex h-9 items-center gap-2 rounded-md bg-primary px-3 text-sm font-medium text-primary-foreground hover:bg-primary-hover focus-ring max-[559px]:w-9 max-[559px]:justify-center max-[559px]:px-0 [&_svg]:size-4">
          <ExternalLink aria-hidden="true" />
          <span className="max-[559px]:sr-only">Open website</span>
        </a>
        <Tooltip label={panel ? 'Hide panel' : 'Show panel'} side="bottom">
          <Button variant="ghost" size="icon" aria-label={panel ? 'Hide panel' : 'Show panel'} aria-pressed={panel} onClick={onPanel} className="hidden min-[760px]:inline-flex">
            <PanelRight aria-hidden="true" />
          </Button>
        </Tooltip>
      </div>
    </header>
  )
}
