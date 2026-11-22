import { Clapperboard, File, Image, type LucideIcon } from 'lucide-react'
import type { DropAsset } from '../../api/types'

export type AssetKind = 'video' | 'image' | 'other'

/**
 * assetKinds are the types Uploaded assets splits the drop's storage by (design
 * explorations/data-section-explorations.html, Uploaded assets 3): each with its word, the fill of
 * its part of the meter and its legend dot, and the icon a tile shows when there is no picture.
 */
export const assetKinds: { key: AssetKind; label: string; fill: string; icon: LucideIcon }[] = [
  { key: 'video', label: 'Video', fill: 'bg-accent', icon: Clapperboard },
  { key: 'image', label: 'Images', fill: 'bg-teal-300', icon: Image },
  { key: 'other', label: 'Other', fill: 'bg-slate-400', icon: File },
]

/** kindOf is an asset's kind from the type it is stored with. */
export function kindOf(type: string): AssetKind {
  if (type.startsWith('video/')) return 'video'
  if (type.startsWith('image/')) return 'image'
  return 'other'
}

/** bytesByKind adds up the listed assets' sizes per kind. */
export function bytesByKind(items: DropAsset[]): Record<AssetKind, number> {
  const out: Record<AssetKind, number> = { video: 0, image: 0, other: 0 }
  for (const f of items) out[kindOf(f.type)] += f.size
  return out
}
