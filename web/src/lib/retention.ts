// Retention is the wire vocabulary of spec 9.4: "Nd" for a number of whole days, "forever" for a drop
// that never expires. The server validates every retention it is given against the instance rules, so
// nothing here is a rule: this is the parsing and the arithmetic a form needs to show what it means.
//
// A token's lifetime is written in the same vocabulary and is not held to the whole days retention
// is, so the general reading of a lifetime lives here too, beside the narrow one: msOf and
// lifetimeLabel below.

export type Retention = { kind: 'days'; days: number } | { kind: 'forever' }

/** daysOf reads the number out of "30d". It is NaN for anything that does not start with digits. */
export function daysOf(s: string): number {
  return Number.parseInt(s.replace(/d$/, ''), 10)
}

export function parseRetention(s: string): Retention {
  return s === 'forever' ? { kind: 'forever' } : { kind: 'days', days: daysOf(s) }
}

export function formatRetention(r: Retention): string {
  return r.kind === 'forever' ? 'forever' : `${r.days}d`
}

/**
 * expiryFrom is when a drop deployed at from would expire, or null when there is no date to show:
 * a drop kept forever has none, and neither has a half-typed custom field, whose days are NaN and would
 * otherwise reach the reader as "Invalid Date".
 */
export function expiryFrom(r: Retention, from: Date): Date | null {
  if (r.kind === 'forever' || !Number.isFinite(r.days)) return null
  return new Date(from.getTime() + r.days * 24 * 60 * 60 * 1000)
}

// The units the server can put on the wire, in milliseconds. config.Duration accepts a Go duration
// plus a "d" suffix meaning 24 hours, and renders a whole number of days as "Nd" and everything else
// with Go's own format, so "7d" and "12h0m0s" are two spellings of the same vocabulary. The
// alternation below tries the two-letter units first, or "500ms" would read as 500 minutes.
const unitMs: Record<string, number> = { ns: 1e-6, us: 1e-3, 'µs': 1e-3, 'μs': 1e-3, ms: 1, s: 1_000, m: 60_000, h: 3_600_000, d: 86_400_000 }
const term = /^(\d+(?:\.\d+)?)(ns|us|µs|μs|ms|s|m|h|d)/

/**
 * msOf reads a lifetime the server rendered into milliseconds, whichever of the two spellings it
 * arrived in, and is NaN for a string that is not one of them. It is what makes two lifetimes
 * comparable: daysOf answers the narrower question of how many whole days "30d" is, and reads
 * "12h0m0s" as twelve of them, so it cannot be the one that compares.
 *
 * A token TTL is the reason this is needed. internal/config forces retention to a whole number of
 * days and puts no such rule on tokens.defaultTTL or tokens.maxTTL, so a lifetime of half a day is
 * a configuration an operator can set and the server will serve.
 */
export function msOf(ttl: string): number {
  // No terms at all is no lifetime, so it is NaN rather than nothing at all.
  if (ttl === '') return NaN
  let rest = ttl
  let ms = 0
  while (rest !== '') {
    const m = term.exec(rest)
    if (m === null) return NaN
    ms += Number(m[1]) * unitMs[m[2]]
    rest = rest.slice(m[0].length)
  }
  return ms
}

// Largest first, so a lifetime is named in the biggest unit it fills whole: 24 hours is a day and
// 732 hours is not 30.5 of them.
const words: { unit: string; ms: number }[] = [
  { unit: 'day', ms: 86_400_000 },
  { unit: 'hour', ms: 3_600_000 },
  { unit: 'minute', ms: 60_000 },
  { unit: 'second', ms: 1_000 },
]

/**
 * lifetimeLabel names a lifetime in words, so every choice on a form reads the same way whichever
 * spelling it arrived in: "30 days", "12 hours".
 *
 * Two lifetimes have no words here and are said verbatim instead. One is finer than a second, which
 * is not a credential lifetime any operator sets and would need a unit no reader thinks in; the
 * other is a string this dashboard cannot read at all, which is better shown as the server said it
 * than guessed at. Neither is a comparison: msOf still sorts the first of them correctly.
 */
export function lifetimeLabel(ttl: string): string {
  const ms = msOf(ttl)
  if (!Number.isFinite(ms)) return ttl
  const w = words.find((u) => ms % u.ms === 0 && ms >= u.ms)
  if (w === undefined) return ttl
  const n = ms / w.ms
  return `${n} ${w.unit}${n === 1 ? '' : 's'}`
}

// One formatter for every expiry date the dashboard prints. It has no timeZone of its own, so it
// renders the reader's, which is the only one they can check a deadline against.
export const dateFormat = new Intl.DateTimeFormat('en-GB', { day: 'numeric', month: 'short', year: 'numeric', hour: '2-digit', minute: '2-digit' })

const offlineDay = new Intl.DateTimeFormat('en-GB', { weekday: 'short', day: 'numeric', month: 'short', year: 'numeric' })
const offlineTime = new Intl.DateTimeFormat('en-GB', { hour: '2-digit', minute: '2-digit', timeZoneName: 'short' })

/**
 * offlineAt is when a drop goes offline in the viewer's Online availability: "Wed 28 Oct 2026 at
 * 08:00 CET", in the reader's own time zone, named, so the time is never ambiguous.
 */
export function offlineAt(d: Date): string {
  const parts = offlineTime.formatToParts(d)
  const get = (t: Intl.DateTimeFormatPartTypes) => parts.find((p) => p.type === t)?.value ?? ''
  return `${offlineDay.format(d).replace(/,/g, '')} at ${get('hour')}:${get('minute')} ${get('timeZoneName')}`.trim()
}

// The design's words for the retention choices: a week, a month, a quarter, a year.
const keepWords: Record<string, string> = { '1d': '1 day', '7d': '1 week', '30d': '1 month', '90d': '3 months', '365d': '1 year', forever: 'Forever' }

/**
 * keepLabel names a retention the way the drop zone's dialog and the viewer's Keep online do:
 * "Keep for 1 week", "Forever". A whole number of days with no word of its own is "N days", and a
 * value this dashboard cannot read is said as it came.
 */
export function keepLabel(v: string): string {
  const word = keepWords[v]
  if (word) return word
  const d = daysOf(v)
  return /^\d+d$/.test(v) && Number.isFinite(d) ? `${d} days` : v
}
