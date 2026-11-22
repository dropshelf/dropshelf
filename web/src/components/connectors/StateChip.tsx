import type { QueryStateName } from '../../api/types'
import Badge from '../ui/Badge'
import { DotWord } from './bits'

const chips: Record<QueryStateName, { word: string; tone: 'success' | 'warning' | 'neutral' | 'danger' }> = {
  approved: { word: 'Approved', tone: 'success' },
  pending: { word: 'Waiting', tone: 'warning' },
  denied: { word: 'Denied', tone: 'neutral' },
  blocked: { word: 'Blocked', tone: 'danger' },
}

/**
 * StateChip is a query's state, a dot and its word: Approved runs, Waiting needs an admin, Denied is
 * a decision and stays quiet, Blocked is a breakage nobody chose and is red. In a table row it is the
 * plain dot and word (row); in the query's window it sits on its soft fill.
 */
export default function StateChip({ state, row = false }: { state: QueryStateName; row?: boolean }) {
  const c = chips[state]
  if (row) return <DotWord tone={c.tone}>{c.word}</DotWord>
  return <Badge tone={c.tone}>{c.word}</Badge>
}
