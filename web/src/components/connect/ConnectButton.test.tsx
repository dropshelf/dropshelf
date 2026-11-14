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

// The dot said "connected" for any sign-in in the last 30 days and "not connected" for an agent on a
// token, so the button says only Connect; the dialog says what is true.
test('the button is just Connect, with no path and no status, and opens the dialog', async () => {
  serveTokens([{ id: 't1', name: 'Claude Code', prefix: 'od_', createdAt: '', expiresAt: '', lastUsedAt: null, oauth: { client: 'Claude Code', renewsUntil: '' } }])
  renderApp(<ConnectButton instance={instance} />)
  const button = screen.getByRole('button', { name: 'Connect' })
  expect(button).toHaveTextContent(/^Connect$/)
  await userEvent.click(button)
  expect(await screen.findByRole('dialog', { name: 'Connect your agent' })).toBeInTheDocument()
})
