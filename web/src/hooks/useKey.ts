import { useEffect, useRef, type RefObject } from 'react'

/** inField is true when the key would type into something: a text field, a select or an editor. */
export function inField(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLElement)) return false
  if (target.isContentEditable || target.getAttribute('contenteditable') === 'true' || target.getAttribute('contenteditable') === '') return true
  const tag = target.tagName
  return tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT'
}

/**
 * useKey is one global single-key shortcut: N for a new drop, / for search, the viewer's letters.
 * A plain key fires only outside text fields and menus, with no modifier held, so typing never
 * triggers one; a meta key (cmd+B) matches cmd or ctrl and fires anywhere, since no field uses it.
 * A key something else already handled, a held key repeating, and a key typed while composing are
 * left alone.
 *
 * Scope: while a modal dialog is open, a page's shortcut must not reach the page under it, and the
 * dialog's own must. A handler with `within` fires only for keys inside that element; one without
 * fires only while no modal is open. The handler is read through a ref, so the listener is attached
 * once per key.
 */
export function useKey(key: string, handler: (e: KeyboardEvent) => void, opts: { meta?: boolean; enabled?: boolean; within?: RefObject<HTMLElement | null> } = {}) {
  const { meta = false, enabled = true, within } = opts
  const latest = useRef(handler)
  useEffect(() => {
    latest.current = handler
  })
  useEffect(() => {
    if (!enabled) return
    const onKey = (e: KeyboardEvent) => {
      if (e.key.toLowerCase() !== key.toLowerCase()) return
      if (e.defaultPrevented || e.repeat || e.isComposing) return
      const target = e.target instanceof HTMLElement ? e.target : null
      if (within) {
        if (!within.current || !target || !within.current.contains(target)) return
      } else {
        const modal = document.querySelector('[aria-modal="true"]')
        if (modal && (!target || modal.contains(target))) return
      }
      if (meta) {
        if (!(e.metaKey || e.ctrlKey)) return
      } else {
        if (e.metaKey || e.ctrlKey || e.altKey) return
        if (inField(e.target)) return
        if (target?.closest('[role="menu"], [role="listbox"], [role="menubar"]')) return
      }
      latest.current(e)
    }
    document.addEventListener('keydown', onKey)
    return () => document.removeEventListener('keydown', onKey)
  }, [key, meta, enabled, within])
}
