import type { ReactNode } from 'react'
import type { Drop, User } from '../../api/types'
import type { PageKey } from '../shell/pages'
import DropCard from './DropCard'
import type { CardState, OpenWhere } from './state'

/**
 * DropGrid is the grid of drop cards (design-system.html, Drop card): as many columns of at least
 * 236px as the grid's own width holds, 16px apart, so it behaves the same with the sidebar open or
 * closed.
 * The pending card, an upload with no drop in the listing yet, is first.
 */
export default function DropGrid({
  drops,
  me,
  page,
  states,
  pending,
  onOpen,
  dragTargets,
  bind,
}: {
  drops: Drop[]
  me: User
  page: PageKey
  states: Record<string, CardState>
  pending?: ReactNode
  onOpen: (slug: string, where: OpenWhere) => void
  dragTargets?: { possible: boolean; over: string | null }
  bind?: (slug: string) => Record<string, unknown>
}) {
  return (
    <div>
      <ul className="grid grid-cols-[repeat(auto-fill,minmax(236px,1fr))] gap-4">
        {pending && <li className="flex min-w-0">{pending}</li>}
        {drops.map((d) => {
          const mine = d.owner.id === me.id
          const target = !dragTargets || !mine ? 'idle' : dragTargets.over === d.slug ? 'over' : dragTargets.possible ? 'possible' : 'idle'
          return (
            <li key={d.slug} className="flex min-w-0">
              <DropCard drop={d} me={me} page={page} state={states[d.slug]} dragTarget={target} onOpen={(where) => onOpen(d.slug, where)} bind={mine && bind ? bind(d.slug) : undefined} />
            </li>
          )
        })}
      </ul>
    </div>
  )
}
