import * as RTabs from '@radix-ui/react-tabs'
import type { ComponentProps } from 'react'
import { cn } from './cn'

/**
 * Tabs are Radix's: a tablist whose arrow keys move between tabs, a visible active indicator (a 2px
 * brand line under the active tab) and a fixed width per tab so nothing shifts when the choice does.
 */
export const Root = RTabs.Root
export const Content = RTabs.Content

export function List({ className = '', ...rest }: ComponentProps<typeof RTabs.List>) {
  return <RTabs.List {...rest} className={cn('flex gap-1 border-b px-2', className)} />
}

export function Trigger({ className = '', ...rest }: ComponentProps<typeof RTabs.Trigger>) {
  return (
    <RTabs.Trigger
      {...rest}
      className={cn(
        '-mb-px h-10 border-b-2 border-transparent px-3 text-sm font-medium text-muted-foreground hover:text-foreground focus-ring data-[state=active]:border-brand data-[state=active]:text-foreground',
        className,
      )}
    />
  )
}
