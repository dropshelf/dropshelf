import { useId, useState, type Ref } from 'react'
import type { Person } from '../ui/PersonPicker'
import Button from '../ui/Button'
import PersonPicker from '../ui/PersonPicker'

/**
 * TransferForm asks for the member something is given to, inside the window it is about (design
 * components/admin.md, Transfer): "Email of the new owner" with the member suggestion field, the
 * caller's sentence when it is refused, Cancel and the caller's button. The field keeps what was typed
 * after a refusal, so a mistyped address is corrected rather than retyped.
 */
export default function TransferForm({
  people,
  exclude,
  submitLabel,
  pending,
  error,
  onSubmit,
  onCancel,
  inputRef,
}: {
  people: Person[]
  exclude: string[]
  submitLabel: string
  pending: boolean
  error: string
  onSubmit: (email: string) => void
  onCancel: () => void
  inputRef?: Ref<HTMLInputElement>
}) {
  const [email, setEmail] = useState('')
  const id = useId()
  return (
    <form
      className="grid gap-3 rounded-card bg-sunken p-4"
      onSubmit={(e) => {
        e.preventDefault()
        if (email.trim()) onSubmit(email.trim())
      }}
    >
      <div className="text-label">
        <label htmlFor={id} className="block font-medium">
          Email of the new owner
        </label>
        <PersonPicker
          id={id}
          inputRef={inputRef}
          value={email}
          onChange={setEmail}
          people={people}
          exclude={exclude}
          placeholder="colleague@example.com"
          invalid={!!error}
          describedBy={error ? `${id}-error` : undefined}
          floating={false}
          className="mt-1"
        />
      </div>
      {error && (
        <p id={`${id}-error`} role="alert" className="text-label text-danger">
          {error}
        </p>
      )}
      <div className="flex flex-wrap justify-end gap-2">
        <Button variant="secondary" onClick={onCancel}>
          Cancel
        </Button>
        <Button type="submit" loading={pending} disabled={email.trim() === ''}>
          {submitLabel}
        </Button>
      </div>
    </form>
  )
}
