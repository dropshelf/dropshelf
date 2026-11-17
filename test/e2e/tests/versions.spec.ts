import { expect, test } from '@playwright/test'
import { login } from '../lib/auth'
import { versionRow, viewer } from '../lib/deploy'
import { createDrop, deleteDropIfPresent, deployVersion, waitDraft, write } from '../lib/drops'
import { baseURL, dropURL } from '../lib/urls'
import { fixtureDir, runId, zipDir } from '../lib/zip'

const slug = `e2e-${runId}-versions`
const url = dropURL(slug)

/**
 * previewURL is where version n of this drop is served, built the way
 * config.ServerConfig.PreviewURL builds it: "v<n>--<slug>" is one DNS label, so a preview address is
 * a drop host like any other and dropURL is exactly the function that makes one. Nothing here
 * spells a scheme or a port of its own, so this follows a stack moved off 8080 like the rest of the
 * suite.
 */
const previewURL = (n: number) => dropURL(`v${n}--${slug}`)

/** zipOf is the fixture tree with its index replaced, so each version says which one it is. */
const zipOf = (body: string) => zipDir(fixtureDir, { 'index.html': `<h1>${body}</h1>` })

test.describe.serial('versions and their preview addresses', () => {
  // The same teardown the other files use. The test below can fail after the drop exists, and then
  // there is a drop to remove and no test left to remove it; the stack is meant to stay up between
  // runs, so a leftover is something every later run trips over.
  test.afterAll(async ({ browser }) => {
    await deleteDropIfPresent(browser, slug)
  })

  /**
   * One test rather than one per assertion, and that is load-bearing rather than a preference.
   * Playwright gives every test a browser context of its own, and the fourth assertion below is a
   * statement about the browser that has just opened a preview: that opening one left nothing behind
   * which changes what the drop's own address serves. Split across tests, each assertion would run
   * in a fresh browser and the one thing this file exists to prove would not be proved.
   *
   * That is also the defect this whole address scheme replaced. Preview used to be a cookie on the
   * drop host, so one click repointed the drop's own address for an hour, for the one person most
   * likely to be checking whether a deploy had worked, with nothing on screen saying so. An
   * assertion that stops at "the preview host serves v1" passes under that design too.
   */
  test('a version previews at its own address while the drop keeps serving the live one', async ({ page, context }) => {
    // Two deploys, each of which the suite allows up to a minute, do not fit the file's 90 seconds.
    test.setTimeout(180_000)
    await login(page, 'admin@example.com')

    // v1 and v2 through the API, which numbers them within the same drop. How a version is uploaded
    // is deploy.spec.ts's subject; this file's is where each one is served.
    await createDrop(page.request, slug, zipOf('version one'))
    await deployVersion(page.request, slug, zipOf('version two'))

    // 1. The drop's own address serves the live version, which is now v2. page.request carries this
    // context's cookies, which is what a drop host asks for: an anonymous request would be sent to
    // sign in rather than served.
    const live = await page.request.get(`${url}/`)
    expect(live.status()).toBe(200)
    expect(await live.text()).toContain('version two')

    // 2. The history names both by number and says which is published (a previous one carries no word). The numbers are what the rest of
    // this test addresses versions by, so a list that showed deploy ids would fail here first.
    await page.goto(`/drops/${slug}#versions`)
    const v = viewer(page, slug)
    await expect(versionRow(v, 2)).toContainText('Published')
    await expect(versionRow(v, 1)).not.toContainText('Published')

    // 3. v1's Preview control points at v1's own host, and the viewer shows v1 from there. The href is
    // compared against the whole address rather than matched loosely: the server is the only side
    // that builds it, and a link that pointed at the drop host or at another version's host would
    // still contain the slug.
    const preview = versionRow(v, 1).getByRole('link', { name: 'Preview version v1' })
    await expect(preview).toHaveAttribute('href', previewURL(1))
    await preview.click()
    await expect(v.getByText('Previewing v1, which is not published.')).toBeVisible()
    const frame = v.locator(`iframe[title="${slug} website"]`)
    await expect(frame).toHaveAttribute('src', previewURL(1))
    await expect(v.frameLocator(`iframe[title="${slug} website"]`).locator('body')).toContainText('version one')

    // The same address in a tab of its own, in the same browser. A different hostname, asserted as
    // one. The whole point of the scheme is that previewing is somewhere else rather than a mode, so
    // a test that reached a path on the drop host would be testing the design that was replaced.
    const previewTab = await context.newPage()
    const opened = await previewTab.goto((await preview.getAttribute('href'))!)
    expect(opened?.status()).toBe(200)
    expect(new URL(previewTab.url()).host).toBe(new URL(previewURL(1)).host)
    await expect(previewTab.locator('body')).toContainText('version one')

    // 4. The whole defect, in the same browser and in the very tab that just showed v1: the drop's
    // own address still serves v2. A fresh query string rather than a reload, because drop responses
    // are private and no-cache, so a reload is a conditional request whose answer is 200 in Chromium
    // and 304 in Firefox and says nothing about which version was served.
    const back = await previewTab.goto(`${url}/?after-preview`)
    expect(back?.status()).toBe(200)
    await expect(previewTab.locator('body')).toContainText('version two')
    // And it answered as a plain drop host, not as a preview that happened to agree: internal/serve
    // sets this header only on the preview branch.
    expect(back?.headers()['x-dropshelf-preview']).toBeUndefined()
    await previewTab.close()
    // The viewer's own way back shows the live version at the drop's address again.
    await v.getByRole('button', { name: 'Back to published' }).click()
    await expect(frame).toHaveAttribute('src', url)
    await expect(v.frameLocator(`iframe[title="${slug} website"]`).locator('body')).toContainText('version two')

    // 5. Publishing an older version is what does move the drop's own address, which is the other
    // half of the same statement: the address follows what is live and nothing else.
    await versionRow(v, 1).getByRole('button', { name: 'Publish version v1' }).click()
    await expect(versionRow(v, 1)).toContainText('Published')
    await expect(versionRow(v, 2)).not.toContainText('Published')
    const rolled = await page.request.get(`${url}/`)
    expect(rolled.status()).toBe(200)
    expect(await rolled.text()).toContain('version one')
  })
})

