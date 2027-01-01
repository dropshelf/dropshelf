import { execFileSync } from 'node:child_process'
import { join } from 'node:path'
import { expect, test, type Browser, type Page } from '@playwright/test'
import { login } from '../lib/auth'
import { baseURL } from '../lib/urls'
import { runId } from '../lib/zip'

// A source of a kind this build does not have, as a newer release would have written it during a
// rolling update. No route makes one, so the row goes into the stack's own database.
const source = `e2e-${runId}-vault`
const compose = join(__dirname, '../../../deploy/compose/docker-compose.yaml')

function psql(sql: string) {
  execFileSync('docker', ['compose', '-f', compose, 'exec', '-T', 'postgres', 'psql', '-U', 'dropshelf', '-d', 'dropshelf', '-v', 'ON_ERROR_STOP=1', '-c', sql], { stdio: 'pipe' })
}

async function signedIn(browser: Browser, email: string): Promise<Page> {
  const page = await (await browser.newContext()).newPage()
  await login(page, email)
  return page
}

test.describe('a source of a kind this build does not have', () => {
  test.describe.configure({ mode: 'serial' })

  test.beforeAll(() => {
    psql(`INSERT INTO connector_sources (id, name, kind, driver, config, cache_default_ms, cache_min_ms, timeout_ms, max_rows, max_bytes, max_concurrent, created_at, updated_at)
          VALUES ('E2E${runId.toUpperCase()}VAULT', '${source}', 'future', 'future', '{"x":1}', 60000, 1000, 1000, 100, 1048576, 4, now(), now())`)
  })

  test.afterAll(() => {
    psql(`DELETE FROM connector_sources WHERE name = '${source}'`)
  })

  test('an admin sees it by its kind, with nothing to edit', async ({ browser }) => {
    const admin = await signedIn(browser, 'admin@example.com')
    await admin.goto(`${baseURL}/admin/connectors`)
    const other = admin.getByRole('table', { name: 'Other sources' })
    const row = other.getByRole('row').filter({ hasText: source })
    await expect(row).toContainText('future')
    // The groups of the kinds this build knows still draw, and it is in neither.
    await expect(admin.getByRole('table', { name: 'Databases' }).getByRole('link', { name: source })).toHaveCount(0)

    await row.getByRole('link', { name: source }).click()
    await expect(admin.getByRole('heading', { name: source })).toBeVisible()
    await expect(admin.getByText('Nothing to set here')).toBeVisible()
    await expect(admin.getByRole('tablist')).toHaveCount(0)
    await expect(admin.getByRole('button', { name: `Check the queries on ${source} again` })).toHaveCount(0)
  })

  test('a member is not offered it, and the listing still answers', async ({ browser }) => {
    const user = await signedIn(browser, 'user@example.com')
    const res = await user.request.get(`${baseURL}/api/v1/connectors`)
    expect(res.status()).toBe(200)
    const names = ((await res.json()).sources as { name: string }[]).map((s) => s.name)
    expect(names).not.toContain(source)
    await user.goto(`${baseURL}/connections`)
    await expect(user.getByText(source)).toHaveCount(0)
    expect((await user.request.get(`${baseURL}/api/v1/connectors/${source}`)).status()).toBe(404)
  })
})
