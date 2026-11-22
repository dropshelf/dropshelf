import * as RC from '@radix-ui/react-checkbox'
import { Check, Minus } from 'lucide-react'
import { cn } from './cn'

/**
 * Checkbox is Radix's, named by its label: a 16px box with the control border, the primary fill when
 * checked, the focus ring, and a visible label beside it unless the caller hides it (a row's "Select
 * design-system", where the name is for screen readers and the box stands alone).
 */
export default function Checkbox({
  label,
  hideLabel,
  className = '',
  ...rest
}: RC.CheckboxProps & { label: string; hideLabel?: boolean }) {
  return (
    <label className={cn('inline-flex items-center gap-2 text-sm', className)}>
      <RC.Root
        aria-label={hideLabel ? label : undefined}
        {...rest}
        className="grid size-4 shrink-0 place-items-center rounded-xs border border-line-field bg-surface hover:border-text-muted focus-ring data-[state=checked]:border-primary data-[state=checked]:bg-primary data-[state=checked]:text-primary-foreground data-[state=indeterminate]:border-primary data-[state=indeterminate]:bg-primary data-[state=indeterminate]:text-primary-foreground disabled:cursor-not-allowed disabled:opacity-50"
      >
        <RC.Indicator>{rest.checked === 'indeterminate' ? <Minus className="size-3" aria-hidden="true" /> : <Check className="size-3" aria-hidden="true" />}</RC.Indicator>
      </RC.Root>
      {!hideLabel && <span>{label}</span>}
    </label>
  )
}
