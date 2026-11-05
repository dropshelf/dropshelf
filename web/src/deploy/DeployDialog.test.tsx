import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test, vi } from 'vitest'
import DeployDialog from './DeployDialog'
import { checkCollection } from '../lib/checks'
import type { Collection } from '../lib/collect'
import { instance } from '../test/fixtures'
import { renderApp } from '../test/render'

afterEach(() => {
  vi.unstubAllGlobals()
  localStorage.clear()
})

function serveSlug(answer: unknown) {
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL) => {
      if (String(input).includes('/api/v1/slugs/')) return new Response(JSON.stringify(answer))
      return new Response('{}', { status: 404 })
    }),
  )
}

const folder = (paths: string[]): Collection => {
  const files = paths.map((path) => ({ path, file: new File(['xx'], path.split('/').pop() ?? path) }))
  const root = paths[0].includes('/') ? paths[0].split('/')[0] : ''
  return { kind: 'files', files, totalBytes: files.length * 2, hasIndex: paths.includes(root ? `${root}/index.html` : 'index.html') }
}

function mount(collection: Collection, over: Partial<Parameters<typeof DeployDialog>[0]> = {}) {
  const onPut = vi.fn()
  const onUseRoot = vi.fn()
  const onChooseAnother = vi.fn()
  renderApp(
    <DeployDialog pending={{ collection, forSlug: null, check: checkCollection(collection, instance.limits) }} instance={instance} onPut={onPut} onDiscard={() => {}} onUseRoot={onUseRoot} onChooseAnother={onChooseAnother} {...over} />,
  )
  return { onPut, onUseRoot, onChooseAnother, dialog: screen.getByRole('dialog', { name: 'Put a folder online' }) }
}

test('prefills the name from the folder, shows the defaults line and puts it online on Enter', async () => {
  serveSlug({ available: true })
  const { onPut, dialog } = mount(folder(['My Site/index.html', 'My Site/a.css']))
  const name = within(dialog).getByRole('textbox', { name: 'Address' })
  expect(name).toHaveValue('my-site')
  expect(dialog).toHaveTextContent('My Site')
  expect(dialog).toHaveTextContent('2 files')
  expect(dialog).toHaveTextContent('Keep for 1 month · Public')
  expect(await within(dialog).findByText('Available')).toBeInTheDocument()
  await userEvent.type(name, '{Enter}')
  expect(onPut).toHaveBeenCalledWith({ slug: 'my-site', retention: '30d', visibility: 'public' })
})

test('Change reveals Keep for and Who can see it and remembers them', async () => {
  serveSlug({ available: true })
  const { onPut, dialog } = mount(folder(['dist/index.html']))
  await userEvent.click(within(dialog).getByRole('button', { name: 'Change' }))
  await userEvent.click(within(dialog).getByRole('radio', { name: '1 week' }))
  await userEvent.click(within(dialog).getByRole('radio', { name: 'Restricted' }))
  expect(localStorage.getItem('od.deploy.retention')).toBe('"7d"')
  expect(localStorage.getItem('od.deploy.visibility')).toBe('"restricted"')
  await within(dialog).findByText('Available')
  await userEvent.click(within(dialog).getByRole('button', { name: 'Put it online' }))
  expect(onPut).toHaveBeenCalledWith({ slug: 'dist', retention: '7d', visibility: 'restricted' })
})

test('a failed check disables Put it online and focuses the one button', async () => {
  serveSlug({ available: true })
  const { onUseRoot, dialog } = mount(folder(['portfolio/dist/index.html', 'portfolio/dist/a.css']))
  expect(within(dialog).getByRole('alert')).toHaveTextContent('No index.html at the top of portfolio. It is in portfolio/dist.')
  const use = within(dialog).getByRole('button', { name: 'Use dist' })
  expect(use).toHaveFocus()
  expect(within(dialog).getByRole('button', { name: 'Put it online' })).toBeDisabled()
  await userEvent.click(use)
  expect(onUseRoot).toHaveBeenCalled()
})

