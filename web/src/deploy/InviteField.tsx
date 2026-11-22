import { CircleAlert, Mail, X } from 'lucide-react'
import { useRef, useState } from 'react'
import { useInvitable, useInvitableMembers } from '../api/queries'
import type { Owner, Role } from '../api/types'
import { entriesOf } from '../components/drop/entries'
import Avatar from '../components/ui/Avatar'
import { cn } from '../components/ui/cn'
import { useDebounced } from '../hooks/useDebounced'
import { firstName } from '../lib/people'

// A bare address. Whether it belongs to the organisation is the server's decision; this only marks
// what cannot be one.
export const EMAIL = /^[^\s@,]+@[^\s@,]+\.[^\s@,]+$/

export type Invites = { emails: string[]; role: Role }

/**
 * roleBtn is the Can view / Can edit control (design-system.html, People field, .rolebtn): plain
 * muted text with the shared chevron, a light fill on hover, sized to the choice it shows; the caller
 * gives its height. It is a native select, so the keyboard and screen readers get the platform's own menu.
 */
export const roleBtn =
  'shrink-0 cursor-pointer rounded-md border-0 bg-transparent pr-[22px] pl-2 text-xs font-medium text-text-muted [field-sizing:content] [background-position:right_6px_center] [background-size:13px_13px] transition-colors duration-[120ms] outline-none hover:bg-hover hover:text-text focus-ring disabled:cursor-not-allowed disabled:opacity-50 motion-reduce:transition-none'

/**
 * InviteField is the people field (design-system.html, People field): who can open a Restricted drop,
 * in New drop and in a drop's Settings. Chips and the text being typed share one box with one focus
 * ring, and Can view or Can edit sits inside it at the right.
 *
 * Members matching what is typed are suggested by name or email: with a slug, from the drop's own
 * invite list (GET /api/v1/drops/{slug}/invitable), else from every member (GET /api/v1/invitable),
 * which is what New drop has before the drop exists. exclude are addresses never suggested, the
 * owner and the people who have access already. Arrow keys move through the suggestions and Enter
 * picks one; a pick is a chip with the member's picture and first name. Any other address becomes a
 * chip on a comma, a space after it, Enter or leaving the field. A wrong entry is a red chip and one
 * line under the field; nothing else is said there. Backspace in the empty field removes the last
 * chip. The browser's own suggestions are off so they do not cover the list.
 *
 * Addresses are kept as typed: folding them to lower case is the server's decision. onDraft hears
 * the text still being typed, for a caller whose button counts it before it is a chip.
 */
