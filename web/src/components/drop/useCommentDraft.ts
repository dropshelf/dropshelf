import { useCallback, useLayoutEffect, useMemo, useRef, useState, type Dispatch, type SetStateAction } from 'react'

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
  /**
   * After a post: the text, the toggle and the picked people. Given the text that was sent, it
   * clears only if the draft still holds it, so what was typed while the post was sending is kept.
   */
  clear: (sent?: string) => void
  /** The draft is being posted, from whichever box: no box sends it again meanwhile. */
  sending: boolean
  setSending: (v: boolean) => void
  /** Replies typed and left, by the comment they answer. */
  replies: Record<string, string>
  setReply: (commentId: string, text: string) => void
}

/** useCommentDraft holds one drop's draft. A new drop starts with an empty one. */
export function useCommentDraft(slug: string): CommentDraft {
  const [body, setBody] = useState('')
  // The text as of now, for a post that lands after its box has gone.
  const now = useRef('')
  useLayoutEffect(() => {
    now.current = body
  })
  const [changeRequest, setChangeRequest] = useState(false)
  const [picked, setPicked] = useState<PickedPerson[]>([])
  const [replies, setReplies] = useState<Record<string, string>>({})
  const [sending, setSending] = useState(false)
  const clear = useCallback(
    (sent?: string) => {
      const text = now.current.trim()
      if (sent !== undefined && text !== sent) {
        // More was typed while the post was on its way: the posted words go, with the toggle that
        // went with them, and the rest stays. Words that no longer start with them are left whole.
        if (sent !== '' && text.startsWith(sent)) {
          setBody(text.slice(sent.length).trimStart())
          setChangeRequest(false)
        }
        return
      }
      setBody('')
      setChangeRequest(false)
      setPicked([])
    },
    [],
  )
  const setReply = useCallback((commentId: string, text: string) => setReplies((d) => (d[commentId] === text ? d : { ...d, [commentId]: text })), [])
  const [slugSeen, setSlugSeen] = useState(slug)
  if (slugSeen !== slug) {
    setSlugSeen(slug)
    setBody('')
    setChangeRequest(false)
    setPicked([])
    setSending(false)
    setReplies({})
  }
  return useMemo(() => ({ body, setBody, changeRequest, setChangeRequest, picked, setPicked, clear, sending, setSending, replies, setReply }), [body, changeRequest, picked, clear, sending, replies, setReply])
}
