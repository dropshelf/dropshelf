import { useId, useState } from 'react'
import type { Instance } from '../api/types'
import { dateFormat, daysOf, expiryFrom, keepLabel, offlineAt, parseRetention } from '../lib/retention'
import { cn } from './ui/cn'

type Props = {
  value: string
  onChange: (v: string) => void
  rules: Instance['retention']
  from?: Date
  idPrefix?: string
  legend?: string
  /** note follows the legend in muted text: "(Counted from today)". */
  note?: string
  /** tiles is the viewer's Online availability (design system 1.15.0); chips the dialogs' row. */
  variant?: 'chips' | 'tiles'
}

// Which control the reader is using. The value alone cannot say: 7 days typed into the custom field
// is the same "7d" as the 7 days chip, and the field has to stay open while it is being typed into.
type Mode = 'preset' | 'custom' | 'forever'

// The chip is a real radio with sr-only styling, so it is reachable and operable from the keyboard.
// A checked chip changes its weight as well as its colour, and the focus ring is drawn from the
// input's own focus, because an sr-only control cannot show one of its own. The design's radio chip.
const chip =
  'inline-flex h-8 cursor-pointer items-center rounded-full border border-input bg-card px-3 text-sm text-foreground hover:border-input-hover has-[:checked]:border-accent-line has-[:checked]:bg-accent-soft has-[:checked]:font-semibold has-[:checked]:text-brand-strong has-[:focus-visible]:outline-2 has-[:focus-visible]:outline-offset-2 has-[:focus-visible]:outline-ring'

// The viewer's tiles: 40px, an 8px radius, muted text; the current length takes the brand border,
// doubled with an inset ring, the soft fill and semibold brand text.
const tile =
  'flex h-10 cursor-pointer items-center justify-center rounded-lg border border-input bg-card px-1.5 text-sm whitespace-nowrap text-muted-foreground transition-colors duration-[120ms] hover:border-input-hover hover:text-foreground has-[:checked]:border-brand has-[:checked]:bg-accent-soft has-[:checked]:font-semibold has-[:checked]:text-brand has-[:checked]:ring-1 has-[:checked]:ring-brand has-[:checked]:ring-inset has-[:focus-visible]:outline-2 has-[:focus-visible]:outline-offset-2 has-[:focus-visible]:outline-ring motion-reduce:transition-none'

/**
 * RetentionSelector is one radio group: the instance's presets, Custom with a days field bounded by
 * maxCustom, and Forever when the instance allows it. Every bound comes from the instance answer, so
 * an instance that forbids forever or allows only 30 days offers exactly that. The preview says when
 * the drop would expire, counted from `from`, which defaults to now.
 *
 * Now is what both callers want, and for one reason rather than two: the server anchors an expiry on
 * the event that sets it, so a deploy form is previewing a deploy about to happen and the retention
 * dialog is previewing a change about to happen. `from` stays a prop so a test can fix the clock; no
 * screen passes it.
 */
