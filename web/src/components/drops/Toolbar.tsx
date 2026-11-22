import { ArrowUpDown, LayoutGrid, List, Search } from 'lucide-react'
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

// The keyboard hint inside the open search field.
const kbd = 'inline-grid h-5 min-w-5 place-items-center rounded-sm bg-sunken px-[5px] font-mono text-[11px] leading-none font-medium text-text-muted shadow-[inset_0_0_0_1px_var(--line)]'

/**
 * Toolbar sits under the drop zone bar (design-system.html, Fields: search; dashboard prototype,
 * the browse bar): the visibility filter on My drops on the left, then search, sort and Grid or
 * List on the right. Search folds to an icon: a click or `/` opens it, it folds again when it loses
 * focus empty, and Escape clears it (and folds it once empty). Sort is an icon whose name and
 * tooltip say the order, pressed while its menu is open and tinted teal while the order is not the
 * page's default; it is the only way to sort on phones, where the list has no header.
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
  const shown = open || q !== ''

  // Opening renders the field before the focus call, which flushSync guarantees from an event handler.
  function openAndFocus() {
    flushSync(() => setOpen(true))
    field.current?.focus()
  }
  useKey('/', (e) => {
    e.preventDefault()
    openAndFocus()
  })

  return (
    <div className="flex flex-wrap items-center justify-between gap-3 max-sm:flex-col max-sm:items-stretch">
      {chips && chips.length > 0 ? (
        <div className="max-sm:-mx-4 max-sm:overflow-x-auto max-sm:px-4 max-sm:py-1">
          <Segmented label="Filter by visibility" value={chip ?? 'all'} onChange={(v) => onChip?.(v)} options={chips.map((c) => ({ value: c.value, label: c.label, count: c.count }))} />
        </div>
      ) : (
        <div />
      )}
      <div className="flex items-center gap-1.5 max-sm:justify-end">
        <div role="search" className="flex items-center">
          {!shown && (
            <Tooltip label={<>Search <kbd className="rounded-sm bg-white/12 px-1 font-mono text-[11px] dark:bg-black/10">/</kbd></>} side="bottom">
              <Button variant="ghost" size="icon" aria-label="Search drops" onClick={openAndFocus}>
                <Search aria-hidden="true" />
              </Button>
            </Tooltip>
          )}
          <div className={cn('relative flex items-center', !shown && 'hidden')}>
            <Search aria-hidden="true" className="pointer-events-none absolute left-2.5 size-[15px] text-faint" />
            <label htmlFor={`${id}-q`} className="sr-only">
              Search drops
            </label>
            <input
              id={`${id}-q`}
              ref={field}
              type="search"
              value={q}
              onChange={(e) => onQ(e.target.value)}
              // Leaving the field folds it, unless it holds words, which keep it shown.
              onBlur={() => setOpen(false)}
              onKeyDown={(e) => {
                if (e.key === 'Escape') {
                  if (q === '') field.current?.blur()
                  else onQ('')
                  e.stopPropagation()
                }
              }}
              placeholder="Search drops"
              autoComplete="off"
              spellCheck={false}
              // The field grows from the icon's width as it opens, and not at all with reduced motion.
              className="h-8 w-60 rounded-md border border-line-field bg-surface pr-11 pl-8 text-label text-text transition-[width] duration-200 ease-[cubic-bezier(.2,.8,.2,1)] outline-none placeholder:text-faint hover:border-text-muted focus:border-focus focus:shadow-[0_0_0_3px_color-mix(in_srgb,var(--focus)_22%,transparent)] motion-reduce:transition-none starting:w-8 max-sm:w-full [&::-webkit-search-cancel-button]:hidden"
            />
            <kbd aria-hidden="true" className={cn(kbd, 'pointer-events-none absolute right-2')}>
              Esc
            </kbd>
          </div>
        </div>
        {sort && (
          <Menu.Root>
            <Tooltip label={`Sort: ${sortLabel(sort)}`} side="bottom">
              <Menu.Trigger
                aria-label={`Sort: ${sortLabel(sort)}`}
                className={cn(
                  'grid size-8 shrink-0 cursor-pointer place-items-center rounded-md transition-colors duration-[120ms] focus-ring [&_svg]:size-4',
                  // One set or the other: cn joins classes and does not drop the ones a later class overrides.
                  sortActive
                    ? 'bg-accent-soft text-accent-text hover:bg-[color-mix(in_srgb,var(--accent)_18%,transparent)] aria-expanded:bg-[color-mix(in_srgb,var(--accent)_18%,transparent)]'
                    : 'text-text-muted hover:bg-hover hover:text-text aria-expanded:bg-press aria-expanded:text-text',
                )}
              >
                <ArrowUpDown aria-hidden="true" />
              </Menu.Trigger>
            </Tooltip>
            <Menu.Content align="end">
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
