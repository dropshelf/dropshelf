import { screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test, vi } from 'vitest'

vi.mock('../hooks/useDeployFlow', () => ({ useDeployFlow: vi.fn() }))
import { useDeployFlow, type Phase } from '../hooks/useDeployFlow'
import type { Deploy, Instance, Site } from '../api/types'
import Home from './Home'
import { renderApp } from '../test/render'

const instance: Instance = { version: 't', authProvider: 'none', baseDomain: 'drop.localhost', retention: { default: '7d', presets: ['1d', '7d'], maxCustom: '365d', allowPinned: true }, limits: { maxZipBytes: 1e9, maxFiles: 1e4, maxFileBytes: 1e9, maxTotalBytes: 1e9, maxSitesPerUser: 0 }, tokens: { defaultTTL: '90d', maxTTL: '365d' }, deploy: { keepHistory: 5 }, social: { maxCommentBytes: 4096 }, profiles: { maxAvatarBytes: 2097152, maxBioBytes: 1024 } }

const site: Site = { slug: 'lunch', url: 'http://lunch.drop.localhost:8080', owner: { id: 'A', email: 'a', name: 'A' }, visibility: 'public', social: { likes: 0, comments: 0, likedByMe: false, bookmarkedByMe: false }, retention: '7d', expiresAt: null, currentDeploy: null, createdAt: '', updatedAt: '' }
const deploy: Deploy = { id: 'D', version: 1, status: 'live', fileCount: 1, totalBytes: 4, source: 'web', createdAt: '' }

afterEach(() => vi.unstubAllGlobals())

function stubFetch() {
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
    const path = String(input).split('?')[0]
    if (path.endsWith('/api/v1/instance')) return new Response(JSON.stringify(instance))
    if (path.endsWith('/api/v1/sites')) return new Response(JSON.stringify({ items: [] }))
    if (path.includes('/api/v1/slugs/')) return new Response(JSON.stringify({ available: true }))
    return new Response(JSON.stringify({ title: 'Not found', status: 404 }), { status: 404 })
  }))
}

function flow(phase: Phase, over: Partial<ReturnType<typeof useDeployFlow>> = {}) {
  vi.mocked(useDeployFlow).mockReturnValue({
    phase,
    start: vi.fn(async () => {}),
    recheck: vi.fn(async () => {}),
    resume: vi.fn(async () => {}),
    cancel: vi.fn(),
    reset: vi.fn(),
    canCancel: phase.name === 'zipping' || phase.name === 'uploading',
    ...over,
  })
}

test('drop, form, start, result', async () => {
  stubFetch()
  const start = vi.fn(async () => {})
  flow({ name: 'idle' }, { start })
  renderApp(<Home />)
  const input = await screen.findByTestId('file-input')
  await userEvent.upload(input, new File(['<h1>'], 'index.html'))
  expect(await screen.findByText('1 file')).toBeInTheDocument()
  await userEvent.click(screen.getByRole('button', { name: 'Deploy' }))
  expect(start).toHaveBeenCalledWith(expect.objectContaining({ slug: '', retention: '7d' }))
})

test('the result card shows after a live deploy', async () => {
  stubFetch()
  flow({ name: 'done', site, deploy, warnings: [] })
  renderApp(<Home />)
  expect(await screen.findByRole('link', { name: /open/i })).toHaveAttribute('href', 'http://lunch.drop.localhost:8080')
})

// While a deploy runs there is nothing to drop on: the zone is gone and the progress card is what
// the reader is looking at, with the one control that still means something.
test('a running deploy replaces the drop zone with the progress card', async () => {
  stubFetch()
  const cancel = vi.fn()
  flow({ name: 'uploading', sent: 1, total: 4 }, { cancel })
  renderApp(<Home />)
  expect(await screen.findByRole('status')).toHaveTextContent('Uploading 25%')
  expect(screen.queryByRole('button', { name: /drag a folder/i })).not.toBeInTheDocument()
  await userEvent.click(screen.getByRole('button', { name: 'Cancel' }))
  expect(cancel).toHaveBeenCalled()
})

// A failed deploy is an answer: the server's own sentence, and Try again. That it comes back to the
// form with the same files is behaviour of the real hook and Home together, so it is asserted in
// Home.flow.test.tsx rather than against a mocked reset here.
test('a failed deploy shows the reason and offers another try', async () => {
  stubFetch()
  const reset = vi.fn()
  flow({ name: 'failed', message: 'Another live site uses this name.' }, { reset })
  renderApp(<Home />)
  expect(await screen.findByRole('alert')).toHaveTextContent('The deploy failed')
  expect(screen.getByText('Another live site uses this name.')).toBeInTheDocument()
  await userEvent.click(screen.getByRole('button', { name: /try again/i }))
  expect(reset).toHaveBeenCalled()
})

// A deploy this page stopped being able to read is not a deploy that failed. The card says only what
// is known, names the deploy and the site so the reader can go and look, and offers to pick that
// same deploy back up.
test('a deploy the page lost sight of claims no outcome and offers to check again', async () => {
  stubFetch()
  const resume = vi.fn(async () => {})
  const reset = vi.fn()
  flow({ name: 'unwatched', deploy: { ...deploy, id: 'dep_7', status: 'pending' }, site, warnings: [], reason: 'Failed to fetch' }, { resume, reset })
  renderApp(<Home />)
  const said = await screen.findByRole('alert')
  expect(said).toHaveTextContent('Still publishing')
  expect(said).not.toHaveTextContent(/failed to publish|the deploy failed|went live/i)
  expect(said).toHaveTextContent('Failed to fetch')
  expect(said).toHaveTextContent('dep_7')
  expect(screen.getByRole('link', { name: 'http://lunch.drop.localhost:8080' })).toBeInTheDocument()
  await userEvent.click(screen.getByRole('button', { name: /check again/i }))
  expect(resume).toHaveBeenCalled()
  await userEvent.click(screen.getByRole('button', { name: /start over/i }))
  expect(reset).toHaveBeenCalled()
})

// A redeploy that failed leaves the site serving what it served before, which is the one thing the
// reader of that message needs to know.
test('a failed redeploy says the site is still serving its previous version', async () => {
  stubFetch()
  flow({ name: 'failed', message: 'The blob store could not be reached.', site: { ...site, currentDeploy: deploy } })
  renderApp(<Home />)
  expect(await screen.findByText(/still serving/i)).toBeInTheDocument()
  expect(screen.getByRole('link', { name: 'http://lunch.drop.localhost:8080' })).toBeInTheDocument()
})

test('a first deploy that failed does not offer a link to a site that answers 404', async () => {
  stubFetch()
  flow({ name: 'failed', message: 'zip contains no files', site })
  renderApp(<Home />)
  expect(await screen.findByRole('alert')).toHaveTextContent('The deploy failed')
  expect(screen.queryByText(/still serving/i)).not.toBeInTheDocument()
  expect(screen.queryByRole('link')).not.toBeInTheDocument()
})
