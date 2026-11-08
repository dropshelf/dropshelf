import { Copy, ExternalLink, EyeOff, Hourglass, Lock, Monitor, PanelRight, PenLine, Smartphone, Tablet, X } from 'lucide-react'
import type { Drop, User, Version } from '../../api/types'
import { hostOf } from '../../lib/drops'
import { shortAgo, timeBadge } from '../../lib/expiry'
import { grantWord } from '../../lib/roles'
import { waitingVersion } from '../../lib/versions'
import { cn } from '../ui/cn'
import Badge from '../ui/Badge'
import Button from '../ui/Button'
import OwnerChip from '../ui/OwnerChip'
import Segmented from '../ui/Segmented'
import Tooltip from '../ui/Tooltip'
import type { OpenWhere } from '../drops/state'
import type { Width } from './Stage'

/**
 * ViewerHeader is the viewer's 56px top row: Close, the owner chip, the address with the suffix
 * greyed, visibility and the time since the update, a status pill only when something needs
 * attention, the device widths, Copy address, Open website (the one filled button) and the panel
 * toggle. No previous and next buttons: the arrow keys do that.
 */
export default function ViewerHeader({
  drop,
  me,
  versions,
  width,
  onWidth,
  panel,
  onPanel,
  onCopy,
  onClose,
  onGo,
}: {
  drop: Drop
  me: User
  versions: Version[]
  width: Width
  onWidth: (w: Width) => void
  panel: boolean
  onPanel: () => void
  onCopy: () => void
  onClose: () => void
  onGo: (w: OpenWhere) => void
}) {
  const mine = drop.owner.id === me.id
  const waiting = mine ? waitingVersion(drop, versions) : null
  const time = mine ? timeBadge(drop) : null
  const host = hostOf(drop)
  return (
    <header className="flex h-14 shrink-0 items-center gap-2 border-b px-3">
      <Tooltip label="Close" side="bottom">
        <Button variant="ghost" size="icon" aria-label="Close" onClick={onClose}>
          <X aria-hidden="true" />
        </Button>
      </Tooltip>
      <OwnerChip owner={drop.owner} me={me} role={grantWord(drop, me)} className="hidden sm:inline-flex" />
      <h2 className="min-w-0 truncate font-mono text-label leading-5 font-semibold">
        {drop.slug}
        <span className="font-normal text-muted-foreground">{host.slice(drop.slug.length)}</span>
      </h2>
      <span className="hidden items-center gap-1 text-xs whitespace-nowrap text-muted-foreground md:inline-flex">
        {drop.visibility === 'restricted' ? (
          <>
            <Lock aria-hidden="true" className="size-3.5" /> Restricted
          </>
        ) : drop.visibility === 'private' ? (
          <>
            <EyeOff aria-hidden="true" className="size-3.5" /> Private
          </>
        ) : (
          'Public'
        )}
        <span aria-hidden="true">·</span>
        {shortAgo(new Date(drop.updatedAt))}
      </span>
      {waiting ? (
        <button type="button" aria-label={`v${waiting.version} draft. Open versions`} onClick={() => onGo('versions')} className="hidden rounded-full focus-ring md:inline-flex">
          <Badge tone="warning" icon={<PenLine aria-hidden="true" />}>
            v{waiting.version} draft
          </Badge>
        </button>
      ) : time ? (
        <button type="button" aria-label={time.text} title={time.text} onClick={() => onGo('keep')} className="hidden rounded-full focus-ring md:inline-flex">
          <Badge tone={time.tone} icon={<Hourglass aria-hidden="true" />}>
            {time.short}
          </Badge>
        </button>
      ) : null}
      <div className="ml-auto flex items-center gap-2">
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
        <Tooltip label="Copy address" side="bottom">
          <Button variant="ghost" size="icon" aria-label="Copy address" onClick={onCopy}>
            <Copy aria-hidden="true" />
          </Button>
        </Tooltip>
        <a href={drop.url} target="_blank" rel="noopener noreferrer" className={cn('inline-flex h-9 items-center gap-2 rounded-sm bg-primary px-3 text-sm font-medium text-primary-foreground hover:bg-primary-hover focus-ring [&_svg]:size-4')}>
          <ExternalLink aria-hidden="true" />
          Open website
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
