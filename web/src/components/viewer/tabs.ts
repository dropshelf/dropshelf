import type { OpenWhere } from '../drops/state'

/** Tab is one of the viewer panel's tabs. */
export type Tab = 'comments' | 'versions' | 'settings'

/** tabOf is the tab a door opens: Versions, Settings and its sections, or Comments for the rest. */
export function tabOf(w: OpenWhere): Tab {
  if (w === 'versions') return 'versions'
  if (w === 'settings' || w === 'keep' || w === 'access' || w === 'name' || w === 'data' || w === 'delete') return 'settings'
  return 'comments'
}
