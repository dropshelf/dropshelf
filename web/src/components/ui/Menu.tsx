import * as DM from '@radix-ui/react-dropdown-menu'
import { Check, ChevronRight } from 'lucide-react'
import type { ComponentProps } from 'react'
import { cn } from './cn'

/**
 * Menu is Radix's dropdown menu with the design's classes: the open surface on --popover with
 * radius-card and shadow-lg, its items radius-md inside the 4px padding, hover and keyboard focus
 * highlighted the same way (Radix sets data-highlighted for both), a 120ms fade, Escape and outside
 * click to close.
 */
export const Root = DM.Root
export const Trigger = DM.Trigger
export const Group = DM.Group
export const RadioGroup = DM.RadioGroup
export const Sub = DM.Sub

const item =
  'flex w-full cursor-default items-center gap-2 rounded-md px-2 py-1.5 text-sm outline-none select-none data-[highlighted]:bg-muted dark:data-[highlighted]:bg-pressed data-[disabled]:pointer-events-none data-[disabled]:text-muted-foreground'

export function Content({ className = '', ...rest }: ComponentProps<typeof DM.Content>) {
  return (
    <DM.Portal>
      <DM.Content
        sideOffset={4}
        collisionPadding={8}
        {...rest}
        className={cn('z-50 min-w-44 rounded-card border bg-popover p-1 text-popover-foreground shadow-lg data-[state=closed]:animate-out data-[state=closed]:fade-out data-[state=open]:animate-in data-[state=open]:fade-in', className)}
      />
    </DM.Portal>
  )
}

export function Item({ className = '', ...rest }: ComponentProps<typeof DM.Item>) {
  return <DM.Item {...rest} className={cn(item, className)} />
}

/** SubTrigger opens a submenu beside the menu, on hover, a click or the right arrow key. */
export function SubTrigger({ className = '', children, ...rest }: ComponentProps<typeof DM.SubTrigger>) {
  return (
    <DM.SubTrigger {...rest} className={cn(item, 'data-[state=open]:bg-muted', className)}>
      {children}
      <ChevronRight aria-hidden="true" className="ml-auto size-4 text-muted-foreground" />
    </DM.SubTrigger>
  )
}

export function SubContent({ className = '', ...rest }: ComponentProps<typeof DM.SubContent>) {
  return (
    <DM.Portal>
      <DM.SubContent
        sideOffset={4}
        collisionPadding={8}
        {...rest}
        className={cn('z-50 min-w-36 rounded-card border bg-popover p-1 text-popover-foreground shadow-lg data-[state=closed]:animate-out data-[state=closed]:fade-out data-[state=open]:animate-in data-[state=open]:fade-in', className)}
      />
    </DM.Portal>
  )
}

export function Separator({ className = '', ...rest }: ComponentProps<typeof DM.Separator>) {
  return <DM.Separator {...rest} className={cn('my-1 h-px bg-border', className)} />
}

export function Label({ className = '', ...rest }: ComponentProps<typeof DM.Label>) {
  return <DM.Label {...rest} className={cn('px-2 py-1.5 text-xs font-semibold text-muted-foreground', className)} />
}

export function RadioItem({ className = '', children, ...rest }: ComponentProps<typeof DM.RadioItem>) {
  return (
    <DM.RadioItem {...rest} className={cn(item, 'pl-7', className)}>
      <DM.ItemIndicator className="absolute left-2">
        <Check className="size-3.5" aria-hidden="true" />
      </DM.ItemIndicator>
      {children}
    </DM.RadioItem>
  )
}

export function CheckboxItem({ className = '', children, ...rest }: ComponentProps<typeof DM.CheckboxItem>) {
  return (
    <DM.CheckboxItem {...rest} className={cn(item, 'pl-7', className)}>
      <DM.ItemIndicator className="absolute left-2">
        <Check className="size-3.5" aria-hidden="true" />
      </DM.ItemIndicator>
      {children}
    </DM.CheckboxItem>
  )
}
