import { screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test, vi } from 'vitest'
import DeployForm from './DeployForm'
import { summarize, type Collection } from '../lib/collect'
import { renderApp } from '../test/render'
import type { Instance } from '../api/types'

afterEach(() => vi.unstubAllGlobals())

const instance: Instance = {
  version: 't', authProvider: 'none', baseDomain: 'drop.localhost',
  retention: { default: '7d', presets: ['1d', '7d', '30d'], maxCustom: '365d', allowPinned: true },
  limits: { maxZipBytes: 1000, maxFiles: 3, maxFileBytes: 1000, maxTotalBytes: 1000, maxSitesPerUser: 0 },
  tokens: { defaultTTL: '90d', maxTTL: '365d' },
  deploy: { keepHistory: 5 },
  social: { maxCommentBytes: 4096 },
  profiles: { maxAvatarBytes: 2097152, maxBioBytes: 1024 },
}

function stubAvailability(answers: Record<string, unknown>) {
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
    const url = String(input)
    const slug = decodeURIComponent(url.split('/api/v1/slugs/')[1] ?? '')
    return new Response(JSON.stringify(answers[slug] ?? { available: true }), { status: 200 })
  }))
}

const files = summarize([
  { path: 'index.html', file: new File(['<h1>'], 'index.html') },
  { path: 'a.css', file: new File(['x'], 'a.css') },
])

test('shows the summary, checks availability live and deploys with slug and retention', async () => {
  stubAvailability({ taken: { available: false, reason: 'taken' }, admin: { available: false, reason: 'reserved' } })
  const onDeploy = vi.fn()
  renderApp(<DeployForm collection={files} instance={instance} onDeploy={onDeploy} onDiscard={() => {}} />)
  expect(screen.getByText('2 files')).toBeInTheDocument()
  expect(screen.queryByRole('alert')).not.toBeInTheDocument()

  const slug = screen.getByRole('textbox', { name: /site name/i })
  await userEvent.clear(slug)
  await userEvent.type(slug, 'taken')
  expect(await screen.findByText(/already in use/i)).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Deploy' })).toBeDisabled()

  await userEvent.clear(slug)
  await userEvent.type(slug, 'admin')
  expect(await screen.findByText(/reserved/i)).toBeInTheDocument()

  await userEvent.clear(slug)
  await userEvent.type(slug, 'Bad Name')
  expect(await screen.findByText(/lowercase letters, digits and hyphens/i)).toBeInTheDocument()

  await userEvent.clear(slug)
  await userEvent.type(slug, 'lunch')
  // The answer on screen has to be about the name in the field: an indicator that goes on showing
  // the previous name's answer while this one is being checked is worse than saying nothing.
  expect(screen.queryByText(/lowercase letters, digits and hyphens/i)).not.toBeInTheDocument()
  expect(screen.getByText(/checking/i)).toBeInTheDocument()
  expect(await screen.findByText(/available/i)).toBeInTheDocument()
  await userEvent.click(screen.getByRole('radio', { name: '30 days' }))
  await userEvent.click(screen.getByRole('button', { name: 'Deploy' }))
  expect(onDeploy).toHaveBeenCalledWith({ slug: 'lunch', retention: '30d', visibility: 'public', publish: true })
})

test('an empty slug means the server picks a name', async () => {
  stubAvailability({})
  const onDeploy = vi.fn()
  renderApp(<DeployForm collection={files} instance={instance} onDeploy={onDeploy} onDiscard={() => {}} />)
  await userEvent.click(screen.getByRole('button', { name: 'Deploy' }))
  expect(onDeploy).toHaveBeenCalledWith({ slug: '', retention: '7d', visibility: 'public', publish: true })
})

