import type { ReactNode } from 'react'
import { cn } from './cn'

const tones = {
  neutral: 'bg-sunken text-text-muted',
  accent: 'bg-accent-soft text-accent-text',
  warning: 'bg-warning-soft text-warning',
  danger: 'bg-danger-soft text-danger',
  success: 'bg-success-soft text-success',
  ai: 'bg-ai-soft text-ai',
}

/**
 * Badge is v2's status (design-system.html, Status): a dot and a word on a soft fill, with no border.
 * When an icon says it better (days left), the icon replaces the dot. On a picture, media gives it a
 * frosted surface. The tone reinforces the words and never replaces them.
 *
 * A badge that is a button (a draft opens Versions, days left open Stays online) sits in a
 * group/pill button and says so on hover: the hover fill laid over its tone, and on a picture the
 * lift from e1 to e2 a card takes, both in 120ms.
 */
export default function Badge({
  tone = 'neutral',
  icon,
  media = false,
  hoverable = false,
  className = '',
  children,
}: {
  tone?: keyof typeof tones
  icon?: ReactNode
  media?: boolean
  hoverable?: boolean
  className?: string
  children: ReactNode
}) {
  return (
    <span
      className={cn(
        'inline-flex h-[22px] items-center gap-1.5 rounded-sm px-2 text-xs font-medium whitespace-nowrap [&_svg]:size-3',
        tones[tone],
        icon ? 'gap-[5px] pl-[7px]' : "before:size-1.5 before:shrink-0 before:rounded-full before:bg-current before:content-['']",
        media && 'bg-surface/90 shadow-e1 backdrop-blur-[8px]',
        media && tone === 'neutral' && 'text-text-muted',
        hoverable && 'transition-[box-shadow] duration-[120ms] group-hover/pill:bg-[image:linear-gradient(var(--hover),var(--hover))] motion-reduce:transition-none',
        hoverable && media && 'group-hover/pill:shadow-e2',
        className,
      )}
    >
      {icon}
      {children}
    </span>
  )
}
