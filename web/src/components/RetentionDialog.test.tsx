import { screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test, vi } from 'vitest'
import RetentionDialog from './RetentionDialog'
import type { Drop } from '../api/types'
import { dateFormat } from '../lib/retention'
import { renderApp } from '../test/render'

afterEach(() => {
  vi.unstubAllGlobals()
  vi.useRealTimers()
})

const drop = { name: null, description: null, slug: 'lunch', type: 'site', url: 'https://lunch.drop.example.com', owner: { id: 'A', email: 'a', name: 'A' }, visibility: 'public' as const, role: 'owner' as const, social: { likes: 0, comments: 0, likedByMe: false, bookmarkedByMe: false, openChangeRequests: 0 }, retention: '7d', expiresAt: null, currentDeploy: null, waitingVersion: null, createdAt: '', updatedAt: '' }
const instance = { version: 't', types: ['site'], authProvider: 'none', baseDomain: 'drop.example.com', retention: { default: '7d', presets: ['1d', '7d', '30d'], maxCustom: '365d', allowForever: true }, limits: { maxZipBytes: 1, maxFiles: 1, maxFileBytes: 1, maxTotalBytes: 1, maxDropsPerUser: 0, maxLiveBytesPerUser: 0 }, tokens: { defaultTTL: '90d', maxTTL: '365d' }, deploy: { keepHistory: 5 }, visibility: { allowPrivate: true }, social: { maxCommentBytes: 4096 }, profiles: { maxAvatarBytes: 2097152, maxBioBytes: 1024 }, platform: { db: { enabled: false }, files: { enabled: false } } }

test('saves the new retention with PATCH', async () => {
  const bodies: unknown[] = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      if (String(input).endsWith('/api/v1/instance')) return new Response(JSON.stringify(instance))
      bodies.push({ url: String(input), method: init?.method, body: init?.body })
      return new Response(JSON.stringify({ ...drop, retention: 'forever' }))
    }),
  )
  const onClose = vi.fn()
  renderApp(<RetentionDialog drop={drop} onClose={onClose} />)
  const dialog = await screen.findByRole('dialog', { name: /retention for lunch/i })
  expect(dialog).toBeInTheDocument()
  await userEvent.click(await screen.findByRole('radio', { name: 'Forever' }))
  expect(screen.getByText(/stays online until you delete it/i)).toBeInTheDocument()
  await userEvent.click(screen.getByRole('button', { name: 'Save' }))
  // The dialog closes only once the lists behind it have been refreshed, so this waits for the close
  // rather than racing it.
  await vi.waitFor(() => expect(onClose).toHaveBeenCalled())
  expect(bodies).toContainEqual(expect.objectContaining({ url: expect.stringContaining('/api/v1/drops/lunch'), method: 'PATCH', body: '{"retention":"forever"}' }))
})

/** stubRefusal answers the instance and refuses every save, which is what the two tests below need. */
function stubRefusal() {
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL) => {
      if (String(input).endsWith('/api/v1/instance')) return new Response(JSON.stringify(instance))
      return new Response(JSON.stringify({ title: 'Retention refused', status: 422, detail: 'This instance does not allow drops that never expire.' }), { status: 422 })
    }),
  )
}

// One dialog stays mounted for the life of the list, so its mutation outlives the drop it belonged
// to: without a reset on close, a save that failed for one drop puts its alert under a dialog the
// reader opened for another.
test('a save that failed does not follow the dialog to the next drop', async () => {
  stubRefusal()
  const onClose = vi.fn()
  const { rerender } = renderApp(<RetentionDialog drop={drop} onClose={onClose} />)
  await userEvent.click(await screen.findByRole('button', { name: 'Save' }))
  expect(await screen.findByRole('alert')).toHaveTextContent('This instance does not allow drops that never expire.')

  await userEvent.click(screen.getByRole('button', { name: 'Cancel' }))
  rerender(<RetentionDialog drop={null} onClose={onClose} />)
  rerender(<RetentionDialog drop={{ ...drop, slug: 'dinner', retention: '30d' }} onClose={onClose} />)
  expect(await screen.findByRole('dialog', { name: /retention for dinner/i })).toBeInTheDocument()
  expect(screen.queryByRole('alert')).not.toBeInTheDocument()
})

// The anchor for a retention change is the moment of the change, because that is the moment the
// server anchors it on: PATCH /api/v1/drops/{slug} recomputes expires_at as now plus the new policy,
// the same way a deploy recomputes it from its own flip. A dialog anchored on the last deploy previews
// a date the server will not use, and the error is the drop's whole age: this drop was deployed five
// days ago, so seven days previewed from the deploy is two days from now and the server gives seven.
//
// Only Date is faked, so the query and userEvent keep their real timers, and the preview is compared
// against a formatted date rather than a substring, which is what makes a five-day error a failure.
test('the expiry preview counts from the change, not from the last deploy', async () => {
  vi.useFakeTimers({ toFake: ['Date'] })
  vi.setSystemTime(new Date('2026-09-08T12:00:00Z'))
  stubRefusal()
  const deployed: Drop = {
    ...drop,
    currentDeploy: { id: 'D0', version: 1, status: 'live', fileCount: 4, totalBytes: 347, source: 'api', createdAt: '2026-09-03T12:00:00Z' },
    waitingVersion: null,
  }
  renderApp(<RetentionDialog drop={deployed} onClose={vi.fn()} />)

  expect(await screen.findByText(`Online until ${dateFormat.format(new Date('2026-09-15T12:00:00Z'))}`)).toBeInTheDocument()

  await userEvent.click(screen.getByRole('radio', { name: '1 month' }))
  expect(screen.getByText(`Online until ${dateFormat.format(new Date('2026-10-08T12:00:00Z'))}`)).toBeInTheDocument()
})

// The other half of the same contract, and the reason RetentionSelector distinguishes an outside
// change from the reader's own edit: opening for another drop has to move the controls, while a list
// refetch behind the dialog, which hands down a new object for the same drop, must not.
test('opening for another drop shows that drop retention, and a refresh does not clobber a number being typed', async () => {
  stubRefusal()
  const onClose = vi.fn()
  const { rerender } = renderApp(<RetentionDialog drop={drop} onClose={onClose} />)
  expect(await screen.findByRole('radio', { name: '1 week' })).toBeChecked()

  rerender(<RetentionDialog drop={null} onClose={onClose} />)
  rerender(<RetentionDialog drop={{ ...drop, slug: 'dinner', retention: '30d' }} onClose={onClose} />)
  expect(await screen.findByRole('radio', { name: '1 month' })).toBeChecked()

  // 7 on the way to 70, with the list refreshing in between.
  await userEvent.click(screen.getByRole('radio', { name: 'Custom' }))
  const days = screen.getByRole('spinbutton', { name: /days/i })
  await userEvent.clear(days)
  await userEvent.type(days, '7')
  expect(screen.getByRole('spinbutton', { name: /days/i })).toHaveValue(7)
  rerender(<RetentionDialog drop={{ ...drop, slug: 'dinner', retention: '30d' }} onClose={onClose} />)
  expect(screen.getByRole('spinbutton', { name: /days/i })).toHaveValue(7)
  await userEvent.type(screen.getByRole('spinbutton', { name: /days/i }), '0')
  expect(screen.getByRole('spinbutton', { name: /days/i })).toHaveValue(70)
})
