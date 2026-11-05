import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { expect, test } from 'vitest'
import Sheet from './Sheet'

function Host() {
  const [open, setOpen] = useState(false)
  return (
    <>
      <button type="button" onClick={() => setOpen(true)}>
        Open
      </button>
      <Sheet open={open} onOpenChange={setOpen} title="Sidebar" side="left" hideTitle>
        <p>Inside</p>
      </Sheet>
    </>
  )
}

test('a sheet with a hidden title still has a visible Close, and closing gives focus back to the opener', async () => {
  render(<Host />)
  await userEvent.click(screen.getByRole('button', { name: 'Open' }))
  const dialog = await screen.findByRole('dialog', { name: 'Sidebar' })
  const close = screen.getByRole('button', { name: 'Close' })
  expect(close.closest('.sr-only')).toBeNull()
  await userEvent.click(close)
  expect(dialog).not.toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Open' })).toHaveFocus()
})

// The body scrolls, so it is the containing block of its sr-only and other positioned children;
// otherwise they escape it and make the sheet itself scrollable (see the viewer's panels).
test('the sheet body is positioned, so what it holds cannot size the sheet', async () => {
  render(<Host />)
  await userEvent.click(screen.getByRole('button', { name: 'Open' }))
  const dialog = await screen.findByRole('dialog', { name: 'Sidebar' })
  expect(screen.getByText('Inside').parentElement).toHaveClass('relative', 'overflow-y-auto')
  expect(dialog).toBeInTheDocument()
})
