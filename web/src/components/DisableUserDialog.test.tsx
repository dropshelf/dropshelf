import { screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test, vi } from 'vitest'
import DisableUserDialog from './DisableUserDialog'
import { renderApp } from '../test/render'

afterEach(() => vi.unstubAllGlobals())

const owner = { id: 'B', email: 'b@example.com', name: 'Bob' }

test('names the person, disables them with PATCH, closes, and shows a refusal inline', async () => {
  let status = 200
  const calls: unknown[] = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      calls.push({ url: String(input), method: init?.method, body: init?.body })
      if (status === 200) return new Response(JSON.stringify({ id: 'B', email: 'b@example.com', name: 'Bob', disabledAt: '2026-09-08T00:00:00Z' }))
      return new Response(JSON.stringify({ title: 'Invalid request', status, detail: 'An admin cannot disable themselves.' }), { status })
    }),
  )
  const onClose = vi.fn()
  const { rerender } = renderApp(<DisableUserDialog owner={owner} onClose={onClose} />)
  expect(await screen.findByRole('dialog', { name: /disable b@example.com/i })).toBeInTheDocument()
  // The bound, not the immediacy: a replica other than the one handling this call trusts its cached
  // user row for up to thirty seconds, so "at once" was true only where the change landed.
  expect(screen.getByText(/signed out of the dashboard within thirty seconds/i)).toBeInTheDocument()
  await userEvent.click(screen.getByRole('button', { name: 'Disable b@example.com' }))
  await vi.waitFor(() => expect(onClose).toHaveBeenCalled())
  expect(calls).toContainEqual(expect.objectContaining({ url: expect.stringContaining('/api/v1/admin/users/B'), method: 'PATCH', body: '{"disabled":true}' }))

  status = 400
  rerender(<DisableUserDialog owner={owner} onClose={onClose} />)
  await userEvent.click(screen.getByRole('button', { name: 'Disable b@example.com' }))
  expect(await screen.findByRole('alert')).toHaveTextContent('An admin cannot disable themselves.')
})
