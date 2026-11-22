import { Check } from 'lucide-react'
import { useEffect, useId, useMemo, useRef, useState } from 'react'
import { useInstance } from '../../api/queries'
import type { AdminUser, GrantRef } from '../../api/types'
import { sameRef } from '../../lib/connectors'
import { grantKindList, served } from '../../lib/extend'
import { Input } from '../ui/Input'
import { cn } from '../ui/cn'
import { granteeLines } from '../../lib/grantees'
import { GranteePicture } from './Grantee'

type Option = { ref: GrantRef; name: string; line2: string; extra?: boolean }

/**
 * WhoPicker is step 2's combobox: each kind's choices (Everyone, say) and the known members, filtered
 * as the admin types, with what was typed offered at the end when a kind can take it (an address,
 * say) and nothing listed matches. Anyone with a grant on the source says so; while changing who on
 * an opened grant, its own grantee is the active option and says Current.
 */
export default function WhoPicker({
  labelId,
  inputRef,
  disabled,
  users,
  people,
  taken,
  current,
  onPick,
  onEscape,
}: {
  labelId: string
  inputRef?: React.Ref<HTMLInputElement>
  disabled?: boolean
  users: AdminUser[]
  people: Map<string, AdminUser>
  taken: GrantRef[]
  current?: GrantRef
  onPick: (r: GrantRef) => void
  onEscape?: () => void
}) {
  const [text, setText] = useState('')
  const [open, setOpen] = useState(current !== undefined)
  const listId = useId()
  const [active, setActive] = useState(0)
  const list = useRef<HTMLDivElement>(null)

  // Each kind's choices. The registered kinds are fixed once the app has loaded, so these hooks are
  // called in the same order on every render, whichever of them the server serves now.
  const features = useInstance().data?.features
  const registered = grantKindList()
  const kindOptions = registered.map((k) => {
    const on = served(k.feature, features)
    const options = k.useOptions?.(on) ?? []
    return on ? options : []
  })
  const kinds = registered.filter((k) => served(k.feature, features))
  const options = useMemo(() => {
    const all: Option[] = [
      ...kindOptions.flat(),
      ...users.map((u) => ({ ref: { kind: 'email', value: u.email.toLowerCase() } as GrantRef, name: u.name, line2: u.email })),
    ]
    const q = text.trim().toLowerCase()
    const hits = q ? all.filter((o) => o.name.toLowerCase().includes(q) || o.line2.toLowerCase().includes(q) || (o.ref.value ?? '').toLowerCase().includes(q)) : all
    const exact = hits.some((o) => (o.ref.value ?? o.name).toLowerCase() === q)
    if (q && !exact) {
      for (const k of kinds) {
        const o = k.typed?.(text)
        if (o) {
          hits.push({ ...o, line2: granteeLines(o.ref, people).line2, extra: true })
          break
        }
      }
    }
    return hits
    // kindOptions is a fresh array each render; its contents are what change.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [JSON.stringify(kindOptions), users, people, text])

  const pick = (o: Option) => {
    setOpen(false)
    setText('')
    onPick(o.ref)
  }
  const currentIndex = current ? options.findIndex((o) => sameRef(o.ref, current)) : -1
  const shown = Math.min(active === 0 && currentIndex > 0 && !text ? currentIndex : active, Math.max(options.length - 1, 0))
  // The active option stays in view in a list longer than the menu.
  useEffect(() => {
    if (open) document.getElementById(`${listId}-${shown}`)?.scrollIntoView?.({ block: 'nearest' })
  }, [open, shown, listId])

  return (
    <div className="relative">
      <Input
        ref={inputRef}
        role="combobox"
        aria-labelledby={labelId}
        aria-expanded={open}
        aria-controls={listId}
        aria-autocomplete="list"
        aria-activedescendant={open && options[shown] ? `${listId}-${shown}` : undefined}
        disabled={disabled}
        placeholder="Who may use it"
        className="w-full"
        value={text}
        data-escape-stays={open ? '' : undefined}
        onChange={(e) => {
          setText(e.target.value)
          setOpen(true)
          setActive(0)
        }}
        onKeyDown={(e) => {
          if (e.key === 'ArrowDown') {
            e.preventDefault()
            setOpen(true)
            setActive(Math.min(shown + 1, options.length - 1))
          } else if (e.key === 'ArrowUp') {
            e.preventDefault()
            setActive(Math.max(shown - 1, 0))
          } else if (e.key === 'Enter' && open && options[shown]) {
            e.preventDefault()
            pick(options[shown])
          } else if (e.key === 'Escape' && open) {
            e.preventDefault()
            e.stopPropagation()
            setOpen(false)
            onEscape?.()
          }
        }}
      />
      {open && !disabled && (
        <div ref={list} id={listId} role="listbox" aria-labelledby={labelId} className="absolute top-full right-0 left-0 z-50 mt-1 max-h-80 overflow-y-auto rounded-card bg-raised p-1 shadow-e3">
          {options.map((o, i) => {
            const isCurrent = current !== undefined && sameRef(o.ref, current)
            const has = !isCurrent && taken.some((t) => sameRef(t, o.ref))
            return (
              <div
                key={`${o.ref.kind}:${o.ref.value ?? ''}:${o.extra ? 'x' : ''}`}
                id={`${listId}-${i}`}
                role="option"
                aria-selected={i === shown}
                // The focus stays in the box (aria-activedescendant names the option), so options are never tabbed to.
                tabIndex={-1}
                onMouseDown={(e) => {
                  e.preventDefault()
                  pick(o)
                }}
                onMouseEnter={() => setActive(i)}
                className={cn('flex cursor-pointer items-center gap-2.5 rounded-md px-2 py-1.5 text-label', i === shown && 'bg-hover')}
              >
                <GranteePicture r={o.ref} people={people} />
                <span className="min-w-0 flex-1">
                  <span className="block truncate">{o.name}</span>
                  <span className="block truncate text-xs text-text-muted">{o.line2}</span>
                </span>
                {isCurrent && (
                  <span className="flex items-center gap-1 text-xs font-medium text-accent-text">
                    <Check className="size-3.5" aria-hidden="true" />
                    Current
                  </span>
                )}
                {has && <span className="text-xs text-text-muted">Has a grant</span>}
              </div>
            )
          })}
        </div>
      )}
    </div>
  )
}
