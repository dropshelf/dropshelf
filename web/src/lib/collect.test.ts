import { describe, expect, test } from 'vitest'
import {
  collectFromDataTransfer,
  collectFromFileList,
  isIgnored,
  prepare,
  strippedRoot,
  summarize,
  type Collected,
} from './collect'

function f(path: string, size = 1): Collected {
  const file = new File([new Uint8Array(size)], path.split('/').pop() ?? path)
  return { path, file }
}

describe('isIgnored', () => {
  test('ignores the noise files and folders from spec 18', () => {
    expect(isIgnored('.DS_Store')).toBe(true)
    expect(isIgnored('a/b/Thumbs.db')).toBe(true)
    expect(isIgnored('.git/config')).toBe(true)
    expect(isIgnored('src/node_modules/x/index.js')).toBe(true)
    expect(isIgnored('index.html')).toBe(false)
    expect(isIgnored('assets/.gitkeep')).toBe(false)
  })
  // A git worktree and a submodule both replace the .git directory with a .git file.
  test('ignores .git and node_modules as any segment, file or folder', () => {
    expect(isIgnored('.git')).toBe(true)
    expect(isIgnored('site/.git')).toBe(true)
    expect(isIgnored('node_modules')).toBe(true)
  })
})

// prepare tidies and filters and nothing else. The common root belongs to the server, spec 9.1 step
// 3, and stripping it here as well is what published a nested folder at the wrong addresses; the
// cross-layer table in deployContract.test.ts is what holds the two ends together now.
describe('prepare', () => {
  test('keeps the common root folder, which the server strips', () => {
    const out = prepare([f('dist/index.html'), f('dist/assets/app.js'), f('dist/.DS_Store')])
    expect(out.map((c) => c.path)).toEqual(['dist/index.html', 'dist/assets/app.js'])
  })
  test('keeps the subdirectory a nested folder puts every file in', () => {
    const out = prepare([f('project/docs/index.html'), f('project/docs/help.html')])
    expect(out.map((c) => c.path)).toEqual(['project/docs/index.html', 'project/docs/help.html'])
  })
  test('keeps paths when index.html is already at the root', () => {
    const out = prepare([f('index.html'), f('docs/index.html')])
    expect(out.map((c) => c.path)).toEqual(['index.html', 'docs/index.html'])
  })
  test('keeps paths when there is more than one top-level entry', () => {
    const out = prepare([f('a/x.html'), f('b/y.html')])
    expect(out.map((c) => c.path)).toEqual(['a/x.html', 'b/y.html'])
  })
  test('a single root file is left alone', () => {
    expect(prepare([f('index.html')]).map((c) => c.path)).toEqual(['index.html'])
  })
  test('backslashes and leading slashes are tidied', () => {
    expect(prepare([f('\\site\\index.html'), f('/site/a.css')]).map((c) => c.path)).toEqual(['site/index.html', 'site/a.css'])
  })
  test('a collection of nothing but noise prepares to nothing', () => {
    expect(prepare([f('dist/.DS_Store'), f('dist/.git/HEAD')])).toEqual([])
  })
})

// strippedRoot is a mirror of internal/deploy.Inspect's own rule and is only ever read, never
// applied. Its cases are the server's: one shared first segment, and nothing at the root.
describe('strippedRoot', () => {
  test('names the one common root', () => {
    expect(strippedRoot(['dist/index.html', 'dist/assets/app.js'])).toBe('dist')
    expect(strippedRoot(['project/docs/index.html', 'project/docs/help.html'])).toBe('project')
    expect(strippedRoot(['dist/a/b/c/page.html'])).toBe('dist')
  })
  test('names none when something sits at the root', () => {
    expect(strippedRoot(['index.html', 'docs/help.html'])).toBe('')
    expect(strippedRoot(['dist/index.html', 'README.md'])).toBe('')
    expect(strippedRoot(['index.html'])).toBe('')
  })
  test('names none when the first segments differ', () => {
    expect(strippedRoot(['a/x.html', 'b/y.html'])).toBe('')
  })
  test('names none for nothing at all', () => {
    expect(strippedRoot([])).toBe('')
  })
})

