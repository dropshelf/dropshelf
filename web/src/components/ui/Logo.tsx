import { cn } from './cn'

/**
 * LogoMark is the product's mark, R4 the solid tile (design/components/logo.md): a tile in
 * --logo-tile with a shelf knocked out in --logo-shelf and a drop above it in --logo-drop, on a
 * 24-unit grid, so every size and both themes are the same drawing. It is decoration: whatever holds
 * it names it. Inside a link, the drop lands on the shelf when the link is hovered or focused
 * (index.css, logo-land), and never with reduced motion.
 */
export function LogoMark({ size = 32, className = '' }: { size?: number; className?: string }) {
  return (
    <svg aria-hidden="true" viewBox="0 0 24 24" width={size} height={size} className={cn('logo block shrink-0 overflow-visible', className)}>
      <rect x="2" y="2" width="20" height="20" rx="6" fill="var(--logo-tile)" />
      <path d="M7.5 16h9" stroke="var(--logo-shelf)" strokeWidth="2" strokeLinecap="round" />
      <circle className="logo-drop" cx="12" cy="10.5" r="3" fill="var(--logo-drop)" />
    </svg>
  )
}

/** Wordmark is the product's name as a logotype: lowercase, Instrument Sans at 650, tight. Always beside the mark. */
export function Wordmark({ className = '' }: { className?: string }) {
  return <span className={cn('font-[650] leading-none tracking-[-0.03em]', className)}>dropshelf</span>
}
