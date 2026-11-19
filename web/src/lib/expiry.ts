// A retention's length in days, for the half-period cap and the life bar: only the "Nd" the server
// writes for drops counts. A token's lifetime ("12h0m0s") or an empty string has no length here,
// so the absolute thresholds stand alone and no bar is drawn.
function periodDays(retention: string): number {
  return /^\d+d$/.test(retention) ? Number.parseInt(retention, 10) : NaN
}

export type ExpiryLevel = 'forever' | 'ok' | 'warning' | 'danger' | 'expired'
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
 * expiryOf applies the design system's rule (design 2026-10-17 section 8.1): warning when less than
 * 7 days is left and less than half the retention period remains, danger under 24 hours, with the
 * same cap. The half-period cap is what keeps a drop kept for a week from wearing a warning from the
 * moment it goes online. The level and the text are produced together, because colour is never
 * allowed to be the only signal: the sentence says how long is left, and the caller draws a different
 * icon per level.
 *
 * The half-period rule reads periodDays(drop.retention), which is NaN for any retention that is not
 * "Nd" (a token's lifetime, say). NaN loses every comparison, so such a drop warns on the 7-day rule
 * alone, which is the honest degradation: the absolute thresholds are the design's, and a policy this
 * dashboard cannot parse is no reason to withhold them.
 */
export function expiryOf(drop: { expiresAt: string | null; retention: string }, now: Date = new Date()): Expiry {
  if (drop.expiresAt === null || drop.retention === 'forever') return { level: 'forever', text: 'No expiry' }
  const at = new Date(drop.expiresAt)
  const left = at.getTime() - now.getTime()
  if (left <= 0) return { level: 'expired', text: 'Expired' }
  // relative says "just now" under a minute, which is true of the past and wrong of a deadline: a
  // drop with forty seconds left would read "Expires just now" and look like one already gone.
  if (left < MINUTE) return { level: 'danger', text: 'Expires within a minute' }
  const half = (periodDays(drop.retention) * DAY) / 2
  let level: ExpiryLevel = 'ok'
  // Both thresholds are capped by half the period: a drop kept for one day is red for its last
  // twelve hours, not from the moment it goes online. An unparsable retention has no half, so the
  // absolute thresholds stand alone.
  const pastHalf = !(left >= half)
  if (left < 24 * HOUR && pastHalf) level = 'danger'
  else if (left < 7 * DAY && pastHalf) level = 'warning'
  // Between one and two days the sentence stays in hours. relative's own rule is the largest whole
  // unit, which rounds 40 hours to "in 2 days", and a warning row saying "in 2 days" reads as a
  // mistake in the colour rather than as a warning. Above 48 hours the two agree again and relative
  // says it.
  const said = left >= DAY && left < 2 * DAY ? rtf.format(Math.round(left / HOUR), 'hour') : relative(now, at)
  return { level, text: `Expires ${said}` }
}

/**
 * timeLeft is the design's badge wording: "5 days left", "1 day left", "10 hours left". Days are
 * whole days rounded down once more than a day is left, hours likewise under that, and the last hour
 * has a sentence of its own. null is a drop with no expiry, which wears no badge at all.
 */
export function timeLeft(drop: { expiresAt: string | null; retention: string }, now: Date = new Date()): string | null {
  if (drop.expiresAt === null || drop.retention === 'forever') return null
  const left = new Date(drop.expiresAt).getTime() - now.getTime()
  if (left <= 0) return 'Expired'
  if (left >= DAY) {
    const d = Math.floor(left / DAY)
    return `${d} ${d === 1 ? 'day' : 'days'} left`
  }
  if (left >= HOUR) {
    const h = Math.floor(left / HOUR)
    return `${h} ${h === 1 ? 'hour' : 'hours'} left`
  }
  return 'Less than an hour left'
}

const dayMonth = new Intl.DateTimeFormat('en-GB', { day: 'numeric', month: 'short' })

/**
 * shortAgo is the card's time since the last update: "now" under a minute, then "5 min", "2 h",
 * "3 d" up to six days, then the date. The full date lives in the element's title and datetime.
 */
/**
 * updatedAgo is the time since a change as the viewer's Overview says it, in the version rows' words
 * (agoCompact): "2h ago" for a week, then "on 19 Jun", with the year when it is not this one, and
 * "just now" under a minute. Empty when the date is missing.
 */
export function updatedAgo(date: Date, now: Date = new Date()): string {
  const a = agoCompact(date, now)
  if (!a) return ''
  if (a === 'now') return 'just now'
  return /^\d+[mhd]$/.test(a) ? `${a} ago` : `on ${a}`
}

export function shortAgo(date: Date, now: Date = new Date()): string {
  // A date the server did not send (an empty string in a fixture, a field a future server drops)
  // is nothing to say, not a thrown RangeError on every card.
  if (Number.isNaN(date.getTime())) return ''
  const ms = Math.max(0, now.getTime() - date.getTime())
  if (ms < MINUTE) return 'now'
  if (ms < HOUR) return `${Math.floor(ms / MINUTE)} min`
  if (ms < DAY) return `${Math.floor(ms / HOUR)} h`
  if (ms < 7 * DAY) return `${Math.floor(ms / DAY)} d`
  return dayMonth.format(date)
}

/**
 * agoShort is a notification's time, short enough for the right edge of its row: "just now",
 * "5m ago", "2h ago", "3d ago", then the date ("12 Oct") from a week on.
 */
export function agoShort(date: Date, now: Date = new Date()): string {
  if (Number.isNaN(date.getTime())) return ''
  const ms = Math.max(0, now.getTime() - date.getTime())
  if (ms < MINUTE) return 'just now'
  if (ms < HOUR) return `${Math.floor(ms / MINUTE)}m ago`
  if (ms < DAY) return `${Math.floor(ms / HOUR)}h ago`
  if (ms < 7 * DAY) return `${Math.floor(ms / DAY)}d ago`
  return dayMonth.format(date)
}

/**
 * agoCompact is a comment's time, as tight as it gets: "now", "2m", "2h", "2d", then the date
 * ("12 Oct", with the year when it is not this one). The words for a screen reader are relative()'s.
 */
export function agoCompact(date: Date, now: Date = new Date()): string {
  if (Number.isNaN(date.getTime())) return ''
  const ms = Math.max(0, now.getTime() - date.getTime())
  if (ms < MINUTE) return 'now'
  if (ms < HOUR) return `${Math.floor(ms / MINUTE)}m`
  if (ms < DAY) return `${Math.floor(ms / HOUR)}h`
  if (ms < 7 * DAY) return `${Math.floor(ms / DAY)}d`
  return date.getFullYear() === now.getFullYear() ? dayMonth.format(date) : `${dayMonth.format(date)} ${date.getFullYear()}`
}

/**
 * lifeFraction is how much of the retention period is left, 0 to 1, for the life bar along a card's
 * picture. null when there is nothing to draw: no expiry, or a retention whose length this dashboard
 * cannot read, since a bar needs both ends.
 */
export function lifeFraction(drop: { expiresAt: string | null; retention: string }, now: Date = new Date()): number | null {
  if (drop.expiresAt === null || drop.retention === 'forever') return null
  const period = periodDays(drop.retention) * DAY
  if (!Number.isFinite(period) || period <= 0) return null
  const left = new Date(drop.expiresAt).getTime() - now.getTime()
  return Math.max(0, Math.min(1, left / period))
}

/**
 * timeBadge is the card's time badge and life bar: only when the drop is at warning or danger under
 * the rule above, never on a drop that is not published (its badge says so instead) or kept forever.
 */
export function timeBadge(drop: { expiresAt: string | null; retention: string; currentDeploy: unknown | null }, now: Date = new Date()): { text: string; short: string; tone: 'warning' | 'danger'; fraction: number } | null {
  if (drop.currentDeploy === null) return null
  const level = expiryOf(drop, now).level
  if (level !== 'warning' && level !== 'danger' && level !== 'expired') return null
  const text = timeLeft(drop, now)
  if (text === null) return null
  return { text, short: shortLeft(drop, now) ?? text, tone: level === 'warning' ? 'warning' : 'danger', fraction: lifeFraction(drop, now) ?? 0 }
}

/**
 * shortLeft is the badge's few characters beside the hourglass, with timeLeft's words as its name:
 * "5d" from a day up, "10h" under it, "<1h" in the last hour, and "Expired". The badge shows from a
 * week left (past half the period), so days and hours are all it needs.
 */
export function shortLeft(drop: { expiresAt: string | null; retention: string }, now: Date = new Date()): string | null {
  if (drop.expiresAt === null || drop.retention === 'forever') return null
  const left = new Date(drop.expiresAt).getTime() - now.getTime()
  if (left <= 0) return 'Expired'
  if (left >= DAY) return `${Math.floor(left / DAY)}d`
  if (left >= HOUR) return `${Math.floor(left / HOUR)}h`
  return '<1h'
}

/** isExpiring is the Expiring soon page's test and its count: at warning or danger, or past due and not yet reaped. */
export function isExpiring(drop: { expiresAt: string | null; retention: string }, now: Date = new Date()): boolean {
  const level = expiryOf(drop, now).level
  return level === 'warning' || level === 'danger' || level === 'expired'
}
