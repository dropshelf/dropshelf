import { act, renderHook } from '@testing-library/react'
import { afterEach, expect, test, vi } from 'vitest'
import { useTheme } from './useTheme'

// A matchMedia whose answer can change: the hook reads `matches` again on every change event, so
// the stub has to move its answer as well as fire its listeners.
function stubMedia(matches: boolean) {
  let current = matches
  const listeners: ((e: { matches: boolean }) => void)[] = []
  vi.stubGlobal(
    'matchMedia',
    vi.fn(() => ({
      get matches() {
        return current
      },
      addEventListener: (_: string, l: (e: { matches: boolean }) => void) => listeners.push(l),
      removeEventListener: () => {},
    })),
  )
  return (next: boolean) => {
    current = next
    listeners.forEach((l) => l({ matches: next }))
  }
}

afterEach(() => {
  vi.unstubAllGlobals()
  localStorage.clear()
  document.documentElement.classList.remove('dark')
})

test('system follows prefers-color-scheme and sets the dark class', () => {
  const flip = stubMedia(true)
  const { result } = renderHook(() => useTheme())
  expect(result.current.theme).toBe('system')
  expect(result.current.dark).toBe(true)
  expect(document.documentElement.classList.contains('dark')).toBe(true)
  act(() => flip(false))
  expect(document.documentElement.classList.contains('dark')).toBe(false)
})

test('an explicit choice is stored under od.theme as the bare word and applied', () => {
  stubMedia(true)
  const { result } = renderHook(() => useTheme())
  act(() => result.current.setTheme('light'))
  expect(result.current.dark).toBe(false)
  expect(document.documentElement.classList.contains('dark')).toBe(false)
  expect(localStorage.getItem('od.theme')).toBe('light')
  act(() => result.current.setTheme('dark'))
  expect(document.documentElement.classList.contains('dark')).toBe(true)
})
