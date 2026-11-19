import { expect, test } from 'vitest'
import { agoCompact, agoShort, expiryOf, lifeFraction, relative, shortAgo, timeLeft, updatedAgo } from './expiry'

const now = new Date('2026-09-07T12:00:00Z')
const at = (h: number) => new Date(now.getTime() + h * 3600_000).toISOString()

test('levels follow the design rule: 7 days capped by half the retention, danger under 24 hours', () => {
  expect(expiryOf({ expiresAt: null, retention: 'forever' }, now)).toEqual({ level: 'forever', text: 'No expiry' })
  expect(expiryOf({ expiresAt: null, retention: '' }, now)).toEqual({ level: 'forever', text: 'No expiry' })
  expect(expiryOf({ expiresAt: at(24 * 6 + 23), retention: '7d' }, now).level).toBe('ok') // 6d23h of 7d: more than half left
  expect(expiryOf({ expiresAt: at(24 * 3), retention: '7d' }, now).level).toBe('warning') // 3d of 7d
  expect(expiryOf({ expiresAt: at(24 * 6), retention: '30d' }, now).level).toBe('warning') // 6d of 30d
  expect(expiryOf({ expiresAt: at(24 * 8), retention: '30d' }, now).level).toBe('ok') // 8d: not under 7
  expect(expiryOf({ expiresAt: at(13), retention: '1d' }, now).level).toBe('ok') // 13h of 24h: more than half
  expect(expiryOf({ expiresAt: at(11), retention: '1d' }, now).level).toBe('danger') // under 24h always
  expect(expiryOf({ expiresAt: at(20), retention: '30d' }, now).level).toBe('danger')
  expect(expiryOf({ expiresAt: at(24 * 6), retention: '' }, now).level).toBe('warning') // unparsable: 7 days alone
  expect(expiryOf({ expiresAt: at(24 * 8), retention: '12h0m0s' }, now).level).toBe('ok')
  expect(expiryOf({ expiresAt: at(24 * 6.5), retention: '12h0m0s' }, now).level).toBe('warning') // not Nd: 7 days alone
  expect(lifeFraction({ expiresAt: at(24 * 6.5), retention: '12h0m0s' }, now)).toBeNull()
  expect(expiryOf({ expiresAt: at(-1), retention: '7d' }, now)).toEqual({ level: 'expired', text: 'Expired' })
  expect(expiryOf({ expiresAt: at(3), retention: '7d' }, now).text).toBe('Expires in 3 hours')
})

// The one place the sentence departs from relative's largest-whole-unit rule. Between one and two
// days, "in 2 days" beside a warning reads as a mistake in the colour rather than as the warning it is.
test('the day before last is counted in hours, so the words and the colour agree', () => {
  expect(expiryOf({ expiresAt: at(40), retention: '30d' }, now).text).toBe('Expires in 40 hours')
  expect(expiryOf({ expiresAt: at(25), retention: '30d' }, now).text).toBe('Expires in 25 hours')
  expect(expiryOf({ expiresAt: at(23), retention: '30d' }, now).text).toBe('Expires in 23 hours')
  expect(expiryOf({ expiresAt: at(60), retention: '30d' }, now).text).toBe('Expires in 3 days')
})

