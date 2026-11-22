import type { PageKey } from '../shell/pages'

export type Column = 'select' | 'picture' | 'name' | 'owner' | 'updated' | 'expires' | 'status' | 'likes' | 'actions'

/**
 * columnsFor is the design's "Columns by page" table for the list: Name, Owner, Status, Updated (Stays online
 * on Expiring soon) and Activity, then the hover actions. Owner is left out where every drop is yours
 * (My drops, Expiring soon), Status where none is (Shared with me), Activity on Expiring soon.
 */
export function columnsFor(page: PageKey, selectable: boolean): Column[] {
  const cols: Column[] = [selectable ? 'select' : 'picture', 'name']
  if (page !== 'mine' && page !== 'expiring') cols.push('owner')
  if (page !== 'shared') cols.push('status')
  cols.push(page === 'expiring' ? 'expires' : 'updated')
  if (page !== 'expiring') cols.push('likes')
  cols.push('actions')
  return cols
}
