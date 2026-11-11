import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test, vi } from 'vitest'
import DetailsForm from './DetailsForm'
import { drop, instance } from '../../test/fixtures'
import { renderApp } from '../../test/render'

afterEach(() => vi.unstubAllGlobals())

// calls are the PATCH bodies; a name check (GET /slugs/{name}) answers available, apart from "taken".
function serve(answer: (body: Record<string, unknown>) => Response) {
  const calls: Record<string, unknown>[] = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input)
      if (url.includes('/api/v1/slugs/')) return new Response(JSON.stringify(url.endsWith('/taken') ? { available: false, reason: 'taken', suggestions: ['taken-2'] } : { available: true }))
      const body = init?.body ? (JSON.parse(String(init.body)) as Record<string, unknown>) : {}
      calls.push(body)
      return answer(body)
    }),
  )
  return calls
}
const form = (d: ReturnType<typeof drop>, onRenamed = vi.fn()) => renderApp(<DetailsForm drop={d} instance={instance} onRenamed={onRenamed} />)

const named = drop('lunch', { name: 'Lunch vote', description: 'Where we eat' })
const ok = (body: Record<string, unknown>) => new Response(JSON.stringify({ ...named, ...body }), { status: 200 })

// Details, the first section of the viewer's Settings: name, address and description, one Save.
// Save waits for a change and sends the typed fields in one PATCH; an empty field is sent as "".
test('Save waits for a change and sends both fields in one PATCH', async () => {
  const calls = serve(ok)
  form(named)
  const save = screen.getByRole('button', { name: 'Save' })
  expect(save).toBeDisabled()
  await userEvent.type(screen.getByRole('textbox', { name: 'Name' }), ' 2')
  expect(save).toBeEnabled()
  await userEvent.click(save)
  await waitFor(() => expect(calls).toEqual([{ name: 'Lunch vote 2', description: 'Where we eat' }]))
  await waitFor(() => expect(save).toBeDisabled())
})

test('clearing both sends empty strings, and a refusal shows under the form', async () => {
  const calls = serve((body) => (body.name === '' ? new Response(JSON.stringify({ type: 'about:blank', title: 'Invalid name', status: 400, detail: 'The name may not be empty here.' }), { status: 400, headers: { 'Content-Type': 'application/problem+json' } }) : ok(body)))
  form(named)
  await userEvent.clear(screen.getByRole('textbox', { name: 'Name' }))
  await userEvent.clear(screen.getByRole('textbox', { name: 'Description' }))
  await userEvent.click(screen.getByRole('button', { name: 'Save' }))
  await waitFor(() => expect(calls).toEqual([{ name: '', description: '' }]))
  expect(await screen.findByRole('alert')).toHaveTextContent('The name may not be empty here.')
})

test('a drop without a name starts with empty fields, and the count shows once you type a description', async () => {
  serve(ok)
  form(drop('plain'))
  expect(screen.getByRole('textbox', { name: 'Name' })).toHaveValue('')
  const description = screen.getByRole('textbox', { name: 'Description' })
  expect(description).toHaveValue('')
  expect(screen.getByText(/characters$/)).not.toBeVisible()
  await userEvent.type(description, 'Hi')
  expect(screen.getByText('2 / 1,000 characters')).toBeVisible()
})

test('the address says nothing while unchanged; a new one is checked, asked once, and sent with the name in one PATCH', async () => {
  const calls = serve(ok)
  const onRenamed = vi.fn()
  form(named, onRenamed)
  const address = screen.getByRole('textbox', { name: 'Address' })
  expect(address).toHaveValue('lunch')
  expect(screen.queryByText(/current name/)).not.toBeInTheDocument()
  await userEvent.type(screen.getByRole('textbox', { name: 'Name' }), ' 2')
  await userEvent.clear(address)
  await userEvent.type(address, 'dinner')
  expect(await screen.findByText('Available')).toBeInTheDocument()
  await userEvent.click(screen.getByRole('button', { name: 'Save' }))
  // Asked once, in place: the old address stops working at once.
  const ask = screen.getByRole('group', { name: 'Confirm the new address' })
  expect(calls).toEqual([])
  await userEvent.click(within(ask).getByRole('button', { name: 'Save and change to dinner' }))
  await waitFor(() => expect(calls).toEqual([{ name: 'Lunch vote 2', description: 'Where we eat', slug: 'dinner' }]))
  await waitFor(() => expect(onRenamed).toHaveBeenCalledWith('dinner'))
})

test('a taken address blocks Save and offers free names', async () => {
  serve(ok)
  form(named)
  const address = screen.getByRole('textbox', { name: 'Address' })
  await userEvent.clear(address)
  await userEvent.type(address, 'taken')
  expect(await screen.findByText('Already in use by another drop.')).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled()
  expect(screen.getByRole('button', { name: 'Use taken-2' })).toBeInTheDocument()
})

// The address field's border turns teal while it is typed in, as Name and Description do.
test('the address field shows its focus in its own border, like the other fields', () => {
  serve(ok)
  form(named)
  const box = screen.getByRole('textbox', { name: 'Address' }).parentElement!
  expect(box).toHaveClass('has-[input:focus]:border-ring')
  expect(box).not.toHaveClass('has-[input:focus]:border-input-hover')
})
