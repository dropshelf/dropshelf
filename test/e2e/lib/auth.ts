import { expect, type Page } from '@playwright/test'
import { onControl } from './urls'

// Both static users in deploy/compose/dex.yaml have this password, which is published there: the Dex
// in this stack keeps its storage in memory and never leaves it.
export const password = 'password'

/**
 * dexForm fills Dex's own sign-in form and submits it. Dex renders inputs named login and password
 * and one submit button, and it is reached from two places: the dashboard's Sign in link, and a drop
 * host that challenged an anonymous navigation.
 */
export async function dexForm(page: Page, email: string, secret = password) {
  await page.waitForURL(/auth\.drop\.localhost:5556\/dex/)
  await page.locator('input[name="login"]').fill(email)
  await page.locator('input[name="password"]').fill(secret)
  await page.locator('button[type="submit"]').click()
}

/** login signs in from the dashboard's own sign-in screen and waits until it is signed in. */
export async function login(page: Page, email: string, secret = password) {
  await page.goto('/')
  await page.getByRole('link', { name: 'Sign in' }).click()
  await dexForm(page, email, secret)
  await page.waitForURL(onControl('/'))
  await expect(page.getByRole('button', { name: /account menu/i })).toBeVisible()
}

export async function logout(page: Page) {
  await page.getByRole('button', { name: /account menu/i }).click()
  await page.getByRole('menuitem', { name: 'Sign out' }).click()
  // Dex's discovery document advertises no end_session_endpoint, so the provider's logout URL is
  // empty and the server's local logout lands on the dashboard, signed out.
  await expect(page.getByRole('link', { name: 'Sign in' })).toBeVisible()
}
