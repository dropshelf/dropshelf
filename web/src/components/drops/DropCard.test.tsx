import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test, vi } from 'vitest'
import DropCard from './DropCard'
import { drop, inHours, me, theirs } from '../../test/fixtures'
import { renderApp } from '../../test/render'
import { DeployContext, type DeployApi } from '../../hooks/useDeploy'

afterEach(() => vi.unstubAllGlobals())

const lunch = drop('lunch', { visibility: 'restricted', social: { likes: 3, comments: 2, likedByMe: false, bookmarkedByMe: true, openChangeRequests: 0 }, expiresAt: inHours(24 * 5 + 2) })
const report = theirs('report')

function mount(ui: React.ReactElement) {
  const calls: string[] = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      calls.push(`${init?.method ?? 'GET'} ${new URL(String(input), 'http://x').pathname}`)
      return new Response(null, { status: 204 })
    }),
  )
  renderApp(ui)
  return calls
}

test('is an article named by the address with one stretched link and separate buttons', () => {
  mount(<DropCard drop={lunch} me={me} page="mine" onOpen={() => {}} />)
  const card = screen.getByRole('article', { name: 'lunch.drop.example.com' })
  const link = within(card).getByRole('link', { name: 'lunch.drop.example.com' })
  expect(link).toHaveAttribute('href', '/drops/lunch')
  expect(within(card).getByRole('button', { name: 'Like lunch, 3 likes' })).toHaveAttribute('aria-pressed', 'false')
  expect(within(card).getByRole('button', { name: '2 comments on lunch' })).toBeInTheDocument()
  expect(within(card).getByRole('button', { name: 'Bookmarked lunch' })).toHaveAttribute('aria-pressed', 'true')
  // On My drops every drop is yours, so the card leaves the owner out.
  expect(within(card).queryByText('You')).not.toBeInTheDocument()
})

