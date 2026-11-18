import { Download, Eraser } from 'lucide-react'
import { useState } from 'react'
import { detailOf } from '../../api/client'
import { useDropDB, useWipeCollection } from '../../api/queries'
import type { Drop } from '../../api/types'
import { formatBytes as bytes, formatCount } from '../../lib/format'
import Button from '../ui/Button'
import Dialog from '../ui/Dialog'

/**
 * DataCard is the body of the Saved data row: what the drop's pages have saved in its database, a
 * row per collection with Export and Clear, and Clear behind a confirmation that names the count.
 * The API calls them documents; the interface says records, and clears a collection rather than
 * wiping it (design system 1.16.0, Writing). Settings renders it only when the instance enables the
 * drop database.
 */
export default function DataCard({ drop }: { drop: Drop }) {
  const db = useDropDB(drop.slug, true)
  const wipe = useWipeCollection(drop.slug)
  const [clearing, setClearing] = useState<{ name: string; docs: number } | null>(null)

  if (db.isPending) return <p role="status" className="text-sm text-muted-foreground">Loading saved data</p>
  if (db.isError) return <p role="alert" className="text-sm text-danger">The drop's saved data could not be loaded. {detailOf(db.error)}</p>
  const d = db.data
  return (
    <div>
      {d.collections.length === 0 ? (
        <p className="text-xs text-muted-foreground">
          Nothing saved yet. A page saves with <code>dropshelf.db.collection(name)</code>.
        </p>
      ) : (
        <ul aria-label="Collections">
          {d.collections.map((c) => (
            <li key={c.name} aria-label={c.name} className="flex min-h-10 items-center gap-2.5 border-t py-1.5 first:border-t-0">
              <span className="min-w-0 flex-1">
                <b className="block truncate font-mono text-label font-semibold">{c.name}</b>
                <span className="block truncate text-xs text-muted-foreground">
                  {formatCount(c.docs, 'record')} · {bytes(c.bytes)}
                  {c.shared ? ' · anyone can edit' : ''}
                </span>
              </span>
              <a
                href={`/api/v1/drops/${encodeURIComponent(drop.slug)}/db/${encodeURIComponent(c.name)}/export`}
                className="inline-flex h-7 shrink-0 items-center gap-1.5 rounded-md border border-input bg-card px-2.5 text-label font-medium hover:border-input-hover hover:bg-subtle focus-ring"
              >
                <Download aria-hidden="true" className="size-3.5" />
                Export
              </a>
              <Button variant="outline" size="sm" aria-label={`Clear ${c.name}`} title={`Clear ${c.name}`} className="w-7 px-0" onClick={() => setClearing({ name: c.name, docs: c.docs })}>
                <Eraser aria-hidden="true" />
              </Button>
            </li>
          ))}
        </ul>
      )}
      {clearing && (
        <Dialog title={`Clear ${clearing.name}`} open onOpenChange={(o) => { if (!o) setClearing(null) }}>
          <p>This deletes {formatCount(clearing.docs, 'record')} in {clearing.name}. Every open tab on the drop reloads its view. There is no undo; export first if you want a copy.</p>
          {wipe.isError && <p role="alert" className="text-danger">{detailOf(wipe.error)}</p>}
          <div className="flex justify-end gap-2">
            <Button variant="outline" onClick={() => setClearing(null)}>Cancel</Button>
            <Button variant="danger" onClick={() => wipe.mutate(clearing.name, { onSuccess: () => setClearing(null) })} loading={wipe.isPending}>Clear {clearing.name}</Button>
          </div>
        </Dialog>
      )}
    </div>
  )
}
