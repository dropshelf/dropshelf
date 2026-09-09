import { expect, type Browser, type Page } from '@playwright/test'
import { login } from './auth'

/**
 * findSite filters the list down to one slug and waits until the answer to that filter is on screen,
 * which is either the row or the server saying there is none. Both are only rendered once the read
 * has succeeded, so this is also how a caller waits for the list to have loaded: the heading and the
 * search box are there while it is still loading and when it has failed, and a row count read then
 * would be zero for a site that exists.
 *
 * Filtering rather than scrolling the list, because the admin sees everyone's sites and the list
 * pages: a row this suite created can be behind a Load more that nothing clicked.
 */
async function findSite(page: Page, slug: string) {
  await page.getByRole('searchbox', { name: 'Search sites' }).fill(slug)
  const row = page.getByRole('row', { name: new RegExp(slug) })
  const none = page.getByText('No sites match that name.')
  await expect(row.or(none)).toBeVisible()
  return { row, none }
}

/**
 * deleteSiteIfPresent removes a site this suite created and tolerates one that is already gone, so
 * it can be a teardown that runs whatever the tests did: the site may have been deleted by the test
 * that was meant to, or never created at all because a failure came first. A suite that leaves a
 * site behind when it fails, possibly pinned, is one that gets less trustworthy the more it is
 * needed, since the stack is meant to stay up between runs.
 *
 * It works in a page of its own rather than a test's page, because a teardown runs after the last
 * test's context has gone.
 */
export async function deleteSiteIfPresent(browser: Browser, slug: string) {
  const page = await browser.newPage()
  try {
    await login(page, 'admin@example.com')
    const { row, none } = await findSite(page, slug)
    if (await none.isVisible()) return
    await row.getByRole('button', { name: 'Delete' }).click()
    const dialog = page.getByRole('dialog', { name: `Delete ${slug}` })
    await dialog.getByRole('button', { name: `Delete ${slug}` }).click()
    // The row going is the delete having landed. Closing the page on the click alone would race the
    // request the dialog sent, and a cancelled delete leaves the site behind for every later run.
    await expect(row).toHaveCount(0)
  } finally {
    await page.close()
  }
}
