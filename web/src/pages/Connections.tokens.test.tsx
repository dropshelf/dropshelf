import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useQueryClient, type QueryClient } from '@tanstack/react-query'
import { useEffect } from 'react'
import { afterEach, expect, test, vi } from 'vitest'
import Connections from './Connections'
import { OpenConnect } from '../components/connect/openConnect'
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
  baseURL: 'https://drop.example.com',
  types: ['site'],
  authProvider: 'oidc',
  baseDomain: 'drop.example.com',
  retention: { default: '7d', presets: ['7d'], maxCustom: '365d', allowForever: true },
  limits: { maxZipBytes: 1, maxFiles: 1, maxFileBytes: 1, maxTotalBytes: 1, maxDropsPerUser: 0, maxLiveBytesPerUser: 0 },
  tokens: { defaultTTL: '90d', maxTTL: '180d' },
  deploy: { keepHistory: 5, keepDrafts: 5 },
  visibility: { allowPrivate: true },
  social: { maxCommentBytes: 4096 },
  profiles: { maxAvatarBytes: 2097152, maxBioBytes: 1024 },
  platform: { connectors: { enabled: false }, db: { enabled: false }, assets: { enabled: false } },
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
function server(opts: { instance?: Instance | 'pending'; tokens?: Token[]; list?: () => Response | Promise<Response> | undefined; create?: () => Response | undefined; revoke?: () => Response | undefined } = {}) {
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
      const refused = opts.create?.()
      if (refused) return refused
      const t = { ...created, name: (JSON.parse(init.body as string) as { name: string }).name }
      tokens = [t, ...tokens]
      return new Response(JSON.stringify(t), { status: 201 })
    }
    if (url.endsWith('/api/v1/tokens')) return opts.list?.() ?? new Response(JSON.stringify({ items: tokens }))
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

/** The lifetime tiles, in the order they are offered. */
const tiles = () => screen.getAllByRole('radio').map((r) => r.closest('label')?.textContent)

/** openPanel opens Create token's panel, which is where the form lives. */
async function openPanel() {
  await userEvent.click(await screen.findByRole('button', { name: 'Create token' }))
  return screen.findByRole('textbox', { name: 'Name' })
}

