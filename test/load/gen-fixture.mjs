// Generates fixture-50mb.zip: 2,000 files totalling about 50 MB of incompressible bytes, so the
// deploy scenario measures upload and object writes rather than deflate. make load runs this when
// the file is missing, and .gitignore keeps it out of the repository.
//
// fflate comes from the browser suite's dependencies, the only npm project in this tree that has
// it, so this needs make e2e-deps to have run first. It is required rather than imported, and
// required through an explicit anchor at test/e2e, because Node's ESM resolver ignores NODE_PATH
// and resolves a bare specifier from this file's own directory, where there are no node_modules at
// all. createRequire against that anchor uses the real resolver from the directory that does have
// them, so this works from any working directory and needs no environment variable.
import { randomBytes } from 'node:crypto'
import { writeFileSync } from 'node:fs'
import { createRequire } from 'node:module'

const fromE2E = createRequire(new URL('../e2e/package.json', import.meta.url))
let zipSync
try {
  ;({ zipSync } = fromE2E('fflate'))
} catch (err) {
  console.error('gen-fixture needs fflate from test/e2e/node_modules: run make e2e-deps first.')
  throw err
}

const files = { 'index.html': new TextEncoder().encode('<!doctype html><h1>load fixture</h1>') }
const perFile = Math.floor((50 * 1024 * 1024) / 1999)
for (let i = 0; i < 1999; i++) files[`assets/blob-${String(i).padStart(4, '0')}.bin`] = new Uint8Array(randomBytes(perFile))
const out = new URL('./fixture-50mb.zip', import.meta.url)
writeFileSync(out, zipSync(files, { level: 0 }))
console.log(`wrote fixture-50mb.zip: ${Object.keys(files).length} files, ${perFile} bytes each`)
