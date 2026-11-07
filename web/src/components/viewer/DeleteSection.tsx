import { Trash2 } from 'lucide-react'
import { useEffect, useId, useRef, useState } from 'react'
import { detailOf } from '../../api/client'
import { useDropQueries } from '../../api/connectors'
import { useDeleteDrop, useDropDB, useDropFiles } from '../../api/queries'
import type { Drop, Instance, Version } from '../../api/types'
import { plural } from '../../lib/connectors'
import { hostOf } from '../../lib/drops'
import { formatBytes as bytes, formatCount } from '../../lib/format'
import Button from '../ui/Button'

/**
 * DeleteSection is Settings 7, Delete this drop (design/components/drop-viewer.md, design system
 * 1.16.0), the owner's and admins' alone. Delete… opens it in place: what stops, a list of what goes
 * with the drop (its versions, saved records, uploaded files and the queries that stop; a kind the
 * drop does not have is left out), and a field that has to hold the drop's name before Delete forever
 * turns on. Deleting closes the viewer.
 *
 * The counts come from the same listings the Data section reads, so they are already in the cache.
 */
export default function DeleteSection({ drop, instance, versions, onDeleted }: { drop: Drop; instance: Instance; versions: Version[]; onDeleted: () => void }) {
  const id = useId()
  const [open, setOpen] = useState(false)
  const [typed, setTyped] = useState('')
  const field = useRef<HTMLInputElement>(null)
  const opener = useRef<HTMLButtonElement>(null)
  const del = useDeleteDrop(drop.slug, { onDeleted })
  const dbOn = instance.platform?.db?.enabled === true && !!instance.platform.db.limits
  const filesOn = instance.platform?.files?.enabled === true
  const db = useDropDB(drop.slug, open && dbOn)
  const files = useDropFiles(drop.slug, open && filesOn)
  const queries = useDropQueries(drop.slug, open && instance.platform?.connectors?.enabled === true && drop.currentDeploy !== null)

  useEffect(() => {
    if (open) field.current?.focus()
  }, [open])

  const host = hostOf(drop)
  const kept = versions.filter((v) => !v.purged).length
  const records = db.data?.docs ?? 0
  const items = files.data?.pages.flatMap((p) => p.items).length ?? 0
  const goes = [
    kept > 0 && formatCount(kept, 'version'),
    records > 0 && db.data && `${formatCount(records, 'saved record')} in ${formatCount(db.data.collections.length, 'collection')}`,
    items > 0 && files.data && `${files.hasNextPage ? `${items}+ uploaded files` : formatCount(items, 'uploaded file')}, ${bytes(files.data.pages[0].usage.usedBytes)}`,
    (queries.data?.length ?? 0) > 0 && `and its ${plural(queries.data?.length ?? 0, 'query', 'queries')} stop`,
  ].filter(Boolean) as string[]

  return (
    <section aria-labelledby={`${id}-heading`} className="space-y-2">
      <h3 id={`${id}-heading`} className="text-base font-semibold">
        Delete this drop
      </h3>
      {!open ? (
        <div className="space-y-2.5 rounded-card border border-danger-line p-3 text-label">
          <p className="text-muted-foreground">The website, every version, its saved data and its uploaded files go for good.</p>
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
      ) : (
        <form
          aria-label={`Confirm deleting ${drop.slug}`}
          className="space-y-2.5 rounded-card border border-danger-line bg-danger-soft p-3 text-label"
          onSubmit={(e) => {
            e.preventDefault()
            if (typed === drop.slug) del.mutate()
          }}
        >
          <p>
            <b className="font-mono font-semibold">{host}</b> stops working within a minute and the name becomes free. This deletes, with no undo:
          </p>
          <ul className="list-disc pl-5">
            {goes.map((g) => (
              <li key={g}>{g}</li>
            ))}
          </ul>
          <label htmlFor={`${id}-confirm`} className="block font-semibold">
            Type <span className="font-mono">{drop.slug}</span> to confirm
          </label>
          <input
            ref={field}
            id={`${id}-confirm`}
            value={typed}
            onChange={(e) => setTyped(e.target.value)}
            autoComplete="off"
            spellCheck={false}
            className="h-9 w-full rounded-sm border border-input bg-card px-2.5 font-mono text-label hover:border-input-hover focus-ring"
          />
          {del.isError && (
            <p role="alert" className="text-danger">
              {detailOf(del.error)}
            </p>
          )}
          <div className="flex justify-end gap-2">
            <Button
              variant="outline"
              onClick={() => {
                setOpen(false)
                setTyped('')
                del.reset()
                requestAnimationFrame(() => opener.current?.focus())
              }}
            >
              Keep it
            </Button>
            <Button type="submit" variant="danger" disabled={typed !== drop.slug} loading={del.isPending}>
              Delete forever
            </Button>
          </div>
        </form>
      )}
    </section>
  )
}
