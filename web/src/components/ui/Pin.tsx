import type { ButtonHTMLAttributes, ReactNode, Ref } from 'react'
import { cn } from './cn'
import { pinClass, type PinSize, type PinState } from './pinClass'

/** Pin is the shape as a picture: a static mark with its own name. */
export function Pin({ label, state = 'open', size = 'md', children, className }: { label: string; state?: PinState; size?: PinSize; children: ReactNode; className?: string }) {
  return (
    <span role="img" aria-label={label} className={cn(pinClass({ state, size }), className)}>
      <span aria-hidden="true">{children}</span>
    </span>
  )
}

/** PinButton is the shape as a button, named by its aria-label; the face is hidden from screen readers. */
export function PinButton({ state = 'open', size = 'md', children, className, ref, ...rest }: ButtonHTMLAttributes<HTMLButtonElement> & { state?: PinState; size?: PinSize; ref?: Ref<HTMLButtonElement> }) {
  return (
    <button ref={ref} type="button" {...rest} className={cn(pinClass({ state, size }), 'cursor-pointer focus-visible:outline-2 focus-visible:outline-offset-4 focus-visible:outline-ring', className)}>
      <span aria-hidden="true">{children}</span>
    </button>
  )
}
