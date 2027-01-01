import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { Route, Routes, useLocation } from 'react-router'
import { afterEach, expect, test, vi } from 'vitest'
import { connectorServer } from '../../test/connectorServer'
import { renderApp } from '../../test/render'
import HttpAddPanel from './HttpAddPanel'

afterEach(() => vi.unstubAllGlobals())

function Where() {
  const l = useLocation()
  return <p data-testid="where">{l.pathname}</p>
}

async function open(opts: Parameters<typeof connectorServer>[0] = {}) {
  const server = connectorServer({ sources: [], ...opts })
  renderApp(
    <Routes>
      <Route path="/admin/connectors/new-http" element={<HttpAddPanel />} />
      <Route path="*" element={<Where />} />
    </Routes>,
    { route: '/admin/connectors/new-http' },
  )
  const dialog = await screen.findByRole('dialog', { name: 'Add HTTP API' })
  return { server, dialog, d: within(dialog) }
}

test('the sign-in chosen decides which fields are asked', async () => {
  const { d } = await open()
  const signIn = d.getByRole('group', { name: 'Sign-in' })
  expect(within(signIn).getAllByRole('button').map((r) => r.textContent)).toEqual(['None', 'Bearer token', 'Basic', 'Header'])
  expect(within(signIn).getByRole('button', { name: 'Bearer token' })).toHaveAttribute('aria-pressed', 'true')
  expect(d.getByLabelText('Token')).toHaveAttribute('type', 'password')
  expect(d.queryByLabelText('User')).toBeNull()

  await userEvent.click(within(signIn).getByRole('button', { name: 'Basic' }))
  expect(d.getByLabelText('User')).toBeInTheDocument()
  expect(d.getByLabelText('Password')).toHaveAttribute('type', 'password')
  expect(d.queryByLabelText('Token')).toBeNull()

  await userEvent.click(within(signIn).getByRole('button', { name: 'Header' }))
  expect(d.getByLabelText('Header name')).toBeInTheDocument()
  expect(d.getByLabelText('Header value')).toHaveAttribute('type', 'password')

  await userEvent.click(within(signIn).getByRole('button', { name: 'None' }))
  expect(d.queryByLabelText('Token')).toBeNull()
  expect(d.queryByLabelText('Password')).toBeNull()
  expect(d.queryByLabelText('Header value')).toBeNull()
})

test('adding sends the kind, its fields and the credential, and opens the new source at its grants', async () => {
  const { server, d } = await open()
  await userEvent.type(d.getByLabelText('Name'), 'github')
  await userEvent.type(d.getByLabelText('Base address'), 'https://api.github.com/')
  await userEvent.type(d.getByLabelText('Token'), 'mark-token')
  await userEvent.click(d.getByRole('button', { name: 'Add header' }))
  await userEvent.type(d.getByLabelText('Header 1 name'), 'Accept')
  await userEvent.type(d.getByLabelText('Header 1 value'), 'application/vnd.github+json')
  await userEvent.click(d.getByRole('button', { name: 'Add header' }))
  await userEvent.click(d.getByRole('button', { name: 'Remove header 2' }))
  await userEvent.type(d.getByLabelText(/^Note/), 'Issues only.')
  await userEvent.type(d.getByLabelText(/^Check path/), '/rate_limit')
  await userEvent.click(d.getByRole('button', { name: 'Add source' }))
  await waitFor(() => expect(screen.getByTestId('where')).toHaveTextContent('/admin/connectors/sources/github/grants'))
  const sent = server.calls.find((c) => c.method === 'POST' && c.url === '/api/v1/admin/connectors')
  expect(sent?.body).toEqual({
    name: 'github',
    driver: 'http',
    config: { baseUrl: 'https://api.github.com/', auth: 'bearer', headers: { Accept: 'application/vnd.github+json' }, checkPath: '/rate_limit', note: 'Issues only.' },
    secret: 'mark-token',
  })
})

test('a source that signs in with nothing sends no credential', async () => {
  const { server, d } = await open()
  await userEvent.type(d.getByLabelText('Name'), 'status')
  await userEvent.type(d.getByLabelText('Base address'), 'https://status.example.com')
  await userEvent.click(d.getByRole('button', { name: 'None' }))
  await userEvent.click(d.getByRole('button', { name: 'Add source' }))
  await waitFor(() => expect(server.calls.some((c) => c.method === 'POST' && c.url === '/api/v1/admin/connectors')).toBe(true))
  expect(server.calls.find((c) => c.method === 'POST' && c.url === '/api/v1/admin/connectors')?.body).toEqual({ name: 'status', driver: 'http', config: { baseUrl: 'https://status.example.com', auth: 'none' } })
})

test('what is missing is said before anything is sent, and the focus goes to it', async () => {
  const { server, d } = await open()
  await userEvent.click(d.getByRole('button', { name: 'Add source' }))
  expect(d.getByText('Name the source first.')).toBeInTheDocument()
  await userEvent.type(d.getByLabelText('Name'), 'github')
  await userEvent.click(d.getByRole('button', { name: 'Add source' }))
  expect(d.getByText('Add a base address and a token first.')).toBeInTheDocument()
  expect(d.getByLabelText('Base address')).toHaveFocus()
  expect(server.calls.some((c) => c.method === 'POST')).toBe(false)
})

