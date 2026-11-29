import type { Drop, Version } from '../../api/types'

/** stageUrl is the address the stage shows: a version's preview, a page of the live drop, or the drop's own. */
export function stageUrl(drop: Drop, preview: Version | null, at?: { path: string }): string {
  return preview?.previewUrl ?? (at ? new URL(at.path, drop.url).href : drop.url)
}

/**
 * framable says whether the stage has a website to frame: a preview with an address of its own, or
 * with no preview something published. A draft can be previewed before anything is published.
 */
export function framable(drop: Drop, preview: Version | null): boolean {
  return preview ? !!preview.previewUrl : drop.currentDeploy !== null
}