export default function RetentionSelector({ value, onChange, rules, from = new Date(), idPrefix, legend = 'Keep the drop for', note, variant = 'chips' }: Props) {
  const generated = useId()
  const name = `${idPrefix ?? generated}-retention`
  const daysId = `${name}-days`
  const hintId = `${name}-hint`
  const max = daysOf(rules.maxCustom)

  const modeOf = (v: string): Mode => (v === 'forever' ? 'forever' : rules.presets.includes(v) ? 'preset' : 'custom')
  // The days a custom field should show for a value, falling back to the instance default for a
  // value that names no number: forever, or an empty string.
  const daysFor = (v: string): number => (Number.isFinite(daysOf(v)) ? daysOf(v) : daysOf(rules.default))

  const [mode, setMode] = useState<Mode>(() => modeOf(value))
  const [days, setDays] = useState(() => String(daysFor(value)))
  const [seen, setSeen] = useState(value)
  const [asked, setAsked] = useState<string | null>(null)

  // A value changed from outside moves the controls; the reader's own edits do not. Both halves
  // matter: Task 8 reuses this selector in a dialog that stays mounted while another drop's
  // retention arrives, and typing 7 on the way to 70 must not close the days field just because 7d
  // happens to be one of the chips. seen is the value the last render was given, so a difference is
  // a change and not a re-render, and asked is the last value this component itself asked for.
  //
  // asked is spent by the first change that arrives after the edit, which is the echo of that edit
  // and the only thing it is there to suppress. Keeping it any longer would suppress a later update
  // that happened to carry the same value, and the reader would be left looking at one policy while
  // the form submitted another.
  if (seen !== value) {
    setSeen(value)
    setAsked(null)
    if (value !== asked) {
      setMode(modeOf(value))
      setDays(String(daysFor(value)))
    }
  }

  function ask(v: string) {
    setAsked(v)
    onChange(v)
  }

  function pickPreset(p: string) {
    setMode('preset')
    setDays(String(daysFor(p)))
    ask(p)
  }

  // Choosing Custom changes the control, not the retention: the field opens on the number the reader
  // can already see, and only a forever value has none to carry over.
  function pickCustom() {
    const d = daysFor(value)
    setMode('custom')
    setDays(String(d))
    ask(`${d}d`)
  }

  function pickForever() {
    setMode('forever')
    ask('forever')
  }

  function changeDays(raw: string) {
    const n = Number.parseInt(raw, 10)
    // An empty field is a number on its way in rather than a retention, so the last accepted value
    // stands until there are digits again.
    if (Number.isNaN(n)) {
      setDays('')
      return
    }
    const clamped = Math.min(Math.max(n, 1), max)
    // The field shows what was accepted, so the ceiling is visible instead of being a silent
    // disagreement between the number on screen and the retention the form would send.
    setDays(String(clamped))
    ask(`${clamped}d`)
  }

  const policy = parseRetention(value)
  const expiry = expiryFrom(policy, from)
  const tiles = variant === 'tiles'
  const preview = policy.kind === 'forever' ? 'Stays online until you delete it' : expiry ? (tiles ? `Goes offline: ${offlineAt(expiry)}` : `Online until ${dateFormat.format(expiry)}`) : ''
  const radio = (key: string, text: string, checked: boolean, pick: () => void) => (
    <label key={key} className={tiles ? tile : chip}>
      <input type="radio" name={name} className="sr-only" checked={checked} onChange={pick} aria-label={text} />
      {text}
    </label>
  )

  if (tiles) {
    // The presets in a row of four (two by two in a narrow panel), then Forever and Custom under them.
    return (
      <fieldset className="@container">
        <legend className="mb-2 text-sm text-foreground">
          <b className="font-semibold">{legend}</b>
          {note && <span className="text-muted-foreground"> {note}</span>}
        </legend>
        <div className="grid grid-cols-4 gap-2 @max-[330px]:grid-cols-2">{rules.presets.map((p) => radio(p, keepLabel(p), mode === 'preset' && value === p, () => pickPreset(p)))}</div>
        <div className="mt-2 flex flex-wrap gap-2 [&>label]:min-w-24">
          {rules.allowForever && radio('forever', 'Forever', mode === 'forever', pickForever)}
          {radio('custom', 'Custom', mode === 'custom', pickCustom)}
        </div>
        {mode === 'custom' && (
          <p className="mt-3 flex flex-wrap items-center gap-2 text-sm">
            <label htmlFor={daysId} className="font-medium">Days</label>
            <input id={daysId} type="number" inputMode="numeric" min={1} max={max} value={days} onChange={(e) => changeDays(e.target.value)} aria-describedby={hintId} className="h-9 w-24 rounded-sm border border-input bg-card px-2 text-sm focus-ring" />
            <span id={hintId} className="text-muted-foreground">{`1 to ${max}, the most this instance allows`}</span>
          </p>
        )}
        {/* Always rendered: a live region has to be in the page before its text changes. */}
        <p className={cn('mt-3 text-sm font-semibold text-brand', preview && 'rounded-lg border border-accent-line bg-accent-soft px-3 py-2.5')} aria-live="polite">{preview}</p>
      </fieldset>
    )
  }

  return (
    <fieldset className="space-y-2">
      <legend className="text-sm font-medium">{legend}</legend>
      <div className="flex flex-wrap gap-2">
        {rules.presets.map((p) => (
          <label key={p} className={chip}>
            <input type="radio" name={name} className="sr-only" checked={mode === 'preset' && value === p} onChange={() => pickPreset(p)} aria-label={keepLabel(p)} />
            {keepLabel(p)}
          </label>
        ))}
        <label className={chip}>
          <input type="radio" name={name} className="sr-only" checked={mode === 'custom'} onChange={pickCustom} aria-label="Custom" />
          Custom
        </label>
        {rules.allowForever && (
          <label className={chip}>
            <input type="radio" name={name} className="sr-only" checked={mode === 'forever'} onChange={pickForever} aria-label="Forever" />
            Forever
          </label>
        )}
      </div>
      {mode === 'custom' && (
        <p className="flex items-center gap-2 text-sm">
          <label htmlFor={daysId} className="font-medium">Days</label>
          <input
            id={daysId}
            type="number"
            inputMode="numeric"
            min={1}
            max={max}
            value={days}
            onChange={(e) => changeDays(e.target.value)}
            aria-describedby={hintId}
            className="h-9 w-24 rounded-sm border border-input bg-card px-2 text-sm focus-ring"
          />
          <span id={hintId} className="text-muted-foreground">{`1 to ${max}, the most this instance allows`}</span>
        </p>
      )}
      {/* Always rendered, empty or not: a live region has to be in the page before its text changes
          or the change is never announced. */}
      <p className="min-h-5 text-sm text-muted-foreground" aria-live="polite">{preview}</p>
    </fieldset>
  )
}
