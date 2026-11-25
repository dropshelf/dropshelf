import { ChevronDown, ChevronUp } from 'lucide-react'
import { useRef, type KeyboardEvent } from 'react'
import type { Drop, User } from '../../api/types'
import { inField } from '../../hooks/useKey'
import { direction, type SortKey } from '../../lib/sort'
import type { PageKey } from '../shell/pages'
import Checkbox from '../ui/Checkbox'
import { cn } from '../ui/cn'
import { columnsFor, type Column } from './columns'
import DropRow from './DropRow'
import type { CardState, OpenWhere } from './state'

export type Sort = { key: SortKey; desc: boolean }

const headers: Record<Column, { label: string; sort?: SortKey; hidden?: boolean }> = {
  select: { label: 'Select all shown' },
  picture: { label: 'Picture', hidden: true },
  name: { label: 'Name', sort: 'name' },
  owner: { label: 'Owner' },
  updated: { label: 'Updated', sort: 'updated' },
  expires: { label: 'Stays online', sort: 'expires' },
  status: { label: 'Status', sort: 'attention' },
  likes: { label: 'Activity', sort: 'likes' },
  actions: { label: 'Actions', hidden: true },
}

/**
 * DropList is the dashboard's List view, built to v2's table (design-system.html, Lists and tables):
 * rows of two lines each, with the columns the page asks for and headers that sort both ways. On My drops
 * and Expiring soon rows can be selected: a checkbox, Shift-click for a range, X on a focused row,
 * and the header checkbox for all shown. ↑ and ↓ move between rows; Enter on the name link opens the
 * viewer, as a link does.
 */
export default function DropList({
  drops,
  me,
  page,
  states,
  sort,
  onSort,
  selectable,
  selected,
  onSelect,
  onOpen,
  dragTargets,
  bind,
}: {
  drops: Drop[]
  me: User
  page: PageKey
  states: Record<string, CardState>
  /** sort is absent on Home, which keeps the server's order: the headers are then plain text. */
  sort?: Sort
  /** onSort is needed only with sort. */
  onSort?: (key: SortKey) => void
  selectable: boolean
  selected: Set<string>
  onSelect: (next: Set<string>) => void
  onOpen: (slug: string, where: OpenWhere) => void
  dragTargets?: { possible: boolean; over: string | null }
  bind?: (slug: string) => Record<string, unknown>
}) {
  const columns = columnsFor(page, selectable)
  // The last row a checkbox was clicked on, which is where a Shift-click's range starts.
  const anchor = useRef<string | null>(null)
  const allOn = drops.length > 0 && drops.every((d) => selected.has(d.slug))
  const someOn = drops.some((d) => selected.has(d.slug))

  function select(slug: string, on: boolean, shift: boolean) {
    const next = new Set(selected)
    const from = shift && anchor.current ? drops.findIndex((d) => d.slug === anchor.current) : -1
    const to = drops.findIndex((d) => d.slug === slug)
    if (from >= 0 && to >= 0) {
      for (let i = Math.min(from, to); i <= Math.max(from, to); i++) next.add(drops[i].slug)
    } else if (on) next.add(slug)
    else next.delete(slug)
    anchor.current = slug
    onSelect(next)
  }

  const body = useRef<HTMLTableSectionElement>(null)
  function onKeyDown(e: KeyboardEvent<HTMLElement>) {
    if (inField(e.target)) return
    const row = (e.target as HTMLElement).closest('tr')
    if (!row || !body.current) return
    const rows = Array.from(body.current.querySelectorAll('tr'))
    const i = rows.indexOf(row)
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      const next = rows[i + (e.key === 'ArrowDown' ? 1 : -1)]
      next?.querySelector<HTMLElement>('.row-link')?.focus()
      e.preventDefault()
    } else if ((e.key === 'x' || e.key === 'X') && selectable) {
      const slug = drops[i]?.slug
      if (slug) select(slug, !selected.has(slug), false)
      e.preventDefault()
    }
  }

  return (
    // No frame around the table (design-system.html, Lists and tables): hairlines between rows, a
    // sticky header, a hover fill and a teal fill for selected rows. A phone scrolls it sideways if
    // it must, which no wider screen needs.
    <div className="@container max-sm:overflow-x-auto">
      <table className="w-full border-collapse text-left text-label">
        {/* Under 720px of the list's own width there is no header: the sort menu above is the only sort. */}
        <thead className="text-xs text-text-muted @max-[720px]:hidden">
          <tr>
            {columns.map((c) => {
              const h = headers[c]
              const active = h.sort !== undefined && sort?.key === h.sort
              return (
                <th
                  key={c}
                  scope="col"
                  aria-sort={active && sort ? direction(sort.key, sort.desc) : undefined}
                  className={cn('sticky top-0 z-[11] border-b border-line bg-surface px-2.5 py-2 font-medium whitespace-nowrap', c === 'actions' && 'text-right', c === 'owner' && '@max-[860px]:hidden')}
                >
                  {c === 'select' ? (
                    <Checkbox label="Select all shown" hideLabel checked={allOn ? true : someOn ? 'indeterminate' : false} onCheckedChange={(on) => onSelect(on === true ? new Set(drops.map((d) => d.slug)) : new Set())} className="ml-6 align-middle" />
                  ) : h.sort && sort ? (
                    <button type="button" onClick={() => onSort?.(h.sort!)} className={cn('inline-flex cursor-pointer items-center gap-1 rounded-sm hover:text-text focus-ring', active && 'text-text')}>
                      {h.label}
                      {/* The arrow says how the list is ordered: down for descending (newest first), up for ascending (A to Z). */}
                      {active && sort && (direction(sort.key, sort.desc) === 'descending' ? <ChevronDown aria-hidden="true" className="size-3.5" /> : <ChevronUp aria-hidden="true" className="size-3.5" />)}
                    </button>
                  ) : (
                    <span className={h.hidden ? 'sr-only' : undefined}>{h.label}</span>
                  )}
                </th>
              )
            })}
          </tr>
        </thead>
        <tbody ref={body}>
          {drops.map((d) => {
            const mine = d.owner.id === me.id
            const target = !dragTargets || !mine ? 'idle' : dragTargets.over === d.slug ? 'over' : dragTargets.possible ? 'possible' : 'idle'
            return (
              <DropRow
                key={d.slug}
                drop={d}
                me={me}
                page={page}
                columns={columns}
                state={states[d.slug]}
                selected={selected.has(d.slug)}
                onSelect={(on, shift) => select(d.slug, on, shift)}
                onOpen={(where) => onOpen(d.slug, where)}
                dragTarget={target}
                bind={mine && bind ? bind(d.slug) : undefined}
                onKey={onKeyDown}
              />
            )
          })}
        </tbody>
      </table>
    </div>
  )
}
