import type { RefObject } from 'react'
import { detailOf } from '../api/client'
import { useDeleteDrop } from '../api/queries'
import type { Drop } from '../api/types'
import Dialog from './ui/Dialog'
import Button from './ui/Button'

/**
 * DeleteDialog confirms a delete by naming what stops working. The address is on screen because the
 * slug alone is not what the reader recognises, and the confirming button repeats the name so that
 * nothing about it can be pressed by muscle memory from another row.
 *
 * A delete the server refuses is the one that matters: a deploy in flight answers 409, and that
 * sentence belongs in this dialog rather than in a toast the reader has to go and find.
 */
export default function DeleteDialog({ drop, onClose, fallbackFocus }: { drop: Drop | null; onClose: () => void; fallbackFocus?: RefObject<HTMLElement | null> }) {
  const del = useDeleteDrop(drop?.slug ?? '')
  const host = drop?.url.replace(/^https?:\/\//, '') ?? ''

  function close() {
    del.reset()
    onClose()
  }

  return (
    <Dialog
      open={drop !== null}
      onOpenChange={(o) => {
        if (!o) close()
      }}
      title={`Delete ${drop?.slug ?? ''}`}
      description="This cannot be undone."
      fallbackFocus={fallbackFocus}
    >
      <p className="text-sm">
        <span className="font-mono">{host}</span> will stop working within a minute, and the name becomes available to anyone.
      </p>
      {del.isError && (
        <p role="alert" className="text-sm text-danger">
          {detailOf(del.error)}
        </p>
      )}
      <div className="flex justify-end gap-2">
        <Button variant="outline" onClick={close}>
          Cancel
        </Button>
        <Button variant="danger" disabled={del.isPending} onClick={() => del.mutate(undefined, { onSuccess: () => close() })}>
          Delete {drop?.slug}
        </Button>
      </div>
    </Dialog>
  )
}
