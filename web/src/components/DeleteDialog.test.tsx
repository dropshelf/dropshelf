import { screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test, vi } from 'vitest'
import DeleteDialog from './DeleteDialog'
import { renderApp } from '../test/render'

afterEach(() => vi.unstubAllGlobals())
const drop = { name: null, description: null, slug: 'lunch', type: 'site', url: 'https://lunch.drop.example.com', owner: { id: 'A', email: 'a', name: 'A' }, visibility: 'public' as const, role: 'owner' as const, social: { likes: 0, comments: 0, likedByMe: false, bookmarkedByMe: false, openChangeRequests: 0 }, retention: '7d', expiresAt: null, currentDeploy: null, waitingVersion: null, createdAt: '', updatedAt: '' }

test('names the drop, warns, deletes on confirm and shows a 409 inline', async () => {
  let status = 204
  const calls: string[] = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      calls.push(`${init?.method} ${String(input)}`)
      return status === 204
        ? new Response(null, { status })
        : new Response(JSON.stringify({ title: 'Deploy in progress', status, detail: 'Wait for the current deploy to finish.' }), { status })
    }),
  )
  const onClose = vi.fn()
  const { rerender } = renderApp(<DeleteDialog drop={drop} onClose={onClose} />)
  expect(await screen.findByRole('dialog', { name: /delete lunch/i })).toBeInTheDocument()
  expect(screen.getByText('lunch.drop.example.com')).toBeInTheDocument()
  expect(screen.getByText(/stop working within a minute/i)).toBeInTheDocument()
  await userEvent.click(screen.getByRole('button', { name: 'Delete lunch' }))
  await vi.waitFor(() => expect(onClose).toHaveBeenCalled())
  // The origin jsdom builds for a relative fetch is not this test's business, only the path is.
  expect(calls).toContainEqual(expect.stringContaining('DELETE '))
  expect(calls).toContainEqual(expect.stringContaining('/api/v1/drops/lunch'))

  status = 409
  rerender(<DeleteDialog drop={drop} onClose={onClose} />)
  await userEvent.click(screen.getByRole('button', { name: 'Delete lunch' }))
  expect(await screen.findByRole('alert')).toHaveTextContent('Wait for the current deploy to finish.')
})

// A bodyless unsafe request sends no Content-Type: RFC 9110 ties that header to content, and the
// server's CSRF middleware checks it only for POST, PUT and PATCH for the same reason.
test('the delete carries no content type', async () => {
  const headers: (HeadersInit | undefined)[] = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (_input: RequestInfo | URL, init?: RequestInit) => {
      headers.push(init?.headers)
      return new Response(null, { status: 204 })
    }),
  )
  renderApp(<DeleteDialog drop={drop} onClose={vi.fn()} />)
  await userEvent.click(await screen.findByRole('button', { name: 'Delete lunch' }))
  await vi.waitFor(() => expect(headers).toHaveLength(1))
  expect(Object.keys(headers[0] as Record<string, string>)).not.toContain('Content-Type')
})
