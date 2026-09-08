import { expect, test } from 'vitest'
import { daysOf, expiryFrom, formatRetention, parseRetention } from './retention'

test('retention round-trips', () => {
  expect(parseRetention('7d')).toEqual({ kind: 'days', days: 7 })
  expect(parseRetention('pinned')).toEqual({ kind: 'pinned' })
  expect(formatRetention({ kind: 'days', days: 30 })).toBe('30d')
  expect(formatRetention({ kind: 'pinned' })).toBe('pinned')
  expect(daysOf('365d')).toBe(365)
})

test('expiryFrom adds whole days or is null when pinned', () => {
  const from = new Date('2026-09-07T12:00:00Z')
  expect(expiryFrom({ kind: 'days', days: 7 }, from)?.toISOString()).toBe('2026-09-14T12:00:00.000Z')
  expect(expiryFrom({ kind: 'pinned' }, from)).toBeNull()
})

// A half-typed custom field is the reachable case: daysOf('') is NaN, and a Date built from it
// formats as "Invalid Date", which is not something to put in front of a reader.
test('expiryFrom is null rather than an invalid date when the days are not a number', () => {
  const from = new Date('2026-09-07T12:00:00Z')
  expect(expiryFrom(parseRetention(''), from)).toBeNull()
  expect(daysOf('')).toBeNaN()
})
