import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test, vi } from 'vitest'
import Availability from './Availability'
import { renderApp } from '../../test/render'
import { endDay } from '../../lib/retention'
import { dayButton, pickDay } from '../../test/pickDay'
import type { Drop } from '../../api/types'

afterEach(() => vi.unstubAllGlobals())

const DAY = 86_400_000
const rules = { default: '7d', presets: ['1d', '7d', '30d'], maxCustom: '365d', allowForever: true }
// Set a month ago with 20 days left: the end is the drop's own, not "a month from now".
const end = new Date(Date.now() + 20 * DAY)
const drop: Drop = {
  name: null, description: null, slug: 'lunch', type: 'site', url: 'https://lunch.drop.example.com',
  owner: { id: 'A', email: 'ada@example.com', name: 'Ada' }, visibility: 'public', role: 'owner',
  social: { likes: 0, comments: 0, likedByMe: false, bookmarkedByMe: false, openChangeRequests: 0 },
  retention: '30d', expiresAt: end.toISOString(), currentDeploy: null, waitingVersion: null, createdAt: '', updatedAt: '',
}

function server(status = 200) {
  const calls: { method: string; body: unknown }[] = []
  vi.stubGlobal('fetch', vi.fn(async (_input: RequestInfo | URL, init?: RequestInit) => {
    calls.push({ method: init?.method ?? 'GET', body: init?.body ? JSON.parse(String(init.body)) : undefined })
    if (status !== 200) return new Response(JSON.stringify({ title: 'Forbidden', status, detail: 'Only the owner or an admin can shorten it.' }), { status })
    return new Response(JSON.stringify(drop))
  }))
  return calls
}

const group = () => screen.getByRole('radiogroup', { name: 'Stays online' })

test('the heading shows the drop’s real end, and the notes are gone', () => {
  server()
  renderApp(<Availability drop={drop} rules={rules} owner headingId="h" />)
  expect(screen.getByText((_, el) => el?.tagName === 'SPAN' && el.textContent === `Until ${endDay(end)}`)).toBeInTheDocument()
  expect(screen.queryByText(/goes offline after|until someone deletes it/i)).not.toBeInTheDocument()
  expect(within(group()).getByRole('radio', { name: '30 days' })).toHaveAttribute('aria-checked', 'true')
  expect(screen.queryByText(/Counted from today/)).not.toBeInTheDocument()
  expect(screen.queryByText(/Stays online until you delete it/)).not.toBeInTheDocument()
})

test('a preset is sent at once; Custom sends nothing until Set, then closes and stays chosen', async () => {
  const calls = server()
  renderApp(<Availability drop={drop} rules={rules} owner headingId="h" />)
  await userEvent.click(within(group()).getByRole('radio', { name: '7 days' }))
  await waitFor(() => expect(calls).toContainEqual({ method: 'PATCH', body: { retention: '7d' } }))

  await userEvent.click(within(group()).getByRole('radio', { name: 'Custom' }))
  expect(within(group()).getByRole('radio', { name: 'Custom' })).toHaveAttribute('aria-checked', 'true')
  const date = screen.getByLabelText('Last day online')
  // The date takes the row's spare room, and no line repeats the longest end: the calendar's last day holds it.
  expect(date).toHaveClass('flex-1')
  expect(screen.queryByText(/days from today/)).not.toBeInTheDocument()
  // Picking a date sends nothing; only Set does, and it sends the whole days to that date.
  await pickDay('Last day online', new Date(Date.now() + 45 * DAY))
  expect(calls.filter((c) => c.method === 'PATCH')).toHaveLength(1)
  await userEvent.click(screen.getByRole('button', { name: 'Set' }))
  await waitFor(() => expect(calls).toContainEqual({ method: 'PATCH', body: { retention: '45d' } }))
  await waitFor(() => expect(screen.queryByLabelText('Online until')).not.toBeInTheDocument())
})

test('a refused choice snaps back to the drop’s own and says why', async () => {
  server(403)
  renderApp(<Availability drop={drop} rules={rules} owner headingId="h" />)
  await userEvent.click(within(group()).getByRole('radio', { name: '7 days' }))
  expect(await screen.findByRole('alert')).toHaveTextContent('Only the owner or an admin can shorten it.')
  await waitFor(() => expect(within(group()).getByRole('radio', { name: '30 days' })).toHaveAttribute('aria-checked', 'true'))
  expect(within(group()).getByRole('radio', { name: '7 days' })).toHaveAttribute('aria-checked', 'false')
})

