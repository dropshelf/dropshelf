import { fireEvent, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeAll, expect, test, vi } from 'vitest'
import PhotoCrop from './PhotoCrop'

beforeAll(() => {
  URL.createObjectURL = vi.fn(() => 'blob:photo')
  URL.revokeObjectURL = vi.fn()
})

function mount(onCancel = vi.fn()) {
  render(<PhotoCrop file={new File(['x'], 'me.png', { type: 'image/png' })} maxBytes={2e6} pending={false} error={null} onSave={vi.fn()} onCancel={onCancel} />)
  const img = screen.getByRole('img', { name: /The file you chose/ })
  Object.defineProperty(img, 'naturalWidth', { configurable: true, value: 400 })
  Object.defineProperty(img, 'naturalHeight', { configurable: true, value: 300 })
  fireEvent.load(img)
  return screen.getByRole('button', { name: /Photo area/ })
}

test('the circle starts as large as it can be, centred, and the arrows move it inside the image', async () => {
  const area = mount()
  // 400 by 300: a 300px circle, 50px in from the left.
  expect(area).toHaveStyle({ left: '12.5%', top: '0%', width: '75%', height: '100%' })
  area.focus()
  await userEvent.keyboard('{ArrowRight}')
  expect(area).toHaveStyle({ left: '14%' })
  // It stops at the edge rather than leaving the image.
  await userEvent.keyboard('{Shift>}{ArrowRight}{ArrowRight}{ArrowRight}{/Shift}')
  expect(area).toHaveStyle({ left: '25%' })
})

test('minus and the Size slider shrink it around its centre', async () => {
  const area = mount()
  area.focus()
  await userEvent.keyboard('-')
  // 300 less 2% of the short side is 294, around the same centre.
  expect(area).toHaveStyle({ width: '73.5%', left: '13.25%', top: '1%' })
  fireEvent.change(screen.getByRole('slider', { name: 'Size' }), { target: { value: '150' } })
  expect(area).toHaveStyle({ width: '37.5%', height: '50%' })
})

test('Cancel puts the step away without saving', async () => {
  const onCancel = vi.fn()
  mount(onCancel)
  await userEvent.click(screen.getByRole('button', { name: 'Cancel' }))
  expect(onCancel).toHaveBeenCalled()
})
