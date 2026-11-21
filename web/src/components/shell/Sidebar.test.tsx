import { fireEvent, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test } from 'vitest'
import { SidebarProvider } from './Shell'
import Sidebar from './Sidebar'
import { meterOf } from '../../lib/usage'
import { admin, instance, me } from '../../test/fixtures'
import { renderApp } from '../../test/render'

const counts = { mine: 11, expiring: 2, shared: 3, bookmarks: 4 }
const usage = { drops: meterOf(11, 100), storage: meterOf(99e6, 2 ** 30) }

function mount(route = '/', user = me) {
  return renderApp(
    <SidebarProvider>
      <Sidebar me={user} instance={instance} counts={counts} usage={usage} />
    </SidebarProvider>,
    { route },
  )
}

afterEach(() => localStorage.clear())

test('browse items are links named with their counts and the current one is marked', () => {
  mount('/expiring')
  const aside = screen.getByRole('complementary', { name: 'Sidebar' })
  const browse = within(aside).getByRole('list', { name: 'Browse' })
  expect(within(browse).getAllByRole('link')[0]).toHaveAccessibleName('Home')
  expect(within(browse).getByRole('link', { name: 'Home' })).toHaveAttribute('href', '/')
  expect(within(browse).getByRole('link', { name: 'My drops, 11' })).toHaveAttribute('href', '/mine')
  expect(within(browse).getByRole('link', { name: 'Expiring soon, 2' })).toHaveAttribute('aria-current', 'page')
  expect(within(browse).getByRole('link', { name: 'My drops, 11' })).not.toHaveAttribute('aria-current')
  expect(within(browse).getByRole('link', { name: 'Shared with me, 3' })).toHaveAttribute('href', '/shared')
  expect(within(browse).getByRole('link', { name: 'Bookmarks, 4' })).toHaveAttribute('href', '/bookmarks')
  expect(within(browse).queryByRole('link', { name: /Everyone/ })).not.toBeInTheDocument()
})

test('admins get the same Browse, with no page of their own', () => {
  mount('/', admin)
  const browse = within(screen.getByRole('complementary', { name: 'Sidebar' })).getByRole('list', { name: 'Browse' })
  expect(within(browse).getAllByRole('link').map((l) => l.getAttribute('href'))).toEqual(['/', '/mine', '/expiring', '/shared', '/bookmarks'])
})

test('the mark is a plain link home: no current mark, no domain', () => {
  mount('/')
  const home = screen.getByRole('link', { name: 'dropshelf, home' })
  expect(home).toHaveAttribute('href', '/')
  expect(home).not.toHaveAttribute('aria-current')
  expect(home).not.toHaveTextContent('drop.example.com')
  expect(screen.getByRole('link', { name: 'Home' })).toHaveAttribute('aria-current', 'page')
})

test('collapsing keeps every item named, and ctrl+B toggles it', async () => {
  mount('/')
  const aside = screen.getByRole('complementary', { name: 'Sidebar' })
  expect(aside).toHaveAttribute('data-state', 'expanded')
  await userEvent.keyboard('{Control>}b{/Control}')
  expect(aside).toHaveAttribute('data-state', 'collapsed')
  expect(screen.getByRole('link', { name: 'My drops, 11' })).toBeInTheDocument()
  expect(localStorage.getItem('od.sidebar')).toBe('false')
  await userEvent.keyboard('{Control>}b{/Control}')
  expect(aside).toHaveAttribute('data-state', 'expanded')
})

test('the account row opens the menu with Profile, Connections, What can I drop? and Sign out', async () => {
  mount('/')
  await userEvent.click(screen.getByRole('button', { name: 'Account menu' }))
  expect(await screen.findByRole('menuitem', { name: 'Profile' })).toHaveAttribute('href', '/users/A')
  expect(screen.getByRole('menuitem', { name: 'Connections' })).toHaveAttribute('href', '/connections')
  expect(screen.getByRole('menuitem', { name: 'What can I drop?' })).toBeInTheDocument()
  const signOut = screen.getByRole('menuitem', { name: 'Sign out' })
  expect(signOut.closest('form')).toHaveAttribute('action', '/auth/logout')
  // Just before the post, the tab notes the sign-out, so the sign-in screen it ends on says so.
  fireEvent.submit(signOut.closest('form')!)
  expect(sessionStorage.getItem('od.signedOut')).toBe('true')
  sessionStorage.clear()
  await userEvent.click(screen.getByRole('menuitem', { name: 'What can I drop?' }))
  const dialog = await screen.findByRole('dialog', { name: 'What can I drop?' })
  expect(dialog).toHaveTextContent('100 MB zipped · 500 MB unpacked')
  expect(dialog).toHaveTextContent('index.html')
})

test('an admin is offered the admin panel from the account menu, a member is not', async () => {
  const member = mount('/')
  await userEvent.click(screen.getByRole('button', { name: 'Account menu' }))
  expect(await screen.findByRole('menuitem', { name: 'Connections' })).toBeInTheDocument()
  expect(screen.queryByRole('menuitem', { name: 'Admin' })).not.toBeInTheDocument()
  await userEvent.keyboard('{Escape}')
  member.unmount()
  mount('/', admin)
  await userEvent.click(screen.getByRole('button', { name: 'Account menu' }))
  expect(await screen.findByRole('menuitem', { name: 'Admin' })).toHaveAttribute('href', '/admin/users')
})

