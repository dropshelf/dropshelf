import { Fragment, useEffect, useId, useRef, useState, type KeyboardEvent } from 'react'
import { detailOf } from '../../api/client'
import { useUpdateRetention } from '../../api/queries'
import type { Drop, Instance } from '../../api/types'
import { useToast } from '../../hooks/useToast'
import { daysOf, daysUntil, endDay, isoDay, keepLabel, keepShort, offlineAt } from '../../lib/retention'
import Button from '../ui/Button'
import Tooltip from '../ui/Tooltip'

const DAY = 86_400_000

// One segment: 30px in a 34px track, the current one raised on the card surface. The short label
// stands in for the long one when the panel is narrow, so six choices still fit on one row.
const segment =
  'relative inline-flex h-[30px] min-w-0 flex-[1_1_auto] cursor-pointer items-center justify-center rounded-inner px-1.5 text-label font-medium whitespace-nowrap text-muted-foreground transition-colors duration-[120ms] hover:text-foreground focus-ring aria-checked:bg-card aria-checked:font-semibold aria-checked:text-foreground aria-checked:shadow-sm aria-disabled:cursor-not-allowed aria-disabled:opacity-40 aria-disabled:hover:text-muted-foreground motion-reduce:transition-none dark:aria-checked:bg-pressed'

/**
 * Availability is the viewer's Stays online section (design components/drop-viewer.md, Settings 2;
 * variation A of the availability exploration): the heading with the drop's real end on the right,
 * "Until Sun 29 Nov", then one segmented row of the instance's presets, Forever when it is allowed,
 * and Custom. Custom opens a date picker with Set; a date is sent only on Set, never as it is typed,
 * and once it lands the picker closes, Custom stays chosen and the heading shows the new end.
 *
 * What it shows is the drop's own answer: the end is drop.expiresAt, not a length counted from now,
 * so a drop changed last week shows when it really goes offline. A choice shows as chosen only while
 * it is being sent; a refusal puts the drop's own choice back and says why in a toast.
 *
 * An editor may lengthen but not shorten (the server refuses an earlier end), so a choice that would
 * end sooner than now is shown dimmed with the reason as its tooltip, and the date picker starts at
 * the first day that is not sooner. On a drop kept forever an editor has no end to move towards, so
 * Custom is dimmed too. Arrow keys move the choice, as in any radio group, skipping the dimmed ones;
 * the choice they land on is sent once they rest, not one request per step.
 */
