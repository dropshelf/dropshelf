import { Loader2 } from 'lucide-react'
import type { ButtonHTMLAttributes, Ref } from 'react'
import { buttonClass, type ButtonSize, type ButtonVariant } from './buttonClass'
import { cn } from './cn'

export type ButtonProps = ButtonHTMLAttributes<HTMLButtonElement> & {
  ref?: Ref<HTMLButtonElement>
  variant?: ButtonVariant
  size?: ButtonSize
  /** loading disables the button and shows a spinner beside its label, which keeps its width. */
  loading?: boolean
}

/**
 * Button is the dashboard's button, styled by buttonClass, which links that look like one share. type defaults to button and is
 * spread over afterwards, so a caller inside a form asks for type="submit" explicitly rather than
 * getting a submit by accident from HTML's own default.
 */
export default function Button({ variant = 'primary', size = 'md', loading = false, className = '', children, disabled, ...rest }: ButtonProps) {
  return (
    <button
      type="button"
      {...rest}
      disabled={disabled || loading}
      aria-busy={loading || undefined}
      className={cn(buttonClass({ variant, size }), className)}
    >
      {/* The spinner sits over an invisible label, so the button keeps its width while it waits. */}
      {loading && <Loader2 aria-hidden="true" className="absolute animate-spin motion-reduce:animate-none" />}
      <span className={cn('inline-flex items-center gap-[inherit]', loading && 'invisible')}>{children}</span>
    </button>
  )
}
