import { screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test, vi } from 'vitest'
import NameForm from './NameForm'
import { drop } from '../../test/fixtures'
import { renderApp } from '../../test/render'

afterEach(() => vi.unstubAllGlobals())

function serve(answer: (body: Record<string, unknown>) => Response) {
  const calls: Record<string, unknown>[] = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (_input: RequestInfo | URL, init?: RequestInit) => {
      const body = init?.body ? (JSON.parse(String(init.body)) as Record<string, unknown>) : {}
      calls.push(body)
      return answer(body)
    }),
  )
  return calls
}

const named = drop('lunch', { name: 'Lunch vote', description: 'Where we eat' })
const ok = (body: Record<string, unknown>) => new Response(JSON.stringify({ ...named, ...body }), { status: 200 })

// The Name section of the viewer's Settings: the two typed settings, one Save (design 2026-10-18
// section 2). Save waits for a change, sends both fields in one PATCH, and an empty field is sent
// as "" so the server stores "none".
test('Save waits for a change and sends both fields in one PATCH', async () => {
  const calls = serve(ok)
  renderApp(<NameForm drop={named} />)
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
  renderApp(<NameForm drop={named} />)
  await userEvent.clear(screen.getByRole('textbox', { name: 'Name' }))
  await userEvent.clear(screen.getByRole('textbox', { name: 'Description' }))
  await userEvent.click(screen.getByRole('button', { name: 'Save' }))
  await waitFor(() => expect(calls).toEqual([{ name: '', description: '' }]))
  expect(await screen.findByRole('alert')).toHaveTextContent('The name may not be empty here.')
})

test('a drop without a name starts with empty fields, and the count shows once you type a description', async () => {
  serve(ok)
  renderApp(<NameForm drop={drop('plain')} />)
  expect(screen.getByRole('textbox', { name: 'Name' })).toHaveValue('')
  const description = screen.getByRole('textbox', { name: 'Description' })
  expect(description).toHaveValue('')
  expect(screen.getByText(/characters$/)).not.toBeVisible()
  await userEvent.type(description, 'Hi')
  expect(screen.getByText('2 / 1,000 characters')).toBeVisible()
})