test('a taken name shows the free ones, and a reserved one is refused', async () => {
  serveSlug({ available: false, reason: 'taken', suggestions: ['my-site-2', 'my-site-3'] })
  const { dialog } = mount(folder(['My Site/index.html']))
  expect(await within(dialog).findByText('Already in use by another drop.')).toBeInTheDocument()
  await userEvent.click(within(dialog).getByRole('button', { name: 'Use my-site-2' }))
  expect(within(dialog).getByRole('textbox', { name: 'Address' })).toHaveValue('my-site-2')
})

test('an empty address is fine: the server picks one', async () => {
  serveSlug({ available: true })
  const { onPut, dialog } = mount(folder(['index.html']))
  expect(within(dialog).getByRole('textbox', { name: 'Address' })).toHaveValue('')
  expect(dialog).toHaveTextContent('Leave this empty and the server picks an address.')
  await userEvent.click(within(dialog).getByRole('button', { name: 'Put it online' }))
  expect(onPut).toHaveBeenCalledWith({ slug: '', retention: '30d', visibility: 'public' })
})

const page = '<html><head><title>Lunch vote</title><meta name="description" content="Where we eat"></head></html>'
const folderWithPage = (html: string): Collection => {
  const files = [{ path: 'index.html', file: new File([html], 'index.html', { type: 'text/html' }) }]
  return { kind: 'files', files, totalBytes: html.length, hasIndex: true }
}

// Behind Change there are two optional fields, Name and Description, prefilled from the folder's
// index.html (design 2026-10-18 section 2). What the dialog sends: a field that was prefilled or
// typed into goes as it stands (cleared is "", which the server stores as none); a field that is
// empty and was never touched goes as undefined, so the server takes the page's.
test("Change reveals Name and Description, prefilled from the folder's index.html, and put carries them", async () => {
  serveSlug({ available: true })
  const { onPut } = mount(folderWithPage(page))
  await userEvent.click(screen.getByRole('button', { name: 'Change' }))
  expect(await screen.findByDisplayValue('Lunch vote')).toBeInTheDocument()
  expect(screen.getByRole('textbox', { name: 'Description' })).toHaveValue('Where we eat')
  await userEvent.click(screen.getByRole('button', { name: 'Put it online' }))
  // The name goes with the create for free; an untouched description is left to the server's own
  // fill from the same page, which saves a second request.
  expect(onPut).toHaveBeenCalledWith(expect.objectContaining({ name: 'Lunch vote' }))
  expect(onPut.mock.calls[0][0].description).toBeUndefined()
})

test('an edited description is sent', async () => {
  serveSlug({ available: true })
  const { onPut } = mount(folderWithPage(page))
  await userEvent.click(screen.getByRole('button', { name: 'Change' }))
  const description = await screen.findByDisplayValue('Where we eat')
  await userEvent.type(description, ' on Fridays')
  await userEvent.click(screen.getByRole('button', { name: 'Put it online' }))
  expect(onPut).toHaveBeenCalledWith(expect.objectContaining({ description: 'Where we eat on Fridays' }))
})

// While the instance has not turned private on, the dialog does not offer it.
test('Private is not offered while the instance has not turned it on', async () => {
  serveSlug({ available: true })
  const { dialog } = mount(folder(['dist/index.html']), { instance: { ...instance, visibility: { allowPrivate: false } } })
  await userEvent.click(within(dialog).getByRole('button', { name: 'Change' }))
  expect(within(dialog).getByRole('radio', { name: 'Restricted' })).toBeInTheDocument()
  expect(within(dialog).queryByRole('radio', { name: 'Private' })).not.toBeInTheDocument()
})

