import { useCallback, useMemo, useState, type Dispatch, type SetStateAction } from 'react'

export type PickedPerson = { id: string; label: string }

/**
 * CommentDraft is a comment being written on a drop, and the replies typed and left on it. Whoever
 * shows more than one box for the same comment holds it, so what is typed in one is in the other:
 * the viewer, for the panel's box and the box beside a spot on the page.
 */
export type CommentDraft = {
  body: string
  setBody: (v: string) => void
  changeRequest: boolean
  setChangeRequest: (v: boolean) => void
  /** The people picked from the @ list, shared by every box that edits this draft. */
  picked: PickedPerson[]
  setPicked: Dispatch<SetStateAction<PickedPerson[]>>
  /** After a post: the text, the toggle and the picked people. */
  clear: () => void
  /** Replies typed and left, by the comment they answer. */
  replies: Record<string, string>
  setReply: (commentId: string, text: string) => void
}

/** useCommentDraft holds one drop's draft. A new drop starts with an empty one. */
export function useCommentDraft(slug: string): CommentDraft {
  const [body, setBody] = useState('')
  const [changeRequest, setChangeRequest] = useState(false)
  const [picked, setPicked] = useState<PickedPerson[]>([])
  const [replies, setReplies] = useState<Record<string, string>>({})
  const clear = useCallback(() => {
    setBody('')
    setChangeRequest(false)
    setPicked([])
  }, [])
  const setReply = useCallback((commentId: string, text: string) => setReplies((d) => (d[commentId] === text ? d : { ...d, [commentId]: text })), [])
  const [slugSeen, setSlugSeen] = useState(slug)
  if (slugSeen !== slug) {
    setSlugSeen(slug)
    clear()
    setReplies({})
  }
  return useMemo(() => ({ body, setBody, changeRequest, setChangeRequest, picked, setPicked, clear, replies, setReply }), [body, changeRequest, picked, clear, replies, setReply])
}
