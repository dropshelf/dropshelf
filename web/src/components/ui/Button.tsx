import { Loader2 } from 'lucide-react'
import type { ButtonHTMLAttributes, Ref } from 'react'
import { cn } from './cn'

// The design system's button styles: primary is the teal fill (teal-800 light, teal-500 dark, so
// the label passes AA), secondary a neutral fill with a border (design system 1.15.0: quieter than
// primary, and the border and full-strength text keep it apart from a disabled button), outline a
// visible border on the card surface, ghost nothing until hovered, danger #AA2020 with white text in both themes. Disabled is
// the low-emphasis neutral with no hover response.
const variants = {
  primary: 'bg-primary text-primary-foreground hover:bg-primary-hover active:bg-primary-hover disabled:bg-muted disabled:text-muted-foreground',
  secondary: 'border border-secondary-line bg-secondary text-foreground hover:border-input hover:bg-pressed active:border-input-hover active:bg-pressed disabled:border-border disabled:bg-muted disabled:text-muted-foreground disabled:hover:bg-muted',
  outline: 'border border-input bg-card text-foreground hover:bg-subtle hover:border-input-hover active:bg-pressed disabled:border-border disabled:text-muted-foreground disabled:hover:bg-card',
  ghost: 'text-foreground hover:bg-muted active:bg-pressed disabled:text-muted-foreground disabled:hover:bg-transparent',
  danger: 'bg-[#AA2020] text-white hover:bg-[#8E1B1B] active:bg-[#8E1B1B] disabled:bg-muted disabled:text-muted-foreground',
}

const sizes = {
  sm: 'h-7 px-2.5 text-label gap-1.5 [&_svg]:size-3.5',
  md: 'h-9 px-3 text-sm gap-2 [&_svg]:size-4',
  icon: 'size-9 text-sm [&_svg]:size-4',
}

export type ButtonProps = ButtonHTMLAttributes<HTMLButtonElement> & {
  ref?: Ref<HTMLButtonElement>
  variant?: keyof typeof variants
  size?: keyof typeof sizes
  /** loading disables the button and shows a spinner beside its label, which keeps its width. */
  loading?: boolean
}

/**
 * Button is the one place the dashboard's button styling lives. type defaults to button and is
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
      className={cn(
        'relative inline-flex shrink-0 items-center justify-center rounded-sm font-medium whitespace-nowrap transition-colors duration-[120ms] focus-ring disabled:cursor-not-allowed',
        variants[variant],
        sizes[size],
        className,
      )}
    >
      {/* The spinner sits over an invisible label, so the button keeps its width while it waits. */}
      {loading && <Loader2 aria-hidden="true" className="absolute animate-spin motion-reduce:animate-none" />}
      <span className={cn('inline-flex items-center gap-[inherit]', loading && 'invisible')}>{children}</span>
    </button>
  )
}