export default function InviteField({
  id,
  value,
  onChange,
  slug,
  exclude = [],
  listLabel = 'People to add',
  inputLabel = 'People to add, by name or email',
  roleLabel = 'Access for the people you add',
  onDraft,
}: {
  id: string
  value: Invites
  onChange: (v: Invites) => void
  slug?: string
  exclude?: string[]
  listLabel?: string
  inputLabel?: string
  roleLabel?: string
  onDraft?: (text: string) => void
}) {
  const [draft, setDraftState] = useState('')
  const [open, setOpen] = useState(false)
  const [active, setActive] = useState(-1)
  // The members picked from the suggestions, so their chips show a picture and a name.
  const [known, setKnown] = useState<Record<string, Owner>>({})
  const field = useRef<HTMLInputElement>(null)
  const bad = value.emails.filter((e) => !EMAIL.test(e))
  const query = useDebounced(draft.trim(), 150)
  const asking = open && query.length > 0
  const forDrop = useInvitable(slug ?? '', query, asking && slug !== undefined)
  const forAll = useInvitableMembers(query, asking && slug === undefined)
  const found = slug === undefined ? forAll.data : forDrop.data
  const skip = new Set([...exclude, ...value.emails].map((e) => e.toLowerCase()))
  const suggestions = query ? (found ?? []).filter((u) => !skip.has(u.email.toLowerCase())).slice(0, 5) : []
  const showList = open && suggestions.length > 0

  function setDraft(v: string) {
    setDraftState(v)
    onDraft?.(v)
  }

  // Closes entries into chips, each once, and keeps what is still being typed.
  function commit(entries: string[], rest = '') {
    const next = [...value.emails]
    for (const e of entries.map((x) => x.trim()).filter(Boolean)) if (!next.some((x) => x.toLowerCase() === e.toLowerCase())) next.push(e)
    onChange({ ...value, emails: next })
    setDraft(rest)
    setActive(-1)
  }
  function unpick(email: string) {
    onChange({ ...value, emails: value.emails.filter((x) => x !== email) })
    field.current?.focus()
  }
  function pick(u: Owner) {
    setKnown((k) => ({ ...k, [u.email.toLowerCase()]: u }))
    commit([u.email])
    field.current?.focus()
  }

  return (
    <div className="grid gap-1.5">
      <div className="relative">
        {/* A click on the box's own ground puts the caret in the field, as in one big input. */}
        <div
          role="presentation"
          onMouseDown={(e) => {
            if (e.target === e.currentTarget || (e.target as HTMLElement).dataset.box !== undefined) {
              e.preventDefault()
              field.current?.focus()
            }
          }}
          className={cn(
            'flex min-h-8 cursor-text items-start gap-1 rounded-md border bg-surface py-[3px] pr-[3px] pl-1 transition-[border-color,box-shadow] duration-[120ms] focus-within:border-focus focus-within:shadow-[0_0_0_3px_color-mix(in_srgb,var(--focus)_22%,transparent)]',
            bad.length ? 'border-danger' : 'border-line-field hover:border-text-muted',
          )}
        >
          <ul data-box="" aria-label={listLabel} className="flex min-w-0 flex-1 flex-wrap items-center gap-1">
            {value.emails.map((em) => {
              const ok = EMAIL.test(em)
              const who = known[em.toLowerCase()]
              return (
                <li
                  key={em}
                  title={em}
                  className={cn(
                    'inline-flex h-6 max-w-full items-center gap-[5px] rounded-sm pr-0.5 pl-[3px] text-xs font-medium motion-safe:animate-in motion-safe:fade-in',
                    ok ? 'bg-sunken text-text shadow-[inset_0_0_0_1px_var(--line)]' : 'bg-danger-soft text-danger',
                  )}
                >
                  {who && ok ? (
                    <Avatar name={who.name} email={who.email} userId={who.id} size={18} />
                  ) : (
                    <span aria-hidden="true" className={cn('grid size-[18px] shrink-0 place-items-center rounded-full bg-surface [&_svg]:size-[11px]', ok ? 'text-text-muted' : 'text-danger')}>
                      {ok ? <Mail /> : <CircleAlert />}
                    </span>
                  )}
                  <span className="truncate">{who && ok ? firstName(who) : em}</span>
                  <button type="button" aria-label={`Remove ${em}`} onClick={() => unpick(em)} className="grid size-[18px] shrink-0 place-items-center rounded-xs text-text-muted hover:bg-press hover:text-text focus-ring">
                    <X aria-hidden="true" className="size-3" />
                  </button>
                </li>
              )
            })}
            <li data-box="" className="flex min-w-36 flex-1">
              <input
                ref={field}
                id={id}
                type="text"
                value={draft}
                placeholder={value.emails.length ? 'Add more' : 'Add people by name or email'}
                aria-label={inputLabel}
                aria-invalid={bad.length ? true : undefined}
                aria-describedby={bad.length ? `${id}-bad` : undefined}
                role="combobox"
                aria-autocomplete="list"
                aria-expanded={showList}
                aria-controls={`${id}-list`}
                aria-activedescendant={showList && active >= 0 ? `${id}-s${active}` : undefined}
                spellCheck={false}
                // The browser's own suggestions (saved addresses, past entries) would cover the members
                // list, so they are off, and so are the password managers' hints.
                autoComplete="off"
                name="invite-addresses"
                data-1p-ignore=""
                data-lpignore="true"
                data-form-type="other"
                // While the suggestions are open, Escape closes them and leaves the dialog open.
                data-escape-stays={showList ? '' : undefined}
                onChange={(e) => {
                  const v = e.target.value
                  setOpen(true)
                  setActive(-1)
                  // A comma, or a space after an address, typed or pasted, closes each entry before it.
                  const { done, rest } = entriesOf(v)
                  if (done.length) commit(done, rest)
                  else setDraft(v)
                }}
                onKeyDown={(e) => {
                  const n = suggestions.length
                  if ((e.key === 'ArrowDown' || e.key === 'ArrowUp') && n) {
                    e.preventDefault()
                    setOpen(true)
                    setActive((a) => (a + (e.key === 'ArrowDown' ? 1 : -1) + n) % n)
                  } else if (e.key === 'Enter' && showList && active >= 0) {
                    e.preventDefault()
                    pick(suggestions[active])
                  } else if (e.key === 'Escape' && showList) {
                    e.preventDefault()
                    e.stopPropagation()
                    setOpen(false)
                  } else if (e.key === 'Enter' && draft.trim()) {
                    // Enter closes the entry; with nothing typed it sends the form.
                    e.preventDefault()
                    commit([draft])
                  } else if (e.key === 'Backspace' && !draft && value.emails.length) {
                    e.preventDefault()
                    onChange({ ...value, emails: value.emails.slice(0, -1) })
                  }
                }}
                onBlur={() => {
                  setOpen(false)
                  if (draft.trim()) commit([draft])
                }}
                className="h-6 min-w-0 flex-1 bg-transparent px-1.5 text-label text-text outline-none placeholder:text-faint"
              />
            </li>
          </ul>
          <select aria-label={roleLabel} value={value.role} onChange={(e) => onChange({ ...value, role: e.target.value as Role })} className={cn(roleBtn, 'h-6')}>
            <option value="viewer">Can view</option>
            <option value="editor">Can edit</option>
          </select>
        </div>
        <div id={`${id}-list`} role="listbox" aria-label="Suggestions" hidden={!showList} className="absolute top-[calc(100%+4px)] right-0 left-0 z-10 grid gap-0.5 rounded-card bg-raised p-1 shadow-e3">
          {suggestions.map((u, i) => (
            <div
              key={u.id}
              id={`${id}-s${i}`}
              role="option"
              aria-selected={i === active}
              tabIndex={-1}
              // mousedown, so the pick lands before the field loses focus
              onMouseDown={(e) => {
                e.preventDefault()
                pick(u)
              }}
              onMouseEnter={() => setActive(i)}
              className="flex cursor-pointer items-center gap-2.5 rounded-sm px-2 py-1.5 hover:bg-hover aria-selected:bg-hover"
            >
              <Avatar name={u.name} email={u.email} userId={u.id} size={28} />
              <span className="grid min-w-0 flex-1">
                <b className="truncate text-label font-medium">{u.name || u.email}</b>
                <span className="truncate text-xs text-text-muted">{u.email}</span>
              </span>
            </div>
          ))}
        </div>
      </div>
      {bad.length > 0 && (
        <p id={`${id}-bad`} role="alert" className="text-xs text-danger">
          {bad.length === 1 ? `${bad[0]} is not an email address.` : `${bad.join(', ')} are not email addresses.`}
        </p>
      )}
    </div>
  )
}
