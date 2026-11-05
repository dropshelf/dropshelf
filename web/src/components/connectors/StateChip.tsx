import { Ban, Check, CircleX, Clock } from 'lucide-react'
import type { QueryStateName } from '../../api/types'
import Badge from '../ui/Badge'

const chips: Record<QueryStateName, { word: string; tone: 'success' | 'warning' | 'neutral' | 'danger'; icon: React.ReactNode }> = {
  approved: { word: 'Approved', tone: 'success', icon: <Check aria-hidden="true" /> },
  pending: { word: 'Waiting', tone: 'warning', icon: <Clock aria-hidden="true" /> },
  denied: { word: 'Denied', tone: 'neutral', icon: <CircleX aria-hidden="true" /> },
  blocked: { word: 'Blocked', tone: 'danger', icon: <Ban aria-hidden="true" /> },
}

/**
 * StateChip is a query's state, always with its word: Approved runs, Waiting needs an admin, Denied is
 * a decision and stays quiet, Blocked is a breakage nobody chose and is loud.
 */
export default function StateChip({ state }: { state: QueryStateName }) {
  const c = chips[state]
  return (
    <Badge tone={c.tone} icon={c.icon}>
      {c.word}
    </Badge>
  )
}
