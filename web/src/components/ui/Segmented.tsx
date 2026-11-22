import type { ReactNode } from 'react'
import { cn } from './cn'

/**
 * Segmented picks one value from a few: a filter, a layout, a length of time (design-system.html,
 * Segmented control). The track holds the options; the chosen one is a raised surface, and its count
 * turns teal. For moving between views use Tabs instead. It is a group of pressed buttons rather than
 * radios because each is a real button with a name. full stretches it across a form.
 */
export default function Segmented({
  label,
  value,
  options,
  onChange,
  full = false,
  className = '',
}: {
  label: string
  value: string
  options: { value: string; label: string; icon?: ReactNode; hideLabel?: boolean; count?: number }[]
  onChange: (v: string) => void
  full?: boolean
  className?: string
}) {
  return (
    <div role="group" aria-label={label} className={cn(segTrack, full && 'flex w-full', className)}>
      {options.map((o) => (
        <button
          key={o.value}
          type="button"
          aria-pressed={o.value === value}
          aria-label={o.hideLabel ? o.label : undefined}
          onClick={() => onChange(o.value)}
          className={cn(segItem, full && 'flex-1 justify-center')}
        >
          {o.icon}
          {!o.hideLabel && o.label}
          {o.count !== undefined && (
            <>
              {' '}
              <span className={segCount}>{o.count}</span>
            </>
          )}
        </button>
      ))}
    </div>
  )
}

/** The segmented control's parts, for a control built from other elements (radios in a form). */
export const segTrack = 'inline-flex h-8 gap-0.5 rounded-md bg-sunken p-0.5 shadow-[inset_0_0_0_1px_var(--line)]'
export const segItem =
  'group/seg inline-flex h-full items-center gap-1.5 rounded-inner px-2.5 text-label font-medium whitespace-nowrap text-text-muted transition-colors duration-[120ms] hover:text-text focus-ring aria-pressed:bg-surface aria-pressed:text-text aria-pressed:shadow-[var(--e1),0_0_0_1px_var(--line)] dark:aria-pressed:bg-raised aria-checked:bg-surface aria-checked:text-text aria-checked:shadow-[var(--e1),0_0_0_1px_var(--line)] dark:aria-checked:bg-raised data-[state=checked]:bg-surface data-[state=checked]:text-text data-[state=checked]:shadow-[var(--e1),0_0_0_1px_var(--line)] dark:data-[state=checked]:bg-raised [&_svg]:size-[15px]'
export const segCount = 'font-mono text-micro font-medium text-faint group-aria-pressed/seg:text-accent-text group-aria-checked/seg:text-accent-text'
