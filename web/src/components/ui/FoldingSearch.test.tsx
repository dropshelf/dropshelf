import { screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { expect, test } from 'vitest'
import FoldingSearch from './FoldingSearch'
import { renderApp } from '../../test/render'

function Harness({ start = '' }: { start?: string }) {
  const [q, setQ] = useState(start)
  return (
    <>
      <FoldingSearch label="Search members" value={q} onChange={setQ} />
      <button type="button">Elsewhere</button>
    </>
  )
}

// One search for every toolbar: an icon until it is wanted, a field while it holds words.
test('folds to an icon, opens on a click or /, and folds again once it is left empty', async () => {
  renderApp(<Harness />)
  // Folded, the icon is the only control; the field is there but hidden (by CSS, which jsdom does not apply).
  const icon = () => screen.queryByRole('button', { name: 'Search members' })
  expect(icon()).not.toBeNull()
  await userEvent.click(screen.getByRole('button', { name: 'Search members' }))
  const field = screen.getByRole('searchbox', { name: 'Search members' })
  expect(field).toHaveFocus()
  expect(icon()).toBeNull()
  expect(field).toHaveAttribute('placeholder', 'Search members')

  // Words keep it open after the focus leaves; Escape clears them, and a second Escape folds it.
  await userEvent.type(field, 'car')
  await userEvent.click(screen.getByRole('button', { name: 'Elsewhere' }))
  expect(screen.getByRole('searchbox', { name: 'Search members' })).toHaveValue('car')
  await userEvent.click(screen.getByRole('searchbox', { name: 'Search members' }))
  await userEvent.keyboard('{Escape}')
  expect(screen.getByRole('searchbox', { name: 'Search members' })).toHaveValue('')
  await userEvent.keyboard('{Escape}')
  expect(icon()).not.toBeNull()
  expect(screen.getByRole('searchbox', { name: 'Search members' })).not.toHaveFocus()

  // The / key opens it from anywhere on the page.
  await userEvent.keyboard('/')
  expect(screen.getByRole('searchbox', { name: 'Search members' })).toHaveFocus()
})

test('starts open when it already holds words', () => {
  renderApp(<Harness start="ada" />)
  expect(screen.getByRole('searchbox', { name: 'Search members' })).toHaveValue('ada')
  expect(screen.queryByRole('button', { name: 'Search members' })).toBeNull()
})
