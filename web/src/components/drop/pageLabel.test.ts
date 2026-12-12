import { expect, test } from 'vitest'
import { pageLabel } from './pageLabel'

test('a short page key stays as it is', () => {
  expect(pageLabel('/pricing')).toBe('/pricing')
  expect(pageLabel('/')).toBe('/')
  expect(pageLabel('/' + 'a'.repeat(23))).toHaveLength(24)
})

test('past 24 characters it is cut in the middle', () => {
  const key = '/docs/guides/getting-started#x' // 30 characters
  const label = pageLabel(key)
  expect(Array.from(label)).toHaveLength(24)
  expect(label).toBe('/docs/guides…g-started#x')
  expect(label.startsWith(key.slice(0, 12))).toBe(true)
  expect(label.endsWith(key.slice(-11))).toBe(true)
})

test('an emoji is never cut in half', () => {
  const key = '/' + '🎉'.repeat(30)
  const label = pageLabel(key)
  expect(Array.from(label)).toHaveLength(24)
  expect(label).toBe('/' + '🎉'.repeat(11) + '…' + '🎉'.repeat(11))
})
