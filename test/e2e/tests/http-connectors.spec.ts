import { mkdtempSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { expect, test, type Browser, type Locator, type Page } from '@playwright/test'
import { login } from '../lib/auth'
import { createDrop, deleteDropIfPresent, write } from '../lib/drops'
import { baseURL, dropURL } from '../lib/urls'
import { runId, zipDir } from '../lib/zip'

// Sources that call an API from end to end, against the demo JSON API of the dex stack (the
// Compose service demo-api, which takes the bearer token demo-api): an admin adds the API and
// grants a path, a member publishes a drop with a call, a visitor with no grant of their own sees
// the answer, and narrowing the grant blocks the call until it is widened again.

const source = `e2e-${runId}-api`
const slug = `e2e-${runId}-api-status`
// The grant is the publisher's alone, so a visitor who reads the answer holds no grant of any kind.
const publisher = 'user@example.com'

async function signedIn(browser: Browser, email: string): Promise<Page> {
  const page = await (await browser.newContext()).newPage()
  await login(page, email)
  return page
}

/** site is a drop whose page lists one service's incidents, or says how its call was refused. */
function site(path: string): Buffer {
  return zipDir(mkdtempSync(join(tmpdir(), 'e2e-api-')), {
    'index.html': `<!doctype html><meta charset="utf-8"><title>status</title>
<p id="state">loading</p><ul id="rows"></ul>
<script type="module">
  import dropshelf from '/_dropshelf/dropshelf.js'
  const state = document.getElementById('state')
  try {
    const r = await dropshelf.connect('${source}').run('incidents')
    for (const row of r.result) document.getElementById('rows').append(Object.assign(document.createElement('li'), { textContent: row.id + ' ' + row.title }))
    state.textContent = r.result.length + ' incidents'
  } catch (e) {
    state.textContent = e.status + ' ' + (e.code ?? '') + ' ' + (e.detail ?? e.message)
  }
</script>`,
    '_dropshelf/queries.yaml': `queries:\n  incidents:\n    source: ${source}\n    path: ${path}\n    fields: [id, title, status]\n`,
  })
}

/** editGrant opens the publisher's grant on the source, changes it and saves. */
async function editGrant(admin: Page, change: (dialog: Locator) => Promise<void>) {
  await admin.goto(`${baseURL}/admin/connectors/sources/${source}/grants`)
  await admin.getByRole('table', { name: 'Grants' }).getByRole('button', { name: `${publisher} on ${source}` }).click()
  const dialog = admin.getByRole('dialog', { name: 'Edit grant' })
  await change(dialog)
  await dialog.getByRole('button', { name: 'Save' }).click()
  await expect(dialog).toBeHidden()
}

test.describe.serial('sources that call an API', () => {
  // The source cannot be deleted while a version in the trash still reads it, so it stays, as the
  // database spec's does. Its grant goes, so nobody but an admin can call it through what is left.
  test.afterAll(async ({ browser }) => {
    await deleteDropIfPresent(browser, slug)
    const admin = await signedIn(browser, 'admin@example.com')
    const list = await (await admin.request.get(`${baseURL}/api/v1/admin/connectors`)).json()
    for (const s of list.sources ?? []) {
      if (s.name !== source) continue
      const cleared = await write(admin.request, 'PATCH', `/api/v1/admin/connectors/${s.id}`, { grants: [], grantsVersion: s.grantsVersion })
      expect(cleared.status(), await cleared.text()).toBe(200)
      const gone = await write(admin.request, 'DELETE', `/api/v1/admin/connectors/${s.id}`)
      expect([204, 409]).toContain(gone.status())
    }
    await admin.close()
  })

  test('an admin adds the API, tests it, and grants one member one path', async ({ browser }) => {
    const admin = await signedIn(browser, 'admin@example.com')
    await admin.goto(`${baseURL}/admin/connectors`)
    await admin.getByRole('button', { name: 'Add source' }).click()
    await admin.getByRole('dialog', { name: 'Add source' }).getByRole('link', { name: /HTTP API/ }).click()
    const add = admin.getByRole('dialog', { name: 'Add HTTP API' })
    await add.getByLabel('Name').fill(source)
    await add.getByLabel('Base address').fill('http://demo-api:8091')
    // This stack lets a source have no TLS, and says what that means.
    await expect(add.getByText('This address has no TLS. The credential is sent to it as it is.')).toBeVisible()
    await expect(add.getByRole('group', { name: 'Sign-in' }).getByRole('button', { name: 'Bearer token' })).toHaveAttribute('aria-pressed', 'true')
    await add.getByLabel('Token', { exact: true }).fill('wrong-token')
    await add.getByLabel('Check path').fill('/v1/services')
    // The demo API answers from inside the Compose network, which a source reaches only when ticked.
    await add.getByRole('button', { name: 'Test' }).click()
    await expect(add.getByText(/not one this server may call/)).toBeVisible()
    await add.getByRole('checkbox', { name: 'On our private network' }).click()
    await add.getByRole('button', { name: 'Test' }).click()
    await expect(add.getByText('The credential was refused (401).')).toBeVisible()
    await add.getByLabel('Token', { exact: true }).fill('demo-api')
    await add.getByRole('button', { name: 'Test' }).click()
    await expect(add.getByText(/^Answered 200 in \d+ ms\.$/)).toBeVisible()
    await add.getByRole('button', { name: 'Add source' }).click()

    // The new source is a page, opened on its Grants tab: nobody may call it until a grant says so.
    await expect(admin.getByRole('heading', { name: source })).toBeVisible()
    await expect(admin.getByText('HTTP API', { exact: true }).first()).toBeVisible()
    await expect(admin.getByRole('tablist', { name: source }).getByRole('tab', { name: 'Grants' })).toHaveAttribute('aria-selected', 'true')
    await admin.getByRole('button', { name: 'Add grant' }).click()
    const grant = admin.getByRole('dialog', { name: 'Add grant' })
    await grant.getByRole('combobox', { name: '2. Who' }).fill(publisher)
    await grant.getByRole('option', { name: new RegExp(publisher.replaceAll('.', '\\.')) }).first().click()
    await expect(grant.getByText(`3. What ${publisher} may call`)).toBeVisible()
    await grant.getByRole('button', { name: 'Add path' }).click()
    await grant.getByLabel('Path 1', { exact: true }).fill('v1/services/*/incidents')
    await expect(grant.getByText('A path starts with /.')).toBeVisible()
    await grant.getByLabel('Path 1', { exact: true }).fill('/v1/services/*/incidents')
    await grant.getByRole('button', { name: 'Add grant' }).click()
    await expect(admin.getByText(`Added a grant for ${publisher} on ${source}.`)).toBeVisible()
    const row = admin.getByRole('table', { name: 'Grants' }).getByRole('button', { name: `${publisher} on ${source}` }).locator('xpath=ancestor::tr')
    await expect(row).toContainText('1 path')

    // The token is sealed: the page that edits the source shows that one is set, never what it is.
    await admin.getByRole('tab', { name: 'Connection' }).click()
    await expect(admin.getByText('Set', { exact: true })).toBeVisible()
    await expect(admin.getByLabel('Token', { exact: true })).toHaveCount(0)
    const list = await (await admin.request.get(`${baseURL}/api/v1/admin/connectors`)).json()
    const saved = list.sources.find((s: { name: string }) => s.name === source)
    expect(saved.secret).toBe('set')
    // No field of the source holds the token: its address names the host, which only looks alike.
    expect(JSON.stringify(saved)).not.toContain('"demo-api"')
  })

  test('a member publishes a drop with a call, and a visitor with no grant of their own sees the answer', async ({ browser }) => {
    const user = await signedIn(browser, publisher)
    // The member finds the source with what they may call, and needs no sign-in of their own.
    await user.goto(`${baseURL}/connections`)
    const listed = user.locator(`tr[data-source="${source}"]`)
    await expect(listed).toContainText('http://demo-api:8091')
    await expect(listed).toContainText('Granted by an admin')
    await expect(listed.getByRole('button', { name: 'Connect' })).toHaveCount(0)
    await createDrop(user.request, slug, site('/v1/services/pairing/incidents'))

    const visitor = await signedIn(browser, 'viewer@example.com')
    // The visitor holds no grant: the source is not among theirs, and they cannot call it themselves.
    const theirs = await (await visitor.request.get(`${baseURL}/api/v1/connectors`)).json()
    expect((theirs.sources ?? []).map((s: { name: string }) => s.name)).not.toContain(source)
    await visitor.goto(dropURL(slug) + '/')
    await expect(visitor.locator('#state')).toHaveText('3 incidents')
    await expect(visitor.locator('#rows li').first()).toContainText('INC-214')

    // The admin's list has the call by its method and path, and the grant it runs under.
    const admin = await signedIn(browser, 'admin@example.com')
    await admin.goto(`${baseURL}/admin/connectors/sources/${source}/queries`)
    const call = admin.getByRole('table', { name: 'Queries' }).getByRole('button', { name: 'incidents', exact: true }).locator('xpath=ancestor::tr')
    await expect(call).toContainText('GET /v1/services/pairing/incidents')
    await expect(call).toContainText('Approved')
  })

  test('a call to a path no grant covers is refused at publish, with the call named', async ({ browser }) => {
    const user = await signedIn(browser, 'user@example.com')
    const drop = await (await user.request.get(`${baseURL}/api/v1/drops/${slug}`)).json()
    const res = await write(user.request, 'POST', `/api/v1/drops/${slug}/deploys?base=${drop.currentDeploy.id}`, site('/v1/services/pairing/oncall'), 'application/zip')
    const body = await res.text()
    // Refused when it is sent, or as the version's failure: either way the call is named.
    if (res.status() === 202) {
      const id = JSON.parse(body).deploy.id
      let failure = ''
      for (let i = 0; i < 12 && !failure; i++) {
        const d = await (await user.request.get(`${baseURL}/api/v1/deploys/${id}?wait=10s`)).json()
        if (d.status === 'failed') failure = d.error
        else if (d.status === 'live') throw new Error('a call no grant covers was published')
      }
      expect(failure).toContain(`calls GET /v1/services/pairing/oncall, which your grants on source ${source} do not cover`)
    } else {
      expect(res.status(), body).toBeGreaterThanOrEqual(400)
      expect(body).toContain(`calls GET /v1/services/pairing/oncall, which your grants on source ${source} do not cover`)
    }
    // The member can try what they may call, and is told the same of what they may not.
    const tried = await write(user.request, 'POST', `/api/v1/connectors/${source}/run`, { path: '/v1/services/playback/incidents', fields: ['id'] })
    expect(tried.status(), await tried.text()).toBe(200)
    const refused = await write(user.request, 'POST', `/api/v1/connectors/${source}/run`, { path: '/v1/services/pairing/oncall' })
    expect(refused.status()).toBe(400)
    expect(await refused.text()).toContain('do not cover')
  })

  test('narrowing the grant blocks the call, and widening it lets it run again', async ({ browser }) => {
    const admin = await signedIn(browser, 'admin@example.com')
    const visitor = await signedIn(browser, 'viewer@example.com')
    await editGrant(admin, async (dialog) => {
      await dialog.getByLabel('Path 1', { exact: true }).fill('/v1/services')
    })
    await expect(admin.getByRole('link', { name: '1 query was blocked' })).toBeVisible()
    await visitor.goto(dropURL(slug) + '/')
    await expect(visitor.locator('#state')).toHaveText(/^403 blocked /, { timeout: 15000 })

    await admin.goto(`${baseURL}/admin/connectors/sources/${source}/queries?state=blocked`)
    await expect(admin.getByText(/runs under email:user@example\.com, which no longer covers GET \/v1\/services\/pairing\/incidents/)).toBeVisible()

    await editGrant(admin, async (dialog) => {
      await dialog.getByLabel('Path 1', { exact: true }).fill('/v1/services/**')
    })
    await expect(admin.getByText(/1 blocked query runs again\./)).toBeVisible()
    await visitor.reload()
    await expect(visitor.locator('#state')).toHaveText('3 incidents', { timeout: 15000 })
  })

  test('moving the source to another host asks for the token again before it can be saved', async ({ browser }) => {
    const admin = await signedIn(browser, 'admin@example.com')
    await admin.goto(`${baseURL}/admin/connectors/sources/${source}/connection`)
    const panel = admin.getByRole('tabpanel', { name: 'Connection' })
    await expect(panel.getByText('Set', { exact: true })).toBeVisible()
    await panel.getByLabel('Base address').fill('http://demo-mcp:8090')
    await expect(panel.getByText('The stored token is not kept: it would be sent somewhere else. Type it again.')).toBeVisible()
    await expect(panel.getByRole('button', { name: 'Save' })).toBeDisabled()
    // The server holds the same line: a save without the token is refused, and the token stays where it was.
    const list = await (await admin.request.get(`${baseURL}/api/v1/admin/connectors`)).json()
    const id = list.sources.find((s: { name: string }) => s.name === source).id
    const forced = await write(admin.request, 'PATCH', `/api/v1/admin/connectors/${id}`, { config: { baseUrl: 'http://demo-mcp:8090', auth: 'bearer', private: true } })
    expect(forced.status()).toBe(400)
    expect(await forced.text()).toMatch(/credential/i)
    await panel.getByLabel('Token', { exact: true }).fill('demo-api')
    await expect(panel.getByRole('button', { name: 'Save' })).toBeEnabled()
    await panel.getByRole('button', { name: 'Discard' }).click()
    await expect(panel.getByLabel('Base address')).toHaveValue('http://demo-api:8091')
  })

  test('the demo drop reads the demo API, when the stack installed it', async ({ browser }) => {
    const user = await signedIn(browser, 'user@example.com')
    const demo = await user.request.get(`${baseURL}/api/v1/drops/demo-status`)
    test.skip(demo.status() !== 200, 'this stack has no demo-status drop')
    await user.goto(dropURL('demo-status') + '/')
    await expect(user.getByRole('heading', { name: 'Service status' })).toBeVisible()
    await expect(user.locator('#services li')).toHaveCount(6)
    await expect(user.locator('#overall')).toContainText('2 of 6 services need attention')
    await expect(user.locator('#incidents li')).toHaveCount(3)
    await user.locator('#services button', { hasText: 'Catalogue' }).click()
    await expect(user.locator('#incidents li')).toHaveCount(1)
    await expect(user.locator('#incidents')).toContainText('INC-213')
  })
})
