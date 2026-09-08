import { describe, expect, test } from 'vitest'
import {
  collectFromDataTransfer,
  collectFromFileList,
  isIgnored,
  normalize,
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

describe('normalize', () => {
  test('strips one common root folder', () => {
    const out = normalize([f('dist/index.html'), f('dist/assets/app.js'), f('dist/.DS_Store')])
    expect(out.map((c) => c.path)).toEqual(['index.html', 'assets/app.js'])
  })
  test('keeps paths when index.html is already at the root', () => {
    const out = normalize([f('index.html'), f('docs/index.html')])
    expect(out.map((c) => c.path)).toEqual(['index.html', 'docs/index.html'])
  })
  test('keeps paths when there is more than one top-level entry', () => {
    const out = normalize([f('a/x.html'), f('b/y.html')])
    expect(out.map((c) => c.path)).toEqual(['a/x.html', 'b/y.html'])
  })
  test('a single root file is not a folder', () => {
    expect(normalize([f('index.html')]).map((c) => c.path)).toEqual(['index.html'])
  })
  test('backslashes and leading slashes are normalised', () => {
    expect(normalize([f('\\site\\index.html'), f('/site/a.css')]).map((c) => c.path)).toEqual(['index.html', 'a.css'])
  })
  // A folder alongside a loose file at the top level is two top-level entries, so nothing is stripped.
  test('keeps the root when a file sits beside the folder', () => {
    const out = normalize([f('dist/index.html'), f('README.md')])
    expect(out.map((c) => c.path)).toEqual(['dist/index.html', 'README.md'])
  })
  test('strips the root of a deep tree with one entry per level', () => {
    const out = normalize([f('dist/a/b/c/page.html')])
    expect(out.map((c) => c.path)).toEqual(['a/b/c/page.html'])
  })
  test('a collection of nothing but noise normalises to nothing', () => {
    expect(normalize([f('dist/.DS_Store'), f('dist/.git/HEAD')])).toEqual([])
  })
})

describe('summarize', () => {
  test('counts bytes and detects a root index.html', () => {
    const s = summarize([f('index.html', 10), f('a.css', 5)])
    expect(s).toMatchObject({ kind: 'files', totalBytes: 15, hasIndex: true })
    expect(summarize([f('about.html')])).toMatchObject({ hasIndex: false })
  })
})

describe('collectFromFileList', () => {
  test('uses webkitRelativePath from a folder picker and strips the root', async () => {
    const a = new File(['x'], 'index.html')
    Object.defineProperty(a, 'webkitRelativePath', { value: 'site/index.html' })
    const b = new File(['y'], 'app.js')
    Object.defineProperty(b, 'webkitRelativePath', { value: 'site/assets/app.js' })
    const c = await collectFromFileList([a, b])
    expect(c.kind).toBe('files')
    if (c.kind === 'files') expect(c.files.map((x) => x.path)).toEqual(['index.html', 'assets/app.js'])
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
  test('a folder whose only file is a zip is deployed through normalisation, not passed through', async () => {
    const z = new File([new Uint8Array(4)], 'archive.zip', { type: 'application/zip' })
    Object.defineProperty(z, 'webkitRelativePath', { value: 'site/archive.zip' })
    const c = await collectFromFileList([z])
    expect(c.kind).toBe('files')
    if (c.kind === 'files') expect(c.files.map((x) => x.path)).toEqual(['archive.zip'])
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
  test('walks a dropped folder and strips its root', async () => {
    const c = await collectFromDataTransfer(
      dropOf(tree({ dist: { 'index.html': '<h1>hi</h1>', assets: { 'app.js': 'x' }, '.DS_Store': 'junk' } })),
    )
    expect(c.kind).toBe('files')
    if (c.kind !== 'files') return
    expect(c.files.map((x) => x.path).sort()).toEqual(['assets/app.js', 'index.html'])
    expect(c.hasIndex).toBe(true)
    expect(await c.files.find((x) => x.path === 'index.html')?.file.text()).toBe('<h1>hi</h1>')
  })

  test('keeps reading a directory until the reader returns an empty batch', async () => {
    const many: Tree = {}
    for (let i = 0; i < 25; i++) many[`p${i}.html`] = 'x'
    const c = await collectFromDataTransfer(dropOf(tree({ site: many })))
    if (c.kind !== 'files') throw new Error('expected files')
    expect(c.files).toHaveLength(25)
    expect(c.files.map((x) => x.path)).toContain('p24.html')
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
    expect(c.files.map((x) => x.path)).toEqual(['index.html'])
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
