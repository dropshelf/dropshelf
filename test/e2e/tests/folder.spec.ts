import { mkdtempSync, mkdirSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { expect, test } from '@playwright/test'
import { login } from '../lib/auth'
import { deleteSiteIfPresent } from '../lib/sites'
import { runId } from '../lib/zip'
import { siteURL } from '../lib/urls'

const slug = `e2e-${runId}-folder`
const url = siteURL(slug)

/**
 * nestedFolder writes project/docs/{index.html,help.html} and returns the path of project, so every
 * file in the folder sits in one subdirectory. That is the shape the double strip got wrong: the
 * dashboard used to take project off, the server then took docs off the archive it received, and the
 * two pages published at / and /help.html with nothing at /docs/ at all.
 */
function nestedFolder(): string {
  const root = join(mkdtempSync(join(tmpdir(), 'dropshelf-folder-')), 'project')
  mkdirSync(join(root, 'docs'), { recursive: true })
  writeFileSync(join(root, 'docs', 'index.html'), '<h1>docs index</h1>')
  writeFileSync(join(root, 'docs', 'help.html'), '<h1>docs help</h1>')
  return root
}

/**
 * The one case that needs a real browser and a real server to say anything: a folder chosen through
 * the folder picker, zipped by the dashboard's own worker, uploaded, inspected by internal/deploy and
 * then read back at the address it published at. web/src/lib/deployContract.test.ts and
 * internal/deploy/deploycontract_test.go pin the same contract from either end without a stack; this
 * is the end-to-end statement of it.
 */
test.describe.serial('a nested folder publishes at its own paths', () => {
  test.afterAll(async ({ browser }) => {
    await deleteSiteIfPresent(browser, slug)
  })

  test('deploy a folder whose files all sit in one subdirectory', async ({ page }) => {
    await login(page, 'admin@example.com')
    // A directory path, which is what the webkitdirectory input takes: the browser fills in
    // webkitRelativePath for every file under it, project/docs/... here, exactly as a drop would.
    await page.getByTestId('folder-input').setInputFiles(nestedFolder())
    await page.getByRole('textbox', { name: 'Site name' }).fill(slug)
    await expect(page.getByText('Available')).toBeVisible()
    // Nothing will sit at the published root, and the form has to say so. Before the fix it said the
    // same thing while publishing an index at the root, which is the contradiction that gave the
    // defect away.
    await expect(page.getByText('There is no index.html at the top level')).toBeVisible()
    await page.getByRole('button', { name: 'Deploy' }).click()
    await expect(page.getByRole('link', { name: 'Open in a new tab' })).toBeVisible({ timeout: 60_000 })

    // page.request carries this context's cookies, which the site host asks for.
    const help = await page.request.get(`${url}/docs/help.html`)
    expect(help.status()).toBe(200)
    expect(await help.text()).toContain('docs help')
    const index = await page.request.get(`${url}/docs/`)
    expect(index.status()).toBe(200)
    expect(await index.text()).toContain('docs index')
    // The other half of the same statement: the subdirectory was not stripped a second time, so the
    // site root is the 404 the form warned about.
    expect((await page.request.get(`${url}/`)).status()).toBe(404)
    expect((await page.request.get(`${url}/help.html`)).status()).toBe(404)
  })
})