test('a refusal from the server is said in the form, and a taken name under the name', async () => {
  const { d } = await open({ refuse: 'The base address is https, unless this instance allows http.' })
  await userEvent.type(d.getByLabelText('Name'), 'github')
  await userEvent.type(d.getByLabelText('Base address'), 'http://api.example.com')
  await userEvent.type(d.getByLabelText('Token'), 'x')
  await userEvent.click(d.getByRole('button', { name: 'Add source' }))
  expect(await d.findByRole('alert')).toHaveTextContent('The base address is https, unless this instance allows http.')
})

test('a taken name is said under the name', async () => {
  const { httpSource } = await import('../../test/connectorServer')
  const { d } = await open({ sources: [httpSource()] })
  await userEvent.type(d.getByLabelText('Name'), 'github')
  await userEvent.type(d.getByLabelText('Base address'), 'https://api.example.com')
  await userEvent.type(d.getByLabelText('Token'), 'x')
  await userEvent.click(d.getByRole('button', { name: 'Add source' }))
  expect(await d.findByText('A source called github already exists.')).toBeInTheDocument()
  expect(d.getByLabelText('Name')).toHaveFocus()
})

test('Test says what the API answered', async () => {
  const { server, d } = await open({ test: { ok: true, status: 200, tookMs: 84 } })
  await userEvent.type(d.getByLabelText('Base address'), 'https://api.github.com')
  await userEvent.type(d.getByLabelText('Token'), 'mark-token')
  await userEvent.click(d.getByRole('button', { name: 'Test' }))
  expect(await d.findByText('Answered 200 in 84 ms.')).toBeInTheDocument()
  const sent = server.calls.find((c) => c.url.startsWith('/api/v1/admin/connectors/test'))
  expect(sent?.body).toMatchObject({ driver: 'http', config: { baseUrl: 'https://api.github.com', auth: 'bearer' }, secret: 'mark-token' })
})

test('Test says a refused credential and any other failure in the API words', async () => {
  const refused = await open({ test: { ok: false, status: 401, tookMs: 40, error: 'the credential was refused' } })
  await userEvent.type(refused.d.getByLabelText('Base address'), 'https://api.github.com')
  await userEvent.type(refused.d.getByLabelText('Token'), 'wrong')
  await userEvent.click(refused.d.getByRole('button', { name: 'Test' }))
  expect(await refused.d.findByText('The credential was refused (401).')).toBeInTheDocument()
})

test('Test says in the server\'s words what else went wrong', async () => {
  const { d } = await open({ test: { ok: false, error: "the address is not one this server may call: 169.254.169.254 is a cloud's metadata address" } })
  await userEvent.type(d.getByLabelText('Base address'), 'https://metadata.example.com')
  await userEvent.type(d.getByLabelText('Token'), 'x')
  await userEvent.click(d.getByRole('button', { name: 'Test' }))
  expect(await d.findByText("The address is not one this server may call: 169.254.169.254 is a cloud's metadata address.")).toBeInTheDocument()
  expect(d.queryByText('No answer from the API.')).toBeNull()
})

test('an answer that is not a success is said with its status, not as no answer', async () => {
  const { d } = await open({ test: { ok: false, status: 404, tookMs: 20, error: 'the API answered 404' } })
  await userEvent.type(d.getByLabelText('Base address'), 'https://api.example.com')
  await userEvent.type(d.getByLabelText('Token'), 'x')
  await userEvent.click(d.getByRole('button', { name: 'Test' }))
  expect(await d.findByText('The API answered 404.')).toBeInTheDocument()
})

test('an API that asks for a credential from a source that sends none is said so', async () => {
  const { d } = await open({ test: { ok: false, status: 401, error: 'the API asked for a credential, and this source sends none' } })
  await userEvent.type(d.getByLabelText('Base address'), 'https://api.example.com')
  await userEvent.click(d.getByRole('button', { name: 'None' }))
  await userEvent.click(d.getByRole('button', { name: 'Test' }))
  expect(await d.findByText('The API asked for a credential, and this source sends none.')).toBeInTheDocument()
  expect(d.queryByText(/The credential was refused/)).toBeNull()
})

test('a result is about the fields it was asked with: changing one takes it away', async () => {
  const { d } = await open({ test: { ok: true, status: 200, tookMs: 84 } })
  await userEvent.type(d.getByLabelText('Base address'), 'https://api.github.com')
  await userEvent.type(d.getByLabelText('Token'), 'mark-token')
  await userEvent.click(d.getByRole('button', { name: 'Test' }))
  expect(await d.findByText('Answered 200 in 84 ms.')).toBeInTheDocument()
  await userEvent.type(d.getByLabelText('Base address'), '/v2')
  expect(d.queryByText('Answered 200 in 84 ms.')).toBeNull()
})

