import type { DropDB, DropAssetsPage, Instance } from '../api/types'
import { formatBytes as bytes, formatCount } from './format'

type Limits = NonNullable<Instance['platform']['db']['limits']>

/**
 * savedSummary is the Saved data row's line while it is closed (design/components/drop-viewer.md,
 * Settings 5): "2 collections · 1,204 records · 236 KB of 50 MB", or "Nothing saved yet". The byte
 * cap is the drop's own when the server sends one, the instance's otherwise.
 */
export function savedSummary(d: DropDB, limits: Limits): string {
  // A collection anyone can edit is listed before it holds a record; the summary counts what is saved.
  const saved = d.collections.filter((c) => c.docs > 0).length
  if (saved === 0) return 'Nothing saved yet'
  const max = d.limits?.maxBytesPerDrop ?? limits.maxBytesPerDrop
  return `${formatCount(saved, 'collection')} · ${formatCount(d.docs, 'record')} · ${bytes(d.bytes)} of ${bytes(max)}`
}

/**
 * assetsSummary is the Uploaded assets row's line while it is closed: "12 assets · 48.2 MB of 100 MB",
 * "12+ assets" while more pages wait, or "No assets yet".
 */
export function assetsSummary(pages: DropAssetsPage[], more: boolean): string {
  const count = pages.reduce((n, p) => n + p.items.length, 0)
  if (count === 0) return 'No assets yet'
  const usage = pages[0].usage
  return `${more ? `${count}+ assets` : formatCount(count, 'asset')} · ${bytes(usage.usedBytes)} of ${bytes(usage.maxBytes)}`
}
