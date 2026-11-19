import { X } from 'lucide-react'
import { useState } from 'react'
import { useInvitableMembers } from '../api/queries'
import type { Role } from '../api/types'
import { useDebounced } from '../hooks/useDebounced'
import Avatar from '../components/ui/Avatar'
import { cn } from '../components/ui/cn'
import { roleMenu } from '../components/ui/roleMenu'

// A bare address. Whether it belongs to the organisation is the server's decision once the drop
// exists; this only marks what cannot be one.
export const EMAIL = /^[^\s@,]+@[^\s@,]+\.[^\s@,]+$/

export type Invites = { emails: string[]; role: Role }

/**
 * InviteField is the publish dialog's "Add people by email" under Restricted (design/components/drop-zone.md,
 * Upload dialog), the viewer's invite field for a drop that does not exist yet: the members matching
 * what is typed are suggested (GET /api/v1/invitable), ↑ ↓ and Enter pick one, and the browser's own
 * suggestions are off so they do not cover the list. A comma, a space or Enter after an address closes
 * it into a pill; an entry that cannot be an address is a pill in the danger colours. The menu says
 * what the people get, Can view or Can edit. The dialog adds them right after the drop is created.
 */
export default function InviteField({ id, value, onChange }: { id: string; value: Invites; onChange: (v: Invites) => void }) {
  const [draft, setDraft] = useState('')
  const [open, setOpen] = useState(false)
  const [active, setActive] = useState(-1)
  const bad = value.emails.filter((e) => !EMAIL.test(e))
  const query = useDebounced(draft.trim(), 150)
  const found = useInvitableMembers(query, open && query.length > 0)
  const listed = new Set(value.emails.map((e) => e.toLowerCase()))
  const suggestions = query ? (found.data ?? []).filter((u) => !listed.has(u.email.toLowerCase())).slice(0, 4) : []
  const showList = open && suggestions.length > 0

  // Closes entries into pills, each once, and keeps what is still being typed.
  function commit(entries: string[], rest = '') {
    const next = [...value.emails]
    for (const e of entries.map((x) => x.trim().toLowerCase()).filter(Boolean)) if (!next.includes(e)) next.push(e)
    onChange({ ...value, emails: next })
    setDraft(rest)
  }
  const unpill = (e: string) => onChange({ ...value, emails: value.emails.filter((x) => x !== e) })
  const pick = (email: string) => {
    commit([email])
    setActive(-1)
  }

  return (
    <div className="mt-2 space-y-1.5">
      <div className={cn('relative flex min-h-9 items-start gap-1.5 rounded-md border bg-card py-1 pr-1 pl-2 has-[input:focus]:border-ring', bad.length ? 'border-danger' : 'border-input hover:border-input-hover')}>
        <ul aria-label="People to add" className="flex min-w-0 flex-1 flex-wrap items-center gap-1 py-px">
          {value.emails.map((em) => (
            <li key={em} className={cn('inline-flex h-6 max-w-full items-center gap-1 rounded-full border pr-0.5 pl-2.5 text-label', EMAIL.test(em) ? 'border-border bg-card text-foreground' : 'border-danger-line bg-danger-soft text-danger')}>
              <span className="truncate">{em}</span>
              <button type="button" aria-label={`Remove ${em}`} onClick={() => unpill(em)} className="grid size-5 shrink-0 place-items-center rounded-full text-muted-foreground hover:bg-pressed hover:text-foreground focus-ring">
                <X aria-hidden="true" className="size-3" />
              </button>
            </li>
          ))}
          <li className="flex min-w-32 flex-1">
            <input
              id={id}
              type="text"
              value={draft}
              placeholder={value.emails.length ? '' : 'Add people by email'}
              aria-label="People to add by email, separated by commas or spaces"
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
                const parts = v.split(/[,\s]+/)
                if (parts.length > 1) commit(parts.slice(0, -1), parts[parts.length - 1])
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
                  pick(suggestions[active].email)
                } else if (e.key === 'Escape' && showList) {
                  e.preventDefault()
                  setOpen(false)
                } else if (e.key === 'Enter' && draft.trim()) {
                  // Enter closes the entry; it does not publish from here.
                  e.preventDefault()
                  commit([draft])
                } else if (e.key === 'Backspace' && !draft && value.emails.length) {
                  unpill(value.emails[value.emails.length - 1])
                }
              }}
              onBlur={() => {
                setOpen(false)
                if (draft.trim()) commit([draft])
              }}
              className="h-6 min-w-0 flex-1 bg-transparent text-sm outline-none placeholder:text-muted-foreground"
            />
          </li>
        </ul>
        <select aria-label="Access for the people you add" value={value.role} onChange={(e) => onChange({ ...value, role: e.target.value as Role })} className={cn(roleMenu, 'shrink-0')}>
          <option value="viewer">Can view</option>
          <option value="editor">Can edit</option>
        </select>
        <div id={`${id}-list`} role="listbox" aria-label="Suggestions" hidden={!showList} className="absolute top-[calc(100%+4px)] -right-px -left-px z-10 rounded-card border bg-popover p-1 shadow-lg">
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
      {bad.length > 0 && (
        <p id={`${id}-bad`} role="alert" className="text-xs text-danger">
          {bad.length === 1 ? `${bad[0]} is not an email address.` : `${bad.join(', ')} are not email addresses.`}
        </p>
      )}
    </div>
  )
}
