import type { Drop, Role, User, Visibility } from '../api/types'

/** roleWords are the two roles in the words the sharing panel and the owner chip use. */
export const roleWords: Record<Role, string> = { viewer: 'Viewer', editor: 'Editor' }

/**
 * canEdit is the dashboard half of the server's edit rule (design 2026-10-04 section 7): the owner,
 * an editor or an admin may deploy, publish, rename, change retention and manage the drop's data.
 * The server decides; this only keeps the page from offering what it would refuse.
 */
export function canEdit(drop: Drop, me: User): boolean {
  return me.admin || drop.role === 'owner' || drop.role === 'editor'
}

/**
 * hearsOfComments is who comment traffic is for: the drop's owner and its editors, the people the
 * server notifies (design 2026-10-24 section 4.3). An admin may moderate everywhere, but the admin
 * flag makes nobody a recipient, so the unresolved counts and the agent hint follow this, not canEdit.
 */
export function hearsOfComments(drop: Drop): boolean {
  return drop.role === 'owner' || drop.role === 'editor'
}

/**
 * visibilityNote is who can open a drop, in words, for a reader who cannot change it: the Settings
 * tab shows it in place of the sharing panel to everyone but the owner and admins.
 */
export const visibilityNote: Record<Visibility, string> = {
  private: 'Private: only the owner and admins can open it.',
  restricted: 'Restricted: only the people the owner added, and admins, can open it.',
  public: 'Organization: every member can open it.',
}

/** canAdminister is the owner and admins: visibility, people and deletion. */
export function canAdminister(drop: Drop, me: User): boolean {
  return me.admin || drop.role === 'owner'
}

/**
 * grantWord is the reader's role on a colleague's drop they were added to, so they see at a glance
 * what they may do there. Null on their own drops and on drops they see without being added.
 */
export function grantWord(drop: Drop, me: User): string | null {
  if (drop.owner.id === me.id || (drop.role !== 'editor' && drop.role !== 'viewer')) return null
  return roleWords[drop.role]
}