test('warns about a missing index.html and blocks over the limits', async () => {
  stubAvailability({})
  const noIndex = summarize([{ path: 'about.html', file: new File(['x'], 'about.html') }])
  const { unmount } = renderApp(<DeployForm collection={noIndex} instance={instance} onDeploy={() => {}} onDiscard={() => {}} />)
  expect(screen.getByRole('status', { name: /warning/i })).toHaveTextContent(/index\.html/)
  expect(screen.getByRole('button', { name: 'Deploy' })).toBeEnabled()
  unmount()

  const tooMany = summarize(['a', 'b', 'c', 'd'].map((n) => ({ path: `${n}.html`, file: new File(['x'], `${n}.html`) })))
  renderApp(<DeployForm collection={tooMany} instance={instance} onDeploy={() => {}} onDiscard={() => {}} />)
  expect(screen.getByRole('alert')).toHaveTextContent(/4 files.*limit is 3/i)
  expect(screen.getByRole('button', { name: 'Deploy' })).toBeDisabled()
})

// The other two folder limits are branches of their own. The client check exists so that nobody
// spends a minute zipping something the server was always going to refuse, so each branch has to
// refuse on its own: these two raise every other limit, leaving the one under test as the only
// thing that can fire.
test('blocks a folder over the total-bytes limit', async () => {
  stubAvailability({})
  const roomy = { ...instance, limits: { ...instance.limits, maxFiles: 100, maxFileBytes: 10_000, maxTotalBytes: 1000 } }
  const total = summarize([
    { path: 'index.html', file: new File([new Uint8Array(600)], 'index.html') },
    { path: 'a.css', file: new File([new Uint8Array(900)], 'a.css') },
  ])
  renderApp(<DeployForm collection={total} instance={roomy} onDeploy={() => {}} onDiscard={() => {}} />)
  expect(screen.getByRole('alert')).toHaveTextContent(/total 1\.5 kB.*limit is 1\.0 kB/)
  expect(screen.getByRole('button', { name: 'Deploy' })).toBeDisabled()
})

// The per-file message names the file, because that is the one the reader has to find and remove.
test('blocks a folder holding a file over the per-file limit and names it', async () => {
  stubAvailability({})
  const roomy = { ...instance, limits: { ...instance.limits, maxFiles: 100, maxTotalBytes: 1_000_000, maxFileBytes: 1000 } }
  const oneBig = summarize([
    { path: 'index.html', file: new File(['<h1>'], 'index.html') },
    { path: 'img/hero.png', file: new File([new Uint8Array(2500)], 'hero.png') },
  ])
  renderApp(<DeployForm collection={oneBig} instance={roomy} onDeploy={() => {}} onDiscard={() => {}} />)
  expect(screen.getByRole('alert')).toHaveTextContent(/img\/hero\.png is 2\.5 kB.*per-file limit is 1\.0 kB/)
  expect(screen.getByRole('button', { name: 'Deploy' })).toBeDisabled()
})

test('a zip is summarised by name and blocked when it is over the zip limit', async () => {
  stubAvailability({})
  const zip: Collection = { kind: 'zip', file: new File([new Uint8Array(2500)], 'site.zip', { type: 'application/zip' }) }
  renderApp(<DeployForm collection={zip} instance={instance} onDeploy={() => {}} onDiscard={() => {}} />)
  expect(screen.getByText('site.zip')).toBeInTheDocument()
  expect(screen.getByRole('alert')).toHaveTextContent(/2\.5 kB.*limit is 1\.0 kB/)
  expect(screen.getByRole('button', { name: 'Deploy' })).toBeDisabled()
})

// Task 5's normalize drops the noise a folder drop carries, so a drop of nothing but .DS_Store or a
// .git directory arrives here as a collection with no files at all. The server refuses an empty
// archive, so offering Deploy would only spend the reader's time.
test('a collection with nothing in it refuses to deploy', async () => {
  stubAvailability({})
  renderApp(<DeployForm collection={summarize([])} instance={instance} onDeploy={() => {}} onDiscard={() => {}} />)
  expect(screen.getByRole('alert')).toHaveTextContent(/nothing to deploy/i)
  expect(screen.getByRole('button', { name: 'Deploy' })).toBeDisabled()
  // The missing index.html warning is noise on top of a collection that has no files at all.
  expect(screen.queryByRole('status', { name: /warning/i })).not.toBeInTheDocument()
})