describe('summarize', () => {
  test('counts bytes and detects a root index.html', () => {
    const s = summarize([f('index.html', 10), f('a.css', 5)])
    expect(s).toMatchObject({ kind: 'files', totalBytes: 15, hasIndex: true })
    expect(summarize([f('about.html')])).toMatchObject({ hasIndex: false })
  })
  // hasIndex is about the published site, so it looks past the root the server will strip. Without
  // that, every folder drop would carry the missing-root-index warning.
  test('looks past the root the server will strip', () => {
    expect(summarize([f('dist/index.html'), f('dist/a.css')])).toMatchObject({ hasIndex: true })
    expect(summarize([f('dist/about.html')])).toMatchObject({ hasIndex: false })
  })
  // The case the double strip got wrong in both directions: no index at the published root, and the
  // warning has to say so.
  test('warns for a folder whose index sits one level down', () => {
    expect(summarize([f('project/docs/index.html'), f('project/docs/help.html')])).toMatchObject({ hasIndex: false })
  })
})

describe('collectFromFileList', () => {
  test('uses webkitRelativePath from a folder picker and keeps the root', async () => {
    const a = new File(['x'], 'index.html')
    Object.defineProperty(a, 'webkitRelativePath', { value: 'site/index.html' })
    const b = new File(['y'], 'app.js')
    Object.defineProperty(b, 'webkitRelativePath', { value: 'site/assets/app.js' })
    const c = await collectFromFileList([a, b])
    expect(c.kind).toBe('files')
    if (c.kind === 'files') expect(c.files.map((x) => x.path)).toEqual(['site/index.html', 'site/assets/app.js'])
    // The root is still on the paths, and the warning already knows the server will take it off.
    expect(c).toMatchObject({ hasIndex: true })
  })
  test('a single zip passes through', async () => {
    const z = new File([new Uint8Array(4)], 'site.zip', { type: 'application/zip' })
    const c = await collectFromFileList([z])
    expect(c).toMatchObject({ kind: 'zip' })
  })
  test('a zip among other files is just a file', async () => {
    const z = new File([new Uint8Array(4)], 'site.zip', { type: 'application/zip' })
    const c = await collectFromFileList([z, new File(['x'], 'index.html')])
    expect(c.kind).toBe('files')
  })
  test('a zip the picker gave no type is recognised by its name', async () => {
    const c = await collectFromFileList([new File([new Uint8Array(4)], 'Site.ZIP')])
    expect(c).toMatchObject({ kind: 'zip' })
  })
  // A folder picked with only a zip inside it must produce the same archive a drop of that folder
  // would: the zip's contents, not the zip itself passed through untouched. webkitRelativePath is
  // what tells a folder-picker entry apart from a standalone file chosen through a plain input.
  test('a folder whose only file is a zip is deployed as a folder, not passed through', async () => {
    const z = new File([new Uint8Array(4)], 'archive.zip', { type: 'application/zip' })
    Object.defineProperty(z, 'webkitRelativePath', { value: 'site/archive.zip' })
    const c = await collectFromFileList([z])
    expect(c.kind).toBe('files')
    if (c.kind === 'files') expect(c.files.map((x) => x.path)).toEqual(['site/archive.zip'])
  })
  test('a folder whose only file is a zip under an ignored directory is dropped by the ignore rule', async () => {
    const z = new File([new Uint8Array(4)], 'archive.zip', { type: 'application/zip' })
    Object.defineProperty(z, 'webkitRelativePath', { value: 'site/.git/archive.zip' })
    const c = await collectFromFileList([z])
    expect(c).toMatchObject({ kind: 'files', files: [] })
  })
})

// jsdom implements neither webkitGetAsEntry nor the entry API it returns, so the drag data store is
// faked here. The fakes copy the two behaviours of the real thing that the walk has to cope with:
// readEntries hands back a bounded batch per call and an empty batch at the end, and both callbacks
// are asynchronous.
type Tree = { [name: string]: Tree | string }

// Every fullPath the walk actually asks the filesystem about, so a test can prove what was skipped.
const touched: string[] = []

function entryFor(name: string, fullPath: string, node: Tree | string): FileSystemEntry {
  if (typeof node === 'string') {
    const entry = {
      isFile: true,
      isDirectory: false,
      name,
      fullPath,
      file: (ok: (file: File) => void) => {
        touched.push(fullPath)
        queueMicrotask(() => ok(new File([node], name)))
      },
    }
    return entry as unknown as FileSystemEntry
  }
  const children = Object.entries(node).map(([child, sub]) => entryFor(child, `${fullPath}/${child}`, sub))
  const entry = {
    isFile: false,
    isDirectory: true,
    name,
    fullPath,
    createReader: () => {
      touched.push(fullPath)
      let sent = 0
      return {
        readEntries: (ok: (entries: FileSystemEntry[]) => void) => {
          const batch = children.slice(sent, sent + 2)
          sent += batch.length
          queueMicrotask(() => ok(batch))
        },
      }
    },
  }
  return entry as unknown as FileSystemEntry
}

