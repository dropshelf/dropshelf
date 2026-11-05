/**
 * carriesFiles asks whether a drag holds files at all, so that dragging selected text across the
 * page does not tint it or hand the dialog an empty collection. types is what a browser exposes
 * during dragover, where the files themselves are still protected; items is the fallback for a
 * drag data store that names no types.
 */
export function carriesFiles(dt: DataTransfer | null): boolean {
  if (!dt) return false
  if (Array.from(dt.types ?? []).includes('Files')) return true
  return Array.from(dt.items ?? []).some((item) => item.kind === 'file')
}
