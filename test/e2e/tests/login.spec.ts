import { expect, test } from '@playwright/test'
import { dexForm, login, logout } from '../lib/auth'
import { siteURL } from '../lib/urls'

test('an anonymous visitor is offered sign-in and the API is 401', async ({ page, request }) => {
  await page.goto('/')
  await expect(page.getByRole('link', { name: 'Sign in' })).toBeVisible()
  const res = await request.get('/api/v1/me')
  expect(res.status()).toBe(401)
  expect(res.headers()['content-type']).toContain('application/problem+json')
})

test('admin sees the all-sites switch, a plain user does not, and sign-out works', async ({ page }) => {
  await login(page, 'admin@example.com')
  await expect(page.getByRole('switch', { name: 'Show all sites' })).toBeVisible()
  await logout(page)
  await login(page, 'user@example.com')
  await expect(page.getByRole('switch', { name: 'Show all sites' })).toHaveCount(0)
  await logout(page)
})

// A site host sends an anonymous navigation to /auth/login?return_to=<full URL>, which is a server
// route that starts the OIDC flow at once, so the browser lands on Dex and, after the form, back on
// the page it asked for. The return URL travels in the login-state cookie.
test('an anonymous navigation to a site host goes through login and comes back', async ({ page }) => {
  const asked = `${siteURL('nothing-here')}/some/page`
  await page.goto(asked)
  await dexForm(page, 'user@example.com')
  await page.waitForURL(asked)
  await expect(page.getByText('No site at this address')).toBeVisible()
})
