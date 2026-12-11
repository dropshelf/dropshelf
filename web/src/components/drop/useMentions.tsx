import { useId, useLayoutEffect, useRef, useState, type Dispatch, type KeyboardEvent, type ReactNode, type RefObject, type SetStateAction } from 'react'
import { useMentionable } from '../../api/queries'
import type { Owner } from '../../api/types'
import Avatar from '../ui/Avatar'
import { cn } from '../ui/cn'
import type { PickedPerson } from './useCommentDraft'

const labelOf = (o: Owner) => o.name || o.email
const MAX = 10

/**
 * mentionsIn finds each @label of labels in text as a whole name: not inside a word before the @,
 * not running on into a letter or digit after it, and the longest label first, so @Kari Nordmann is
 * never read as @Kari. It answers the labels found, in order, one entry per occurrence.
 */
export function mentionsIn(text: string, labels: string[]): { label: string; index: number }[] {
  if (labels.length === 0) return []
  const alternatives = [...new Set(labels)]
    .sort((a, b) => b.length - a.length)
    .map((l) => l.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'))
    .join('|')
  const pattern = new RegExp(`(?<![\\p{L}\\p{N}])@(${alternatives})(?![\\p{L}\\p{N}])`, 'gu')
  return [...text.matchAll(pattern)].map((m) => ({ label: m[1], index: m.index }))
}

/** trigger is the @ word the caret ends: an @ at the start or after a space or line break, and no space since. */
function trigger(text: string, caret: number): { start: number; query: string } | null {
  const before = text.slice(0, caret)
  const at = before.lastIndexOf('@')
  if (at < 0 || (at > 0 && !/\s/.test(before[at - 1]))) return null
  const query = before.slice(at + 1)
  if (/\s/.test(query) || query.length > 40) return null
  return { start: at, query }
}

/**
 * useMentions gives a comment box its @ list (design 2026-10-24 section 17). Typing @ at the start
 * of a word opens a list of the people who can open the drop, filtered by what follows; ↑ and ↓
 * move, Enter or Tab picks, Esc closes it, and a click picks. Picking writes @Name in place of what
 * was typed. ids() is the people picked whose @Name is still in the text as a whole name, at most
 * ten, for the post; with ten there the list stops offering more.
 *
 * The box wires value, setValue and its ref in; it spreads textareaProps on the textarea, places
 * list under it inside a relative box, and calls reset() after a post. open says the list is up, so
 * Esc can close it rather than the reply box or the viewer. initial is the people an edited comment
 * already tags, counted as picked, so they stay tagged while their @Name stays in the text.
 *
 * store is for two boxes on one text: given it, who was picked is kept there and not here, so a
 * person picked in one box is tagged when the comment is posted from the other, and reset() clears
 * it for both. Each box has its own list, so with a store only the box that has the focus shows it.
 */
export function useMentions(slug: string, box: RefObject<HTMLTextAreaElement | null>, value: string, setValue: (v: string) => void, initial: Owner[] = [], store?: { picked: PickedPerson[]; setPicked: Dispatch<SetStateAction<PickedPerson[]>> }) {
  const listId = useId()
  const [caret, setCaret] = useState(0)
  const [own, setOwn] = useState<PickedPerson[]>(() => initial.map((o) => ({ id: o.id, label: labelOf(o) })))
  const picked = store ? store.picked : own
  const setPicked = store ? store.setPicked : setOwn
  const [index, setIndex] = useState(0)
  const [focused, setFocused] = useState(false)
  // The @ that Esc closed stays closed until the caret moves to another one.
  const [dismissed, setDismissed] = useState<number | null>(null)
  // Where the caret goes once a pick's text is on screen, before anything else can be typed.
  const pendingCaret = useRef<number | null>(null)
  useLayoutEffect(() => {
    const pos = pendingCaret.current
    if (pos === null || !box.current) return
    pendingCaret.current = null
    box.current.focus()
    box.current.setSelectionRange(pos, pos)
  }, [value, box])
  const t = trigger(value, caret)
  // An @ that is gone takes its dismissal with it, so typing one again opens the list again.
  if (t === null && dismissed !== null) setDismissed(null)
  const ids = (text: string) => {
    const found = new Set(mentionsIn(text, picked.map((p) => p.label)).map((m) => m.label))
    return [...new Set(picked.filter((p) => found.has(p.label)).map((p) => p.id))].slice(0, MAX)
  }
  // A comment tags at most ten people, so with ten in the text the list does not offer an eleventh.
  const wanted = t !== null && t.start !== dismissed && ids(value).length < MAX && (!store || focused)
  const people = useMentionable(slug, t?.query ?? '', wanted)
  const items = (wanted && people.data) || []
  const open = items.length > 0
  // While the answer for what was just typed loads, the list still shows the previous one: a pick
  // then could be someone who no longer matches, so Enter waits and Tab leaves the box as usual.
  const stale = people.isPlaceholderData
  const at = Math.min(index, Math.max(0, items.length - 1))

  const track = () => setCaret(box.current?.selectionStart ?? 0)
  function pick(o: Owner) {
    if (!t) return
    const label = labelOf(o)
    const insert = `@${label} `
    const next = value.slice(0, t.start) + insert + value.slice(caret)
    setValue(next)
    setPicked((p) => (p.some((x) => x.id === o.id) ? p : [...p, { id: o.id, label }]))
    const pos = t.start + insert.length
    setCaret(pos)
    setIndex(0)
    pendingCaret.current = pos
  }
  function onKeyDown(e: KeyboardEvent<HTMLTextAreaElement>): boolean {
    if (!open) return false
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault()
      setIndex((at + (e.key === 'ArrowDown' ? 1 : items.length - 1)) % items.length)
      return true
    }
    if (e.key === 'Tab' && stale) return false
    if (e.key === 'Enter' || e.key === 'Tab') {
      e.preventDefault()
      if (!stale) pick(items[at])
      return true
    }
    if (e.key === 'Escape') {
      e.preventDefault()
      e.stopPropagation()
      setDismissed(t!.start)
      return true
    }
    return false
  }

  const optionId = (i: number) => `${listId}-${i}`
  const list: ReactNode = open && (
    <div id={listId} role="listbox" aria-label="People to mention" className="absolute top-full left-0 z-20 mt-1 w-72 max-w-full overflow-hidden rounded-card bg-raised p-1 shadow-e3">
      {items.map((o, i) => (
        <div
          key={o.id}
          id={optionId(i)}
          role="option"
          aria-selected={i === at}
          // The focus stays in the box (aria-activedescendant names the option), so options are never tabbed to.
          tabIndex={-1}
          onMouseDown={(e) => {
            e.preventDefault()
            pick(o)
          }}
          onMouseEnter={() => setIndex(i)}
          className={cn('flex cursor-pointer items-center gap-2 rounded-md px-2 py-1.5 text-label', i === at && 'bg-hover')}
        >
          <Avatar name={o.name} email={o.email} userId={o.id} size={24} />
          <span className="min-w-0 flex-1">
            <span className="block truncate font-medium">{labelOf(o)}</span>
            {o.name && <span className="block truncate text-xs text-text-muted">{o.email}</span>}
          </span>
        </div>
      ))}
    </div>
  )

  return {
    open,
    list,
    textareaProps: {
      'aria-autocomplete': 'list' as const,
      'aria-controls': open ? listId : undefined,
      'aria-activedescendant': open ? optionId(at) : undefined,
      onSelect: track,
      onKeyUp: track,
      onClick: track,
      onInput: track,
      onFocus: () => setFocused(true),
      onBlur: () => setFocused(false),
    },
    onKeyDown,
    ids,
    reset: () => {
      setPicked([])
      setDismissed(null)
      setIndex(0)
    },
  }
}

/**
 * withMentions renders a comment's body with each @Name of a person it mentions picked out in the
 * emphasis colour, the email in its tooltip; everything else is the text as written.
 */
export function withMentions(body: string, mentions: Owner[], mark: (o: Owner, text: string, key: number) => ReactNode): ReactNode {
  const byLabel = new Map(mentions.map((m) => [labelOf(m), m]))
  const found = mentionsIn(body, [...byLabel.keys()])
  if (found.length === 0) return body
  const out: ReactNode[] = []
  let last = 0
  found.forEach((m, key) => {
    out.push(body.slice(last, m.index))
    out.push(mark(byLabel.get(m.label)!, `@${m.label}`, key))
    last = m.index + m.label.length + 1
  })
  out.push(body.slice(last))
  return out
}
