import { cn } from '../ui/cn'

/** Radios is a choice of one among a few, each with a line that says what choosing it means. */
export default function Radios({
  legend,
  name,
  value,
  onChange,
  options,
  hideLegend,
}: {
  legend: string
  name: string
  value: string
  onChange: (v: string) => void
  options: { value: string; title: string; help: string }[]
  hideLegend?: boolean
}) {
  return (
    <fieldset className="space-y-2">
      <legend className={cn('mb-2 text-label font-medium', hideLegend && 'sr-only')}>{legend}</legend>
      {options.map((o) => (
        <div key={o.value} className="flex items-start gap-2.5">
          <input id={`${name}-${o.value}`} type="radio" name={name} value={o.value} checked={value === o.value} onChange={() => onChange(o.value)} className="mt-0.5 size-4 shrink-0 accent-[var(--accent)] focus-ring" />
          <label htmlFor={`${name}-${o.value}`} className="cursor-pointer">
            <span className="block text-label font-medium">{o.title}</span>
            <span className="block text-xs text-text-muted">{o.help}</span>
          </label>
        </div>
      ))}
    </fieldset>
  )
}
