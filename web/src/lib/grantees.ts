import type { AdminUser, GrantRef } from '../api/types'
import { grantKindUI } from './extend'

/** people indexes members by canonical email, to name a person's grant and show their picture. */
export function peopleOf(users: AdminUser[] | undefined): Map<string, AdminUser> {
  return new Map((users ?? []).map((u) => [u.email.toLowerCase(), u]))
}

/** granteeLines is who a grant is for, as two lines: the name, and what it is. */
export function granteeLines(r: GrantRef, people: Map<string, AdminUser>): { name: string; line2: string } {
  if (r.kind === 'role') return { name: 'Role', line2: "The role's full access" }
  if (r.kind === 'email') {
    const u = people.get((r.value ?? '').toLowerCase())
    return u ? { name: u.name, line2: u.email } : { name: r.value ?? '', line2: 'Not signed in yet' }
  }
  return grantKindUI(r.kind).lines(r.value ?? '')
}
