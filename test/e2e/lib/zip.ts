import { randomBytes } from 'node:crypto'
import { cpSync, mkdtempSync, readdirSync, readFileSync, statSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join, relative } from 'node:path'
import { zipSync } from 'fflate'

/** zipDir zips a directory's contents (not the directory itself) and returns the bytes. */
export function zipDir(dir: string, extra: Record<string, string | Uint8Array> = {}): Buffer {
  const files: Record<string, Uint8Array> = {}
  const walk = (d: string) => {
    for (const name of readdirSync(d)) {
      const p = join(d, name)
      if (statSync(p).isDirectory()) walk(p)
      else files[relative(dir, p).split('\\').join('/')] = new Uint8Array(readFileSync(p))
    }
  }
  walk(dir)
  for (const [k, v] of Object.entries(extra)) files[k] = typeof v === 'string' ? new TextEncoder().encode(v) : v
  return Buffer.from(zipSync(files, { level: 6 }))
}

// Tests that publish a private copy use this checkout's files, even when
// the running stack predates the gallery and has no starter downloads.
export function demoFixture(id: 'all-hands' | 'quiz'): Buffer {
  const root = join(__dirname, '../../../demos')
  const sites: { slug: string, shared: string[] }[] = JSON.parse(readFileSync(join(root, 'catalogue.json'), 'utf8'))
  const site = sites.find((d) => d.slug === 'demo-' + id)!
  const extra: Record<string, string | Uint8Array> = { 'links.js': 'const demo = { sites: {} }' }
  for (const name of ['fonts.css', 'fonts.txt', 'geist.woff2', 'instrument.woff2', ...site.shared]) {
    extra[name] = readFileSync(join(root, 'shared', name))
  }
  return zipDir(join(root, 'sites', id), extra)
}

/**
 * runId names one run of one project, and every slug this suite creates starts with e2e-<runId>-.
 * The stack is meant to stay up between runs, because make compose-down takes its volumes with it,
 * so a leftover from an interrupted run must never be something a later run trips over. Six hex
 * characters from the system random source, rather than a slice of Math.random's text, which is
 * shorter than the slice asked for whenever the fraction it printed was short.
 */
export const runId = randomBytes(3).toString('hex')

/**
 * fixtureDir is test/fixtures/site, the same tree the Go smoke test deploys. __dirname rather than
 * import.meta.url: package.json declares commonjs, so Playwright transpiles these files to
 * CommonJS, where import.meta is a syntax error at load time.
 */
export const fixtureDir = join(__dirname, '../../fixtures/site')

/**
 * folderOf copies a directory into a new folder of its own under the system's temporary directory,
 * with extra files written over it, and returns the folder's path. It is the folder picker's
 * counterpart of zipDir: a webkitdirectory input takes a directory, and the browser names every file
 * under it by the folder's own name, site/index.html here, exactly as a person's drop would.
 */
export function folderOf(dir: string, extra: Record<string, string> = {}): string {
  const root = join(mkdtempSync(join(tmpdir(), 'dropshelf-e2e-')), 'site')
  cpSync(dir, root, { recursive: true })
  for (const [k, v] of Object.entries(extra)) writeFileSync(join(root, k), v)
  return root
}