test('a cleared prefilled name is sent empty, and an untouched empty one is not sent', async () => {
  serveSlug({ available: true })
  const first = mount(folderWithPage(page))
  await userEvent.click(screen.getByRole('button', { name: 'Change' }))
  await screen.findByDisplayValue('Lunch vote')
  await userEvent.clear(screen.getByRole('textbox', { name: 'Name' }))
  await userEvent.click(screen.getByRole('button', { name: 'Put it online' }))
  expect(first.onPut).toHaveBeenCalledWith(expect.objectContaining({ name: '' }))
})

test('an untouched empty name on a folder without a title is not sent', async () => {
  serveSlug({ available: true })
  const { onPut } = mount(folderWithPage('<h1>no title</h1>'))
  await userEvent.click(screen.getByRole('button', { name: 'Change' }))
  await userEvent.click(screen.getByRole('button', { name: 'Put it online' }))
  const req = onPut.mock.calls[0][0]
  expect(req.name).toBeUndefined()
  expect(req.description).toBeUndefined()
})

test('Change offers Private, and put carries it', async () => {
  serveSlug({ available: true })
  const { onPut, dialog } = mount(folder(['dist/index.html']))
  await userEvent.click(within(dialog).getByRole('button', { name: 'Change' }))
  await userEvent.click(within(dialog).getByRole('radio', { name: 'Private' }))
  expect(dialog).toHaveTextContent('Only you and admins can open it.')
  expect(localStorage.getItem('od.deploy.visibility')).toBe('"private"')
  await within(dialog).findByText('Available')
  await userEvent.click(within(dialog).getByRole('button', { name: 'Put it online' }))
  expect(onPut).toHaveBeenCalledWith(expect.objectContaining({ visibility: 'private' }))
})

// The prefill reads the folder's root index.html as the server would: bytes that are not UTF-8 give
// no prefill rather than replacement characters, and a page deeper in the folder is not the root's.
test('a page that is not UTF-8 prefills nothing', async () => {
  serveSlug({ available: true })
  const latin1 = new Uint8Array([...new TextEncoder().encode('<title>caf'), 0xe9, ...new TextEncoder().encode('</title>')])
  const files = [{ path: 'index.html', file: new File([latin1], 'index.html', { type: 'text/html' }) }]
  mount({ kind: 'files', files, totalBytes: latin1.length, hasIndex: true })
  await userEvent.click(screen.getByRole('button', { name: 'Change' }))
  await new Promise((r) => setTimeout(r, 50))
  expect(screen.getByRole('textbox', { name: 'Name' })).toHaveValue('')
})

test('the prefill comes from the root index.html, not one deeper in the folder', async () => {
  serveSlug({ available: true })
  const files = [
    { path: 'dist/about/index.html', file: new File(['<title>About</title>'], 'index.html', { type: 'text/html' }) },
    { path: 'dist/index.html', file: new File(['<title>Lunch vote</title>'], 'index.html', { type: 'text/html' }) },
  ]
  mount({ kind: 'files', files, totalBytes: 40, hasIndex: true })
  await userEvent.click(screen.getByRole('button', { name: 'Change' }))
  expect(await screen.findByDisplayValue('Lunch vote')).toBeInTheDocument()
})

// A Private remembered from when the instance allowed it is not offered or sent once it no longer
// does: the dialog falls back to Restricted, the nearest choice it does offer.
test('a remembered Private falls back to Restricted while the instance does not allow it', async () => {
  serveSlug({ available: true })
  localStorage.setItem('od.deploy.visibility', '"private"')
  const { onPut, dialog } = mount(folder(['dist/index.html']), { instance: { ...instance, visibility: { allowPrivate: false } } })
  expect(dialog).toHaveTextContent('Keep for 1 month · Restricted')
  await within(dialog).findByText('Available')
  await userEvent.click(within(dialog).getByRole('button', { name: 'Put it online' }))
  expect(onPut).toHaveBeenCalledWith(expect.objectContaining({ visibility: 'restricted' }))
})
