import type { Drop, Version } from '../api/types'

/**
 * waitingVersion is the version that needs the reader: the one the drop names as waiting to be made
 * live (the server's rule, which also leaves out a version being purged), found in its versions list
 * so the viewer can preview and publish it. null when none waits or the list does not have it yet.
 */
export function waitingVersion(drop: Drop, versions: Version[]): Version | null {
  const id = drop.waitingVersion?.id
  return id ? (versions.find((v) => v.id === id) ?? null) : null
}
