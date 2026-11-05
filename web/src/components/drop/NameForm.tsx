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
 */
export default function NameForm({ drop }: { drop: Drop }) {
  const id = useId()
  const update = useUpdateDrop(drop.slug)
  const [name, setName] = useState(drop.name ?? '')
  const [description, setDescription] = useState(drop.description ?? '')
  // What was last saved, so Save waits for the next change rather than the next render of the drop.
  const [saved, setSaved] = useState({ name: drop.name ?? '', description: drop.description ?? '' })
  const changed = name !== saved.name || description !== saved.description

  function submit(e: FormEvent) {
    e.preventDefault()
    if (!changed || update.isPending) return
    const next = { name: name.trim(), description: description.trim() }
    update.mutate(next, {
      onSuccess: () => {
        setName(next.name)
        setDescription(next.description)
        setSaved(next)
      },
    })
  }

  return (
    <form onSubmit={submit} className="space-y-3">
      <div>
        <label htmlFor={`${id}-name`} className="block text-sm font-medium">
          Name
        </label>
        <Input id={`${id}-name`} value={name} maxLength={NAME_LIMIT} onChange={(e) => setName(e.target.value)} aria-describedby={`${id}-name-hint`} className="mt-1 w-full" autoComplete="off" />
        <p id={`${id}-name-hint`} className="mt-1 text-xs text-muted-foreground">
          Shown in the Overview. From the page's title until you change it; the address is not this.
        </p>
      </div>
      <div>
        <div className="flex items-baseline justify-between">
          <label htmlFor={`${id}-description`} className="block text-sm font-medium">
            Description
          </label>
          <span className="font-mono text-micro text-muted-foreground tabular-nums">
            {description.length} / {DESCRIPTION_LIMIT}
          </span>
        </div>
        <Textarea id={`${id}-description`} value={description} maxLength={DESCRIPTION_LIMIT} rows={3} onChange={(e) => setDescription(e.target.value)} className="mt-1 w-full" />
      </div>
      {update.isError && (
        <p role="alert" className="text-sm text-danger">
          {detailOf(update.error)}
        </p>
      )}
      <Button type="submit" size="sm" disabled={!changed} loading={update.isPending}>
        Save
      </Button>
    </form>
  )
}
