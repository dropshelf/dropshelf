import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { expect, test, vi } from 'vitest'
import Segmented from './Segmented'

test('is a group of pressed buttons and reports the choice', async () => {
  const onChange = vi.fn()
  render(
    <Segmented
      label="Layout"
      value="grid"
      options={[
        { value: 'grid', label: 'Grid' },
        { value: 'list', label: 'List' },
      ]}
      onChange={onChange}
    />,
  )
  const group = screen.getByRole('group', { name: 'Layout' })
  expect(group).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Grid' })).toHaveAttribute('aria-pressed', 'true')
  expect(screen.getByRole('button', { name: 'List' })).toHaveAttribute('aria-pressed', 'false')
  await userEvent.click(screen.getByRole('button', { name: 'List' }))
  expect(onChange).toHaveBeenCalledWith('list')
})

// The control is the default control height (h-8, 32px) declared once on the track, with the items
// filling it in the system's 13px text and 15px icons, so it lines up with the toolbar's buttons.
test('the track carries the height and the items share the toolbar scale', () => {
  render(<Segmented label="Layout" value="grid" options={[{ value: 'grid', label: 'Grid' }]} onChange={() => {}} />)
  expect(screen.getByRole('group', { name: 'Layout' })).toHaveClass('h-8')
  const item = screen.getByRole('button', { name: 'Grid' })
  expect(item).toHaveClass('h-full')
  expect(item).toHaveClass('text-label')
  expect(item).toHaveClass('[&_svg]:size-[15px]')
})

test('a count follows its label, in mono', () => {
  render(<Segmented label="Filter" value="all" options={[{ value: 'all', label: 'All', count: 12 }]} onChange={() => {}} />)
  expect(screen.getByRole('button', { name: 'All 12' }).querySelector('.font-mono')).toHaveTextContent('12')
})
