import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { expect, test, vi } from 'vitest'
import Suggestions from './Suggestions'

test('offers each suggestion as a button that hands the name back', async () => {
  const onPick = vi.fn()
  render(<Suggestions suggestions={['lunch-votes-4', 'lunch-votes-27']} onPick={onPick} />)
  expect(screen.getByText(/free instead/i)).toBeInTheDocument()
  await userEvent.click(screen.getByRole('button', { name: 'Use lunch-votes-27' }))
  expect(onPick).toHaveBeenCalledWith('lunch-votes-27')
})

// The name is on the button as well as in its label, because that is what the reader compares with
// the one they typed; the label exists so that several of them do not announce identically.
test('each button shows the name it stands for and offers all of them', () => {
  render(<Suggestions suggestions={['lunch-votes-4', 'lunch-votes-27']} onPick={() => {}} />)
  expect(screen.getAllByRole('button').map((b) => b.textContent)).toEqual(['lunch-votes-4', 'lunch-votes-27'])
})

test('renders nothing when there is nothing to offer', () => {
  const { container } = render(<Suggestions suggestions={[]} onPick={() => {}} />)
  expect(container).toBeEmptyDOMElement()
})
