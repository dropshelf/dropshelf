import { expect, test, type APIRequestContext, type Page } from '@playwright/test'
import { login } from '../lib/auth'
import { baseURL } from '../lib/urls'
import { fixtureDir, runId, zipDir } from '../lib/zip'

const slug = `e2e-${runId}-pins`

const write = (req: APIRequestContext, method: 'POST' | 'DELETE', path: string, data?: Buffer, contentType = 'application/json') =>
  req.fetch(`${baseURL}${path}`, { method, headers: { 'Content-Type': contentType, Origin: baseURL }, data })

const page = (body: string) => `<!doctype html><html><head><meta charset="utf-8"><title>pins</title></head><body style="font:16px system-ui;padding:24px">${body}</body></html>`
const v1 = page('<p id="march" style="padding:8px">March</p><p id="churn" style="padding:8px">Churn</p>')
const v2 = page('<p id="march" style="padding:8px">March</p><p id="active" style="padding:8px">Active users</p>')

/** clickInFrame clicks an element of the drop where the pin script's catcher takes the click while picking. */
async function clickInFrame(p: Page, selector: string) {
  const box = (await p.frameLocator(`iframe[title="${slug} website"]`).locator(selector).boundingBox())!
  await p.mouse.click(box.x + box.width / 2, box.y + box.height / 2)
}

/**
 * pickInFrame picks an element once picking is on. The hint shows the moment the dashboard starts
 * picking, and the page hears of it a message later, so a click in between reaches the page instead
 * (harmless on this fixture, and too quick for a person). The click is repeated until the spot is
 * attached.
 */
async function pickInFrame(p: Page, selector: string) {
  const chip = p.getByRole('button', { name: 'Remove the spot' })
  await expect(async () => {
    await clickInFrame(p, selector)
    await expect(chip).toBeVisible({ timeout: 1_000 })
  }).toPass({ timeout: 15_000 })
}

async function liveVersion(req: APIRequestContext) {
  return (await (await req.get(`${baseURL}/api/v1/drops/${slug}`)).json()).currentDeploy
}

/**
 * Design 2026-10-24 phase 2 end to end: a colleague pins two comments on the live drop with the comment
 * box's pin icon (section 16), the owner deploys a version without one of the two elements, and the thread says that pin's
 * spot is gone while the other pin is still found. The stack's two accounts play the parts, as in
 * comments.spec.ts. The drop host adds the pin script to the framed page, so this runs the real
 * injection, the handshake, picking and matching.
 *
 * Chromium and Firefox only, like the rest of the suite by default. WebKit counts drop.localhost and
 * its subdomains as different sites, so it sends no visitor cookie to the drop's frame on this stack
 * and the frame lands on the sign-in page; the pin script itself runs in WebKit in test/pins.
 */
test('a pinned comment, a deploy, and the spot that went', async ({ browser }) => {
  test.setTimeout(180_000)
  const ownerContext = await browser.newContext()
  const colleagueContext = await browser.newContext()
  const owner = await ownerContext.newPage()
  const colleague = await colleagueContext.newPage()
  try {
    await login(owner, 'user@example.com')
    const created = await write(owner.request, 'POST', `/api/v1/drops?type=site&slug=${slug}`, zipDir(fixtureDir, { 'index.html': v1 }), 'application/zip')
    expect(created.status()).toBe(202)
    await expect.poll(async () => (await liveVersion(owner.request))?.status, { timeout: 60_000 }).toBe('live')

    await login(colleague, 'admin@example.com')
    await colleague.goto(`/drops/${slug}`)
    const viewer = colleague.getByRole('dialog', { name: new RegExp(slug) })
    const pin = viewer.getByRole('button', { name: 'Pin to page' })
    const box = viewer.getByRole('textbox', { name: 'Add a comment' })
    const hint = viewer.getByText('Click the part you mean · Esc to stop')
    // The comment box shows Change request and Pin to page once it is clicked into; closed, it is one
    // line with only Post.
    await expect(pin).toHaveCount(0)
    await box.click()
    // Usable once the pin script in the frame has answered the handshake.
    await expect(pin).toHaveAttribute('aria-disabled', 'false', { timeout: 15_000 })
    // The pin icon picks a spot; a pick ends picking and attaches it to the comment box, which takes
    // the focus, and the comment is posted from there with the spot.
    await pin.click()
    await expect(hint).toBeVisible()
    await pickInFrame(colleague, '#march')
    await expect(hint).not.toBeVisible()
    await expect(pin).toHaveCount(0)
    await expect(box).toBeFocused()
    await colleague.keyboard.type('Make March blue')
    await viewer.getByRole('button', { name: 'Post' }).click()
    // The comment's number, #1, is its pin's button (design system 1.29.0). The pin drawn in the frame
    // lives in a closed shadow root this suite cannot read; the checks after the deploy prove the frame
    // located both pins.
    await expect(viewer.getByRole('button', { name: 'Show #1 on the page' })).toBeVisible()

    await box.click()
    await expect(pin).toHaveAttribute('data-state', 'off')
    await pin.click()
    await expect(hint).toBeVisible()
    await pickInFrame(colleague, '#churn')
    await expect(box).toBeFocused()
    await colleague.keyboard.type('Churn looks wrong')
    await viewer.getByRole('button', { name: 'Post' }).click()
    await expect(viewer.getByRole('button', { name: 'Show #2 on the page' })).toBeVisible()

    // The owner deploys a version without the churn figure.
    // A new version names the version it was built on: the live one (design 2026-11-11 section 6.9).
    const base = (await liveVersion(owner.request))?.id
    const redeployed = await write(owner.request, 'POST', `/api/v1/drops/${slug}/deploys?base=${base}`, zipDir(fixtureDir, { 'index.html': v2 }), 'application/zip')
    expect(redeployed.status()).toBe(202)
    await expect.poll(async () => (await liveVersion(owner.request))?.version, { timeout: 60_000 }).toBe(2)

    await colleague.goto(`/drops/${slug}`)
    const churn = viewer.locator('li', { hasText: 'Churn looks wrong' })
    await expect(churn.getByText('Its spot is no longer on the page.')).toBeVisible({ timeout: 15_000 })
    await expect(churn.getByRole('button', { name: 'Show #2 on the page' })).toHaveCount(0)
    const march = viewer.locator('li', { hasText: 'Make March blue' })
    await expect(march.getByRole('button', { name: 'Show #1 on the page' })).toBeVisible()
    await expect(march.getByText('Its spot is no longer on the page.')).toHaveCount(0)
  } finally {
    const gone = await write(owner.request, 'DELETE', `/api/v1/drops/${slug}`).catch(() => null)
    await ownerContext.close()
    await colleagueContext.close()
    expect(gone && [204, 404].includes(gone.status()), `cleanup of ${slug} answered ${gone?.status() ?? 'no response'}`).toBeTruthy()
  }
})
