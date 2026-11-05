import { screen } from '@testing-library/react'
import { expect, test } from 'vitest'
import { renderApp } from '../test/render'
import PendingCard from './PendingCard'

// The server picks the name when the person gives none, and the drop's picture is drawn from that
// name. Until it is known the placeholder shows no picture, so none is swapped for another when the
// drop arrives; with a name it draws the drop's own picture already.
test('with no name yet the placeholder draws no picture, with one it draws the drop’s own', () => {
  const unnamed = renderApp(<PendingCard slug={null} folder="site" state={{ kind: 'uploading', percent: 10 }} onOpen={() => {}} />)
  expect(screen.getByRole('article').querySelector('.drop-picture')).toBeNull()
  unnamed.unmount()
  renderApp(<PendingCard slug="field-notes" folder="site" state={{ kind: 'uploading', percent: 10 }} onOpen={() => {}} />)
  expect(screen.getByRole('article').querySelector('.drop-picture')).not.toBeNull()
})
