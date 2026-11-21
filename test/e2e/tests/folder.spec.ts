import { mkdtempSync, mkdirSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { expect, test } from '@playwright/test'
import { login } from '../lib/auth'
import { online } from '../lib/deploy'
import { deleteDropIfPresent } from '../lib/drops'
import { runId } from '../lib/zip'
import { dropURL } from '../lib/urls'

const slug = `e2e-${runId}-folder`
const url = dropURL(slug)

/**
 * nestedFolder writes project/docs/{index.html,help.html,guide/intro.html} and returns the path of
 * project, so every file in the folder sits in one subdirectory and one of them a level further
 * down. That is the shape the double strip got wrong: the dashboard used to take project off, the
 * server then took docs off the archive it received, and the pages published at / and /help.html
 * with nothing at /docs/ at all, while the form said nothing would be at the root.
 */
function nestedFolder(): string {
  const root = join(mkdtempSync(join(tmpdir(), 'dropshelf-folder-')), 'project')
  mkdirSync(join(root, 'docs', 'guide'), { recursive: true })
  writeFileSync(join(root, 'docs', 'index.html'), '<h1>docs index</h1>')
  writeFileSync(join(root, 'docs', 'help.html'), '<h1>docs help</h1>')
  writeFileSync(join(root, 'docs', 'guide', 'intro.html'), '<h1>guide intro</h1>')
  return root
}

/**
 * The one case that needs a real browser and a real server to say anything: a folder chosen through
 * the folder picker, checked and zipped by the dashboard's own worker, uploaded, inspected by
 * internal/deploy and then read back at the address it published at. web/src/lib/deployContract.test.ts
 * and internal/deploy/deploycontract_test.go pin the same contract from either end without a stack;
 * this is the end-to-end statement of it.
 *
 * Since the drop zone (design 2026-10-17) a folder with no index.html at its top is not put online as
 * it is: the dialog names where the index is, from the same rule the server strips by, and offers to
 * use that folder. So what this proves is that the dialog's sentence is true of the server: the
 * folder it names publishes at the root, its own subdirectories are kept, and the folder's name is
 * not a path. A second strip anywhere would lose guide/ or keep docs/.
 */
test.describe.serial('a nested folder publishes at its own paths', () => {
  test.afterAll(async ({ browser }) => {
    await deleteDropIfPresent(browser, slug)
  })

  test('a folder whose files all sit in one subdirectory is offered that subdirectory, which publishes at the root', async ({ page }) => {
    await login(page, 'admin@example.com')
    // A directory path, which is what the webkitdirectory input takes: the browser fills in
    // webkitRelativePath for every file under it, project/docs/... here, exactly as a drop would.
    await page.getByTestId('folder-input').setInputFiles(nestedFolder())
    const dialog = page.getByRole('dialog', { name: 'Publish a folder' })
    // Nothing would sit at the published root, and the dialog says so, names the folder that holds
    // the index, and will not put the folder online as it is.
    await expect(dialog.getByRole('alert')).toHaveText('No index.html at the top of project. It is in project/docs.')
    const put = dialog.getByRole('button', { name: 'Publish', exact: true })
    await expect(put).toBeDisabled()
    await dialog.getByRole('button', { name: 'Use docs' }).click()
    await expect(dialog.getByRole('alert')).toHaveCount(0)
    await dialog.getByRole('textbox', { name: 'Address' }).fill(slug)
    await expect(dialog.getByText('Available', { exact: true })).toBeVisible()
    await put.click()
    await expect(online(page, slug)).toHaveCount(1, { timeout: 60_000 })

    // page.request carries this context's cookies, which the drop host asks for.
    const index = await page.request.get(`${url}/`)
    expect(index.status()).toBe(200)
    expect(await index.text()).toContain('docs index')
    const help = await page.request.get(`${url}/help.html`)
    expect(help.status()).toBe(200)
    expect(await help.text()).toContain('docs help')
    // The subdirectory inside the folder was not stripped a second time.
    const intro = await page.request.get(`${url}/guide/intro.html`)
    expect(intro.status()).toBe(200)
    expect(await intro.text()).toContain('guide intro')
    // And the folder that was used is the root, not a path under it.
    expect((await page.request.get(`${url}/docs/help.html`)).status()).toBe(404)
    expect((await page.request.get(`${url}/project/docs/help.html`)).status()).toBe(404)
  })
})
