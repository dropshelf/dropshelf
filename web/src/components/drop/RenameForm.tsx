import { useId, useState } from 'react'
import { detailOf } from '../../api/client'
import { useSlugAvailability, useUpdateDrop } from '../../api/queries'
import type { Instance, Drop } from '../../api/types'
import { useDebounced } from '../../hooks/useDebounced'
import { SLUG_RULE, slugShape } from '../../lib/slug'
import Suggestions from '../Suggestions'
import Button from '../ui/Button'
import { Input } from '../ui/Input'

/**
 * RenameForm is the deploy dialog's name field on its own: the same live availability check, the
 * same suggestions under a taken name, and Save. The old name is free the moment the server answers,
 * so the caller follows the new name's address rather than staying on one that no longer names a
 * drop. It lives inline in the settings sheet rather than in a dialog of its own, so overlays do not
 * stack.
 */
export default function RenameForm({ drop, instance, onRenamed }: { drop: Drop; instance: Instance; onRenamed: (slug: string) => void }) {
  const id = useId()
  const [slug, setSlug] = useState(drop.slug)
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

  return (
    <form
      className="space-y-2"
      onSubmit={(e) => {
        e.preventDefault()
        if (!canSave) return
        update.mutate({ slug }, { onSuccess: (s) => onRenamed(s.slug) })
      }}
    >
      <p className="text-sm text-muted-foreground">The old address stops working at once; anyone can take the old name.</p>
      <label htmlFor={`${id}-slug`} className="block text-sm font-medium">
        New name
      </label>
      <div className="flex items-center gap-2">
        <Input id={`${id}-slug`} value={slug} onChange={(e) => setSlug(e.target.value.trim())} aria-describedby={`${id}-note`} className="w-56 font-mono" autoComplete="off" spellCheck={false} />
        <span className="text-sm text-muted-foreground">.{instance.baseDomain}</span>
      </div>
      <p id={`${id}-note`} aria-live="polite" className="min-h-5 text-sm text-muted-foreground">
        {note}
      </p>
      {check.data?.reason === 'taken' && settled && <Suggestions suggestions={check.data.suggestions ?? []} onPick={setSlug} />}
      {update.isError && (
        <p role="alert" className="text-sm text-danger">
          {detailOf(update.error)}
        </p>
      )}
      <Button type="submit" size="sm" disabled={!canSave} loading={update.isPending}>
        Save
      </Button>
    </form>
  )
}
