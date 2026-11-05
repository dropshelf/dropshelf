import { PenLine } from 'lucide-react'
import type { Drop, User } from '../../api/types'
import { hostOf } from '../../lib/drops'
import Comments, { type BoxPin, type ThreadPins } from '../drop/Comments'
import AgentHint from './AgentHint'
import ReactionButtons from '../drop/ReactionButtons'
import type { OpenWhere } from '../drops/state'
import Tooltip from '../ui/Tooltip'

/**
 * Overview is the panel's first tab (design/components/drop-viewer.md, Overview): the name with a
 * pencil on drops the reader can edit, the address under it, the description or an offer to add one,
 * the like, comment and bookmark pills, then the comments with the box at the end. A drop with no
 * name leads with its address.
 */
export default function Overview({ drop, me, focusBox, highlight, highlightKey, edit, onGo, boxPin, pins }: {
  drop: Drop
  me: User
  focusBox: boolean
  highlight?: string
  highlightKey?: string
  edit: boolean
  onGo: (w: OpenWhere) => void
  boxPin?: BoxPin
  pins?: ThreadPins
}) {
  const host = hostOf(drop)
  return (
    <div className="space-y-4 p-4">
      <div className="min-w-0">
        <div className="flex items-start gap-2">
          <h3 className={drop.name ? 'min-w-0 flex-1 text-base leading-6 font-semibold' : 'min-w-0 flex-1 font-mono text-base leading-6 font-semibold'}>{drop.name ?? drop.slug}</h3>
          {edit && (
            <Tooltip label="Edit name">
              <button type="button" aria-label="Edit name" onClick={() => onGo('name')} className="grid size-7 shrink-0 place-items-center rounded-sm text-muted-foreground hover:bg-muted hover:text-foreground focus-ring">
                <PenLine aria-hidden="true" className="size-4" />
              </button>
            </Tooltip>
          )}
        </div>
        {drop.name && <p className="truncate font-mono text-xs text-muted-foreground">{host}</p>}
        {drop.description ? (
          <p className="mt-2 text-sm whitespace-pre-wrap break-words">{drop.description}</p>
        ) : edit ? (
          <p className="mt-2 text-sm text-muted-foreground">
            No description yet.{' '}
            <button type="button" onClick={() => onGo('name')} className="rounded-sm font-semibold text-brand underline underline-offset-[3px] focus-ring">
              Add one.
            </button>
          </p>
        ) : null}
      </div>
      <div className="flex flex-wrap gap-2">
        <ReactionButtons drop={drop} variant="pill" />
      </div>
      <Comments drop={drop} me={me} focusBox={focusBox} highlight={highlight} highlightKey={highlightKey} aboveList={<AgentHint drop={drop} me={me} />} boxPin={boxPin} pins={pins} />
    </div>
  )
}
