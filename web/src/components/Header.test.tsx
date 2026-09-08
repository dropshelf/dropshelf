import { screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { expect, test } from 'vitest'
import Header from './Header'
import { renderApp } from '../test/render'

const alice = { id: 'A', email: 'alice@example.com', name: 'Alice', admin: false }

test('shows the user and the account menu with tokens, docs and a sign-out form', async () => {
  renderApp(<Header user={alice} />)
  expect(screen.getByText('Alice')).toBeInTheDocument()
  expect(screen.queryByLabelText('Show all sites')).not.toBeInTheDocument()
  const trigger = screen.getByRole('button', { name: /account menu/i })
  trigger.focus()
  await userEvent.keyboard('{Enter}')
  expect(await screen.findByRole('menuitem', { name: 'Tokens' })).toHaveAttribute('href', '/tokens')
  expect(screen.getByRole('menuitem', { name: 'Documentation' })).toHaveAttribute('href', '/docs')
  const signOut = screen.getByRole('menuitem', { name: 'Sign out' })
  const form = signOut.closest('form')!
  expect(form).toHaveAttribute('method', 'post')
  expect(form).toHaveAttribute('action', '/auth/logout')

  // Choosing the item has to reach the form as a submit, with the form still in the document. A menu
  // that closes on select takes the form out of the page with it, and then the browser posts nothing.
  let submitted = false
  form.addEventListener('submit', (event) => {
    event.preventDefault()
    submitted = true
  })
  await userEvent.click(signOut)
  expect(submitted).toBe(true)
  expect(form.isConnected).toBe(true)
})

test('admins get the all-sites switch, which writes ?all=true', async () => {
  renderApp(<Header user={{ ...alice, admin: true }} />)
  const sw = screen.getByRole('switch', { name: 'Show all sites' })
  // The name has to be on the control itself. jsdom's name computation is happy to take it from the
  // wrapping label, but a real browser's accessibility tree showed this switch unnamed, so the
  // assertion above alone would pass here and still leave an unnamed switch in the browser.
  expect(sw).toHaveAttribute('aria-label', 'Show all sites')
  expect(sw).toHaveAttribute('aria-checked', 'false')
  await userEvent.click(sw)
  expect(sw).toHaveAttribute('aria-checked', 'true')
})
