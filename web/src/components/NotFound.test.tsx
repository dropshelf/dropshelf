import { screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { expect, test } from 'vitest'
import { Link, Route, Routes } from 'react-router'
import { renderApp } from '../test/render'
import NotFound from './NotFound'

function mount(route: string) {
  return renderApp(
    <Routes>
      <Route path="/" element={<h1>Home</h1>} />
      <Route path="yours" element={<Link to="/setings">A stale link</Link>} />
      <Route path="*" element={<NotFound />} />
    </Routes>,
    { route },
  )
}

test('Go back is offered when the previous page is Dropshelf’s, and goes there', async () => {
  mount('/yours')
  await userEvent.click(screen.getByRole('link', { name: 'A stale link' }))
  expect(await screen.findByRole('heading', { level: 1, name: 'Page not found' })).toBeInTheDocument()
  await userEvent.click(screen.getByRole('button', { name: 'Go back' }))
  expect(await screen.findByRole('link', { name: 'A stale link' })).toBeInTheDocument()
})

test('a direct load offers Go to Home only, since Back would leave Dropshelf', async () => {
  mount('/setings')
  expect(await screen.findByRole('heading', { level: 1, name: 'Page not found' })).toHaveAttribute('tabindex', '-1')
  expect(screen.queryByRole('button', { name: 'Go back' })).not.toBeInTheDocument()
  await userEvent.click(screen.getByRole('link', { name: 'Go to Home' }))
  expect(await screen.findByRole('heading', { level: 1, name: 'Home' })).toBeInTheDocument()
})

test('a missing drop names the address without saying whether it exists, and its one action closes', async () => {
  let closed = false
  renderApp(<NotFound what="drop" slug="design-sytem" backTo="Your drops" onBack={() => (closed = true)} />)
  expect(screen.getByRole('heading', { level: 2, name: 'Drop not found' })).toBeInTheDocument()
  expect(screen.getByText(/that you can see/)).toHaveTextContent('There’s no drop called design-sytem that you can see. It may have been deleted, expired or renamed, or it hasn’t been shared with you.')
  expect(screen.queryByText(/Address:/)).not.toBeInTheDocument()
  expect(screen.queryByRole('link', { name: 'Go to Home' })).not.toBeInTheDocument()
  await userEvent.click(screen.getByRole('button', { name: 'Back to Your drops' }))
  expect(closed).toBe(true)
})