// The owner sits in the footer before the time, and both give way to the actions on hover or focus.
test('the owner is in the footer before the time, says You on yours, and hides with the time on hover', () => {
  const { unmount } = renderApp(<DropCard drop={lunch} me={me} page="home" onOpen={() => {}} />)
  const owner = within(screen.getByRole('article')).getByText('By You').parentElement!
  expect(owner).toHaveAttribute('title')
  expect(owner.querySelector('.sr-only')).toHaveTextContent('By You')
  expect(owner).toHaveClass('group-hover/card:hidden', 'group-focus-within/card:hidden')
  expect(owner.compareDocumentPosition(screen.getByRole('time')) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
  expect(within(screen.getByRole('article')).queryByRole('link', { name: /profile of/ })).not.toBeInTheDocument()
  unmount()
})

// A count shows only above zero; the button's name still says it.
test('zero likes and zero comments show no number', () => {
  renderApp(<DropCard drop={drop('quiet', { social: { likes: 0, comments: 0, likedByMe: false, bookmarkedByMe: false, openChangeRequests: 0 } })} me={me} page="home" onOpen={() => {}} />)
  const like = screen.getByRole('button', { name: 'Like quiet, 0 likes' })
  const comments = screen.getByRole('button', { name: '0 comments on quiet' })
  expect(like).not.toHaveTextContent('0')
  expect(comments).not.toHaveTextContent('0')
})

test('badges say the state in words', () => {
  const { unmount } = renderApp(<DropCard drop={drop('x', { currentDeploy: null, expiresAt: inHours(10) })} me={me} page="mine" onOpen={() => {}} />)
  expect(screen.getByText('Not published')).toBeInTheDocument()
  expect(screen.queryByText(/left$/)).not.toBeInTheDocument()
  unmount()
  // The time badge is the hourglass and a short form, "5d" or "10h", named in words.
  const two = renderApp(<DropCard drop={lunch} me={me} page="mine" onOpen={() => {}} />)
  expect(screen.getByRole('button', { name: '5 days left' })).toHaveTextContent(/^5d$/)
  two.unmount()
  const three = renderApp(<DropCard drop={drop('y', { expiresAt: inHours(10.5) })} me={me} page="mine" onOpen={() => {}} />)
  expect(screen.getByRole('button', { name: '10 hours left' })).toHaveTextContent(/^10h$/)
  three.unmount()
  const four = renderApp(<DropCard drop={drop('z')} me={me} page="mine" state={{ kind: 'waiting', version: 5 }} onOpen={() => {}} />)
  expect(screen.getByText('Draft v5')).toBeInTheDocument()
  four.unmount()
  renderApp(<DropCard drop={drop('w')} me={me} page="mine" state={{ kind: 'uploading', percent: 40 }} onOpen={() => {}} />)
  expect(screen.getByText('Uploading 40%')).toBeInTheDocument()
})

// A drop kept forever has no time badge; the time since its update shows like on any other card
// (drop-card.md, Anatomy 4 and 6).
test('a healthy drop wears no badge, and one kept forever has no time badge but shows its update time', () => {
  renderApp(<DropCard drop={drop('calm', { expiresAt: null, retention: 'forever' })} me={me} page="mine" onOpen={() => {}} />)
  const card = screen.getByRole('article')
  expect(within(card).queryByText(/left|waiting|published|Uploading/)).not.toBeInTheDocument()
  expect(within(card).getByRole('time')).toBeInTheDocument()
})

test('the owner is a picture, read as You on yours and the first name on theirs, and the time is a time element', () => {
  renderApp(<DropCard drop={report} me={me} page="shared" onOpen={() => {}} />)
  const card = screen.getByRole('article', { name: 'report.drop.example.com' })
  expect(within(card).getByText('By Bob')).toHaveClass('sr-only')
  const time = within(card).getByRole('time')
  expect(time).toHaveTextContent('2 h')
  expect(time).toHaveAttribute('datetime', report.updatedAt)
  expect(time).toHaveAttribute('title')
})

test('hover actions are reachable by focus, and settings only on mine', async () => {
  renderApp(
    <>
      <DropCard drop={lunch} me={me} page="mine" onOpen={() => {}} />
      <DropCard drop={report} me={me} page="shared" onOpen={() => {}} />
    </>,
  )
  const mine = screen.getByRole('article', { name: 'lunch.drop.example.com' })
  expect(within(mine).getByRole('button', { name: 'Copy address' })).toBeInTheDocument()
  expect(within(mine).getByRole('link', { name: 'Open in new tab' })).toHaveAttribute('href', 'https://lunch.drop.example.com')
  expect(within(mine).getByRole('button', { name: 'Settings for lunch' })).toBeInTheDocument()
  const theirsCard = screen.getByRole('article', { name: 'report.drop.example.com' })
  expect(within(theirsCard).queryByRole('button', { name: /Settings/ })).not.toBeInTheDocument()
  await userEvent.tab()
  expect(within(mine).getByRole('link', { name: 'lunch.drop.example.com' })).toHaveFocus()
})

test('restricted shows its icon and public shows none', () => {
  renderApp(
    <>
      <DropCard drop={lunch} me={me} page="mine" onOpen={() => {}} />
      <DropCard drop={report} me={me} page="shared" onOpen={() => {}} />
    </>,
  )
  const mine = screen.getByRole('article', { name: 'lunch.drop.example.com' })
  expect(within(mine).getByRole('img', { name: 'Restricted' })).toBeInTheDocument()
  const theirsCard = screen.getByRole('article', { name: 'report.drop.example.com' })
  expect(within(theirsCard).queryByRole('img', { name: /Public|Restricted/ })).not.toBeInTheDocument()
})

test('like and bookmark are pressed toggles that call the API', async () => {
  const calls = mount(<DropCard drop={lunch} me={me} page="mine" onOpen={() => {}} />)
  await userEvent.click(screen.getByRole('button', { name: 'Like lunch, 3 likes' }))
  await userEvent.click(screen.getByRole('button', { name: 'Bookmarked lunch' }))
  expect(calls).toContain('PUT /api/v1/drops/lunch/like')
  expect(calls).toContain('DELETE /api/v1/drops/lunch/bookmark')
})

test('the comment count, the gear and the time badge open the viewer at the right place', async () => {
  const onOpen = vi.fn()
  renderApp(<DropCard drop={lunch} me={me} page="mine" onOpen={onOpen} />)
  await userEvent.click(screen.getByRole('button', { name: '2 comments on lunch' }))
  expect(onOpen).toHaveBeenLastCalledWith('comments')
  await userEvent.click(screen.getByRole('button', { name: 'Settings for lunch' }))
  expect(onOpen).toHaveBeenLastCalledWith('settings')
  await userEvent.click(screen.getByRole('button', { name: '5 days left' }))
  expect(onOpen).toHaveBeenLastCalledWith('keep')
})

test('copy address writes the address and says so', async () => {
  const writeText = vi.fn(async () => {})
  vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText } })
  renderApp(<DropCard drop={lunch} me={me} page="mine" onOpen={() => {}} />)
  await userEvent.click(screen.getByRole('button', { name: 'Copy address' }))
  expect(writeText).toHaveBeenCalledWith('https://lunch.drop.example.com')
  expect(await screen.findByRole('region', { name: 'Notifications' })).toHaveTextContent('Address copied')
})

