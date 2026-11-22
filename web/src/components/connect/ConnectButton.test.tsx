import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test, vi } from 'vitest'
import ConnectButton from './ConnectButton'
import { instance } from '../../test/fixtures'
import { renderApp } from '../../test/render'

afterEach(() => vi.unstubAllGlobals())

function serveTokens(items: unknown[]) {
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL) => {
      if (String(input).endsWith('/api/v1/tokens')) return new Response(JSON.stringify({ items }))
      return new Response('{}', { status: 404 })
    }),
  )
}

// The dot said "connected" for any sign-in in the last 30 days and "not connected" for an agent on a
// token, so the button says only Connect agent; the dialog says what is true.
test('the button is just Connect agent, in iris with the plug, with no status, and opens the dialog', async () => {
  serveTokens([{ id: 't1', name: 'Claude Code', prefix: 'od_', createdAt: '', expiresAt: '', lastUsedAt: null, oauth: { client: 'Claude Code', renewsUntil: '' } }])
  renderApp(<ConnectButton instance={instance} />)
  const button = screen.getByRole('button', { name: 'Connect agent' })
  expect(button).toHaveTextContent(/^Connect agent$/)
  expect(button).toHaveClass('bg-ai-soft', 'text-ai')
  expect(button.querySelector('svg.lucide-plug')).not.toBeNull()
  await userEvent.click(button)
  expect(await screen.findByRole('dialog', { name: 'Connect your agent' })).toBeInTheDocument()
})

const on = { ...instance, platform: { ...instance.platform, connectors: { enabled: true } } }
const server = (source: string, state: string) => ({ source, url: 'https://mcp.example.com/mcp', auth: 'oauth', state, drops: [] })

function serveConnections(connections: unknown[]) {
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL) => {
      if (String(input).endsWith('/api/v1/connections')) return new Response(JSON.stringify({ connections }))
      if (String(input).endsWith('/api/v1/tokens')) return new Response(JSON.stringify({ items: [] }))
      return new Response('{}', { status: 404 })
    }),
  )
}

test('with MCP servers to connect, the button asks first and says how many wait', async () => {
  serveConnections([server('wiki', 'needs_reauth'), server('errors', ''), server('tickets', 'connected')])
  renderApp(<ConnectButton instance={on} />)
  // The list arrives after the first render, and the button that asks takes the plain one's place.
  const find = () => screen.getByRole('button', { name: 'Connect agent' })
  await vi.waitFor(() => expect(find()).toHaveAttribute('aria-haspopup', 'menu'))
  // The count lives in the menu: the button itself carries no mark.
  expect(find()).not.toHaveAttribute('data-waiting')
  expect(find()).toHaveTextContent(/^Connect agent$/)
  await userEvent.click(find())
  expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  const servers = await screen.findByRole('menuitem', { name: /MCP servers/ })
  expect(servers).toHaveAttribute('href', '/connections')
  expect(servers).toHaveTextContent('2 wait for your sign-in')
  await userEvent.click(screen.getByRole('menuitem', { name: /Your agent/ }))
  expect(await screen.findByRole('dialog', { name: 'Connect your agent' })).toBeInTheDocument()
})

test('with every server connected the menu says so', async () => {
  serveConnections([server('tickets', 'connected')])
  renderApp(<ConnectButton instance={on} />)
  const find = () => screen.getByRole('button', { name: 'Connect agent' })
  await vi.waitFor(() => expect(find()).toHaveAttribute('aria-haspopup', 'menu'))
  await userEvent.click(find())
  expect(within(await screen.findByRole('menuitem', { name: /MCP servers/ })).getByText('1 connected')).toBeInTheDocument()
})

test('with no servers, or connectors off, the button opens the dialog at once and asks for no servers', async () => {
  serveConnections([])
  const none = renderApp(<ConnectButton instance={on} />)
  await vi.waitFor(() => expect(vi.mocked(fetch)).toHaveBeenCalled())
  await userEvent.click(screen.getByRole('button', { name: 'Connect agent' }))
  expect(await screen.findByRole('dialog', { name: 'Connect your agent' })).toBeInTheDocument()
  none.unmount()

  serveConnections([server('wiki', '')])
  renderApp(<ConnectButton instance={{ ...on, platform: { ...on.platform, connectors: { enabled: false } } }} />)
  await userEvent.click(screen.getByRole('button', { name: 'Connect agent' }))
  expect(await screen.findByRole('dialog', { name: 'Connect your agent' })).toBeInTheDocument()
  expect(vi.mocked(fetch).mock.calls.some((c) => String(c[0]).endsWith('/api/v1/connections'))).toBe(false)
})
