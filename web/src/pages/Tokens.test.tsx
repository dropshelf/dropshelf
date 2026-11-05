import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test, vi } from 'vitest'
import Tokens from './Tokens'
import type { Instance, Token } from '../api/types'
import { dateFormat } from '../lib/retention'
import { renderApp } from '../test/render'

afterEach(() => vi.unstubAllGlobals())

const DAY = 24 * 60 * 60 * 1000
// Every date in these fixtures is counted from now, so a suite run next year asserts the same
// sentences a suite run today does.
const inDays = (n: number) => new Date(Date.now() + n * DAY).toISOString()

const instance: Instance = {
  version: 't',
  types: ['site'],
  authProvider: 'oidc',
  baseDomain: 'drop.example.com',
  retention: { default: '7d', presets: ['7d'], maxCustom: '365d', allowForever: true },
  limits: { maxZipBytes: 1, maxFiles: 1, maxFileBytes: 1, maxTotalBytes: 1, maxDropsPerUser: 0, maxLiveBytesPerUser: 0 },
  tokens: { defaultTTL: '90d', maxTTL: '180d' },
  deploy: { keepHistory: 5 },
  visibility: { allowPrivate: true },
  social: { maxCommentBytes: 4096 },
  profiles: { maxAvatarBytes: 2097152, maxBioBytes: 1024 },
  platform: { connectors: { enabled: false }, db: { enabled: false }, files: { enabled: false } },
  mcp: { url: 'https://drop.example.com/mcp', oauth: true },
  features: ['connectors'],
}
const existing: Token = { id: 'T1', name: 'ci', prefix: 'abcdefgh', createdAt: inDays(-7), lastUsedAt: null, expiresAt: inDays(60) }
const created = { id: 'T2', name: 'laptop', prefix: 'zzzzzzzz', createdAt: inDays(0), lastUsedAt: null, expiresAt: inDays(30), token: 'odp_zzzzzzzzSECRET' }

type Call = { method: string; url: string; body?: string }

/**
 * server is the whole token API for one test: the instance answer, the list, a create that adds to
 * the list and a revoke that removes from it, so the page's own invalidations are what put the new
 * row on screen rather than a second stub written to expect them.
 */
function server(opts: { instance?: Instance | 'pending'; tokens?: Token[]; revoke?: () => Response | undefined } = {}) {
  const calls: Call[] = []
  let tokens: Token[] = opts.tokens ?? [existing]
  const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = String(input)
    calls.push({ method: init?.method ?? 'GET', url, body: init?.body as string | undefined })
    if (url.endsWith('/api/v1/instance')) {
      // A request that never answers is how a test sees the page before the instance rules arrive.
      if (opts.instance === 'pending') return new Promise<Response>(() => {})
      return new Response(JSON.stringify(opts.instance ?? instance))
    }
    if (url.endsWith('/api/v1/tokens') && init?.method === 'POST') {
      const t = { ...created, name: (JSON.parse(init.body as string) as { name: string }).name }
      tokens = [t, ...tokens]
      return new Response(JSON.stringify(t), { status: 201 })
    }
    if (url.endsWith('/api/v1/tokens')) return new Response(JSON.stringify({ items: tokens }))
    if (url.includes('/api/v1/tokens/') && init?.method === 'DELETE') {
      const refused = opts.revoke?.()
      if (refused) return refused
      tokens = tokens.filter((t) => !url.endsWith(t.id))
      return new Response(null, { status: 204 })
    }
    return new Response(JSON.stringify({ title: 'Not found', status: 404 }), { status: 404 })
  })
  vi.stubGlobal('fetch', fetchMock)
  return calls
}

