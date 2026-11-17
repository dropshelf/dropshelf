import { X } from 'lucide-react'
import { useId, useRef, useState, type FormEvent, type KeyboardEvent } from 'react'
import { detailOf } from '../../api/client'
import { useAddPerson, useInstance, useInvitable, usePeople, useRemovePerson, useUpdateDrop } from '../../api/queries'
import type { Drop, Person, Role, User, Visibility } from '../../api/types'
import { useDebounced } from '../../hooks/useDebounced'
import { useToast } from '../../hooks/useToast'
import Avatar from '../ui/Avatar'
import { entriesOf } from './entries'
import { cn } from '../ui/cn'

// The chips always run in this order (design system 1.15.0, Writing: Who can view).
const ORDER: Visibility[] = ['private', 'restricted', 'public']
const label: Record<Visibility, string> = { private: 'Private', restricted: 'Restricted', public: 'Public' }
const help: Partial<Record<Visibility, string>> = {
  restricted: 'Only the people below, and admins, can open it.',
  public: 'Every member can open it. Invite people to let them edit.',
}
const roleLabel: Record<Role, string> = { viewer: 'Can view', editor: 'Can edit' }

// A bare address. Whether it belongs to the organisation is the server's decision, which answers in
// its own words; this only keeps Invite off until every entry could be one.
const EMAIL = /^[^\s@,]+@[^\s@,]+\.[^\s@,]+$/

// One segment of the same compact track as Online availability (design system 1.30.0): 30px in a 34px
// track, the chosen one raised on the card surface. A real radio with sr-only styling, so it is reachable
// and the arrow keys move between the three.
const chip =
  'inline-flex h-[30px] min-w-0 flex-1 cursor-pointer items-center justify-center rounded-inner px-2 text-label font-medium text-muted-foreground transition-colors duration-[120ms] hover:text-foreground has-[:checked]:bg-card has-[:checked]:font-semibold has-[:checked]:text-foreground has-[:checked]:shadow-sm has-[:focus-visible]:outline-2 has-[:focus-visible]:outline-offset-2 has-[:focus-visible]:outline-ring has-[:disabled]:cursor-not-allowed motion-reduce:transition-none dark:has-[:checked]:bg-pressed'
// [field-sizing:content] fits a menu to the choice it shows, so the field keeps the room.
const menu = 'h-[30px] cursor-pointer rounded-md border border-input bg-card pr-8 pl-2 text-label [field-sizing:content] hover:border-input-hover outline-none focus:border-ring'

const tokensOf = (v: string) => v.split(',').map((s) => s.trim()).filter(Boolean)