test('Test waits for fixed headers that are wrong', async () => {
  const { server, d } = await open()
  await userEvent.type(d.getByLabelText('Base address'), 'https://api.github.com')
  await userEvent.type(d.getByLabelText('Token'), 'x')
  await userEvent.click(d.getByRole('button', { name: 'Add header' }))
  await userEvent.type(d.getByLabelText('Header 1 name'), 'Cookie')
  expect(d.getByText('The credential is set under Sign-in, not here.')).toBeInTheDocument()
  await userEvent.click(d.getByRole('button', { name: 'Test' }))
  expect(d.getByText('Fix the fixed headers to test first.')).toBeInTheDocument()
  expect(server.calls.some((c) => c.url.startsWith('/api/v1/admin/connectors/test'))).toBe(false)
})

test('what a sign-in needs is asked for before anything is sent', async () => {
  const { server, d } = await open()
  await userEvent.type(d.getByLabelText('Name'), 'jira')
  await userEvent.type(d.getByLabelText('Base address'), 'https://jira.example.com')
  await userEvent.click(d.getByRole('button', { name: 'Basic' }))
  await userEvent.type(d.getByLabelText('Password'), 'x')
  await userEvent.click(d.getByRole('button', { name: 'Add source' }))
  expect(d.getByText('Add a user first.')).toBeInTheDocument()
  expect(d.getByLabelText('User')).toHaveFocus()
  await userEvent.click(d.getByRole('button', { name: 'Header' }))
  await userEvent.type(d.getByLabelText('Header value'), 'x')
  await userEvent.click(d.getByRole('button', { name: 'Add source' }))
  expect(d.getByText('Add a header name first.')).toBeInTheDocument()
  expect(server.calls.some((c) => c.method === 'POST')).toBe(false)
})

test('a credential typed for one sign-in is not carried to another', async () => {
  const { d } = await open()
  await userEvent.type(d.getByLabelText('Token'), 'a-bearer-token')
  await userEvent.click(d.getByRole('button', { name: 'Basic' }))
  expect(d.getByLabelText('Password')).toHaveValue('')
})

test('an address with no TLS says what is sent in the clear only when something is', async () => {
  const { d } = await open({ http: { allowHttp: true, allowPrivate: true } })
  await userEvent.type(d.getByLabelText('Base address'), 'http://status.internal')
  await userEvent.click(d.getByRole('button', { name: 'None' }))
  expect(d.getByText('This address has no TLS.')).toBeInTheDocument()
  expect(d.queryByText(/The credential is sent/)).toBeNull()
})

test('the private network tick is off, with its reason, where the instance forbids it', async () => {
  const { d } = await open({ http: { allowPrivate: false } })
  // What the instance allows is read after the window opens.
  expect(await d.findByText('This instance does not let a source reach the private network.')).toBeInTheDocument()
  expect(d.getByRole('checkbox', { name: 'On our private network' })).toBeDisabled()
})

test('an address with no TLS is warned about where the instance allows one, and refused where it does not', async () => {
  const allowed = await open({ http: { allowHttp: true, allowPrivate: true } })
  await userEvent.type(allowed.d.getByLabelText('Base address'), 'http://api.internal')
  expect(allowed.d.getByText('This address has no TLS. The credential is sent to it as it is.')).toBeInTheDocument()
})

test('an address with no TLS is refused where the instance takes https only', async () => {
  const { d } = await open()
  await userEvent.type(d.getByLabelText('Base address'), 'http://api.internal')
  expect(d.getByText('This instance takes https addresses only.')).toBeInTheDocument()
})

test('closing with something typed asks first', async () => {
  const { d } = await open()
  await userEvent.type(d.getByLabelText('Name'), 'github')
  await userEvent.click(d.getByRole('button', { name: 'Cancel' }))
  expect(d.getByText('Close without saving? github is not added.')).toBeInTheDocument()
  await userEvent.click(d.getByRole('button', { name: 'Keep editing' }))
  expect(d.getByLabelText('Name')).toHaveValue('github')
})

test('while the source is being added, nothing offers to close without it', async () => {
  const { d } = await open()
  // Hold the answer to the add, so the window is caught between the click and the new source.
  const real = globalThis.fetch
  let release = () => {}
  const held = new Promise<void>((r) => (release = r))
  vi.stubGlobal('fetch', async (input: RequestInfo | URL, init?: RequestInit) => {
    if (init?.method === 'POST' && String(input).endsWith('/api/v1/admin/connectors')) await held
    return real(input, init)
  })
  await userEvent.type(d.getByLabelText('Name'), 'github')
  await userEvent.type(d.getByLabelText('Base address'), 'https://api.github.com')
  await userEvent.type(d.getByLabelText('Token'), 'mark-token')
  await userEvent.click(d.getByRole('button', { name: 'Add source' }))
  await userEvent.keyboard('{Escape}')
  expect(d.queryByText(/Close without saving\?/)).toBeNull()
  await userEvent.click(d.getByRole('button', { name: 'Close' }))
  expect(d.queryByText(/Close without saving\?/)).toBeNull()
  expect(screen.getByRole('dialog', { name: 'Add HTTP API' })).toBeInTheDocument()
  release()
  await waitFor(() => expect(screen.getByTestId('where')).toHaveTextContent('/admin/connectors/sources/github/grants'))
})
