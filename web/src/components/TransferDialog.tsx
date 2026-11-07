import { useId, useState, type RefObject } from 'react'
import { useAdminUsers } from '../api/queries'
import Button from './ui/Button'
import Dialog from './ui/Dialog'
import PersonPicker from './ui/PersonPicker'

/**
 * TransferDialog asks for the member something is being given to. Both admin transfers name the
 * recipient by address, because that is what an admin knows about a colleague, so the field and its
 * label are one component while what is moved and how is the caller's.
 *
 * error is the caller's sentence, from the server or from its own lookup of the address, and the
 * field is kept as typed when there is one, so a mistyped address is corrected rather than retyped.
 * open is a key the caller changes per subject: a new subject starts from an empty field.
 *
 * The field suggests members as the address is typed (PersonPicker), from the admin's list of
 * members; exclude leaves out who already owns what is moved.
 */
export default function TransferDialog({
  open,
  title,
  description,
  pending,
  error,
  onSubmit,
  onClose,
  fallbackFocus,
  exclude = [],
}: {
  open: string | null
  title: string
  description: string
  pending: boolean
  error: string
  onSubmit: (email: string) => void
  onClose: () => void
  fallbackFocus?: RefObject<HTMLElement | null>
  exclude?: string[]
}) {
  const users = useAdminUsers(open !== null)
  const [email, setEmail] = useState('')
  const [openFor, setOpenFor] = useState<string | null>(null)
  const id = useId()
  // A change of subject empties the field, and nothing else does: React's pattern for adjusting state
  // during render, as RetentionDialog does for the same reason.
  if (open !== openFor) {
    setOpenFor(open)
    setEmail('')
  }

  return (
    <Dialog
      open={open !== null}
      onOpenChange={(o) => {
        if (!o) onClose()
      }}
      title={title}
      description={description}
      fallbackFocus={fallbackFocus}
    >
      <form
        className="space-y-4"
        onSubmit={(e) => {
          e.preventDefault()
          onSubmit(email.trim())
        }}
      >
        <div className="text-sm">
          <label htmlFor={id} className="block font-medium">
            Email of the new owner
          </label>
          <PersonPicker
            id={id}
            value={email}
            onChange={setEmail}
            people={users.data?.items ?? []}
            exclude={exclude}
            placeholder="colleague@example.com"
            floating={false}
            className="mt-1"
          />
        </div>
        {error && (
          <p role="alert" className="text-sm text-danger">
            {error}
          </p>
        )}
        <div className="flex justify-end gap-2">
          <Button variant="outline" onClick={onClose}>
            Cancel
          </Button>
          <Button type="submit" disabled={pending || email.trim() === ''}>
            Transfer
          </Button>
        </div>
      </form>
    </Dialog>
  )
}
