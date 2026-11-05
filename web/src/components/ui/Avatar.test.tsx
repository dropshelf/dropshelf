import { fireEvent, render, screen } from '@testing-library/react'
import { expect, test } from 'vitest'
import Avatar from './Avatar'

test('shows the picture when there is one', () => {
  const { container } = render(<Avatar name="Alice Lund" email="alice@example.com" src="/p.png" />)
  const img = container.querySelector('img')
  expect(img).toHaveAttribute('src', '/p.png')
  expect(img).toHaveAttribute('alt', '')
})

test('else the avatar route for the user, falling back to initials when it answers nothing', () => {
  const { container } = render(<Avatar name="Alice Lund" email="alice@example.com" userId="U" />)
  const img = container.querySelector('img')
  expect(img).toHaveAttribute('src', '/api/v1/users/U/avatar')
  fireEvent.error(img!)
  expect(container.querySelector('img')).toBeNull()
  expect(screen.getByText('AL')).toHaveAttribute('aria-hidden', 'true')
})

test('else initials, from the name or the email', () => {
  render(<Avatar name="" email="carol@example.com" />)
  expect(screen.getByText('CA')).toHaveAttribute('aria-hidden', 'true')
})
