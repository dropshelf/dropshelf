import { CircleAlert, CircleCheck, Trash2 } from 'lucide-react'
import { useEffect, useId, useRef, useState } from 'react'
import { detailOf } from '../../api/client'
import { useDeleteDrop } from '../../api/queries'
import type { Drop } from '../../api/types'
import Button from '../ui/Button'

/**
 * DeleteSection is Delete this drop, the last section of Settings (design/components/drop-viewer.md),
 * the owner's and admins' alone. At rest, a box in the ordinary --border grey says what goes, with
 * Delete… at its right. Delete… opens the confirmation in place: a card on --card with a --danger-line
 * border, one line in --danger, "This cannot be undone.", then "Type demo-sales to confirm" with the
 * name in a mono chip so it is plain what to type, a field that shows a check once it matches, and
 * Keep it and Delete forever in equal halves. It lists nothing it would delete: the sections above say
 * what the drop holds. Deleting closes the viewer.
 */
export default function DeleteSection({ drop, onDeleted }: { drop: Drop; onDeleted: () => void }) {
  const id = useId()
  const [open, setOpen] = useState(false)
  const [typed, setTyped] = useState('')
  const field = useRef<HTMLInputElement>(null)
  const opener = useRef<HTMLButtonElement>(null)
  const del = useDeleteDrop(drop.slug, { onDeleted })

  useEffect(() => {
    if (open) field.current?.focus()
  }, [open])

  const matches = typed === drop.slug
  function keep() {
    setOpen(false)
    setTyped('')
    del.reset()
    requestAnimationFrame(() => opener.current?.focus())
  }

  return (
    <section aria-labelledby={`${id}-heading`} className="space-y-2">
      <h3 id={`${id}-heading`} className="text-base font-semibold">
        Delete this drop
      </h3>
      {!open ? (
        // The box in the system's ordinary --border grey; only the button carries the danger colours, at the right.
        <div className="space-y-2.5 rounded-card border p-3 text-label">
          <p className="text-muted-foreground">This website, all versions, all its saved data and its uploaded files will be deleted forever.</p>
          <div className="flex justify-end">
            <button
              ref={opener}
              type="button"
              onClick={() => setOpen(true)}
              className="inline-flex h-9 items-center gap-2 rounded-sm border border-danger-line bg-card px-3 text-sm font-medium text-danger transition-colors duration-[120ms] hover:border-danger hover:bg-danger-soft focus-ring"
            >
              <Trash2 aria-hidden="true" className="size-4" />
              Delete…
            </button>
          </div>
        </div>
      ) : (
        <form
          aria-label={`Confirm deleting ${drop.slug}`}
          className="space-y-3 rounded-card border border-danger-line bg-card p-3 text-label animate-in fade-in slide-in-from-bottom-1 duration-200 motion-reduce:animate-none"
          onSubmit={(e) => {
            e.preventDefault()
            if (matches) del.mutate()
          }}
        >
          <p className="flex items-center gap-1.5 font-semibold text-danger">
            <CircleAlert aria-hidden="true" className="size-4 shrink-0" />
            This cannot be undone.
          </p>
          <div className="space-y-1.5">
            <label htmlFor={`${id}-confirm`} className="block font-medium">
              Type{' '}
              <code className="rounded-sm border bg-muted px-1.5 py-px font-mono text-[12.5px] font-medium whitespace-nowrap text-foreground">{drop.slug}</code>{' '}
              to confirm
            </label>
            <div className="relative">
              <input
                ref={field}
                id={`${id}-confirm`}
                value={typed}
                onChange={(e) => setTyped(e.target.value)}
                // Esc in the field puts the question away and leaves the viewer open.
                data-escape-stays
                onKeyDown={(e) => {
                  if (e.key === 'Escape' && !del.isPending) {
                    e.stopPropagation()
                    keep()
                  }
                }}
                autoComplete="off"
                autoCapitalize="off"
                spellCheck={false}
                className="h-9 w-full rounded-sm border border-input bg-card pr-9 pl-2.5 font-mono text-label hover:border-input-hover outline-none focus:border-input-hover"
              />
              {/* A check once the name matches, so the reader knows Delete forever is ready. */}
              {matches && <CircleCheck aria-hidden="true" className="absolute top-1/2 right-2.5 size-4 -translate-y-1/2 text-success" />}
            </div>
          </div>
          {del.isError && (
            <p role="alert" className="text-danger">
              {detailOf(del.error)}
            </p>
          )}
          <div className="grid grid-cols-2 gap-2">
            <Button variant="outline" onClick={keep} disabled={del.isPending}>
              Keep it
            </Button>
            <Button type="submit" variant="danger" disabled={!matches} loading={del.isPending}>
              Delete forever
            </Button>
          </div>
        </form>
      )}
    </section>
  )
}
