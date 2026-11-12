import { screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { expect, test, vi } from 'vitest'
import { renderApp } from '../../test/render'
import LiveMovedDialog from './LiveMovedDialog'
import type { LiveMoved } from '../../api/client'

const refusal: LiveMoved = {
  live: { deploy: 'D7', version: 7, by: 'B', at: new Date(Date.now() - 5 * 60_000).toISOString(), note: 'New pricing table' },
  root: 'D5',
  changed: ['a.js', 'b.js', 'c.js', 'd.js', 'e.js', 'f.js', 'g.js'].map((path) => ({ path, change: 'modified' as const })),
  yours: ['chart.js'],
}

test('says who published what since, which files changed, and offers to open it or publish anyway', async () => {
  const onOpenLive = vi.fn(), onPublishAnyway = vi.fn(), onCancel = vi.fn()
  vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ id: 'B', email: 'bob@example.com', name: 'Bob' }))))
  renderApp(<LiveMovedDialog refusal={refusal} onOpenLive={onOpenLive} onPublishAnyway={onPublishAnyway} onCancel={onCancel} />)
  const dialog = await screen.findByRole('dialog', { name: 'Something was published since' })
  await vi.waitFor(() => expect(dialog).toHaveTextContent(/Bob published v7 5 minutes ago: New pricing table\./))
  expect(dialog).toHaveAccessibleDescription('Publishing this version now would replace v7 and its changes.')
  expect(dialog).toHaveTextContent('These files changed: a.js, b.js, c.js, d.js, e.js and 2 more')
  await userEvent.click(screen.getByRole('button', { name: 'Open v7' }))
  expect(onOpenLive).toHaveBeenCalled()
  await userEvent.click(screen.getByRole('button', { name: 'Publish anyway' }))
  expect(onPublishAnyway).toHaveBeenCalled()
  await userEvent.click(screen.getByRole('button', { name: 'Cancel' }))
  expect(onCancel).toHaveBeenCalled()
  vi.unstubAllGlobals()
})

test('names nobody by id while the publisher is still loading', async () => {
  vi.stubGlobal('fetch', vi.fn(() => new Promise<Response>(() => {})))
  renderApp(<LiveMovedDialog refusal={refusal} onOpenLive={() => {}} onPublishAnyway={() => {}} onCancel={() => {}} />)
  const dialog = await screen.findByRole('dialog', { name: 'Something was published since' })
  expect(dialog).toHaveTextContent(/Someone published v7/)
  expect(dialog).not.toHaveTextContent(/\bB published/)
  vi.unstubAllGlobals()
})