// The rail is the thin strip on the sidebar's right edge (design/components/sidebar.md, Collapsing):
// a pointer's way to toggle, alongside the header trigger and cmd+B. Those two already serve the
// keyboard and screen readers, so the rail stays out of the tab order and the accessibility tree
// rather than repeating a control there.
test('the rail on the sidebar edge toggles it, and stays out of the tab order', async () => {
  mount()
  const aside = screen.getByRole('complementary', { name: 'Sidebar' })
  const rail = screen.getByTitle('Toggle sidebar')
  expect(aside).toContainElement(rail)
  expect(rail).toHaveAttribute('tabindex', '-1')
  expect(rail).toHaveAttribute('aria-hidden', 'true')
  await userEvent.click(rail)
  expect(aside).toHaveAttribute('data-state', 'collapsed')
  await userEvent.click(rail)
  expect(aside).toHaveAttribute('data-state', 'expanded')
})

// The page list needs no visible heading: it is the only list in the sidebar, right under the mark.
// It keeps "Browse" as its name, so a screen reader still hears what the list is.
test('the page list has no visible Browse heading, and keeps the name', () => {
  mount()
  expect(screen.queryByText('Browse')).not.toBeInTheDocument()
  expect(screen.getByRole('list', { name: 'Browse' })).toBeInTheDocument()
})

test('the bell is not in the sidebar, expanded or collapsed: it is in the header', async () => {
  mount('/')
  const aside = screen.getByRole('complementary', { name: 'Sidebar' })
  expect(within(aside).queryByRole('button', { name: /^Notifications/ })).not.toBeInTheDocument()
  await userEvent.keyboard('{Control>}b{/Control}')
  expect(within(aside).queryByRole('button', { name: /^Notifications/ })).not.toBeInTheDocument()
})

test('the account menu has Theme as a submenu offering Light, Dark and System, and remembers the choice', async () => {
  mount('/')
  await userEvent.click(screen.getByRole('button', { name: 'Account menu' }))
  const trigger = await screen.findByRole('menuitem', { name: 'Theme' })
  expect(trigger).toHaveAttribute('aria-haspopup', 'menu')
  // The choices are not on the account menu itself; they open beside it.
  expect(screen.queryByRole('menuitemradio', { name: 'Dark' })).not.toBeInTheDocument()
  trigger.focus()
  await userEvent.keyboard('{ArrowRight}')
  const theme = await screen.findByRole('group', { name: 'Theme' })
  expect(within(theme).getByRole('menuitemradio', { name: 'System' })).toHaveAttribute('aria-checked', 'true')
  await userEvent.click(within(theme).getByRole('menuitemradio', { name: 'Dark' }))
  expect(document.documentElement.classList.contains('dark')).toBe(true)
  expect(localStorage.getItem('od.theme')).toBe('dark')
  document.documentElement.classList.remove('dark')
  localStorage.removeItem('od.theme')
})

// The toggle is a notch on the sidebar's edge, beside the mark, in every state (design system
// 1.15.0): its name says what it will do, and it controls the sidebar.
test('the notch on the sidebar edge collapses and expands it, and names what it will do', async () => {
  mount('/')
  const aside = screen.getByRole('complementary', { name: 'Sidebar' })
  const notch = within(aside).getByRole('button', { name: 'Collapse sidebar' })
  expect(notch).toHaveAttribute('aria-controls', 'sidebar')
  expect(notch).toHaveAttribute('aria-expanded', 'true')
  await userEvent.click(notch)
  expect(aside).toHaveAttribute('data-state', 'collapsed')
  const expand = within(aside).getByRole('button', { name: 'Expand sidebar' })
  expect(expand).toHaveAttribute('aria-expanded', 'false')
  await userEvent.click(expand)
  expect(aside).toHaveAttribute('data-state', 'expanded')
})

// Collapsed stays collapsed: a mouse resting on the rail never opens it; only the notch, the rail's
// click and cmd+B do.
test('a mouse resting on the collapsed rail leaves it collapsed', async () => {
  localStorage.setItem('od.sidebar', 'false')
  mount('/')
  const aside = screen.getByRole('complementary', { name: 'Sidebar' })
  fireEvent.pointerOver(within(aside).getByRole('link', { name: 'Home' }), { pointerType: 'mouse' })
  await new Promise((r) => setTimeout(r, 300))
  expect(aside).toHaveAttribute('data-state', 'collapsed')
  expect(within(aside).queryByText('Home', { selector: 'span:not(.sr-only)' })).toBeNull()
  expect(within(aside).getByRole('button', { name: 'Expand sidebar' })).toHaveAttribute('aria-expanded', 'false')
})

// The account menu is grouped by what each item is about: you (Profile, Connections), the instance
// (Admin), the app (Theme, What can I drop?), then Sign out alone, with a line between groups.
test('the account menu runs Profile, Connections, Admin, Theme, What can I drop?, Sign out, in groups', async () => {
  mount('/', admin)
  await userEvent.click(screen.getByRole('button', { name: 'Account menu' }))
  const menu = await screen.findByRole('menu')
  const items = within(menu).getAllByRole('menuitem').map((i) => i.textContent?.trim())
  expect(items).toEqual(['Profile', 'Connections', 'Admin', 'Theme', 'What can I drop?', 'Sign out'])
  expect(within(menu).getAllByRole('separator')).toHaveLength(3)
})
