import { ExternalLink, Trash2 } from 'lucide-react'
import { useRef, useState } from 'react'
import { detailOf } from '../../api/client'
import { useDeleteDropAsset, useDropAssets, useUser } from '../../api/queries'
import type { Drop, DropAsset } from '../../api/types'
import { relative } from '../../lib/expiry'
import { formatBytes as bytes } from '../../lib/format'
import Button from '../ui/Button'
import { buttonClass } from '../ui/buttonClass'
import Dialog from '../ui/Dialog'

/** Uploader names the member who uploaded an asset, falling back to the id while the profile loads. */
function Uploader({ id }: { id: string }) {
  const user = useUser(id)
  return <>{user.data?.name || user.data?.email || id}</>
}

// The first assets shown before "Show all": enough to recognise the drop's, few enough to keep
// Settings short.
const FIRST = 5

/**
 * AssetsCard is the body of the Uploaded assets row (design 2026-10-04 section 19, and drop-viewer.md,
 * Settings 5): a meter of the drop's asset storage, then a row per asset, newest first, with Open on
 * the drop's own address and Delete behind a confirmation. The first five show, then Show all, and
 * Load more past a page. Settings renders it only when the instance enables uploaded assets.
 */
export default function AssetsCard({ drop }: { drop: Drop }) {
  const assets = useDropAssets(drop.slug)
  const del = useDeleteDropAsset(drop.slug)
  const [deleting, setDeleting] = useState<DropAsset | null>(null)
  const [all, setAll] = useState(false)
  // Where focus goes when the deleted row's button is gone.
  const list = useRef<HTMLUListElement>(null)

  if (assets.isPending) return <p role="status" className="text-label text-text-muted">Loading assets</p>
  if (assets.isError) return <p role="alert" className="text-label text-danger">The drop's assets could not be loaded. {detailOf(assets.error)}</p>
  const pages = assets.data.pages
  const items = pages.flatMap((p) => p.items)
  const usage = pages[0].usage
  const shown = all ? items : items.slice(0, FIRST)
  const now = new Date()
  return (
    <div>
      <div role="progressbar" aria-label="Assets storage used" aria-valuemin={0} aria-valuemax={usage.maxBytes} aria-valuenow={usage.usedBytes} className="mt-1 mb-1.5 h-1.5 w-full overflow-hidden rounded-full bg-sunken shadow-[inset_0_0_0_1px_var(--line)]">
        <div className="h-full rounded-full bg-accent" style={{ width: `${Math.min(100, usage.maxBytes > 0 ? (usage.usedBytes / usage.maxBytes) * 100 : 0)}%` }} />
      </div>
      <p className="mb-1 text-xs text-text-muted">An asset is at most {bytes(usage.maxFileBytes)}.</p>
      {items.length === 0 ? (
        <p className="text-xs text-text-muted">
          No assets yet. A page uploads one with <code className="font-mono">dropshelf.assets.upload(file)</code>.
        </p>
      ) : (
        <ul ref={list} tabIndex={-1} aria-label="Uploaded assets" className="outline-none [&>li+li]:shadow-[0_-1px_0_var(--line)]">
          {shown.map((f) => (
            <li key={f.id} aria-label={f.name} className="flex min-h-8 items-center gap-1 py-1">
              <span className="min-w-0 flex-1">
                <b className="block truncate font-mono text-xs font-medium text-text">{f.name}</b>
                <span className="block truncate text-xs text-text-muted">
                  {bytes(f.size)} · <Uploader id={f.createdBy} /> · {relative(now, new Date(f.createdAt))}
                </span>
              </span>
              <a
                href={drop.url + f.url}
                target="_blank"
                rel="noreferrer"
                aria-label={`Open ${f.name}`}
                title="Open"
                className={buttonClass({ variant: 'ghost', size: 'icon-sm' })}
              >
                <ExternalLink aria-hidden="true" />
              </a>
              <Button variant="ghost" size="icon-sm" aria-label={`Delete ${f.name}`} title="Delete" onClick={() => { del.reset(); setDeleting(f) }}>
                <Trash2 aria-hidden="true" />
              </Button>
            </li>
          ))}
        </ul>
      )}
      {items.length > FIRST && (
        <button type="button" onClick={() => setAll(!all)} className="mt-2 cursor-pointer rounded-sm text-xs font-medium text-accent-text underline-offset-2 hover:underline focus-ring">
          {all ? 'Show fewer' : `Show all ${assets.hasNextPage ? `${items.length}+` : items.length} assets`}
        </button>
      )}
      {(all || items.length <= FIRST) && assets.hasNextPage && (
        <Button variant="secondary" size="sm" className="mt-2 ml-2" onClick={() => void assets.fetchNextPage()} loading={assets.isFetchingNextPage}>Load more</Button>
      )}
      {del.isError && !deleting && <p role="alert" className="mt-2 text-label text-danger">{detailOf(del.error)}</p>}
      {deleting && (
        <Dialog title={`Delete ${deleting.name}`} open onOpenChange={(o) => { if (!o) setDeleting(null) }} fallbackFocus={list}>
          <p>This deletes {deleting.name} ({bytes(deleting.size)}) from the drop. Pages that show it will find it gone. There is no undo.</p>
          {del.isError && <p role="alert" className="text-danger">{detailOf(del.error)}</p>}
          <div className="flex justify-end gap-2">
            <Button variant="secondary" onClick={() => setDeleting(null)}>Cancel</Button>
            <Button variant="danger" onClick={() => del.mutate(deleting.id, { onSuccess: () => setDeleting(null), onError: () => setDeleting(null) })} loading={del.isPending}>Delete</Button>
          </div>
        </Dialog>
      )}
    </div>
  )
}
