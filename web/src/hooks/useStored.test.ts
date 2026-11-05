import { act, renderHook } from '@testing-library/react'
import { afterEach, expect, test, vi } from 'vitest'
import { useStored } from './useStored'

afterEach(() => {
  vi.unstubAllGlobals()
  localStorage.clear()
})

test('reads the stored value, falls back to initial, and writes through', () => {
  localStorage.setItem('od.x', '{"a":1}')
  const { result } = renderHook(() => useStored('od.x', { a: 0 }))
  expect(result.current[0]).toEqual({ a: 1 })
  act(() => result.current[1]({ a: 2 }))
  expect(result.current[0]).toEqual({ a: 2 })
  expect(localStorage.getItem('od.x')).toBe('{"a":2}')

  const fresh = renderHook(() => useStored('od.y', 'start'))
  expect(fresh.result.current[0]).toBe('start')
})

test('a value the codec rejects is ignored', () => {
  localStorage.setItem('od.t', 'bogus')
  const codec = { read: (raw: string) => (raw === 'dark' || raw === 'light' ? raw : undefined), write: (v: string) => v }
  const { result } = renderHook(() => useStored<string>('od.t', 'system', codec))
  expect(result.current[0]).toBe('system')
  act(() => result.current[1]('dark'))
  expect(localStorage.getItem('od.t')).toBe('dark')
})

test('a localStorage that throws leaves the initial value and does not throw', () => {
  vi.stubGlobal('localStorage', {
    getItem() {
      throw new Error('blocked')
    },
    setItem() {
      throw new Error('blocked')
    },
  })
  const { result } = renderHook(() => useStored('od.z', 'fallback'))
  expect(result.current[0]).toBe('fallback')
  act(() => result.current[1]('next'))
  expect(result.current[0]).toBe('next')
})