test('a restricted drop kept forever shows its Restricted icon and its update time', () => {
  renderApp(<DropCard drop={drop('vault', { visibility: 'restricted', expiresAt: null, retention: 'forever' })} me={me} page="mine" onOpen={() => {}} />)
  const card = screen.getByRole('article')
  expect(within(card).getByRole('img', { name: 'Restricted' })).toBeInTheDocument()
  expect(within(card).getByRole('time')).toBeInTheDocument()
})

// The suffix is display:none at rest, not transparent: an invisible suffix still takes its width,
// and a name that fits on its own would end in an ellipsis for no reason the reader can see.
test('the suffix takes no room until the card is hovered', () => {
  renderApp(<DropCard drop={lunch} me={me} page="mine" onOpen={() => {}} />)
  const card = screen.getByRole('article', { name: 'lunch.drop.example.com' })
  const suffix = within(card).getByText('.drop.example.com')
  expect(suffix).toHaveClass('hidden')
  expect(suffix).not.toHaveClass('opacity-0')
})

// The ellipsis a truncated name ends in is drawn in the link's own colour, so the link is muted and
// only the slug inside it is the foreground: the dots match the suffix, not the name.
test('a truncated name ends in dots the colour of the suffix', () => {
  renderApp(<DropCard drop={lunch} me={me} page="mine" onOpen={() => {}} />)
  const link = within(screen.getByRole('article', { name: 'lunch.drop.example.com' })).getByRole('link', { name: 'lunch.drop.example.com' })
  expect(link).toHaveClass('text-muted-foreground')
  expect(within(link).getByText('lunch')).toHaveClass('text-foreground')
})

test('a private drop shows the Private icon', () => {
  renderApp(<DropCard drop={drop('vault', { visibility: 'private' })} me={me} page="mine" onOpen={() => {}} />)
  const card = screen.getByRole('article', { name: 'vault.drop.example.com' })
  expect(within(card).getByRole('img', { name: 'Private' })).toBeInTheDocument()
  expect(within(card).queryByRole('img', { name: 'Restricted' })).not.toBeInTheDocument()
})

test('a colleague\'s drop you were added to says your role beside their name, and no other drop does', () => {
  const editing = renderApp(<DropCard drop={theirs('deck', { role: 'editor' })} me={me} page="shared" onOpen={() => {}} />)
  expect(screen.getByRole('article')).toHaveTextContent('By Bob, Editor')
  editing.unmount()
  const viewing = renderApp(<DropCard drop={theirs('deck', { role: 'viewer' })} me={me} page="shared" onOpen={() => {}} />)
  expect(screen.getByRole('article')).toHaveTextContent('By Bob, Viewer')
  viewing.unmount()
  const open = renderApp(<DropCard drop={report} me={me} page="home" onOpen={() => {}} />)
  expect(screen.getByRole('article')).not.toHaveTextContent(/Editor|Viewer/)
  open.unmount()
  renderApp(<DropCard drop={lunch} me={me} page="mine" onOpen={() => {}} />)
  expect(screen.getByRole('article')).not.toHaveTextContent(/Editor|Viewer|Owner/)
})

test('the owner\'s full name and role are the picture\'s tooltip', () => {
  renderApp(<DropCard drop={theirs('deck', { role: 'editor', owner: { ...theirs('x').owner, name: 'Bartholomew-Maximilian Berg' } })} me={me} page="shared" onOpen={() => {}} />)
  expect(within(screen.getByRole('article')).getByTitle('Bartholomew-Maximilian Berg · Editor')).toBeInTheDocument()
})

