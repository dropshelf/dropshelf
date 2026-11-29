import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { expect, test, vi } from 'vitest'
import DropList from './DropList'
import { drop, inHours, me, theirs } from '../../test/fixtures'
import { renderApp } from '../../test/render'

const lunch = drop('lunch', { social: { likes: 3, comments: 2, likedByMe: false, bookmarkedByMe: false, openChangeRequests: 0 } })
const never = drop('never', { currentDeploy: null })
const soon = drop('soon', { expiresAt: inHours(24 * 5 + 2) })
const report = theirs('report')

function mount(over: Partial<Parameters<typeof DropList>[0]> = {}) {
  const onSort = vi.fn()
  const onSelect = vi.fn()
  const onOpen = vi.fn()
  const { unmount } = renderApp(
    <DropList drops={[lunch, never, soon]} me={me} page="mine" states={{}} sort={{ key: 'updated', desc: false }} onSort={onSort} selectable selected={new Set()} onSelect={onSelect} onOpen={onOpen} {...over} />,
  )
  return { onSort, onSelect, onOpen, unmount }
}

/** headerNames is each column header's accessible name: its text, or its checkbox's label. */
function headerNames() {
  return screen.getAllByRole('columnheader').map((h) => h.textContent?.trim() || within(h).queryByRole('checkbox')?.getAttribute('aria-label'))
}

test('one row per drop with the columns of the page and a name link that covers the row', () => {
  mount()
  const table = screen.getByRole('table')
  // My drops: every drop is yours, so there is no Owner column.
  expect(headerNames()).toEqual(['Select all shown', 'Name', 'Status', 'Updated', 'Activity', 'Actions'])
  const row = within(table).getByRole('row', { name: /lunch\.drop\.example\.com/ })
  expect(within(row).getByRole('link', { name: 'lunch.drop.example.com' })).toHaveAttribute('href', '/drops/lunch')
  expect(within(row).getByRole('button', { name: 'Like lunch, 3 likes' })).toBeInTheDocument()
  expect(within(row).getByRole('button', { name: '2 comments on lunch' })).toBeInTheDocument()
  expect(within(table).getByRole('row', { name: /never/ })).toHaveTextContent('Not published')
})

test('a shared page shows the Owner column, no Status and no checkbox', () => {
  mount({ drops: [report], page: 'shared', selectable: false })
  const table = screen.getByRole('table')
  expect(headerNames()).toEqual(['Picture', 'Name', 'Owner', 'Updated', 'Activity', 'Actions'])
  expect(within(table).queryByRole('checkbox')).not.toBeInTheDocument()
  expect(within(table).getByRole('row', { name: /report/ })).toHaveTextContent('Bob')
})

test('Expiring soon has an Expires column instead of Updated and no Likes', () => {
  mount({ drops: [soon], page: 'expiring' })
  const table = screen.getByRole('table')
  expect(headerNames()).toEqual(['Select all shown', 'Name', 'Status', 'Stays online', 'Actions'])
  expect(within(within(table).getByRole('row', { name: /soon/ })).getByRole('button', { name: '5 days left' })).toHaveTextContent(/^5d$/)
})

test('headers sort and reverse, with aria-sort', async () => {
  const { onSort } = mount({ sort: { key: 'name', desc: false } })
  const name = screen.getByRole('columnheader', { name: 'Name' })
  expect(name).toHaveAttribute('aria-sort', 'ascending')
  await userEvent.click(within(name).getByRole('button'))
  expect(onSort).toHaveBeenCalledWith('name')
  await userEvent.click(within(screen.getByRole('columnheader', { name: 'Activity' })).getByRole('button'))
  expect(onSort).toHaveBeenCalledWith('likes')
  expect(screen.getByRole('columnheader', { name: 'Updated' })).not.toHaveAttribute('aria-sort')
})

// Newest first is descending: the Updated header says so and points down; reversed, it points up.
test('the arrow and aria-sort follow how the list is ordered', () => {
  const first = mount({ sort: { key: 'updated', desc: false } })
  const updated = screen.getByRole('columnheader', { name: 'Updated' })
  expect(updated).toHaveAttribute('aria-sort', 'descending')
  expect(updated.querySelector('svg')).toHaveClass('lucide-chevron-down')
  first.unmount()
  mount({ sort: { key: 'updated', desc: true } })
  expect(screen.getByRole('columnheader', { name: 'Updated' })).toHaveAttribute('aria-sort', 'ascending')
})

