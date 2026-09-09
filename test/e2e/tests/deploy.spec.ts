import { expect, test, type Locator, type Page } from '@playwright/test'
import { login } from '../lib/auth'
import { deleteSiteIfPresent } from '../lib/sites'
import { siteURL } from '../lib/urls'
import { fixtureDir, runId, zipDir } from '../lib/zip'

const slug = `e2e-${runId}-site`
const url = siteURL(slug)

/**
 * pickRetention chooses one of the retention selector's chips, wherever the selector is: the deploy
 * form or the dialog on a row.
 *
 * The radio carries the accessible name and is the thing to assert on, but it is sr-only, so the
 * label drawn around it is what takes the pointer. Clicking the label is what a person does, and
 * Playwright refuses to click the input itself because the label intercepts the event. The parent of
 * the input is that label ("..", which Playwright reads as XPath).
 */
async function pickRetention(scope: Page | Locator, name: string) {
  const radio = scope.getByRole('radio', { name })
  await radio.locator('..').click()
  await expect(radio).toBeChecked()
}

test.describe.serial('deploy lifecycle', () => {
  // The site is deleted by the last test as part of what that test asserts, but only if the file
  // gets that far: a failure anywhere after the deploy skips the rest of a serial file, and the
  // third test pins the site, so what would be left behind is a site that never expires. This runs
  // whatever the tests did, and finding nothing to delete is one of the outcomes it expects.
  test.afterAll(async ({ browser }) => {
    await deleteSiteIfPresent(browser, slug)
  })

  test('drop a zip, wait for live, open the site', async ({ page, context }) => {
    await login(page, 'admin@example.com')
    await page.getByTestId('file-input').setInputFiles({ name: 'site.zip', mimeType: 'application/zip', buffer: zipDir(fixtureDir) })
    await page.getByRole('textbox', { name: 'Site name' }).fill(slug)
    await expect(page.getByText('Available')).toBeVisible()
    await pickRetention(page, '1 day')
    await page.getByRole('button', { name: 'Deploy' }).click()
    const open = page.getByRole('link', { name: 'Open in a new tab' })
    await expect(open).toBeVisible({ timeout: 60_000 })
    await expect(open).toHaveAttribute('href', url)

    const [site] = await Promise.all([context.waitForEvent('page'), open.click()])
    await site.waitForLoadState()
    await expect(site.locator('body')).toContainText('dropshelf fixture')
    expect(await site.evaluate(() => document.body.dataset.loaded)).toBe('true')
    await site.close()

    await page.getByRole('button', { name: 'Deploy another' }).click()
    const row = page.getByRole('row', { name: new RegExp(slug) })
    await expect(row).toBeVisible()
    // A day of retention, a few seconds old: the row's own rule says hours between one and two days,
    // and rounds, so this is 24 hours until half an hour has passed. Either wording is accepted
    // rather than pinning the clock.
    await expect(row).toContainText(/Expires in (24 hours|1 day)/)
  })

  test('redeploy from the update page keeps the slug', async ({ page }) => {
    await login(page, 'admin@example.com')
    await page.getByRole('row', { name: new RegExp(slug) }).getByRole('link', { name: 'Update' }).click()
    await expect(page.getByRole('heading', { name: `Update ${slug}` })).toBeVisible()
    await page
      .getByTestId('file-input')
      .setInputFiles({ name: 'site.zip', mimeType: 'application/zip', buffer: zipDir(fixtureDir, { 'index.html': '<h1>second version</h1>' }) })
    await page.getByRole('button', { name: 'Update' }).click()
    await expect(page.getByRole('link', { name: 'Open in a new tab' })).toBeVisible({ timeout: 60_000 })
    // page.request carries this context's cookies, which is what the site host asks for: an
    // anonymous request to a site would be redirected to sign in rather than served.
    const res = await page.request.get(`${url}/`)
    expect(res.status()).toBe(200)
    expect(await res.text()).toContain('second version')
  })

  test('extend retention to pinned', async ({ page }) => {
    await login(page, 'admin@example.com')
    await page.getByRole('row', { name: new RegExp(slug) }).getByRole('button', { name: 'Retention' }).click()
    const dialog = page.getByRole('dialog', { name: `Retention for ${slug}` })
    await pickRetention(dialog, 'Pinned')
    await dialog.getByRole('button', { name: 'Save' }).click()
    await expect(dialog).toBeHidden()
    await expect(page.getByRole('row', { name: new RegExp(slug) })).toContainText('Pinned')
  })

  test('delete, then the site answers with the branded 404', async ({ page }) => {
    await login(page, 'admin@example.com')
    await page.getByRole('row', { name: new RegExp(slug) }).getByRole('button', { name: 'Delete' }).click()
    const dialog = page.getByRole('dialog', { name: `Delete ${slug}` })
    await expect(dialog).toContainText('stop working within a minute')
    await dialog.getByRole('button', { name: `Delete ${slug}` }).click()
    await expect(dialog).toBeHidden()
    await expect(page.getByRole('row', { name: new RegExp(slug) })).toHaveCount(0)
    // One request, not a poll. The five-second slug cache bounds only how stale other replicas are:
    // the replica that handled the delete invalidated its own entry inside the request, before the
    // 204 the dialog closed on, and this stack runs one replica (internal/server/app.go and
    // internal/api/sites.go's deleteSite).
    const res = await page.request.get(`${url}/`)
    expect(res.status()).toBe(404)
    // The named page rather than the generic one: the site host resolves a slug with
    // SiteRepo.GetBySlugIncludingDeleted, so a soft-deleted row still answers and says what happened
    // to the site. The visitor is authenticated before the slug is looked at, so this is only ever
    // shown to a member, and spec 12 already lets any member read any site. The wording is the
    // server's own (internal/serve/templates/notfound.html); once the reaper purges the row the
    // generic page returns, which is why this is asserted here and not a minute later.
    expect(await res.text()).toContain('This site was deleted')
  })
})
