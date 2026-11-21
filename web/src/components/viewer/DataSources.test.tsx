import { screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import type { DropAccess } from '../../api/types'
import { registerSlot } from '../../lib/extend'
import { renderApp } from '../../test/render'
import DataSources from './DataSources'

let access: DropAccess | null
let reads: number

beforeEach(() => {
  access = { sources: [{ name: 'crm', connected: true }, { name: 'tickets', connected: false }] }
  reads = 0
  vi.stubGlobal(
    'fetch',
    vi.fn((input: RequestInfo | URL) => {
      if (String(input).includes('/access')) {
        reads++
        if (!access) return Promise.resolve(new Response(JSON.stringify({ title: 'Not found', status: 404 }), { status: 404 }))
        return Promise.resolve(new Response(JSON.stringify(access)))
      }
      return Promise.resolve(new Response(JSON.stringify({ features: [] })))
    }),
  )
})

afterEach(() => vi.unstubAllGlobals())

test('a drop with no call that signs its visitor in has no Data item', async () => {
  access = null
  const { container } = renderApp(<DataSources slug="lunch" toolClass="" onChanged={() => {}} />, { route: '/drops/lunch' })
  await waitFor(() => expect(reads).toBe(1))
  await new Promise((r) => setTimeout(r, 0))
  expect(container.querySelector('button')).toBeNull()
})

test('the menu lists each server with its state, and Connect is a menu item that comes back here', async () => {
  renderApp(<DataSources slug="lunch" toolClass="" onChanged={() => {}} />, { route: '/drops/lunch' })
  await userEvent.click(await screen.findByRole('button', { name: 'Data' }))
  expect(await screen.findByText('This drop loads its data with your own access.')).toBeInTheDocument()
  const crm = screen.getByRole('menuitem', { name: 'crm, Connected' })
  expect(crm).toHaveTextContent('Connected')
  const connect = screen.getByRole('menuitem', { name: 'tickets, Connect' })
  expect(connect).toHaveAttribute('href', '/connections?connect=tickets&returnTo=%2Fdrops%2Flunch')
  // The keyboard reaches both rows: the arrow keys move between the menu's items.
  await userEvent.keyboard('{ArrowDown}')
  await waitFor(() => expect(crm).toHaveFocus())
  await userEvent.keyboard('{ArrowDown}')
  await waitFor(() => expect(connect).toHaveFocus())
})

test('what the viewer.data.access slot holds takes the place of the line', async () => {
  registerSlot('viewer.data.access', ({ slug }: { slug: string }) => <p>slot for {slug}</p>)
  renderApp(<DataSources slug="lunch" toolClass="" onChanged={() => {}} />, { route: '/drops/lunch' })
  await userEvent.click(await screen.findByRole('button', { name: 'Data' }))
  expect(await screen.findByText('slot for lunch')).toBeInTheDocument()
  expect(screen.queryByText('This drop loads its data with your own access.')).toBeNull()
})
