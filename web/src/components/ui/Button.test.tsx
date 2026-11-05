import { render, screen } from '@testing-library/react'
import { expect, test } from 'vitest'
import Button from './Button'

test('a button defaults to type button and the variants and sizes all render a named button', () => {
  render(
    <>
      <Button>Save</Button>
      <Button variant="secondary">Emphasis</Button>
      <Button variant="outline" size="sm">Outline</Button>
      <Button variant="ghost" size="icon" aria-label="Close">x</Button>
      <Button variant="danger">Delete</Button>
    </>,
  )
  expect(screen.getByRole('button', { name: 'Save' })).toHaveAttribute('type', 'button')
  for (const name of ['Emphasis', 'Outline', 'Close', 'Delete']) expect(screen.getByRole('button', { name })).toBeInTheDocument()
})

test('loading disables the button and says it is busy while keeping its label', () => {
  render(<Button loading>Put it online</Button>)
  const b = screen.getByRole('button', { name: 'Put it online' })
  expect(b).toBeDisabled()
  expect(b).toHaveAttribute('aria-busy', 'true')
})
