import { screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test, vi } from 'vitest'
import { SidebarProvider } from './Shell'
import Header from './Header'
import { renderApp } from '../../test/render'

afterEach(() => {
  localStorage.clear()
  document.documentElement.classList.remove('dark')
  vi.unstubAllGlobals()
})

test('the trigger controls the sidebar and the breadcrumb names the page', async () => {
  renderApp(
    <SidebarProvider>
      <Header crumbs={['Your drops', 'design-system']} right={null} />
    </SidebarProvider>,
  )
  expect(screen.getByRole('banner')).toBeInTheDocument()
  const trigger = screen.getByRole('button', { name: 'Toggle sidebar' })
  expect(trigger).toHaveAttribute('aria-controls', 'sidebar')
  expect(trigger).toHaveAttribute('aria-expanded', 'true')
  await userEvent.click(trigger)
  expect(trigger).toHaveAttribute('aria-expanded', 'false')
  const crumbs = screen.getByRole('navigation', { name: 'Breadcrumb' })
  expect(crumbs).toHaveTextContent('Your drops')
  expect(crumbs).toHaveTextContent('design-system')
})

// The bell sits in the header, just left of what the shell slots in there (the Connect button), and
// the theme has moved into the account menu.
test('the bell is just left of Connect, and the header has no theme button', async () => {
  vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ items: [], unread: 3 }))))
  renderApp(
    <SidebarProvider>
      <Header crumbs={['Your drops']} right={<button type="button">Connect an agent</button>} />
    </SidebarProvider>,
  )
  const bell = await screen.findByRole('button', { name: 'Notifications, 3 unread' })
  const connect = screen.getByRole('button', { name: 'Connect an agent' })
  expect(bell.compareDocumentPosition(connect) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
  expect(bell.parentElement?.nextElementSibling ?? bell.nextElementSibling).toBe(connect)
  expect(screen.queryByRole('button', { name: 'Theme' })).not.toBeInTheDocument()
})
