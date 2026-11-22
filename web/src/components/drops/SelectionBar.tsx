import { CalendarPlus, Eye, Trash2, X } from 'lucide-react'
import type { Visibility } from '../../api/types'
import { formatCount } from '../../lib/format'
import { barAction as action, barDanger, barSep, barShell } from '../admin/words'
import { cn } from '../ui/cn'
import * as Menu from '../ui/Menu'
import { visibilityIcon, visibilityWord } from './visibility'

/**
 * SelectionBar sticks to the bottom while rows are selected: the count in a live region, Extend (a
 * month, drops kept forever stay so), Who can see it, Delete… (which asks first), and clear. Escape
 * clears too, from the page.
 */
export default function SelectionBar({
  count,
  onExtend,
  onVisibility,
  allowPrivate = true,
  onDelete,
  onClear,
  busy,
}: {
  count: number
  onExtend: () => void
  onVisibility: (v: Visibility) => void
  /** allowPrivate offers Private once the instance has turned it on. */
  allowPrivate?: boolean
  onDelete: () => void
  onClear: () => void
  busy: boolean
}) {
  const choices: Visibility[] = allowPrivate ? ['public', 'restricted', 'private'] : ['public', 'restricted']
  return (
    <div role="region" aria-label="Selection" className={barShell}>
      <p role="status">
        {formatCount(count, 'drop')} selected
      </p>
      <span aria-hidden="true" className={barSep} />
      <button type="button" onClick={onExtend} disabled={busy} className={action}>
        <CalendarPlus aria-hidden="true" />
        Extend
      </button>
      <Menu.Root>
        <Menu.Trigger disabled={busy} className={action}>
          <Eye aria-hidden="true" />
          Who can see it
        </Menu.Trigger>
        <Menu.Content side="top" align="center">
          {choices.map((v) => {
            const Icon = visibilityIcon[v]
            return (
              <Menu.Item key={v} onSelect={() => onVisibility(v)}>
                <Icon aria-hidden="true" />
                {visibilityWord[v]}
              </Menu.Item>
            )
          })}
        </Menu.Content>
      </Menu.Root>
      <button type="button" onClick={onDelete} disabled={busy} className={cn(action, barDanger)}>
        <Trash2 aria-hidden="true" />
        Delete…
      </button>
      <span aria-hidden="true" className={barSep} />
      <button type="button" aria-label="Clear selection" onClick={onClear} className={cn(action, 'px-[7px]')}>
        <X aria-hidden="true" />
      </button>
    </div>
  )
}
