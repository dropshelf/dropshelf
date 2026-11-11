import { fireEvent, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createRef } from 'react'
import { expect, test, vi } from 'vitest'
import type { Owner, Reaction } from '../../api/types'
import ReactionPicker from './ReactionPicker'
import Reactions from './Reactions'
import { renderApp as render } from '../../test/render'

const me: Owner = { id: 'ME', email: 'me@example.com', name: 'Me' }
const ada: Owner = { id: 'ADA', email: 'ada@example.com', name: 'Ada' }
const list: Reaction[] = [
  { emoji: 'thumbsup', count: 2, mine: true, by: [ada, me] },
  { emoji: 'eyes', count: 1, mine: false, by: [ada] },
]

test('the pills: in order, a glyph and a count, yours pressed, each named for what pressing does', () => {
  render(<Reactions reactions={list} meId={me.id} onToggle={() => {}} size="card" />)
  const group = screen.getByRole('group', { name: 'Reactions' })
  const pills = within(group).getAllByRole('button')
  expect(pills.map((p) => p.textContent)).toEqual(['👍2', '👀1'])
  expect(pills[0]).toHaveAccessibleName('👍 2, you reacted. Press to take yours back.')
  expect(pills[0]).toHaveAttribute('aria-pressed', 'true')
  expect(pills[1]).toHaveAccessibleName('👀 1. Press to react with eyes.')
  expect(pills[1]).toHaveAttribute('aria-pressed', 'false')
})

test('hovering a pill says who reacted', async () => {
  render(<Reactions reactions={list} meId={me.id} onToggle={() => {}} size="card" />)
  await userEvent.hover(screen.getByRole('button', { name: /^👍/ }))
  expect((await screen.findAllByText('You and Ada reacted with 👍')).length).toBeGreaterThan(0)
})

test('pressing a pill toggles yours', async () => {
  const onToggle = vi.fn()
  render(<Reactions reactions={list} meId={me.id} onToggle={onToggle} size="card" />)
  await userEvent.click(screen.getByRole('button', { name: /^👍/ }))
  expect(onToggle).toHaveBeenLastCalledWith('thumbsup', false)
  await userEvent.click(screen.getByRole('button', { name: /^👀/ }))
  expect(onToggle).toHaveBeenLastCalledWith('eyes', true)
})

test('no reactions, no group', () => {
  render(<Reactions reactions={[]} meId={me.id} onToggle={() => {}} size="reply" />)
  expect(screen.queryByRole('group', { name: 'Reactions' })).not.toBeInTheDocument()
})

function picker(mine: string[] = []) {
  const anchor = createRef<HTMLButtonElement>()
  const onPick = vi.fn()
  const onClose = vi.fn()
  render(
    <div>
      <button ref={anchor} type="button">Add a reaction</button>
      <ReactionPicker mine={mine} onPick={onPick} onClose={onClose} anchor={anchor} />
      <button type="button">Elsewhere</button>
    </div>,
  )
  return { onPick, onClose }
}

test('the picker: eight named buttons, yours pressed, the focus on the first you have not given', () => {
  picker(['thumbsup'])
  const group = screen.getByRole('group', { name: 'Pick a reaction' })
  const all = within(group).getAllByRole('button')
  expect(all.map((b) => b.getAttribute('aria-label'))).toEqual([
    'React with thumbs up', 'React with heart', 'React with laughing', 'React with party',
    'React with surprised', 'React with eyes', 'React with thanks', 'React with rocket',
  ])
  expect(all[0]).toHaveAttribute('aria-pressed', 'true')
  expect(all[1]).toHaveFocus()
})

test('arrow keys move along the row and wrap; Enter picks', async () => {
  const { onPick } = picker()
  expect(screen.getByRole('button', { name: 'React with thumbs up' })).toHaveFocus()
  await userEvent.keyboard('{ArrowLeft}')
  expect(screen.getByRole('button', { name: 'React with rocket' })).toHaveFocus()
  await userEvent.keyboard('{ArrowRight}{ArrowRight}{Enter}')
  expect(onPick).toHaveBeenCalledWith('heart')
})

test('Esc closes and asks for the focus back; a click outside or Tab away closes without it', async () => {
  const first = picker()
  await userEvent.keyboard('{Escape}')
  expect(first.onClose).toHaveBeenCalledWith(true)
})

test('a click outside closes the picker', async () => {
  const { onClose } = picker()
  await userEvent.click(screen.getByRole('button', { name: 'Elsewhere' }))
  expect(onClose).toHaveBeenCalledWith(false)
})

test('tabbing out of the picker closes it', async () => {
  const { onClose } = picker()
  await userEvent.tab()
  expect(onClose).toHaveBeenCalledWith(false)
})

test('Shift+Tab out of the picker closes it too', async () => {
  const { onClose } = picker()
  await userEvent.tab({ shift: true })
  expect(onClose).toHaveBeenCalledWith(false)
})

test('the picker is brought into view when it opens', () => {
  const scroll = vi.fn()
  Element.prototype.scrollIntoView = scroll
  try {
    picker()
    expect(scroll).toHaveBeenCalledWith({ block: 'nearest' })
  } finally {
    delete (Element.prototype as { scrollIntoView?: unknown }).scrollIntoView
  }
})

test('the pop ends once: the pill says so when its animation is over', () => {
  const onPopEnd = vi.fn()
  render(<Reactions reactions={list} meId={me.id} onToggle={() => {}} size="card" pop="eyes" onPopEnd={onPopEnd} />)
  // jsdom has no AnimationEvent, so React listens for the prefixed name; send both.
  const pill = screen.getByRole('button', { name: /^👀/ })
  fireEvent.animationEnd(pill)
  fireEvent(pill, new Event('webkitAnimationEnd', { bubbles: true }))
  expect(onPopEnd).toHaveBeenCalled()
})

test('the picker has an id for React to point at, and its emoji show focus in forced colors', () => {
  picker()
  const group = screen.getByRole('group', { name: 'Pick a reaction' })
  expect(group.id).not.toBe('')
  expect(within(group).getAllByRole('button')[0].className).toContain('forced-colors:focus-visible:outline-2')
})