// A named drop shows its name under the picture. On hover or focus the name rolls up and away and
// the address rolls in from below, on the same line; with reduced motion they swap without moving.
test('a named drop shows its name, and its address rolls in on hover', () => {
  renderApp(<DropCard drop={drop('lunch', { name: 'Lunch votes' })} me={me} page="mine" onOpen={() => {}} />)
  const card = screen.getByRole('article', { name: 'Lunch votes' })
  const link = within(card).getByRole('link', { name: 'Lunch votes' })
  const name = within(link).getByText('Lunch votes')
  expect(name).toHaveClass('group-hover/card:-translate-y-full', 'group-focus-within/card:-translate-y-full', 'motion-reduce:transition-none')
  const address = link.querySelector('[data-address]')!
  expect(address).toHaveAttribute('aria-hidden', 'true')
  expect(address).toHaveTextContent('lunch.drop.example.com')
  expect(address).toHaveClass('translate-y-full', 'group-hover/card:translate-y-0', 'group-focus-within/card:translate-y-0', 'motion-reduce:transition-none')
})

// The name is what the link is called; the address is its description, so a screen reader hears it
// and two drops with the same name can be told apart. The tooltip is the whole name, which a long
// one needs once the line is cut short and hover shows the address in its place.
test('a named drop’s link is described by its address and its tooltip is the whole name', () => {
  renderApp(<DropCard drop={drop('lunch', { name: 'Lunch votes' })} me={me} page="mine" onOpen={() => {}} />)
  const link = within(screen.getByRole('article', { name: 'Lunch votes' })).getByRole('link', { name: 'Lunch votes' })
  expect(link).toHaveAccessibleDescription('lunch.drop.example.com')
  expect(link).toHaveAttribute('title', 'Lunch votes')
})

test('the picture carries no title, named or not', () => {
  const named = renderApp(<DropCard drop={drop('lunch', { name: 'Lunch votes' })} me={me} page="mine" onOpen={() => {}} />)
  expect(screen.getByRole('article').querySelector('.drop-picture')?.textContent).toBe('')
  named.unmount()
  renderApp(<DropCard drop={drop('lunch', { name: null })} me={me} page="mine" onOpen={() => {}} />)
  expect(screen.getByRole('article').querySelector('.drop-picture')?.textContent).toBe('')
})

test('a drop with no name keeps its address as the name, with no rolling line', () => {
  renderApp(<DropCard drop={lunch} me={me} page="mine" onOpen={() => {}} />)
  const link = within(screen.getByRole('article', { name: 'lunch.drop.example.com' })).getByRole('link', { name: 'lunch.drop.example.com' })
  expect(link.querySelector('[data-address]')).toBeNull()
})

test('while an upload can be cancelled, the picture shows the Cancel pill', () => {
  const noop = () => {}
  const deploy = { phase: { name: 'idle' }, current: null, pending: null, asked: '', chooseFolder: noop, chooseZip: noop, offer: noop, applyRoot: noop, discard: noop, put: noop, tryAgain: noop, startOver: noop, recheck: async () => {}, resume: async () => {}, cancel: noop, canCancel: true, stateOf: () => undefined, showOutcome: noop } as unknown as DeployApi
  renderApp(
    <DeployContext.Provider value={deploy}>
      <DropCard drop={drop('lunch', { name: 'Lunch votes' })} me={me} page="mine" state={{ kind: 'uploading', percent: 40 }} onOpen={() => {}} />
    </DeployContext.Provider>,
  )
  expect(within(screen.getByRole('article')).getByRole('button', { name: 'Cancel upload to lunch' })).toBeInTheDocument()
})

test('the card’s picture drifts on hover', () => {
  renderApp(<DropCard drop={lunch} me={me} page="mine" onOpen={() => {}} />)
  expect(screen.getByRole('article').querySelector('.drop-picture-shape')?.getAttribute('class')).toMatch(/group-hover\/card:/)
})

// Open change requests put an amber dot on the comment count, which says them in its name; a click opens the comments.
test('a drop the reader can edit has an amber dot on its comments while change requests are open, and a click opens them', async () => {
  const onOpen = vi.fn()
  const busy = drop('busy', { social: { likes: 0, comments: 3, likedByMe: false, bookmarkedByMe: false, openChangeRequests: 2 } })
  mount(<DropCard drop={busy} me={me} page="mine" onOpen={onOpen} />)
  const comments = screen.getByRole('button', { name: '3 comments on busy, 2 unresolved change requests' })
  expect(comments.querySelector('[data-dot]')).toHaveAttribute('data-dot', 'request')
  expect(screen.queryByText(/unresolved/)).not.toBeInTheDocument()
  await userEvent.click(comments)
  expect(onOpen).toHaveBeenCalledWith('comments')
})