test('lists tokens, creates one showing the plaintext once, and revokes', async () => {
  const calls = server()
  const writeText = vi.fn(async () => {})
  vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText } })

  renderApp(<Tokens />)
  const row = await screen.findByRole('row', { name: /ci/ })
  expect(within(row).getByText('odp_abcdefgh')).toBeInTheDocument()
  expect(within(row).getByText('Never used')).toBeInTheDocument()

  await userEvent.type(screen.getByRole('textbox', { name: /name/i }), 'laptop')
  const expiry = screen.getByRole('combobox', { name: /expires/i })
  expect(expiry).toHaveValue('90d')
  expect(within(expiry).queryByRole('option', { name: /365/ })).not.toBeInTheDocument()
  await userEvent.selectOptions(expiry, '30d')
  await userEvent.click(screen.getByRole('button', { name: 'Create token' }))

  expect(await screen.findByText('odp_zzzzzzzzSECRET')).toBeInTheDocument()
  expect(screen.getByText(/shown once/i)).toBeInTheDocument()
  // The response's own expiresAt is what the reader got, silent cap included, so that is the date on
  // screen rather than one recomputed from the choice they made.
  expect(screen.getByText(`Expires ${dateFormat.format(new Date(created.expiresAt))}`)).toBeInTheDocument()

  await userEvent.click(screen.getByRole('button', { name: 'Copy token' }))
  expect(writeText).toHaveBeenCalledWith('odp_zzzzzzzzSECRET')
  expect(await screen.findByRole('button', { name: 'Copied' })).toBeInTheDocument()
  expect(calls).toContainEqual(expect.objectContaining({ method: 'POST', body: '{"name":"laptop","expiresIn":"30d"}' }))
  expect(await screen.findByRole('row', { name: /laptop/ })).toBeInTheDocument()
  // Shown once means shown once: dismissing it leaves no copy of the plaintext behind.
  await userEvent.click(screen.getByRole('button', { name: 'Done' }))
  expect(screen.queryByText('odp_zzzzzzzzSECRET')).not.toBeInTheDocument()

  // The row action and the confirming button are named apart, so the two clicks below can never be
  // the same button twice.
  await userEvent.click(within(screen.getByRole('row', { name: /ci/ })).getByRole('button', { name: 'Revoke token ci' }))
  await userEvent.click(await screen.findByRole('button', { name: 'Revoke ci' }))
  await vi.waitFor(() => expect(screen.queryByRole('row', { name: /ci/ })).not.toBeInTheDocument())
  expect(calls).toContainEqual(expect.objectContaining({ method: 'DELETE', url: expect.stringContaining('/api/v1/tokens/T1') }))
})

// The select falls back to the instance's default, so the default has to be one of the options. An
// instance configured with 14d would otherwise show 7 days and submit 14d.
test('offers the instance default even when it is none of the four choices', async () => {
  const calls = server({ instance: { ...instance, tokens: { defaultTTL: '14d', maxTTL: '365d' } } })
  renderApp(<Tokens />)
  const expiry = await screen.findByRole('combobox', { name: /expires/i })
  expect(expiry).toHaveValue('14d')
  expect(within(expiry).getByRole('option', { name: '14 days' })).toBeInTheDocument()
  // In order of length, the default among the four rather than appended after them.
  expect(within(expiry).getAllByRole('option').map((o) => o.textContent)).toEqual(['7 days', '14 days', '30 days', '90 days', '365 days'])

  await userEvent.type(screen.getByRole('textbox', { name: /name/i }), 'ci')
  await userEvent.click(screen.getByRole('button', { name: 'Create token' }))
  await vi.waitFor(() => expect(calls).toContainEqual(expect.objectContaining({ method: 'POST', body: '{"name":"ci","expiresIn":"14d"}' })))
})

// internal/config forces retention to a whole number of days and puts no such rule on a token TTL,
// so 732h is a ceiling an operator can set today and the instance answer carries it as a Go
// duration. The whole-day choices under it are ones this instance honours in full, so a ceiling this
// page cannot read as days is no reason to withhold them.
test('a ceiling in hours still offers the whole-day choices below it', async () => {
  server({ instance: { ...instance, tokens: { defaultTTL: '30d', maxTTL: '732h0m0s' } } })
  renderApp(<Tokens />)
  const expiry = await screen.findByRole('combobox', { name: /expires/i })
  expect(within(expiry).getAllByRole('option').map((o) => o.textContent)).toEqual(['7 days', '30 days'])
  expect(expiry).toHaveValue('30d')
})

// Half a day is a reasonable lifetime for a CI credential and the server accepts it, so it has to be
// named in words like every other choice and sorted where its length puts it, which is first. It
// reaches the page as "12h0m0s" and goes back to the server in the shape it arrived in.
test('a sub-day default is named in words and offered first', async () => {
  const calls = server({ instance: { ...instance, tokens: { defaultTTL: '12h0m0s', maxTTL: '365d' } } })
  renderApp(<Tokens />)
  const expiry = await screen.findByRole('combobox', { name: /expires/i })
  expect(within(expiry).getAllByRole('option').map((o) => o.textContent)).toEqual(['12 hours', '7 days', '30 days', '90 days', '365 days'])
  expect(expiry).toHaveValue('12h0m0s')

  await userEvent.type(screen.getByRole('textbox', { name: /name/i }), 'ci')
  await userEvent.click(screen.getByRole('button', { name: 'Create token' }))
  await vi.waitFor(() => expect(calls).toContainEqual(expect.objectContaining({ method: 'POST', body: '{"name":"ci","expiresIn":"12h0m0s"}' })))
})

