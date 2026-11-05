import { useId, useRef, useState } from 'react'
import { detailOf } from '../../api/client'
import { useDeleteDropFile, useDropFiles, useUser } from '../../api/queries'
import type { Drop, DropFile } from '../../api/types'
import { relative } from '../../lib/expiry'
import { formatBytes as bytes, formatCount } from '../../lib/format'
import Button from '../ui/Button'
import Dialog from '../ui/Dialog'

/** Uploader names the member who uploaded a file, falling back to the id while the profile loads. */
function Uploader({ id }: { id: string }) {
  const user = useUser(id)
  return <>{user.data?.name || user.data?.email || id}</>
}

/**
 * FilesCard is the view of a drop's uploaded files for those who can edit it (design 2026-10-04
 * section 19): usage against the drop's cap, a row per file with an open link on the drop's own
 * address, and a delete behind a confirmation. The page renders it only when the instance enables
 * file uploads and the reader can edit the drop.
 */
export default function FilesCard({ drop }: { drop: Drop }) {
  const id = useId()
  const files = useDropFiles(drop.slug)
  const del = useDeleteDropFile(drop.slug)
  const [deleting, setDeleting] = useState<DropFile | null>(null)
  // Where focus goes when the deleted row's button is gone.
  const heading = useRef<HTMLHeadingElement>(null)

  if (files.isPending) return <p role="status" className="text-muted-foreground">Loading files</p>
  if (files.isError) return <p role="alert" className="text-danger">The drop's files could not be loaded. {detailOf(files.error)}</p>
  const pages = files.data.pages
  const items = pages.flatMap((p) => p.items)
  const usage = pages[0].usage
  const now = new Date()
  return (
    <section aria-labelledby={`${id}-heading`} className="space-y-3">
      <h2 id={`${id}-heading`} ref={heading} tabIndex={-1} className="text-lg font-semibold">Files</h2>
      <p className="text-sm text-muted-foreground">
        {files.hasNextPage ? `${items.length}+ files` : formatCount(items.length, 'file')}, {bytes(usage.usedBytes)} of {bytes(usage.maxBytes)}. A file is at most {bytes(usage.maxFileBytes)}.
      </p>
      <div role="progressbar" aria-label="Files storage used" aria-valuemin={0} aria-valuemax={usage.maxBytes} aria-valuenow={usage.usedBytes}
        className="h-2 w-full overflow-hidden rounded bg-border/60">
        <div className="h-full bg-primary" style={{ width: `${Math.min(100, usage.maxBytes > 0 ? (usage.usedBytes / usage.maxBytes) * 100 : 0)}%` }} />
      </div>
      {items.length === 0 ? (
        <p className="text-sm">No files yet. A page uploads one with <code>dropshelf.files.upload(file)</code>.</p>
      ) : (
        <table className="w-full text-sm">
          <thead><tr><th className="text-left">Name</th><th className="text-left">Uploaded by</th><th className="text-right">Size</th><th className="text-left">Uploaded</th><th><span className="sr-only">Actions</span></th></tr></thead>
          <tbody>
            {items.map((f) => (
              <tr key={f.id}>
                <td className="break-all">{f.name}</td>
                <td><Uploader id={f.createdBy} /></td>
                <td className="text-right">{bytes(f.size)}</td>
                <td>{relative(new Date(f.createdAt), now)}</td>
                <td className="text-right space-x-2">
                  <a className="text-brand underline" href={drop.url + f.url} target="_blank" rel="noreferrer" aria-label={`Open ${f.name}`}>Open</a>
                  <Button variant="outline" aria-label={`Delete ${f.name}`} onClick={() => { del.reset(); setDeleting(f) }}>Delete</Button>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
      {files.hasNextPage && (
        <Button variant="outline" onClick={() => void files.fetchNextPage()} disabled={files.isFetchingNextPage}>Load more</Button>
      )}
      {deleting && (
        <Dialog title={`Delete ${deleting.name}`} open onOpenChange={(o) => { if (!o) setDeleting(null) }} fallbackFocus={heading}>
          <p>This deletes {deleting.name} ({bytes(deleting.size)}) from the drop. Pages that show it will find it gone. There is no undo.</p>
          {del.isError && <p role="alert" className="text-danger">{detailOf(del.error)}</p>}
          <div className="flex justify-end gap-2">
            <Button variant="outline" onClick={() => setDeleting(null)}>Cancel</Button>
            <Button onClick={() => del.mutate(deleting.id, { onSuccess: () => setDeleting(null) })} disabled={del.isPending}>Delete</Button>
          </div>
        </Dialog>
      )}
    </section>
  )
}
