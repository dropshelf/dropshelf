import { screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'

// This file drives Home through the real useDeployFlow, because the two behaviours it covers belong
// to the page and the hook together: what is still on screen after a deploy fails, and picking a
// deploy back up after the poll gave up on it. Only the two things jsdom cannot do are faked, the
// zip worker and the XMLHttpRequest upload; api() is the real one over a stubbed fetch, so the poll
// really goes through the client and its problem documents.
vi.mock('../lib/zip', () => ({ zipFiles: vi.fn() }))
vi.mock('../api/client', async (orig) => {
  const mod = await orig<typeof import('../api/client')>()
  return { ...mod, upload: vi.fn() }
})

import { ApiError, UploadUnresolved, upload } from '../api/client'
import type { Deploy, DeployAccepted, Instance, Site } from '../api/types'
import { zipFiles } from '../lib/zip'
import Home from './Home'
import { renderApp } from '../test/render'

const instance: Instance = { version: 't', authProvider: 'none', baseDomain: 'drop.localhost', retention: { default: '7d', presets: ['1d', '7d'], maxCustom: '365d', allowPinned: true }, limits: { maxZipBytes: 1e9, maxFiles: 1e4, maxFileBytes: 1e9, maxTotalBytes: 1e9, maxSitesPerUser: 0 }, tokens: { defaultTTL: '90d', maxTTL: '365d' }, deploy: { keepHistory: 5 }, social: { maxCommentBytes: 4096 }, profiles: { maxAvatarBytes: 2097152, maxBioBytes: 1024 } }

const site: Site = { slug: 'lunch', url: 'http://lunch.drop.localhost:8080', owner: { id: 'A', email: 'a', name: 'A' }, visibility: 'public', social: { likes: 0, comments: 0, likedByMe: false, bookmarkedByMe: false }, retention: '7d', expiresAt: null, currentDeploy: null, createdAt: '', updatedAt: '' }
const pending: Deploy = { id: 'dep_7', version: 1, status: 'pending', fileCount: 0, totalBytes: 0, source: 'web', createdAt: '' }
const accepted: DeployAccepted = { deploy: pending, site }
const live: Deploy = { ...pending, status: 'live', fileCount: 1, totalBytes: 4, site }

/** poll is what the stubbed fetch answers for the deploy the upload was given. */
let poll: () => Promise<Response>
/** lookup is what the stubbed fetch answers for GET /api/v1/sites/lunch, which is how an upload with
 * no answer is settled. The default is the 404 every other path gets: no such site. */
let lookup: () => Promise<Response>

beforeEach(() => {
  poll = () => Promise.reject(new TypeError('Failed to fetch'))
  lookup = () => Promise.resolve(new Response(JSON.stringify({ title: 'Not found', status: 404 }), { status: 404 }))
  vi.mocked(zipFiles).mockResolvedValue(new Blob(['zip'], { type: 'application/zip' }))
  vi.stubGlobal(
    'fetch',
    vi.fn((input: RequestInfo | URL) => {
      const url = String(input)
      const path = url.split('?')[0]
      if (path.endsWith('/api/v1/instance')) return Promise.resolve(new Response(JSON.stringify(instance)))
      if (path.includes('/api/v1/slugs/')) return Promise.resolve(new Response(JSON.stringify({ available: true })))
      if (path === `/api/v1/deploys/${pending.id}`) return poll()
      if (path === `/api/v1/sites/${site.slug}`) return lookup()
      return Promise.resolve(new Response(JSON.stringify({ title: 'Not found', status: 404 }), { status: 404 }))
    }),
  )
})

afterEach(() => {
  vi.unstubAllGlobals()
  vi.resetAllMocks()
})

/** collect drops one file on the zone and returns the page at the deploy form. */
async function collect() {
  renderApp(<Home />)
  const input = await screen.findByTestId('file-input')
  await userEvent.upload(input, new File(['<h1>'], 'index.html'))
  expect(await screen.findByText('1 file')).toBeInTheDocument()
}

/** named fills the site name in, so the upload has something the lookup can ask about. */
async function named(slug: string) {
  await userEvent.type(screen.getByRole('textbox', { name: /site name/i }), slug)
  expect(await screen.findByText('Available')).toBeInTheDocument()
}

/** lost is the upload whose answer never arrived, which is the commonest of the three cases. */
const lost = () => new UploadUnresolved('The connection to the server was lost before its answer arrived.', false)

// The likeliest refusals are a name the server took and a limit it enforces, and both are answered
// by changing something in the same form: Try again must not throw the files away.
test('a failed deploy keeps the collected files, and Try again comes back to the form with them', async () => {
  vi.mocked(upload).mockRejectedValue(new ApiError({ type: 'about:blank', title: 'Slug taken', status: 409, detail: 'Another live site uses this name.' }))
  await collect()

  await userEvent.click(screen.getByRole('button', { name: 'Deploy' }))
  expect(await screen.findByRole('alert')).toHaveTextContent('The deploy failed')
  expect(screen.getByText('Another live site uses this name.')).toBeInTheDocument()
  expect(screen.queryByText('1 file')).not.toBeInTheDocument()

  await userEvent.click(screen.getByRole('button', { name: /try again/i }))
  // The same collection, back on the form it was collected into, with Deploy ready to send it again.
  expect(await screen.findByText('1 file')).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Deploy' })).toBeEnabled()
  expect(screen.queryByRole('alert')).not.toBeInTheDocument()
  expect(screen.getByRole('textbox', { name: /site name/i })).toBeInTheDocument()
})

// The window before the one above: the server can accept an upload and start publishing before the
// browser has read the 202. A lost answer used to say "The upload did not reach the server" and
// enter failed, so the reader was invited to retry an archive the server may already have had.
//
// A site of that name being there does not settle it either, which is what this asserts through the
// page: the lookup answers with the site and the card still reports the open question.
test('an upload with no answer says what is known and claims nothing the lookup cannot support', async () => {
  vi.mocked(upload).mockRejectedValue(lost())
  lookup = () => Promise.resolve(new Response(JSON.stringify(site)))
  await collect()
  await named('lunch')
  await userEvent.click(screen.getByRole('button', { name: 'Deploy' }))

  const said = await screen.findByRole('alert')
  expect(said).toHaveTextContent('It is not known whether the upload arrived')
  expect(said).not.toHaveTextContent(/the deploy failed/i)
  expect(said).not.toHaveTextContent(/did not reach the server/i)
  expect(said).toHaveTextContent('A site called lunch is there')
  expect(said).not.toHaveTextContent(/so the server has this upload/i)
  expect(screen.getByRole('link', { name: site.url })).toBeInTheDocument()
  expect(screen.getByRole('button', { name: /check again/i })).toBeInTheDocument()
  expect(screen.getByRole('button', { name: /start over/i })).toBeInTheDocument()
  expect(upload).toHaveBeenCalledTimes(1)
})

// The 404, which used to be read as an archive that never arrived and offered a retry into a form
// with an empty name field. An empty name asks the server to generate one, so that retry was how the
// same archive became a second site. The 404 settles nothing now, and the retry it offers is safe
// because the name goes back with the files.
test('an upload with no answer keeps the name it asked for when it offers a second attempt', async () => {
  vi.mocked(upload).mockRejectedValue(lost())
  await collect()
  await named('lunch')
  await userEvent.click(screen.getByRole('button', { name: 'Deploy' }))

  const said = await screen.findByRole('alert')
  expect(said).toHaveTextContent('It is not known whether the upload arrived')
  expect(said).toHaveTextContent('No site called lunch answered just now, which does not settle it either')
  expect(said).not.toHaveTextContent(/did not arrive|never reached the server/i)
  expect(said).toHaveTextContent('Try again puts these files back in the form with lunch as the name')

  await userEvent.click(screen.getByRole('button', { name: /try again/i }))
  expect(await screen.findByText('1 file')).toBeInTheDocument()
  // The whole of why that second attempt is safe: the server publishes one site of this name or
  // refuses the second copy, and it can only do either because the name went back with the files.
  expect(screen.getByRole('textbox', { name: /site name/i })).toHaveValue('lunch')
})

// Deploy another and Start over are the controls that give up on the deploy, and they drop the name
// with the files: the next deploy from this screen is a new one and starts from an empty form.
test('Start over drops the name as well as the files', async () => {
  vi.mocked(upload).mockRejectedValue(lost())
  await collect()
  await named('lunch')
  await userEvent.click(screen.getByRole('button', { name: 'Deploy' }))
  expect(await screen.findByRole('alert')).toHaveTextContent('It is not known whether the upload arrived')

  await userEvent.click(screen.getByRole('button', { name: /start over/i }))
  expect(await screen.findByRole('button', { name: /drag a folder/i })).toBeInTheDocument()
  const input = await screen.findByTestId('file-input')
  await userEvent.upload(input, new File(['<h1>'], 'index.html'))
  expect(await screen.findByRole('textbox', { name: /site name/i })).toHaveValue('')
})

// A deploy that asked for no name is the case the old behaviour did the most damage in: a retry
// would have asked for another generated name and left two sites. There is nothing to look up, so
// the card points at the list and offers no retry at all.
test('an upload with no answer and a generated name points at the sites list', async () => {
  vi.mocked(upload).mockRejectedValue(lost())
  await collect()
  await userEvent.click(screen.getByRole('button', { name: 'Deploy' }))

  const said = await screen.findByRole('alert')
  expect(said).toHaveTextContent('It is not known whether the upload arrived')
  expect(said).toHaveTextContent('This deploy asked for no name')
  expect(said).toHaveTextContent('could leave you with two sites')
  expect(screen.queryByRole('button', { name: /try again/i })).not.toBeInTheDocument()
  expect(screen.queryByRole('button', { name: /check again/i })).not.toBeInTheDocument()
  expect(screen.getByRole('button', { name: /start over/i })).toBeInTheDocument()
  // Nothing was asked about a site, because there is no name to ask about.
  expect(vi.mocked(fetch).mock.calls.filter((c) => String(c[0]).startsWith('/api/v1/sites/'))).toHaveLength(0)
})

// A 202 whose body could not be parsed is an explicit acceptance, and the card is allowed to say the
// server has it rather than reporting a failure the server never declared.
test('an unreadable acceptance is reported as the acceptance it is', async () => {
  vi.mocked(upload).mockRejectedValue(new UploadUnresolved('The server accepted the upload, and its answer could not be read.', true))
  lookup = () => Promise.resolve(new Response(JSON.stringify(site)))
  await collect()
  await named('lunch')
  await userEvent.click(screen.getByRole('button', { name: 'Deploy' }))

  const said = await screen.findByRole('alert')
  expect(said).toHaveTextContent('The server accepted this upload and owns the deploy from here')
  expect(screen.queryByRole('button', { name: /try again/i })).not.toBeInTheDocument()
})

// Check again asks the same question again rather than sending the archive a second time, which is
// what makes the card's first door the safe one.
test('check again asks about the site again and uploads nothing', async () => {
  vi.mocked(upload).mockRejectedValue(lost())
  await collect()
  await named('lunch')
  await userEvent.click(screen.getByRole('button', { name: 'Deploy' }))
  expect(await screen.findByText(/No site called lunch answered just now/)).toBeInTheDocument()

  lookup = () => Promise.resolve(new Response(JSON.stringify(site)))
  await userEvent.click(screen.getByRole('button', { name: /check again/i }))
  expect(await screen.findByText(/A site called lunch is there/)).toBeInTheDocument()
  expect(upload).toHaveBeenCalledTimes(1)
  expect(vi.mocked(fetch).mock.calls.filter((c) => String(c[0]) === '/api/v1/sites/lunch')).toHaveLength(2)
})

// The recovery the finding asks for, through the page: a poll that cannot be answered leaves the
// reader something honest and something to do, and Check again reaches the same deploy.
test('a deploy the poll gave up on can be picked back up from the page', async () => {
  vi.mocked(upload).mockResolvedValue(accepted)
  await collect()
  await userEvent.click(screen.getByRole('button', { name: 'Deploy' }))

  // Three retries with a growing pause, so this waits longer than the default second.
  const said = await screen.findByRole('alert', undefined, { timeout: 5000 })
  expect(said).toHaveTextContent('Still publishing')
  expect(said).not.toHaveTextContent(/the deploy failed/i)
  expect(said).toHaveTextContent('Failed to fetch')
  expect(said).toHaveTextContent(pending.id)
  expect(screen.getByRole('link', { name: site.url })).toBeInTheDocument()
  const polls = vi.mocked(fetch).mock.calls.filter((c) => String(c[0]).startsWith('/api/v1/deploys/')).length
  expect(polls).toBe(4)

  // The server had the answer all along, and Check again asks for that deploy rather than starting
  // another upload.
  poll = () => Promise.resolve(new Response(JSON.stringify(live)))
  await userEvent.click(screen.getByRole('button', { name: /check again/i }))
  await waitFor(() => expect(screen.getByRole('link', { name: /open/i })).toHaveAttribute('href', site.url))
  expect(screen.getByText('1 file, 4 B')).toBeInTheDocument()
  expect(upload).toHaveBeenCalledTimes(1)
  expect(String(vi.mocked(fetch).mock.calls.at(-1)?.[0])).toBe(`/api/v1/deploys/${pending.id}?wait=25s`)
})

// The whole chain the form's two new controls travel: what the reader ticks becomes a query
// parameter on the upload, and the draft the server answers with becomes a card that offers the site
// page instead of the address.
test('unticking publish and choosing restricted reaches the upload, and a draft says so on screen', async () => {
  const ready: Deploy = { ...pending, status: 'ready', fileCount: 1, totalBytes: 4, site }
  vi.mocked(upload).mockResolvedValue({ deploy: pending, site })
  poll = () => Promise.resolve(new Response(JSON.stringify(ready)))
  await collect()
  await named('lunch')

  await userEvent.click(screen.getByRole('checkbox', { name: /publish now/i }))
  await userEvent.selectOptions(screen.getByRole('combobox', { name: /visibility/i }), 'restricted')
  await userEvent.click(screen.getByRole('button', { name: 'Deploy' }))

  expect(await screen.findByText(/uploaded as a draft/i)).toBeInTheDocument()
  expect(vi.mocked(upload).mock.calls[0][0].path).toBe('/api/v1/sites?slug=lunch&retention=7d&visibility=restricted&publish=false')
  expect(screen.getByRole('link', { name: /publish it from the site page/i })).toHaveAttribute('href', '/sites/lunch')
  expect(screen.queryByRole('link', { name: /open in a new tab/i })).not.toBeInTheDocument()
})
