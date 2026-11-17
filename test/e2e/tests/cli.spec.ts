import { spawnSync } from 'node:child_process'
import { cpSync, mkdtempSync, readFileSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { expect, test, type Page } from '@playwright/test'
import { login } from '../lib/auth'
import { versionRow, viewer } from '../lib/deploy'
import { deleteDropIfPresent, write } from '../lib/drops'
import { baseURL, dropURL } from '../lib/urls'
import { fixtureDir, runId } from '../lib/zip'

// The dropshelf CLI beside the dashboard (design 2026-11-11 sections 7 and 10): the binary make build
// writes, run against the stack this suite drives, with a personal access token per member.

const bin = join(__dirname, '../../../bin/dropshelf')

/** Every token this file mints, revoked when it ends. */
const minted: { id: string; token: string }[] = []

/** token mints a personal access token for the signed-in member of page. */
async function token(page: Page): Promise<string> {
  const res = await write(page.request, 'POST', '/api/v1/tokens', { name: `e2e cli ${runId}` })
  expect(res.status(), await res.text()).toBe(201)
  const got = await res.json()
  minted.push({ id: got.id, token: got.token })
  return got.token
}

/** folder is a copy of the fixture site with its title set, to push from. */
function folder(title: string): string {
  const dir = mkdtempSync(join(tmpdir(), 'dropshelf-cli-'))
  cpSync(fixtureDir, dir, { recursive: true })
  writeFileSync(join(dir, 'index.html'), `<!doctype html><title>${title}</title><h1>${title}</h1>`)
  return dir
}

type Run = { status: number; stdout: string; stderr: string }

/** cli runs the binary in dir with tok, its configuration in a throwaway directory. */
function cli(dir: string, tok: string, args: string[], input = ''): Run {
  const config = mkdtempSync(join(tmpdir(), 'dropshelf-config-'))
  const r = spawnSync(bin, args, {
    cwd: dir, input, encoding: 'utf8', timeout: 60_000,
    env: { ...process.env, DROPSHELF_URL: baseURL, DROPSHELF_TOKEN: tok, XDG_CONFIG_HOME: config, HOME: config },
  })
  return { status: r.status ?? -1, stdout: r.stdout ?? '', stderr: r.stderr ?? '' }
}

function ok(r: Run): Run {
  expect(r.status, `${r.stdout}\n${r.stderr}`).toBe(0)
  return r
}

test.describe.serial('the CLI', () => {
  const slug = `e2e-${runId}-cli`
  const pair = `e2e-${runId}-cli2`

  test.afterAll(async ({ browser, playwright }) => {
    await deleteDropIfPresent(browser, slug)
    await deleteDropIfPresent(browser, pair)
    // No minted token outlives the run: the admin revokes each, the member's included.
    const admin = await browser.newPage()
    await login(admin, 'admin@example.com')
    for (const t of minted) {
      const res = await write(admin.request, 'DELETE', `/api/v1/admin/tokens/${t.id}`)
      expect(res.status(), await res.text()).toBe(204)
    }
    await admin.close()
    const bare = await playwright.request.newContext()
    for (const t of minted) {
      const res = await bare.get(`${baseURL}/api/v1/drops`, { headers: { Authorization: `Bearer ${t.token}` } })
      expect(res.status(), `token ${t.id} still works`).toBe(401)
    }
    await bare.dispose()
  })

  test("an agent's loop with the CLI", async ({ page, browser }) => {
    test.setTimeout(180_000)
    await login(page, 'admin@example.com')
    const a = await token(page)
    const dir = folder('First title')

    // The first push creates the drop and goes live.
    ok(cli(dir, a, ['push', '--type', 'site', '--slug', slug, '--note', 'First version']))
    const first = await page.request.get(`${dropURL(slug)}/`)
    expect(await first.text()).toContain('First title')

    // A colleague comments on it.
    const other = await browser.newPage()
    await login(other, 'user@example.com')
    const comment = await write(other.request, 'POST', `/api/v1/drops/${slug}/comments`, { body: 'The title is wrong.', changeRequest: true })
    expect(comment.status(), await comment.text()).toBe(201)
    await other.close()

    // The agent keeps a note in the drop's database.
    ok(cli(dir, a, ['db', 'put', 'notes', 'n1'], JSON.stringify({ text: 'title fixed next' })))

    // One file changes; the push is a draft carrying its note.
    writeFileSync(join(dir, 'index.html'), '<!doctype html><title>Fixed title</title><h1>Fixed title</h1>')
    const pushed = ok(cli(dir, a, ['push', '--note', 'Fixed the title']))
    expect(pushed.stdout).toContain('is a draft')

    // The dashboard lists both versions and the note, which opens from its icon on the row, and the
    // draft's preview says it uses live data.
    await page.goto(`/drops/${slug}#versions`)
    const v = viewer(page, slug)
    await versionRow(v, 2).getByRole('button', { name: 'Note on v2' }).click()
    await expect(v.getByRole('note')).toContainText('Fixed the title')
    await page.keyboard.press('Escape')
    await expect(v.getByRole('note')).toHaveCount(0)
    await expect(versionRow(v, 1)).toContainText('Published')
    await versionRow(v, 2).getByRole('link', { name: 'Preview version v2' }).click()
    await expect(v.getByText("It uses this drop's live data and assets.")).toBeVisible()

    // publish makes the folder's draft live.
    ok(cli(dir, a, ['publish']))
    const live = await page.request.get(`${dropURL(slug)}/`)
    expect(await live.text()).toContain('Fixed title')
  })

  test('two writers', async ({ page, browser }) => {
    test.setTimeout(180_000)
    await login(page, 'admin@example.com')
    const a = await token(page)
    const dir = folder('Shared page')
    writeFileSync(join(dir, 'data.js'), 'window.data = 1')
    ok(cli(dir, a, ['push', '--type', 'site', '--slug', pair, '--note', 'First version']))
    const added = await write(page.request, 'POST', `/api/v1/drops/${pair}/people`, { email: 'user@example.com', role: 'editor' })
    expect(added.status(), await added.text()).toBe(201)

    // A has a draft of the page.
    writeFileSync(join(dir, 'index.html'), '<!doctype html><title>Shared page</title><h1>A was here</h1>')
    ok(cli(dir, a, ['push', '--note', "A's heading"]))

    // B publishes a change to another file meanwhile, from a folder of their own.
    const bPage = await browser.newPage()
    await login(bPage, 'user@example.com')
    const b = await token(bPage)
    const bDir = mkdtempSync(join(tmpdir(), 'dropshelf-cli-b-'))
    ok(cli(bDir, b, ['pull', '-d', pair]))
    writeFileSync(join(bDir, 'data.js'), 'window.data = 2')
    ok(cli(bDir, b, ['push', '--publish', '--note', "B's data"]))
    await bPage.close()

    // A's publish is refused, naming B; pull brings B's file in; then A publishes both.
    const refused = cli(dir, a, ['publish'])
    expect(refused.status, refused.stderr).toBe(4)
    expect(refused.stderr).toMatch(/by user|by User/)
    ok(cli(dir, a, ['pull']))
    expect(readFileSync(join(dir, 'data.js'), 'utf8')).toBe('window.data = 2')
    ok(cli(dir, a, ['push', '--publish', '--note', 'Both changes']))
    const page2 = await page.request.get(`${dropURL(pair)}/`)
    expect(await page2.text()).toContain('A was here')
    const data = await page.request.get(`${dropURL(pair)}/data.js`)
    expect(await data.text()).toBe('window.data = 2')
  })
})
