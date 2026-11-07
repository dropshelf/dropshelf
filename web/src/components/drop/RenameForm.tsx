import { useEffect, useId, useRef, useState } from 'react'
import { detailOf } from '../../api/client'
import { useSlugAvailability, useUpdateDrop } from '../../api/queries'
import type { Instance, Drop } from '../../api/types'
import { useDebounced } from '../../hooks/useDebounced'
import { SLUG_RULE, slugShape } from '../../lib/slug'
import Suggestions from '../Suggestions'
import Button from '../ui/Button'

/**
 * RenameForm is the deploy dialog's name field on its own: the same live availability check, the
 * same suggestions under a taken name, and Save. The old name is free the moment the server answers,
 * so the caller follows the new name's address rather than staying on one that no longer names a
 * drop. It is Settings 6, Address (design/components/drop-viewer.md, design system 1.16.0): the name
 * in one field with the base domain fixed at its end, checked as you type, and Change address, which
 * asks once in place before it changes, since the old address stops working at once.
 */
export default function RenameForm({ drop, instance, onRenamed }: { drop: Drop; instance: Instance; onRenamed: (slug: string) => void }) {
  const id = useId()
  const [slug, setSlug] = useState(drop.slug)
  const [asking, setAsking] = useState(false)
  const confirm = useRef<HTMLButtonElement>(null)
  // The question takes the focus when it opens, so the keyboard answers it next.
  useEffect(() => {
    if (asking) confirm.current?.focus()
  }, [asking])
  const update = useUpdateDrop(drop.slug)
  const shape = slugShape(slug)
  const debounced = useDebounced(slug, 300)
  const settled = debounced === slug
  const changed = slug !== drop.slug
  const check = useSlugAvailability(debounced, changed && settled && slugShape(debounced) === 'ok')

  // A check that could not be made is "not known" rather than a refusal: the server has the last
  // word on a name either way, and refusing to let the reader try is worse than letting the PATCH answer.
  let note = ''
  if (!changed) note = 'This is the current name.'
  else if (shape !== 'ok') note = SLUG_RULE
  else if (!settled || check.isPending) note = 'Checking that name'
  else if (check.isError) note = 'That name could not be checked, so the server may still refuse it.'
  else if (check.data?.available) note = 'Available'
  else if (check.data?.reason === 'taken') note = 'Already in use by another drop.'
  else if (check.data?.reason === 'reserved') note = 'This name is reserved on this instance.'
  else note = 'This name is not valid.'
  const canSave = changed && shape === 'ok' && settled && (check.isError || (check.data?.available ?? false))

  const tone = changed && settled && check.data?.available ? 'text-success' : changed && (shape !== 'ok' || check.data?.available === false) ? 'text-danger' : 'text-muted-foreground'
  return (
    <form
      className="space-y-1.5"
      onSubmit={(e) => {
        e.preventDefault()
        if (!canSave) return
        if (!asking) return setAsking(true)
        update.mutate({ slug }, { onSuccess: (s) => onRenamed(s.slug) })
      }}
    >
      {/* "Name" on screen, under the Address heading; "Address name" to a screen reader, so it is never
          mistaken for the drop's own name further up. */}
      <label htmlFor={`${id}-slug`} className="block text-sm font-semibold">
        <span className="sr-only">Address </span>Name
      </label>
      <div className="flex items-center overflow-hidden rounded-sm border border-input bg-card focus-within:outline-2 focus-within:outline-offset-1 focus-within:outline-ring hover:border-input-hover">
        <input
          id={`${id}-slug`}
          value={slug}
          onChange={(e) => {
            setSlug(e.target.value.trim())
            setAsking(false)
          }}
          aria-describedby={`${id}-note`}
          className="h-9 min-w-0 flex-1 bg-transparent pl-2.5 font-mono text-label outline-none"
          autoComplete="off"
          spellCheck={false}
        />
        <span className="px-2.5 font-mono text-label whitespace-nowrap text-muted-foreground">.{instance.baseDomain}</span>
      </div>
      <p id={`${id}-note`} aria-live="polite" className={`min-h-5 text-xs ${tone}`}>
        {note}
      </p>
      {check.data?.reason === 'taken' && settled && <Suggestions suggestions={check.data.suggestions ?? []} onPick={setSlug} />}
      {update.isError && (
        <p role="alert" className="text-sm text-danger">
          {detailOf(update.error)}
        </p>
      )}
      {asking && canSave ? (
        <div role="group" aria-label="Confirm the new address" className="space-y-2 rounded-md border border-warning-line bg-warning-soft p-3 text-label">
          <p>
            <b className="font-mono font-semibold">{drop.slug}.{instance.baseDomain}</b> stops working at once, and anyone can take that name. Links to it break.
          </p>
          <div className="flex flex-wrap justify-end gap-2">
            <Button variant="outline" size="sm" onClick={() => setAsking(false)}>
              Cancel
            </Button>
            <Button ref={confirm} type="submit" size="sm" loading={update.isPending}>
              Change to {slug}
            </Button>
          </div>
        </div>
      ) : (
        <div className="flex justify-end">
          <Button type="submit" variant="secondary" disabled={!canSave}>
            Change address
          </Button>
        </div>
      )}
    </form>
  )
}
