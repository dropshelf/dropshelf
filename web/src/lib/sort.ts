import type { Drop } from '../api/types'
import { expiryOf } from './expiry'

export type SortKey = 'updated' | 'name' | 'expires' | 'likes' | 'attention'

/**
 * SORTS is the sort menu, in its order. The attention order is not in it: only the list's Status
 * header sorts that way.
 */
export const SORTS: { key: SortKey; label: string }[] = [
  { key: 'updated', label: 'Recently updated' },
  { key: 'name', label: 'Name A-Z' },
  { key: 'expires', label: 'Expiring soon' },
  { key: 'likes', label: 'Most liked' },
]

/** sortLabel names a sort for the sort button, the Status header's order included. */
export function sortLabel(key: SortKey): string {
  return SORTS.find((s) => s.key === key)?.label ?? 'Status'
}

/**
 * needRank is the attention order of the Status header: what needs the reader (not published) first, then
 * what is about to go offline, then the rest of their own, then colleagues' drops, which need nothing
 * from them.
 */
export function needRank(drop: Drop, meId: string, now: Date = new Date()): 0 | 1 | 2 | 3 {
  if (drop.owner.id !== meId) return 3
  if (drop.currentDeploy === null) return 0
  const level = expiryOf(drop, now).level
  return level === 'warning' || level === 'danger' || level === 'expired' ? 1 : 2
}

const far = Number.POSITIVE_INFINITY

function msLeft(drop: Drop, now: Date): number {
  return drop.expiresAt === null || drop.retention === 'forever' ? far : new Date(drop.expiresAt).getTime() - now.getTime()
}

/**
 * sortDrops returns a sorted copy; the input is left in the order the server gave it. desc reverses
 * the order, which is what clicking an active column header does.
 */
export function sortDrops(drops: Drop[], key: SortKey, meId: string, now: Date = new Date(), desc = false): Drop[] {
  const out = sorted(drops, key, meId, now)
  return desc ? out.reverse() : out
}

function sorted(drops: Drop[], key: SortKey, meId: string, now: Date): Drop[] {
  const out = [...drops]
  switch (key) {
    case 'updated':
      return out.sort((a, b) => new Date(b.updatedAt).getTime() - new Date(a.updatedAt).getTime() || a.slug.localeCompare(b.slug))
    case 'name':
      return out.sort((a, b) => a.slug.localeCompare(b.slug))
    case 'expires':
      return out.sort((a, b) => msLeft(a, now) - msLeft(b, now) || a.slug.localeCompare(b.slug))
    case 'likes':
      return out.sort((a, b) => b.social.likes - a.social.likes || a.slug.localeCompare(b.slug))
    case 'attention':
      return out.sort((a, b) => needRank(a, meId, now) - needRank(b, meId, now) || msLeft(a, now) - msLeft(b, now) || a.slug.localeCompare(b.slug))
  }
}
