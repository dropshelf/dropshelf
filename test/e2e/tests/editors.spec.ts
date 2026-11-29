import { expect, test } from '@playwright/test'
import { login } from '../lib/auth'
import { uploadVersion, viewer } from '../lib/deploy'
import { createDrop, deleteDropIfPresent } from '../lib/drops'
import { baseURL, dropURL } from '../lib/urls'
import { fixtureDir, folderOf, runId, zipDir } from '../lib/zip'

const slug = `e2e-${runId}-editors`
const url = dropURL(slug)
const zipOf = (body: string) => zipDir(fixtureDir, { 'index.html': `<h1>${body}</h1>` })

/**
 * Design 2026-10-04 Part A end to end: the owner restricts a drop and adds a colleague as an editor;
 * the editor sees the edit controls and none of the sharing ones, uploads and publishes a version the
 * drop then serves; the owner turns them into a viewer, and the very next request from the same
 * browser is refused the deploy it was allowed a moment before.
 */
test.describe.serial('an editor deploys a drop they do not own', () => {
  test.afterAll(async ({ browser }) => {
    await deleteDropIfPresent(browser, slug)
  })

  test('the owner shares, the editor publishes, and a role change takes effect at once', async ({ page, browser }) => {
    test.setTimeout(180_000)
    await login(page, 'admin@example.com')
    // The drop through the API: this file's subject is sharing and roles, and deploy.spec.ts drives
    // the dashboard's deploy flow.
    await createDrop(page.request, slug, zipOf('owner version'))

    await page.goto(`/drops/${slug}#settings`)
    const owner = viewer(page, slug)
    // Who can view is three chips, each an sr-only radio inside its label, which takes the pointer.
    const restricted = owner.getByRole('group', { name: 'Who can view' }).getByRole('radio', { name: 'Restricted' })
    const saved = page.waitForResponse((r) => r.url().endsWith(`/api/v1/drops/${slug}`) && r.request().method() === 'PATCH')
    await restricted.locator('..').click()
    expect((await saved).status()).toBe(200)
    await expect(restricted).toBeChecked()
    await owner.getByRole('combobox', { name: /Emails to invite/ }).fill('user@example.com')
    await owner.getByRole('button', { name: /^Access for the people you invite/ }).click()
    // The role menu opens over the page, outside the viewer, as the drop menu does.
    await page.getByRole('menuitemradio', { name: 'Can edit' }).click()
    await owner.getByRole('button', { name: 'Share', exact: true }).click()
    const row = owner.getByRole('listitem', { name: 'user@example.com' })
    await expect(row.getByRole('button', { name: 'Access for user@example.com: Can edit' })).toBeVisible()

    const editorContext = await browser.newContext()
    const editor = await editorContext.newPage()
    try {
      // The editor has New version in Versions and the drop's Settings, with none of the sharing
      // controls: who can see it is the owner's to say.
      await login(editor, 'user@example.com')
      await editor.goto(`/drops/${slug}`)
      const theirs = viewer(editor, slug)
      await theirs.getByRole('tab', { name: /^Versions/ }).click()
      await expect(theirs.getByRole('button', { name: 'New version' })).toBeVisible()
      await theirs.getByRole('tab', { name: 'Settings' }).click()
      await expect(theirs.getByText('Only the owner or an admin changes who can view it.')).toBeVisible()
      await expect(theirs.getByRole('group', { name: 'Who can view' })).toHaveCount(0)
      await expect(theirs.getByRole('combobox', { name: /Emails to invite/ })).toHaveCount(0)

      await uploadVersion(editor, slug, folderOf(fixtureDir, { 'index.html': '<h1>editor version</h1>' }), 2)
      const live = await editor.request.get(`${url}/`)
      expect(live.status()).toBe(200)
      expect(await live.text()).toContain('editor version')

      // The owner makes them a viewer. The editor's next page load has no Settings tab and no upload
      // control in Versions, and a deploy sent straight to the API from the same session is refused.
      await row.getByRole('button', { name: /^Access for user@example.com/ }).click()
      await page.getByRole('menuitemradio', { name: 'Can view' }).click()
      await expect(row.getByRole('button', { name: 'Access for user@example.com: Can view' })).toBeVisible()
      await editor.goto(`/drops/${slug}`)
      await expect(theirs.getByRole('tab', { name: /^Comments/ })).toBeVisible()
      await expect(theirs.getByRole('tab', { name: 'Settings' })).toHaveCount(0)
      await theirs.getByRole('tab', { name: /^Versions/ }).click()
      await expect(theirs.getByRole('button', { name: 'New version' })).toHaveCount(0)
      const refused = await editor.request.post(`${baseURL}/api/v1/drops/${slug}/deploys`, {
        headers: { 'Content-Type': 'application/zip', Origin: baseURL },
        data: zipOf('viewer attempt'),
      })
      expect(refused.status()).toBe(403)
      // The role's refusal, not the CSRF check's: the detail is the edit rule's own sentence.
      expect((await refused.json()).detail).toBe('Only the owner, an editor or an admin can do this.')
    } finally {
      await editorContext.close()
    }
  })
})
