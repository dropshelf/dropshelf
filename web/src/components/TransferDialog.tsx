import { useId, useState, type RefObject } from 'react'
import Dialog from './ui/Dialog'
import Button from './ui/Button'

/**
 * TransferDialog asks for the member something is being given to. Both admin transfers name the
 * recipient by address, because that is what an admin knows about a colleague, so the field and its
 * label are one component while what is moved and how is the caller's.
 *
 * error is the caller's sentence, from the server or from its own lookup of the address, and the
 * field is kept as typed when there is one, so a mistyped address is corrected rather than retyped.
 * open is a key the caller changes per subject: a new subject starts from an empty field.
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
}: {
  open: string | null
  title: string
  description: string
  pending: boolean
  error: string
  onSubmit: (email: string) => void
  onClose: () => void
  fallbackFocus?: RefObject<HTMLElement | null>
}) {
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
          <input
            id={id}
            type="email"
            required
            value={email}
            onChange={(e) => setEmail(e.target.value)}
            placeholder="colleague@example.com"
            className="mt-1 w-full rounded-sm border border-input bg-card px-2 py-1"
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
