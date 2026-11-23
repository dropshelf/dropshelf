import type { HTMLAttributes, ReactNode } from 'react'
import { titleCountName } from '../../lib/format'
import { cn } from '../ui/cn'
import Badge from '../ui/Badge'
import TitleCount from '../ui/TitleCount'

// Under 640px of page the columns fold into line 3 of the name cell and the row's button stays at
// its right, so a phone never scrolls a table sideways (the drop list's rows do the same at 720px).
const wide = '@max-[639px]:hidden'
const narrow = 'hidden @max-[639px]:flex'
const sub = 'flex-wrap items-center gap-x-2 gap-y-0.5 text-xs text-text-muted'
/** emptyRow is a list's one quiet line when it has nothing in it, in the rows' own frame. */
export const emptyRow = 'rounded-card px-3.5 py-[22px] text-center text-label text-text-muted shadow-[0_0_0_1px_var(--line)]'

/** Dot parts two facts on one line. */
export function Dot() {
  return <span aria-hidden="true">·</span>
}

/**
 * SectionHead is one list's heading (design-system.html, Lists and tables): its title and its count
 * in faint mono, its actions at the right, and an optional line under it in the meta size.
 */
export function SectionHead({ id, title, count, line, children }: { id: string; title: string; count: number; line?: string; children?: ReactNode }) {
  return (
    <div className="mb-3">
      <div className="flex min-h-7 flex-wrap items-center gap-x-2.5 gap-y-2">
        <h2 id={id} aria-label={titleCountName(title, count)} className="min-w-0 flex-1 text-base font-semibold tracking-[-.008em]">
          <TitleCount title={title} count={count} countClassName="text-xs" />
        </h2>
        <div className="flex flex-wrap gap-1.5 empty:hidden">{children}</div>
      </div>
      {line && <p className="mt-0.5 text-xs text-text-muted">{line}</p>}
    </div>
  )
}

/**
 * Tile is a row's 36px mark: a server's first letter, a terminal or a key on the sunken fill, or
 * an agent's sparkles in iris.
 */
export function Tile({ ai = false, children }: { ai?: boolean; children: ReactNode }) {
  return (
    <span
      aria-hidden="true"
      className={cn(
        'grid size-9 shrink-0 place-items-center rounded-md text-label leading-none font-bold [&_svg]:size-[17px]',
        ai ? 'bg-ai-soft text-ai' : 'bg-sunken text-text shadow-[inset_0_0_0_1px_var(--line)]',
      )}
    >
      {children}
    </span>
  )
}

/**
 * Rows is one list of the Connections page: v2's rows in a rounded group with a hairline, under a
 * quiet header, folding into the name cell under 640px. Every list has the same four columns at the
 * same widths, so the three line up.
 */
export function Rows({ labelledBy, first, second, last, children }: { labelledBy: string; first: string; second: string; last: string; children: ReactNode }) {
  return (
    <div className="@container overflow-hidden rounded-card bg-surface shadow-[0_0_0_1px_var(--line)]">
      <table aria-labelledby={labelledBy} className="w-full table-fixed text-left text-label">
        <thead className={wide}>
          <tr className="h-8 text-xs font-medium text-text-muted shadow-[inset_0_-1px_0_var(--line)]">
            <th scope="col" className="pr-2 pl-[64px] font-medium">{first}</th>
            <th scope="col" className="w-[150px] px-2 font-medium">{second}</th>
            <th scope="col" className="w-[210px] px-2 font-medium">{last}</th>
            <th scope="col" className="w-[148px] pr-4">
              <span className="sr-only">Actions</span>
            </th>
          </tr>
        </thead>
        <tbody>{children}</tbody>
      </table>
    </div>
  )
}

/**
 * Row is one two-line row: the name, then what tells it apart, with two columns and the row's one
 * action at 28px as its children. Under 640px the two columns join the name cell as line 3.
 */
export function Row({
  label,
  mono = false,
  fresh = false,
  tile,
  line2,
  second,
  secondNarrow,
  ends,
  endsNarrow,
  onOpen,
  children,
  ...rest
}: {
  label: string
  mono?: boolean
  fresh?: boolean
  tile?: ReactNode
  line2: ReactNode
  second: ReactNode
  secondNarrow?: ReactNode
  ends: ReactNode
  endsNarrow?: ReactNode
  /** onOpen makes the name a button that opens the row's details in a dialog; its hit area covers the
   * whole row, so a control in the row lifts itself above it (relative z-[1]). */
  onOpen?: () => void
  children: ReactNode
} & HTMLAttributes<HTMLTableRowElement>) {
  const name = cn('font-medium break-words', mono && 'font-mono text-[12.5px]')
  return (
    <tr aria-label={label} className={cn(onOpen && 'relative', 'h-[60px] border-t border-line first:border-t-0 transition-colors duration-[120ms] hover:bg-hover', fresh && 'bg-accent-soft hover:bg-accent-soft')} {...rest}>
      <td className="min-w-0 py-3 pr-2 pl-3.5 align-middle">
        <span className="flex min-w-0 items-center gap-3.5">
          {tile}
          <span className="grid min-w-0 flex-1 gap-px">
            <span className="flex flex-wrap items-center gap-x-2 gap-y-1">
              {onOpen ? (
                // The button's ::after spans the row, so a click anywhere on it opens the details; the
                // row's own button sits above it.
                <button type="button" aria-haspopup="dialog" onClick={onOpen} className={cn(name, "text-left outline-none after:absolute after:inset-0 after:content-[''] focus-visible:after:outline-2 focus-visible:after:-outline-offset-2 focus-visible:after:outline-focus")}>
                  {label}
                </button>
              ) : (
                <span className={name}>{label}</span>
              )}
              {fresh && <Badge tone="accent">New</Badge>}
            </span>
            <span className={cn('flex min-w-0', sub)}>{line2}</span>
            <span className={cn(narrow, sub)}>
              {secondNarrow !== null && (
                <>
                  <span>{secondNarrow ?? second}</span>
                  <Dot />
                </>
              )}
              <span className="whitespace-nowrap">{endsNarrow ?? ends}</span>
            </span>
          </span>
        </span>
      </td>
      <td className={cn('truncate px-2 text-xs whitespace-nowrap text-text-muted', wide)}>{second}</td>
      <td className={cn('px-2 text-xs whitespace-nowrap text-text-muted', wide)}>{ends}</td>
      <td className="w-[148px] pr-3.5 pl-2 text-right align-middle @max-[639px]:w-[140px]">{children}</td>
    </tr>
  )
}
