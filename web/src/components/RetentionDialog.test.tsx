import { screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test, vi } from 'vitest'
import RetentionDialog from './RetentionDialog'
import type { Site } from '../api/types'
import { dateFormat } from '../lib/retention'
import { renderApp } from '../test/render'

afterEach(() => {
  vi.unstubAllGlobals()
  vi.useRealTimers()
})

const site = { slug: 'lunch', url: 'https://lunch.drop.example.com', owner: { id: 'A', email: 'a', name: 'A' }, visibility: 'public' as const, social: { likes: 0, comments: 0, likedByMe: false, bookmarkedByMe: false }, retention: '7d', expiresAt: null, currentDeploy: null, createdAt: '', updatedAt: '' }
const instance = { version: 't', authProvider: 'none', baseDomain: 'drop.example.com', retention: { default: '7d', presets: ['1d', '7d', '30d'], maxCustom: '365d', allowPinned: true }, limits: { maxZipBytes: 1, maxFiles: 1, maxFileBytes: 1, maxTotalBytes: 1, maxSitesPerUser: 0 }, tokens: { defaultTTL: '90d', maxTTL: '365d' }, deploy: { keepHistory: 5 }, social: { maxCommentBytes: 4096 }, profiles: { maxAvatarBytes: 2097152, maxBioBytes: 1024 } }

test('saves the new retention with PATCH', async () => {
  const bodies: unknown[] = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      if (String(input).endsWith('/api/v1/instance')) return new Response(JSON.stringify(instance))
      bodies.push({ url: String(input), method: init?.method, body: init?.body })
      return new Response(JSON.stringify({ ...site, retention: 'pinned' }))
    }),
  )
  const onClose = vi.fn()
  renderApp(<RetentionDialog site={site} onClose={onClose} />)
  const dialog = await screen.findByRole('dialog', { name: /retention for lunch/i })
  expect(dialog).toBeInTheDocument()
  await userEvent.click(await screen.findByRole('radio', { name: 'Pinned' }))
  expect(screen.getByText(/never expires/i)).toBeInTheDocument()
  await userEvent.click(screen.getByRole('button', { name: 'Save' }))
  // The dialog closes only once the lists behind it have been refreshed, so this waits for the close
  // rather than racing it.
  await vi.waitFor(() => expect(onClose).toHaveBeenCalled())
  expect(bodies).toContainEqual(expect.objectContaining({ url: expect.stringContaining('/api/v1/sites/lunch'), method: 'PATCH', body: '{"retention":"pinned"}' }))
})

/** stubRefusal answers the instance and refuses every save, which is what the two tests below need. */
function stubRefusal() {
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL) => {
      if (String(input).endsWith('/api/v1/instance')) return new Response(JSON.stringify(instance))
      return new Response(JSON.stringify({ title: 'Retention refused', status: 422, detail: 'This instance does not allow pinning.' }), { status: 422 })
    }),
  )
}

// One dialog stays mounted for the life of the list, so its mutation outlives the site it belonged
// to: without a reset on close, a save that failed for one site puts its alert under a dialog the
// reader opened for another.
test('a save that failed does not follow the dialog to the next site', async () => {
  stubRefusal()
  const onClose = vi.fn()
  const { rerender } = renderApp(<RetentionDialog site={site} onClose={onClose} />)
  await userEvent.click(await screen.findByRole('button', { name: 'Save' }))
  expect(await screen.findByRole('alert')).toHaveTextContent('This instance does not allow pinning.')

  await userEvent.click(screen.getByRole('button', { name: 'Cancel' }))
  rerender(<RetentionDialog site={null} onClose={onClose} />)
  rerender(<RetentionDialog site={{ ...site, slug: 'dinner', retention: '30d' }} onClose={onClose} />)
  expect(await screen.findByRole('dialog', { name: /retention for dinner/i })).toBeInTheDocument()
  expect(screen.queryByRole('alert')).not.toBeInTheDocument()
})

// The anchor for a retention change is the moment of the change, because that is the moment the
// server anchors it on: PATCH /api/v1/sites/{slug} recomputes expires_at as now plus the new policy,
// the same way a deploy recomputes it from its own flip. A dialog anchored on the last deploy previews
// a date the server will not use, and the error is the site's whole age: this site was deployed five
// days ago, so seven days previewed from the deploy is two days from now and the server gives seven.
//
// Only Date is faked, so the query and userEvent keep their real timers, and the preview is compared
// against a formatted date rather than a substring, which is what makes a five-day error a failure.
test('the expiry preview counts from the change, not from the last deploy', async () => {
  vi.useFakeTimers({ toFake: ['Date'] })
  vi.setSystemTime(new Date('2026-09-08T12:00:00Z'))
  stubRefusal()
  const deployed: Site = {
    ...site,
    currentDeploy: { id: 'D0', version: 1, status: 'live', fileCount: 4, totalBytes: 347, source: 'api', createdAt: '2026-09-03T12:00:00Z' },
  }
  renderApp(<RetentionDialog site={deployed} onClose={vi.fn()} />)

  expect(await screen.findByText(`Expires ${dateFormat.format(new Date('2026-09-15T12:00:00Z'))}`)).toBeInTheDocument()

  await userEvent.click(screen.getByRole('radio', { name: '30 days' }))
  expect(screen.getByText(`Expires ${dateFormat.format(new Date('2026-10-08T12:00:00Z'))}`)).toBeInTheDocument()
})

// The other half of the same contract, and the reason RetentionSelector distinguishes an outside
// change from the reader's own edit: opening for another site has to move the controls, while a list
// refetch behind the dialog, which hands down a new object for the same site, must not.
test('opening for another site shows that site retention, and a refresh does not clobber a number being typed', async () => {
  stubRefusal()
  const onClose = vi.fn()
  const { rerender } = renderApp(<RetentionDialog site={site} onClose={onClose} />)
  expect(await screen.findByRole('radio', { name: '7 days' })).toBeChecked()

  rerender(<RetentionDialog site={null} onClose={onClose} />)
  rerender(<RetentionDialog site={{ ...site, slug: 'dinner', retention: '30d' }} onClose={onClose} />)
  expect(await screen.findByRole('radio', { name: '30 days' })).toBeChecked()

  // 7 on the way to 70, with the list refreshing in between.
  await userEvent.click(screen.getByRole('radio', { name: 'Custom' }))
  const days = screen.getByRole('spinbutton', { name: /days/i })
  await userEvent.clear(days)
  await userEvent.type(days, '7')
  expect(screen.getByRole('spinbutton', { name: /days/i })).toHaveValue(7)
  rerender(<RetentionDialog site={{ ...site, slug: 'dinner', retention: '30d' }} onClose={onClose} />)
  expect(screen.getByRole('spinbutton', { name: /days/i })).toHaveValue(7)
  await userEvent.type(screen.getByRole('spinbutton', { name: /days/i }), '0')
  expect(screen.getByRole('spinbutton', { name: /days/i })).toHaveValue(70)
})
