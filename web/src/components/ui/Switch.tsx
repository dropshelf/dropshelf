import * as RS from '@radix-ui/react-switch'
import { cn } from './cn'

/**
 * Switch is Radix's, named by aria-label because a switch is a button with no text of its own: the
 * words beside it are visible, but a button's accessible name comes from its contents or an ARIA
 * attribute, and the label around it is not enough.
 */
export default function Switch({ label, className = '', ...rest }: RS.SwitchProps & { label: string }) {
  return (
    <label className={cn('inline-flex items-center gap-2 text-label', className)}>
      <RS.Root
        aria-label={label}
        {...rest}
        className="h-[18px] w-8 shrink-0 rounded-full bg-line-strong p-0.5 transition-colors duration-[120ms] focus-ring data-[state=checked]:bg-accent disabled:cursor-not-allowed disabled:opacity-50"
      >
        <RS.Thumb className="block size-3.5 rounded-full bg-white shadow-e1 transition-transform duration-200 ease-[cubic-bezier(.2,.8,.2,1)] data-[state=checked]:translate-x-3.5" />
      </RS.Root>
      {label}
    </label>
  )
}
