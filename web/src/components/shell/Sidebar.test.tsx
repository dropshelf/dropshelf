import { fireEvent, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test } from 'vitest'
import { SidebarProvider } from './Shell'
import Sidebar from './Sidebar'
import { meterOf } from '../../lib/usage'
import { admin, instance, me } from '../../test/fixtures'
import { renderApp } from '../../test/render'

const counts = { yours: 11, expiring: 2, shared: 3, bookmarks: 4 }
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
  expect(within(browse).getByRole('link', { name: 'Your drops, 11' })).toHaveAttribute('href', '/yours')
  expect(within(browse).getByRole('link', { name: 'Expiring soon, 2' })).toHaveAttribute('aria-current', 'page')
  expect(within(browse).getByRole('link', { name: 'Your drops, 11' })).not.toHaveAttribute('aria-current')
  expect(within(browse).getByRole('link', { name: 'Shared with me, 3' })).toHaveAttribute('href', '/shared')
  expect(within(browse).getByRole('link', { name: 'Bookmarks, 4' })).toHaveAttribute('href', '/bookmarks')
  expect(within(browse).queryByRole('link', { name: /Everyone/ })).not.toBeInTheDocument()
})

test('admins get the same Browse, with no page of their own', () => {
  mount('/', admin)
  const browse = within(screen.getByRole('complementary', { name: 'Sidebar' })).getByRole('list', { name: 'Browse' })
  expect(within(browse).getAllByRole('link').map((l) => l.getAttribute('href'))).toEqual(['/', '/yours', '/expiring', '/shared', '/bookmarks'])
})

test('the mark is a plain link home: no current mark, no domain', () => {
  mount('/')
  const home = screen.getByRole('link', { name: 'DropShelf, home' })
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
  expect(screen.getByRole('link', { name: 'Your drops, 11' })).toBeInTheDocument()
  expect(localStorage.getItem('od.sidebar')).toBe('false')
  await userEvent.keyboard('{Control>}b{/Control}')
  expect(aside).toHaveAttribute('data-state', 'expanded')
})

test('the account row opens the menu with Profile, Tokens, What can I drop? and Sign out', async () => {
  mount('/')
  await userEvent.click(screen.getByRole('button', { name: 'Account menu' }))
  expect(await screen.findByRole('menuitem', { name: 'Profile' })).toHaveAttribute('href', '/users/A')
  expect(screen.getByRole('menuitem', { name: 'Tokens' })).toHaveAttribute('href', '/tokens')
  expect(screen.getByRole('menuitem', { name: 'What can I drop?' })).toBeInTheDocument()
  const signOut = screen.getByRole('menuitem', { name: 'Sign out' })
  expect(signOut.closest('form')).toHaveAttribute('action', '/auth/logout')
  await userEvent.click(screen.getByRole('menuitem', { name: 'What can I drop?' }))
  const dialog = await screen.findByRole('dialog', { name: 'What can I drop?' })
  expect(dialog).toHaveTextContent('100 MB zipped · 500 MB unpacked')
  expect(dialog).toHaveTextContent('index.html')
})

test('an admin is offered the admin panel from the account menu, a member is not', async () => {
  const member = mount('/')
  await userEvent.click(screen.getByRole('button', { name: 'Account menu' }))
  expect(await screen.findByRole('menuitem', { name: 'Tokens' })).toBeInTheDocument()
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

// Peek: resting a mouse pointer on the collapsed rail slides the full sidebar out over the page; the
// rail keeps its place, Escape sends it back, and the notch pins it open from there.
test('a mouse resting on the collapsed rail peeks the full sidebar, Escape ends it, and the notch pins it', async () => {
  localStorage.setItem('od.sidebar', 'false')
  mount('/')
  const aside = screen.getByRole('complementary', { name: 'Sidebar' })
  const wrap = document.getElementById('sidebar')!
  fireEvent.pointerOver(within(aside).getByRole('link', { name: 'Home' }), { pointerType: 'mouse' })
  await waitFor(() => expect(wrap).toHaveAttribute('data-peek', 'true'))
  expect(aside).toHaveAttribute('data-state', 'collapsed')
  expect(within(aside).getByRole('button', { name: 'Keep sidebar open' })).toHaveAttribute('aria-expanded', 'false')
  await userEvent.keyboard('{Escape}')
  expect(wrap).not.toHaveAttribute('data-peek')
  fireEvent.pointerOver(within(aside).getByRole('link', { name: 'Home' }), { pointerType: 'mouse' })
  await waitFor(() => expect(wrap).toHaveAttribute('data-peek', 'true'))
  await userEvent.click(within(aside).getByRole('button', { name: 'Keep sidebar open' }))
  expect(aside).toHaveAttribute('data-state', 'expanded')
  expect(wrap).not.toHaveAttribute('data-peek')
})

test('touch never peeks', async () => {
  localStorage.setItem('od.sidebar', 'false')
  mount('/')
  const aside = screen.getByRole('complementary', { name: 'Sidebar' })
  fireEvent.pointerOver(within(aside).getByRole('link', { name: 'Home' }), { pointerType: 'touch' })
  await new Promise((r) => setTimeout(r, 250))
  expect(document.getElementById('sidebar')).not.toHaveAttribute('data-peek')
})
