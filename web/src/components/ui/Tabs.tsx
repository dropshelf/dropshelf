import * as RTabs from '@radix-ui/react-tabs'
import type { ComponentProps } from 'react'
import { cn } from './cn'

/**
 * Tabs move between views of one page or panel (design-system.html, Tabs): free buttons with no
 * track, the current one a --press chip, the others plain text that fill lightly on hover. They are
 * Radix's, so the arrow keys move between them. A link that acts as a tab uses tabClass with
 * aria-current="page". Filters and settings values use Segmented instead.
 */
export const Root = RTabs.Root
export const Content = RTabs.Content

export const tabClass =
  'inline-flex h-8 items-center gap-1.5 rounded-md px-3 text-label font-medium whitespace-nowrap text-text-muted no-underline transition-colors duration-[120ms] hover:bg-hover hover:text-text focus-ring aria-[current=page]:bg-press aria-[current=page]:text-text aria-selected:bg-press aria-selected:text-text data-[state=active]:bg-press data-[state=active]:text-text [&_svg]:size-[15px]'
/** A count after a tab's label: mono and faint. */
export const tabCount = 'font-mono text-micro font-medium text-faint'

export function List({ className = '', ...rest }: ComponentProps<typeof RTabs.List>) {
  return <RTabs.List {...rest} className={cn('flex flex-wrap gap-1', className)} />
}

export function Trigger({ className = '', ...rest }: ComponentProps<typeof RTabs.Trigger>) {
  return <RTabs.Trigger {...rest} className={cn(tabClass, className)} />
}
