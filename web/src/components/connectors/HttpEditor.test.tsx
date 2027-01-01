import { screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test, vi } from 'vitest'
import { connectorServer, httpSource } from '../../test/connectorServer'
import { renderApp } from '../../test/render'
import HttpEditor from './HttpEditor'

afterEach(() => vi.unstubAllGlobals())

function open(tab = 'connection', source = httpSource(), opts: Parameters<typeof connectorServer>[0] = {}) {
  const server = connectorServer({ sources: [source], ...opts })
  const onSaved = vi.fn()
  const onDirty = vi.fn()
  renderApp(<HttpEditor source={source} tab={tab} onSaved={onSaved} onDiscard={() => {}} onDirty={onDirty} />)
  return { server, onSaved, onDirty }
}

const patch = (server: ReturnType<typeof connectorServer>) => server.calls.find((c) => c.method === 'PATCH')

test('a stored credential is shown as set, never as its value', async () => {
  open()
  expect(screen.getByLabelText('Base address')).toHaveValue('https://api.github.com')
  expect(screen.getByRole('button', { name: 'Bearer token' })).toHaveAttribute('aria-pressed', 'true')
  expect(screen.getByText('Set')).toBeInTheDocument()
  expect(screen.queryByLabelText('Token')).toBeNull()
  expect(screen.getByRole('button', { name: 'Replace the token of github' })).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled()
})

test('a change that does not move the credential saves without it', async () => {
  const { server, onSaved, onDirty } = open()
  await userEvent.clear(screen.getByLabelText(/^Note/))
  await userEvent.type(screen.getByLabelText(/^Note/), 'Pull requests too.')
  await userEvent.clear(screen.getByLabelText('Base address'))
  await userEvent.type(screen.getByLabelText('Base address'), 'https://api.github.com/v3')
  expect(screen.queryByLabelText('Token')).toBeNull()
  expect(screen.getByText('Unsaved changes to Connection.')).toBeInTheDocument()
  expect(onDirty).toHaveBeenLastCalledWith(['Connection'])
  await userEvent.click(screen.getByRole('button', { name: 'Save' }))
  await waitFor(() => expect(onSaved).toHaveBeenCalled())
  expect(patch(server)?.body).toEqual({ config: { baseUrl: 'https://api.github.com/v3', auth: 'bearer', note: 'Pull requests too.', docs: 'https://docs.github.com/rest' } })
})

test('another host asks for the credential again, and Save waits for it', async () => {
  const { server, onSaved } = open()
  await userEvent.clear(screen.getByLabelText('Base address'))
  await userEvent.type(screen.getByLabelText('Base address'), 'https://api.example.com')
  expect(screen.getByText('The stored token is not kept: it would be sent somewhere else. Type it again.')).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled()
  await userEvent.type(screen.getByLabelText('Token'), 'new-token')
  await userEvent.click(screen.getByRole('button', { name: 'Save' }))
  await waitFor(() => expect(onSaved).toHaveBeenCalled())
  expect(patch(server)?.body).toMatchObject({ config: { baseUrl: 'https://api.example.com', auth: 'bearer' }, secret: 'new-token' })
})

test('another sign-in or header name asks for the credential again', async () => {
  open()
  await userEvent.click(screen.getByRole('button', { name: 'Header' }))
  await userEvent.type(screen.getByLabelText('Header name'), 'X-Api-Key')
  expect(screen.getByText('The stored token is not kept: it would be sent somewhere else. Type it again.')).toBeInTheDocument()
  expect(screen.getByLabelText('Header value')).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled()
})

test('a source that stops signing in saves with no credential', async () => {
  const { server, onSaved } = open()
  await userEvent.click(screen.getByRole('button', { name: 'None' }))
  expect(screen.queryByText(/Type it again/)).toBeNull()
  await userEvent.click(screen.getByRole('button', { name: 'Save' }))
  await waitFor(() => expect(onSaved).toHaveBeenCalled())
  expect(patch(server)?.body).toEqual({ config: { baseUrl: 'https://api.github.com', auth: 'none', note: 'Issues and pull requests.', docs: 'https://docs.github.com/rest' } })
})

test('Replace opens the field, and what is typed there is saved', async () => {
  const { server, onSaved } = open()
  await userEvent.click(screen.getByRole('button', { name: 'Replace the token of github' }))
  await userEvent.type(screen.getByLabelText('Token'), 'rotated')
  await userEvent.click(screen.getByRole('button', { name: 'Save' }))
  await waitFor(() => expect(onSaved).toHaveBeenCalled())
  expect(patch(server)?.body).toEqual({ config: { baseUrl: 'https://api.github.com', auth: 'bearer', note: 'Issues and pull requests.', docs: 'https://docs.github.com/rest' }, secret: 'rotated' })
})