test('an editor sees the choices that end sooner dimmed, and sending them is not offered', async () => {
  const calls = server()
  renderApp(<Availability drop={{ ...drop, role: 'editor' }} rules={rules} owner={false} headingId="h" />)
  // 20 days are left: 1 day and 7 days end sooner, 30 days and Forever later.
  expect(within(group()).queryByRole('radio', { name: '90 days' })).not.toBeInTheDocument()
  for (const name of ['1 day', '7 days']) expect(within(group()).getByRole('radio', { name })).toHaveAttribute('aria-disabled', 'true')
  for (const name of ['30 days', 'Forever']) expect(within(group()).getByRole('radio', { name })).not.toHaveAttribute('aria-disabled')
  await userEvent.click(within(group()).getByRole('radio', { name: '7 days' }))
  expect(calls.filter((c) => c.method === 'PATCH')).toHaveLength(0)
  await userEvent.click(within(group()).getByRole('radio', { name: 'Custom' }))
  // The calendar opens on the current end, and nothing before it can be picked.
  await userEvent.click(screen.getByRole('button', { name: /^Last day online:/ }))
  const before = new Date(end.getFullYear(), end.getMonth(), end.getDate() - 1)
  expect(dayButton(end)).toBeEnabled()
  if (dayButton(before)) expect(dayButton(before)).toBeDisabled()
  await userEvent.keyboard('{Escape}')
  // An editor is told only who can end it sooner.
  expect(screen.getByText('Only the owner or an admin can make it end sooner.')).toBeInTheDocument()
  expect(screen.queryByText(/days from today/)).not.toBeInTheDocument()
})

test('the arrow keys move the choice and skip the dimmed ones', async () => {
  const calls = server()
  renderApp(<Availability drop={{ ...drop, role: 'editor' }} rules={rules} owner={false} headingId="h" />)
  within(group()).getByRole('radio', { name: '30 days' }).focus()
  await userEvent.keyboard('{ArrowRight}')
  await waitFor(() => expect(calls).toContainEqual({ method: 'PATCH', body: { retention: 'forever' } }))
  expect(within(group()).getByRole('radio', { name: 'Forever' })).toHaveFocus()
})

test('an editor’s first day is the one that reaches the current end, counted in whole days from now', async () => {
  server()
  // 20 days and 3 hours left: 20 days from now would end sooner, so the first day offered is the 21st.
  const later = new Date(Date.now() + 20 * DAY + 3 * 3_600_000)
  renderApp(<Availability drop={{ ...drop, role: 'editor', expiresAt: later.toISOString() }} rules={rules} owner={false} headingId="h" />)
  await userEvent.click(within(group()).getByRole('radio', { name: 'Custom' }))
  const today = new Date()
  const first = new Date(today.getFullYear(), today.getMonth(), today.getDate() + 21)
  const words = first.toLocaleDateString('en-GB', { weekday: 'short', day: 'numeric', month: 'short', year: 'numeric' }).replace(/,/g, '')
  expect(screen.getByRole('button', { name: /^Last day online:/ })).toHaveAccessibleName(`Last day online: ${words}`)
  await userEvent.click(screen.getByRole('button', { name: /^Last day online:/ }))
  const dayBefore = new Date(first.getFullYear(), first.getMonth(), first.getDate() - 1)
  expect(dayButton(first)).toBeEnabled()
  if (dayButton(dayBefore)) expect(dayButton(dayBefore)).toBeDisabled()
  await userEvent.keyboard('{Escape}')
  expect(screen.getByRole('button', { name: 'Set' })).toBeEnabled()
})

test('on a drop kept forever an editor cannot pick a custom date', async () => {
  const calls = server()
  renderApp(<Availability drop={{ ...drop, role: 'editor', retention: 'forever', expiresAt: null }} rules={rules} owner={false} headingId="h" />)
  const custom = within(group()).getByRole('radio', { name: 'Custom' })
  expect(custom).toHaveAttribute('aria-disabled', 'true')
  await userEvent.click(custom)
  expect(screen.queryByLabelText('Online until')).not.toBeInTheDocument()
  expect(calls.filter((c) => c.method === 'PATCH')).toHaveLength(0)
})

test('with nothing checked the first choice that can be made is still a tab stop', () => {
  server()
  renderApp(<Availability drop={{ ...drop, retention: 'forever', expiresAt: null }} rules={{ ...rules, allowForever: false }} owner headingId="h" />)
  const radios = within(group()).getAllByRole('radio')
  expect(radios.filter((r) => r.getAttribute('aria-checked') === 'true')).toHaveLength(0)
  expect(radios.filter((r) => r.tabIndex === 0).map((r) => r.getAttribute('aria-label'))).toEqual(['1 day'])
})

test('arrowing across several choices sends only the one the keys rest on', async () => {
  const calls = server()
  renderApp(<Availability drop={drop} rules={rules} owner headingId="h" />)
  within(group()).getByRole('radio', { name: '30 days' }).focus()
  await userEvent.keyboard('{ArrowLeft}{ArrowLeft}')
  expect(within(group()).getByRole('radio', { name: '1 day' })).toHaveAttribute('aria-checked', 'true')
  await waitFor(() => expect(calls).toContainEqual({ method: 'PATCH', body: { retention: '1d' } }))
  expect(calls.filter((c) => c.method === 'PATCH')).toHaveLength(1)
})
