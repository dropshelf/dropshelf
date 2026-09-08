import { useQuery } from '@tanstack/react-query'
import { screen } from '@testing-library/react'
import { useLocation } from 'react-router'
import { expect, test } from 'vitest'
import { renderApp } from './render'

function Probe({ label }: { label: string }) {
  const location = useLocation()
  const answer = useQuery({ queryKey: ['probe'], queryFn: () => Promise.resolve('answered') })
  return <p>{`${label} ${location.pathname} ${answer.data ?? 'waiting'}`}</p>
}

test('renderApp mounts at the given route and keeps its providers across a rerender', async () => {
  const { rerender } = renderApp(<Probe label="first" />, { route: '/tokens' })
  expect(await screen.findByText('first /tokens answered')).toBeInTheDocument()
  // Later tasks rerender a dialog to change its props. React Testing Library only reapplies the
  // providers on a rerender when they were passed as the wrapper option, so this is the contract.
  rerender(<Probe label="second" />)
  expect(screen.getByText('second /tokens answered')).toBeInTheDocument()
})
