import { screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useLocation, useNavigate } from 'react-router'
import { afterEach, expect, test, vi } from 'vitest'
import SharingPanel from './SharingPanel'
import { drop, instance, me } from '../../test/fixtures'
import { renderApp } from '../../test/render'

afterEach(() => vi.unstubAllGlobals())

const kari = { id: 'K', email: 'kari@example.com', name: 'Kari Nordmann' }
// Someone already on the drop: once their name shows, the list has loaded.
const ola = { email: 'ola@example.com', role: 'viewer', user: { id: 'O', email: 'ola@example.com', name: 'Ola Normann' } }

// people is who already has access, or 'fail' for a list that cannot be read; posts are the add
// requests the panel sent.
function serve(people: { email: string; role: string; user: typeof kari | null }[] | 'fail') {
  const posts: unknown[] = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input).replace(/^https?:\/\/[^/]+/, '')
      if (init?.method === 'POST') {
        posts.push(JSON.parse(String(init.body)))
        return new Response('{}', { status: 201 })
      }
      if (url.startsWith('/api/v1/instance')) return new Response(JSON.stringify(instance))
      if (url.includes('/people')) {
        if (people === 'fail') return new Response(JSON.stringify({ title: 'Temporarily unavailable' }), { status: 503 })
        return new Response(JSON.stringify({ items: people.map((p) => ({ ...p, addedAt: '2026-12-06T10:00:00Z' })) }))
      }
      if (url.includes('/invitable')) return new Response(JSON.stringify({ items: [] }))
      return new Response('{}', { status: 404 })
    }),
  )
  return posts
}

const restricted = drop('design-review', { visibility: 'restricted' })

// The bell hands over the person who asked: they are a chip in the people field with Can view, and
// nothing is added until the owner presses Share.
test('a person handed over by the bell is a chip, not yet added', async () => {
  const posts = serve([])
  renderApp(<SharingPanel drop={restricted} me={me} />, { route: '/drops/design-review', state: { addPerson: kari } })
  expect(await screen.findByRole('button', { name: 'Remove kari@example.com' })).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Access for the people you invite: Can view' })).toBeInTheDocument()
  await new Promise((r) => setTimeout(r, 50))
  expect(posts).toEqual([])
})

test('a person who already has access gets no chip', async () => {
  serve([{ email: 'kari@example.com', role: 'viewer', user: kari }])
  renderApp(<SharingPanel drop={restricted} me={me} />, { route: '/drops/design-review', state: { addPerson: kari } })
  await screen.findByText('Kari Nordmann')
  await waitFor(() => expect(screen.queryByRole('button', { name: 'Remove kari@example.com' })).not.toBeInTheDocument())
  expect(screen.queryByRole('alert')).not.toBeInTheDocument()
})

test('the owner handed over by the bell gets no chip', async () => {
  serve([ola])
  renderApp(<SharingPanel drop={restricted} me={me} />, { route: '/drops/design-review', state: { addPerson: { id: me.id, email: me.email, name: me.name } } })
  await screen.findByText('Ola Normann')
  expect(screen.queryByRole('button', { name: `Remove ${me.email}` })).not.toBeInTheDocument()
})

// On an organization drop every member can view it already, so there is nothing left to ask for.
test('an organization drop takes no chip from the bell', async () => {
  serve([ola])
  renderApp(<SharingPanel drop={drop('design-review', { visibility: 'public' })} me={me} />, { route: '/drops/design-review', state: { addPerson: kari } })
  await screen.findByText('Ola Normann')
  expect(screen.queryByRole('button', { name: 'Remove kari@example.com' })).not.toBeInTheDocument()
})

// The route stays as it is: a new entry would make the viewer move focus to the section again.
function KeyProbe() {
  return <p data-testid="key">{useLocation().key}</p>
}

test('the handover leaves the route alone', async () => {
  serve([])
  renderApp(
    <>
      <SharingPanel drop={restricted} me={me} />
      <KeyProbe />
    </>,
    { route: '/drops/design-review', state: { addPerson: kari } },
  )
  const before = (await screen.findByTestId('key')).textContent
  expect(await screen.findByRole('button', { name: 'Remove kari@example.com' })).toBeInTheDocument()
  await new Promise((r) => setTimeout(r, 50))
  expect(screen.getByTestId('key').textContent).toBe(before)
})

// With no list there is no telling whether the person has Can edit already, and Share would send
// Can view over it, so no chip comes; the list's own error shows.
test('no chip comes when the list of people cannot be read', async () => {
  serve('fail')
  renderApp(<SharingPanel drop={restricted} me={me} />, { route: '/drops/design-review', state: { addPerson: kari } })
  await new Promise((r) => setTimeout(r, 100))
  expect(screen.queryByRole('button', { name: 'Remove kari@example.com' })).not.toBeInTheDocument()
})

// A second handover while the panel is open adds to what was typed and starts at Can view again.
function HandOver() {
  const navigate = useNavigate()
  return <button type="button" onClick={() => void navigate('/drops/design-review#access', { state: { addPerson: kari } })}>hand over</button>
}

test('a handover keeps the chips already there and starts at Can view', async () => {
  serve([])
  renderApp(
    <>
      <SharingPanel drop={restricted} me={me} />
      <HandOver />
    </>,
    { route: '/drops/design-review' },
  )
  await userEvent.type(await screen.findByRole('combobox', { name: /Emails to invite/ }), 'ola@example.com,')
  await userEvent.click(screen.getByRole('button', { name: 'Access for the people you invite: Can view' }))
  await userEvent.click(await screen.findByRole('menuitemradio', { name: 'Can edit' }))
  expect(screen.getByRole('button', { name: 'Access for the people you invite: Can edit' })).toBeInTheDocument()
  await userEvent.click(screen.getByRole('button', { name: 'hand over' }))
  expect(await screen.findByRole('button', { name: 'Remove kari@example.com' })).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Remove ola@example.com' })).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Access for the people you invite: Can view' })).toBeInTheDocument()
})

test('a person listed in another case gets no chip', async () => {
  serve([{ email: 'KARI@Example.com', role: 'viewer', user: kari }])
  renderApp(<SharingPanel drop={restricted} me={me} />, { route: '/drops/design-review', state: { addPerson: kari } })
  await screen.findByText('Kari Nordmann')
  await new Promise((r) => setTimeout(r, 50))
  expect(screen.queryByRole('button', { name: 'Remove kari@example.com' })).not.toBeInTheDocument()
})

// Can view as the default sends no role, so a person whose list entry was stale, and who has Can
// edit by now, keeps it: the server makes a new person a viewer and leaves an existing one alone.
test('Share at the default Can view leaves the role to the server', async () => {
  const posts = serve([])
  renderApp(<SharingPanel drop={restricted} me={me} />, { route: '/drops/design-review', state: { addPerson: kari } })
  await screen.findByRole('button', { name: 'Remove kari@example.com' })
  await userEvent.click(screen.getByRole('button', { name: 'Share' }))
  await waitFor(() => expect(posts).toEqual([{ email: 'kari@example.com' }]))
})