test('lists tokens, creates one showing the plaintext once, and revokes', async () => {
  const calls = server()
  const writeText = vi.fn(async () => {})
  vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText } })

  renderApp(<Connections />)
  expect(screen.getByRole('heading', { level: 1, name: 'Connections' })).toBeInTheDocument()
  const row = await screen.findByRole('row', { name: 'ci' })
  expect(within(row).getByText('odp_abcdefgh')).toBeInTheDocument()
  expect(within(row).getAllByText('Never used').length).toBeGreaterThan(0)

  // The form is behind Create token, and focus lands in it.
  expect(screen.queryByRole('textbox', { name: 'Name' })).not.toBeInTheDocument()
  const field = await openPanel()
  expect(field).toHaveFocus()
  await userEvent.type(field, 'laptop')
  expect(screen.getByRole('radio', { name: '90 days' })).toBeChecked()
  expect(screen.queryByRole('radio', { name: /365/ })).not.toBeInTheDocument()
  // The ceiling in words, so a missing lifetime is explained.
  expect(screen.getByText('Every token expires. This instance allows up to 180 days.')).toBeInTheDocument()
  await userEvent.click(screen.getByRole('radio', { name: '30 days' }))
  await userEvent.click(screen.getByRole('button', { name: 'Create token' }))

  expect(await screen.findByText('odp_zzzzzzzzSECRET')).toBeInTheDocument()
  expect(screen.getByText(/can't show it again/i)).toBeInTheDocument()
  // The moment is announced and the secret is not: the live region says what to do, and the
  // plaintext sits outside every live region.
  expect(screen.getAllByRole('status').map((s) => s.textContent)).toContain('Token laptop created. It is shown once, so copy it now.')
  expect(screen.getByText('odp_zzzzzzzzSECRET').closest('[aria-live], [role=status], [role=alert]')).toBeNull()
  // Copy token is the primary button, and it has the focus.
  const copy = screen.getByRole('button', { name: 'Copy token' })
  expect(copy).toHaveFocus()
  expect(copy).toHaveClass('bg-accent')
  // The response's own expiresAt is what the reader got, silent cap included, so that is the date on
  // screen rather than one recomputed from the choice they made.
  expect(screen.getByText(`Expires ${dateFormat.format(new Date(created.expiresAt))}.`, { exact: false })).toBeInTheDocument()

  await userEvent.click(copy)
  expect(writeText).toHaveBeenCalledWith('odp_zzzzzzzzSECRET')
  expect(await screen.findByRole('button', { name: 'Copied' })).toBeInTheDocument()
  expect(calls).toContainEqual(expect.objectContaining({ method: 'POST', body: '{"name":"laptop","expiresIn":"30d"}' }))
  const newRow = await screen.findByRole('row', { name: 'laptop' })
  expect(within(newRow).getByText('New')).toBeInTheDocument()
  // Copied, so Close closes at once, and shown once means shown once: no copy of the plaintext stays.
  await userEvent.click(screen.getByRole('button', { name: 'Close' }))
  expect(screen.queryByText('odp_zzzzzzzzSECRET')).not.toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Create token' })).toHaveFocus()

  // The row action and the confirming button are named apart, so the two clicks below can never be
  // the same button twice. The dialog repeats the prefix so the right token is confirmed.
  await userEvent.click(within(screen.getByRole('row', { name: 'ci' })).getByRole('button', { name: 'Revoke token ci' }))
  const dialog = await screen.findByRole('dialog')
  expect(within(dialog).getByText('odp_abcdefgh')).toBeInTheDocument()
  await userEvent.click(within(dialog).getByRole('button', { name: 'Revoke ci' }))
  await vi.waitFor(() => expect(screen.queryByRole('row', { name: 'ci' })).not.toBeInTheDocument())
  expect(calls).toContainEqual(expect.objectContaining({ method: 'DELETE', url: expect.stringContaining('/api/v1/tokens/T1') }))
  expect(screen.getByText('ci was revoked.')).toBeInTheDocument()
})

// Shown once means kept nowhere after Close: not on the page and not in the mutation's cached answer.
test('Close lets go of the secret everywhere, the query cache included', async () => {
  server()
  let client: QueryClient | undefined
  function Probe() {
    const c = useQueryClient()
    useEffect(() => {
      client = c
    }, [c])
    return null
  }
  renderApp(
    <>
      <Connections />
      <Probe />
    </>,
  )
  const cached = () => JSON.stringify((client?.getMutationCache().getAll() ?? []).map((m) => m.state.data))
  await userEvent.type(await openPanel(), 'laptop')
  await userEvent.click(screen.getByRole('button', { name: 'Create token' }))
  await screen.findByText('odp_zzzzzzzzSECRET')
  expect(cached()).toContain('odp_zzzzzzzzSECRET')

  await userEvent.click(screen.getByRole('button', { name: 'Close' }))
  await userEvent.click(screen.getByRole('button', { name: 'Close anyway' }))
  expect(screen.queryByText('odp_zzzzzzzzSECRET')).not.toBeInTheDocument()
  await vi.waitFor(() => expect(cached()).not.toContain('odp_zzzzzzzzSECRET'))
})