test('Cancel keeps what is stored and forgets what was typed', async () => {
  const { server, onSaved, onDirty } = open()
  await userEvent.click(screen.getByRole('button', { name: 'Replace the token of github' }))
  await userEvent.type(screen.getByLabelText('Token'), 'typed-by-mistake')
  await userEvent.click(screen.getByRole('button', { name: 'Cancel' }))
  expect(screen.getByText('Set')).toBeInTheDocument()
  expect(onDirty).toHaveBeenLastCalledWith([])
  await userEvent.clear(screen.getByLabelText(/^Note/))
  await userEvent.click(screen.getByRole('button', { name: 'Save' }))
  await waitFor(() => expect(onSaved).toHaveBeenCalled())
  expect(patch(server)?.body).not.toHaveProperty('secret')
})

test('a credential typed for another address is forgotten when the address goes back', async () => {
  open()
  const url = screen.getByLabelText('Base address')
  await userEvent.clear(url)
  await userEvent.type(url, 'https://other.example.com')
  await userEvent.type(screen.getByLabelText('Token'), 'for-the-other-host')
  await userEvent.clear(url)
  await userEvent.type(url, 'https://api.github.com')
  expect(screen.getByText('Set')).toBeInTheDocument()
  await userEvent.clear(url)
  await userEvent.type(url, 'https://third.example.com')
  expect(screen.getByLabelText('Token')).toHaveValue('')
  expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled()
})

test('a source already on the private network can be taken off it where the instance no longer allows one', async () => {
  const { server, onSaved } = open('connection', httpSource({}, { private: true }), { http: { allowPrivate: false } })
  const tick = await screen.findByRole('checkbox', { name: 'On our private network' })
  await screen.findByText('This instance no longer lets a source reach the private network. Untick this to save.')
  expect(tick).toBeChecked()
  expect(tick).toBeEnabled()
  await userEvent.click(tick)
  expect(tick).toBeDisabled()
  await userEvent.click(screen.getByRole('button', { name: 'Save' }))
  await waitFor(() => expect(onSaved).toHaveBeenCalled())
  expect((patch(server)!.body as { config: Record<string, unknown> }).config).not.toHaveProperty('private')
})

test('fixed headers that are stored survive an edit of something else', async () => {
  const { server, onSaved } = open('connection', httpSource({}, { headers: { Accept: 'application/vnd.github+json', 'X-Api-Version': '2022-11-28' } }))
  expect(screen.getByLabelText('Header 1 name')).toHaveValue('Accept')
  expect(screen.getByLabelText('Header 2 value')).toHaveValue('2022-11-28')
  await userEvent.clear(screen.getByLabelText(/^Note/))
  await userEvent.click(screen.getByRole('button', { name: 'Save' }))
  await waitFor(() => expect(onSaved).toHaveBeenCalled())
  expect((patch(server)!.body as { config: Record<string, unknown> }).config.headers).toEqual({ Accept: 'application/vnd.github+json', 'X-Api-Version': '2022-11-28' })
})

test('Test on a source whose address moved waits for the credential', async () => {
  const { server } = open()
  await userEvent.clear(screen.getByLabelText('Base address'))
  await userEvent.type(screen.getByLabelText('Base address'), 'https://other.example.com')
  await userEvent.click(screen.getByRole('button', { name: 'Test' }))
  expect(screen.getByText('Add a token to test first.')).toBeInTheDocument()
  expect(screen.getByLabelText('Token')).toHaveFocus()
  expect(server.calls.some((c) => c.url.startsWith('/api/v1/admin/connectors/test'))).toBe(false)
})

test('on another tab, Save says what it waits for', async () => {
  const source = httpSource()
  const server = connectorServer({ sources: [source] })
  void server
  const view = renderApp(<HttpEditor source={source} tab="connection" onSaved={() => {}} onDiscard={() => {}} onDirty={() => {}} />)
  await userEvent.clear(screen.getByLabelText('Base address'))
  await userEvent.type(screen.getByLabelText('Base address'), 'https://other.example.com')
  view.rerender(<HttpEditor source={source} tab="limits" onSaved={() => {}} onDiscard={() => {}} onDirty={() => {}} />)
  expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled()
  expect(screen.getByText('Type the token again on Connection to save.')).toBeInTheDocument()
})

test('Test on a stored source uses its stored credential', async () => {
  const { server } = open('connection', httpSource(), { test: { ok: true, status: 204, tookMs: 12 } })
  await userEvent.click(screen.getByRole('button', { name: 'Test' }))
  expect(await screen.findByText('Answered 204 in 12 ms.')).toBeInTheDocument()
  const sent = server.calls.find((c) => c.url.startsWith('/api/v1/admin/connectors/test'))
  expect(sent?.url).toBe('/api/v1/admin/connectors/test?source=API1')
  expect(sent?.body).not.toHaveProperty('secret')
})

