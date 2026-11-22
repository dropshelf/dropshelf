import { useEffect, useId, useRef, useState, type FormEvent } from 'react'
import { detailOf } from '../../api/client'
import { useUpdateDrop } from '../../api/queries'
import type { Drop, Instance } from '../../api/types'
import { slugTones, useSlugCheck } from '../../hooks/useSlugCheck'
import { DESCRIPTION_LIMIT, NAME_LIMIT } from '../../lib/page'
import Suggestions from '../Suggestions'
import Button from '../ui/Button'
import { Input, Textarea } from '../ui/Input'

/**
 * DetailsForm is the first section of the viewer's Settings (design-system.html, Drop settings): the drop's name, its address and its description, the three settings that are typed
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
  const { note, ok, suggestions } = useSlugCheck(slug, slugChanged)
  const slugOk = !slugChanged || ok
  const canSave = (textChanged || slugChanged) && slugOk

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

  const label = 'text-label font-medium'
  return (
    <form onSubmit={submit} className="grid gap-3">
      <div className="grid gap-1.5">
        <label htmlFor={`${id}-name`} className={label}>
          Name
        </label>
        <Input id={`${id}-name`} value={name} maxLength={NAME_LIMIT} onChange={(e) => setName(e.target.value)} placeholder={drop.slug} className="w-full" autoComplete="off" />
      </div>
      <div className="grid gap-1.5">
        <label htmlFor={`${id}-slug`} className={label}>
          Address
        </label>
        {/* The address name and the base domain are one bordered box with one focus ring, so its
            right edge always shows. */}
        <div className="flex h-8 items-stretch overflow-hidden rounded-md border border-line-field bg-surface transition-[border-color,box-shadow] duration-[120ms] hover:border-text-muted has-[input:focus]:border-focus has-[input:focus]:shadow-[0_0_0_3px_color-mix(in_srgb,var(--focus)_22%,transparent)]">
          <input
            id={`${id}-slug`}
            value={slug}
            onChange={(e) => {
              setSlug(e.target.value.trim())
              setAsking(false)
            }}
            aria-describedby={slugChanged ? `${id}-note` : undefined}
            className="h-full min-w-0 flex-1 bg-transparent px-2.5 font-mono text-xs text-text outline-none"
            autoComplete="off"
            spellCheck={false}
          />
          <span className="grid shrink-0 place-items-center bg-sunken px-2.5 font-mono text-xs whitespace-nowrap text-text-muted shadow-[inset_1px_0_0_var(--line)]">.{instance.baseDomain}</span>
        </div>
        {/* Nothing while the address is unchanged; a live note once it is being changed. */}
        <p id={`${id}-note`} aria-live="polite" className={`text-xs empty:hidden ${note ? slugTones[note.tone] : ''}`}>
          {note?.text}
        </p>
        {suggestions && <Suggestions suggestions={suggestions} onPick={setSlug} />}
      </div>
      <div className="grid gap-1.5">
        <div className="flex items-baseline justify-between gap-2">
          <label htmlFor={`${id}-description`} className={label}>
            Description
          </label>
          <span id={`${id}-count`} aria-live="polite" hidden={!typed} className="text-xs text-text-muted tabular-nums">
            {description.length.toLocaleString('en-GB')} / {DESCRIPTION_LIMIT.toLocaleString('en-GB')} characters
          </span>
        </div>
        <Textarea
          id={`${id}-description`}
          value={description}
          maxLength={DESCRIPTION_LIMIT}
          rows={4}
          placeholder="What is this drop for?"
          aria-describedby={typed ? `${id}-count` : undefined}
          onChange={(e) => {
            setDescription(e.target.value)
            setTyped(true)
          }}
          className="w-full"
        />
      </div>
      {update.isError && (
        <p role="alert" className="text-label text-danger">
          {detailOf(update.error)}
        </p>
      )}
      {asking && canSave ? (
        // A confirm callout: a soft amber fill, no border.
        <div role="group" aria-label="Confirm the new address" className="grid gap-2 rounded-md bg-warning-soft px-3 py-2.5 text-label">
          <p>
            <b className="font-mono font-semibold">
              {drop.slug}.{instance.baseDomain}
            </b>{' '}
            stops working at once, and anyone can take that name. Links to it break.
          </p>
          <div className="flex flex-wrap justify-end gap-1.5">
            <Button variant="secondary" size="sm" onClick={() => setAsking(false)}>
              Cancel
            </Button>
            <Button ref={confirm} type="submit" size="sm" loading={update.isPending}>
              Save and change to {slug}
            </Button>
          </div>
        </div>
      ) : (
        <div className="flex justify-end">
          <Button type="submit" size="sm" disabled={!canSave} loading={update.isPending}>
            Save
          </Button>
        </div>
      )}
    </form>
  )
}
