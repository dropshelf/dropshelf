import { expect, test, type Page } from '@playwright/test'
import { login } from '../lib/auth'
import { deleteSiteIfPresent } from '../lib/sites'
import { siteURL } from '../lib/urls'
import { fixtureDir, runId, zipDir } from '../lib/zip'

const slug = `e2e-${runId}-versions`
const url = siteURL(slug)

/**
 * previewURL is where version n of this site is served, built the way
 * config.ServerConfig.PreviewURL builds it: "v<n>--<slug>" is one DNS label, so a preview address is
 * a site host like any other and siteURL is exactly the function that makes one. Nothing here
 * spells a scheme or a port of its own, so this follows a stack moved off 8080 like the rest of the
 * suite.
 */
const previewURL = (n: number) => siteURL(`v${n}--${slug}`)

/** zipOf is the fixture tree with its index replaced, so each version says which one it is. */
const zipOf = (body: string) => zipDir(fixtureDir, { 'index.html': `<h1>${body}</h1>` })

/**
 * versionRow is the row of the versions table whose Version cell is exactly "v<n>".
 *
 * Filtering on that cell rather than matching the row's accessible name, which is every cell of the
 * row run together. "v1" is a substring of "v10", and the other cells carry an address, a byte count
 * and a relative time, so a name regexp would select the right row here by luck and the wrong one as
 * soon as a site has ten versions.
 */
function versionRow(page: Page, n: number) {
  return page
    .getByRole('table', { name: 'Versions' })
    .getByRole('row')
    .filter({ has: page.getByRole('cell', { name: `v${n}`, exact: true }) })
}

test.describe.serial('versions and their preview addresses', () => {
  // The same teardown the other files use. The test below can fail after the site exists, and then
  // there is a site to remove and no test left to remove it; the stack is meant to stay up between
  // runs, so a leftover is something every later run trips over.
  test.afterAll(async ({ browser }) => {
    await deleteSiteIfPresent(browser, slug)
  })

  /**
   * One test rather than one per assertion, and that is load-bearing rather than a preference.
   * Playwright gives every test a browser context of its own, and the fourth assertion below is a
   * statement about the browser that has just opened a preview: that opening one left nothing behind
   * which changes what the site's own address serves. Split across tests, each assertion would run
   * in a fresh browser and the one thing this file exists to prove would not be proved.
   *
   * That is also the defect this whole address scheme replaced. Preview used to be a cookie on the
   * site host, so one click repointed the site's own address for an hour, for the one person most
   * likely to be checking whether a deploy had worked, with nothing on screen saying so. An
   * assertion that stops at "the preview host serves v1" passes under that design too.
   */
  test('a version previews at its own address while the site keeps serving the live one', async ({ page, context }) => {
    // Two deploys, each of which the suite allows up to a minute, do not fit the file's 90 seconds.
    test.setTimeout(180_000)
    await login(page, 'admin@example.com')

    // v1, from the dashboard's own deploy form.
    await page.getByTestId('file-input').setInputFiles({ name: 'site.zip', mimeType: 'application/zip', buffer: zipOf('version one') })
    await page.getByRole('textbox', { name: 'Site name' }).fill(slug)
    await expect(page.getByText('Available')).toBeVisible()
    await page.getByRole('button', { name: 'Deploy' }).click()
    await expect(page.getByRole('link', { name: 'Open in a new tab' })).toBeVisible({ timeout: 60_000 })

    // v2, from the update form, which keeps the slug and so numbers within the same site.
    await page.goto(`/sites/${slug}/update`)
    await expect(page.getByRole('heading', { name: `Update ${slug}` })).toBeVisible()
    await page.getByTestId('file-input').setInputFiles({ name: 'site.zip', mimeType: 'application/zip', buffer: zipOf('version two') })
    await page.getByRole('button', { name: 'Update' }).click()
    await expect(page.getByRole('link', { name: 'Open in a new tab' })).toBeVisible({ timeout: 60_000 })

    // 1. The site's own address serves the live version, which is now v2. page.request carries this
    // context's cookies, which is what a site host asks for: an anonymous request would be sent to
    // sign in rather than served.
    const live = await page.request.get(`${url}/`)
    expect(live.status()).toBe(200)
    expect(await live.text()).toContain('version two')

    // 2. The history names both by number and says which is which. The numbers are what the rest of
    // this test addresses versions by, so a table that showed deploy ids would fail here first.
    await page.goto(`/sites/${slug}`)
    await expect(versionRow(page, 2)).toContainText('Live')
    await expect(versionRow(page, 1)).toContainText('Previous')

    // 3. v1's Preview control points at v1's own host, and serves v1 there. The href is compared
    // against the whole address rather than matched loosely: the server is the only side that builds
    // it, and a link that pointed at the site host or at another version's host would still contain
    // the slug.
    const preview = versionRow(page, 1).getByRole('link', { name: 'Preview version v1' })
    await expect(preview).toHaveAttribute('href', previewURL(1))
    const [previewTab] = await Promise.all([context.waitForEvent('page'), preview.click()])
    await previewTab.waitForLoadState()
    // A different hostname, asserted as one. The whole point of the scheme is that previewing is
    // somewhere else rather than a mode, so a test that reached a path on the site host would be
    // testing the design that was replaced.
    expect(new URL(previewTab.url()).host).toBe(new URL(previewURL(1)).host)
    await expect(previewTab.locator('body')).toContainText('version one')

    // 4. The whole defect, in the same browser and in the very tab that just showed v1: the site's
    // own address still serves v2. A fresh query string rather than a reload, because site responses
    // are private and no-cache, so a reload is a conditional request whose answer is 200 in Chromium
    // and 304 in Firefox and says nothing about which version was served.
    const back = await previewTab.goto(`${url}/?after-preview`)
    expect(back?.status()).toBe(200)
    await expect(previewTab.locator('body')).toContainText('version two')
    // And it answered as a plain site host, not as a preview that happened to agree: internal/serve
    // sets this header only on the preview branch.
    expect(back?.headers()['x-dropshelf-preview']).toBeUndefined()
    await previewTab.close()

    // 5. Publishing an older version is what does move the site's own address, which is the other
    // half of the same statement: the address follows what is live and nothing else.
    await versionRow(page, 1).getByRole('button', { name: 'Make live version v1' }).click()
    await expect(versionRow(page, 1)).toContainText('Live')
    await expect(versionRow(page, 2)).toContainText('Previous')
    const rolled = await page.request.get(`${url}/`)
    expect(rolled.status()).toBe(200)
    expect(await rolled.text()).toContain('version one')
  })
})
