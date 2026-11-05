import type { RefObject } from 'react'
import { detailOf } from '../api/client'
import { useSetUserDisabled } from '../api/queries'
import type { Owner } from '../api/types'
import Dialog from './ui/Dialog'
import Button from './ui/Button'

// What disabling actually does, in the order the reader cares about. The dashboard goes within thirty
// seconds: the replica that handles this call invalidates its own session cache, so it re-reads the
// row on the next request, but every other replica trusts what it has for up to the cache lifetime
// (spec 9.3, thirty seconds). Nothing here can know which replica the disabled user's next request
// lands on, so the bound is what this says rather than the immediacy one replica would see. Drop
// hosts share it: the disable signs the member out, and every drop host checks the visitor cookie
// against the same cached row.
const consequences =
  'They are signed out of the dashboard and of every drop within thirty seconds. Their drops stay up. An admin can re-enable them from Admin, under Users.'

/**
 * DisableUserDialog is the one destructive admin action on the drops screen. It names the person in
 * the title and again on the button, because it is reached from a row in a list of other people's
 * drops and the wrong row is the mistake worth making hard.
 *
 * On the drops screen, whether the account is already disabled cannot be shown: a Drop carries its
 * owner's id, email and name and nothing else, and the endpoint is idempotent, so disabling a
 * disabled user changes nothing. Inventing a field for it here would be inventing an answer the
 * server never sent. The admin users screen does know, and offers Enable in its place.
 *
 * onDisabled runs once the disable has landed, before the dialog closes, for a caller that has
 * something to say about it; a cancel never calls it.
 */
export default function DisableUserDialog({
  owner,
  onClose,
  onDisabled,
  fallbackFocus,
}: {
  owner: Owner | null
  onClose: () => void
  onDisabled?: (owner: Owner) => void
  fallbackFocus?: RefObject<HTMLElement | null>
}) {
  const set = useSetUserDisabled()

  function close() {
    set.reset()
    onClose()
  }

  return (
    <Dialog
      open={owner !== null}
      onOpenChange={(o) => {
        if (!o) close()
      }}
      title={`Disable ${owner?.email ?? ''}`}
      description={consequences}
      fallbackFocus={fallbackFocus}
    >
      {set.isError && (
        <p role="alert" className="text-sm text-danger">
          {detailOf(set.error)}
        </p>
      )}
      <div className="flex justify-end gap-2">
        <Button variant="outline" onClick={close}>
          Cancel
        </Button>
        <Button
          variant="danger"
          disabled={set.isPending}
          onClick={() =>
            owner &&
            set.mutate(
              { id: owner.id, disabled: true },
              {
                onSuccess: () => {
                  onDisabled?.(owner)
                  close()
                },
              },
            )
          }
        >
          Disable {owner?.email}
        </Button>
      </div>
    </Dialog>
  )
}
