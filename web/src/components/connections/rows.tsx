import type { HTMLAttributes, ReactNode } from 'react'
import { titleCountName } from '../../lib/format'
import { cn } from '../ui/cn'
import TitleCount from '../ui/TitleCount'

// Under 640px of page the columns fold into line 3 of the name cell and the row's button stays at
// its right, so a phone never scrolls a table sideways (the drop list's rows do the same at 720px).
const wide = '@max-[639px]:hidden'
const narrow = 'hidden @max-[639px]:flex'
const sub = 'mt-0.5 flex-wrap items-center gap-x-2 gap-y-0.5 text-xs text-muted-foreground'
/** Dot parts two facts on one line. */
export function Dot() {
  return <span aria-hidden="true">·</span>
}

/** SectionHead is one list's heading: its title and count, an optional line, and its actions at the right. */
export function SectionHead({ id, title, count, line, children }: { id: string; title: string; count: number; line?: string; children?: ReactNode }) {
  return (
    <div className="mb-3 flex min-h-7 flex-wrap items-end justify-between gap-x-4 gap-y-2">
      <div className="min-w-0">
        <h2 id={id} aria-label={titleCountName(title, count)} className="text-base font-semibold">
          <TitleCount title={title} count={count} />
        </h2>
        {line && <p className="text-label text-muted-foreground">{line}</p>}
      </div>
      <div className="flex flex-wrap gap-2 empty:hidden">{children}</div>
    </div>
  )
}

/**
 * Rows is one list of the Connections page: the drop list's card and header, folding into the name
 * cell under 640px. Every list has the same four columns at the same widths, so the three line up.
 */
export function Rows({ labelledBy, first, second, last, children }: { labelledBy: string; first: string; second: string; last: string; children: ReactNode }) {
  return (
    <div className="@container overflow-hidden rounded-card border bg-card">
      <table aria-labelledby={labelledBy} className="w-full table-fixed text-left text-sm">
        <thead className={wide}>
          <tr className="h-9 border-b bg-subtle text-xs font-semibold text-muted-foreground">
            <th scope="col" className="px-4 font-semibold">{first}</th>
            <th scope="col" className="w-[150px] px-2 font-semibold">{second}</th>
            <th scope="col" className="w-[210px] px-2 font-semibold">{last}</th>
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
  line2,
  second,
  secondNarrow,
  ends,
  endsNarrow,
  children,
  ...rest
}: {
  label: string
  mono?: boolean
  fresh?: boolean
  line2: ReactNode
  second: ReactNode
  secondNarrow?: ReactNode
  ends: ReactNode
  endsNarrow?: ReactNode
  children: ReactNode
} & HTMLAttributes<HTMLTableRowElement>) {
  return (
    <tr aria-label={label} className={cn('h-16 border-t first:border-t-0 transition-colors duration-[120ms] hover:bg-subtle', fresh && 'bg-accent-soft hover:bg-accent-soft')} {...rest}>
      <td className="min-w-0 px-4 py-2.5 align-middle">
        <span className="flex flex-wrap items-center gap-x-2 gap-y-1">
          <span className={cn('font-semibold break-words', mono && 'font-mono')}>{label}</span>
          {fresh && <span className="inline-flex h-[22px] items-center rounded-full border border-accent-line bg-accent-soft px-2 text-xs font-semibold text-brand">New</span>}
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
      </td>
      <td className={cn('truncate px-2 text-label whitespace-nowrap text-muted-foreground', wide)}>{second}</td>
      <td className={cn('px-2 text-label whitespace-nowrap text-muted-foreground', wide)}>{ends}</td>
      <td className="w-[148px] pr-4 pl-2 text-right align-middle @max-[639px]:w-[140px]">{children}</td>
    </tr>
  )
}
