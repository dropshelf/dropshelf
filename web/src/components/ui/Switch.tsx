import * as RS from '@radix-ui/react-switch'
import { cn } from './cn'

/**
 * Switch is Radix's, named by aria-label because a switch is a button with no text of its own: the
 * words beside it are visible, but a button's accessible name comes from its contents or an ARIA
 * attribute, and the label around it is not enough.
 */
export default function Switch({ label, className = '', ...rest }: RS.SwitchProps & { label: string }) {
  return (
    <label className={cn('inline-flex items-center gap-2 text-sm', className)}>
      <RS.Root
        aria-label={label}
        {...rest}
        className="h-5 w-9 shrink-0 rounded-full border border-input bg-muted transition-colors duration-[120ms] focus-ring data-[state=checked]:border-primary data-[state=checked]:bg-primary disabled:cursor-not-allowed disabled:opacity-50"
      >
        <RS.Thumb className="block size-4 translate-x-px rounded-full bg-card shadow-sm transition-transform duration-[120ms] data-[state=checked]:translate-x-4 data-[state=checked]:bg-primary-foreground" />
      </RS.Root>
      {label}
    </label>
  )
}
