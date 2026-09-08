export type Collected = { path: string; file: File }

export type Collection =
  | { kind: 'files'; files: Collected[]; totalBytes: number; hasIndex: boolean }
  | { kind: 'zip'; file: File }

// Spec 18: what a folder drop leaves behind. The server ignores __MACOSX and the two files as well.
export const IGNORED_FILES: ReadonlySet<string> = new Set(['.DS_Store', 'Thumbs.db'])
export const IGNORED_DIRS: ReadonlySet<string> = new Set(['.git', 'node_modules'])

/**
 * isIgnored matches the noise a folder drop carries with it. .git and node_modules are matched as any
 * path segment, the last one included, because a git worktree and a submodule both leave a .git file
 * where the directory would otherwise be.
 */
export function isIgnored(path: string): boolean {
  const segs = path.split('/')
  if (IGNORED_FILES.has(segs[segs.length - 1])) return true
  return segs.some((s) => IGNORED_DIRS.has(s))
}

// Windows hands over backslashes, and an entry's fullPath starts at the filesystem root with a slash.
function clean(path: string): string {
  return path
    .replace(/\\/g, '/')
    .split('/')
    .filter((s) => s !== '' && s !== '.')
    .join('/')
}

/**
 * normalize drops ignored entries and strips one common root folder, so dropping `dist/` and dropping
 * its contents produce the same archive. Requiring every path to be nested is what keeps the root in
 * place when something already sits at the top level, index.html most of all.
 */
export function normalize(items: Collected[]): Collected[] {
  const kept = items.map((c) => ({ ...c, path: clean(c.path) })).filter((c) => c.path !== '' && !isIgnored(c.path))
  if (kept.length === 0) return kept
  const roots = new Set(kept.map((c) => c.path.split('/')[0]))
  const allNested = kept.every((c) => c.path.includes('/'))
  if (roots.size === 1 && allNested) {
    const root = [...roots][0]
    return kept.map((c) => ({ ...c, path: c.path.slice(root.length + 1) }))
  }
  return kept
}

export function summarize(files: Collected[]): Collection {
  return {
    kind: 'files',
    files,
    totalBytes: files.reduce((n, c) => n + c.file.size, 0),
    hasIndex: files.some((c) => c.path === 'index.html'),
  }
}

function isZip(file: File): boolean {
  return file.type === 'application/zip' || file.type === 'application/x-zip-compressed' || /\.zip$/i.test(file.name)
}

/**
 * collectFromFileList handles <input type="file" webkitdirectory> and <input type="file" multiple>.
 * The zip passthrough is restricted to a standalone file: one with no webkitRelativePath, which is
 * how a plain file input's selection is told apart from a directory input's. A folder picked through
 * webkitdirectory always has a relative path on every entry, even when only one entry survives, so a
 * folder whose sole file happens to be a zip is normalised and run through the ignore rules like any
 * other folder, and produces the same archive a drop of that folder would.
 */
export async function collectFromFileList(list: FileList | File[]): Promise<Collection> {
  const files = Array.from(list)
  if (files.length === 1 && !files[0].webkitRelativePath && isZip(files[0])) return { kind: 'zip', file: files[0] }
  const items = files.map((file) => ({ path: file.webkitRelativePath || file.name, file }))
  return summarize(normalize(items))
}

function fileOf(entry: FileSystemFileEntry): Promise<File> {
  return new Promise((ok, err) => entry.file(ok, err))
}

// readEntries hands back at most a hundred entries per call and an empty batch at the end.
async function readAll(entry: FileSystemDirectoryEntry): Promise<FileSystemEntry[]> {
  const reader = entry.createReader()
  const out: FileSystemEntry[] = []
  for (;;) {
    const batch = await new Promise<FileSystemEntry[]>((ok, err) => reader.readEntries(ok, err))
    if (batch.length === 0) return out
    out.push(...batch)
  }
}

async function walk(entry: FileSystemEntry, out: Collected[]): Promise<void> {
  // Pruning here as well as in normalize is what keeps a mistaken drop of a project root cheap: a
  // node_modules walked in full is tens of thousands of readEntries and file() calls, all discarded.
  if (IGNORED_FILES.has(entry.name) || IGNORED_DIRS.has(entry.name)) return
  // isFile and isDirectory are the API's own discriminators; TypeScript types them as plain booleans.
  if (entry.isFile) {
    out.push({ path: entry.fullPath, file: await fileOf(entry as FileSystemFileEntry) })
    return
  }
  if (entry.isDirectory) {
    for (const child of await readAll(entry as FileSystemDirectoryEntry)) await walk(child, out)
  }
}

type Root = { entry: FileSystemEntry | null; file: File | null }

/**
 * readRoots reads the drag data store, which is only readable while the drop event is being
 * dispatched: once the handler has yielded, Chrome answers null from both webkitGetAsEntry and
 * getAsFile. So every item is taken here, synchronously, and the walk below works from what was
 * captured.
 */
function readRoots(dt: DataTransfer): Root[] {
  const out: Root[] = []
  for (const item of Array.from(dt.items)) {
    if (item.kind !== 'file') continue
    const root = { entry: item.webkitGetAsEntry(), file: item.getAsFile() }
    if (root.entry || root.file) out.push(root)
  }
  return out
}

/** collectFromDataTransfer walks dropped folders through webkitGetAsEntry, which every target browser supports. */
export async function collectFromDataTransfer(dt: DataTransfer): Promise<Collection> {
  const dropped = readRoots(dt)
  // A folder Chrome happens to call site.zip still has a directory entry, so the entry decides.
  const only = dropped.length === 1 ? dropped[0] : null
  if (only?.file && !only.entry?.isDirectory && isZip(only.file)) return { kind: 'zip', file: only.file }
  const out: Collected[] = []
  for (const root of dropped) {
    if (root.entry) await walk(root.entry, out)
    else if (root.file) out.push({ path: root.file.name, file: root.file })
  }
  return summarize(normalize(out))
}
