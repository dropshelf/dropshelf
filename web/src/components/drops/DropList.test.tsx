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
  const onAction = vi.fn()
  const { unmount } = renderApp(
    <DropList drops={[lunch, never, soon]} me={me} page="yours" states={{}} sort={{ key: 'updated', desc: false }} onSort={onSort} selectable selected={new Set()} onSelect={onSelect} onOpen={onOpen} onAction={onAction} {...over} />,
  )
  return { onSort, onSelect, onOpen, onAction, unmount }
}

/** headerNames is each column header's accessible name: its text, or its checkbox's label. */
function headerNames() {
  return screen.getAllByRole('columnheader').map((h) => h.textContent?.trim() || within(h).queryByRole('checkbox')?.getAttribute('aria-label'))
}

test('one row per drop with the columns of the page and a name link that covers the row', () => {
  mount()
  const table = screen.getByRole('table')
  expect(headerNames()).toEqual(['Select all shown', 'Name', 'Updated', 'Status', 'Likes', 'Actions'])
  const row = within(table).getByRole('row', { name: /lunch\.drop\.example\.com/ })
  expect(within(row).getByRole('link', { name: 'lunch.drop.example.com' })).toHaveAttribute('href', '/drops/lunch')
  expect(row).toHaveTextContent('v4 live · 3.9 MB')
  expect(within(row).getByRole('button', { name: 'Like lunch, 3 likes' })).toBeInTheDocument()
  expect(within(row).getByRole('button', { name: '2 comments on lunch' })).toBeInTheDocument()
  expect(within(table).getByRole('row', { name: /never/ })).toHaveTextContent('Not live yet')
})

test('a shared page shows the owner chip, no Status and no checkbox', () => {
  mount({ drops: [report], page: 'shared', selectable: false })
  const table = screen.getByRole('table')
  expect(headerNames()).toEqual(['Picture', 'Name', 'Updated', 'Likes', 'Actions'])
  expect(within(table).queryByRole('checkbox')).not.toBeInTheDocument()
  expect(within(table).getByRole('row', { name: /report/ })).toHaveTextContent('Bob')
})

test('Expiring soon has an Expires column instead of Updated and no Likes', () => {
  mount({ drops: [soon], page: 'expiring' })
  const table = screen.getByRole('table')
  expect(headerNames()).toEqual(['Select all shown', 'Name', 'Expires', 'Status', 'Actions'])
  expect(within(within(table).getByRole('row', { name: /soon/ })).getByRole('button', { name: '5 days left' })).toHaveTextContent(/^5d$/)
})

test('headers sort and reverse, with aria-sort', async () => {
  const { onSort } = mount({ sort: { key: 'name', desc: false } })
  const name = screen.getByRole('columnheader', { name: 'Name' })
  expect(name).toHaveAttribute('aria-sort', 'ascending')
  await userEvent.click(within(name).getByRole('button'))
  expect(onSort).toHaveBeenCalledWith('name')
  await userEvent.click(within(screen.getByRole('columnheader', { name: 'Likes' })).getByRole('button'))
  expect(onSort).toHaveBeenCalledWith('likes')
  expect(screen.getByRole('columnheader', { name: 'Updated' })).not.toHaveAttribute('aria-sort')
})

test('status shows the one thing the drop needs and the action at rest', async () => {
  const { onAction, onOpen } = mount({ states: { lunch: { kind: 'waiting', version: 5 } } })
  const table = screen.getByRole('table')
  const waiting = within(table).getByRole('row', { name: /lunch/ })
  expect(within(waiting).getByRole('button', { name: 'v5 waiting' })).toBeInTheDocument()
  await userEvent.click(within(waiting).getByRole('button', { name: 'Make live lunch' }))
  expect(onAction).toHaveBeenCalledWith('lunch', 'make-live')
  await userEvent.click(within(waiting).getByRole('button', { name: 'v5 waiting' }))
  expect(onOpen).toHaveBeenCalledWith('lunch', 'versions')
  const unpublished = within(table).getByRole('row', { name: /never/ })
  expect(unpublished).toHaveTextContent('Not published')
  expect(within(unpublished).queryByRole('button', { name: /Make live|Extend/ })).not.toBeInTheDocument()
  const expiring = within(table).getByRole('row', { name: /soon/ })
  expect(within(expiring).getByRole('button', { name: '5 days left' })).toBeInTheDocument()
  await userEvent.click(within(expiring).getByRole('button', { name: 'Extend soon' }))
  expect(onAction).toHaveBeenCalledWith('soon', 'extend')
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

test('a truncated name in a row ends in dots the colour of the suffix', () => {
  mount()
  const link = screen.getByRole('link', { name: 'lunch.drop.example.com' })
  expect(link).toHaveClass('text-muted-foreground')
  expect(within(link).getByText('lunch')).toHaveClass('text-foreground')
})

// Without a sort, the headers are plain text: Home keeps the server's order.
test('headers are plain text when the list is given no sort', () => {
  renderApp(<DropList drops={[lunch]} me={me} page="home" states={{}} onSort={() => {}} selectable={false} selected={new Set()} onSelect={() => {}} onOpen={() => {}} onAction={() => {}} />)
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

test('the settings button shows for an editor and an admin on a colleague\'s drop, not for a viewer', () => {
  const edited = theirs('edited', { role: 'editor' })
  const viewed = theirs('viewed')
  const first = mount({ drops: [edited, viewed], page: 'home' })
  expect(screen.getByRole('button', { name: 'Settings for edited' })).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Settings for viewed' })).not.toBeInTheDocument()
  first.unmount()
  mount({ drops: [viewed], page: 'home', me: { ...me, admin: true } })
  expect(screen.getByRole('button', { name: 'Settings for viewed' })).toBeInTheDocument()
})