// Unread comment lines in the reader's notifications put a blue dot on that drop's comment count.
test('unread comments on a drop put a blue dot on its comment count', async () => {
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)
      const line = { id: 'N1', kind: 'comment', drop: { slug: 'lunch', name: null }, commentId: 'C1', actor: { id: 'B', email: 'b@example.com', name: 'Bob' }, count: 1, excerpt: 'Nice', createdAt: new Date().toISOString(), read: false, threadIsMine: false }
      if (url.includes('/api/v1/me/notifications')) return new Response(JSON.stringify({ items: url.endsWith('limit=1') ? [] : [line], unread: 1 }))
      return new Response(null, { status: 204 })
    }),
  )
  renderApp(<DropCard drop={lunch} me={me} page="mine" onOpen={() => {}} />)
  const comments = await screen.findByRole('button', { name: '2 comments on lunch, new comments' })
  expect(comments.querySelector('[data-dot]')).toHaveAttribute('data-dot', 'new')
})

test('a reader who cannot edit sees no unresolved count, and none shows at zero', () => {
  const social = { likes: 0, comments: 3, likedByMe: false, bookmarkedByMe: false, openChangeRequests: 2 }
  mount(<DropCard drop={theirs('busy', { social })} me={me} page="home" onOpen={() => {}} />)
  expect(screen.queryByText(/unresolved/)).not.toBeInTheDocument()
})

test('no unresolved comments, no count', () => {
  mount(<DropCard drop={lunch} me={me} page="mine" onOpen={() => {}} />)
  expect(screen.queryByText(/unresolved/)).not.toBeInTheDocument()
})

// Comment traffic is for the people who own or edit a drop; an admin is not told of it, so an
// admin's grid carries no counts on colleagues' drops (final review, Important 2).
test('an admin sees no unresolved count on a colleague\'s drop', () => {
  const social = { likes: 0, comments: 3, likedByMe: false, bookmarkedByMe: false, openChangeRequests: 2 }
  mount(<DropCard drop={theirs('busy', { social })} me={{ ...me, admin: true }} page="home" onOpen={() => {}} />)
  expect(screen.queryByText(/unresolved/)).not.toBeInTheDocument()
})

// The gear opens Settings, so it shows wherever the viewer's Settings tab does: the owner, an editor
// and an admin, and nobody else.
test('the settings gear shows for an editor and an admin on a colleague\'s drop, not for a viewer', () => {
  renderApp(
    <>
      <DropCard drop={theirs('edited', { role: 'editor' })} me={me} page="shared" onOpen={() => {}} />
      <DropCard drop={theirs('moderated')} me={{ ...me, admin: true }} page="home" onOpen={() => {}} />
      <DropCard drop={theirs('viewed')} me={me} page="home" onOpen={() => {}} />
    </>,
  )
  expect(screen.getByRole('button', { name: 'Settings for edited' })).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Settings for moderated' })).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Settings for viewed' })).not.toBeInTheDocument()
})

test('one open change request is named in the singular', () => {
  const one = drop('one', { social: { likes: 0, comments: 2, likedByMe: false, bookmarkedByMe: false, openChangeRequests: 1 } })
  mount(<DropCard drop={one} me={me} page="mine" onOpen={() => {}} />)
  expect(screen.getByRole('button', { name: '2 comments on one, 1 unresolved change request' })).toBeInTheDocument()
})

// The server names only the reader's own draft as waiting, so its uploader sees the draft on a colleague's drop;
// the colleague's own badges (Not published, the time left) stay theirs.
test('the reader\'s own draft on a colleague\'s drop shows its badge, and nothing else of theirs does', () => {
  const d = theirs('lunch', { expiresAt: inHours(30) })
  const view = renderApp(<DropCard drop={d} me={me} page="home" state={{ kind: 'waiting', version: 4 }} onOpen={() => {}} />)
  expect(screen.getByText('Draft v4')).toBeInTheDocument()
  expect(screen.queryByText(/\d+h$/)).not.toBeInTheDocument()
  view.unmount()
  renderApp(<DropCard drop={theirs('lunch', { currentDeploy: null })} me={me} page="home" onOpen={() => {}} />)
  expect(screen.queryByText('Not published')).not.toBeInTheDocument()
})