test('the limits are an API source\'s: no rows, and calls at once', async () => {
  const { server, onSaved, onDirty } = open('limits')
  expect(screen.queryByLabelText('Rows per answer')).toBeNull()
  expect(screen.getByLabelText('Default cache time')).toHaveValue('15')
  await userEvent.clear(screen.getByLabelText('Calls at once'))
  await userEvent.type(screen.getByLabelText('Calls at once'), '8')
  expect(onDirty).toHaveBeenLastCalledWith(['Limits'])
  await userEvent.click(screen.getByRole('button', { name: 'Save' }))
  await waitFor(() => expect(onSaved).toHaveBeenCalled())
  expect(patch(server)?.body).toEqual({ maxConcurrent: 8 })
})

test('a refusal from the server is said, and nothing is marked saved', async () => {
  const { onSaved } = open('connection', httpSource(), { refuse: 'Type the credential again: it would be sent to another address.' })
  await userEvent.clear(screen.getByLabelText(/^Note/))
  await userEvent.click(screen.getByRole('button', { name: 'Save' }))
  expect(await screen.findByRole('alert')).toHaveTextContent('Type the credential again: it would be sent to another address.')
  expect(onSaved).not.toHaveBeenCalled()
})

test('neither tab of another kind draws anything', () => {
  open('grants')
  expect(screen.queryByLabelText('Base address')).toBeNull()
  expect(screen.queryByRole('button', { name: 'Save' })).toBeNull()
})

test('a token typed to replace the stored one is forgotten when the address moves', async () => {
  const { server, onSaved } = open()
  await userEvent.click(screen.getByRole('button', { name: 'Replace the token of github' }))
  await userEvent.type(screen.getByLabelText('Token'), 'for-github')
  const url = screen.getByLabelText('Base address')
  await userEvent.clear(url)
  await userEvent.type(url, 'https://api.example.com')
  expect(screen.getByLabelText('Token')).toHaveValue('')
  expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled()
  expect(onSaved).not.toHaveBeenCalled()
  expect(patch(server)).toBeUndefined()
})

test('a token typed for one address is forgotten when the address moves again', async () => {
  open()
  const url = screen.getByLabelText('Base address')
  await userEvent.clear(url)
  await userEvent.type(url, 'https://b.example.com')
  await userEvent.type(screen.getByLabelText('Token'), 'for-b')
  await userEvent.type(url, '/v2')
  expect(screen.getByLabelText('Token')).toHaveValue('for-b')
  await userEvent.clear(url)
  await userEvent.type(url, 'https://c.example.com')
  expect(screen.getByLabelText('Token')).toHaveValue('')
})

test('a typed token stays through an edit that moves nothing, also while the address is unfinished', async () => {
  open()
  const url = screen.getByLabelText('Base address')
  await userEvent.clear(url)
  await userEvent.type(url, 'api.example.com')
  await userEvent.type(screen.getByLabelText('Token'), 'for-example')
  await userEvent.type(screen.getByLabelText(/^Note/), '!')
  expect(screen.getByLabelText('Token')).toHaveValue('for-example')
})

test('a limit that is not a number is refused before it is sent', async () => {
  const { server, onSaved } = open('limits')
  const size = screen.getByLabelText(/^Size per answer/)
  await userEvent.clear(size)
  await userEvent.type(size, '1..2')
  await userEvent.click(screen.getByRole('button', { name: 'Save' }))
  expect(await screen.findByText('Size per answer must be a number above zero.')).toBeInTheDocument()
  expect(size).toHaveFocus()
  expect(patch(server)).toBeUndefined()
  expect(onSaved).not.toHaveBeenCalled()
})

test('an empty limit and a part of a call are refused', async () => {
  const { server } = open('limits')
  const timeout = screen.getByLabelText(/^Timeout/)
  await userEvent.clear(timeout)
  await userEvent.click(screen.getByRole('button', { name: 'Save' }))
  expect(await screen.findByText('Timeout must be a number above zero.')).toBeInTheDocument()
  await userEvent.type(timeout, '20')
  const calls = screen.getByLabelText(/^Calls at once/)
  await userEvent.clear(calls)
  await userEvent.type(calls, '1.5')
  await userEvent.click(screen.getByRole('button', { name: 'Save' }))
  expect(await screen.findByText('Calls at once must be a whole number, 1 or more.')).toBeInTheDocument()
  expect(patch(server)).toBeUndefined()
})

test('a limit that was not touched is not judged: only what changed is checked and sent', async () => {
  // 90 seconds is stored as 1m30s, which the Timeout field cannot show, and 40 kB rounds to 0 MB.
  const { server, onSaved } = open('limits', httpSource({ timeout: '1m30s', maxBytes: 40000 }))
  const calls = screen.getByLabelText(/^Calls at once/)
  await userEvent.clear(calls)
  await userEvent.type(calls, '7')
  await userEvent.click(screen.getByRole('button', { name: 'Save' }))
  await waitFor(() => expect(onSaved).toHaveBeenCalled())
  expect(patch(server)?.body).toEqual({ maxConcurrent: 7 })
})
