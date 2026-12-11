import type { RefObject } from 'react'
import { useAddComment, useInstance } from '../../api/queries'
import type { Anchor } from '../../api/types'
import { byteLength } from '../../lib/format'
import type { CommentDraft } from './useCommentDraft'
import { useMentions } from './useMentions'

/**
 * useCommentFields is what every box that writes the drop's comment draft shares: the @ list for its
 * text field, the check against the instance's limit, and the post. The sidebar's box and the box
 * beside a spot on the page each lay these out their own way.
 *
 * The limit is counted in bytes on the trimmed text, as the server counts it, and refuses nothing
 * while the instance's settings are still loading. send posts the draft with the spot it is given,
 * and when the post lands it clears the draft and calls posted, whether or not the box that sent it
 * is still on screen: the draft outlives its boxes, so a post that lands late must not leave its text
 * behind to be posted twice. Text typed while the post was sending is kept.
 */
export function useCommentFields(slug: string, draft: CommentDraft, box: RefObject<HTMLTextAreaElement | null>) {
  const add = useAddComment(slug)
  const mentions = useMentions(slug, box, draft.body, draft.setBody, [], draft)
  const max = useInstance().data?.social.maxCommentBytes
  // Trimmed before it is counted, because the server trims before it counts.
  const text = draft.body.trim()
  const tooLong = max !== undefined && byteLength(text) > max
  // Sending is the draft's, not this box's: the other box shows the same words and must not post them too.
  const canSend = !draft.sending && text !== '' && !tooLong
  function send(anchor: Anchor | undefined, posted?: (anchor: Anchor | undefined) => void) {
    if (!canSend) return
    draft.setSending(true)
    add.mutateAsync({ body: text, changeRequest: draft.changeRequest, anchor, mentions: mentions.ids(text) }).then(
      () => {
        draft.setSending(false)
        draft.clear(text)
        posted?.(anchor)
      },
      // The box says why, from the mutation's own error.
      () => draft.setSending(false),
    )
  }
  return { add, mentions, max, text, tooLong, canSend, send }
}