// Close before any copy asks once, in place, with the token still on screen.
test('Close asks once when the token was not copied', async () => {
  server()
  renderApp(<Connections />)
  await userEvent.type(await openPanel(), 'laptop')
  await userEvent.click(screen.getByRole('button', { name: 'Create token' }))
  await screen.findByText('odp_zzzzzzzzSECRET')

  await userEvent.click(screen.getByRole('button', { name: 'Close' }))
  expect(screen.getByRole('alert')).toHaveTextContent("You haven't copied this token. Once closed, it can't be shown again.")
  expect(screen.getByText('odp_zzzzzzzzSECRET')).toBeInTheDocument()
  expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Cancel' })).toHaveFocus()

  // Cancel keeps the token and goes back to Copy token.
  await userEvent.click(screen.getByRole('button', { name: 'Cancel' }))
  expect(screen.queryByRole('alert')).not.toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Copy token' })).toHaveFocus()

  await userEvent.click(screen.getByRole('button', { name: 'Close' }))
  await userEvent.click(screen.getByRole('button', { name: 'Close anyway' }))
  expect(screen.queryByText('odp_zzzzzzzzSECRET')).not.toBeInTheDocument()
})

// Create token is never disabled; an empty name is explained instead of refused silently.
test('an empty name is explained, and a name in use is a hint and not a refusal', async () => {
  const calls = server()
  renderApp(<Connections />)
  const field = await openPanel()
  await userEvent.click(screen.getByRole('button', { name: 'Create token' }))
  expect(screen.getByText('Give the token a name, such as ci or laptop.')).toBeInTheDocument()
  expect(field).toHaveAttribute('aria-invalid', 'true')
  expect(field).toHaveFocus()
  expect(calls.some((c) => c.method === 'POST')).toBe(false)

  await userEvent.type(field, 'CI')
  expect(screen.queryByText('Give the token a name, such as ci or laptop.')).not.toBeInTheDocument()
  expect(screen.getByText('You already have a token called ci. A different name helps tell them apart.')).toBeInTheDocument()
  await userEvent.click(screen.getByRole('button', { name: 'Create token' }))
  await vi.waitFor(() => expect(calls).toContainEqual(expect.objectContaining({ method: 'POST', body: '{"name":"CI","expiresIn":"90d"}' })))
})

test('Cancel closes the panel and gives the focus back to Create token', async () => {
  server()
  renderApp(<Connections />)
  await userEvent.type(await openPanel(), 'half typed')
  await userEvent.click(screen.getByRole('button', { name: 'Cancel' }))
  expect(screen.queryByRole('textbox', { name: 'Name' })).not.toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Create token' })).toHaveFocus()
  // A reopened panel starts empty.
  expect(await openPanel()).toHaveValue('')
})

test('a refused create says so in the panel', async () => {
  server({ create: () => new Response(JSON.stringify({ title: 'Bad Request', status: 400, detail: 'expiresIn is not a duration.' }), { status: 400 }) })
  renderApp(<Connections />)
  await userEvent.type(await openPanel(), 'ci')
  await userEvent.click(screen.getByRole('button', { name: 'Create token' }))
  expect(await screen.findByRole('alert')).toHaveTextContent('The token was not created. expiresIn is not a duration.')
  expect(screen.getByRole('textbox', { name: 'Name' })).toHaveValue('ci')
})

// The tiles start on the instance's default, so the default has to be one of them. An instance
// configured with 14d would otherwise show no lifetime chosen and submit 14d.
test('offers the instance default even when it is none of the four choices', async () => {
  const calls = server({ instance: { ...instance, tokens: { defaultTTL: '14d', maxTTL: '365d' } } })
  renderApp(<Connections />)
  await openPanel()
  expect(screen.getByRole('radio', { name: '14 days' })).toBeChecked()
  // In order of length, the default among the four rather than appended after them.
  expect(tiles()).toEqual(['7 days', '14 days', '30 days', '90 days', '365 days'])

  await userEvent.type(screen.getByRole('textbox', { name: 'Name' }), 'ci')
  await userEvent.click(screen.getByRole('button', { name: 'Create token' }))
  await vi.waitFor(() => expect(calls).toContainEqual(expect.objectContaining({ method: 'POST', body: '{"name":"ci","expiresIn":"14d"}' })))
})

