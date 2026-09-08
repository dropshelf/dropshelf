import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { expect, test, vi } from 'vitest'
import Progress from './Progress'

test('names the phase and shows cancel only while it is possible', async () => {
  const onCancel = vi.fn()
  const { rerender } = render(<Progress phase={{ name: 'zipping', done: 3, total: 10 }} onCancel={onCancel} />)
  expect(screen.getByRole('status')).toHaveTextContent('Zipping 3 of 10 files')
  expect(screen.getByRole('progressbar')).toHaveAttribute('aria-valuenow', '30')
  await userEvent.click(screen.getByRole('button', { name: 'Cancel' }))
  expect(onCancel).toHaveBeenCalled()

  rerender(<Progress phase={{ name: 'uploading', sent: 25, total: 100 }} onCancel={onCancel} />)
  expect(screen.getByRole('status')).toHaveTextContent('Uploading 25%')
  expect(screen.getByRole('progressbar')).toHaveAttribute('aria-valuenow', '25')

  rerender(<Progress phase={{ name: 'publishing' }} onCancel={onCancel} />)
  expect(screen.getByRole('status')).toHaveTextContent('Publishing')
  // Publishing has no number to report, and a progressbar with no aria-valuenow is what says so.
  expect(screen.getByRole('progressbar')).not.toHaveAttribute('aria-valuenow')
  expect(screen.queryByRole('button', { name: 'Cancel' })).not.toBeInTheDocument()
})

// Cancel is offered when the caller has something to cancel with, and never in a phase where a
// cancel would be a lie.
test('cancel is left out when the caller offers no handler', () => {
  render(<Progress phase={{ name: 'uploading', sent: 1, total: 2 }} />)
  expect(screen.queryByRole('button', { name: 'Cancel' })).not.toBeInTheDocument()
})

test('the phases that are not progress render nothing', () => {
  const { container, rerender } = render(<Progress phase={{ name: 'idle' }} />)
  expect(container).toBeEmptyDOMElement()
  rerender(<Progress phase={{ name: 'failed', message: 'no' }} />)
  expect(container).toBeEmptyDOMElement()
})

// The percentage is arithmetic on numbers from a worker and from an upload, so neither a total of
// zero nor a count past the total may put a NaN or a 120% bar on screen.
test('the percentage stays between 0 and 100 whatever the counts are', () => {
  const { rerender } = render(<Progress phase={{ name: 'zipping', done: 0, total: 0 }} />)
  expect(screen.getByRole('status')).toHaveTextContent('Zipping 0 of 0 files')
  expect(screen.getByRole('progressbar')).toHaveAttribute('aria-valuenow', '0')

  rerender(<Progress phase={{ name: 'uploading', sent: 0, total: 0 }} />)
  expect(screen.getByRole('status')).toHaveTextContent('Uploading 0%')
  expect(screen.getByRole('progressbar')).toHaveAttribute('aria-valuenow', '0')

  rerender(<Progress phase={{ name: 'uploading', sent: 300, total: 100 }} />)
  expect(screen.getByRole('status')).toHaveTextContent('Uploading 100%')
  expect(screen.getByRole('progressbar')).toHaveAttribute('aria-valuenow', '100')
})
