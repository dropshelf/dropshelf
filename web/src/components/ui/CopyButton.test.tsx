import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, expect, test, vi } from 'vitest'
import CopyButton from './CopyButton'
import { renderApp } from '../../test/render'

afterEach(() => vi.unstubAllGlobals())

/**
 * A copy's feedback belongs to the value that was copied. Creating a second token while the first
 * copy's two seconds are still running puts a new plaintext under the same button, and a "Copied"
 * that survives that says the reader has a token on their clipboard which they have not copied.
 */
test('the feedback does not carry over to a value that was not copied', async () => {
  const writeText = vi.fn(async () => {})
  vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText } })
  const { rerender } = render(<CopyButton text="odp_firstSECRET" label="Copy token" />)
  // fireEvent rather than userEvent, so nothing here drives timers; the clipboard write resolves in
  // a microtask, which the empty act flushes.
  fireEvent.click(screen.getByRole('button'))
  await act(async () => {})
  expect(screen.getByRole('button')).toHaveTextContent('Copied')

  // Well inside the two seconds, so the timer is not what puts the label back.
  rerender(<CopyButton text="odp_secondSECRET" label="Copy token" />)
  expect(screen.getByRole('button')).toHaveTextContent('Copy token')

  // And the button still works for the new value, which is the thing the reader has to copy now.
  fireEvent.click(screen.getByRole('button'))
  await act(async () => {})
  expect(writeText).toHaveBeenLastCalledWith('odp_secondSECRET')
  expect(screen.getByRole('button')).toHaveTextContent('Copied')
})

// The caller hears whether the value reached the clipboard, and a refusal is not a copy.
test('onCopied hears each answer, and the variant sets the weight', async () => {
  const writeText = vi.fn(async () => {})
  vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText } })
  const onCopied = vi.fn()
  render(<CopyButton text="odp_SECRET" label="Copy token" variant="primary" onCopied={onCopied} />)
  expect(screen.getByRole('button')).toHaveClass('bg-primary')
  fireEvent.click(screen.getByRole('button'))
  await act(async () => {})
  expect(onCopied).toHaveBeenLastCalledWith(true)

  writeText.mockRejectedValueOnce(new Error('denied'))
  fireEvent.click(screen.getByRole('button'))
  await act(async () => {})
  expect(onCopied).toHaveBeenLastCalledWith(false)
  expect(screen.getByRole('button')).toHaveTextContent('Copy did not work')
})

test('without a variant it stays the outline button its callers already use', () => {
  render(<CopyButton text="https://a.example.com" label="Copy URL" />)
  expect(screen.getByRole('button')).toHaveClass('border-input')
  expect(screen.getByRole('button')).not.toHaveClass('bg-primary')
})

test('icon is a square button with no visible words; its name says what it copies, then what happened', async () => {
  const writeText = vi.fn(async () => {})
  vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText } })
  renderApp(<CopyButton text="hello" label="Copy the line" icon />)
  const button = screen.getByRole('button', { name: 'Copy the line' })
  expect(button).toHaveTextContent('')
  expect(button.querySelector('svg')).not.toBeNull()
  fireEvent.click(button)
  await waitFor(() => expect(screen.getByRole('button', { name: 'Copied' })).toBeInTheDocument())
  expect(writeText).toHaveBeenCalledWith('hello')
})
