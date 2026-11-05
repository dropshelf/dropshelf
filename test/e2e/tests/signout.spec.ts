import { expect, test } from '@playwright/test'
import { login, logout } from '../lib/auth'
import { dropURL } from '../lib/urls'

// Signing out on the dashboard ends every session that holds the member's cookies, not only this
// browser's: the drop host reads the sign-out instant from the user row within its 30 s cache window
// and refuses a cookie issued before it (database design, section 3.2).
test('a visitor cookie copied to another browser context dies with the sign-out', async ({ browser, page }) => {
  await login(page, 'user@example.com')
  const asked = `${dropURL('nothing-here')}/`
  await page.goto(asked)
  await expect(page.getByText('No drop at this address')).toBeVisible()

  // A second context holding a copy of the visitor cookie alone: another device, or a copied cookie.
  const cookies = (await page.context().cookies()).filter((c) => c.name.endsWith('dropshelf_visitor'))
  expect(cookies).toHaveLength(1)
  const other = await browser.newContext()
  await other.addCookies(cookies)
  const stranger = await other.newPage()
  await stranger.goto(asked)
  await expect(stranger.getByText('No drop at this address')).toBeVisible()

  // No wait between the login and the sign-out: a fast browser does both inside one second, and a cookie
  // stamped with the sign-out's own second is refused like any older one.
  await page.goto('/')
  await logout(page)

  // Within the cache window the copy is refused: the drop host sends the navigation to the login,
  // which has no session in this context either, so it lands on Dex.
  await expect
    .poll(async () => (await stranger.goto(asked))?.url() ?? '', { timeout: 45_000, intervals: [2_000] })
    .toMatch(/auth\.drop\.localhost:5556\/dex/)
  await other.close()
})
