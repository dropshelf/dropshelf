import { useId, useState, type FormEvent } from 'react'
import { detailOf } from '../../api/client'
import { useUpdateDrop } from '../../api/queries'
import type { Drop } from '../../api/types'
import { DESCRIPTION_LIMIT, NAME_LIMIT } from '../../lib/page'
import Button from '../ui/Button'
import { Input, Textarea } from '../ui/Input'

/**
 * NameForm is the Name section of the viewer's Settings: the drop's name and description, the two
 * settings that are typed rather than chosen, so they share one Save (design 2026-10-18 section 2).
 * Both are sent in one PATCH; an empty field is sent as "" and the server stores "none", which the
 * page's title no longer fills. Save waits for a change, and Enter in the name saves.
 *
 * Design system 1.15.0: no help text under Name, a 40px field and a four-line box with a 6px radius,
 * semibold labels, the description's count ("128 / 1,000 characters") only once you start typing in
 * it, and Save as the default-size Secondary button on the right.
 */
export default function NameForm({ drop }: { drop: Drop }) {
  const id = useId()
  const update = useUpdateDrop(drop.slug)
  const [name, setName] = useState(drop.name ?? '')
  const [description, setDescription] = useState(drop.description ?? '')
  // What was last saved, so Save waits for the next change rather than the next render of the drop.
  const [saved, setSaved] = useState({ name: drop.name ?? '', description: drop.description ?? '' })
  const changed = name !== saved.name || description !== saved.description
  const [typed, setTyped] = useState(false)

  function submit(e: FormEvent) {
    e.preventDefault()
    if (!changed || update.isPending) return
    const next = { name: name.trim(), description: description.trim() }
    update.mutate(next, {
      onSuccess: () => {
        setName(next.name)
        setDescription(next.description)
        setSaved(next)
        setTyped(false)
      },
    })
  }

  return (
    <form onSubmit={submit} className="space-y-3">
      <div>
        <label htmlFor={`${id}-name`} className="block text-sm font-semibold">
          Name
        </label>
        <Input id={`${id}-name`} value={name} maxLength={NAME_LIMIT} onChange={(e) => setName(e.target.value)} className="mt-1 h-10 w-full rounded-md" autoComplete="off" />
      </div>
      <div>
        <div className="flex items-baseline justify-between gap-2">
          <label htmlFor={`${id}-description`} className="block text-sm font-semibold">
            Description
          </label>
          <span id={`${id}-count`} aria-live="polite" hidden={!typed} className="text-xs text-muted-foreground tabular-nums">
            {description.length.toLocaleString('en-GB')} / {DESCRIPTION_LIMIT.toLocaleString('en-GB')} characters
          </span>
        </div>
        <Textarea
          id={`${id}-description`}
          value={description}
          maxLength={DESCRIPTION_LIMIT}
          rows={4}
          aria-describedby={typed ? `${id}-count` : undefined}
          onChange={(e) => {
            setDescription(e.target.value)
            setTyped(true)
          }}
          className="mt-1 w-full rounded-md"
        />
      </div>
      {update.isError && (
        <p role="alert" className="text-sm text-danger">
          {detailOf(update.error)}
        </p>
      )}
      <div className="flex justify-end">
        <Button type="submit" variant="secondary" disabled={!changed} loading={update.isPending}>
          Save
        </Button>
      </div>
    </form>
  )
}