export default function Availability({ drop, rules, owner, headingId }: { drop: Drop; rules: Instance['retention']; owner: boolean; headingId: string }) {
  const id = useId()
  const toast = useToast()
  const update = useUpdateRetention(drop.slug)
  const [sending, setSending] = useState<string | null>(null)
  const [picking, setPicking] = useState(false)
  const [day, setDay] = useState('')
  const group = useRef<HTMLDivElement>(null)
  // A choice made with the arrow keys waits here until the keys rest.
  const queued = useRef<ReturnType<typeof setTimeout> | undefined>(undefined)
  useEffect(() => {
    const q = queued
    return () => clearTimeout(q.current)
  }, [])

  const now = new Date()
  const end = drop.expiresAt ? new Date(drop.expiresAt) : null
  const max = daysOf(rules.maxCustom)
  const options = [...rules.presets, ...(rules.allowForever ? ['forever'] : [])]
  const shown = sending ?? drop.retention
  const isCustom = (v: string) => v !== 'forever' && !rules.presets.includes(v)
  const customChosen = picking || isCustom(shown)

  // An editor's floor: nothing may end before the current end, and a drop kept forever has none to
  // move towards. An owner or admin has no floor.
  const endsSooner = (v: string) => {
    if (owner || v === 'forever') return false
    if (!end) return true
    return now.getTime() + daysOf(v) * DAY < end.getTime()
  }
  const sooner = 'Only the owner or an admin can make it end sooner.'
  // The fewest whole days the server takes: one, or for an editor the days that reach the current
  // end, rounded up, since the server counts from now and an end later today is still later.
  const floor = owner || !end ? 1 : Math.max(1, Math.ceil((end.getTime() - now.getTime()) / DAY))
  // Custom has nothing to offer an editor on a drop kept forever, or past the longest custom length.
  const customOff = !owner && (!end || floor > max)

  function send(v: string, after?: () => void) {
    clearTimeout(queued.current)
    queued.current = undefined
    setSending(v)
    update.mutate(v, {
      onSuccess: () => after?.(),
      onError: (e) => toast.show(detailOf(e), [], { role: 'alert' }),
      // A later choice may already be on its way; only this one's own mark is cleared.
      onSettled: () => setSending((s) => (s === v ? null : s)),
    })
  }

  // later waits for the arrow keys to rest before sending, showing the choice meanwhile.
  function choose(v: string, later = false) {
    const wasQueued = queued.current !== undefined
    clearTimeout(queued.current)
    queued.current = undefined
    if (v === 'custom') {
      // Custom changes the control, not the retention: the picker opens on the current end, or on
      // the default's end for a drop kept forever, and nothing is sent until Set.
      if (wasQueued) setSending(null)
      setPicking(true)
      setDay(isoDay(end && !owner ? dayAfter(floor) : (end ?? dayAfter(daysOf(rules.default) || 7))))
      return
    }
    setPicking(false)
    if (endsSooner(v)) return
    if (v === drop.retention) {
      if (wasQueued) setSending(null)
      return
    }
    if (!later) return send(v)
    setSending(v)
    queued.current = setTimeout(() => send(v), 400)
  }

  function dayAfter(days: number) {
    return new Date(now.getFullYear(), now.getMonth(), now.getDate() + days)
  }
  const minDay = isoDay(dayAfter(floor))
  const maxDay = isoDay(dayAfter(max))
  const pickedDays = day ? daysUntil(day, now) : NaN
  const dayOk = Number.isFinite(pickedDays) && pickedDays >= floor && pickedDays <= max

  const values = [...options, 'custom']
  const checkedOf = (v: string) => (v === 'custom' ? customChosen : !customChosen && shown === v)
  const offOf = (v: string) => (v === 'custom' ? customOff : endsSooner(v))
  // The roving tab stop: the checked choice, or the first that can be chosen when none is (a drop
  // kept forever on an instance that no longer offers it).
  const stop = values.find(checkedOf) ?? values.find((v) => !offOf(v))
  function onKey(e: KeyboardEvent<HTMLDivElement>) {
    const step = e.key === 'ArrowRight' || e.key === 'ArrowDown' ? 1 : e.key === 'ArrowLeft' || e.key === 'ArrowUp' ? -1 : 0
    if (!step) return
    e.preventDefault()
    const from = values.indexOf(stop ?? values[0])
    for (let i = 1; i <= values.length; i++) {
      const v = values[(from + step * i + values.length * i) % values.length]
      if (!offOf(v)) {
        choose(v, true)
        group.current?.querySelector<HTMLElement>(`[data-value="${v}"]`)?.focus()
        return
      }
    }
  }

  const radio = (v: string) => {
    const checked = checkedOf(v)
    const disabled = offOf(v)
    const button = (
      <button
        type="button"
        role="radio"
        data-value={v}
        aria-checked={checked}
        aria-disabled={disabled || undefined}
        aria-label={v === 'custom' ? 'Custom' : keepLabel(v)}
        tabIndex={v === stop ? 0 : -1}
        onClick={() => !disabled && choose(v)}
        className={segment}
      >
        <span aria-hidden="true" className="@max-[330px]/avail:hidden">
          {v === 'custom' ? 'Custom' : keepLabel(v)}
        </span>
        <span aria-hidden="true" className="hidden @max-[330px]/avail:inline">
          {v === 'custom' ? 'Custom' : keepShort(v)}
        </span>
      </button>
    )
    return disabled ? (
      <Tooltip key={v} label={sooner}>
        {button}
      </Tooltip>
    ) : (
      <Fragment key={v}>{button}</Fragment>
    )
  }

  return (
    <div className="@container/avail space-y-2">
      <div className="flex items-baseline justify-between gap-2">
        <h3 id={headingId} className="text-label font-semibold">
          Stays online
        </h3>
        {/* The drop's real end, read from the drop: no note under the control is needed. */}
        {end && (
          <span title={`Goes offline ${offlineAt(end)}`} className="text-label whitespace-nowrap text-muted-foreground tabular-nums" aria-live="polite">
            Until {endDay(end, now)}
          </span>
        )}
      </div>
      {/* A roving radio group: one tab stop, the checked choice or the first that can be chosen. */}
      <div ref={group} role="radiogroup" tabIndex={-1} aria-labelledby={headingId} onKeyDown={onKey} className="flex gap-0.5 rounded-md border bg-muted p-0.5 outline-none">
        {values.map(radio)}
      </div>
      {picking && (
        // The row fills the panel: the label, the date taking the room left, then Set, 96px wide so the
        // date is not drawn out across the panel. The date input's
        // max holds the longest end, so no line repeats it; an editor is told only who can end it sooner.
        <form
          className="space-y-2"
          onSubmit={(e) => {
            e.preventDefault()
            if (dayOk) send(`${pickedDays}d`, () => setPicking(false))
          }}
        >
          <div className="flex items-center gap-2">
            <label htmlFor={`${id}-day`} className="shrink-0 text-label text-muted-foreground">
              Online until
            </label>
            <input
              id={`${id}-day`}
              type="date"
              value={day}
              min={minDay}
              max={maxDay}
              onChange={(e) => setDay(e.target.value)}
              aria-describedby={owner ? undefined : `${id}-hint`}
              className="h-8 min-w-0 flex-1 rounded-md border border-input bg-card px-2 text-label hover:border-input-hover outline-none focus:border-ring"
            />
            <Button type="submit" size="sm" disabled={!dayOk} loading={sending !== null} className="w-24 shrink-0">
              Set
            </Button>
          </div>
          {!owner && (
            <p id={`${id}-hint`} className="text-xs text-muted-foreground">
              {sooner}
            </p>
          )}
        </form>
      )}
    </div>
  )
}
