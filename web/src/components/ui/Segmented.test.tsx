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

// The control is the button height (h-9) declared once on the group, with the items filling it, and
// its items use the toolbar's 13px text and 16px icons so it reads as one row with the sort menu.
test('the group carries the height and the items share the toolbar scale', () => {
  render(<Segmented label="Layout" value="grid" options={[{ value: 'grid', label: 'Grid' }]} onChange={() => {}} />)
  expect(screen.getByRole('group', { name: 'Layout' })).toHaveClass('h-9')
  const item = screen.getByRole('button', { name: 'Grid' })
  expect(item).toHaveClass('h-full')
  expect(item).toHaveClass('text-label')
  expect(item).toHaveClass('[&_svg]:size-4')
})
