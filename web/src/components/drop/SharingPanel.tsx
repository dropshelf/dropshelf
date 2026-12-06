import { Building2, Lock, Users } from 'lucide-react'
import { useId, useState, type FormEvent, type ReactNode } from 'react'
import { useLocation } from 'react-router'
import { detailOf } from '../../api/client'
import { useAddPerson, useInstance, usePeople, useRemovePerson, useUpdateDrop } from '../../api/queries'
import type { Drop, Role, User, Visibility } from '../../api/types'
import InviteField, { EMAIL } from '../../deploy/InviteField'
import { useToast } from '../../hooks/useToast'
import Avatar from '../ui/Avatar'
import Button from '../ui/Button'
import { segRadio, segRadioTrack } from '../RetentionSelector'
import { entriesOf } from './entries'
import RoleMenu from './RoleMenu'
import { row } from './people'

// The choices always run in this order, each with its word and icon (design-system.html, Writing:
// Who can view). Organization is the API's public.
const ORDER: Visibility[] = ['private', 'restricted', 'public']
const vis: Record<Visibility, { word: string; icon: ReactNode; note: string }> = {
  private: { word: 'Private', icon: <Lock aria-hidden="true" />, note: 'Only the owner and admins can open it.' },
  restricted: { word: 'Restricted', icon: <Users aria-hidden="true" />, note: 'Only the people below, and admins, can open it.' },
  public: { word: 'Organization', icon: <Building2 aria-hidden="true" />, note: 'Every member can open it. Add people to let them edit.' },
}

/**
 * SharingPanel is Who can view in the viewer's Settings (design-system.html, Drop settings): the
 * segmented track of Private, Restricted and Organization, in that order, with one line on what the
 * choice means. Restricted and Organization add the people field New drop uses, with Share beside
 * it, and People with access. The list is kept while the drop is private and counts again once it
 * is shared, since a grant counts on every visibility.
 *
 * The people field suggests members from the drop's invite list, skipping the owner and the people
 * who have access already, and takes any other address as a chip. Can view or Can edit sits inside
 * it: Can view on a restricted drop, Can edit on an organization one, which every member can view
 * already. Share turns on once every entry is an address.
 *
 * The bell hands over the person who asked for access as addPerson in the route's state. Once the
 * list of people is in, they are a chip with Can view on a restricted drop, unless they are the
 * owner or have access already. An organization drop takes no chip, since every member can view it.
 * The owner still presses Share: nothing is added by itself.
 *
 * It is the owner's and admins' alone, so Settings renders it only for them. The address is sent as
 * it was typed: folding it to lower case is the server's decision.
 */
