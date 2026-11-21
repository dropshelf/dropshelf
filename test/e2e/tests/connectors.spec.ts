import { mkdtempSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { expect, test, type Browser, type Page } from '@playwright/test'
import { login } from '../lib/auth'
import { createDrop, deleteDropIfPresent, write } from '../lib/drops'
import { baseURL, dropURL } from '../lib/urls'
import { runId, zipDir } from '../lib/zip'

// Named for this run, so a source or a drop left behind by an interrupted run is never the one a
// later run edits. A source a kept version reads cannot be deleted, so the source stays behind, with
// its run in its name; the drops are deleted.
const source = `e2e-${runId}-wh`
const salesSlug = `e2e-${runId}-sales-board`
const signupsSQL = 'SELECT channel, sum(signups) AS signups FROM marketing.daily_signups GROUP BY channel ORDER BY channel'

/** site is a drop that reads one query of the warehouse and writes how many rows came back, or the error. */
function site(sql = signupsSQL): Buffer {
  const page = `<!doctype html><meta charset="utf-8"><title>signups</title>
<p id="state">loading</p><ul id="rows"></ul>
<script type="module">
  import dropshelf from '/_dropshelf/dropshelf.js'
  const src = dropshelf.connect('${source}')
  try {
    const rows = (await src.run('signups')).objects()
    document.getElementById('rows').innerHTML = rows.map((r) => '<li>' + r.channel + '</li>').join('')
    document.getElementById('state').textContent = rows.length + ' rows'
  } catch (e) {
    document.getElementById('state').textContent = e.status + ' ' + (e.detail ?? e.message)
  }
</script>`
  const queries = `queries:
  signups:
    source: ${source}
    sql: |
      ${sql}
`
  return zipDir(mkdtempSync(join(tmpdir(), 'e2e-connectors-')), { 'index.html': page, '_dropshelf/queries.yaml': queries })
}

async function signedIn(browser: Browser, email: string): Promise<Page> {
  const page = await (await browser.newContext()).newPage()
  await login(page, email)
  return page
}

/** addGrant adds one person's grant on the source through the window of its Grants tab. */
async function addGrant(admin: Page, email: string, opts: { everything?: boolean; schema?: string }) {
  await admin.goto(`${baseURL}/admin/connectors/sources/${source}/grants?new`)
  const dialog = admin.getByRole('dialog', { name: 'Add grant' })
  await dialog.getByRole('combobox', { name: '2. Who' }).fill(email)
  await dialog.getByRole('option', { name: new RegExp(email.replaceAll('.', '\\.')) }).first().click()
  if (opts.everything) await dialog.getByRole('radio', { name: /^Everything/ }).check()
  if (opts.schema) await dialog.getByRole('checkbox', { name: opts.schema, exact: true }).click()
  await dialog.getByRole('button', { name: 'Add grant' }).click()
  await expect(admin.getByText(`Added a grant for ${email} on ${source}.`)).toBeVisible()
}

// An admin connects the warehouse and gives two people grants on it; one person's drop reads it at
// once, and a viewer with no grant of their own sees the rows the drop shows.
test.describe.serial('connectors', () => {
  test.afterAll(async ({ browser }) => {
    await deleteDropIfPresent(browser, salesSlug)
  })

  test('an admin connects the warehouse and gives two people grants', async ({ browser }) => {
    const admin = await signedIn(browser, 'admin@example.com')
    await admin.goto(`${baseURL}/admin/connectors/new`)
    const dialog = admin.getByRole('dialog', { name: 'Add database' })
    await dialog.getByLabel('Name').fill(source)
    await dialog.getByLabel('Host').fill('warehouse')
    await dialog.getByLabel('Database').fill('warehouse')
    await dialog.getByLabel('User').fill('dropshelf_reader')
    await dialog.getByLabel('SSL mode').selectOption('disable')
    await dialog.getByLabel('Password').fill('reader')
    await dialog.getByRole('button', { name: 'Test connection' }).click()
    await expect(dialog.getByText(/Connected as dropshelf_reader\. This role can read \d+ tables and views\./)).toBeVisible()
    await dialog.getByRole('button', { name: 'Add source' }).click()
    await expect(admin.getByText(`${source} was added.`)).toBeVisible()
    // The new source is a page, opened on its Grants tab; its credential is on Connection, and never shown.
    const tabs = admin.getByRole('tablist', { name: source })
    await expect(tabs.getByRole('tab', { name: 'Grants' })).toHaveAttribute('aria-selected', 'true')
    await tabs.getByRole('tab', { name: 'Connection' }).click()
    await expect(admin.getByRole('tabpanel', { name: 'Connection' }).getByText('Set', { exact: true })).toBeVisible()

    await addGrant(admin, 'user@example.com', { everything: true })
    await addGrant(admin, 'marketer@example.com', { schema: 'marketing' })
    const table = admin.getByRole('table', { name: 'Grants' })
    await expect(table.getByRole('button', { name: `marketer@example.com on ${source}` })).toBeVisible()
    await expect(table.getByRole('button', { name: `user@example.com on ${source}` })).toBeVisible()
  })

  test('a member with a grant deploys a drop that reads it, and a viewer sees the rows', async ({ browser }) => {
    const user = await signedIn(browser, 'user@example.com')
    await createDrop(user.request, salesSlug, site(), 'retention=1d')
    const viewer = await signedIn(browser, 'viewer@example.com')
    await viewer.goto(dropURL(salesSlug) + '/')
    await expect(viewer.locator('#state')).toHaveText(/^\d+ rows$/)
    await expect(viewer.locator('#rows li').first()).toBeVisible()
  })

  // A grant of the marketing schema reads a view there, and never the sales table behind it by name:
  // the view rule, checked against the real warehouse's catalog and plan.
  test('a grant admits a view, and not the table behind it by name', async ({ browser }) => {
    const marketer = await signedIn(browser, 'marketer@example.com')
    const run = (sql: string) => write(marketer.request, 'POST', `/api/v1/connectors/${source}/run`, { sql })
    const viaView = await run('SELECT region, revenue FROM marketing.region_totals ORDER BY region')
    expect(viaView.status(), await viaView.text()).toBe(200)
    const byName = await run('SELECT region, revenue FROM sales.revenue_by_region')
    expect(byName.status()).toBe(400)
    expect((await byName.json()).detail).toContain('only through a view')
    const outside = await run('SELECT * FROM sales.secret_costs')
    expect(outside.status()).toBe(400)
  })

  // Narrowing a grant re-checks every query under it at once: a live query the grant no longer
  // covers is blocked for visitors, and widening the grant again lets it run.
  test('narrowing a grant blocks what it no longer covers, and widening lifts it', async ({ browser }) => {
    const admin = await signedIn(browser, 'admin@example.com')
    const viewer = await signedIn(browser, 'viewer@example.com')
    const edit = async (choose: (dialog: import('@playwright/test').Locator) => Promise<void>) => {
      await admin.goto(`${baseURL}/admin/connectors/sources/${source}/grants`)
      await admin.getByRole('table', { name: 'Grants' }).getByRole('button', { name: `user@example.com on ${source}` }).click()
      const dialog = admin.getByRole('dialog', { name: 'Edit grant' })
      await choose(dialog)
      await dialog.getByRole('button', { name: 'Save' }).click()
      await expect(dialog).toBeHidden()
    }

    await edit(async (dialog) => {
      await dialog.getByRole('radio', { name: /^Chosen schemas and tables/ }).check()
      await dialog.getByRole('checkbox', { name: 'sales', exact: true }).click()
    })
    await expect(admin.getByRole('link', { name: '1 query was blocked' })).toBeVisible()
    await viewer.goto(dropURL(salesSlug) + '/')
    await expect(viewer.locator('#state')).toHaveText(/^403 .*blocked since its source's access changed/, { timeout: 15000 })

    await admin.goto(`${baseURL}/admin/connectors/sources/${source}/queries?state=blocked`)
    await expect(admin.getByText(/runs under email:user@example\.com, which no longer covers marketing\.daily_signups/)).toBeVisible()

    await edit(async (dialog) => {
      await dialog.getByRole('radio', { name: /^Everything/ }).check()
    })
    await expect(admin.getByText(/1 blocked query runs again\./)).toBeVisible()
    await viewer.reload()
    await expect(viewer.locator('#state')).toHaveText(/^\d+ rows$/, { timeout: 15000 })
  })
})
