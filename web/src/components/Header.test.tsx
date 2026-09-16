import { screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { expect, test } from 'vitest'
import Header from './Header'
import { renderApp } from '../test/render'

const alice = { id: 'A', email: 'alice@example.com', name: 'Alice', admin: false, bio: '', avatarUrl: null }

test('shows the user and the account menu with tokens, docs and a sign-out form', async () => {
  renderApp(<Header user={alice} authProvider="oidc" />)
  expect(screen.getByText('Alice')).toBeInTheDocument()
  expect(screen.queryByLabelText('Show all sites')).not.toBeInTheDocument()
  const trigger = screen.getByRole('button', { name: /account menu/i })
  trigger.focus()
  await userEvent.keyboard('{Enter}')
  expect(await screen.findByRole('menuitem', { name: 'Profile' })).toHaveAttribute('href', '/users/A')
  expect(screen.getByRole('menuitem', { name: 'Tokens' })).toHaveAttribute('href', '/tokens')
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

// In none mode every request is the local admin, no cookie is issued, and logout clears nothing and
// returns to /, so the item would look like a control and be one press back to the same page as the
// same person. The rest of the menu stays, because Tokens and Documentation still work.
test('none mode offers no sign out, since there is nothing to sign out of', async () => {
  renderApp(<Header user={alice} authProvider="none" />)
  const trigger = screen.getByRole('button', { name: /account menu/i })
  trigger.focus()
  await userEvent.keyboard('{Enter}')
  expect(await screen.findByRole('menuitem', { name: 'Tokens' })).toBeInTheDocument()
  expect(screen.queryByRole('menuitem', { name: 'Sign out' })).not.toBeInTheDocument()
  expect(document.querySelector('form[action="/auth/logout"]')).toBeNull()
})

// An upload replaces the identity provider's picture everywhere, the header included, so the two
// have to be tried in that order here as well.
test('an uploaded picture is what the trigger shows, over the identity provider one', () => {
  const { container, rerender } = renderApp(<Header user={{ ...alice, picture: 'https://idp.example.com/a.png' }} authProvider="oidc" />)
  expect(container.querySelector('img')).toHaveAttribute('src', 'https://idp.example.com/a.png')
  rerender(<Header user={{ ...alice, picture: 'https://idp.example.com/a.png', avatarUrl: '/api/v1/users/A/avatar?v=abc' }} authProvider="oidc" />)
  expect(container.querySelector('img')).toHaveAttribute('src', '/api/v1/users/A/avatar?v=abc')
})

test('admins get the all-sites switch, which writes ?all=true', async () => {
  renderApp(<Header user={{ ...alice, admin: true }} authProvider="oidc" />)
  const sw = screen.getByRole('switch', { name: 'Show all sites' })
  // The name has to be on the control itself. jsdom's name computation is happy to take it from the
  // wrapping label, but a real browser's accessibility tree showed this switch unnamed, so the
  // assertion above alone would pass here and still leave an unnamed switch in the browser.
  expect(sw).toHaveAttribute('aria-label', 'Show all sites')
  expect(sw).toHaveAttribute('aria-checked', 'false')
  await userEvent.click(sw)
  expect(sw).toHaveAttribute('aria-checked', 'true')
})
