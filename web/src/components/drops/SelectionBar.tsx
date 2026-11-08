import { CalendarPlus, Eye, Trash2, X } from 'lucide-react'
import type { Visibility } from '../../api/types'
import { formatCount } from '../../lib/format'
import { barAction as action, barShell } from '../admin/words'
import * as Menu from '../ui/Menu'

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
  return (
    <div role="region" aria-label="Selection" className={barShell}>
      <p role="status" className="mr-2 text-sm font-semibold">
        {formatCount(count, 'drop')} selected
      </p>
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
          <Menu.Item onSelect={() => onVisibility('public')}>Public</Menu.Item>
          <Menu.Item onSelect={() => onVisibility('restricted')}>Restricted</Menu.Item>
          {allowPrivate && <Menu.Item onSelect={() => onVisibility('private')}>Private</Menu.Item>}
        </Menu.Content>
      </Menu.Root>
      <button type="button" onClick={onDelete} disabled={busy} className={action}>
        <Trash2 aria-hidden="true" />
        Delete…
      </button>
      <button type="button" aria-label="Clear selection" onClick={onClear} className={`${action} ml-1 px-1.5`}>
        <X aria-hidden="true" />
      </button>
    </div>
  )
}