test('status shows the one thing the drop needs, with no Publish or Extend and no bar', async () => {
  const { onOpen } = mount({ states: { lunch: { kind: 'waiting', version: 5 } } })
  const table = screen.getByRole('table')
  const waiting = within(table).getByRole('row', { name: /lunch/ })
  await userEvent.click(within(waiting).getByRole('button', { name: 'Draft v5' }))
  expect(onOpen).toHaveBeenCalledWith('lunch', 'versions')
  expect(within(table).getByRole('row', { name: /never/ })).toHaveTextContent('Not published')
  const expiring = within(table).getByRole('row', { name: /soon/ })
  await userEvent.click(within(expiring).getByRole('button', { name: '5 days left' }))
  expect(onOpen).toHaveBeenCalledWith('soon', 'keep')
  expect(within(table).queryByRole('button', { name: /^(Publish|Extend) / })).not.toBeInTheDocument()
  expect(within(expiring).getByRole('button', { name: '5 days left' }).nextElementSibling).toBeNull()
})

// A named drop shows its name with the address under it (v2's table), and who can view it after the name.
test('the Name column shows the name, the address under it, and the visibility after the name', () => {
  mount({ drops: [drop('lunch', { name: 'Team lunch', visibility: 'restricted' })] })
  const link = screen.getByRole('link', { name: 'Team lunch' })
  expect(link).toHaveTextContent(/^Team lunch$/)
  expect(link).toHaveAccessibleDescription('lunch.drop.example.com')
  expect(link.nextElementSibling).toHaveAccessibleName('Restricted')
  expect(within(screen.getByRole('row', { name: /lunch\.drop/ })).getByText('lunch.drop.example.com')).toHaveClass('font-mono')
})

test('selection: checkbox, shift ranges and the header checkbox', async () => {
  const first = mount()
  await userEvent.click(screen.getByRole('checkbox', { name: 'Select lunch' }))
  expect([...first.onSelect.mock.lastCall![0]]).toEqual(['lunch'])
  first.unmount()
  // A range starts from the last checkbox clicked in this list, whatever the selection holds.
  const { onSelect } = mount({ selected: new Set(['lunch']) })
  const user = userEvent.setup()
  await user.click(screen.getByRole('checkbox', { name: 'Select lunch' }))
  await user.keyboard('{Shift>}')
  await user.click(screen.getByRole('checkbox', { name: 'Select soon' }))
  await user.keyboard('{/Shift}')
  expect([...onSelect.mock.lastCall![0]].sort()).toEqual(['lunch', 'never', 'soon'])
  await user.click(screen.getByRole('checkbox', { name: 'Select all shown' }))
  expect([...onSelect.mock.lastCall![0]].sort()).toEqual(['lunch', 'never', 'soon'])
})

test('X selects the focused row, and arrows move between rows', async () => {
  const { onSelect } = mount()
  const link = screen.getByRole('link', { name: 'never.drop.example.com' })
  link.focus()
  await userEvent.keyboard('x')
  expect([...onSelect.mock.lastCall![0]]).toEqual(['never'])
  await userEvent.keyboard('{ArrowDown}')
  expect(screen.getByRole('link', { name: 'soon.drop.example.com' })).toHaveFocus()
  await userEvent.keyboard('{ArrowUp}{ArrowUp}')
  expect(screen.getByRole('link', { name: 'lunch.drop.example.com' })).toHaveFocus()
})

test('an outcome badge in the list is a door to the outcome', () => {
  mount({ states: { lunch: { kind: 'failed' }, never: { kind: 'unconfirmed' } } })
  const table = screen.getByRole('table')
  expect(within(within(table).getByRole('row', { name: /lunch/ })).getByRole('button', { name: 'Upload failed' })).toBeInTheDocument()
  expect(within(within(table).getByRole('row', { name: /never/ })).getByRole('button', { name: 'Not confirmed' })).toBeInTheDocument()
})

test('a drop with no name shows its slug as the link, and every visibility has its word', () => {
  mount({ drops: [drop('lunch'), drop('vault', { visibility: 'private' })] })
  const link = screen.getByRole('link', { name: 'lunch.drop.example.com' })
  expect(link).toHaveTextContent(/^lunch$/)
  expect(link.nextElementSibling).toHaveAccessibleName('Organization')
  expect(screen.queryByRole('img', { name: 'Public' })).not.toBeInTheDocument()
})

// Without a sort, the headers are plain text: Home keeps the server's order.
test('headers are plain text when the list is given no sort', () => {
  renderApp(<DropList drops={[lunch]} me={me} page="home" states={{}} onSort={() => {}} selectable={false} selected={new Set()} onSelect={() => {}} onOpen={() => {}} />)
  const table = screen.getByRole('table')
  expect(within(table).queryByRole('button', { name: 'Name' })).not.toBeInTheDocument()
  expect(within(table).getByRole('columnheader', { name: 'Name' })).toBeInTheDocument()
})

