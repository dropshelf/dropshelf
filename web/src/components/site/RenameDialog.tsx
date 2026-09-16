import { useId, useState, type RefObject } from 'react'
import { useNavigate } from 'react-router'
import { detailOf } from '../../api/client'
import { useSlugAvailability, useUpdateSite } from '../../api/queries'
import type { Instance, Site } from '../../api/types'
import { useDebounced } from '../../hooks/useDebounced'
import { SLUG_RULE, slugShape } from '../../lib/slug'
import Suggestions from '../Suggestions'
import Button from '../ui/Button'
import Dialog from '../ui/Dialog'

/**
 * RenameDialog is the deploy form's name field on its own: the same live availability check, the
 * same suggestions under a taken name, and Save. The old name is free the moment the server answers,
 * so the dialog navigates to the new name's page rather than leaving the reader on a page whose
 * address no longer names a site.
 */
export default function RenameDialog({ site, instance, open, onClose, fallbackFocus }: { site: Site; instance: Instance; open: boolean; onClose: () => void; fallbackFocus?: RefObject<HTMLElement | null> }) {
  const id = useId()
  const navigate = useNavigate()
  const [slug, setSlug] = useState(site.slug)
  const update = useUpdateSite(site.slug)
  const shape = slugShape(slug)
  const debounced = useDebounced(slug, 300)
  const settled = debounced === slug
  const changed = slug !== site.slug
  const check = useSlugAvailability(debounced, open && changed && settled && slugShape(debounced) === 'ok')

  // A check that could not be made is "not known" rather than a refusal, for the reason the deploy
  // form treats it that way: the server has the last word on a name either way, and refusing to let
  // the reader try is worse than letting the PATCH answer.
  let note = ''
  if (!changed) note = 'This is the current name.'
  else if (shape !== 'ok') note = SLUG_RULE
  else if (!settled || check.isPending) note = 'Checking that name'
  else if (check.isError) note = 'That name could not be checked, so the server may still refuse it.'
  else if (check.data?.available) note = 'Available'
  else if (check.data?.reason === 'taken') note = 'Already in use by another site.'
  else if (check.data?.reason === 'reserved') note = 'This name is reserved on this instance.'
  else note = 'This name is not valid.'
  const canSave = changed && shape === 'ok' && settled && (check.isError || (check.data?.available ?? false))

  function close() {
    update.reset()
    setSlug(site.slug)
    onClose()
  }

  return (
    <Dialog open={open} onOpenChange={(o) => { if (!o) close() }} fallbackFocus={fallbackFocus} title={`Rename ${site.slug}`} description="The old address stops working at once; anyone can take the old name.">
      <form
        className="space-y-3"
        onSubmit={(e) => {
          e.preventDefault()
          if (!canSave) return
          update.mutate({ slug }, { onSuccess: (s) => { onClose(); void navigate(`/sites/${encodeURIComponent(s.slug)}`) } })
        }}
      >
        <label htmlFor={`${id}-slug`} className="text-sm font-medium">New name</label>
        <div className="flex items-center gap-2">
          <input id={`${id}-slug`} value={slug} onChange={(e) => setSlug(e.target.value.trim())} aria-describedby={`${id}-note`} className="w-64 rounded border border-gray-300 px-2 py-1 font-mono" autoComplete="off" spellCheck={false} />
          <span className="text-muted">.{instance.baseDomain}</span>
        </div>
        <p id={`${id}-note`} aria-live="polite" className="min-h-5 text-sm text-muted">{note}</p>
        {/* Only under a taken name and only once the field has settled: the alternatives are built
            from the name that was asked about, so offering the previous name's would fill the field
            with the wrong thing. */}
        {check.data?.reason === 'taken' && settled && <Suggestions suggestions={check.data.suggestions ?? []} onPick={setSlug} />}
        {update.isError && <p role="alert" className="text-sm text-red">{detailOf(update.error)}</p>}
        <div className="flex justify-end gap-2">
          <Button variant="secondary" onClick={close}>Cancel</Button>
          <Button type="submit" disabled={!canSave || update.isPending}>Save</Button>
        </div>
      </form>
    </Dialog>
  )
}