const movedSlug = `e2e-${runId}-moved`

test.describe.serial('a draft whose base moved on', () => {
  test.afterAll(async ({ browser }) => {
    await deleteDropIfPresent(browser, movedSlug)
  })

  // Design 2026-11-11 section 6.9: a draft started on v1 is refused when v3 was published since,
  // and the dialog says who and what, with Publish anyway.
  test('Publish names what was published since, and Publish anyway makes the draft live', async ({ page }) => {
    test.setTimeout(180_000)
    await login(page, 'admin@example.com')
    await createDrop(page.request, movedSlug, zipOf('one'))
    const drop = await (await page.request.get(`${baseURL}/api/v1/drops/${movedSlug}`)).json()
    const v1 = drop.currentDeploy.id as string
    const mine = await write(page.request, 'POST', `/api/v1/drops/${movedSlug}/deploys?publish=false&base=${v1}`, zipOf('mine'), 'application/zip')
    expect(mine.status(), await mine.text()).toBe(202)
    await waitDraft(page.request, (await mine.json()).deploy.id)
    await deployVersion(page.request, movedSlug, zipOf('theirs'))

    await page.goto(`/drops/${movedSlug}#versions`)
    const v = viewer(page, movedSlug)
    await versionRow(v, 2).getByRole('button', { name: 'Publish version v2' }).click()
    const dialog = page.getByRole('dialog', { name: 'Something was published since' })
    await expect(dialog).toContainText('published v3')
    await expect(dialog).toContainText('These files changed: index.html')
    await dialog.getByRole('button', { name: 'Publish anyway' }).click()
    await expect(versionRow(v, 2)).toContainText('Published')
  })
})
