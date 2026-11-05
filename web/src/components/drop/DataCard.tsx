import { useId, useState } from 'react'
import { detailOf } from '../../api/client'
import { useDropDB, useWipeCollection } from '../../api/queries'
import type { Instance, Drop } from '../../api/types'
import Button from '../ui/Button'
import Dialog from '../ui/Dialog'
import { formatBytes as bytes } from '../../lib/format'

type Limits = NonNullable<Instance['platform']['db']['limits']>

/**
 * DataCard is the owner's view of a drop's database (design section 10): totals against the
 * limits, a row per collection with an export link and a wipe behind a confirmation that names
 * the count. It renders only when the instance enables the drop database and the reader manages
 * the drop; the page decides both.
 */
export default function DataCard({ drop, limits }: { drop: Drop; limits: Limits }) {
  const id = useId()
  const db = useDropDB(drop.slug, true)
  const wipe = useWipeCollection(drop.slug)
  const [wiping, setWiping] = useState<{ name: string; docs: number } | null>(null)

  if (db.isPending) return <p role="status" className="text-muted-foreground">Loading data</p>
  if (db.isError) return <p role="alert" className="text-danger">The drop's data could not be loaded. {detailOf(db.error)}</p>
  const d = db.data
  // The drop's own byte cap when the server sends one, the instance's otherwise.
  const maxBytes = d.limits?.maxBytesPerDrop ?? limits.maxBytesPerDrop
  return (
    <section aria-labelledby={`${id}-heading`} className="space-y-3">
      <h2 id={`${id}-heading`} className="text-lg font-semibold">Data</h2>
      <p className="text-sm text-muted-foreground">
        {d.docs.toLocaleString()} of {limits.maxDocsPerDrop.toLocaleString()} documents, {bytes(d.bytes)} of {bytes(maxBytes)}.
      </p>
      {d.collections.length === 0 ? (
        <p className="text-sm">No collections yet. A drop writes one with <code>dropshelf.db.collection(name).create(...)</code>.</p>
      ) : (
        <table className="w-full text-sm">
          <thead><tr><th className="text-left">Collection</th><th className="text-right">Documents</th><th className="text-right">Size</th><th><span className="sr-only">Actions</span></th></tr></thead>
          <tbody>
            {d.collections.map((c) => (
              <tr key={c.name}>
                <td className="font-mono">{c.name}</td>
                <td className="text-right">{c.docs.toLocaleString()}</td>
                <td className="text-right">{bytes(c.bytes)}</td>
                <td className="text-right space-x-2">
                  <a className="text-brand underline" href={`/api/v1/drops/${encodeURIComponent(drop.slug)}/db/${encodeURIComponent(c.name)}/export`}>Export</a>
                  <Button variant="outline" onClick={() => setWiping({ name: c.name, docs: c.docs })}>Wipe</Button>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
      {wiping && (
        <Dialog title={`Wipe ${wiping.name}`} open onOpenChange={(o) => { if (!o) setWiping(null) }}>
          <p>This deletes {wiping.docs.toLocaleString()} documents in {wiping.name}. Every open tab on the drop will reload its view. There is no undo; export first if you want a copy.</p>
          {wipe.isError && <p role="alert" className="text-danger">{detailOf(wipe.error)}</p>}
          <div className="flex justify-end gap-2">
            <Button variant="outline" onClick={() => setWiping(null)}>Cancel</Button>
            <Button onClick={() => wipe.mutate(wiping.name, { onSuccess: () => setWiping(null) })} disabled={wipe.isPending}>Wipe {wiping.name}</Button>
          </div>
        </Dialog>
      )}
    </section>
  )
}
