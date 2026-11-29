import { spawnSync } from 'node:child_process'
import { cpSync, mkdtempSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { expect, test } from '@playwright/test'
import { login } from '../lib/auth'
import { deleteDropIfPresent, write } from '../lib/drops'
import { baseURL, dropURL } from '../lib/urls'
import { fixtureDir, runId } from '../lib/zip'

// Browser links (design 2026-11-29): an agent asks for a one-time link with the CLI and opens it in a
// browser that has never signed in. The browser reaches that one drop as the member, and nothing else.

const bin = join(__dirname, '../../../bin/dropshelf')

function cli(dir: string, tok: string, args: string[]) {
  const config = mkdtempSync(join(tmpdir(), 'dropshelf-config-'))
  const r = spawnSync(bin, args, {
    cwd: dir, encoding: 'utf8', timeout: 60_000,
    env: { ...process.env, DROPSHELF_URL: baseURL, DROPSHELF_TOKEN: tok, XDG_CONFIG_HOME: config, HOME: config },
  })
  expect(r.status, `${r.stdout}\n${r.stderr}`).toBe(0)
  return r.stdout ?? ''
}

test.describe.serial('browser links', () => {
  const slug = `e2e-${runId}-link`
  let tokenId = ''

  test.afterAll(async ({ browser }) => {
    await deleteDropIfPresent(browser, slug)
    if (tokenId) {
      const admin = await browser.newPage()
      await login(admin, 'admin@example.com')
      await write(admin.request, 'DELETE', `/api/v1/admin/tokens/${tokenId}`)
      await admin.close()
    }
  })

  test('a link opens its drop in a fresh browser, once, and nothing else', async ({ page, browser }) => {
    test.setTimeout(120_000)
    await login(page, 'admin@example.com')
    const minted = await write(page.request, 'POST', '/api/v1/tokens', { name: `e2e links ${runId}` })
    expect(minted.status(), await minted.text()).toBe(201)
    const { id, token } = await minted.json()
    tokenId = id

    const dir = mkdtempSync(join(tmpdir(), 'dropshelf-link-'))
    cpSync(fixtureDir, dir, { recursive: true })
    writeFileSync(join(dir, 'index.html'), '<!doctype html><title>First</title><h1>First</h1>')
    cli(dir, token, ['push', '--type', 'site', '--slug', slug, '--note', 'First version'])
    writeFileSync(join(dir, 'index.html'), '<!doctype html><title>Draft</title><h1>The draft</h1>')
    const pushed = cli(dir, token, ['push', '--note', 'A draft'])
    expect(pushed).toContain('dropshelf open --link --version 2')

    const link = cli(dir, token, ['open', '--link', '--version', '2']).trim()
    expect(link).toContain('/auth/link?code=odl_')

    // A browser that has never signed in.
    const agent = await browser.newContext()
    const tab = await agent.newPage()
    await tab.goto(link)
    await expect(tab.getByRole('heading', { name: 'The draft' })).toBeVisible()
    expect(new URL(tab.url()).hostname.startsWith(`v2--${slug}.`)).toBe(true)

    // The page's own calls work as the member, on the drop's live data.
    const saved = await tab.evaluate(async () => {
      const res = await fetch('/_dropshelf/db/notes', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ text: 'seen' }) })
      return res.status
    })
    expect(saved).toBe(201)
    const listed = await tab.evaluate(async () => (await (await fetch('/_dropshelf/db/notes')).json()).items.length)
    expect(listed).toBe(1)

    // The link works once.
    const again = await agent.newPage()
    await again.goto(link)
    await expect(again.getByText('This link has been used or has expired.')).toBeVisible()

    // Another drop and the dashboard both ask the browser to sign in.
    const other = await agent.newPage()
    await other.goto(`${dropURL('demo-welcome')}/`)
    await expect(other).toHaveURL(/\/dex\/|\/auth\/login/)
    const dash = await agent.request.get(`${baseURL}/api/v1/me`)
    expect(dash.status()).toBe(401)
    await agent.close()
  })
})
