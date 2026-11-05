import { ChevronDown, ChevronUp, File, History, Package } from 'lucide-react'
import { useId } from 'react'
import type { Instance } from '../../api/types'
import { booleanCodec, useStored } from '../../hooks/useStored'
import { dropsShort, dropsWords, limitLines, storageShort, storageWords, type Meter } from '../../lib/usage'
import { cn } from '../ui/cn'
import Tooltip from '../ui/Tooltip'

const C = 2 * Math.PI * 7

/**
 * Ring is one budget as an 18px ring, 3px stroke, filling clockwise from the top as the budget is
 * used, in the level's color; a dashed circle with no limit. Decorative: the numbers it stands for
 * are in the toggle's name.
 */
function Ring({ meter }: { meter: Meter }) {
  const fraction = meter.limit === null ? 0 : Math.min(1, meter.used / meter.limit)
  const stroke = { ok: 'var(--ring)', warning: 'var(--warning-strong)', danger: 'var(--danger-strong)', none: 'var(--input)' }[meter.level]
  return (
    <svg aria-hidden="true" data-level={meter.level} viewBox="0 0 18 18" className="size-[18px] shrink-0 -rotate-90">
      <circle cx="9" cy="9" r="7" fill="none" stroke={meter.limit === null ? 'var(--input)' : 'var(--border)'} strokeWidth="3" strokeDasharray={meter.limit === null ? '2 2.4' : undefined} />
      {meter.limit !== null && <circle cx="9" cy="9" r="7" fill="none" stroke={stroke} strokeWidth="3" strokeLinecap="round" strokeDasharray={`${Math.max(1.5, C * fraction)} ${C}`} />}
    </svg>
  )
}

const numberTone = { ok: 'text-muted-foreground', warning: 'text-warning', danger: 'text-danger', none: 'text-muted-foreground' }

/**
 * UsageCard is the two budgets, pinned above the account row: Drops and Storage side by side, each
 * with a ring. Closed, it is one 40px row with no numbers; open, it grows upward with a Limits block
 * above a divider and the numbers under each ring. The whole rings row is the toggle, and the choice
 * is remembered. Built to design/components/sidebar.md, "Usage".
 */
export default function UsageCard({ usage, instance }: { usage: { drops: Meter; storage: Meter }; instance: Instance }) {
  const [open, setOpen] = useStored<boolean>('od.usage', false, booleanCodec)
  const id = useId()
  const name = `Usage: ${dropsWords(usage.drops)}, ${storageWords(usage.storage)}`
  const icons = [Package, File, History]
  const col = (label: string, meter: Meter, text: string) => (
    <span className="flex min-w-0 flex-1 flex-col gap-0.5">
      <span className="flex items-center justify-between gap-2">
        <span>{label}</span>
        <Ring meter={meter} />
      </span>
      {open && <span className={cn('font-mono text-micro leading-4 font-medium tracking-[-.02em] tabular-nums whitespace-nowrap', numberTone[meter.level])}>{text}</span>}
    </span>
  )
  const toggle = (
    <button
      type="button"
      aria-expanded={open}
      aria-controls={id}
      aria-label={name}
      onClick={() => setOpen(!open)}
      className={cn('flex w-full gap-2 px-3 text-left text-label font-semibold transition-colors duration-[120ms] outline-none hover:bg-sidebar-accent focus-visible:ring-2 focus-visible:ring-sidebar-ring focus-visible:ring-inset', open ? 'items-start py-2.5' : 'h-10 items-center')}
    >
      {col('Drops', usage.drops, dropsShort(usage.drops))}
      <span aria-hidden="true" className={cn('w-px shrink-0 bg-border', open ? 'self-stretch' : 'h-5')} />
      {col('Storage', usage.storage, storageShort(usage.storage))}
      {open ? <ChevronDown aria-hidden="true" className="mt-0.5 size-4 shrink-0 text-muted-foreground" /> : <ChevronUp aria-hidden="true" className="size-4 shrink-0 text-muted-foreground" />}
    </button>
  )
  return (
    <div className="overflow-hidden rounded-md border bg-card text-card-foreground">
      <div id={id} hidden={!open} className="border-b px-3 pt-2.5 pb-3">
        <p className="mb-1.5 text-micro font-semibold tracking-[.06em] text-muted-foreground uppercase">Limits</p>
        <ul className="grid gap-1.5 text-xs">
          {limitLines(instance).map((line, i) => {
            const Icon = icons[i]
            const [strong, rest] = line.split(' · ')
            return (
              <li key={line} className="flex gap-2">
                <Icon aria-hidden="true" className="mt-0.5 size-3.5 shrink-0 text-muted-foreground" />
                <span>
                  <b className="font-semibold">{strong}</b>
                  {rest && <span className="text-muted-foreground"> · {rest}</span>}
                </span>
              </li>
            )
          })}
        </ul>
      </div>
      {/* The tooltip only closed: open, the numbers are on screen. It wraps the button either way, so the button is one element throughout and keeps the focus. */}
      <Tooltip label={`${dropsWords(usage.drops)} · ${storageWords(usage.storage)}`} side="right" open={open ? false : undefined}>
        {toggle}
      </Tooltip>
    </div>
  )
}
