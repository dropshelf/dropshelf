import { expect, test } from 'vitest'
import { expiryOf, relative } from './expiry'

const now = new Date('2026-09-07T12:00:00Z')
const at = (h: number) => new Date(now.getTime() + h * 3600_000).toISOString()

test('levels follow spec 18', () => {
  expect(expiryOf({ expiresAt: null, retention: 'pinned' }, now)).toEqual({ level: 'pinned', text: 'Pinned' })
  expect(expiryOf({ expiresAt: at(24 * 6), retention: '7d' }, now).level).toBe('ok')
  expect(expiryOf({ expiresAt: at(24 * 20), retention: '30d' }, now).level).toBe('ok')
  expect(expiryOf({ expiresAt: at(40), retention: '30d' }, now).level).toBe('amber') // under 48 hours
  expect(expiryOf({ expiresAt: at(24 * 10), retention: '30d' }, now).level).toBe('amber') // under half the period
  expect(expiryOf({ expiresAt: at(24 * 3), retention: '7d' }, now).level).toBe('amber')
  expect(expiryOf({ expiresAt: at(20), retention: '30d' }, now).level).toBe('red')
  expect(expiryOf({ expiresAt: at(-1), retention: '7d' }, now)).toEqual({ level: 'expired', text: 'Expired' })
  expect(expiryOf({ expiresAt: at(3), retention: '7d' }, now).text).toBe('Expires in 3 hours')
})

// The one place the sentence departs from relative's largest-whole-unit rule. Between one and two
// days, which is exactly the band spec 18 turns amber, "in 2 days" beside an amber mark reads as a
// mistake in the colour rather than as the warning it is.
test('the day before last is counted in hours, so the words and the colour agree', () => {
  expect(expiryOf({ expiresAt: at(40), retention: '30d' }, now).text).toBe('Expires in 40 hours')
  expect(expiryOf({ expiresAt: at(25), retention: '30d' }, now).text).toBe('Expires in 25 hours')
  // On either side of the band relative says it, and its rounding is what the reader sees.
  expect(expiryOf({ expiresAt: at(23), retention: '30d' }, now).text).toBe('Expires in 23 hours')
  expect(expiryOf({ expiresAt: at(60), retention: '30d' }, now).text).toBe('Expires in 3 days')
})

test('relative renders hours, days and the past', () => {
  expect(relative(now, new Date(now.getTime() + 3 * 3600_000))).toBe('in 3 hours')
  expect(relative(now, new Date(now.getTime() + 2 * 86400_000))).toBe('in 2 days')
  expect(relative(now, new Date(now.getTime() - 45 * 60_000))).toBe('45 minutes ago')
  expect(relative(now, new Date(now.getTime() - 30_000))).toBe('just now')
})

// A retention this dashboard cannot parse degrades to the 48-hour rule rather than to a level nobody
// can read: NaN loses every comparison, so the half-period test simply never fires. The three levels
// below are the same ones the "Nd" cases get, which is the point.
test('a retention this dashboard cannot parse still gets an honest level', () => {
  expect(expiryOf({ expiresAt: at(20), retention: '6 months' }, now).level).toBe('red')
  expect(expiryOf({ expiresAt: at(40), retention: '6 months' }, now).level).toBe('amber')
  expect(expiryOf({ expiresAt: at(24 * 300), retention: '6 months' }, now).level).toBe('ok')
})

// A site the server has not reaped yet is expired the moment its instant passes, and the row says so
// rather than counting a negative number of hours. The last minute before that gets its own sentence,
// because relative's "just now" is true of the past and wrong of a deadline.
test('the boundary between expired and red is the instant itself', () => {
  expect(expiryOf({ expiresAt: now.toISOString(), retention: '7d' }, now)).toEqual({ level: 'expired', text: 'Expired' })
  expect(expiryOf({ expiresAt: at(0.001), retention: '7d' }, now)).toEqual({ level: 'red', text: 'Expires within a minute' })
})
