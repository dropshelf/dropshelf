/**
 * This is the dashboard half of the one test that carries a folder through both layers. The table it
 * reads is committed at test/fixtures/folder-deploy-contract.json and the server half,
 * internal/deploy/deploycontract_test.go, reads the same file: this test asserts that a folder drop
 * produces the archive column, and that one asserts the archive column publishes at the published
 * column. Neither writes the file.
 *
 * Before this pair existed the dashboard's tests built archives and the server's tests read them,
 * and nothing joined the two, which is how both layers came to strip the same common root: a folder
 * whose files all sat in one subdirectory published as though that subdirectory were not there.
 */
import { unzipSync } from 'fflate'
import { describe, expect, test } from 'vitest'
// The committed table. Vite resolves and parses it when this test runs, so there is no node:fs read
// and no path relative to a working directory; its shape comes from src/contract.d.ts, which says
// why it is declared rather than resolved.
import contract from '../../../test/fixtures/folder-deploy-contract.json'
import { collectFromFileList } from './collect'
import { createZip } from './zipcore'

/**
 * picked is one entry of a folder selection. webkitRelativePath is what a folder input sets and what
 * the collector reads, and jsdom's File does not have it, so it is defined here the way the rest of
 * this suite does.
 */
function picked(path: string): File {
  const file = new File([path], path.split('/').pop() ?? path)
  Object.defineProperty(file, 'webkitRelativePath', { value: path })
  return file
}

describe('the folder deploy contract', () => {
  test('the table has cases and at least one of them is a folder drop', () => {
    expect(contract.cases.length).toBeGreaterThan(0)
    expect(contract.cases.some((c) => c.drop !== null)).toBe(true)
  })

  for (const c of contract.cases) {
    // A null drop is an archive no folder drop can produce, a zip a person built themselves. The
    // server half runs those; there is nothing for this half to drive.
    const run = c.drop === null ? test.skip : test
    run(c.name, async () => {
      const collection = await collectFromFileList((c.drop ?? []).map(picked))
      if (collection.kind !== 'files') throw new Error('a folder selection is never a zip passthrough')
      // The archive is asserted twice over: on the paths the collector hands the zip worker, and on
      // the entry names the real encoder actually writes. The second is what the server reads, and
      // the two could drift apart in the encoder.
      expect(collection.files.map((f) => f.path)).toEqual(c.archive)
      const blob = await createZip(
        await Promise.all(
          collection.files.map(async (f) => ({ path: f.path, bytes: new Uint8Array(await f.file.arrayBuffer()) })),
        ),
        () => {},
        () => false,
      )
      expect(Object.keys(unzipSync(new Uint8Array(await blob.arrayBuffer())))).toEqual(c.archive)
      // The warning the reader is shown has to describe what will publish, which is the published
      // column the server half asserts.
      expect(collection.hasIndex).toBe(c.hasIndex)
      expect(collection.hasIndex).toBe(c.published.includes('index.html'))
    })
  }
})