// internal/config forces retention to a whole number of days and puts no such rule on a token TTL,
// so 732h is a ceiling an operator can set today and the instance answer carries it as a Go
// duration. The whole-day choices under it are ones this instance honours in full, so a ceiling this
// page cannot read as days is no reason to withhold them.
test('a ceiling in hours still offers the whole-day choices below it', async () => {
  server({ instance: { ...instance, tokens: { defaultTTL: '30d', maxTTL: '732h0m0s' } } })
  renderApp(<Connections />)
  await openPanel()
  expect(tiles()).toEqual(['7 days', '30 days'])
  expect(screen.getByRole('radio', { name: '30 days' })).toBeChecked()
})

// Half a day is a reasonable lifetime for a CI credential and the server accepts it, so it has to be
// named in words like every other choice and sorted where its length puts it, which is first. It
// reaches the page as "12h0m0s" and goes back to the server in the shape it arrived in.
test('a sub-day default is named in words and offered first', async () => {
  const calls = server({ instance: { ...instance, tokens: { defaultTTL: '12h0m0s', maxTTL: '365d' } } })
  renderApp(<Connections />)
  await openPanel()
  expect(tiles()).toEqual(['12 hours', '7 days', '30 days', '90 days', '365 days'])
  expect(screen.getByRole('radio', { name: '12 hours' })).toBeChecked()

  await userEvent.type(screen.getByRole('textbox', { name: 'Name' }), 'ci')
  await userEvent.click(screen.getByRole('button', { name: 'Create token' }))
  await vi.waitFor(() => expect(calls).toContainEqual(expect.objectContaining({ method: 'POST', body: '{"name":"ci","expiresIn":"12h0m0s"}' })))
})

// A ceiling under every choice still has to offer something, and the one lifetime such an instance
// certainly honours is the ceiling itself. Anything else would be capped without a word on screen.
test('an instance whose ceiling is under every choice offers the ceiling', async () => {
  server({ instance: { ...instance, tokens: { defaultTTL: '3d', maxTTL: '3d' } } })
  renderApp(<Connections />)
  await openPanel()
  expect(tiles()).toEqual(['3 days'])
  expect(screen.getByRole('radio', { name: '3 days' })).toBeChecked()
})

// The form's bounds come from the instance, so nothing offers to create a token before they arrive:
// a reader cannot be offered a lifetime this instance would silently cap. The shell already blocks
// on this answer, which makes it belt and braces rather than a state the dashboard reaches often.
test('Create token waits for the instance rules', async () => {
  server({ instance: 'pending' })
  renderApp(<Connections />, { route: '/connections/tokens' })
  expect(await screen.findByRole('row', { name: 'ci' })).toBeInTheDocument()
  expect(screen.queryByRole('radio')).not.toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Create token' })).not.toBeInTheDocument()
})

// A token whose date has passed must not read as one that is live, and the row keeps its Revoke:
// revoking an expired token is harmless and the server answers the same.
test('an expired token says so and can still be revoked', async () => {
  server({ tokens: [{ ...existing, expiresAt: inDays(-1), lastUsedAt: inDays(-2) }] })
  renderApp(<Connections />)
  const row = await screen.findByRole('row', { name: 'ci' })
  expect(within(row).getAllByText('Expired').length).toBeGreaterThan(0)
  expect(within(row).getAllByText(/2 days ago/).length).toBeGreaterThan(0)
  expect(within(row).getByRole('button', { name: 'Revoke token ci' })).toBeInTheDocument()
})

