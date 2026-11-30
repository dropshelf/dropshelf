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

// A dialog whose height changes while it is open (Connect your agent's tabs) is pinned by its top
// edge, so its head stays put; every other dialog is centred.
test('top pins the panel by its top edge instead of centring it', async () => {
  const { unmount } = renderApp(
    <Dialog open onOpenChange={() => {}} title="Centred">
      <p>Inside</p>
    </Dialog>,
  )
  expect(await screen.findByRole('dialog', { name: 'Centred' })).toHaveClass('top-1/2', '-translate-y-1/2')
  unmount()
  renderApp(
    <Dialog open onOpenChange={() => {}} title="Pinned" top>
      <p>Inside</p>
    </Dialog>,
  )
  const pinned = await screen.findByRole('dialog', { name: 'Pinned' })
  expect(pinned).toHaveClass('top-[max(2rem,12vh)]')
  expect(pinned).not.toHaveClass('top-1/2')
  expect(pinned).not.toHaveClass('-translate-y-1/2')
})
