import { expect, test } from '@playwright/test'
import { login } from '../lib/auth'
import { deleteSiteIfPresent } from '../lib/sites'
import { baseURL, siteURL } from '../lib/urls'
import { fixtureDir, runId, zipDir } from '../lib/zip'

const slug = `e2e-${runId}-evil`
const url = siteURL(slug)
const tokensAPI = `${baseURL}/api/v1/tokens`

// A page served from a site host that tries to act on the control plane: a form aimed at the
// dashboard's own origin, submitted by a script on the page, which is the shape a real CSRF attempt
// takes. Its action carries the control plane's own port, so this follows a stack moved off 8080.
const attacker = `<!doctype html><title>evil</title>
<form id="f" method="post" action="${tokensAPI}"><input name="name" value="stolen"></form>
<script>window.attack = () => document.getElementById('f').submit()</script>`

test.describe.serial('a site cannot act on the control plane', () => {
  test.beforeAll(async ({ browser }) => {
    const page = await browser.newPage()
    await login(page, 'admin@example.com')
    await page.getByTestId('file-input').setInputFiles({ name: 'site.zip', mimeType: 'application/zip', buffer: zipDir(fixtureDir, { 'evil.html': attacker }) })
    await page.getByRole('textbox', { name: 'Site name' }).fill(slug)
    await page.getByRole('button', { name: 'Deploy' }).click()
    await expect(page.getByRole('link', { name: 'Open in a new tab' })).toBeVisible({ timeout: 60_000 })
    await page.close()
  })

  // The same teardown the deploy file uses, and for the same reason: the deploy above can fail after
  // the site exists, and then there is a site to remove and no test left to remove it.
  test.afterAll(async ({ browser }) => {
    await deleteSiteIfPresent(browser, slug)
  })

  test('a cross-origin form POST is rejected before it does anything', async ({ page }) => {
    await login(page, 'admin@example.com')
    await page.goto(`${url}/evil.html`)
    // What the server answered, rather than what the browser drew with it. The refusal is
    // problem+json, and a browser is free to hand a JSON document to a download rather than render
    // it, which Firefox does here: the navigation never commits and the body is gone before it can
    // be read, so neither a rendered page nor the response body is something this can assert in
    // every browser. The status and the type are, and the refusal's own words are pinned by
    // internal/api/api_test.go. What the browser did with the answer does not matter anyway; what
    // matters is that the answer was a refusal and that nothing was created.
    const [res] = await Promise.all([
      page.waitForResponse((r) => r.url() === tokensAPI && r.request().method() === 'POST'),
      page.evaluate(() => (window as unknown as { attack: () => void }).attack()),
    ])
    expect(res.status()).toBe(403)
    expect(res.headers()['content-type']).toContain('application/problem+json')
    // The aftermath is read in a second page of the same context, which shares the session. The
    // attack's own navigation is still in flight in this one, and what the browser does with it
    // differs by browser, so navigating this page over it would be a race rather than a test.
    const dashboard = await page.context().newPage()
    await dashboard.goto('/tokens')
    // The list having loaded, rather than the page having rendered. The heading is on screen while
    // the read is still in flight and when it has failed (web/src/pages/Tokens.tsx), so waiting for
    // it and then asserting absence would pass having never seen a token list, which is the emptiest
    // possible way for a security case to be green. The table and the empty-state line are each
    // rendered only from a successful read, so one of the two on screen is the list itself, and only
    // then does no row named stolen mean that nothing was created.
    const list = dashboard.getByRole('table')
    const empty = dashboard.getByText('No tokens yet')
    await expect(list.or(empty)).toBeVisible()
    await expect(dashboard.getByRole('row', { name: /stolen/ })).toHaveCount(0)
    await dashboard.close()
  })

  test('a cookie planted from a sibling subdomain does not break the session or the site', async ({ page }) => {
    await login(page, 'admin@example.com')
    await page.goto(`${url}/`)
    await page.evaluate(() => {
      document.cookie = 'dropshelf_visitor=planted-garbage; domain=drop.localhost; path=/'
      document.cookie = 'dropshelf_session=planted-garbage; domain=drop.localhost; path=/'
      // A third plant, on the path the API lives under. RFC 6265 section 5.4 has the browser send
      // longer paths first, so this one arrives ahead of the real session cookie on every API
      // request: with only the two above, the real cookie happens to come first and a server that
      // read one cookie per name would pass. This is what makes the last assertion below mean
      // something.
      document.cookie = 'dropshelf_session=planted-garbage; domain=drop.localhost; path=/api'
    })
    // The plants landed, and the right ones landed. The session cookie carries no Domain, so a
    // domain cookie of the same name is a second cookie rather than a replacement and the browser
    // sends both; the visitor cookie does carry one, so the plant named the very same cookie, and
    // what refuses it is that a script may not replace an HttpOnly cookie. Asserted rather than
    // assumed: a browser that quietly dropped these would leave a test that proves nothing.
    const jar = await page.context().cookies()
    const sessions = jar.filter((c) => c.name === 'dropshelf_session')
    expect(sessions.filter((c) => c.value === 'planted-garbage')).toHaveLength(2)
    expect(sessions.filter((c) => c.httpOnly)).toHaveLength(1)
    const visitor = jar.filter((c) => c.name === 'dropshelf_visitor')
    expect(visitor).toHaveLength(1)
    expect(visitor[0].value).not.toBe('planted-garbage')
    // A URL the browser has not been to rather than a reload: site responses are private, no-cache,
    // so a reload is a conditional request, and the answer to one is 200 in Chromium and 304 in
    // Firefox. Neither says anything about the cookie. This is the same document with a query the
    // server ignores, so it cannot come from the cache and 200 is the only answer that is not a
    // refusal.
    const res = await page.goto(`${url}/?planted`)
    expect(res?.status()).toBe(200)
    await expect(page.locator('body')).toContainText('dropshelf fixture')
    await page.goto('/')
    await expect(page.getByRole('button', { name: /account menu/i })).toBeVisible()
  })
})
