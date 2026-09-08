import { render, screen } from '@testing-library/react'
import { vi } from 'vitest'
import App from './App'

test('shows who is signed in', async () => {
  vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ email: 'a@example.com', name: 'Arman', admin: true }), { status: 200 })))
  render(<App />)
  expect(await screen.findByText('Signed in as Arman')).toBeInTheDocument()
})
