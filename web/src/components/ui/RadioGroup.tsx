import * as RR from '@radix-ui/react-radio-group'
import type { ReactNode } from 'react'
import { cn } from './cn'

/** RadioGroup is Radix's, named by its label; arrow keys move the choice. */
export function RadioGroup({ label, className = '', children, ...rest }: RR.RadioGroupProps & { label: string; children: ReactNode }) {
  return (
    <RR.Root aria-label={label} {...rest} className={cn('flex flex-wrap gap-2', className)}>
      {children}
    </RR.Root>
  )
}

/**
 * RadioChip is one choice as a pill: the control border at rest, the active tint with the brand text
 * and the accent line when chosen. The chip is the label, so clicking the words chooses it.
 */
export function RadioChip({ value, children, disabled }: { value: string; children: ReactNode; disabled?: boolean }) {
  return (
    <RR.Item
      value={value}
      disabled={disabled}
      className="h-8 rounded-full border border-input bg-card px-3 text-sm text-foreground hover:border-input-hover focus-ring data-[state=checked]:border-accent-line data-[state=checked]:bg-accent-soft data-[state=checked]:font-semibold data-[state=checked]:text-brand-strong disabled:cursor-not-allowed disabled:opacity-50"
    >
      {children}
    </RR.Item>
  )
}