// One close for Cancel, Escape and success, so a refusal cannot follow the dialog to the next token.
test('a refused revoke is shown inline, says the token still works, and does not follow the dialog', async () => {
  let refuse = true
  server({
    tokens: [existing, { ...existing, id: 'T3', name: 'laptop' }],
    revoke: () => (refuse ? new Response(JSON.stringify({ title: 'Forbidden', status: 403, detail: 'Tokens are managed from a signed-in session, not with a token.' }), { status: 403 }) : undefined),
  })
  renderApp(<Connections />)
  await userEvent.click(await screen.findByRole('button', { name: 'Revoke token ci' }))
  await userEvent.click(await screen.findByRole('button', { name: 'Revoke ci' }))
  const alert = await screen.findByRole('alert')
  expect(alert).toHaveTextContent('ci was not revoked, so it still works.')
  expect(alert).toHaveTextContent('Tokens are managed from a signed-in session, not with a token.')

  await userEvent.click(screen.getByRole('button', { name: 'Cancel' }))
  await userEvent.click(screen.getByRole('button', { name: 'Revoke token laptop' }))
  expect(await screen.findByRole('button', { name: 'Revoke laptop' })).toBeInTheDocument()
  expect(screen.queryByRole('alert')).not.toBeInTheDocument()

  refuse = false
  await userEvent.click(screen.getByRole('button', { name: 'Revoke laptop' }))
  await vi.waitFor(() => expect(screen.queryByRole('row', { name: 'laptop' })).not.toBeInTheDocument())
})

// After a revoke the focus moves to the row that took its place, and to the heading when the list
// is gone, never to the top of the document.
test('after a revoke the focus moves to the next row', async () => {
  server({ tokens: [existing, { ...existing, id: 'T3', name: 'laptop' }] })
  renderApp(<Connections />)
  await userEvent.click(await screen.findByRole('button', { name: 'Revoke token ci' }))
  await userEvent.click(await screen.findByRole('button', { name: 'Revoke ci' }))
  await vi.waitFor(() => expect(screen.getByRole('button', { name: 'Revoke token laptop' })).toHaveFocus())

  await userEvent.click(screen.getByRole('button', { name: 'Revoke token laptop' }))
  await userEvent.click(await screen.findByRole('button', { name: 'Revoke laptop' }))
  await vi.waitFor(() => expect(screen.getByRole('heading', { level: 1, name: 'Connections' })).toHaveFocus())
  expect(screen.getByText('No tokens yet.')).toBeInTheDocument()
})

// A 404 is a token that is already gone: the goal is met, so it is no error.
test('revoking a token that is already gone says so without an error', async () => {
  server({ revoke: () => new Response(JSON.stringify({ title: 'Not found', status: 404 }), { status: 404 }) })
  renderApp(<Connections />)
  await userEvent.click(await screen.findByRole('button', { name: 'Revoke token ci' }))
  await userEvent.click(await screen.findByRole('button', { name: 'Revoke ci' }))
  expect(await screen.findByText('ci was already revoked.')).toBeInTheDocument()
  expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  expect(screen.queryByRole('alert')).not.toBeInTheDocument()
})

test('a sign-in from an MCP client is listed apart, renews, and its button signs the app out', async () => {
  const signIn: Token = {
    id: 'T9', name: 'Claude Code', prefix: 'rotating', createdAt: inDays(-3), lastUsedAt: inDays(0), expiresAt: new Date(Date.now() + 3600_000).toISOString(),
    oauth: { client: 'Claude Code', renewsUntil: inDays(362) },
  }
  const calls = server({ tokens: [signIn, existing] })
  renderApp(<Connections />)
  const apps = await screen.findByRole('table', { name: 'Signed-in apps, 1' })
  const own = screen.getByRole('table', { name: 'Tokens, 1' })
  expect(within(own).queryByRole('row', { name: 'Claude Code' })).not.toBeInTheDocument()
  const row = within(apps).getByRole('row', { name: 'Claude Code' })
  expect(within(row).queryByText('odp_rotating')).not.toBeInTheDocument()
  const until = new Intl.DateTimeFormat('en-GB', { day: 'numeric', month: 'short', year: 'numeric' }).format(new Date(signIn.oauth!.renewsUntil))
  expect(within(row).getByText(`Signed in until ${until}`)).toBeInTheDocument()

  await userEvent.click(within(row).getByRole('button', { name: 'Sign out Claude Code' }))
  expect(await screen.findByText('Claude Code is signed out at once and has to sign in again to use dropshelf.')).toBeInTheDocument()
  await userEvent.click(screen.getByRole('button', { name: 'Sign out Claude Code' }))
  expect(await screen.findByText('Claude Code was signed out.')).toBeInTheDocument()
  expect(calls).toContainEqual(expect.objectContaining({ method: 'DELETE', url: expect.stringContaining('/api/v1/tokens/T9') }))
  expect(screen.getByText('No apps are signed in.')).toBeInTheDocument()
})