/**
 * SharingPanel is Who can view, the third section of the viewer's Settings
 * (design/components/drop-viewer.md, Settings 3): a segmented track of Private, Restricted and
 * Public, in that order, the same compact track as Online availability. Private shows nothing more. Restricted and Public show who can open it, an invite
 * field and People with access. The list is kept while the drop is private and counts again once it
 * is shared, since a grant counts on every visibility.
 *
 * The invite field takes comma-separated addresses. Its role menu comes in with the first letter
 * typed (Can view on a restricted drop, Can edit on a public one, which everyone can view already),
 * and members who match what is typed are suggested, by name or address, on a restricted drop as
 * on a public one (useInvitable). Invite turns on once every entry is an address.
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

  // The addresses already entered show as pills; draft is what is being typed after them.
  const [emails, setEmails] = useState<string[]>([])
  const [draft, setDraft] = useState('')
  const [role, setRole] = useState<Role | null>(null)
  const [active, setActive] = useState(-1)
  const [listOpen, setListOpen] = useState(false)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const field = useRef<HTMLInputElement>(null)

  const shared = drop.visibility !== 'private'
  const roleNow: Role = role ?? (drop.visibility === 'public' ? 'editor' : 'viewer')
  const tokens = [...emails, ...tokensOf(draft)]
  const bad = tokens.filter((t) => !EMAIL.test(t))
  const listed = new Set([drop.owner.email.toLowerCase(), ...(people.data?.items ?? []).map((p) => p.email.toLowerCase())])

  const query = useDebounced(draft.trim(), 150)
  const found = useInvitable(drop.slug, query, shared && listOpen && query.length > 0)
  const taken = new Set(tokens.map((t) => t.toLowerCase()))
  const suggestions = query ? (found.data ?? []).filter((u) => !listed.has(u.email.toLowerCase()) && !taken.has(u.email.toLowerCase())).slice(0, 4) : []
  const showList = listOpen && suggestions.length > 0

  function say(entries: string[]) {
    setError(entries.length === 0 ? '' : entries.length === 1 ? `“${entries[0]}” is not an email address.` : `${entries.length} entries are not email addresses.`)
  }

  // commit turns typed entries into pills, once each, and keeps whatever is left to type.
  function commit(parts: string[], rest = '') {
    const next = [...emails]
    for (const t of parts.map((x) => x.trim()).filter(Boolean)) if (!next.some((e) => e.toLowerCase() === t.toLowerCase())) next.push(t)
    setEmails(next)
    setDraft(rest)
    setActive(-1)
    if (!next.some((t) => !EMAIL.test(t))) setError('')
    return next
  }

  function unpill(email: string) {
    const next = emails.filter((e) => e !== email)
    setEmails(next)
    if (!next.some((t) => !EMAIL.test(t))) setError('')
    field.current?.focus()
  }

  function pick(email: string) {
    commit([email])
    field.current?.focus()
  }

  async function invite(e: FormEvent) {
    e.preventDefault()
    if (!tokens.length || bad.length) return say(bad)
    setBusy(true)
    const added: string[] = []
    try {
      for (const t of tokens) {
        if (listed.has(t.toLowerCase())) continue
        await add.mutateAsync({ email: t, role: roleNow })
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

  function onKey(e: KeyboardEvent<HTMLInputElement>) {
    const n = suggestions.length
    if ((e.key === 'ArrowDown' || e.key === 'ArrowUp') && n) {
      e.preventDefault()
      setListOpen(true)
      setActive((a) => (a + (e.key === 'ArrowDown' ? 1 : -1) + n) % n)
    } else if (e.key === 'Enter' && showList && active >= 0) {
      e.preventDefault()
      pick(suggestions[active].email)
    } else if (e.key === 'Enter' && draft.trim()) {
      // Enter puts what was typed in a pill; with nothing typed, it sends the form.
      e.preventDefault()
      say(commit([draft]).filter((t) => !EMAIL.test(t)))
    } else if (e.key === 'Backspace' && draft === '' && emails.length) {
      e.preventDefault()
      setEmails(emails.slice(0, -1))
    } else if (e.key === 'Escape' && showList) {
      // The suggestions close before the viewer does.
      e.preventDefault()
      e.stopPropagation()
      setListOpen(false)
    }
  }

  function changeAccess(p: Person, value: string) {
    if (value === 'remove') remove.mutate(p.email)
    else add.mutate({ email: p.email, role: value as Role })
  }

  const owner = drop.owner
  return (
    <div className="space-y-3">
      <fieldset>
        <legend className="sr-only">Who can view</legend>
        <div className="flex gap-0.5 rounded-md border bg-muted p-0.5">
          {choices.map((v) => (
            <label key={v} className={chip}>
              <input type="radio" name={`${id}-vis`} aria-label={label[v]} className="sr-only" checked={drop.visibility === v} disabled={update.isPending} onChange={() => update.mutate({ visibility: v })} />
              {label[v]}
            </label>
          ))}
        </div>
      </fieldset>
      {update.isError && <p role="alert" className="text-sm text-danger">{detailOf(update.error)}</p>}
      {shared && (
        <>
          <p className="text-xs text-muted-foreground">{help[drop.visibility]}</p>
          <form onSubmit={invite} noValidate autoComplete="off" className="flex items-start gap-2">
            {/* The box grows with its pills, so every address entered stays in sight. The field
                takes the rest of the last row, so a click there puts the caret in it. */}
            <div
              className={cn('relative flex min-h-10 min-w-0 flex-1 items-start gap-1.5 rounded-md border bg-card py-1 pr-1 pl-2 has-[input:focus]:border-ring', error ? 'border-danger has-[input:focus]:border-danger' : 'border-input hover:border-input-hover')}
            >
              <ul aria-label="Addresses to invite" className="flex min-w-0 flex-1 flex-wrap items-center gap-1 py-px">
                {emails.map((em) => {
                  const ok = EMAIL.test(em)
                  return (
                    <li key={em} className={cn('inline-flex h-7 max-w-full items-center gap-1 rounded-full border pr-1 pl-2.5 text-label', ok ? 'border-border bg-card text-foreground' : 'border-danger-line bg-danger-soft text-danger')}>
                      <span className="truncate">{em}</span>
                      <button type="button" aria-label={`Remove ${em}`} onClick={() => unpill(em)} className="grid size-5 shrink-0 place-items-center rounded-full text-muted-foreground hover:bg-pressed hover:text-foreground focus-ring">
                        <X aria-hidden="true" className="size-3" />
                      </button>
                    </li>
                  )
                })}
                <li className="flex min-w-32 flex-1">
                  <input
                    ref={field}
                    id={`${id}-invite`}
                    type="text"
                    value={draft}
                    placeholder={emails.length ? '' : 'Add people by email'}
                    aria-label="Emails to invite, separated by commas or spaces"
                    role="combobox"
                    aria-autocomplete="list"
                    aria-expanded={showList}
                    aria-controls={`${id}-suggestions`}
                    aria-activedescendant={showList && active >= 0 ? `${id}-s${active}` : undefined}
                    aria-invalid={error ? true : undefined}
                    aria-describedby={error ? `${id}-error` : undefined}
                    spellCheck={false}
                    // The browser's own suggestions (saved addresses, past entries) would cover the members
                    // list, so they are off; the password managers' hints too.
                    autoComplete="off"
                    name="invite-addresses"
                    data-1p-ignore=""
                    data-lpignore="true"
                    data-form-type="other"
                    // While the suggestions are open, Escape closes them and leaves the viewer open.
                    data-escape-stays={showList ? '' : undefined}
                    onChange={(e) => {
                      const v = e.target.value
                      setListOpen(true)
                      setActive(-1)
                      // A comma, or a space after an address, typed or pasted, closes each entry before it into a pill.
                      const { done, rest } = entriesOf(v)
                      if (done.length) {
                        commit(done, rest)
                      } else {
                        setDraft(v)
                        if (error && EMAIL.test(v.trim()) && !emails.some((t) => !EMAIL.test(t))) setError('')
                      }
                    }}
                    onKeyDown={onKey}
                    onBlur={() => {
                      setListOpen(false)
                      const all = draft.trim() ? commit([draft]) : emails
                      say(all.filter((t) => !EMAIL.test(t)))
                    }}
                    className="h-7 min-w-0 flex-1 bg-transparent text-sm outline-none placeholder:text-muted-foreground"
                  />
                </li>
              </ul>
              {(emails.length > 0 || draft.length > 0) && (
                <select aria-label="Access for the people you invite" value={roleNow} onChange={(e) => setRole(e.target.value as Role)} className={cn(menu, 'shrink-0')}>
                  <option value="viewer">Can view</option>
                  <option value="editor">Can edit</option>
                </select>
              )}
              <div id={`${id}-suggestions`} role="listbox" aria-label="Suggestions" hidden={!showList} className="absolute top-[calc(100%+4px)] -right-px -left-px z-10 rounded-card border bg-popover p-1 shadow-lg">
                {suggestions.map((u, i) => (
                  <div
                    key={u.id}
                    id={`${id}-s${i}`}
                    role="option"
                    aria-selected={i === active}
                    // The focus stays in the field (aria-activedescendant names the option).
                    tabIndex={-1}
                    // mousedown, so the pick lands before the field loses focus
                    onMouseDown={(e) => {
                      e.preventDefault()
                      pick(u.email)
                    }}
                    className="flex cursor-pointer items-center gap-2.5 rounded-md px-2 py-1.5 hover:bg-muted aria-selected:bg-muted"
                  >
                    <Avatar name={u.name} email={u.email} userId={u.id} />
                    <span className="min-w-0 flex-1">
                      <b className="block truncate text-label font-semibold">{u.name || u.email}</b>
                      <span className="block truncate text-xs text-muted-foreground">{u.email}</span>
                    </span>
                  </div>
                ))}
              </div>
            </div>
            <button
              type="submit"
              disabled={!tokens.length || bad.length > 0 || busy}
              className="h-10 shrink-0 rounded-md bg-primary px-3.5 text-sm font-semibold text-primary-foreground transition-colors duration-[120ms] hover:bg-primary-hover focus-ring disabled:cursor-not-allowed disabled:border disabled:border-border disabled:bg-muted disabled:text-muted-foreground"
            >
              Invite
            </button>
          </form>
          {error && <p id={`${id}-error`} role="alert" className="text-xs text-danger">{error}</p>}
          {remove.isError && <p role="alert" className="text-sm text-danger">{detailOf(remove.error)}</p>}
          <h4 className="pt-1 text-sm font-semibold">People with access</h4>
          {people.isPending && <p role="status" className="text-sm text-muted-foreground">Loading people</p>}
          {people.isError && <p role="alert" className="text-sm text-danger">The people this drop is shared with could not be read. {detailOf(people.error)}</p>}
          <ul aria-label="People with access" className="grid">
            <li className="flex min-h-12 items-center gap-2.5 py-1">
              <Avatar name={owner.name} email={owner.email} userId={owner.id} size={32} />
              <span className="min-w-0 flex-1">
                <b className="block truncate text-label font-semibold">{owner.name || owner.email}{owner.id === me.id && ' (you)'}</b>
                <span className="block truncate text-xs text-muted-foreground">{owner.email}</span>
              </span>
              <span className="pr-2 text-label text-muted-foreground">Owner</span>
            </li>
            {(people.data?.items ?? []).map((p) => (
              <li key={p.email} aria-label={p.email} className="flex min-h-12 items-center gap-2.5 py-1">
                <Avatar name={p.user?.name ?? ''} email={p.email} userId={p.user?.id} size={32} />
                <span className="min-w-0 flex-1">
                  {p.user ? (
                    <b className="block truncate text-label font-semibold">{p.user.name || p.email}</b>
                  ) : (
                    // Someone who has not signed in yet is listed by address.
                    <b className="block truncate text-label font-semibold">
                      {p.email} <i className="text-xs font-normal text-muted-foreground not-italic">(Not signed in yet)</i>
                    </b>
                  )}
                  {drop.visibility === 'public' && p.role === 'viewer' ? (
                    <span className="block truncate text-xs text-warning">Every member can view already</span>
                  ) : (
                    p.user && <span className="block truncate text-xs text-muted-foreground">{p.email}</span>
                  )}
                </span>
                {/* Named with the address: a list of ten otherwise announces ten menus with nothing
                    to tell them apart. */}
                <select aria-label={`Access for ${p.email}`} value={p.role} disabled={add.isPending || remove.isPending} onChange={(e) => changeAccess(p, e.target.value)} className={cn(menu, 'border-transparent bg-transparent hover:border-input')}>
                  <option value="editor">{roleLabel.editor}</option>
                  <option value="viewer">{roleLabel.viewer}</option>
                  <option disabled>──────</option>
                  <option value="remove">Remove</option>
                </select>
              </li>
            ))}
          </ul>
          {add.isError && !busy && <p role="alert" className="text-sm text-danger">{detailOf(add.error)}</p>}
        </>
      )}
    </div>
  )
}
