import { strFromU8, unzipSync } from 'fflate'
import { expect, test } from 'vitest'
import { createZip, createZipFrom, shouldStore } from './zipcore'

const enc = new TextEncoder()

test('createZip writes every entry with its path and content, reporting progress', async () => {
  const progress: [number, number][] = []
  const out = await createZip(
    [
      { path: 'index.html', bytes: enc.encode('<h1>hi</h1>') },
      { path: 'assets/app.js', bytes: enc.encode('console.log(1)') },
      { path: 'img/logo.png', bytes: new Uint8Array([137, 80, 78, 71, 0, 0]) },
    ],
    (done, total) => progress.push([done, total]),
    () => false,
  )
  expect(out).toBeInstanceOf(Blob)
  expect(out.type).toBe('application/zip')
  const entries = unzipSync(new Uint8Array(await out.arrayBuffer()))
  expect(Object.keys(entries)).toEqual(['index.html', 'assets/app.js', 'img/logo.png'])
  expect(strFromU8(entries['index.html'])).toBe('<h1>hi</h1>')
  expect(Array.from(entries['img/logo.png'])).toEqual([137, 80, 78, 71, 0, 0])
  expect(progress).toEqual([
    [1, 3],
    [2, 3],
    [3, 3],
  ])
})

test('createZip stops when cancelled', async () => {
  let n = 0
  await expect(
    createZip(
      [
        { path: 'a', bytes: enc.encode('a') },
        { path: 'b', bytes: enc.encode('b') },
      ],
      () => {
        n++
      },
      () => n >= 1,
    ),
  ).rejects.toThrow(/cancelled/)
})

test('shouldStore picks already-compressed types', () => {
  expect(shouldStore('a.png')).toBe(true)
  expect(shouldStore('fonts/x.woff2')).toBe(true)
  expect(shouldStore('a.js')).toBe(false)
  expect(shouldStore('index.html')).toBe(false)
})

// The local file header's compression method sits at offset 8: 0 is stored, 8 is deflate. Asserting
// it proves shouldStore is wired into the archive and not merely exported.
async function methodOfFirstEntry(blob: Blob): Promise<number> {
  const zip = new Uint8Array(await blob.arrayBuffer())
  return zip[8] | (zip[9] << 8)
}

test('createZip stores already-compressed entries and deflates the rest', async () => {
  const bytes = enc.encode('x'.repeat(400))
  expect(await methodOfFirstEntry(await createZip([{ path: 'a.png', bytes }], () => {}, () => false))).toBe(0)
  expect(await methodOfFirstEntry(await createZip([{ path: 'a.js', bytes }], () => {}, () => false))).toBe(8)
})

// ttf and otf are not compressed containers the way woff/woff2 are: they deflate by a third to a half,
// so they are deflated like any other asset. woff and woff2 stay stored.
test('createZip deflates fonts that compress and stores fonts that do not', async () => {
  const bytes = enc.encode('x'.repeat(400))
  expect(await methodOfFirstEntry(await createZip([{ path: 'a.ttf', bytes }], () => {}, () => false))).toBe(8)
  expect(await methodOfFirstEntry(await createZip([{ path: 'a.otf', bytes }], () => {}, () => false))).toBe(8)
  expect(await methodOfFirstEntry(await createZip([{ path: 'a.woff', bytes }], () => {}, () => false))).toBe(0)
  expect(await methodOfFirstEntry(await createZip([{ path: 'a.woff2', bytes }], () => {}, () => false))).toBe(0)
})

test('createZipFrom opens one source at a time, in order', async () => {
  const open: string[] = []
  const source = (path: string) => ({
    path,
    open: async () => {
      open.push(`open ${path}`)
      await Promise.resolve()
      return enc.encode(path)
    },
  })
  const out = await createZipFrom(
    [source('a.txt'), source('b.txt'), source('c.txt')],
    (done) => open.push(`added ${done}`),
    () => false,
  )
  expect(open).toEqual(['open a.txt', 'added 1', 'open b.txt', 'added 2', 'open c.txt', 'added 3'])
  expect(out).toBeInstanceOf(Blob)
  expect(out.type).toBe('application/zip')
  expect(strFromU8(unzipSync(new Uint8Array(await out.arrayBuffer()))['b.txt'])).toBe('b.txt')
})

test('createZipFrom does not open a source once it is cancelled', async () => {
  const opened: string[] = []
  const source = (path: string) => ({
    path,
    open: async () => {
      opened.push(path)
      return enc.encode(path)
    },
  })
  let done = 0
  await expect(
    createZipFrom([source('a'), source('b'), source('c')], () => done++, () => done >= 2),
  ).rejects.toMatchObject({ name: 'AbortError' })
  expect(opened).toEqual(['a', 'b'])
})

test('createZipFrom rejects when a source fails to open', async () => {
  await expect(
    createZipFrom(
      [{ path: 'a', open: () => Promise.reject(new Error('the file moved')) }],
      () => {},
      () => false,
    ),
  ).rejects.toThrow('the file moved')
})
