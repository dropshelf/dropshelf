import { useId, useState, type FormEvent } from 'react'
import { detailOf } from '../../api/client'
import { useAddPerson, useInstance, usePeople, useRemovePerson, useUpdateDrop } from '../../api/queries'
import type { Drop, Role, Visibility } from '../../api/types'
import { roleWords } from '../../lib/roles'
import Button from '../ui/Button'

const words: Record<Visibility, string> = {
  public: 'Everyone at the organisation',
  restricted: 'Only people you add',
  private: 'Only you',
}

const select = 'h-9 rounded-sm border border-input bg-card px-2 text-sm hover:border-input-hover focus-ring'

/**
 * SharingPanel is the two settings of design 2026-10-04 section 4: who can open the drop, and the
 * people added to it, each a viewer or an editor. The people list shows on every visibility,
 * because a grant counts on public and restricted alike: an editor deploys to a public drop as much
 * as to a restricted one, and a viewer added to a public drop keeps sight when it is restricted
 * later. While the drop is private (design 2026-10-18 section 4) the list is still shown, greyed,
 * under one sentence: the rows wait, and nobody on them can open it.
 *
 * It is the owner's and admins' alone, so the page renders it only for them.
 *
 * The address is sent as it was typed. Folding it to lower case is the server's decision, and doing
 * it here as well would only hide the moment the two rules disagree.
 */
export default function SharingPanel({ drop, embedded = false }: { drop: Drop; embedded?: boolean }) {
  const id = useId()
  const update = useUpdateDrop(drop.slug)
  // Private is offered once the instance has turned it on, and always shown on a drop that is private.
  const allowPrivate = useInstance().data?.visibility?.allowPrivate ?? false
  const choices = (Object.keys(words) as Visibility[]).filter((v) => v !== 'private' || allowPrivate || drop.visibility === 'private')
  const people = usePeople(drop.slug, true)
  const add = useAddPerson(drop.slug)
  const remove = useRemovePerson(drop.slug)
  const [email, setEmail] = useState('')
  const [role, setRole] = useState<Role>('viewer')

  function submit(e: FormEvent) {
    e.preventDefault()
    const v = email.trim()
    if (!v) return
    add.mutate({ email: v, role }, { onSuccess: () => setEmail('') })
  }

  const isPrivate = drop.visibility === 'private'
  const empty = isPrivate
    ? 'Nobody has been added. While the drop is private, only you and admins can open it.'
    : drop.visibility === 'restricted'
      ? 'Nobody has been added yet, so only you and admins can open it.'
      : 'Nobody has been added. Add an editor to let someone else deploy.'

  return (
    <section aria-labelledby={embedded ? undefined : `${id}-heading`} className="space-y-3">
      {!embedded && (
        <h2 id={`${id}-heading`} className="text-lg font-semibold">
          Sharing
        </h2>
      )}
      <div>
        <label htmlFor={`${id}-visibility`} className="text-sm font-medium">Who can open it</label>
        <select id={`${id}-visibility`} value={drop.visibility} disabled={update.isPending} onChange={(e) => update.mutate({ visibility: e.target.value as Visibility })} className={`mt-1 block ${select}`}>
          {choices.map((v) => <option key={v} value={v}>{words[v]}</option>)}
        </select>
        {update.isError && <p role="alert" className="mt-1 text-sm text-danger">{detailOf(update.error)}</p>}
      </div>
      <div className="space-y-2">
        <h3 className="text-sm font-medium">People</h3>
        {isPrivate && <p className="text-sm text-muted-foreground">Nobody on this list can open it while the drop is private.</p>}
        <form onSubmit={submit} className="flex flex-wrap items-end gap-2">
          <div className="text-sm">
            <label htmlFor={`${id}-invite`} className="font-medium">Invite by email</label>
            <input id={`${id}-invite`} type="email" value={email} onChange={(e) => setEmail(e.target.value)} className="mt-1 block h-9 w-56 rounded-sm border border-input bg-card px-3 text-sm hover:border-input-hover focus-ring" />
          </div>
          <select aria-label="Role for the invite" value={role} onChange={(e) => setRole(e.target.value as Role)} className={select}>
            {(Object.keys(roleWords) as Role[]).map((r) => <option key={r} value={r}>{roleWords[r]}</option>)}
          </select>
          <Button type="submit" disabled={add.isPending}>Add</Button>
        </form>
        {add.isError && <p role="alert" className="text-sm text-danger">{detailOf(add.error)}</p>}
        {remove.isError && <p role="alert" className="text-sm text-danger">{detailOf(remove.error)}</p>}
        {people.isPending && <p role="status" className="text-sm text-muted-foreground">Loading people</p>}
        {people.isError && <p role="alert" className="text-sm text-danger">The people this drop is shared with could not be read. {detailOf(people.error)}</p>}
        {people.isSuccess && people.data.items.length === 0 && <p className="text-sm text-muted-foreground">{empty}</p>}
        <ul aria-label="People" data-private={isPrivate || undefined} className={isPrivate ? 'space-y-1 text-sm opacity-60' : 'space-y-1 text-sm'}>
          {(people.data?.items ?? []).map((p) => (
            <li key={p.email} aria-label={p.email} className="flex flex-wrap items-center gap-2">
              <span>{p.email}</span>
              {p.user === null
                ? <span className="text-xs text-muted-foreground">Invited</span>
                : p.user.name && <span className="text-xs text-muted-foreground">{p.user.name}</span>}
              {/* Named with the address: a list of ten otherwise announces ten controls called Role
                  and ten buttons called Remove with nothing to tell them apart. */}
              <select aria-label={`Role of ${p.email}`} value={p.role} disabled={add.isPending} onChange={(e) => add.mutate({ email: p.email, role: e.target.value as Role })} className={select}>
                {(Object.keys(roleWords) as Role[]).map((r) => <option key={r} value={r}>{roleWords[r]}</option>)}
              </select>
              <button type="button" aria-label={`Remove ${p.email}`} className="text-xs text-danger underline" onClick={() => remove.mutate(p.email)}>Remove</button>
            </li>
          ))}
        </ul>
      </div>
    </section>
  )
}
