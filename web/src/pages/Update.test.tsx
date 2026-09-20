import { screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { Route, Routes } from 'react-router'

// The two things jsdom cannot do are faked, the zip worker and the XMLHttpRequest upload. Everything
// else is real, useDeployFlow included, because what this page has to get right is how it renders
// that hook's phases: the update it lost sight of is a different thing from the update that failed,
// and only the real hook produces both.
vi.mock('../lib/zip', () => ({ zipFiles: vi.fn() }))
vi.mock('../api/client', async (orig) => {
  const mod = await orig<typeof import('../api/client')>()
  return { ...mod, upload: vi.fn() }
})

import { ApiError, UploadUnresolved, upload } from '../api/client'
import type { Deploy, DeployAccepted, Instance, Site } from '../api/types'
import { zipFiles } from '../lib/zip'
import Update from './Update'
import { renderApp } from '../test/render'

const instance: Instance = { version: 't', authProvider: 'none', baseDomain: 'drop.example.com', retention: { default: '7d', presets: ['7d'], maxCustom: '365d', allowPinned: true }, limits: { maxZipBytes: 1e9, maxFiles: 1e4, maxFileBytes: 1e9, maxTotalBytes: 1e9, maxSitesPerUser: 0 }, tokens: { defaultTTL: '90d', maxTTL: '365d' }, deploy: { keepHistory: 5 }, social: { maxCommentBytes: 4096 }, profiles: { maxAvatarBytes: 2097152, maxBioBytes: 1024 } }

const live: Deploy = { id: 'dep_1', version: 1, status: 'live', fileCount: 4, totalBytes: 340, source: 'web', createdAt: '2026-09-01T00:00:00Z' }
const site: Site = { slug: 'lunch', url: 'https://lunch.drop.example.com', owner: { id: 'A', email: 'a', name: 'A' }, visibility: 'public', social: { likes: 0, comments: 0, likedByMe: false, bookmarkedByMe: false }, retention: '7d', expiresAt: null, currentDeploy: null, createdAt: '', updatedAt: '' }
// The site as the update's own 202 describes it: still serving the deploy it served before.
const serving: Site = { ...site, currentDeploy: live }
const pending: Deploy = { id: 'dep_7', version: 1, status: 'pending', fileCount: 0, totalBytes: 0, source: 'web', createdAt: '' }
const accepted: DeployAccepted = { deploy: pending, site: serving }
// The same 202 for a site that has nothing serving: a first deploy that failed, being retried.
const acceptedFirst: DeployAccepted = { deploy: pending, site }

/** poll is what the stubbed fetch answers for the deploy the upload was given. */
let poll: () => Promise<Response>
/**
 * detail is what the stubbed fetch answers for the site itself, and it is a variable rather than a
 * captured argument because the server's answer changes: a deploy that goes live flips the site's
 * current deploy, so a read after one is not the read before it.
 */
let detail: Site

/**
 * stub answers the three reads the page is gated on. The site it answers with is a parameter because
 * whether that site has anything serving decides what the page may promise about it: the default is
 * the site with no current deploy, which is the one a first deploy failed on.
 */
function stub(me: { id: string; admin: boolean }, answer: Site = site) {
  detail = answer
  vi.stubGlobal(
    'fetch',
    vi.fn((input: RequestInfo | URL) => {
      const p = String(input).split('?')[0]
      if (p.endsWith('/api/v1/me')) return Promise.resolve(new Response(JSON.stringify({ id: me.id, email: 'x', name: 'X', admin: me.admin })))
      if (p.endsWith('/api/v1/instance')) return Promise.resolve(new Response(JSON.stringify(instance)))
      if (p.endsWith('/api/v1/sites/lunch')) return Promise.resolve(new Response(JSON.stringify(detail)))
      if (p === `/api/v1/deploys/${pending.id}`) return poll()
      return Promise.resolve(new Response(JSON.stringify({ title: 'Not found', status: 404 }), { status: 404 }))
    }),
  )
}

/** page mounts Update on its own route, which is where the slug comes from. */
function page(slug = 'lunch') {
  return renderApp(
    <Routes>
      <Route path="/sites/:slug/update" element={<Update />} />
    </Routes>,
    { route: `/sites/${slug}/update` },
  )
}

/** collect drops one file on the zone and leaves the page at the update form. */
async function collect() {
  const input = await screen.findByTestId('file-input')
  await userEvent.upload(input, new File(['<h1>'], 'index.html'))
  expect(await screen.findByText('1 file')).toBeInTheDocument()
}

beforeEach(() => {
  poll = () => Promise.reject(new ApiError({ type: 'about:blank', title: 'Unauthorized', status: 401, detail: 'Your session has ended.' }))
  vi.mocked(zipFiles).mockResolvedValue(new Blob(['zip'], { type: 'application/zip' }))
})

afterEach(() => {
  vi.unstubAllGlobals()
  vi.resetAllMocks()
})

test('the owner gets the drop zone bound to the slug', async () => {
  stub({ id: 'A', admin: false })
  page()
  // The heading is outside everything that can fail, so it is on screen before the answers are, and
  // the zone is what says the page is ready.
  expect(screen.getByRole('heading', { name: 'Update lunch' })).toBeInTheDocument()
  expect(await screen.findByRole('button', { name: /drag a folder/i })).toBeInTheDocument()
  expect(screen.getByText(/retention .*unchanged.*clock/i)).toBeInTheDocument()
})

// A site whose first deploy failed has nothing serving, its row still offers Update, and retrying
// that first deploy is a reasonable thing to do. So the page cannot promise a current version that
// keeps serving: the fixture every other test here uses is exactly that site.
test('a site with nothing serving is told that rather than promised a current version', async () => {
  stub({ id: 'A', admin: false })
  page()
  expect(await screen.findByRole('button', { name: /drag a folder/i })).toBeInTheDocument()
  const said = screen.getByText(/retention .*unchanged.*clock/i)
  // What such an address actually serves is the server's holding page (internal/serve/handler.go
  // answers a 503 with it while a site has no current deploy), which is what this says.
  expect(said).toHaveTextContent(/no deploy is serving yet.*holding page/i)
  expect(said).not.toHaveTextContent(/keeps serving/i)
})

test('a site that is serving a version is promised it until the new one is live', async () => {
  stub({ id: 'A', admin: false }, serving)
  page()
  expect(await screen.findByRole('button', { name: /drag a folder/i })).toBeInTheDocument()
  const said = screen.getByText(/retention .*unchanged.*clock/i)
  expect(said).toHaveTextContent(/the current version keeps serving until the new one is live/i)
  expect(said).not.toHaveTextContent(/holding page/i)
})

// The server's 404 carries a title and no detail, so a page that pasted it read "This site could not
// be loaded. Not found". The name is what the reader typed or followed, and it is worth saying back.
test('a name that is not a site says so in its own words', async () => {
  stub({ id: 'A', admin: false })
  page('does-not-exist')
  const said = await screen.findByRole('alert')
  expect(said).toHaveTextContent('There is no site called does-not-exist')
  expect(said).not.toHaveTextContent(/could not be loaded/i)
  expect(screen.queryByRole('button', { name: /try again/i })).not.toBeInTheDocument()
})

test('someone else is told they cannot update it', async () => {
  stub({ id: 'B', admin: false })
  page()
  expect(await screen.findByRole('alert')).toHaveTextContent(/only the owner or an admin/i)
})

// The name is fixed, so the update goes to the redeploy endpoint and the form does not ask for a
// retention policy again.
test('the update posts to the site rather than creating one', async () => {
  stub({ id: 'A', admin: false })
  vi.mocked(upload).mockResolvedValue({ deploy: { ...pending, status: 'live', fileCount: 1, totalBytes: 4, site: serving }, site: serving })
  page()
  await collect()
  expect(screen.queryByRole('textbox', { name: /site name/i })).not.toBeInTheDocument()
  await userEvent.click(screen.getByRole('button', { name: 'Update' }))
  await waitFor(() => expect(screen.getByRole('link', { name: /open/i })).toBeInTheDocument())
  expect(vi.mocked(upload).mock.calls[0][0].path).toBe('/api/v1/sites/lunch/deploys')
})

// The site detail this page is written from lives under its own query key, so a deploy that reaches
// a terminal state has to invalidate that key and not only the lists. Without it the page goes on
// rendering the site as the read before the deploy described it, and a retried first deploy that
// goes live puts a result card with a working Open link directly beneath a paragraph still saying
// nothing is serving.
test('a retried first deploy that goes live leaves the page saying a version is serving', async () => {
  stub({ id: 'A', admin: false })
  vi.mocked(upload).mockResolvedValue(acceptedFirst)
  // The deploy going live is the flip, so from then on the server describes the site as serving it.
  poll = () => {
    detail = serving
    return Promise.resolve(new Response(JSON.stringify({ ...pending, status: 'live', fileCount: 1, totalBytes: 4, site: serving })))
  }
  page()
  await collect()
  // The form carries the unconditional half of that sentence too, so the conditional half is what
  // each of these queries is written against.
  expect(screen.getByText(/no deploy is serving yet.*holding page/i)).toBeInTheDocument()

  await userEvent.click(screen.getByRole('button', { name: 'Update' }))
  expect(await screen.findByRole('link', { name: /open in a new tab/i })).toHaveAttribute('href', serving.url)
  await waitFor(() => expect(screen.getByText(/the current version keeps serving until the new one is live/i)).toBeInTheDocument())
  expect(screen.queryByText(/no deploy is serving yet/i)).not.toBeInTheDocument()
})

// An update that failed changed nothing, and the version the site is serving is the one thing the
// reader of that message needs. Try again keeps the files, because the slug is locked and there is
// nothing to change: sending the same files again is the whole of what Try again can mean here.
test('a failed update says the site is still serving its previous version, and Try again keeps the files', async () => {
  stub({ id: 'A', admin: false })
  vi.mocked(upload).mockResolvedValue(accepted)
  poll = () => Promise.resolve(new Response(JSON.stringify({ ...pending, status: 'failed', error: 'The blob store could not be reached.', site: serving })))
  page()
  await collect()
  await userEvent.click(screen.getByRole('button', { name: 'Update' }))

  const said = await screen.findByRole('alert')
  expect(said).toHaveTextContent('The update failed')
  expect(said).toHaveTextContent('The blob store could not be reached.')
  expect(said).toHaveTextContent(/still serving/i)
  expect(screen.getByRole('link', { name: site.url })).toBeInTheDocument()

  await userEvent.click(screen.getByRole('button', { name: /try again/i }))
  expect(await screen.findByText('1 file')).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Update' })).toBeEnabled()
  expect(screen.queryByRole('alert')).not.toBeInTheDocument()
})

/** unwatched leaves the page on the card for an update the server took and this page cannot read. */
async function unwatched(taken: DeployAccepted = accepted) {
  stub({ id: 'A', admin: false }, taken.site)
  vi.mocked(upload).mockResolvedValue(taken)
  page()
  await collect()
  await userEvent.click(screen.getByRole('button', { name: 'Update' }))
  return screen.findByRole('alert')
}

// An update whose answer never arrived is the window before the one below. A redeploy is the one
// shape where a retry cannot become a second site, because the name is fixed and the server refuses
// a concurrent deploy of it outright, so this is where Try again is still offered.
test('an update with no answer names the site it was for and still offers a retry', async () => {
  stub({ id: 'A', admin: false }, serving)
  vi.mocked(upload).mockRejectedValue(new UploadUnresolved('The connection to the server was lost before its answer arrived.', false))
  page()
  await collect()
  await userEvent.click(screen.getByRole('button', { name: 'Update' }))

  const said = await screen.findByRole('alert')
  expect(said).toHaveTextContent('It is not known whether the upload arrived')
  expect(said).not.toHaveTextContent(/the update failed/i)
  expect(said).toHaveTextContent('This was an update of lunch, so nothing new can have been created')
  // What the second attempt does and why it is safe, which is the name being fixed: the server
  // publishes one deploy of that site or refuses the second with a conflict.
  expect(said).toHaveTextContent('Try again puts these files back in the form with lunch as the name')
  expect(said).toHaveTextContent(/refuses the second attempt with a conflict/i)
  // Nothing to check: the site of that name is there whether or not the archive landed, so a lookup
  // would answer a different question from the one being asked.
  expect(screen.queryByRole('button', { name: /check again/i })).not.toBeInTheDocument()
  expect(screen.getByRole('button', { name: /try again/i })).toBeInTheDocument()
  // The site detail is read again, because the paragraph above the card describes what that address
  // is serving and this upload may already have changed it.
  expect(vi.mocked(fetch).mock.calls.filter((c) => String(c[0]) === '/api/v1/sites/lunch').length).toBeGreaterThan(1)
  // Try again keeps the files, the same as a failed update's does: the slug is locked and there is
  // nothing in the form to change.
  await userEvent.click(screen.getByRole('button', { name: /try again/i }))
  expect(await screen.findByText('1 file')).toBeInTheDocument()
  expect(upload).toHaveBeenCalledTimes(1)
})

// An update the page stopped being able to read is not an update that failed. Resuming is the offer,
// because a second upload of an update is worse than a second upload of a first deploy: the site is
// live, and the deploy the server has already accepted is the one that matters.
test('an update the page lost sight of claims no outcome and offers that same deploy again', async () => {
  const said = await unwatched()
  expect(said).toHaveTextContent('Still publishing')
  expect(said).not.toHaveTextContent(/the update failed|went live/i)
  expect(said).toHaveTextContent('Your session has ended.')
  expect(said).toHaveTextContent(pending.id)
  expect(said).toHaveTextContent(/goes on serving the version it served before/i)
  expect(screen.getByRole('link', { name: site.url })).toBeInTheDocument()

  // Check again asks about that deploy, and does not send the archive a second time.
  poll = () => Promise.resolve(new Response(JSON.stringify({ ...pending, status: 'live', fileCount: 1, totalBytes: 4, site: serving })))
  await userEvent.click(screen.getByRole('button', { name: /check again/i }))
  await waitFor(() => expect(screen.getByRole('link', { name: /open/i })).toBeInTheDocument())
  expect(upload).toHaveBeenCalledTimes(1)
  // The poll rather than the last request: a terminal deploy invalidates the site detail, so a read
  // of the site follows it.
  expect(vi.mocked(fetch).mock.calls.map((c) => String(c[0]))).toContain(`/api/v1/deploys/${pending.id}?wait=25s`)
})

// The card's meanwhile sentence is the same promise as the page's, in the other place it appears,
// and it is false for the same site: a retried first deploy has no version carrying on while this
// one runs, so the card says what is true instead.
test('an unwatched update of a site with nothing serving claims no version in the meantime', async () => {
  const said = await unwatched(acceptedFirst)
  expect(said).toHaveTextContent('Still publishing')
  expect(said).toHaveTextContent(pending.id)
  expect(said).not.toHaveTextContent(/served before/i)
  expect(said).toHaveTextContent(/nothing was serving.*holding page/i)
})

// Start over is the one control on this page that throws the files away, which is why Try again above
// does not: it is the way out for a reader who has given up on the deploy the card names.
test('Start over on that card clears the files and lands back on the drop zone', async () => {
  await unwatched()
  await userEvent.click(screen.getByRole('button', { name: /start over/i }))
  expect(await screen.findByRole('button', { name: /drag a folder/i })).toBeInTheDocument()
  expect(screen.queryByText('1 file')).not.toBeInTheDocument()
})
