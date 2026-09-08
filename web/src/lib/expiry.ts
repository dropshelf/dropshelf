import { daysOf } from './retention'

export type ExpiryLevel = 'pinned' | 'ok' | 'amber' | 'red' | 'expired'
export type Expiry = { level: ExpiryLevel; text: string }

const rtf = new Intl.RelativeTimeFormat('en', { numeric: 'always' })
const MINUTE = 60_000
const HOUR = 3600_000
const DAY = 24 * HOUR

/** relative renders the distance between two instants in the largest whole unit; under a minute is "just now". */
export function relative(from: Date, to: Date): string {
  const ms = to.getTime() - from.getTime()
  const abs = Math.abs(ms)
  if (abs < MINUTE) return 'just now'
  const sign = Math.sign(ms)
  if (abs < HOUR) return rtf.format(sign * Math.round(abs / MINUTE), 'minute')
  if (abs < DAY) return rtf.format(sign * Math.round(abs / HOUR), 'hour')
  return rtf.format(sign * Math.round(abs / DAY), 'day')
}

/**
 * expiryOf applies spec 18: amber under 48 hours or under half the retention period, red under 24
 * hours. The level and the text are produced together, because colour is never allowed to be the
 * only signal: the sentence says how long is left, and the caller draws a different icon per level.
 *
 * The half-period rule reads daysOf(site.retention), which is NaN for any retention the server
 * returns that is neither "pinned" nor "Nd". Every comparison against NaN is false, so such a site
 * degrades to the 48-hour and 24-hour rules alone. That is the right degradation and not a bug: the
 * two absolute thresholds are the ones spec 18 states in hours, and a policy this dashboard cannot
 * parse is no reason to withhold them.
 */
export function expiryOf(site: { expiresAt: string | null; retention: string }, now: Date = new Date()): Expiry {
  if (site.expiresAt === null || site.retention === 'pinned') return { level: 'pinned', text: 'Pinned' }
  const at = new Date(site.expiresAt)
  const left = at.getTime() - now.getTime()
  if (left <= 0) return { level: 'expired', text: 'Expired' }
  // relative says "just now" under a minute, which is true of the past and wrong of a deadline: a
  // site with forty seconds left would read "Expires just now" and look like one already gone.
  if (left < MINUTE) return { level: 'red', text: 'Expires within a minute' }
  const half = (daysOf(site.retention) * DAY) / 2
  let level: ExpiryLevel = 'ok'
  if (left < 24 * HOUR) level = 'red'
  else if (left < 48 * HOUR || left < half) level = 'amber'
  // Between one and two days the sentence stays in hours. relative's own rule is the largest whole
  // unit, which rounds 40 hours to "in 2 days", and that is exactly the band spec 18 turns amber: an
  // amber row saying "in 2 days" reads as a mistake in the colour rather than as a warning. Above 48
  // hours the two agree again and relative says it.
  const said = left >= DAY && left < 2 * DAY ? rtf.format(Math.round(left / HOUR), 'hour') : relative(now, at)
  return { level, text: `Expires ${said}` }
}
