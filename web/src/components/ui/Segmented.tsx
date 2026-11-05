import type { ReactNode } from 'react'
import { cn } from './cn'

/**
 * Segmented is one choice among a few, shown side by side: Grid or List, the viewer's device widths.
 * It is a group of pressed buttons rather than radios because each is a real button with a name, and
 * the pressed one is drawn on the card surface with a small shadow, as the design's selectors are.
 * The group is the button height (h-9) and the items fill it, so the control lines up with the sort
 * menu beside it, whose 13px text and 16px icons the items share.
 */
export default function Segmented({
  label,
  value,
  options,
  onChange,
  className = '',
}: {
  label: string
  value: string
  options: { value: string; label: string; icon?: ReactNode; hideLabel?: boolean }[]
  onChange: (v: string) => void
  className?: string
}) {
  return (
    <div role="group" aria-label={label} className={cn('inline-flex h-9 gap-0.5 rounded-sm border bg-muted p-0.5', className)}>
      {options.map((o) => (
        <button
          key={o.value}
          type="button"
          aria-pressed={o.value === value}
          aria-label={o.hideLabel ? o.label : undefined}
          onClick={() => onChange(o.value)}
          className="inline-flex h-full items-center gap-1.5 rounded-[2px] px-2.5 text-label font-semibold text-muted-foreground hover:text-foreground focus-ring aria-pressed:bg-card aria-pressed:text-foreground aria-pressed:shadow-sm [&_svg]:size-4"
        >
          {o.icon}
          {!o.hideLabel && o.label}
        </button>
      ))}
    </div>
  )
}