export default function SharingPanel({ drop, me }: { drop: Drop; me: User }) {
  const id = useId()
  const toast = useToast()
  const update = useUpdateDrop(drop.slug)
  // Private is offered once the instance has turned it on, and always shown on a drop that is private.
  const allowPrivate = useInstance().data?.visibility?.allowPrivate ?? false
  const choices = ORDER.filter((v) => v !== 'private' || allowPrivate || drop.visibility === 'private')
  const people = usePeople(drop.slug, true)
  const add = useAddPerson(drop.slug)
  const remove = useRemovePerson(drop.slug)

  // The addresses already entered are chips; draft is what is still being typed after them.
  const [emails, setEmails] = useState<string[]>([])
  const [draft, setDraft] = useState('')
  const [role, setRole] = useState<Role | null>(null)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)

  const shared = drop.visibility !== 'private'
  const roleNow: Role = role ?? (drop.visibility === 'public' ? 'editor' : 'viewer')
  const typed = entriesOf(`${draft},`).done
  const tokens = [...emails, ...typed.filter((t) => !emails.some((e) => e.toLowerCase() === t.toLowerCase()))]
  const bad = tokens.filter((t) => !EMAIL.test(t))
  const listed = [drop.owner.email, ...(people.data?.items ?? []).map((p) => p.email)]
  const has = new Set(listed.map((e) => e.toLowerCase()))

  const location = useLocation()
  const handed = (location.state as { addPerson?: { email?: string } } | null)?.addPerson?.email ?? ''
  // Taken once per navigation, while rendering, once the list is in (react.dev, adjusting state on
  // a change). It joins any chips already typed, and the role starts at Can view again. With no list
  // there is no chip: the person may have Can edit already, and Share would send Can view over it.
  // The route is left as it is, since a new entry would make the viewer move focus again.
  const [took, setTook] = useState('')
  if (handed && took !== location.key && people.data) {
    setTook(location.key)
    if (drop.visibility === 'restricted' && !has.has(handed.toLowerCase())) {
      setEmails((now) => (now.some((e) => e.toLowerCase() === handed.toLowerCase()) ? now : [...now, handed]))
      setRole(null)
    }
  }

  async function invite(e: FormEvent) {
    e.preventDefault()
    if (!tokens.length || bad.length) return
    setBusy(true)
    const added: string[] = []
    try {
      for (const t of tokens) {
        if (has.has(t.toLowerCase())) continue
        // Can view by default goes without a role: the server makes a new person a viewer and keeps
        // the role of one already added, whom a stale list did not show.
        await add.mutateAsync(role === null && roleNow === 'viewer' ? { email: t } : { email: t, role: roleNow })
        added.push(t)
      }
      setEmails([])
      setDraft('')
      setRole(null)
      setError('')
      toast.show(added.length === 0 ? 'Everyone you entered already has access' : `Added ${added.length === 1 ? added[0] : `${added.length} people`}`)
    } catch (err) {
      setError(detailOf(err as Error))
    } finally {
      setBusy(false)
    }
  }

  const owner = drop.owner
  return (
    <div className="grid gap-3">
      <fieldset className="grid gap-2">
        <legend className="sr-only">Who can view</legend>
        <div className={segRadioTrack}>
          {choices.map((v) => (
            <label key={v} className={segRadio}>
              <input type="radio" name={`${id}-vis`} aria-label={vis[v].word} className="sr-only" checked={drop.visibility === v} disabled={update.isPending} onChange={() => update.mutate({ visibility: v })} />
              {vis[v].icon}
              {vis[v].word}
            </label>
          ))}
        </div>
        {/* Restricted needs no line: the people list right below says who can open it. */}
        {drop.visibility !== 'restricted' && <p className="text-xs text-text-muted">{vis[drop.visibility].note}</p>}
      </fieldset>
      {update.isError && (
        <p role="alert" className="text-label text-danger">
          {detailOf(update.error)}
        </p>
      )}
      {shared && (
        <>
          <form onSubmit={invite} noValidate autoComplete="off" className="flex items-start gap-1.5">
            <div className="min-w-0 flex-1">
              <InviteField
                id={`${id}-invite`}
                slug={drop.slug}
                exclude={listed}
                value={{ emails, role: roleNow }}
                onChange={(v) => {
                  setEmails(v.emails)
                  if (v.role !== roleNow) setRole(v.role)
                  setError('')
                }}
                onDraft={setDraft}
                listLabel="Addresses to invite"
                inputLabel="Emails to invite, or members by name, separated by commas or spaces"
                roleLabel="Access for the people you invite"
              />
            </div>
            <Button type="submit" disabled={!tokens.length || bad.length > 0 || busy}>
              Share
            </Button>
          </form>
          {error && (
            <p role="alert" className="text-xs text-danger">
              {error}
            </p>
          )}
          {remove.isError && (
            <p role="alert" className="text-label text-danger">
              {detailOf(remove.error)}
            </p>
          )}
          {people.isPending && (
            <p role="status" className="text-label text-text-muted">
              Loading people
            </p>
          )}
          {people.isError && (
            <p role="alert" className="text-label text-danger">
              The people this drop is shared with could not be read. {detailOf(people.error)}
            </p>
          )}
          <ul aria-label="People with access" className="grid">
            <li className={row}>
              <Avatar name={owner.name} email={owner.email} userId={owner.id} size={28} />
              <span className="grid min-w-0">
                <b className="truncate text-label font-medium">
                  {owner.name || owner.email}
                  {owner.id === me.id && ' (you)'}
                </b>
                <span className="truncate text-xs text-text-muted">{owner.email}</span>
              </span>
              <span className="pr-2 text-xs text-text-muted">Owner</span>
            </li>
            {(people.data?.items ?? []).map((p) => (
              <li key={p.email} aria-label={p.email} className={row}>
                <Avatar name={p.user?.name ?? ''} email={p.email} userId={p.user?.id} size={28} />
                <span className="grid min-w-0">
                  {p.user ? (
                    <b className="truncate text-label font-medium">{p.user.name || p.email}</b>
                  ) : (
                    // Someone who has not signed in yet is listed by address.
                    <b className="truncate text-label font-medium">
                      {p.email} <i className="text-xs font-normal text-text-muted not-italic">(Not signed in yet)</i>
                    </b>
                  )}
                  {drop.visibility === 'public' && p.role === 'viewer' ? (
                    <span className="truncate text-xs text-warning">Every member can view already</span>
                  ) : (
                    p.user && <span className="truncate text-xs text-text-muted">{p.email}</span>
                  )}
                </span>
                {/* Named with the address: a list of ten otherwise announces ten menus with nothing
                    to tell them apart. */}
                <RoleMenu label={`Access for ${p.email}`} value={p.role} disabled={add.isPending || remove.isPending} onChange={(role) => add.mutate({ email: p.email, role })} onRemove={() => remove.mutate(p.email)} className="h-7" />
              </li>
            ))}
          </ul>
          {add.isError && !busy && (
            <p role="alert" className="text-label text-danger">
              {detailOf(add.error)}
            </p>
          )}
        </>
      )}
    </div>
  )
}