// The availability check is a courtesy and the server is the authority, so a check that could not be
// made must not be the thing that stops a deploy.
test('a failed availability check says so and still allows the deploy', async () => {
  vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ title: 'Service unavailable', status: 503 }), { status: 503 })))
  const onDeploy = vi.fn()
  renderApp(<DeployForm collection={files} instance={instance} onDeploy={onDeploy} onDiscard={() => {}} />)
  const slug = screen.getByRole('textbox', { name: /site name/i })
  await userEvent.type(slug, 'lunch')
  expect(await screen.findByText(/could not be checked/i)).toBeInTheDocument()
  await userEvent.click(screen.getByRole('button', { name: 'Deploy' }))
  expect(onDeploy).toHaveBeenCalledWith({ slug: 'lunch', retention: '7d', visibility: 'public', publish: true })
})

test('update mode locks the slug and hides retention', async () => {
  stubAvailability({})
  const onDeploy = vi.fn()
  renderApp(<DeployForm collection={files} instance={instance} lockedSlug="lunch" onDeploy={onDeploy} onDiscard={() => {}} />)
  expect(screen.queryByRole('textbox', { name: /site name/i })).not.toBeInTheDocument()
  expect(screen.getByText('lunch')).toBeInTheDocument()
  expect(screen.queryByRole('radio')).not.toBeInTheDocument()
  expect(screen.getByText(/retention .*unchanged.*clock/i)).toBeInTheDocument()
  await userEvent.click(screen.getByRole('button', { name: 'Update' }))
  expect(onDeploy).toHaveBeenCalledWith({ slug: 'lunch', retention: '', visibility: 'public', publish: true })
})

test('discarding is offered next to the summary and beside the deploy button', async () => {
  stubAvailability({})
  const onDiscard = vi.fn()
  renderApp(<DeployForm collection={files} instance={instance} onDeploy={() => {}} onDiscard={onDiscard} />)
  await userEvent.click(screen.getByRole('button', { name: /choose something else/i }))
  await userEvent.click(screen.getByRole('button', { name: 'Cancel' }))
  expect(onDiscard).toHaveBeenCalledTimes(2)
})

// The form a reader comes back to after an upload whose answer was never read has to start from the
// name that went out. An empty field asks the server to generate a name, which is how a second
// attempt at the same archive became a second site, and the field stays editable because the name
// turning out to be somebody else's is one of the things that answer can mean.
test('a name a previous attempt asked for is what the form starts from, and can still be changed', async () => {
  stubAvailability({ lunch: { available: false, reason: 'taken' } })
  const onDeploy = vi.fn()
  renderApp(<DeployForm collection={files} instance={instance} initialSlug="lunch" onDeploy={onDeploy} onDiscard={() => {}} />)
  const slug = screen.getByRole('textbox', { name: /site name/i })
  expect(slug).toHaveValue('lunch')
  // The indicator answers about it without being touched, so a name the first attempt did take says
  // so before anything is sent a second time.
  expect(await screen.findByText(/already in use/i)).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Deploy' })).toBeDisabled()

  await userEvent.clear(slug)
  await userEvent.type(slug, 'lunch-votes')
  expect(await screen.findByText(/available/i)).toBeInTheDocument()
  await userEvent.click(screen.getByRole('button', { name: 'Deploy' }))
  expect(onDeploy).toHaveBeenCalledWith({ slug: 'lunch-votes', retention: '7d', visibility: 'public', publish: true })
})

