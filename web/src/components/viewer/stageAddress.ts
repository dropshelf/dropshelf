import type { Drop, Version } from '../../api/types'

/** stageUrl is the address the stage shows: a version's preview, a page of the live drop, or the drop's own. */
export function stageUrl(drop: Drop, preview: Version | null, at?: { path: string }): string {
  return preview?.previewUrl ?? (at ? new URL(at.path, drop.url).href : drop.url)
}

/** framable says whether the stage has a website to frame: something published, and a preview with an address. */
export function framable(drop: Drop, preview: Version | null): boolean {
  return drop.currentDeploy !== null && (!preview || !!preview.previewUrl)
}
