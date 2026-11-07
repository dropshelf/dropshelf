import type { DropDB, DropFilesPage, Instance } from '../api/types'
import { formatBytes as bytes, formatCount } from './format'

type Limits = NonNullable<Instance['platform']['db']['limits']>

/**
 * savedSummary is the Saved data row's line while it is closed (design/components/drop-viewer.md,
 * Settings 5): "2 collections · 1,204 records · 236 KB of 50 MB", or "Nothing saved yet". The byte
 * cap is the drop's own when the server sends one, the instance's otherwise.
 */
export function savedSummary(d: DropDB, limits: Limits): string {
  if (d.collections.length === 0) return 'Nothing saved yet'
  const max = d.limits?.maxBytesPerDrop ?? limits.maxBytesPerDrop
  return `${formatCount(d.collections.length, 'collection')} · ${formatCount(d.docs, 'record')} · ${bytes(d.bytes)} of ${bytes(max)}`
}

/**
 * filesSummary is the Uploaded files row's line while it is closed: "12 files · 48.2 MB of 100 MB",
 * "12+ files" while more pages wait, or "No files yet".
 */
export function filesSummary(pages: DropFilesPage[], more: boolean): string {
  const count = pages.reduce((n, p) => n + p.items.length, 0)
  if (count === 0) return 'No files yet'
  const usage = pages[0].usage
  return `${more ? `${count}+ files` : formatCount(count, 'file')} · ${bytes(usage.usedBytes)} of ${bytes(usage.maxBytes)}`
}
