import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { expect, test, vi } from 'vitest'
import { renderApp } from '../../test/render'
import Toolbar, { type ToolbarPin } from './Toolbar'
import type { Width } from './Stage'

function mount(opts: { width?: Width; pin?: Partial<ToolbarPin> } = {}) {
  const onWidth = vi.fn()
  const onToggle = vi.fn()
  renderApp(<Toolbar width={opts.width ?? 'desktop'} onWidth={onWidth} pin={{ picking: false, canPin: true, why: null, onToggle, ...opts.pin }} />)
  return { onWidth, onToggle, bar: screen.getByRole('toolbar', { name: 'Drop tools' }) }
}

test('is a toolbar named Drop tools with Pin a comment and the three widths', () => {
  const { bar } = mount()
  expect(within(bar).getByRole('button', { name: 'Pin a comment' })).toHaveAttribute('aria-pressed', 'false')
  const widths = within(bar).getByRole('group', { name: 'Width' })
  expect(within(widths).getByRole('button', { name: 'Desktop' })).toHaveAttribute('aria-pressed', 'true')
  expect(within(widths).getByRole('button', { name: 'Tablet' })).toHaveAttribute('aria-pressed', 'false')
  expect(within(widths).getByRole('button', { name: 'Phone' })).toHaveAttribute('aria-pressed', 'false')
})

test('choosing a width reports it', async () => {
  const { bar, onWidth } = mount()
  await userEvent.click(within(bar).getByRole('button', { name: 'Phone' }))
  expect(onWidth).toHaveBeenCalledExactlyOnceWith('phone')
})

test('the pin button toggles picking', async () => {
  const { bar, onToggle } = mount()
  await userEvent.click(within(bar).getByRole('button', { name: 'Pin a comment' }))
  expect(onToggle).toHaveBeenCalledOnce()
})

test('while picking it shows the hint in place of the widths and the button stays, pressed', () => {
  const { bar } = mount({ pin: { picking: true } })
  expect(within(bar).getByRole('status')).toHaveTextContent('Click the part you mean · Esc to stop')
  expect(within(bar).queryByRole('group', { name: 'Width' })).not.toBeInTheDocument()
  expect(within(bar).getByRole('button', { name: 'Pin a comment' })).toHaveAttribute('aria-pressed', 'true')
})

test('a pin that cannot be placed is disabled and does nothing', async () => {
  const { bar, onToggle } = mount({ pin: { canPin: false, why: 'Pinning is available once published' } })
  const pin = within(bar).getByRole('button', { name: 'Pin a comment' })
  expect(pin).toHaveAttribute('aria-disabled', 'true')
  await userEvent.click(pin)
  expect(onToggle).not.toHaveBeenCalled()
})

test('the widths and their divider hide together below the large breakpoint', () => {
  const { bar } = mount()
  // One wrapper holds both, so a narrow screen is left with the pin alone and no stray divider.
  const wrapper = within(bar).getByRole('group', { name: 'Width' }).parentElement
  expect(wrapper).toHaveClass('hidden', 'lg:flex')
  expect(wrapper?.querySelector('[data-divider]')).not.toBeNull()
})
