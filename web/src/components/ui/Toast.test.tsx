import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { useState } from 'react'
import Dialog from './Dialog'
import Sheet from './Sheet'
import { renderApp } from '../../test/render'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test, vi } from 'vitest'
import { useToast } from '../../hooks/useToast'
import { ToastProvider } from './Toast'

function Trigger({ onCopy }: { onCopy: () => void }) {
  const toast = useToast()
  return (
    <button type="button" onClick={() => toast.show('lunch is online', [{ label: 'Copy address', onClick: onCopy }])}>
      Go
    </button>
  )
}

afterEach(() => vi.useRealTimers())

test('show puts the message in the live region with its actions and dismiss clears it', async () => {
  const onCopy = vi.fn()
  render(
    <ToastProvider>
      <Trigger onCopy={onCopy} />
    </ToastProvider>,
  )
  const region = screen.getByRole('region', { name: 'Notifications' })
  // The live region is in the page before any message, or the first one is never announced.
  expect(region.querySelector('[aria-live="polite"]')).not.toBeNull()
  expect(region).toHaveTextContent('')
  await userEvent.click(screen.getByRole('button', { name: 'Go' }))
  const toast = region.querySelector('[data-toast]') as HTMLElement
  expect(toast).toHaveTextContent('lunch is online')
  await userEvent.click(within(toast).getByRole('button', { name: 'Copy address' }))
  expect(onCopy).toHaveBeenCalled()
  await userEvent.click(within(toast).getByRole('button', { name: 'Dismiss' }))
  expect(region).toHaveTextContent('')
})

test('a toast goes by itself after six seconds', () => {
  vi.useFakeTimers()
  render(
    <ToastProvider>
      <Trigger onCopy={() => {}} />
    </ToastProvider>,
  )
  fireEvent.click(screen.getByRole('button', { name: 'Go' }))
  expect(screen.getByText('lunch is online')).toBeInTheDocument()
  act(() => vi.advanceTimersByTime(6100))
  expect(screen.queryByText('lunch is online')).not.toBeInTheDocument()
})

// Radix hides everything outside an open modal from assistive technology, so a toast raised inside
// one is shown but not announced. Each modal mounts an echo: a hidden live region that mirrors the
// current toast while that modal is the most recently opened one (design 2026-10-18 section 7).
function Modals() {
  const toast = useToast()
  const [dialog, setDialog] = useState(false)
  const [sheet, setSheet] = useState(false)
  return (
    <>
      <button type="button" onClick={() => setDialog(true)}>
        Open dialog
      </button>
      <Dialog open={dialog} onOpenChange={setDialog} title="A dialog">
        <button type="button" onClick={() => toast.show('Address copied')}>
          Copy
        </button>
        <button type="button" onClick={() => setSheet(true)}>
          Open sheet
        </button>
        <Sheet open={sheet} onOpenChange={setSheet} title="A sheet">
          <button type="button" onClick={() => toast.show('Saved', [], { role: 'alert' })}>
            Save
          </button>
        </Sheet>
      </Dialog>
    </>
  )
}

test('a toast raised inside a modal is echoed in a live region inside it, by the top modal only', async () => {
  renderApp(<Modals />)
  expect(document.querySelector('[data-toast-echo]')).toBeNull()
  await userEvent.click(screen.getByRole('button', { name: 'Open dialog' }))
  const dialog = await screen.findByRole('dialog', { name: 'A dialog' })
  await userEvent.click(within(dialog).getByRole('button', { name: 'Copy' }))
  const echo = dialog.querySelector('[data-toast-echo]') as HTMLElement
  expect(echo).toHaveAttribute('aria-live', 'polite')
  expect(echo).toHaveTextContent('Address copied')
  expect(screen.getByRole('region', { name: 'Notifications', hidden: true })).toHaveTextContent('Address copied')

  await userEvent.click(within(dialog).getByRole('button', { name: 'Open sheet' }))
  const sheet = await screen.findByRole('dialog', { name: 'A sheet' })
  await userEvent.click(within(sheet).getByRole('button', { name: 'Save' }))
  const sheetEcho = sheet.querySelector('[data-toast-echo]') as HTMLElement
  expect(sheetEcho).toHaveAttribute('aria-live', 'assertive')
  expect(sheetEcho).toHaveTextContent('Saved')
  expect(echo).toHaveTextContent('', { normalizeWhitespace: true })

  await userEvent.click(within(sheet).getByRole('button', { name: 'Close' }))
  await waitFor(() => expect(screen.queryByRole('dialog', { name: 'A sheet' })).not.toBeInTheDocument())
  // The sheet's toast is not announced a second time by the dialog that is top again.
  expect(dialog.querySelector('[data-toast-echo]')).toHaveTextContent('', { normalizeWhitespace: true })
  await userEvent.click(within(dialog).getByRole('button', { name: 'Copy' }))
  expect(dialog.querySelector('[data-toast-echo]')).toHaveTextContent('Address copied')
})

// useToast is stable: showing a toast, or a modal opening, never hands its callers a new object, so
// an effect that lists it as a dependency is not torn down by its own toast and nothing re-renders.
test('useToast keeps its identity across a toast and a modal', async () => {
  const seen: unknown[] = []
  function Watch() {
    const toast = useToast()
    seen.push(toast)
    return (
      <button type="button" onClick={() => toast.show('Hello')}>
        Show
      </button>
    )
  }
  renderApp(
    <>
      <Watch />
      <Modals />
    </>,
  )
  await userEvent.click(screen.getByRole('button', { name: 'Show' }))
  await userEvent.click(screen.getByRole('button', { name: 'Open dialog' }))
  await screen.findByRole('dialog', { name: 'A dialog' })
  expect(new Set(seen).size).toBe(1)
})
