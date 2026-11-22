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

// Signing in lands on Home for an admin and a plain member alike. Home shows no title or description
// on screen (design system 1.15.0): New drop is in the sidebar, and the heading stays for screen
// readers, so it is asserted by role rather than by sight.
test('an admin and a plain member both land on Home, and sign-out works', async ({ page }) => {
  for (const who of ['admin@example.com', 'user@example.com']) {
    await login(page, who)
    await expect(page.getByRole('heading', { level: 1, name: 'Home' })).toBeAttached()
    await expect(page.getByRole('complementary', { name: 'Sidebar' }).getByRole('button', { name: 'New drop' })).toBeVisible()
    await logout(page)
  }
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
