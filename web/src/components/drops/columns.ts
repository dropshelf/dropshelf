import type { PageKey } from '../shell/pages'

export type Column = 'select' | 'picture' | 'name' | 'updated' | 'expires' | 'status' | 'likes' | 'actions'

/** columnsFor is the design's "Columns by page" table for the list. */
export function columnsFor(page: PageKey, selectable: boolean): Column[] {
  const cols: Column[] = [selectable ? 'select' : 'picture', 'name', page === 'expiring' ? 'expires' : 'updated']
  if (page !== 'shared') cols.push('status')
  if (page !== 'expiring') cols.push('likes')
  cols.push('actions')
  return cols
}

