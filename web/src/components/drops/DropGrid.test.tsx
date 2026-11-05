import { screen } from '@testing-library/react'
import { expect, test, vi } from 'vitest'
import DropGrid from './DropGrid'
import { drop, me, theirs } from '../../test/fixtures'
import { renderApp } from '../../test/render'

test('renders one card per drop in order, the pending node first', () => {
  const onOpen = vi.fn()
  renderApp(<DropGrid drops={[drop('a'), theirs('b'), drop('c')]} me={me} page="yours" states={{ c: { kind: 'waiting', version: 2 } }} pending={<article aria-label="pending">Uploading</article>} onOpen={onOpen} />)
  const cards = screen.getAllByRole('article')
  expect(cards.map((c) => c.getAttribute('aria-label') ?? c.getAttribute('aria-labelledby'))).toHaveLength(4)
  expect(cards[0]).toHaveAccessibleName('pending')
  expect(cards[1]).toHaveAccessibleName('a.drop.example.com')
  expect(cards[3]).toHaveTextContent('v2 waiting')
})
