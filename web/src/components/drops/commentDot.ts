import { useUnreadComments } from '../../api/queries'
import type { Drop } from '../../api/types'
import { hearsOfComments } from '../../lib/roles'

/** CommentDot is what the dot on a drop's comment count says: open change requests, or unread comments. */
export type CommentDot = 'request' | 'new' | null

/**
 * useCommentDot is the dot on a drop's comment count, the same small dot as the bell's (design system
 * 1.23.0). Amber, the change request's colour, while change requests on a drop the reader owns or
 * edits wait unresolved; otherwise the like purple while the reader has unread comments on it. A change request
 * outranks new comments, since it stays until someone resolves it.
 */
export function useCommentDot(drop: Drop): CommentDot {
  const lines = useUnreadComments().data
  if (hearsOfComments(drop) && drop.social.openChangeRequests > 0) return 'request'
  if (lines?.some((n) => n.drop.slug === drop.slug)) return 'new'
  return null
}
