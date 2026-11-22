import { expect, test } from '@playwright/test'
import { login } from '../lib/auth'
import { viewer } from '../lib/deploy'
import { createDrop, deleteDropIfPresent } from '../lib/drops'
import { dropURL } from '../lib/urls'
import { fixtureDir, runId, zipDir } from '../lib/zip'

const slug = `e2e-${runId}-assets`
const url = dropURL(slug)

// A page that takes a file and shows it: the platform's uploaded assets with no backend.
const page = `<!doctype html><meta charset="utf-8"><title>Assets</title>
<input type="file" id="pick" aria-label="Pick a file">
<div id="shown"></div>
<script type="module">
import dropshelf from '/_dropshelf/dropshelf.js'
window.od = dropshelf
document.getElementById('pick').addEventListener('change', async (e) => {
  const f = await dropshelf.assets.upload(e.target.files[0])
  const img = document.createElement('img')
  img.src = f.url
  img.alt = f.name
  img.dataset.id = f.id
  document.getElementById('shown').append(img)
})
</script>`

// A 1x1 transparent PNG.
const png = Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg==', 'base64')

/**
 * Design 2026-10-04 Part C end to end: the owner uploads through the drop's own page and the image
 * renders; another member sees it and cannot delete it; the owner deletes it from the dashboard's
 * Assets panel and its address is gone; an SVG is served as a download, never inline.
 */
test.describe.serial('uploaded assets', () => {
  test.afterAll(async ({ browser }) => { await deleteDropIfPresent(browser, slug) })

  test('upload, render, a refused delete, a dashboard delete, and an SVG that downloads', async ({ page: owner, browser }) => {
    test.setTimeout(180_000)
    await login(owner, 'admin@example.com')
    await createDrop(owner.request, slug, zipDir(fixtureDir, { 'index.html': page }), 'retention=1d')

    await owner.goto(url + '/')
    await owner.getByLabel('Pick a file').setInputFiles({ name: 'dot.png', mimeType: 'image/png', buffer: png })
    const img = owner.getByRole('img', { name: 'dot.png' })
    await expect(img).toBeVisible()
    await expect.poll(() => img.evaluate((el: HTMLImageElement) => el.complete && el.naturalWidth)).toBeGreaterThan(0)
    const id = await img.getAttribute('data-id')
    expect(id).toBeTruthy()

    // Another member sees the file and may not delete it: the uploader, an editor, the owner or an
    // admin can.
    const memberCtx = await browser.newContext()
    const member = await memberCtx.newPage()
    try {
      await login(member, 'user@example.com')
      await member.goto(url + '/')
      const list = await member.evaluate(() => (window as unknown as { od: { assets: { list(): Promise<{ items: { id: string }[] }> } } }).od.assets.list())
      expect(list.items.map((f) => f.id)).toContain(id)
      const status = await member.evaluate((fid) =>
        (window as unknown as { od: { assets: { delete(id: string): Promise<unknown> } } }).od.assets.delete(fid).then(() => 204, (e: { status: number }) => e.status), id!)
      expect(status).toBe(403)
    } finally {
      await memberCtx.close()
    }

    // The owner deletes it from the dashboard: Uploaded assets is a collapsed row in the viewer's
    // Settings, under Data, and the asset's address answers 404 from then on.
    await owner.goto(`/drops/${slug}#settings`)
    const v = viewer(owner, slug)
    await v.getByRole('button', { name: /Uploaded assets/ }).click()
    const row = v.getByRole('listitem', { name: 'dot.png' })
    await expect(row).toBeVisible()
    // Its corner opens it on the drop's own address in a new tab.
    const open = row.getByRole('link', { name: 'Open dot.png in a new tab' })
    await expect(open).toHaveAttribute('href', `${url}/_dropshelf/assets/${id}`)
    await expect(open).toHaveAttribute('target', '_blank')
    await row.getByRole('button', { name: 'Delete dot.png' }).click()
    await owner.getByRole('dialog', { name: 'Delete dot.png' }).getByRole('button', { name: 'Delete', exact: true }).click()
    await expect(row).toHaveCount(0)
    // With the last one gone the row says so and no longer opens.
    await expect(v.getByText('No assets', { exact: true })).toBeVisible()
    await expect(v.getByRole('button', { name: /Uploaded assets/ })).toHaveCount(0)
    await owner.goto(url + '/')
    const after = await owner.evaluate((fid) => fetch(`/_dropshelf/assets/${fid}`).then((r) => r.status), id!)
    expect(after).toBe(404)

    // An SVG is stored as uploaded and always served as an attachment, sandboxed.
    const svg = await owner.evaluate(async () => {
      const od = (window as unknown as { od: { assets: { upload(b: Blob, o: { name: string }): Promise<{ url: string }> } } }).od
      const f = await od.assets.upload(new Blob(['<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>'], { type: 'image/svg+xml' }), { name: 'x.svg' })
      const r = await fetch(f.url)
      return { disposition: r.headers.get('Content-Disposition'), csp: r.headers.get('Content-Security-Policy') }
    })
    expect(svg.disposition).toBe(`attachment; filename="x.svg"; filename*=UTF-8''x.svg`)
    expect(svg.csp).toContain('sandbox')

    // A file one byte over the drop's largest file is refused with the problem detail in every
    // browser, not a network error, because the module checks the limits before it sends anything.
    const refused = await owner.evaluate(async () => {
      const { assets } = (await (await fetch('/_dropshelf/limits')).json()) as { assets: { maxFileBytes: number } }
      const od = (window as unknown as { od: { assets: { upload(b: Blob): Promise<unknown> } } }).od
      return od.assets.upload(new Blob([new Uint8Array(assets.maxFileBytes + 1)])).then(() => null, (e: { status: number; title: string }) => ({ status: e.status, title: e.title }))
    })
    expect(refused).toEqual({ status: 413, title: 'File too large' })
  })
})
