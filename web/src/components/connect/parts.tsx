import type { ReactNode } from 'react'
import { cn } from '../ui/cn'
import CopyButton from '../ui/CopyButton'

// The pieces both setups in the Connect dialog are built from: a numbered step, and a line to paste
// with a copy button.

/**
 * Command is one line to paste, with a copy button that names what it copies. A terminal command
 * stays on one line and scrolls; wrap is for a sentence, which is read whole before it is pasted.
 */
export function Command({ text, label, wrap = false, icon = false }: { text: string; label: string; wrap?: boolean; icon?: boolean }) {
  return (
    <div className="flex flex-wrap items-start gap-2">
      <pre className={cn('min-w-0 flex-1 rounded-md bg-code px-3 py-2 font-mono text-xs leading-5 text-code-fg', wrap ? 'whitespace-pre-wrap break-words' : 'overflow-x-auto')}>
        <code>{text}</code>
      </pre>
      <CopyButton text={text} label={label} icon={icon} />
    </div>
  )
}

export function Step({ n, children }: { n: number; children: ReactNode }) {
  return (
    <li className="flex gap-3">
      <span aria-hidden="true" className="grid size-6 shrink-0 place-items-center rounded-full bg-primary text-xs font-bold text-primary-foreground">
        {n}
      </span>
      <div className="min-w-0 flex-1 space-y-2 text-sm">{children}</div>
    </li>
  )
}

export const code = 'rounded-sm bg-muted px-1 font-mono text-xs'
