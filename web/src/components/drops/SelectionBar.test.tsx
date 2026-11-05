import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { expect, test, vi } from 'vitest'
import SelectionBar from './SelectionBar'
import { renderApp } from '../../test/render'

test('announces the count and offers Extend, Who can see it, Delete and Clear', async () => {
  const onExtend = vi.fn()
  const onVisibility = vi.fn()
  const onDelete = vi.fn()
  const onClear = vi.fn()
  renderApp(<SelectionBar count={3} onExtend={onExtend} onVisibility={onVisibility} onDelete={onDelete} onClear={onClear} busy={false} />)
  const bar = screen.getByRole('region', { name: 'Selection' })
  expect(within(bar).getByRole('status')).toHaveTextContent('3 drops selected')
  await userEvent.click(within(bar).getByRole('button', { name: 'Extend' }))
  expect(onExtend).toHaveBeenCalled()
  await userEvent.click(within(bar).getByRole('button', { name: 'Who can see it' }))
  await userEvent.click(await screen.findByRole('menuitem', { name: 'Restricted' }))
  expect(onVisibility).toHaveBeenCalledWith('restricted')
  await userEvent.click(within(bar).getByRole('button', { name: 'Delete…' }))
  expect(onDelete).toHaveBeenCalled()
  await userEvent.click(within(bar).getByRole('button', { name: 'Clear selection' }))
  expect(onClear).toHaveBeenCalled()
})

test('one drop is singular, and busy disables the actions', () => {
  renderApp(<SelectionBar count={1} onExtend={() => {}} onVisibility={() => {}} onDelete={() => {}} onClear={() => {}} busy />)
  expect(screen.getByRole('status')).toHaveTextContent('1 drop selected')
  expect(screen.getByRole('button', { name: 'Extend' })).toBeDisabled()
})

test('Who can see it offers Private', async () => {
  const onVisibility = vi.fn()
  renderApp(<SelectionBar count={1} onExtend={() => {}} onVisibility={onVisibility} onDelete={() => {}} onClear={() => {}} busy={false} />)
  await userEvent.click(screen.getByRole('button', { name: 'Who can see it' }))
  await userEvent.click(await screen.findByRole('menuitem', { name: 'Private' }))
  expect(onVisibility).toHaveBeenCalledWith('private')
})
