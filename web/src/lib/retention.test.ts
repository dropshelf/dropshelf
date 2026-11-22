import { expect, test } from 'vitest'
import { daysOf, expiryFrom, formatRetention, keepLabel, lifetimeLabel, msOf, parseRetention } from './retention'

const SECOND = 1000
const MINUTE = 60 * SECOND
const HOUR = 60 * MINUTE
const DAY = 24 * HOUR

test('retention round-trips', () => {
  expect(parseRetention('7d')).toEqual({ kind: 'days', days: 7 })
  expect(parseRetention('forever')).toEqual({ kind: 'forever' })
  expect(formatRetention({ kind: 'days', days: 30 })).toBe('30d')
  expect(formatRetention({ kind: 'forever' })).toBe('forever')
  expect(daysOf('365d')).toBe(365)
})

test('expiryFrom adds whole days or is null when forever', () => {
  const from = new Date('2026-09-07T12:00:00Z')
  expect(expiryFrom({ kind: 'days', days: 7 }, from)?.toISOString()).toBe('2026-09-14T12:00:00.000Z')
  expect(expiryFrom({ kind: 'forever' }, from)).toBeNull()
})

// Both shapes config.Duration renders. Whole days come as "Nd" and everything else as a Go duration,
// and a token TTL is under no obligation to be a whole number of days: internal/config forces that
// on retention only. daysOf reads "12h0m0s" as 12, which is the reason msOf exists.
test('msOf reads a lifetime in whole days and one in Go duration form', () => {
  expect(msOf('7d')).toBe(7 * DAY)
  expect(msOf('365d')).toBe(365 * DAY)
  expect(msOf('12h0m0s')).toBe(12 * HOUR)
  expect(msOf('732h0m0s')).toBe(732 * HOUR)
  expect(msOf('1h30m0s')).toBe(90 * MINUTE)
  expect(msOf('30s')).toBe(30 * SECOND)
  expect(msOf('1.5s')).toBe(1.5 * SECOND)
  expect(msOf('500ms')).toBe(500)
  expect(msOf('100µs')).toBeCloseTo(0.1)
  // Which is what puts the shortest lifetime on offer first rather than after 365 days.
  expect(['365d', '12h0m0s', '7d'].sort((a, b) => msOf(a) - msOf(b))).toEqual(['12h0m0s', '7d', '365d'])
})

test('msOf is NaN for a shape it cannot read, digits and all', () => {
  expect(msOf('')).toBeNaN()
  expect(msOf('forever')).toBeNaN()
  expect(msOf('6 months')).toBeNaN()
  expect(msOf('30')).toBeNaN()
  expect(msOf('7 d')).toBeNaN()
})

// Every lifetime on offer is named the same way, in words, whichever shape it arrived in.
test('lifetimeLabel names a lifetime in the largest unit it fills whole', () => {
  expect(lifetimeLabel('7d')).toBe('7 days')
  expect(lifetimeLabel('1d')).toBe('1 day')
  expect(lifetimeLabel('24h0m0s')).toBe('1 day')
  expect(lifetimeLabel('12h0m0s')).toBe('12 hours')
  expect(lifetimeLabel('1h0m0s')).toBe('1 hour')
  // 732 hours is 30.5 days, so days would have to lie about it and hours do not.
  expect(lifetimeLabel('732h0m0s')).toBe('732 hours')
  expect(lifetimeLabel('1h30m0s')).toBe('90 minutes')
  expect(lifetimeLabel('30s')).toBe('30 seconds')
})

// The two ends where there are no words to be had: a lifetime finer than a second, which no operator
// configures, and a string this dashboard cannot read at all. Both are said verbatim rather than
// dressed up, and msOf still sorts the first of them.
test('lifetimeLabel says a lifetime it has no words for verbatim', () => {
  expect(lifetimeLabel('1.5s')).toBe('1.5s')
  expect(lifetimeLabel('500ms')).toBe('500ms')
  expect(lifetimeLabel('6 months')).toBe('6 months')
})

// A half-typed custom field is the reachable case: daysOf('') is NaN, and a Date built from it
// formats as "Invalid Date", which is not something to put in front of a reader.
test('expiryFrom is null rather than an invalid date when the days are not a number', () => {
  const from = new Date('2026-09-07T12:00:00Z')
  expect(expiryFrom(parseRetention(''), from)).toBeNull()
  expect(daysOf('')).toBeNaN()
})

// The words the drop zone's dialog and the viewer's Keep online use for a retention: the design's
// "Keep for 7 days" and "Forever", never "7d" or "forever".
test('keepLabel names a retention the way the design does', () => {
  expect(keepLabel('1d')).toBe('1 day')
  expect(keepLabel('7d')).toBe('7 days')
  expect(keepLabel('30d')).toBe('30 days')
  expect(keepLabel('90d')).toBe('90 days')
  expect(keepLabel('365d')).toBe('365 days')
  expect(keepLabel('45d')).toBe('45 days')
  expect(keepLabel('forever')).toBe('Forever')
  expect(keepLabel('12h')).toBe('12h')
})