// The pointer to Connect says what is true of this instance: agents sign in, or they need a token.
test('Connect an agent sits on the apps list, or on the tokens when agent sign-in is off', async () => {
  server()
  const on = renderApp(<Connections />)
  const apps = (await screen.findByRole('heading', { name: 'Signed-in apps, 0' })).closest('section') as HTMLElement
  expect(within(apps).getByRole('link', { name: 'Connect an agent' })).toHaveAttribute('href', '/connect')
  expect(within(apps).getByRole('link', { name: 'Connect an agent' }).className).toContain('bg-ai-soft')
  expect(screen.queryByText('For scripts and CI.')).not.toBeInTheDocument()
  expect(screen.getAllByRole('link', { name: 'Connect an agent' })).toHaveLength(1)
  on.unmount()

  server({ instance: { ...instance, mcp: { ...instance.mcp, oauth: false } } })
  renderApp(<Connections />)
  await screen.findByRole('row', { name: 'ci' })
  expect(screen.queryByRole('heading', { name: /Signed-in apps/ })).not.toBeInTheDocument()
  const tokens = screen.getByRole('heading', { name: 'Tokens, 1' }).closest('section') as HTMLElement
  expect(within(tokens).getByRole('link', { name: 'Connect an agent' })).toHaveAttribute('href', '/connect')
})

test('inside the app Connect an agent opens its dialog over this page', async () => {
  server()
  const open = vi.fn()
  renderApp(
    <OpenConnect.Provider value={open}>
      <Connections />
    </OpenConnect.Provider>,
    { route: '/connections/tokens' },
  )
  const connect = await screen.findByRole('button', { name: 'Connect an agent' })
  expect(screen.queryByRole('link', { name: 'Connect an agent' })).toBeNull()
  await userEvent.click(connect)
  expect(open).toHaveBeenCalledOnce()
})

test('an instance without connectors shows no servers and asks for none', async () => {
  const calls = server()
  renderApp(<Connections />)
  await screen.findByRole('row', { name: 'ci' })
  expect(screen.queryByRole('heading', { name: /MCP servers/ })).not.toBeInTheDocument()
  expect(calls.some((c) => c.url.includes('/api/v1/connections'))).toBe(false)
})

test('no tokens is one quiet line, with Create token on the heading', async () => {
  server({ tokens: [] })
  renderApp(<Connections />)
  expect(await screen.findByText('No tokens yet.')).toBeInTheDocument()
  expect(screen.getAllByRole('button', { name: 'Create token' })).toHaveLength(1)
  expect(await openPanel()).toHaveFocus()
  expect(screen.queryByText('No tokens yet.')).not.toBeInTheDocument()
})

test('a list that could not be loaded says why and can be asked again', async () => {
  let down = true
  server({ list: () => (down ? new Response(JSON.stringify({ title: 'Service Unavailable', status: 503, detail: 'The database is not answering.' }), { status: 503 }) : undefined) })
  renderApp(<Connections />)
  expect(await screen.findByRole('alert')).toHaveTextContent('The tokens could not be loaded. The database is not answering.')
  down = false
  await userEvent.click(screen.getByRole('button', { name: 'Try again' }))
  expect(await screen.findByRole('row', { name: 'ci' })).toBeInTheDocument()
})

// While the list loads, a skeleton holds its place and screen readers hear why.
test('a list on its way shows a skeleton and says so', async () => {
  server({ list: () => new Promise<Response>(() => {}) })
  renderApp(<Connections />)
  expect(await screen.findByText('Loading tokens')).toHaveAttribute('role', 'status')
  expect(screen.queryByRole('table')).not.toBeInTheDocument()
})
