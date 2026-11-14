import type { ReactNode } from 'react'
import CopyButton from '../ui/CopyButton'

// The pieces every tab of the Connect dialog is built from: one kind of box for a line to paste, and
// a labelled row that holds a box or a choice.

/**
 * CommandBox is one line to paste: the text in mono on the subtle surface, wrapping so it is read
 * whole, and a filled Copy inside the box whose name says what it copies. A shell command shows a
 * muted $ that is not copied.
 */
export function CommandBox({ text, label, shell = false }: { text: string; label: string; shell?: boolean }) {
  return (
    <div className="flex min-w-0 items-center gap-3 rounded-card border bg-subtle py-2.5 pr-2.5 pl-3.5">
      <code className="min-w-0 flex-1 font-mono text-label leading-5 break-words">
        {shell && (
          <span aria-hidden="true" className="mr-2 text-muted-foreground select-none">
            $
          </span>
        )}
        <span>{text}</span>
      </code>
      <CopyButton text={text} label={label} variant="primary" short />
    </div>
  )
}

/**
 * Row is one labelled line of a tab: a short label in a 72px column, then a box, a choice, or a note
 * under the box above it (with no label).
 */
export function Row({ label, children }: { label?: string; children: ReactNode }) {
  return (
    <div className="grid grid-cols-[72px_minmax(0,1fr)] items-center gap-3">
      <span className="text-label font-semibold">{label}</span>
      <div className="min-w-0">{children}</div>
    </div>
  )
}

/** Note is the muted line under a box: what to click, or what to set, in as few words as it takes. */
export function Note({ children }: { children: ReactNode }) {
  return <p className="text-label text-muted-foreground">{children}</p>
}

export const code = 'rounded-sm bg-muted px-1 font-mono text-xs'

export const link = 'font-semibold text-brand underline underline-offset-[3px]'

/** select is the dropdown of a Row: the field's border, 8px, filling its column. */
export const select = 'h-9 w-full cursor-pointer rounded-md border border-input bg-card pr-8 pl-3 text-sm font-medium hover:border-input-hover outline-none focus:border-ring'