test('timeLeft, shortAgo and lifeFraction use the design words', () => {
  expect(timeLeft({ expiresAt: at(24 * 5 + 2), retention: '30d' }, now)).toBe('5 days left')
  expect(timeLeft({ expiresAt: at(26), retention: '30d' }, now)).toBe('1 day left')
  expect(timeLeft({ expiresAt: at(10), retention: '30d' }, now)).toBe('10 hours left')
  expect(timeLeft({ expiresAt: at(1.4), retention: '30d' }, now)).toBe('1 hour left')
  expect(timeLeft({ expiresAt: at(0.5), retention: '30d' }, now)).toBe('Less than an hour left')
  expect(timeLeft({ expiresAt: at(-1), retention: '30d' }, now)).toBe('Expired')
  expect(timeLeft({ expiresAt: null, retention: 'forever' }, now)).toBeNull()
  expect(shortAgo(new Date(now.getTime() - 30_000), now)).toBe('now')
  expect(shortAgo(new Date(now.getTime() - 5 * 60_000), now)).toBe('5 min')
  expect(shortAgo(new Date(now.getTime() - 2 * 3600_000), now)).toBe('2 h')
  expect(shortAgo(new Date(now.getTime() - 3 * 86400_000), now)).toBe('3 d')
  expect(shortAgo(new Date(now.getTime() - 9 * 86400_000), now)).toBe('29 Aug')
  expect(shortAgo(new Date(''), now)).toBe('')
  expect(lifeFraction({ expiresAt: at(24 * 15), retention: '30d' }, now)).toBeCloseTo(0.5)
  expect(lifeFraction({ expiresAt: at(24 * 40), retention: '30d' }, now)).toBe(1)
  expect(lifeFraction({ expiresAt: null, retention: 'forever' }, now)).toBeNull()
  expect(lifeFraction({ expiresAt: at(24), retention: '' }, now)).toBeNull()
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
  expect(expiryOf({ expiresAt: at(20), retention: '6 months' }, now).level).toBe('danger')
  expect(expiryOf({ expiresAt: at(40), retention: '6 months' }, now).level).toBe('warning')
  expect(expiryOf({ expiresAt: at(24 * 8), retention: '6 months' }, now).level).toBe('ok')
})

// A drop the server has not reaped yet is expired the moment its instant passes, and the row says so
// rather than counting a negative number of hours. The last minute before that gets its own sentence,
// because relative's "just now" is true of the past and wrong of a deadline.
test('the boundary between expired and danger is the instant itself', () => {
  expect(expiryOf({ expiresAt: now.toISOString(), retention: '7d' }, now)).toEqual({ level: 'expired', text: 'Expired' })
  expect(expiryOf({ expiresAt: at(0.001), retention: '7d' }, now)).toEqual({ level: 'danger', text: 'Expires within a minute' })
})

test('agoShort is the notification time: just now, minutes, hours, days, then the date', () => {
  const at = new Date('2026-11-08T12:00:00Z')
  const before = (ms: number) => new Date(at.getTime() - ms)
  expect(agoShort(before(20_000), at)).toBe('just now')
  expect(agoShort(before(5 * 60_000), at)).toBe('5m ago')
  expect(agoShort(before(2 * 3_600_000), at)).toBe('2h ago')
  expect(agoShort(before(3 * 86_400_000), at)).toBe('3d ago')
  expect(agoShort(before(10 * 86_400_000), at)).toBe('29 Oct')
})

test('agoCompact is a comment time: now, 2m, 2h, 2d, then the date, with the year when it is not this one', () => {
  const at = new Date('2026-11-08T12:00:00Z')
  const before = (ms: number) => new Date(at.getTime() - ms)
  expect(agoCompact(before(20_000), at)).toBe('now')
  expect(agoCompact(before(2 * 60_000), at)).toBe('2m')
  expect(agoCompact(before(2 * 3_600_000), at)).toBe('2h')
  expect(agoCompact(before(2 * 86_400_000), at)).toBe('2d')
  expect(agoCompact(before(10 * 86_400_000), at)).toBe('29 Oct')
  expect(agoCompact(new Date('2025-10-12T12:00:00Z'), at)).toBe('12 Oct 2025')
})

test('updatedAgo says the time since a change in the version rows\' words', () => {
  const now = new Date('2026-11-18T12:00:00Z')
  expect(updatedAgo(new Date(now.getTime() - 30_000), now)).toBe('just now')
  expect(updatedAgo(new Date(now.getTime() - 5 * 60_000), now)).toBe('5m ago')
  expect(updatedAgo(new Date(now.getTime() - 2 * 3_600_000), now)).toBe('2h ago')
  expect(updatedAgo(new Date(now.getTime() - 3 * 86_400_000), now)).toBe('3d ago')
  expect(updatedAgo(new Date('2026-09-09T10:00:00Z'), now)).toMatch(/^on 9 Sept?$/)
  expect(updatedAgo(new Date('2025-09-09T10:00:00Z'), now)).toMatch(/^on 9 Sept? 2025$/)
  expect(updatedAgo(new Date(''), now)).toBe('')
})
