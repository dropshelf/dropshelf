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
// lands on, so the bound is what this says rather than the immediacy one replica would see. A site
// cookie already in the browser is only cleared when it is next renewed, which is past half the
// session lifetime, and the instance answer does not carry that lifetime: so this says what it is
// measured against rather than a number of hours it cannot know.
const consequences =
  'They are signed out of the dashboard within thirty seconds, and a site cookie already in their browser keeps working until it is renewed, within half the session lifetime. Their sites stay up. An admin can re-enable them from the API.'

/**
 * DisableUserDialog is the one destructive admin action on the sites screen. It names the person in
 * the title and again on the button, because it is reached from a row in a list of other people's
 * sites and the wrong row is the mistake worth making hard.
 *
 * Whether the account is already disabled cannot be shown: a Site carries its owner's id, email and
 * name and nothing else, and the endpoint is idempotent, so disabling a disabled user changes
 * nothing. Inventing a field for it here would be inventing an answer the server never sent.
 */
export default function DisableUserDialog({ owner, onClose, fallbackFocus }: { owner: Owner | null; onClose: () => void; fallbackFocus?: RefObject<HTMLElement | null> }) {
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
        <p role="alert" className="text-sm text-red">
          {detailOf(set.error)}
        </p>
      )}
      <div className="flex justify-end gap-2">
        <Button variant="secondary" onClick={close}>
          Cancel
        </Button>
        <Button variant="danger" disabled={set.isPending} onClick={() => owner && set.mutate({ id: owner.id, disabled: true }, { onSuccess: () => close() })}>
          Disable {owner?.email}
        </Button>
      </div>
    </Dialog>
  )
}
