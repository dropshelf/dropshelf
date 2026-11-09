import type { ReactNode } from 'react'
import { cn } from './cn'

/**
 * Divider is the one mark between a title and its count: a 1px vertical line in --input (--border
 * is too faint on a small dark heading), a little shorter than the text, never a dot (design-system.md, Writing: a title and its count). It is drawn,
 * not typed, so it reads the same in every font and is silent to screen readers.
 */
export function Divider({ className }: { className?: string }) {
  return <span aria-hidden="true" className={cn('inline-block h-[0.9em] w-px shrink-0 self-center bg-input', className)} />
}

/**
 * TitleCount is a title, the divider and its count, "Drops | 12", inline, for a heading or a tooltip.
 * The count is in Geist Mono with tabular figures, in --muted-foreground; a tooltip passes its own
 * colours, with ! since cn does not merge classes. Screen readers hear "Drops, 12": the caller's
 * heading gets that as its name with titleCountName (lib/format), since the drawn divider says nothing.
 */
export default function TitleCount({ title, count, className, countClassName, dividerClassName }: { title: ReactNode; count: number; className?: string; countClassName?: string; dividerClassName?: string }) {
  return (
    <span className={cn('inline-flex items-center gap-2', className)}>
      {title}
      <Divider className={dividerClassName} />
      <span className={cn('font-mono font-medium tabular-nums text-muted-foreground', countClassName)}>{count.toLocaleString('en-GB')}</span>
    </span>
  )
}