// A ceiling under every choice still has to offer something, and the one lifetime such an instance
// certainly honours is the ceiling itself. Anything else would be capped without a word on screen.
test('an instance whose ceiling is under every choice offers the ceiling', async () => {
  server({ instance: { ...instance, tokens: { defaultTTL: '3d', maxTTL: '3d' } } })
  renderApp(<Tokens />)
  const expiry = await screen.findByRole('combobox', { name: /expires/i })
  expect(within(expiry).getAllByRole('option').map((o) => o.textContent)).toEqual(['3 days'])
  expect(expiry).toHaveValue('3d')
})

// The form's bounds come from the instance, so it is not put up before they arrive: a reader cannot
// be offered a lifetime this instance would silently cap. The shell already blocks on this answer,
// which makes it belt and braces rather than a state the dashboard reaches often.
test('the form waits for the instance rules', async () => {
  server({ instance: 'pending' })
  renderApp(<Tokens />)
  expect(await screen.findByRole('row', { name: /ci/ })).toBeInTheDocument()
  expect(screen.queryByRole('combobox')).not.toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Create token' })).not.toBeInTheDocument()
})

// A token whose date has passed must not read as one that is live, and the row keeps its Revoke:
// revoking an expired token is harmless and the server answers the same.
test('an expired token says so and can still be revoked', async () => {
  server({ tokens: [{ ...existing, expiresAt: inDays(-1), lastUsedAt: inDays(-2) }] })
  renderApp(<Tokens />)
  const row = await screen.findByRole('row', { name: /ci/ })
  expect(within(row).getByText('Expired')).toBeInTheDocument()
  expect(within(row).getByText('2 days ago')).toBeInTheDocument()
  expect(within(row).getByRole('button', { name: 'Revoke token ci' })).toBeInTheDocument()
})

// One close for Cancel, Escape and success, so a refusal cannot follow the dialog to the next token.
test('a refused revoke is shown inline and does not follow the dialog', async () => {
  let refuse = true
  server({
    tokens: [existing, { ...existing, id: 'T3', name: 'laptop' }],
    revoke: () => (refuse ? new Response(JSON.stringify({ title: 'Forbidden', status: 403, detail: 'Tokens are managed from a signed-in session, not with a token.' }), { status: 403 }) : undefined),
  })
  renderApp(<Tokens />)
  await userEvent.click(await screen.findByRole('button', { name: 'Revoke token ci' }))
  await userEvent.click(await screen.findByRole('button', { name: 'Revoke ci' }))
  expect(await screen.findByRole('alert')).toHaveTextContent('Tokens are managed from a signed-in session, not with a token.')

  await userEvent.click(screen.getByRole('button', { name: 'Cancel' }))
  await userEvent.click(screen.getByRole('button', { name: 'Revoke token laptop' }))
  expect(await screen.findByRole('button', { name: 'Revoke laptop' })).toBeInTheDocument()
  expect(screen.queryByRole('alert')).not.toBeInTheDocument()

  refuse = false
  await userEvent.click(screen.getByRole('button', { name: 'Revoke laptop' }))
  await vi.waitFor(() => expect(screen.queryByRole('row', { name: /laptop/ })).not.toBeInTheDocument())
})

test('a sign-in from an MCP client is one entry that renews, and revoking it signs the app out', async () => {
  const signIn: Token = {
    id: 'T9', name: 'Claude Code', prefix: 'rotating', createdAt: inDays(-3), lastUsedAt: inDays(0), expiresAt: new Date(Date.now() + 3600_000).toISOString(),
    oauth: { client: 'Claude Code', renewsUntil: inDays(362) },
  }
  server({ tokens: [signIn, existing] })
  renderApp(<Tokens />)
  const row = await screen.findByRole('row', { name: /Claude Code/ })
  expect(within(row).getByText('Signed in from the app')).toBeInTheDocument()
  expect(within(row).queryByText('odp_rotating')).not.toBeInTheDocument()
  expect(within(row).getByText(`Renews until ${dateFormat.format(new Date(signIn.oauth!.renewsUntil))}`)).toBeInTheDocument()

  await userEvent.click(within(row).getByRole('button', { name: 'Revoke token Claude Code' }))
  expect(await screen.findByText('Claude Code is signed out at once and has to sign in again to use dropshelf.')).toBeInTheDocument()
})
