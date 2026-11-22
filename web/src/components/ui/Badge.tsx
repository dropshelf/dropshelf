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
 */
export default function Badge({ tone = 'neutral', icon, media = false, className = '', children }: { tone?: keyof typeof tones; icon?: ReactNode; media?: boolean; className?: string; children: ReactNode }) {
  return (
    <span
      className={cn(
        'inline-flex h-[22px] items-center gap-1.5 rounded-sm px-2 text-xs font-medium whitespace-nowrap [&_svg]:size-3',
        tones[tone],
        icon ? 'gap-[5px] pl-[7px]' : "before:size-1.5 before:shrink-0 before:rounded-full before:bg-current before:content-['']",
        media && 'bg-surface/90 shadow-e1 backdrop-blur-[8px]',
        media && tone === 'neutral' && 'text-text-muted',
        className,
      )}
    >
      {icon}
      {children}
    </span>
  )
}
