import type { ReactNode } from 'react'
import CopyButton from '../ui/CopyButton'
import { control } from '../ui/Input'

// The pieces every tab of the Connect dialog is built from: one kind of box for a line to paste, and
// a labelled row that holds a box or a choice (design-system.html, Code line and Dialog).

/**
 * CommandBox is one line to paste (v2's code line, wrapping): the text in mono on the sunken fill,
 * wrapping so it is read whole, and a small primary Copy inside the box whose name says what it
 * copies. A shell command starts with a faint $ that is not copied.
 */
export function CommandBox({ text, label, shell = false }: { text: string; label: string; shell?: boolean }) {
  return (
    <div className="flex min-h-10 min-w-0 items-center gap-2 rounded-md bg-sunken py-2 pr-1.5 pl-3 shadow-[inset_0_0_0_1px_var(--line)]">
      <code className="min-w-0 flex-1 font-mono text-xs leading-[18px] [overflow-wrap:anywhere]">
        {shell && (
          <span aria-hidden="true" className="mr-2 text-faint select-none">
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
 * Row is one labelled line of a tab: a short label in a 64px column, then a box, a choice, or a note
 * under the box above it (with no label).
 */
export function Row({ label, children }: { label?: string; children: ReactNode }) {
  return (
    <div className="grid grid-cols-[64px_minmax(0,1fr)] items-center gap-3">
      <span className="text-label font-semibold">{label}</span>
      <div className="min-w-0">{children}</div>
    </div>
  )
}

/** Note is the muted line under a box: what to click, or what to set, in as few words as it takes. */
export function Note({ children }: { children: ReactNode }) {
  return <p className="text-label text-text-muted">{children}</p>
}

export const code = 'rounded-sm bg-sunken px-[5px] py-px font-mono text-xs font-medium text-text'
/** fastest is the green mark on the agent's way in, the dialog's CLI tab and the first-drop card (design-system.html, Status: .fast). */
export const fastest = 'inline-flex h-[18px] items-center gap-[3px] rounded-sm bg-success-soft px-1.5 text-[11px] leading-none font-semibold text-success [&_svg]:size-[11px]!'

export const link = 'font-semibold text-accent-text underline underline-offset-[3px] focus-ring rounded-sm'

/** select is the dropdown of a Row: v2's field, 32px, filling its column. */
export const select = `${control} h-8 w-full cursor-pointer pr-8 pl-2.5 text-label`
