import { expect, test, type APIRequestContext } from '@playwright/test'
import { login } from '../lib/auth'
import { baseURL } from '../lib/urls'
import { fixtureDir, runId, zipDir } from '../lib/zip'

const slug = `e2e-${runId}-comments`

/** api calls the control plane from a signed-in page's own session, as the dashboard does. */
const write = (req: APIRequestContext, method: 'POST' | 'DELETE', path: string, data?: Buffer, contentType = 'application/json') =>
  req.fetch(`${baseURL}${path}`, { method, headers: { 'Content-Type': contentType, Origin: baseURL }, data })

/**
 * Design 2026-10-24 end to end, through the dashboard: a colleague comments on a drop, the owner
 * hears of it under the bell and resolves it from the comment the bell opens, and the colleague is
 * told and reopens it. The stack's two accounts play the parts: user@example.com owns the drop and
 * admin@example.com comments as a colleague. The MCP leg of design section 10 (list, reply, resolve)
 * is covered in process by internal/mcpserver's harness tests, because this stack has no MCP client.
 */
test.describe.serial('a comment goes round the loop', () => {
  test('a colleague comments, the owner resolves from the bell, the colleague reopens', async ({ browser }) => {
    test.setTimeout(180_000)
    const ownerContext = await browser.newContext()
    const colleagueContext = await browser.newContext()
    const owner = await ownerContext.newPage()
    const colleague = await colleagueContext.newPage()
    try {
      await login(owner, 'user@example.com')
      const created = await write(owner.request, 'POST', `/api/v1/drops?type=site&slug=${slug}`, zipDir(fixtureDir, { 'index.html': '<h1>sales</h1>' }), 'application/zip')
      expect(created.status()).toBe(202)
      await expect.poll(async () => (await (await owner.request.get(`${baseURL}/api/v1/drops/${slug}`)).json()).currentDeploy?.status, { timeout: 60_000 }).toBe('live')

      // The colleague comments from the viewer.
      await login(colleague, 'admin@example.com')
      await colleague.goto(`/drops/${slug}`)
      const viewer = colleague.getByRole('dialog', { name: new RegExp(slug) })
      await viewer.getByRole('textbox', { name: 'Add a comment' }).fill('Make March blue')
      // A change request, the only kind of comment that is resolved (design 2026-10-24 section 15).
      await viewer.getByRole('button', { name: 'Change request' }).click()
      await viewer.getByRole('button', { name: 'Post' }).click()
      // In the thread: the box clears once the thread has refreshed, so for a moment the words are in
      // both, and a slow machine catches that moment.
      await expect(viewer.getByRole('listitem').getByText('Make March blue')).toBeVisible()
      await expect(viewer.getByRole('button', { name: /^Resolve .*'s comment$/ })).toBeVisible()

      // The owner sees the dot, opens the bell, and the line opens the comment.
      await owner.goto('/')
      // Any unread count: the stack stays up between runs and people use it by hand.
      // The colleague's comment is a change request, so the bell names it among the unread.
      const bell = owner.getByRole('button', { name: /^Notifications, \d+ unread, \d+ change requests?$/ })
      await expect(bell).toBeVisible({ timeout: 30_000 })
      await bell.click()
      await owner.getByRole('menuitem', { name: new RegExp(`asked for a change on ${slug}`) }).click()
      await expect(owner).toHaveURL(new RegExp(`/drops/${slug}#comment-`))
      const ownerViewer = owner.getByRole('dialog', { name: new RegExp(slug) })
      const card = ownerViewer.locator('li[data-highlight="true"]')
      await expect(card).toContainText('Make March blue')

      // The owner resolves it; the comment folds to one line.
      await card.getByRole('button', { name: /^Resolve .*'s comment$/ }).click()
      await expect(ownerViewer.getByRole('button', { name: /^Open resolved comment: .*Resolved by .*Make March blue/ })).toBeVisible()

      // The colleague is told, opens it from the bell, and reopens it with the check.
      await colleague.goto('/')
      const theirBell = colleague.getByRole('button', { name: /^Notifications, \d+ unread/ })
      await expect(theirBell).toBeVisible({ timeout: 30_000 })
      await theirBell.click()
      await colleague.getByRole('menuitem', { name: new RegExp(`resolved your comment on ${slug}`) }).click()
      await expect(colleague).toHaveURL(new RegExp(`/drops/${slug}#comment-`))
      const colleagueViewer = colleague.getByRole('dialog', { name: new RegExp(slug) })
      await colleagueViewer.getByRole('button', { name: /^Reopen .*'s comment$/ }).click()
      await expect(colleagueViewer.getByRole('button', { name: /^Resolve .*'s comment$/ })).toBeVisible()
    } finally {
      // A cleanup that fails says so, so the next run is not left to trip over this drop.
      const gone = await write(owner.request, 'DELETE', `/api/v1/drops/${slug}`).catch(() => null)
      await ownerContext.close()
      await colleagueContext.close()
      expect(gone && [204, 404].includes(gone.status()), `cleanup of ${slug} answered ${gone?.status() ?? 'no response'}`).toBeTruthy()
    }
  })
})

/**
 * Editing your own comment through the dashboard: the author changes the words and makes a change
 * request plain conversation, the thread says the comment was edited, and the drop's owner, who did
 * not write it, is offered no Edit.
 */
test('the author edits their own comment, and the owner cannot', async ({ browser }) => {
  test.setTimeout(120_000)
  const editSlug = `e2e-${runId}-comment-edit`
  const ownerContext = await browser.newContext()
  const authorContext = await browser.newContext()
  const owner = await ownerContext.newPage()
  const author = await authorContext.newPage()
  try {
    await login(owner, 'user@example.com')
    const created = await write(owner.request, 'POST', `/api/v1/drops?type=site&slug=${editSlug}`, zipDir(fixtureDir, { 'index.html': '<h1>sales</h1>' }), 'application/zip')
    expect(created.status()).toBe(202)
    await expect.poll(async () => (await (await owner.request.get(`${baseURL}/api/v1/drops/${editSlug}`)).json()).currentDeploy?.status, { timeout: 60_000 }).toBe('live')

    await login(author, 'admin@example.com')
    await author.goto(`/drops/${editSlug}`)
    const viewer = author.getByRole('dialog', { name: new RegExp(editSlug) })
    await viewer.getByRole('textbox', { name: 'Add a comment' }).fill('Make Mrach blue')
    await viewer.getByRole('button', { name: 'Change request' }).click()
    await viewer.getByRole('button', { name: 'Post' }).click()
    const posted = viewer.locator('li[data-comment-id]').filter({ hasText: 'Make Mrach blue' })
    await expect(posted).toBeVisible()
    // By its id from here on: the words it was found by change.
    const id = await posted.getAttribute('data-comment-id')
    const card = viewer.locator(`li[data-comment-id="${id}"]`)

    await card.hover()
    await card.getByRole('button', { name: 'Edit your comment' }).click()
    const box = card.getByRole('textbox', { name: 'Edit your comment' })
    await box.fill('Make March blue')
    await card.getByRole('button', { name: 'Change request', pressed: true }).click()
    await card.getByRole('button', { name: 'Save' }).click()
    await expect(box).toBeHidden()
    await expect(card).toContainText('Make March blue')
    await expect(card).toContainText('edited')
    await expect(card.getByText('Change request', { exact: true })).toBeHidden()

    await owner.goto(`/drops/${editSlug}`)
    const ownerCard = owner.getByRole('dialog', { name: new RegExp(editSlug) }).locator(`li[data-comment-id="${id}"]`)
    await expect(ownerCard).toContainText('edited')
    await ownerCard.hover()
    await expect(ownerCard.getByRole('button', { name: /^Reply to / })).toBeVisible()
    await expect(ownerCard.getByRole('button', { name: /^Edit your/ })).toHaveCount(0)
  } finally {
    const gone = await write(owner.request, 'DELETE', `/api/v1/drops/${editSlug}`).catch(() => null)
    await ownerContext.close()
    await authorContext.close()
    expect(gone && [204, 404].includes(gone.status()), `cleanup of ${editSlug} answered ${gone?.status() ?? 'no response'}`).toBeTruthy()
  }
})
