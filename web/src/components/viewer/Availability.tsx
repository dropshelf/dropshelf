import { Fragment, useId, useRef, useState, type KeyboardEvent } from 'react'
import { detailOf } from '../../api/client'
import { useUpdateRetention } from '../../api/queries'
import type { Drop, Instance } from '../../api/types'
import { useToast } from '../../hooks/useToast'
import { daysOf, daysUntil, endDay, isoDay, keepLabel, keepShort, offlineAt } from '../../lib/retention'
import Button from '../ui/Button'
import Tooltip from '../ui/Tooltip'

const DAY = 86_400_000

// One segment: 28px in a 34px track, the current one raised on the card surface. The short label
// stands in for the long one when the panel is narrow, so six choices still fit on one row.
const segment =
  'relative inline-flex h-7 min-w-0 flex-[1_1_auto] items-center justify-center rounded-md px-1.5 text-label font-medium whitespace-nowrap text-muted-foreground transition-colors duration-[120ms] hover:text-foreground focus-ring aria-checked:bg-card aria-checked:font-semibold aria-checked:text-foreground aria-checked:shadow-sm aria-disabled:cursor-not-allowed aria-disabled:opacity-40 aria-disabled:hover:text-muted-foreground motion-reduce:transition-none dark:aria-checked:bg-pressed'

/**
 * Availability is the viewer's Online availability (design components/drop-viewer.md, Settings 2;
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
 * the current end. Arrow keys move the choice, as in any radio group, skipping the dimmed ones.
 */
export default function Availability({ drop, rules, owner, headingId }: { drop: Drop; rules: Instance['retention']; owner: boolean; headingId: string }) {
  const id = useId()
  const toast = useToast()
  const update = useUpdateRetention(drop.slug)
  const [sending, setSending] = useState<string | null>(null)
  const [picking, setPicking] = useState(false)
  const [day, setDay] = useState('')
  const group = useRef<HTMLDivElement>(null)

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

  function send(v: string, after?: () => void) {
    setSending(v)
    update.mutate(v, {
      onSuccess: () => after?.(),
      onError: (e) => toast.show(detailOf(e), [], { role: 'alert' }),
      onSettled: () => setSending(null),
    })
  }

  function choose(v: string) {
    if (v === 'custom') {
      // Custom changes the control, not the retention: the picker opens on the current end, or on
      // the default's end for a drop kept forever, and nothing is sent until Set.
      setPicking(true)
      setDay(isoDay(end ?? new Date(now.getTime() + (daysOf(rules.default) || 7) * DAY)))
      return
    }
    setPicking(false)
    if (endsSooner(v) || v === drop.retention) return
    send(v)
  }

  const minDay = isoDay(new Date(Math.max(now.getTime() + DAY, !owner && end ? end.getTime() : 0)))
  const maxDay = isoDay(new Date(now.getTime() + max * DAY))
  const pickedDays = day ? daysUntil(day, now) : NaN
  const dayOk = Number.isFinite(pickedDays) && pickedDays >= 1 && pickedDays <= max && day >= minDay

  const values = [...options, 'custom']
  const checkedOf = (v: string) => (v === 'custom' ? customChosen : !customChosen && shown === v)
  function onKey(e: KeyboardEvent<HTMLDivElement>) {
    const step = e.key === 'ArrowRight' || e.key === 'ArrowDown' ? 1 : e.key === 'ArrowLeft' || e.key === 'ArrowUp' ? -1 : 0
    if (!step) return
    e.preventDefault()
    const from = values.findIndex(checkedOf)
    for (let i = 1; i <= values.length; i++) {
      const v = values[(from + step * i + values.length * i) % values.length]
      if (v === 'custom' || !endsSooner(v)) {
        choose(v)
        group.current?.querySelector<HTMLElement>(`[data-value="${v}"]`)?.focus()
        return
      }
    }
  }

  const radio = (v: string) => {
    const checked = checkedOf(v)
    const disabled = v !== 'custom' && endsSooner(v)
    const button = (
      <button
        type="button"
        role="radio"
        data-value={v}
        aria-checked={checked}
        aria-disabled={disabled || undefined}
        aria-label={v === 'custom' ? 'Custom' : keepLabel(v)}
        tabIndex={checked ? 0 : -1}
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
        <h3 id={headingId} className="text-base font-semibold">
          Online availability
        </h3>
        {/* The drop's real end, read from the drop: no note under the control is needed. */}
        {end && (
          <span title={`Goes offline ${offlineAt(end)}`} className="text-label whitespace-nowrap text-muted-foreground tabular-nums" aria-live="polite">
            Until {endDay(end, now)}
          </span>
        )}
      </div>
      {/* With no tab stop on a roving radio until one is checked, the checked one (or the first) is the stop. */}
      <div ref={group} role="radiogroup" tabIndex={-1} aria-labelledby={headingId} onKeyDown={onKey} className="flex gap-0.5 rounded-lg border bg-muted p-[3px] outline-none">
        {values.map(radio)}
      </div>
      {picking && (
        <form
          className="flex flex-wrap items-center gap-2"
          onSubmit={(e) => {
            e.preventDefault()
            if (dayOk) send(`${pickedDays}d`, () => setPicking(false))
          }}
        >
          <label htmlFor={`${id}-day`} className="text-label text-muted-foreground">
            Online until
          </label>
          <input
            id={`${id}-day`}
            type="date"
            value={day}
            min={minDay}
            max={maxDay}
            onChange={(e) => setDay(e.target.value)}
            aria-describedby={`${id}-hint`}
            className="h-8 rounded-sm border border-input bg-card px-2 text-label hover:border-input-hover focus-ring"
          />
          <Button type="submit" size="sm" disabled={!dayOk} loading={sending !== null}>
            Set
          </Button>
          <p id={`${id}-hint`} className="basis-full text-xs text-muted-foreground">
            {owner ? `Up to ${max} days from today.` : `From the current end to ${max} days from today. ${sooner}`}
          </p>
        </form>
      )}
    </div>
  )
}
