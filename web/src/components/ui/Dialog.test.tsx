import { screen } from '@testing-library/react'
import { expect, test } from 'vitest'
import Dialog from './Dialog'
import { renderApp } from '../../test/render'

// The body scrolls, so it is the containing block of its sr-only and other positioned children;
// otherwise they escape it and make the dialog itself scrollable (see the viewer's panels).
test('the dialog body is positioned, so what it holds cannot size the dialog', async () => {
  renderApp(
    <Dialog open onOpenChange={() => {}} title="Keep online">
      <p>Inside</p>
    </Dialog>,
  )
  expect(await screen.findByRole('dialog', { name: 'Keep online' })).toBeInTheDocument()
  expect(screen.getByText('Inside').parentElement).toHaveClass('relative', 'overflow-y-auto')
})
