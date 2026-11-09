import { useEffect, useId, useRef, useState, type FormEvent } from 'react'
import { detailOf } from '../../api/client'
import { useSlugAvailability, useUpdateDrop } from '../../api/queries'
import type { Drop, Instance } from '../../api/types'
import { useDebounced } from '../../hooks/useDebounced'
import { DESCRIPTION_LIMIT, NAME_LIMIT } from '../../lib/page'
import { SLUG_RULE, slugShape } from '../../lib/slug'
import Suggestions from '../Suggestions'
import Button from '../ui/Button'
import { Input, Textarea } from '../ui/Input'

/**
 * DetailsForm is the first section of the viewer's Settings (design/components/drop-viewer.md,
 * Settings 1): the drop's name, its address and its description, the three settings that are typed
 * rather than chosen, under one Save. The server takes all three in one PATCH and checks every field
 * before it writes any, so a request that is half wrong changes nothing.
 *
 * The address is checked as it is typed, with suggestions under a taken name, and says nothing while
 * it is unchanged. Changing it asks once, in place, before saving, since the old address stops working
 * at once; the caller then follows the new address. Save waits for a change, and for an address that
 * could be taken; an empty name or description is sent as "" and the server stores none.
 */
export default function DetailsForm({ drop, instance, onRenamed }: { drop: Drop; instance: Instance; onRenamed: (slug: string) => void }) {
  const id = useId()
  const update = useUpdateDrop(drop.slug)
  const [name, setName] = useState(drop.name ?? '')
  const [description, setDescription] = useState(drop.description ?? '')
  const [slug, setSlug] = useState(drop.slug)
  // What was last saved, so Save waits for the next change rather than the next render of the drop.
  const [saved, setSaved] = useState({ name: drop.name ?? '', description: drop.description ?? '' })
  const [typed, setTyped] = useState(false)
  const [asking, setAsking] = useState(false)
  const confirm = useRef<HTMLButtonElement>(null)
  // The question takes the focus when it opens, so the keyboard answers it next.
  useEffect(() => {
    if (asking) confirm.current?.focus()
  }, [asking])

  const textChanged = name !== saved.name || description !== saved.description
  const slugChanged = slug !== drop.slug
  const shape = slugShape(slug)
  const debounced = useDebounced(slug, 300)
  const settled = debounced === slug
  const check = useSlugAvailability(debounced, slugChanged && settled && slugShape(debounced) === 'ok')
  // A check that could not be made is "not known" rather than a refusal: the server has the last word.
  const slugOk = !slugChanged || (shape === 'ok' && settled && (check.isError || (check.data?.available ?? false)))
  const canSave = (textChanged || slugChanged) && slugOk

  let note = ''
  if (!slugChanged) note = ''
  else if (shape !== 'ok') note = SLUG_RULE
  else if (!settled || check.isPending) note = 'Checking that name'
  else if (check.isError) note = 'That name could not be checked, so the server may still refuse it.'
  else if (check.data?.available) note = 'Available'
  else if (check.data?.reason === 'taken') note = 'Already in use by another drop.'
  else if (check.data?.reason === 'reserved') note = 'This name is reserved on this instance.'
  else note = 'This name is not valid.'
  const tone = slugChanged && settled && check.data?.available ? 'text-success' : slugChanged && (shape !== 'ok' || check.data?.available === false) ? 'text-danger' : 'text-muted-foreground'

  function submit(e: FormEvent) {
    e.preventDefault()
    if (!canSave || update.isPending) return
    if (slugChanged && !asking) return setAsking(true)
    const next = { name: name.trim(), description: description.trim() }
    update.mutate(
      { ...(textChanged ? next : {}), ...(slugChanged ? { slug } : {}) },
      {
        onSuccess: (d) => {
          setName(next.name)
          setDescription(next.description)
          setSaved(next)
          setTyped(false)
          setAsking(false)
          if (d.slug !== drop.slug) onRenamed(d.slug)
        },
      },
    )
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
        <label htmlFor={`${id}-slug`} className="block text-sm font-semibold">
          Address
        </label>
        {/* The address name in one field, the base domain fixed at its end. No focus ring: its border
            darkens to the hover grey while it is being typed in. */}
        <div className="mt-1 flex h-10 items-center overflow-hidden rounded-md border border-input bg-card hover:border-input-hover has-[input:focus]:border-input-hover">
          <input
            id={`${id}-slug`}
            value={slug}
            onChange={(e) => {
              setSlug(e.target.value.trim())
              setAsking(false)
            }}
            aria-describedby={slugChanged ? `${id}-note` : undefined}
            className="h-full min-w-0 flex-1 bg-transparent pl-3 font-mono text-label outline-none"
            autoComplete="off"
            spellCheck={false}
          />
          <span className="px-3 font-mono text-label whitespace-nowrap text-muted-foreground">.{instance.baseDomain}</span>
        </div>
        {/* Nothing while the address is unchanged; a live note once it is being changed. */}
        <p id={`${id}-note`} aria-live="polite" className={`text-xs ${tone} ${note ? 'mt-1' : ''}`}>
          {note}
        </p>
        {slugChanged && check.data?.reason === 'taken' && settled && <Suggestions suggestions={check.data.suggestions ?? []} onPick={setSlug} />}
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
      {asking && canSave ? (
        <div role="group" aria-label="Confirm the new address" className="space-y-2 rounded-md border border-warning-line bg-warning-soft p-3 text-label">
          <p>
            <b className="font-mono font-semibold">
              {drop.slug}.{instance.baseDomain}
            </b>{' '}
            stops working at once, and anyone can take that name. Links to it break.
          </p>
          <div className="flex flex-wrap justify-end gap-2">
            <Button variant="outline" size="sm" onClick={() => setAsking(false)}>
              Cancel
            </Button>
            <Button ref={confirm} type="submit" size="sm" loading={update.isPending}>
              Save and change to {slug}
            </Button>
          </div>
        </div>
      ) : (
        <div className="flex justify-end">
          <Button type="submit" variant="secondary" disabled={!canSave} loading={update.isPending}>
            Save
          </Button>
        </div>
      )}
    </form>
  )
}
