import { useId, useState, type FormEvent } from 'react'
import { detailOf } from '../../api/client'
import { useAddComment, useComments, useDeleteComment, useInstance } from '../../api/queries'
import type { Site, User } from '../../api/types'
import { relative } from '../../lib/expiry'
import { byteLength } from '../../lib/format'
import Button from '../ui/Button'

/**
 * Comments is the thread under a site: every comment as text, oldest first, a delete on the ones this
 * reader may actually remove, and a form. Bodies are rendered as text by React and nothing here
 * interprets them.
 *
 * The delete control is offered exactly where the server would allow it, which is the author, the
 * site's owner and an admin. Showing it any wider would be a button whose only outcome is a 403, and
 * an action that cannot succeed is worse than no action at all.
 *
 * The form's cap is the instance's own social.maxCommentBytes, counted in bytes rather than in
 * characters because that is what the server counts: a Norwegian comment is two bytes per accented
 * letter, so a form that counted characters would say a body was fine and then watch it be refused.
 * The cap is only advisory here, and deliberately so: the server enforces it, and while the instance
 * settings are still loading this form refuses nothing on their behalf.
 */
export default function Comments({ site, me }: { site: Site; me: User }) {
  const id = useId()
  const comments = useComments(site.slug)
  const instance = useInstance()
  const add = useAddComment(site.slug)
  const del = useDeleteComment(site.slug)
  const [body, setBody] = useState('')
  const canModerate = me.admin || site.owner.id === me.id
  const items = comments.data?.pages.flatMap((p) => p.items) ?? []

  const max = instance.data?.social.maxCommentBytes
  // Trimmed before it is counted, because the server trims before it counts.
  const text = body.trim()
  const used = byteLength(text)
  const tooLong = max !== undefined && used > max

  function submit(e: FormEvent) {
    e.preventDefault()
    if (text === '' || tooLong) return
    add.mutate(text, { onSuccess: () => setBody('') })
  }

  return (
    <section aria-labelledby={`${id}-heading`} className="space-y-3">
      <h2 id={`${id}-heading`} className="text-lg font-semibold">Comments</h2>
      {comments.isPending && <p role="status" className="text-sm text-muted">Loading comments</p>}
      {comments.isError && <p role="alert" className="text-sm text-red">The comments could not be loaded. {detailOf(comments.error)}</p>}
      {comments.isSuccess && items.length === 0 && <p className="text-sm text-muted">Nobody has commented yet.</p>}
      <ul className="space-y-2">
        {items.map((c) => (
          <li key={c.id} className="rounded-md border border-gray-200 bg-white p-3 text-sm">
            <p className="text-xs text-muted">{c.author.name || c.author.email}, {relative(new Date(), new Date(c.createdAt))}</p>
            <p className="whitespace-pre-wrap break-words">{c.body}</p>
            {(canModerate || c.author.id === me.id) && (
              <button type="button" aria-label={`Delete comment by ${c.author.email}`} className="mt-1 text-xs text-red underline" disabled={del.isPending} onClick={() => del.mutate(c.id)}>
                Delete
              </button>
            )}
          </li>
        ))}
      </ul>
      {comments.hasNextPage && (
        <Button variant="secondary" onClick={() => void comments.fetchNextPage()} disabled={comments.isFetchingNextPage}>
          Load more
        </Button>
      )}
      {del.isError && <p role="alert" className="text-sm text-red">{detailOf(del.error)}</p>}
      <form onSubmit={submit} className="space-y-2">
        <label htmlFor={`${id}-body`} className="block text-sm font-medium">Add a comment</label>
        <textarea
          id={`${id}-body`}
          value={body}
          onChange={(e) => setBody(e.target.value)}
          rows={3}
          aria-describedby={max === undefined ? undefined : `${id}-count`}
          className="block w-full max-w-xl rounded border border-gray-300 px-2 py-1 text-sm"
        />
        {max !== undefined && (
          <p id={`${id}-count`} className={`text-xs ${tooLong ? 'text-red' : 'text-muted'}`}>
            {used} of {max} bytes. Accented and non-Latin letters take more than one byte each.
          </p>
        )}
        {tooLong && <p role="alert" className="text-sm text-red">This comment is too long by {used - (max ?? 0)} bytes.</p>}
        {add.isError && <p role="alert" className="text-sm text-red">{detailOf(add.error)}</p>}
        <Button type="submit" disabled={add.isPending || text === '' || tooLong}>Post</Button>
      </form>
    </section>
  )
}
