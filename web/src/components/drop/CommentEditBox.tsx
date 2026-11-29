import { useEffect, useId, useLayoutEffect, useRef, useState, type FormEvent, type KeyboardEvent } from 'react'
import { detailOf } from '../../api/client'
import { useEditComment, useInstance } from '../../api/queries'
import type { Comment } from '../../api/types'
import { byteLength } from '../../lib/format'
import Button from '../ui/Button'
import ChangeRequestToggle from './ChangeRequestToggle'
import { mentionsIn, useMentions } from './useMentions'

/**
 * CommentEditBox is a comment or reply of your own, edited in place of its text (design-system.html,
 * Comments): the same box as a reply, holding the text as it stands with its mentions still tagged and
 * @ for more, then under a hairline Change request on the left (a top-level comment only) and Cancel
 * and Save on the right. Esc cancels, unless the @ list is up, which it closes first. Saving what was
 * already there closes the box without a request.
 *
 * onClose is told whether the comment was saved; the card puts the focus back on Edit either way.
 */
export default function CommentEditBox({ slug, comment: c, onClose }: { slug: string; comment: Comment; onClose: (saved: boolean) => void }) {
  const id = useId()
  const box = useRef<HTMLTextAreaElement>(null)
  const edit = useEditComment(slug)
  const max = useInstance().data?.social.maxCommentBytes
  const [body, setBody] = useState(c.body)
  const [changeRequest, setChangeRequest] = useState(c.changeRequest)
  const mentions = useMentions(slug, box, body, setBody, c.mentions)
  const top = c.parentId === null
  // Someone tagged whose @Name is not in the text as it was written, because their name has changed
  // since, stays tagged: the box cannot tell which words name them, so an edit never drops them.
  const unseen = c.mentions.filter((o) => mentionsIn(c.body, [o.name || o.email]).length === 0).map((o) => o.id)
  // The box fits its text, from two lines up to eight, then scrolls.
  useLayoutEffect(() => {
    const el = box.current
    if (!el) return
    el.style.height = 'auto'
    el.style.height = `${Math.min(Math.max(el.scrollHeight, 56), 180)}px`
  }, [body])
  // Focused when it opens, the caret after the last word.
  useEffect(() => {
    const el = box.current
    if (!el) return
    el.focus({ preventScroll: true })
    el.setSelectionRange(el.value.length, el.value.length)
  }, [])
  const text = body.trim()
  const tooLong = max !== undefined && byteLength(text) > max

  function submit(e: FormEvent) {
    e.preventDefault()
    if (text === '' || tooLong || edit.isPending) return
    const ids = [...new Set([...mentions.ids(text), ...unseen])].slice(0, 10)
    const same = text === c.body && changeRequest === c.changeRequest && [...ids].sort().join(',') === c.mentions.map((m) => m.id).sort().join(',')
    if (same) {
      onClose(false)
      return
    }
    edit.mutate({ id: c.id, body: text, mentions: ids, ...(top ? { changeRequest } : {}) }, { onSuccess: () => onClose(true) })
  }
  function onKey(e: KeyboardEvent<HTMLTextAreaElement>) {
    // The @ list takes its keys first, Esc included: it closes the list and not the edit.
    if (mentions.onKeyDown(e)) return
    if (e.key === 'Escape') {
      e.stopPropagation()
      onClose(false)
    }
  }

  return (
    <form onSubmit={submit} data-escape-stays className="mt-1.5 space-y-2">
      <label htmlFor={`${id}-edit`} className="sr-only">
        Edit your {top ? 'comment' : 'reply'}
      </label>
      <div className="relative rounded-md bg-surface shadow-[inset_0_0_0_1px_var(--line-field)] transition-shadow duration-[120ms] focus-within:shadow-[inset_0_0_0_1px_var(--focus),0_0_0_3px_color-mix(in_srgb,var(--focus)_22%,transparent)]">
        <textarea
          id={`${id}-edit`}
          ref={box}
          value={body}
          onChange={(e) => setBody(e.target.value)}
          {...mentions.textareaProps}
          onKeyDown={onKey}
          rows={2}
          className="block h-14 max-h-[180px] w-full resize-none bg-transparent px-3 py-2 text-label leading-5 text-text outline-none placeholder:text-faint"
        />
        <div className="flex items-center gap-1 px-1.5 pt-1 pb-1.5 shadow-[inset_0_1px_0_var(--line)]">
          {top && <ChangeRequestToggle pressed={changeRequest} onToggle={() => setChangeRequest(!changeRequest)} />}
          <span className="ml-auto" />
          <Button type="button" variant="ghost" size="sm" onClick={() => onClose(false)}>
            Cancel
          </Button>
          <Button type="submit" size="sm" disabled={edit.isPending || text === '' || tooLong}>
            Save
          </Button>
        </div>
        {mentions.list}
      </div>
      {tooLong && <p role="alert" className="text-label text-danger">Too long, at most {max} bytes</p>}
      {edit.isError && <p role="alert" className="text-label text-danger">{detailOf(edit.error)}</p>}
    </form>
  )
}
