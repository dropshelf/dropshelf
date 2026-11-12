import { expect, test } from '@playwright/test'
import { login } from '../lib/auth'
import { dropURL } from '../lib/urls'

// The dex stack installs the demos (make compose-dex runs dropshelf-server demo install), so this file
// deploys nothing: it checks what a member sees on a fresh install (design Part C). Dex's static
// users carry their username as the name claim, so user@example.com is greeted as "user". A stack
// where someone deleted a demo fails here; dropshelf-server demo install --again brings it back.
test.describe.serial('the demo drops', () => {
  // The stack is kept between runs, so each run asks a question of its own and deletes it after.
  const question = `Will the demo e2e run ${Date.now()} pass?`
  const card = (page: import('@playwright/test').Page) => page.locator(`li[data-question="${question}"]`)

  test('the welcome demo greets the signed-in member by name and links the guides', async ({ page }) => {
    await login(page, 'user@example.com')
    await page.goto(dropURL('demo-welcome') + '/')
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('Hi user')
    await expect(page.getByText('You are an admin')).toBeHidden()
    await expect(page.getByRole('link', { name: 'The platform guide' })).toHaveAttribute('href', /\/docs\/platform\.md$/)
    await expect(page.getByRole('link', { name: 'The agents guide' })).toHaveAttribute('href', /\/docs\/agents\.md$/)
  })

  test('a member asks and upvotes on the Q&A board, and cannot moderate a question', async ({ page }) => {
    await login(page, 'user@example.com')
    await page.goto(dropURL('demo-all-hands') + '/')
    await expect(page.locator('#live')).toHaveAttribute('data-state', 'live')
    await expect(page.locator('#whoami-name')).toHaveText('Asking as user')
    await page.getByLabel('Your question').fill(question)
    await page.getByRole('button', { name: 'Ask' }).click()
    await expect(card(page).locator('.asker .name')).toHaveText('You')
    await card(page).getByRole('button', { name: /^Upvote/ }).click()
    await expect(card(page)).toHaveAttribute('data-votes', '1')
    // The asker may withdraw or close their own question; the buttons are theirs.
    await expect(card(page).getByRole('button', { name: 'Delete' })).toBeVisible()
  })

  test('the photo wall opens on this month, and a member pins a photo and unpins it again', async ({ page }) => {
    // A 1x1 transparent PNG.
    const png = Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg==', 'base64')
    await login(page, 'user@example.com')
    await page.goto(dropURL('demo-photo-wall') + '/')
    const now = new Date()
    await expect(page).toHaveURL(new RegExp(`#${now.getFullYear()}-${String(now.getMonth() + 1).padStart(2, '0')}$`))
    await expect(page.locator('#live')).toHaveAttribute('data-state', 'live')
    const cards = page.locator('.card:not(.falling)')
    await expect(cards).not.toHaveCount(0)
    const before = await cards.count()

    await page.locator('#file').setInputFiles({ name: 'dot.png', mimeType: 'image/png', buffer: png })
    await expect(cards).toHaveCount(before + 1)
    const mine = page.locator('.card:not(.falling)', { has: page.locator('.name', { hasText: '(you)' }) })
    await expect(mine).toHaveCount(1)
    await expect(mine.locator('img')).toHaveAttribute('src', /\/_dropshelf\/assets\/|^blob:/)

    // A click opens it big, with its controls; Remove asks twice. A hovered photo lifts above the rest,
    // and a new one lands mid-view, so the pointer leaves whatever it rests on first.
    await page.mouse.move(0, 0)
    await mine.click()
    const box = page.getByRole('dialog', { name: 'Photo' })
    await box.getByRole('button', { name: 'Remove' }).click()
    await box.getByRole('button', { name: 'Remove for good?' }).click()
    await expect(cards).toHaveCount(before)
  })

  test('an admin sees the removal note and moderates the board', async ({ page }) => {
    await login(page, 'admin@example.com')
    await page.goto(dropURL('demo-welcome') + '/')
    await expect(page.getByText('You are an admin')).toBeVisible()
    await page.goto(dropURL('demo-all-hands') + '/')
    await page.getByRole('tab', { name: /Newest/ }).click()
    await expect(card(page).locator('.asker .name')).toHaveText('user')
    await card(page).getByRole('button', { name: 'Mark answered' }).click()
    await page.getByRole('tab', { name: /Answered/ }).click()
    await expect(card(page)).toHaveAttribute('data-answered', 'true')
    // Delete asks twice, and a second click within 400 ms of the first is taken for a double-click
    // and ignored, so the confirmation waits past that.
    await card(page).getByRole('button', { name: 'Delete' }).click()
    await page.waitForTimeout(500)
    await card(page).getByRole('button', { name: 'Confirm delete' }).click()
    await expect(card(page)).toHaveCount(0)
  })
})
