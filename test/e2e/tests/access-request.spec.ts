import { expect, test } from '@playwright/test'
import { login } from '../lib/auth'
import { viewer } from '../lib/deploy'
import { createDrop, deleteDropIfPresent, write } from '../lib/drops'
import { baseURL, dropURL } from '../lib/urls'
import { fixtureDir, runId, zipDir } from '../lib/zip'

const slug = `e2e-${runId}-ask`
const url = dropURL(slug)

/**
 * Design 2026-12-06 end to end: a member opens a restricted drop they are not on, asks its owner
 * from the no-access page, and the page says so. The owner's bell opens the drop's people with the
 * member waiting as a chip; Share adds them, the member's bell says so, and the drop opens for them.
 */
test.describe.serial('asking for access to a restricted drop', () => {
  test.afterAll(async ({ browser }) => {
    await deleteDropIfPresent(browser, slug)
  })

  test('the member asks, the owner shares from the bell, the drop opens', async ({ page, browser }) => {
    test.setTimeout(180_000)
    await login(page, 'admin@example.com')
    await createDrop(page.request, slug, zipDir(fixtureDir, { 'index.html': '<h1>the asked-for drop</h1>' }))
    const made = await write(page.request, 'PATCH', `/api/v1/drops/${slug}`, { visibility: 'restricted' })
    expect(made.status()).toBe(200)
    // The page never says who owns the drop, so the owner's name must not appear on it anywhere.
    const ownerName: string = ((await (await page.request.get(`${baseURL}/api/v1/me`)).json()).name ?? '').trim()
    const askWords = 'Ask for access'

    const memberContext = await browser.newContext()
    const member = await memberContext.newPage()
    try {
      await login(member, 'user@example.com')
      await member.goto(`${url}/`)
      await expect(member.getByRole('heading', { level: 1 })).toHaveText(`${slug} is not shared with you`)
      if (ownerName) await expect(member.locator('body')).not.toContainText(ownerName)
      await member.getByRole('button', { name: askWords, exact: true }).click()

      const asked = member.getByRole('button', { name: 'Asked', exact: true })
      await expect(asked).toBeDisabled()
      await expect(member.getByText('You will get a notification when you are added.')).toBeVisible()
      await member.reload()
      await expect(asked).toBeDisabled()
      await expect(member.getByRole('button', { name: askWords, exact: true })).toHaveCount(0)

      // The owner's bell opens the drop's people, with the member waiting as a chip.
      await page.goto('/')
      const bell = page.getByRole('button', { name: /^Notifications, \d+ unread/ })
      await expect(bell).toBeVisible({ timeout: 30_000 })
      await bell.click()
      await page.getByRole('menuitem', { name: new RegExp(`asked for access to ${slug}`) }).click()
      await expect(page).toHaveURL(new RegExp(`/drops/${slug}#access`))
      const owner = viewer(page, slug)
      await expect(owner.getByRole('button', { name: 'Remove user@example.com' })).toBeVisible()
      await expect(owner.getByRole('button', { name: 'Access for the people you invite: Can view' })).toBeVisible()
      await owner.getByRole('button', { name: 'Share', exact: true }).click()
      await expect(owner.getByRole('listitem', { name: 'user@example.com' })).toBeVisible()

      // The member's bell says who shared it, and opens the drop.
      await member.goto(`${baseURL}/`)
      const theirBell = member.getByRole('button', { name: /^Notifications, \d+ unread/ })
      await expect(theirBell).toBeVisible({ timeout: 30_000 })
      await theirBell.click()
      await member.getByRole('menuitem', { name: new RegExp(`shared ${slug} with you`) }).click()
      await expect(member).toHaveURL(new RegExp(`/drops/${slug}$`))
      await expect(viewer(member, slug)).toBeVisible()

      // The drop's own address now serves the drop, not the page.
      await member.goto(`${url}/`)
      await expect(member.getByRole('heading', { level: 1 })).toHaveText('the asked-for drop')
    } finally {
      await memberContext.close()
    }
  })
})
