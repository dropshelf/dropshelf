import { spawnSync } from 'node:child_process'
import { mkdirSync, mkdtempSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { expect, test, type Browser, type Page } from '@playwright/test'
import { login } from '../lib/auth'
import { online, viewer as viewerOf } from '../lib/deploy'
import { deleteDropIfPresent, write } from '../lib/drops'
import { baseURL, dropURL } from '../lib/urls'
import { runId, zipDir } from '../lib/zip'

// MCP sources from end to end, against the demo MCP server of the dex stack (the Compose service
// demo-mcp, where the token of user <name> is demo-<name>): an admin adds the server and chooses a
// tool, a member publishes a drop that calls it with no confirmation, and every visitor sees what
// their own connection returns once they connect.

const bin = join(__dirname, '../../../bin/dropshelf')
const source = `e2e-${runId}-mcp`
const slug = `e2e-${runId}-mcp-who`
const dashSlug = `e2e-${runId}-mcp-dash`
const minted: string[] = []

async function signedIn(browser: Browser, email: string): Promise<Page> {
  const page = await (await browser.newContext()).newPage()
  await login(page, email)
  return page
}

/** connect pastes a demo token for the source on the member's Connections page. */
async function connect(page: Page, token: string) {
  await page.goto(`${baseURL}/connections`)
  // Data sources is the default tab, and a server that signs each member in says so.
  await expect(page.locator(`tr[data-source="${source}"]`)).toContainText('Your own sign-in')
  await page.locator(`tr[data-source="${source}"]`).getByRole('button', { name: 'Connect' }).click()
  const dialog = page.getByRole('dialog', { name: `Connect to ${source}` })
  await dialog.getByLabel('Token').fill(token)
  await dialog.getByRole('button', { name: 'Connect' }).click()
  await expect(page.getByText(`Connected to ${source}.`)).toBeVisible()
}

/** folder is a drop whose page shows whose access answered its one call. */
function folder(): string {
  const dir = mkdtempSync(join(tmpdir(), 'e2e-mcp-'))
  writeFileSync(
    join(dir, 'index.html'),
    `<!doctype html><meta charset="utf-8"><title>who</title>
<p id="state">loading</p>
<script type="module">
  import dropshelf from '/_dropshelf/dropshelf.js'
  const state = document.getElementById('state')
  try {
    const r = await dropshelf.connect('${source}').run('me')
    state.textContent = r.result.subject + ' via ' + r.access
  } catch (e) {
    state.textContent = (e.code ?? e.status) + ' ' + (e.detail ?? e.message)
  }
</script>`,
  )
  mkdirSync(join(dir, '_dropshelf'))
  writeFileSync(join(dir, '_dropshelf', 'queries.yaml'), `queries:\n  me: { source: ${source}, tool: whoami }\n`)
  return dir
}

function cli(dir: string, tok: string, args: string[]) {
  const config = mkdtempSync(join(tmpdir(), 'dropshelf-config-'))
  const r = spawnSync(bin, args, {
    cwd: dir, encoding: 'utf8', timeout: 60_000,
    env: { ...process.env, DROPSHELF_URL: baseURL, DROPSHELF_TOKEN: tok, XDG_CONFIG_HOME: config, HOME: config },
  })
  return { status: r.status ?? -1, out: `${r.stdout ?? ''}\n${r.stderr ?? ''}` }
}

test.describe.serial('MCP sources', () => {
  test.afterAll(async ({ browser }) => {
    await deleteDropIfPresent(browser, slug)
    await deleteDropIfPresent(browser, dashSlug)
    const admin = await signedIn(browser, 'admin@example.com')
    for (const id of minted) await write(admin.request, 'DELETE', `/api/v1/admin/tokens/${id}`)
    await admin.close()
  })

  test('an admin adds the server, connects, and chooses the tools drops may call', async ({ browser }) => {
    const admin = await signedIn(browser, 'admin@example.com')
    await admin.goto(`${baseURL}/admin/connectors/new-mcp`)
    const add = admin.getByRole('dialog', { name: 'Add MCP server' })
    await add.getByLabel('Name').fill(source)
    await add.getByLabel('Address').fill('http://demo-mcp:8090/mcp')
    // The server is asked what it is: it answers, and describes no sign-in, so members paste a token.
    const check = add.getByRole('list', { name: 'Server check' })
    await expect(check.locator('li[data-step="connect"]')).toHaveAttribute('data-state', 'ok')
    await expect(check.locator('li[data-step="signin"]')).toHaveAttribute('data-state', 'none')
    await add.getByRole('button', { name: 'Add source' }).click()

    // The new server is a page, opened on its Tools tab. The source is ready as it is: drops may
    // call every tool that says it only reads.
    await expect(admin.getByRole('heading', { name: source })).toBeVisible()
    await expect(admin.getByRole('tablist', { name: source }).getByRole('tab', { name: 'Tools' })).toHaveAttribute('aria-selected', 'true')
    const editor = admin.getByRole('tabpanel', { name: 'Tools' })
    await expect(editor.getByRole('radio', { name: 'Read-only tools' })).toBeChecked()
    await expect(editor.getByRole('list', { name: 'Tools' })).toHaveCount(0)

    // An admin who wants a shorter list chooses it, which needs their own connection to read it:
    // connecting comes back to the Tools tab with that choice made.
    await editor.getByRole('radio', { name: 'Chosen tools' }).check()
    await editor.getByRole('link', { name: 'Connect and load tools' }).click()
    const token = admin.getByRole('dialog', { name: `Connect to ${source}` })
    await token.getByLabel('Token').fill('demo-admin')
    await token.getByRole('button', { name: 'Connect' }).click()

    const tools = editor.getByRole('list', { name: 'Tools' })
    await expect(tools.locator('li[data-tool="whoami"]')).toBeVisible()
    // A tool that does not say it only reads is shown and cannot be chosen.
    await expect(tools.locator('li[data-tool="create_note"]').getByRole('checkbox')).toBeDisabled()
    await tools.locator('li[data-tool="whoami"]').getByRole('checkbox').click()
    await editor.getByRole('button', { name: 'Save' }).click()
    // Save stays on the source's page, which says so.
    await expect(admin.getByText('Saved.', { exact: true })).toBeVisible()
    await expect(admin.getByRole('heading', { name: source })).toBeVisible()
  })

  test('a source that takes every read-only tool does not run one that writes', async ({ browser }) => {
    const admin = await signedIn(browser, 'admin@example.com')
    const any = `${source}-any`
    await admin.goto(`${baseURL}/admin/connectors/new-mcp`)
    const add = admin.getByRole('dialog', { name: 'Add MCP server' })
    await add.getByLabel('Name').fill(any)
    await add.getByLabel('Address').fill('http://demo-mcp:8090/mcp')
    await expect(add.getByText('Drops may call every tool that says it only reads')).toBeVisible()
    await add.getByRole('button', { name: 'Add source' }).click()
    await expect(admin.getByRole('heading', { name: any })).toBeVisible()

    await admin.goto(`${baseURL}/connections`)
    await admin.locator(`tr[data-source="${any}"]`).getByRole('button', { name: 'Connect' }).click()
    const token = admin.getByRole('dialog', { name: `Connect to ${any}` })
    await token.getByLabel('Token').fill('demo-admin')
    await token.getByRole('button', { name: 'Connect' }).click()
    await expect(admin.getByText(`Connected to ${any}.`)).toBeVisible()
    // Nobody ticked anything: the tool's own word decides.
    const run = (tool: string) => write(admin.request, 'POST', `/api/v1/connectors/${any}/run`, { tool, args: {} })
    const reads = await run('whoami')
    expect(reads.status(), await reads.text()).toBe(200)
    const writes = await run('create_note')
    expect(writes.status()).not.toBe(200)
    expect(await writes.text()).toContain('only reads')

    // An admin who chooses All tools lets a drop call a tool that writes, and is told so.
    await admin.goto(`${baseURL}/admin/connectors/sources/${any}`)
    const editor = admin.getByRole('tabpanel', { name: 'Tools' })
    await editor.getByRole('radio', { name: 'All tools' }).check()
    await expect(editor.getByText('Includes tools that write.')).toBeVisible()
    await editor.getByRole('button', { name: 'Save' }).click()
    await expect(admin.getByText('Saved.', { exact: true })).toBeVisible()
    const now = await run('create_note')
    expect(await now.text()).not.toContain('only reads')
    expect(now.status(), await now.text()).toBe(200)
  })

  test('an address where nothing answers is said to be so, and can still be added by hand', async ({ browser }) => {
    const admin = await signedIn(browser, 'admin@example.com')
    await admin.goto(`${baseURL}/admin/connectors/new-mcp`)
    const add = admin.getByRole('dialog', { name: 'Add MCP server' })
    await add.getByLabel('Name').fill(`${source}-typo`)
    await add.getByLabel('Address').fill('http://demo-mcp:8090/nothing-here')
    await expect(add.getByRole('alert')).toContainText('No MCP server answered at this address')
    await expect(add.getByRole('button', { name: 'Add source' })).toHaveCount(0)
    await add.getByRole('button', { name: 'Continue anyway' }).click()
    await expect(add.getByLabel('How members sign in')).toBeVisible()
    // By hand, the check steps aside for the fields.
    await expect(add.getByRole('list', { name: 'Server check' })).toHaveCount(0)
    await add.getByRole('button', { name: 'Cancel' }).click()
  })

  test('a member publishes a drop that calls the server, with no connection and no question', async ({ browser }) => {
    const user = await signedIn(browser, 'user@example.com')
    const res = await write(user.request, 'POST', '/api/v1/tokens', { name: `e2e mcp ${runId}` })
    expect(res.status(), await res.text()).toBe(201)
    const pat = await res.json()
    minted.push(pat.id)
    const sent = cli(folder(), pat.token, ['push', '--type', 'site', '--slug', slug, '--note', 'first', '--publish'])
    expect(sent.status, sent.out).toBe(0)
  })

  test('the dashboard publishes a drop with calls without asking whose access', async ({ browser }) => {
    const user = await signedIn(browser, 'user@example.com')
    const zip = zipDir(mkdtempSync(join(tmpdir(), 'e2e-mcp-dash-')), {
      'index.html': '<!doctype html><title>dash</title><p>dash</p>',
      '_dropshelf/queries.yaml': `queries:\n  me: { source: ${source}, tool: whoami }\n`,
    })
    await user.getByTestId('zip-input').setInputFiles({ name: 'site.zip', mimeType: 'application/zip', buffer: zip })
    const dialog = user.getByRole('dialog', { name: 'New drop' })
    await dialog.getByRole('textbox', { name: 'Address' }).fill(dashSlug)
    await expect(dialog.getByText('Available', { exact: true })).toBeVisible()
    await dialog.getByRole('button', { name: 'Publish', exact: true }).click()
    await expect(online(user, dashSlug)).toHaveCount(1, { timeout: 60_000 })
  })

  test('a visitor who is not connected is asked to connect, then sees what their own access returns', async ({ browser }) => {
    const visitor = await signedIn(browser, 'viewer@example.com')
    await visitor.goto(dropURL(slug) + '/')
    await expect(visitor.locator('#state')).toContainText('connect_required')

    await visitor.goto(`${baseURL}/drops/${slug}`)
    await viewerOf(visitor, slug).getByRole('button', { name: 'Data' }).click()
    await expect(visitor.getByRole('menuitem', { name: `${source}, Connect` })).toBeVisible()
    await connect(visitor, 'demo-viewer')
    await visitor.goto(dropURL(slug) + '/')
    await expect(visitor.locator('#state')).toHaveText('viewer via viewer')
  })

  test('each member sees their own data, and one disconnecting changes nothing for another', async ({ browser }) => {
    const user = await signedIn(browser, 'user@example.com')
    await connect(user, 'demo-user')
    await user.goto(dropURL(slug) + '/')
    await expect(user.locator('#state')).toHaveText('user via viewer')

    await user.goto(`${baseURL}/connections`)
    await user.locator(`tr[data-source="${source}"]`).getByRole('button', { name: 'Disconnect' }).click()
    await expect(user.locator(`tr[data-source="${source}"]`)).toContainText('Not connected')
    await user.goto(dropURL(slug) + '/')
    await expect(user.locator('#state')).toContainText('connect_required')

    const visitor = await signedIn(browser, 'viewer@example.com')
    await visitor.goto(dropURL(slug) + '/')
    await expect(visitor.locator('#state')).toHaveText('viewer via viewer')
  })
})
