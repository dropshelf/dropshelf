import { useId, useState } from 'react'
import type { Instance } from '../api/types'
import { Input } from './ui/Input'
import { dateFormat, daysOf, expiryFrom, keepLabel, parseRetention } from '../lib/retention'

type Props = {
  value: string
  onChange: (v: string) => void
  rules: Instance['retention']
  from?: Date
  idPrefix?: string
  legend?: string
}

// Which control the reader is using. The value alone cannot say: 7 days typed into the custom field
// is the same "7d" as the 7 days chip, and the field has to stay open while it is being typed into.
type Mode = 'preset' | 'custom' | 'forever'

/**
 * segRadioTrack and segRadio are the segmented control (design-system.html, Segmented) for real
 * radios: each choice is a label holding an sr-only radio, so it is reachable, the arrow keys move
 * between the choices, and a click anywhere on the label takes it. The chosen one is the raised
 * surface with a hairline; the focus ring is drawn from the input's own focus, because an sr-only
 * control cannot show one. Stays online and Who can view use them in New drop and in Settings.
 */
export const segRadioTrack = 'flex h-8 w-full gap-0.5 rounded-md bg-sunken p-0.5 shadow-[inset_0_0_0_1px_var(--line)]'
export const segRadio =
  'inline-flex h-full min-w-0 flex-1 cursor-pointer items-center justify-center gap-1.5 rounded-inner px-2 text-label font-medium whitespace-nowrap text-text-muted transition-colors duration-[120ms] hover:text-text has-[:checked]:bg-surface has-[:checked]:text-text has-[:checked]:shadow-[var(--e1),0_0_0_1px_var(--line)] dark:has-[:checked]:bg-raised has-[:focus-visible]:outline-2 has-[:focus-visible]:outline-offset-2 has-[:focus-visible]:outline-ring has-[:disabled]:cursor-not-allowed has-[:disabled]:opacity-60 motion-reduce:transition-none [&_svg]:size-[15px] [&_svg]:shrink-0'

/**
 * RetentionSelector is one radio group on the segmented track: the instance's presets, Forever when
 * the instance allows it, and Custom with a days field bounded by maxCustom. Every bound comes from the instance answer, so
 * an instance that forbids forever or allows only 30 days offers exactly that. The preview says when
 * the drop would expire, counted from `from`, which defaults to now.
 *
 * Now is what both callers want, and for one reason rather than two: the server anchors an expiry on
 * the event that sets it, so a deploy form is previewing a deploy about to happen and the retention
 * dialog is previewing a change about to happen. `from` stays a prop so a test can fix the clock; no
 * screen passes it.
 */
export default function RetentionSelector({ value, onChange, rules, from = new Date(), idPrefix, legend = 'Stays online' }: Props) {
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
  // The end shows at the heading's right, as drop Settings does: the choices need no line under them.
  const preview = policy.kind === 'forever' ? 'Kept forever' : expiry ? `Until ${dateFormat.format(expiry)}` : ''

  return (
    <fieldset className="relative grid gap-2">
      <legend className="mb-2 text-label font-medium">{legend}</legend>
      {/* Always rendered, empty or not: a live region has to be in the page before its text changes
          or the change is never announced. */}
      <p className="absolute top-0 right-0 text-xs text-text-muted" aria-live="polite">
        {preview}
      </p>
      <div className={segRadioTrack}>
        {rules.presets.map((p) => (
          <label key={p} className={segRadio}>
            <input type="radio" name={name} className="sr-only" checked={mode === 'preset' && value === p} onChange={() => pickPreset(p)} aria-label={keepLabel(p)} />
            {keepLabel(p)}
          </label>
        ))}
        {rules.allowForever && (
          <label className={segRadio}>
            <input type="radio" name={name} className="sr-only" checked={mode === 'forever'} onChange={pickForever} aria-label="Forever" />
            Forever
          </label>
        )}
        <label className={segRadio}>
          <input type="radio" name={name} className="sr-only" checked={mode === 'custom'} onChange={pickCustom} aria-label="Custom" />
          Custom
        </label>
      </div>
      {mode === 'custom' && (
        <p className="flex items-center gap-2.5 text-label">
          <label htmlFor={daysId} className="text-xs text-text-muted">
            Days
          </label>
          <Input id={daysId} type="number" inputMode="numeric" min={1} max={max} value={days} onChange={(e) => changeDays(e.target.value)} aria-describedby={hintId} className="w-24 font-mono" />
          <span id={hintId} className="text-xs text-text-muted">{`Up to ${max}`}</span>
        </p>
      )}
    </fieldset>
  )
}
