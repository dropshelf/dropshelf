import { screen } from '@testing-library/react'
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

test('names itself with the agents connected and opens the dialog', async () => {
  serveTokens([
    { id: 't1', name: 'Claude Code', prefix: 'od_', createdAt: '', expiresAt: '', lastUsedAt: null, oauth: { client: 'claude', renewsUntil: '' } },
    { id: 't2', name: 'CI', prefix: 'od_', createdAt: '', expiresAt: '', lastUsedAt: null },
  ])
  renderApp(<ConnectButton instance={instance} />)
  const button = await screen.findByRole('button', { name: 'Connect, 1 agent connected' })
  expect(button).toHaveTextContent('/mcp')
  await userEvent.click(button)
  expect(await screen.findByRole('dialog', { name: 'Connect an agent to DropShelf' })).toBeInTheDocument()
})

test('with no agent the name says so', async () => {
  serveTokens([])
  renderApp(<ConnectButton instance={instance} />)
  expect(await screen.findByRole('button', { name: 'Connect, no agents connected' })).toBeInTheDocument()
})