test('a private drop shows the Private icon in its row', () => {
  mount({ drops: [drop('vault', { visibility: 'private' })] })
  const row = within(screen.getByRole('table')).getByRole('row', { name: /vault/ })
  expect(within(row).getAllByRole('img', { name: 'Private' }).length).toBeGreaterThan(0)
})

test('on a colleague\'s drop you were added to, line 2 says your role after their name', () => {
  mount({ drops: [theirs('deck', { role: 'editor' }), theirs('notes', { role: 'viewer' }), report], page: 'shared', selectable: false })
  expect(screen.getByRole('row', { name: /deck\.drop/ })).toHaveTextContent(/Bob\s*·\s*Editor/)
  expect(screen.getByRole('row', { name: /notes\.drop/ })).toHaveTextContent(/Bob\s*·\s*Viewer/)
  expect(screen.getByRole('row', { name: /report\.drop/ })).not.toHaveTextContent(/Editor|Viewer/)
})

test('the Expires column says Forever for a drop kept forever', () => {
  mount({ drops: [drop('archive', { expiresAt: null, retention: 'forever' })], page: 'expiring' })
  expect(screen.getByRole('row', { name: /archive\.drop/ })).toHaveTextContent('Forever')
})

test('the row puts an amber dot on the comment count while change requests are open', () => {
  const busy = { ...lunch, social: { ...lunch.social, openChangeRequests: 2 } }
  mount({ drops: [busy] })
  const row = screen.getByRole('row', { name: /lunch\.drop\.example\.com/ })
  const comments = within(row).getByRole('button', { name: new RegExp(`comments on lunch, 2 unresolved change requests$`) })
  expect(comments.querySelector('[data-dot]')).toHaveAttribute('data-dot', 'request')
  expect(row).not.toHaveTextContent(/unresolved/)
})

// Row actions are one menu at the row's end, shown on hover or focus: Settings is in it for an
// editor and an admin on a colleague's drop, not for a viewer; Delete… only for the admin.
test('the row menu offers Settings to an editor and an admin on a colleague\'s drop, and Delete to the admin', async () => {
  const edited = theirs('edited', { role: 'editor' })
  const viewed = theirs('viewed')
  const itemsIn = async (slug: string) => {
    await userEvent.click(screen.getByRole('button', { name: `Actions for ${slug}` }))
    await screen.findByRole('menuitem', { name: 'Copy address' })
    const has = [screen.queryByRole('menuitem', { name: 'Settings' }) !== null, screen.queryByRole('menuitem', { name: 'Delete…' }) !== null]
    await userEvent.keyboard('{Escape}')
    return has
  }
  const first = mount({ drops: [edited, viewed], page: 'home' })
  expect(screen.getByRole('button', { name: 'Actions for edited' }).parentElement).toHaveClass('opacity-0', 'group-hover/row:opacity-100', 'group-has-[:focus-visible]/row:opacity-100')
  expect(await itemsIn('edited')).toEqual([true, false])
  expect(await itemsIn('viewed')).toEqual([false, false])
  first.unmount()
  const { onOpen } = mount({ drops: [viewed], page: 'home', me: { ...me, admin: true } })
  await userEvent.click(screen.getByRole('button', { name: 'Actions for viewed' }))
  await userEvent.click(await screen.findByRole('menuitem', { name: 'Settings' }))
  expect(onOpen).toHaveBeenCalledWith('viewed', 'settings')
  await userEvent.click(screen.getByRole('button', { name: 'Actions for viewed' }))
  await userEvent.click(await screen.findByRole('menuitem', { name: 'Delete…' }))
  expect(onOpen).toHaveBeenCalledWith('viewed', 'delete')
})

// As on the card, a count shows only above zero; the button's name still says it.
test('a row shows like and comment counts only above zero', () => {
  mount({ drops: [drop('quiet')] })
  const like = within(screen.getByRole('row', { name: /quiet/ })).getByRole('button', { name: 'Like quiet, 0 likes' })
  expect(like).not.toHaveTextContent('0')
})

// The bookmark sits next to like and comment in the Activity column, always shown, as on the card.
test('a row has the bookmark beside like and comment, always shown', () => {
  mount({ drops: [drop('quiet')] })
  const row = screen.getByRole('row', { name: /quiet/ })
  const mark = within(row).getByRole('button', { name: 'Bookmark quiet' })
  expect(mark).not.toHaveClass('opacity-0')
  expect(mark.closest('td')).toBe(within(row).getByRole('button', { name: 'Like quiet, 0 likes' }).closest('td'))
})

// The name takes 40% of the list, as in the design's table, so the other columns stay near it.
test('the name column takes 40% of the list', () => {
  mount({ drops: [drop('quiet')] })
  const link = within(screen.getByRole('row', { name: /quiet/ })).getByRole('link', { name: 'quiet.drop.example.com' })
  expect(link.closest('td')).toHaveClass('w-[40%]')
})
