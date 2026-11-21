import { useRef, useState } from 'react'
import { useKey } from '../../hooks/useKey'

/**
 * useSelection is an admin table's selection, as the drop list's is (design components/admin.md,
 * Selection): a checkbox per row, Shift-click for a range, the header checkbox for every row shown,
 * and Escape to clear while no window is open.
 *
 * keys are the rows on screen, in order. Only those stay selected: a row a refetch took away (a drop
 * deleted, a member moved out of a filter) leaves the selection with it, and is not selected again if
 * it comes back, so a batch never acts on something the reader did not see chosen. scope is the
 * filters the rows were chosen under; a new scope clears the selection for the same reason.
 */
export function useSelection(keys: string[], scope: string) {
  const [picked, setPicked] = useState<Set<string>>(new Set())
  const [madeIn, setMadeIn] = useState(scope)
  if (madeIn !== scope) {
    setMadeIn(scope)
    setPicked(new Set())
  }
  // A row no longer shown leaves the selection for good, so it does not come back selected when the
  // row does. Adjusted while rendering, as React advises for state derived from props.
  const shown = new Set(keys)
  if ([...picked].some((k) => !shown.has(k))) setPicked(new Set([...picked].filter((k) => shown.has(k))))
  // The last row a checkbox was clicked on, where a Shift-click's range starts.
  const anchor = useRef<string | null>(null)
  const selected = keys.filter((k) => picked.has(k))
  const set = new Set(selected)

  function toggle(key: string, on: boolean, shift: boolean) {
    const next = new Set(selected)
    const from = shift && anchor.current ? keys.indexOf(anchor.current) : -1
    const to = keys.indexOf(key)
    if (from >= 0 && to >= 0) {
      for (let i = Math.min(from, to); i <= Math.max(from, to); i++) next.add(keys[i])
    } else if (on) next.add(key)
    else next.delete(key)
    anchor.current = key
    setPicked(next)
  }
  const clear = () => setPicked(new Set())
  const setAll = (on: boolean) => setPicked(on ? new Set(keys) : new Set())
  /** setMany selects or clears some of the rows at once: one group's header checkbox. */
  const setMany = (some: string[], on: boolean) => setPicked(new Set(on ? [...selected, ...some] : selected.filter((k) => !some.includes(k))))

  useKey('Escape', clear, { enabled: selected.length > 0 })

  return {
    /** selected is the selected keys, in the order of the rows. */
    selected,
    count: selected.length,
    has: (key: string) => set.has(key),
    toggle,
    setAll,
    setMany,
    clear,
    /** all is the header checkbox's state: true, 'indeterminate' or false. */
    all: (keys.length > 0 && selected.length === keys.length ? true : selected.length > 0 ? 'indeterminate' : false) as boolean | 'indeterminate',
  }
}

export type Selection = ReturnType<typeof useSelection>
