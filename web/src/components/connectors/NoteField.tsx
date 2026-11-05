import { useId } from 'react'
import { Textarea } from '../ui/Input'
import { cn } from '../ui/cn'
import { NOTE_MAX, noteLength } from '../../lib/connectors'
import { FieldError } from './bits'

/**
 * NoteField is an admin's note on a grant or a query: optional, at most 500 characters, counted
 * near the limit (from 80%), and over it in error in the server's own words. Nothing is cut.
 */
export default function NoteField({ value, onChange, hint, inputRef, disabled }: { value: string; onChange: (v: string) => void; hint: string; inputRef?: React.Ref<HTMLTextAreaElement>; disabled?: boolean }) {
  const id = useId()
  const n = noteLength(value)
  const over = n > NOTE_MAX
  return (
    <div className="space-y-1">
      <div className="flex items-baseline gap-2">
        <label htmlFor={id} className="text-label font-semibold">
          Note <span className="font-normal text-muted-foreground">(optional)</span>
        </label>
        {n >= NOTE_MAX * 0.8 && (
          <span className={cn('ml-auto font-mono text-xs tabular-nums', n >= NOTE_MAX ? 'text-danger' : 'text-warning')} >
            {n} / {NOTE_MAX}
          </span>
        )}
      </div>
      <Textarea ref={inputRef} id={id} rows={3} className="w-full" value={value} invalid={over} disabled={disabled} aria-describedby={`${id}-hint`} onChange={(e) => onChange(e.target.value)} />
      {over ? (
        <FieldError id={`${id}-hint`}>A note is at most 500 characters.</FieldError>
      ) : (
        <p id={`${id}-hint`} className="text-xs text-muted-foreground">
          {hint}
        </p>
      )}
    </div>
  )
}
