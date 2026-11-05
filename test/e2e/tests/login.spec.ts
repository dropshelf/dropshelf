import { expect, test } from '@playwright/test'
import { dexForm, login, logout } from '../lib/auth'
import { dropURL } from '../lib/urls'

test('an anonymous visitor is offered sign-in and the API is 401', async ({ page, request }) => {
  await page.goto('/')
  await expect(page.getByRole('link', { name: 'Sign in' })).toBeVisible()
  const res = await request.get('/api/v1/me')
  expect(res.status()).toBe(401)
  expect(res.headers()['content-type']).toContain('application/problem+json')
})

// An admin's Home is every drop on the instance (design 2026-10-17); a plain member's is not.
const everyDrop = "Every drop on this instance: yours and everyone else's, restricted ones included."

test("admin's Home is every drop, a plain user's is not, and sign-out works", async ({ page }) => {
  await login(page, 'admin@example.com')
  await expect(page.getByText(everyDrop)).toBeVisible()
  await logout(page)
  await login(page, 'user@example.com')
  await expect(page.getByRole('heading', { name: /^Home/ })).toBeVisible()
  await expect(page.getByText(everyDrop)).toHaveCount(0)
  await logout(page)
})

// A drop host sends an anonymous navigation to /auth/login?return_to=<full URL>, which is a server
// route that starts the OIDC flow at once, so the browser lands on Dex and, after the form, back on
// the page it asked for. The return URL travels in the login-state cookie.
test('an anonymous navigation to a drop host goes through login and comes back', async ({ page }) => {
  const asked = `${dropURL('nothing-here')}/some/page`
  await page.goto(asked)
  await dexForm(page, 'user@example.com')
  await page.waitForURL(asked)
  await expect(page.getByText('No drop at this address')).toBeVisible()
})
