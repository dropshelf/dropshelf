import { ChevronDown, UserMinus } from 'lucide-react'
import type { Role } from '../../api/types'
import { cn } from '../ui/cn'
import * as Menu from '../ui/Menu'
import { roleBtn, roleLabel } from './people'

/**
 * RoleMenu is the Can view / Can edit control (design-system.html, People field, .rolebtn): the
 * choice in muted text with the chevron, opening the app's own menu (the prototype's role menu)
 * rather than the browser's. The current role carries the check. With onRemove, Remove access
 * follows a separator, in the danger colour, as in the people list.
 *
 * Its name is the label then the choice ("Access for kari@example.com: Can edit"), so a list of
 * them can be told apart and each says what it is set to.
 */
export default function RoleMenu({
  label,
  value,
  onChange,
  onRemove,
  disabled = false,
  className,
}: {
  label: string
  value: Role
  onChange: (r: Role) => void
  onRemove?: () => void
  disabled?: boolean
  /** className gives the trigger its height, which depends on where it sits. */
  className?: string
}) {
  return (
    <Menu.Root modal={false}>
      {/* The name holds the visible words, so a voice user can say what they see. */}
      <Menu.Trigger disabled={disabled} aria-label={`${label}: ${roleLabel[value]}`} className={cn(roleBtn, className)}>
        {roleLabel[value]}
        <ChevronDown aria-hidden="true" className="size-[13px] shrink-0" />
      </Menu.Trigger>
      <Menu.Content align="end" className="min-w-36">
        <Menu.RadioGroup value={value} onValueChange={(v) => onChange(v as Role)}>
          <Menu.RadioItem value="viewer">{roleLabel.viewer}</Menu.RadioItem>
          <Menu.RadioItem value="editor">{roleLabel.editor}</Menu.RadioItem>
        </Menu.RadioGroup>
        {onRemove && (
          <>
            <Menu.Separator />
            <Menu.Item onSelect={onRemove} className="text-danger! [&_svg]:text-danger!">
              <UserMinus aria-hidden="true" />
              Remove access
            </Menu.Item>
          </>
        )}
      </Menu.Content>
    </Menu.Root>
  )
}
