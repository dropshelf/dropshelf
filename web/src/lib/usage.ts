import type { Drop, Instance, Me } from '../api/types'
import { formatBinary, formatBytes, formatCount, formatLimit } from './format'

/**
 * Meter is one of a person's two budgets as the sidebar's rings show it. level follows the design
 * system's "Limits and usage" thresholds, the same everywhere a budget is shown: neutral under 80%,
 * warning from 80%, danger when full, and none when there is no limit (null, or the configuration's
 * 0, which means no limit).
 */
export type Meter = { used: number; limit: number | null; level: 'ok' | 'warning' | 'danger' | 'none' }

export function meterOf(used: number, limit: number | null): Meter {
  if (limit === null || limit === 0) return { used, limit: null, level: 'none' }
  // v2: a ring turns amber at 80% and red at 95% (design-system.html, Sidebar and usage).
  const level = used / limit >= 0.95 ? 'danger' : used / limit >= 0.8 ? 'warning' : 'ok'
  return { used, limit, level }
}

/**
 * usageOf reads both budgets off the reader's own listing: every drop they own counts toward Drops,
 * and the unpacked size of each drop's live version toward Storage, which is what the server counts
 * (waiting and older versions do not). The limits are the ones on their me answer (design 2026-10-18
 * section 5): the number that applies to them, null for no limit; admins are exempt from both.
 */
export function usageOf(drops: Drop[], me: Me): { drops: Meter; storage: Meter } {
  const bytes = drops.reduce((n, d) => n + (d.currentDeploy?.totalBytes ?? 0), 0)
  return {
    drops: meterOf(drops.length, me.admin ? null : me.limits.maxDrops),
    storage: meterOf(bytes, me.admin ? null : me.limits.maxLiveBytes),
  }
}

/** dropsWords is the Drops budget as a sentence fragment: "11 of 100 drops", or "11 drops · no limit". */
export function dropsWords(m: Meter): string {
  const n = formatCount(m.used, 'drop')
  return m.limit === null ? `${n} · no limit` : `${m.used} of ${m.limit} drops`
}

/**
 * storageWords is the Storage budget as a sentence fragment: "94.4 MB of 1 GB storage", or "99 MB
 * storage · no limit". Beside a limit the size is written in the limit's own base, so a full budget
 * reads as full and never as "1.1 GB of 1 GB".
 */
export function storageWords(m: Meter): string {
  return m.limit === null ? `${formatBytes(m.used)} storage · no limit` : `${formatBinary(m.used)} of ${formatLimit(m.limit)} storage`
}

/** usageWords is both budgets in one line, the usage tooltip and the collapsed sidebar's. */
export function usageWords(u: { drops: Meter; storage: Meter }): string {
  return `${dropsWords(u.drops)} · ${storageWords(u.storage)}`
}

/** dropsShort is the number under the Drops ring: "11 of 100", or "11 · no limit". */
export function dropsShort(m: Meter): string {
  return m.limit === null ? `${m.used} · no limit` : `${m.used} of ${m.limit}`
}

/** storageShort is the number under the Storage ring: "99 MB of 1 GB", or "99 MB · no limit". */
export function storageShort(m: Meter): string {
  return m.limit === null ? `${formatBytes(m.used)} · no limit` : `${formatBinary(m.used)} of ${formatLimit(m.limit)}`
}

/** limitLines is the Limits block of the usage card: the rules for every drop, from the instance. */
export function limitLines(instance: Instance): string[] {
  const { limits, deploy } = instance
  const { keepHistory: h, keepDrafts: d } = deploy
  const drafts = formatCount(d, 'draft')
  const published = `Last ${formatCount(h, 'published version')}`
  const kept =
    h === 0 && d === 0
      ? 'Only the published version is kept · it is what counts toward storage'
      : `${h === 0 ? `The published version and ${drafts}` : d === 0 ? published : `${published} and ${drafts}`} kept · only the published one counts toward storage`
  return [`${formatLimit(limits.maxZipBytes)} zipped · ${formatLimit(limits.maxTotalBytes)} unpacked`, `${formatCount(limits.maxFiles, 'file')} · ${formatLimit(limits.maxFileBytes)} per file`, kept]
}
