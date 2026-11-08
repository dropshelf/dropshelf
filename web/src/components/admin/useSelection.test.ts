import { act, renderHook } from '@testing-library/react'
import { expect, test } from 'vitest'
import { useSelection } from './useSelection'

test('a row that leaves the screen leaves the selection, and does not come back selected with the row', () => {
  const { result, rerender } = renderHook(({ keys, scope }) => useSelection(keys, scope), { initialProps: { keys: ['a', 'b', 'c'], scope: 's' } })
  act(() => result.current.toggle('a', true, false))
  act(() => result.current.toggle('b', true, false))
  expect(result.current.selected).toEqual(['a', 'b'])

  rerender({ keys: ['b', 'c'], scope: 's' })
  expect(result.current.selected).toEqual(['b'])
  rerender({ keys: ['a', 'b', 'c'], scope: 's' })
  expect(result.current.selected).toEqual(['b'])
  expect(result.current.all).toBe('indeterminate')
})

test('a new scope clears the selection', () => {
  const { result, rerender } = renderHook(({ keys, scope }) => useSelection(keys, scope), { initialProps: { keys: ['a', 'b'], scope: 's' } })
  act(() => result.current.setAll(true))
  expect(result.current.count).toBe(2)
  rerender({ keys: ['a', 'b'], scope: 't' })
  expect(result.current.count).toBe(0)
})
