import { expect, test } from 'vitest'
import { slugShape } from './slug'

test('slugShape mirrors the server rule', () => {
  expect(slugShape('')).toBe('empty')
  expect(slugShape('lunch-votes')).toBe('ok')
  expect(slugShape('a')).toBe('ok')
  expect(slugShape('-a')).toBe('invalid')
  expect(slugShape('a-')).toBe('invalid')
  expect(slugShape('Lunch')).toBe('invalid')
  expect(slugShape('a'.repeat(53))).toBe('ok')
  expect(slugShape('a'.repeat(54))).toBe('invalid')
  expect(slugShape('a b')).toBe('invalid')
})

// internal/slug/slug.go rejects -- as well as the pattern, so a shape check that allowed it would
// call a name valid and then be contradicted by the availability answer's "invalid" reason.
test('slugShape rejects a double hyphen, as the server does', () => {
  expect(slugShape('lunch--votes')).toBe('invalid')
  expect(slugShape('a--')).toBe('invalid')
  expect(slugShape('lunch-votes-2')).toBe('ok')
})
