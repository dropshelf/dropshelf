import { ArrowDownUp, LayoutGrid, List, Search, X } from 'lucide-react'
import { useId, useRef, useState } from 'react'
import { flushSync } from 'react-dom'
import { useKey } from '../../hooks/useKey'
import { SORTS, sortLabel, type SortKey } from '../../lib/sort'
import Button from '../ui/Button'
import { cn } from '../ui/cn'
import * as Menu from '../ui/Menu'
import Segmented from '../ui/Segmented'
import Tooltip from '../ui/Tooltip'

export type Chip = { value: string; label: string; count: number }

/**
 * Toolbar sits under the drop zone bar: the filter chips (My drops only), search,
 * the sort menu and the Grid or List choice. Search opens with its button or `/` and closes with
 * its own button or Escape when empty; the sort menu is the only way to sort on phones, where the
 * list has no header.
 */
export default function Toolbar({
  chips,
  chip,
  onChip,
  q,
  onQ,
  sort,
  sortActive = false,
  onSort,
  view,
  onView,
}: {
  chips?: Chip[]
  chip?: string
  onChip?: (v: string) => void
  q: string
  onQ: (q: string) => void
  sort?: SortKey
  /** sortActive is a sort other than the page's default, which the button shows by its tint. */
  sortActive?: boolean
  /** onSort is needed only with sort. */
  onSort?: (k: SortKey) => void
  view: 'grid' | 'list'
  onView: (v: 'grid' | 'list') => void
}) {
  const id = useId()
  const field = useRef<HTMLInputElement>(null)
  const [open, setOpen] = useState(q !== '')

  // Opening renders the field before the focus call, which flushSync guarantees from an event handler.
  function openAndFocus() {
    flushSync(() => setOpen(true))
    field.current?.focus()
  }
  useKey('/', (e) => {
    e.preventDefault()
    openAndFocus()
  })

  function close() {
    onQ('')
    setOpen(false)
  }

  return (
    <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-3 max-sm:flex-col max-sm:items-stretch">
      {chips && chips.length > 0 ? (
        <div role="group" aria-label="Filter by state" className="flex flex-wrap gap-2 max-sm:-mx-4 max-sm:flex-nowrap max-sm:overflow-x-auto max-sm:px-4 max-sm:py-1">
          {chips.map((c) => (
            <button
              key={c.value}
              type="button"
              aria-pressed={chip === c.value}
              onClick={() => onChip?.(c.value)}
              className="inline-flex h-8 items-center gap-1.5 rounded-full border border-input bg-card px-3 text-label font-medium text-foreground hover:bg-subtle focus-ring aria-pressed:border-accent-line aria-pressed:bg-accent-soft aria-pressed:font-semibold aria-pressed:text-brand-strong"
            >
              {c.label}
              <span className="font-mono text-micro font-medium opacity-85">{c.count}</span>
            </button>
          ))}
        </div>
      ) : (
        <div />
      )}
      <div className="flex flex-wrap items-center gap-2">
        <div role="search" className="flex items-center">
          {!open && (
            <Button variant="ghost" size="icon" aria-label="Search drops" title="Search · /" onClick={openAndFocus}>
              <Search aria-hidden="true" />
            </Button>
          )}
          <div className={cn('relative flex items-center', !open && 'hidden')}>
            <Search aria-hidden="true" className="pointer-events-none absolute left-2.5 size-4 text-muted-foreground" />
            <label htmlFor={`${id}-q`} className="sr-only">
              Search drops
            </label>
            <input
              id={`${id}-q`}
              ref={field}
              type="search"
              value={q}
              onChange={(e) => onQ(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Escape') {
                  if (q === '') setOpen(false)
                  else onQ('')
                  e.stopPropagation()
                }
              }}
              placeholder="Search drops"
              autoComplete="off"
              spellCheck={false}
              className="h-9 w-64 rounded-md border border-input bg-card pr-9 pl-9 text-sm placeholder:text-muted-foreground hover:border-input-hover outline-none focus:border-ring max-sm:w-full"
            />
            <button type="button" aria-label="Close search" onClick={close} className="absolute right-1 grid size-7 place-items-center rounded-sm text-muted-foreground hover:bg-muted hover:text-foreground focus-ring">
              <X aria-hidden="true" className="size-4" />
            </button>
          </div>
        </div>
        {/* Sort is an icon, drawn like the Layout control beside it: the track's border and grey,
            8px. A sort other than the page's default tints it with the active colours, so a changed
            order is visible without words (design 1.35.0). */}
        {sort && (
          <Menu.Root>
            <Tooltip label={`Sort: ${sortLabel(sort)}`} side="bottom">
              <Menu.Trigger
                aria-label={`Sort: ${sortLabel(sort)}`}
                className={cn(
                  'grid size-9 shrink-0 cursor-pointer place-items-center rounded-md border focus-ring',
                  // One set or the other: cn joins classes and does not drop the ones a later class overrides.
                  sortActive
                    ? 'border-accent-line bg-accent-soft text-brand'
                    : 'bg-muted text-muted-foreground hover:text-foreground aria-expanded:text-foreground',
                )}
              >
                <ArrowDownUp aria-hidden="true" className="size-4" />
              </Menu.Trigger>
            </Tooltip>
          <Menu.Content align="start">
            <Menu.Label>Sort by</Menu.Label>
            <Menu.RadioGroup value={sort} onValueChange={(v) => onSort?.(v as SortKey)}>
              {SORTS.map((s) => (
                <Menu.RadioItem key={s.key} value={s.key}>
                  {s.label}
                </Menu.RadioItem>
              ))}
            </Menu.RadioGroup>
          </Menu.Content>
          </Menu.Root>
        )}
        <Segmented
          label="Layout"
          value={view}
          onChange={(v) => onView(v as 'grid' | 'list')}
          options={[
            { value: 'grid', label: 'Grid', icon: <LayoutGrid aria-hidden="true" />, hideLabel: true },
            { value: 'list', label: 'List', icon: <List aria-hidden="true" />, hideLabel: true },
          ]}
        />
      </div>
    </div>
  )
}
