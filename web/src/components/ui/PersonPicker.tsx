import { useEffect, useId, useState, type Ref } from 'react'
import Avatar from './Avatar'
import { cn } from './cn'
import { Input } from './Input'

export type Person = { id: string; name: string; email: string }

// Enough to find someone by a few letters, few enough to stay a short list under the field.
const MAX = 8

/**
 * PersonPicker is a text field for a member's address that suggests members as you type: each
 * suggestion is their picture, name and address, the same rows as the sharing panel's invite
 * suggestions, and picking one fills the field with the address. Typing an address no one has is
 * still allowed; whoever reads the value decides what an unknown one means.
 *
 * It is a combobox on the ARIA pattern: the focus stays in the field, the arrows move the active
 * suggestion (aria-activedescendant), Enter and a click pick it, and Escape closes the list before
 * whatever the field sits in. Nothing is listed until something is typed, and the list closes once
 * the field holds one of the listed addresses exactly.
 *
 * floating puts the list over what follows the field, as a menu; off, the list takes its own room
 * under the field, which suits a dialog whose body scrolls and would otherwise clip it.
 */
export default function PersonPicker({
  id,
  value,
  onChange,
  people,
  exclude = [],
  placeholder,
  invalid,
  describedBy,
  inputRef,
  floating = true,
  className = '',
}: {
  id?: string
  value: string
  onChange: (v: string) => void
  people: Person[]
  /** exclude are addresses never suggested: the current owner, say. */
  exclude?: string[]
  placeholder?: string
  invalid?: boolean
  describedBy?: string
  inputRef?: Ref<HTMLInputElement>
  floating?: boolean
  className?: string
}) {
  const listId = useId()
  const [open, setOpen] = useState(false)
  const [active, setActive] = useState(0)
  const q = value.trim().toLowerCase()
  const skip = new Set(exclude.map((e) => e.toLowerCase()))
  const matches = q
    ? people.filter((p) => !skip.has(p.email.toLowerCase()) && (p.name.toLowerCase().includes(q) || p.email.toLowerCase().includes(q))).slice(0, MAX)
    : []
  const exact = matches.some((p) => p.email.toLowerCase() === q)
  const shown = open && matches.length > 0 && !exact
  const at = Math.min(active, Math.max(matches.length - 1, 0))

  useEffect(() => {
    if (shown) document.getElementById(`${listId}-${at}`)?.scrollIntoView?.({ block: 'nearest' })
  }, [shown, at, listId])

  function pick(p: Person) {
    onChange(p.email)
    setOpen(false)
    setActive(0)
  }

  return (
    <div className={cn('relative', className)}>
      <Input
        ref={inputRef}
        id={id}
        type="email"
        role="combobox"
        aria-expanded={shown}
        aria-controls={listId}
        aria-autocomplete="list"
        aria-activedescendant={shown ? `${listId}-${at}` : undefined}
        aria-describedby={describedBy}
        invalid={invalid}
        // The browser's and password managers' own suggestions would cover the members list.
        autoComplete="off"
        data-1p-ignore=""
        data-lpignore="true"
        data-form-type="other"
        spellCheck={false}
        placeholder={placeholder}
        value={value}
        // While the list is open, Escape closes it and leaves the dialog open.
        data-escape-stays={shown ? '' : undefined}
        className="w-full"
        onChange={(e) => {
          onChange(e.target.value)
          setOpen(true)
          setActive(0)
        }}
        onBlur={() => setOpen(false)}
        onKeyDown={(e) => {
          if (e.key === 'ArrowDown' && matches.length) {
            e.preventDefault()
            setOpen(true)
            setActive(shown ? (at + 1) % matches.length : 0)
          } else if (e.key === 'ArrowUp' && shown) {
            e.preventDefault()
            setActive((at - 1 + matches.length) % matches.length)
          } else if (e.key === 'Enter' && shown) {
            e.preventDefault()
            pick(matches[at])
          } else if (e.key === 'Escape' && shown) {
            e.preventDefault()
            e.stopPropagation()
            setOpen(false)
          }
        }}
      />
      <div
        id={listId}
        role="listbox"
        aria-label="Members"
        hidden={!shown}
        className={cn('z-50 mt-1 grid max-h-72 gap-0.5 overflow-y-auto rounded-card bg-raised p-1 shadow-e3', floating && 'absolute top-full right-0 left-0')}
      >
        {matches.map((p, i) => (
          <div
            key={p.id}
            id={`${listId}-${i}`}
            role="option"
            aria-selected={i === at}
            // The focus stays in the field (aria-activedescendant names the option).
            tabIndex={-1}
            // mousedown, so the pick lands before the field loses focus
            onMouseDown={(e) => {
              e.preventDefault()
              pick(p)
            }}
            onMouseEnter={() => setActive(i)}
            className="flex cursor-pointer items-center gap-2.5 rounded-sm px-2 py-1.5 hover:bg-hover aria-selected:bg-hover"
          >
            <Avatar name={p.name} email={p.email} userId={p.id} size={28} />
            <span className="grid min-w-0 flex-1">
              <b className="truncate text-label font-medium">{p.name || p.email}</b>
              <span className="truncate text-xs text-text-muted">{p.email}</span>
            </span>
          </div>
        ))}
      </div>
    </div>
  )
}
