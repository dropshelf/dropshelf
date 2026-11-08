import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test } from 'vitest'
import UsageCard from './UsageCard'
import { TooltipProvider } from '../ui/Tooltip'
import { meterOf } from '../../lib/usage'
import { instance } from '../../test/fixtures'

afterEach(() => localStorage.clear())

function mount(usage: Parameters<typeof UsageCard>[0]['usage']) {
  return render(
    <TooltipProvider>
      <UsageCard usage={usage} instance={instance} />
    </TooltipProvider>,
  )
}

test('closed, the toggle carries both budgets in its name and opens upward with the numbers and limits', async () => {
  mount({ drops: meterOf(11, 100), storage: meterOf(99e6, 2 ** 30) })
  const toggle = screen.getByRole('button', { name: 'Usage: 11 of 100 drops, 94.4 MB of 1 GB storage' })
  expect(toggle).toHaveAttribute('aria-expanded', 'false')
  expect(screen.queryByText('11 of 100')).not.toBeInTheDocument()
  await userEvent.click(toggle)
  expect(toggle).toHaveAttribute('aria-expanded', 'true')
  expect(toggle).toHaveFocus()
  const limits = document.getElementById(toggle.getAttribute('aria-controls')!)!
  expect(limits).toHaveTextContent('Limits')
  expect(limits).toHaveTextContent('100 MB zipped · 500 MB unpacked')
  expect(limits).toHaveTextContent('5,000 files · 25 MB per file')
  expect(screen.getByText('11 of 100')).toBeInTheDocument()
  expect(screen.getByText('94.4 MB of 1 GB')).toBeInTheDocument()
  // Not remembered: a reload starts closed whatever it was before.
  expect(localStorage.getItem('od.usage')).toBeNull()
})

test('no limit says so', async () => {
  mount({ drops: meterOf(11, null), storage: meterOf(99e6, null) })
  const toggle = screen.getByRole('button', { name: 'Usage: 11 drops · no limit, 99 MB storage · no limit' })
  await userEvent.click(toggle)
  expect(screen.getByText('11 · no limit')).toBeInTheDocument()
  expect(screen.getByText('99 MB · no limit')).toBeInTheDocument()
})

test('the rings are decorative and follow the level', () => {
  const { container } = mount({ drops: meterOf(85, 100), storage: meterOf(2 ** 30, 2 ** 30) })
  const rings = container.querySelectorAll('svg[data-level]')
  expect(rings).toHaveLength(2)
  expect(rings[0]).toHaveAttribute('data-level', 'warning')
  expect(rings[1]).toHaveAttribute('data-level', 'danger')
})
