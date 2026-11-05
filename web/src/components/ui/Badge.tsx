import type { ReactNode } from 'react'
import { cn } from './cn'

const tones = {
  neutral: 'border-border bg-card text-muted-foreground',
  warning: 'border-warning-line bg-warning-soft text-warning',
  danger: 'border-danger-line bg-danger-soft text-danger',
  success: 'border-success-line bg-success-soft text-success',
}

/**
 * Badge is the 22px pill the card and the list use for a state: a word or two in sentence case with
 * an optional 13px icon. The tone reinforces the words and never replaces them.
 */
export default function Badge({ tone = 'neutral', icon, className = '', children }: { tone?: keyof typeof tones; icon?: ReactNode; className?: string; children: ReactNode }) {
  return (
    <span className={cn('inline-flex h-[22px] items-center gap-1 rounded-full border px-2 text-xs font-semibold whitespace-nowrap [&_svg]:size-[13px]', tones[tone], className)}>
      {icon}
      {children}
    </span>
  )
}
