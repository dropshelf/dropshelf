import { cn } from './cn'

// The v2 buttons (design-system.html, Buttons): primary is the teal fill with a 1px top highlight,
// secondary the surface with a hairline ring, ghost muted text until hovered, danger the soft red
// that fills on hover, ai the iris pair for agent actions only. outline is secondary's old name.
// Disabled is the sunken fill with faint text and no shadow, in every kind.
const disabled = 'disabled:bg-sunken disabled:text-faint disabled:shadow-none disabled:hover:bg-sunken'
const variants = {
  primary: `bg-accent text-accent-fg shadow-[inset_0_1px_0_rgba(255,255,255,.12),var(--e1)] hover:bg-accent-hover ${disabled}`,
  secondary: `bg-surface text-text shadow-[inset_0_0_0_1px_var(--line-strong),var(--e1)] hover:bg-hover active:bg-press ${disabled}`,
  outline: `bg-surface text-text shadow-[inset_0_0_0_1px_var(--line-strong),var(--e1)] hover:bg-hover active:bg-press ${disabled}`,
  ghost: 'bg-transparent text-text-muted hover:bg-hover hover:text-text active:bg-press disabled:text-faint disabled:hover:bg-transparent',
  danger: `bg-danger-soft text-danger hover:bg-danger hover:text-white active:bg-danger dark:hover:text-[#1B0705] ${disabled}`,
  ai: `bg-ai-soft text-ai hover:shadow-[inset_0_0_0_1px_color-mix(in_srgb,var(--ai)_40%,transparent)] ${disabled}`,
}

const sizes = {
  sm: 'h-7 px-2.5 text-label gap-1.5 [&_svg]:size-3.5',
  md: 'h-8 px-3 text-label gap-1.5 [&_svg]:size-4',
  lg: 'h-10 px-4 text-sm gap-2 [&_svg]:size-4',
  icon: 'size-8 text-label [&_svg]:size-4',
  // A small icon-only button inside a row, a panel or beside a compact field.
  'icon-sm': 'size-7 text-label [&_svg]:size-3.5',
}

export type ButtonVariant = keyof typeof variants
export type ButtonSize = keyof typeof sizes

/**
 * buttonClass is the same styling for an element that cannot be a button: a link that leaves the
 * app, such as Sign in, which has to be a real link so the browser can follow it.
 */
export function buttonClass({ variant = 'primary', size = 'md' }: { variant?: ButtonVariant; size?: ButtonSize } = {}) {
  return cn(
    'relative inline-flex shrink-0 items-center justify-center rounded-md font-medium whitespace-nowrap transition-[background-color,color,box-shadow] duration-[120ms] focus-ring disabled:cursor-not-allowed',
    variants[variant],
    sizes[size],
  )
}
