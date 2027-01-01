import { X } from 'lucide-react'
import type { ReactNode } from 'react'
import { buttonClass } from './buttonClass'
import { cn } from './cn'

const cols = { even: 'grid-cols-[minmax(0,2fr)_minmax(0,3fr)_2rem]', lead: 'grid-cols-[6.5rem_minmax(0,1fr)_2rem]' }

/**
 * FieldRows is a short list of like rows of fields that a person adds to and takes from
 * (design-system.html, Field rows): the fixed headers of an API source, the paths of its grant.
 * Faint labels name the columns once, over the first row. The list's last line is the button that
 * makes a row. lead gives the first column a fixed, narrow width, for a select.
 */
export function FieldRows({ label, labelledBy, columns, lead = false, add, children }: { label?: string; labelledBy?: string; columns: [string, string]; lead?: boolean; add: ReactNode; children: ReactNode[] }) {
  return (
    <div role="group" aria-label={label} aria-labelledby={labelledBy} className="grid gap-1.5">
      {children.length > 0 && (
        <div aria-hidden="true" className={cn('grid items-center gap-1.5 text-xs font-medium text-faint', lead ? cols.lead : cols.even)}>
          <span>{columns[0]}</span>
          <span>{columns[1]}</span>
        </div>
      )}
      {children}
      <div className="mt-0.5 flex">{add}</div>
    </div>
  )
}

/**
 * FieldRow is one row: its two fields and Remove at its end. Remove waits for hover or focus, and
 * always shows on touch and on a row in error; it takes the row at once, since nothing is saved
 * until the form is. A row that is wrong says why under itself, in one sentence.
 */
export function FieldRow({ lead = false, error, errorId, removeLabel, onRemove, children }: { lead?: boolean; error?: string; errorId?: string; removeLabel: string; onRemove: () => void; children: ReactNode }) {
  return (
    <div className={cn('group/fr grid items-center gap-1.5', lead ? cols.lead : cols.even)}>
      {children}
      <button
        type="button"
        aria-label={removeLabel}
        title="Remove"
        onClick={onRemove}
        className={cn(
          buttonClass({ variant: 'ghost', size: 'icon' }),
          'transition-opacity duration-[120ms] group-focus-within/fr:opacity-100 group-hover/fr:opacity-100 motion-reduce:transition-none [@media(hover:none)]:opacity-100',
          error ? 'opacity-100' : 'opacity-0',
        )}
      >
        <X aria-hidden="true" />
      </button>
      {error && (
        <p id={errorId} className="col-span-full mb-0.5 text-xs text-danger">
          {error}
        </p>
      )}
    </div>
  )
}
