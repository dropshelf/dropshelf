import * as RT from '@radix-ui/react-tooltip'
import type { ReactNode } from 'react'

export const TooltipProvider = RT.Provider

/**
 * Tooltip wraps one element with a short label: dark on light, light on dark (the inverse tokens), a
 * 120ms fade, never the only place an instruction lives. The child has to accept a ref and props,
 * as every button and link does.
 */
export default function Tooltip({ label, side = 'top', open, children }: { label: ReactNode; side?: 'top' | 'right' | 'bottom' | 'left'; open?: boolean; children: ReactNode }) {
  return (
    <RT.Root delayDuration={300} open={open}>
      <RT.Trigger asChild>{children}</RT.Trigger>
      <RT.Portal>
        <RT.Content
          side={side}
          sideOffset={6}
          className="z-[70] inline-flex items-center gap-2 rounded-sm bg-inverse px-2 py-1 text-xs font-medium whitespace-nowrap text-inverse-text data-[state=closed]:animate-out data-[state=closed]:fade-out data-[state=delayed-open]:animate-in data-[state=delayed-open]:fade-in"
        >
          {label}
        </RT.Content>
      </RT.Portal>
    </RT.Root>
  )
}
