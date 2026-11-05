import type { AdminUser, GrantRef } from '../../api/types'
import { grantKindUI } from '../../lib/extend'
import Avatar from '../ui/Avatar'

/** GranteePicture is a person's picture, or the kind's icon (Everyone's, say) on a muted circle. */
export function GranteePicture({ r, people }: { r: GrantRef; people: Map<string, AdminUser> }) {
  const Icon = grantKindUI(r.kind).icon
  if (Icon) {
    return (
      <span aria-hidden="true" className="grid size-6 shrink-0 place-items-center rounded-full bg-muted text-muted-foreground">
        <Icon className="size-3.5" />
      </span>
    )
  }
  const u = people.get((r.value ?? '').toLowerCase())
  return <Avatar name={u?.name ?? r.value ?? ''} email={r.value ?? ''} userId={u?.id} size={24} />
}