type Root = { entry?: FileSystemEntry; file?: File }

function dropOf(roots: Root[], { neuter = false } = {}): DataTransfer {
  // A real drag data store is only readable while the drop event is being dispatched: in Chrome both
  // webkitGetAsEntry and getAsFile answer null once the handler has yielded. neuter models that.
  let live = true
  if (neuter) queueMicrotask(() => (live = false))
  const items = roots.map((root) => ({
    kind: 'file',
    type: root.file?.type ?? '',
    webkitGetAsEntry: () => (live ? root.entry ?? null : null),
    getAsFile: () => (live ? root.file ?? null : null),
  }))
  return { items } as unknown as DataTransfer
}

function tree(t: Tree): Root[] {
  return Object.entries(t).map(([name, node]) => ({ entry: entryFor(name, `/${name}`, node) }))
}

describe('collectFromDataTransfer', () => {
  test('walks a dropped folder and keeps its root, which the server strips', async () => {
    const c = await collectFromDataTransfer(
      dropOf(tree({ dist: { 'index.html': '<h1>hi</h1>', assets: { 'app.js': 'x' }, '.DS_Store': 'junk' } })),
    )
    expect(c.kind).toBe('files')
    if (c.kind !== 'files') return
    expect(c.files.map((x) => x.path).sort()).toEqual(['dist/assets/app.js', 'dist/index.html'])
    expect(c.hasIndex).toBe(true)
    expect(await c.files.find((x) => x.path === 'dist/index.html')?.file.text()).toBe('<h1>hi</h1>')
  })

  test('keeps reading a directory until the reader returns an empty batch', async () => {
    const many: Tree = {}
    for (let i = 0; i < 25; i++) many[`p${i}.html`] = 'x'
    const c = await collectFromDataTransfer(dropOf(tree({ site: many })))
    if (c.kind !== 'files') throw new Error('expected files')
    expect(c.files).toHaveLength(25)
    expect(c.files.map((x) => x.path)).toContain('site/p24.html')
  })

  test('reads every dropped item before the first await', async () => {
    const c = await collectFromDataTransfer(
      dropOf(tree({ one: { 'a.html': 'a' }, two: { 'b.html': 'b' } }), { neuter: true }),
    )
    if (c.kind !== 'files') throw new Error('expected files')
    expect(c.files.map((x) => x.path).sort()).toEqual(['one/a.html', 'two/b.html'])
  })

  test('never opens an ignored folder or file', async () => {
    touched.length = 0
    const c = await collectFromDataTransfer(
      dropOf(
        tree({
          dist: {
            'index.html': 'x',
            '.DS_Store': 'junk',
            node_modules: { pkg: { 'index.js': 'nope' } },
            '.git': { objects: { ab: { cd: 'nope' } } },
          },
        }),
      ),
    )
    if (c.kind !== 'files') throw new Error('expected files')
    expect(c.files.map((x) => x.path)).toEqual(['dist/index.html'])
    expect(touched).toEqual(['/dist', '/dist/index.html'])
  })

  test('a single dropped zip passes through', async () => {
    const zip = new File([new Uint8Array(4)], 'site.zip', { type: 'application/zip' })
    const c = await collectFromDataTransfer(dropOf([{ entry: entryFor('site.zip', '/site.zip', 'pk'), file: zip }]))
    expect(c).toMatchObject({ kind: 'zip', file: zip })
  })

  test('a folder is not a zip, whatever it is called', async () => {
    const folder = new File([], 'site.zip')
    const c = await collectFromDataTransfer(
      dropOf([{ entry: entryFor('site.zip', '/site.zip', { 'index.html': 'x' }), file: folder }]),
    )
    expect(c.kind).toBe('files')
  })

  test('falls back to the plain file when the browser gives no entry', async () => {
    const c = await collectFromDataTransfer(dropOf([{ file: new File(['x'], 'index.html') }]))
    if (c.kind !== 'files') throw new Error('expected files')
    expect(c.files.map((x) => x.path)).toEqual(['index.html'])
  })

  test('a dropped zip among other files is just a file', async () => {
    const zip = new File([new Uint8Array(4)], 'site.zip', { type: 'application/zip' })
    const c = await collectFromDataTransfer(
      dropOf([
        { entry: entryFor('site.zip', '/site.zip', 'pk'), file: zip },
        { entry: entryFor('index.html', '/index.html', 'x'), file: new File(['x'], 'index.html') },
      ]),
    )
    if (c.kind !== 'files') throw new Error('expected files')
    expect(c.files.map((x) => x.path).sort()).toEqual(['index.html', 'site.zip'])
  })
})