test('a taken name offers the suggestions and one click takes it', async () => {
  stubAvailability({ taken: { available: false, reason: 'taken', suggestions: ['taken-4', 'taken-27'] } })
  const onDeploy = vi.fn()
  renderApp(<DeployForm collection={files} instance={instance} onDeploy={onDeploy} onDiscard={() => {}} />)
  const slug = screen.getByRole('textbox', { name: /site name/i })
  await userEvent.type(slug, 'taken')
  await screen.findByText(/already in use/i)
  await userEvent.click(screen.getByRole('button', { name: 'Use taken-27' }))
  expect(slug).toHaveValue('taken-27')
  expect(await screen.findByText('Available')).toBeInTheDocument()
})

// A name that is free carries no suggestions, and a name the instance reserves is not one a number
// on the end makes free, so neither is offered alternatives.
test('a free name and a reserved one are offered nothing', async () => {
  stubAvailability({ admin: { available: false, reason: 'reserved', suggestions: ['admin-4'] } })
  renderApp(<DeployForm collection={files} instance={instance} onDeploy={() => {}} onDiscard={() => {}} />)
  const slug = screen.getByRole('textbox', { name: /site name/i })
  await userEvent.type(slug, 'lunch')
  await screen.findByText('Available')
  expect(screen.queryByText(/free instead/i)).not.toBeInTheDocument()

  await userEvent.clear(slug)
  await userEvent.type(slug, 'admin')
  await screen.findByText(/reserved/i)
  expect(screen.queryByText(/free instead/i)).not.toBeInTheDocument()
})

test('publish now is on by default, and visibility is public, and both reach the request', async () => {
  stubAvailability({})
  const onDeploy = vi.fn()
  renderApp(<DeployForm collection={files} instance={instance} onDeploy={onDeploy} onDiscard={() => {}} />)
  expect(screen.getByRole('checkbox', { name: /publish now/i })).toBeChecked()
  expect(screen.getByRole('combobox', { name: /visibility/i })).toHaveValue('public')
  await userEvent.click(screen.getByRole('checkbox', { name: /publish now/i }))
  await userEvent.selectOptions(screen.getByRole('combobox', { name: /visibility/i }), 'restricted')
  await userEvent.click(screen.getByRole('button', { name: 'Deploy' }))
  expect(onDeploy).toHaveBeenCalledWith(expect.objectContaining({ publish: false, visibility: 'restricted' }))
})

// The defaults are the server's own, so a form nobody touches asks for exactly what omitting both
// query parameters would have asked for.
test('an untouched form asks for a published public site', async () => {
  stubAvailability({})
  const onDeploy = vi.fn()
  renderApp(<DeployForm collection={files} instance={instance} onDeploy={onDeploy} onDiscard={() => {}} />)
  await userEvent.click(screen.getByRole('button', { name: 'Deploy' }))
  expect(onDeploy).toHaveBeenCalledWith({ slug: '', retention: '7d', visibility: 'public', publish: true })
})

test('the update form asks about publishing but not about visibility', () => {
  renderApp(<DeployForm collection={files} instance={instance} lockedSlug="lunch" onDeploy={() => {}} onDiscard={() => {}} />)
  expect(screen.getByRole('checkbox', { name: /publish now/i })).toBeInTheDocument()
  expect(screen.queryByRole('combobox', { name: /visibility/i })).not.toBeInTheDocument()
})

// An update's visibility is the site's own and is changed on the site page, so the request carries
// the default rather than a choice, and unticking publish still has to reach it.
test('an unpublished update still carries the choice through', async () => {
  stubAvailability({})
  const onDeploy = vi.fn()
  renderApp(<DeployForm collection={files} instance={instance} lockedSlug="lunch" onDeploy={onDeploy} onDiscard={() => {}} />)
  await userEvent.click(screen.getByRole('checkbox', { name: /publish now/i }))
  await userEvent.click(screen.getByRole('button', { name: 'Update' }))
  expect(onDeploy).toHaveBeenCalledWith({ slug: 'lunch', retention: '', visibility: 'public', publish: false })
})
