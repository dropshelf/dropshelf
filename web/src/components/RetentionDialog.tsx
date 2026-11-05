import { useState, type RefObject } from 'react'
import { detailOf } from '../api/client'
import { useInstance, useUpdateRetention } from '../api/queries'
import type { Drop } from '../api/types'
import Dialog from './ui/Dialog'
import Button from './ui/Button'
import RetentionSelector from './RetentionSelector'

/**
 * RetentionDialog changes how long one drop is kept. It is the selector from the deploy form with a
 * Save, and the expiry it previews is counted from now, because that is what the server counts from:
 * PATCH /api/v1/drops/{slug} recomputes expires_at as the request time plus the new policy, the same
 * way a deploy recomputes it from its own flip. An expiry is anchored on the event that sets it. So
 * the selector is given no `from` and takes its default, which is now.
 *
 * Two things follow from this dialog being mounted once for a whole list rather than per row. Its
 * value belongs to whichever drop is open now, and so does its mutation: a save that failed for one
 * drop must not leave its alert under the dialog the reader opens for the next one.
 */
export default function RetentionDialog({ drop, onClose, fallbackFocus }: { drop: Drop | null; onClose: () => void; fallbackFocus?: RefObject<HTMLElement | null> }) {
  const instance = useInstance()
  const update = useUpdateRetention(drop?.slug ?? '')
  const [value, setValue] = useState('')
  const [openFor, setOpenFor] = useState<string | null>(null)

  // A change of subject moves the controls, and nothing else does. The slug is what is compared and
  // not the drop object, because a list refetch behind an open dialog hands down a new object for the
  // same drop: re-reading its retention then would take away a number the reader is part way through
  // typing. React's own pattern for this, adjusting state during render rather than in an effect.
  const slug = drop?.slug ?? null
  if (slug !== openFor) {
    setOpenFor(slug)
    if (drop) setValue(drop.retention)
  }

  // Closing clears the mutation, whichever way it was closed, so nothing about this drop follows the
  // dialog to the next one.
  function close() {
    update.reset()
    onClose()
  }

  return (
    <Dialog
      open={drop !== null}
      onOpenChange={(o) => {
        if (!o) close()
      }}
      title={`Retention for ${drop?.slug ?? ''}`}
      description="The expiry is counted from when you save this change."
      fallbackFocus={fallbackFocus}
    >
      {drop && instance.data && (
        <form
          className="space-y-4"
          onSubmit={(e) => {
            e.preventDefault()
            // The hook's onSuccess awaits both invalidations, so isPending stays true through the
            // refetch and this dialog is still up, with Save disabled, until the list behind it is
            // right. That is the behaviour worth having: closing on the answer alone would put the
            // reader back on a row still showing the retention and expiry they just changed.
            update.mutate(value, { onSuccess: () => close() })
          }}
        >
          <RetentionSelector
            value={value}
            onChange={setValue}
            rules={instance.data.retention}
            idPrefix="dialog"
          />
          {update.isError && (
            <p role="alert" className="text-sm text-danger">
              {detailOf(update.error)}
            </p>
          )}
          <div className="flex justify-end gap-2">
            <Button variant="outline" onClick={close}>
              Cancel
            </Button>
            <Button type="submit" disabled={update.isPending}>
              Save
            </Button>
          </div>
        </form>
      )}
    </Dialog>
  )
}
