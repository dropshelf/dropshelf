// Retention is the wire vocabulary of spec 9.4: "Nd" for a number of whole days, "pinned" for a site
// that never expires. The server validates every retention it is given against the instance rules, so
// nothing here is a rule: this is the parsing and the arithmetic a form needs to show what it means.

export type Retention = { kind: 'days'; days: number } | { kind: 'pinned' }

/** daysOf reads the number out of "30d". It is NaN for anything that does not start with digits. */
export function daysOf(s: string): number {
  return Number.parseInt(s.replace(/d$/, ''), 10)
}

export function parseRetention(s: string): Retention {
  return s === 'pinned' ? { kind: 'pinned' } : { kind: 'days', days: daysOf(s) }
}

export function formatRetention(r: Retention): string {
  return r.kind === 'pinned' ? 'pinned' : `${r.days}d`
}

/**
 * expiryFrom is when a site deployed at from would expire, or null when there is no date to show:
 * a pinned site has none, and neither has a half-typed custom field, whose days are NaN and would
 * otherwise reach the reader as "Invalid Date".
 */
export function expiryFrom(r: Retention, from: Date): Date | null {
  if (r.kind === 'pinned' || !Number.isFinite(r.days)) return null
  return new Date(from.getTime() + r.days * 24 * 60 * 60 * 1000)
}

// One formatter for every expiry date the dashboard prints. It has no timeZone of its own, so it
// renders the reader's, which is the only one they can check a deadline against.
export const dateFormat = new Intl.DateTimeFormat('en-GB', { day: 'numeric', month: 'short', year: 'numeric', hour: '2-digit', minute: '2-digit' })
