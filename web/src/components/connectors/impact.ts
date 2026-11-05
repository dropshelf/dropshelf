import type { Impact } from '../../api/types'
import { relative } from '../../lib/expiry'
import { plural } from '../../lib/connectors'

const q = (n: number) => plural(n, 'query', 'queries')

/** staleWords says which old catalog a re-check used, as a sentence to add. */
export function staleWords(i: Impact, source: string, now = new Date()): string {
  if (!i.stale) return ''
  const at = new Date(i.stale)
  const hm = at.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })
  return ` Worked out from the catalog read at ${hm}, ${relative(now, at)}, since ${source} can't be read now.`
}

/**
 * dryRunLine is what saving grants would do, as the line above the overlay's buttons says it, and
 * whether it is a warning (it blocks something) or a muted line.
 */
export function dryRunLine(i: Impact, source: string, verb = 'Saving'): { warning: boolean; text: string } {
  const stale = staleWords(i, source)
  if (i.unchecked > 0) {
    const lead = i.blocked > 0 ? `${verb} blocks ${q(i.blocked)} in ${plural(i.drops, 'drop')}. ${i.unchecked} more can't be checked now, since ${source} did not list its tables: saving blocks them, and they are checked again in the background.` : `${verb} blocks ${q(i.unchecked)} that can't be checked now: ${source} did not list its tables. They are checked again in the background after saving.`
    return { warning: true, text: lead }
  }
  if (i.blocked > 0 && i.restored > 0) return { warning: true, text: `${verb} blocks ${q(i.blocked)} and lets ${i.restored} run again, in ${plural(i.drops, 'drop')}.${stale}` }
  if (i.blocked > 0) return { warning: true, text: `${verb} blocks ${q(i.blocked)} in ${plural(i.drops, 'drop')}.${stale}` }
  if (i.restored > 0) return { warning: false, text: `${verb} lets ${plural(i.restored, 'blocked query', 'blocked queries')} run again.${stale}` }
  return { warning: false, text: `${verb} blocks no queries.${stale}` }
}

/** impactSentence is what a save or Check again did, after its lead ("Saved the grant of …", "Checked again."). */
export function impactSentence(i: Impact, _kind: 'saved' | 'checked' = 'saved'): string {
  const parts: string[] = []
  if (i.blocked > 0 && i.restored > 0) parts.push(`${q(i.blocked)} ${i.blocked === 1 ? 'was' : 'were'} blocked and ${i.restored} ${i.restored === 1 ? 'runs' : 'run'} again.`)
  else if (i.blocked > 0) parts.push(`${q(i.blocked)} ${i.blocked === 1 ? 'was' : 'were'} blocked.`)
  else if (i.restored > 0) parts.push(`${plural(i.restored, 'blocked query', 'blocked queries')} ${i.restored === 1 ? 'runs' : 'run'} again.`)
  else parts.push('No queries were blocked.')
  if (i.unchecked > 0) parts.push(`${q(i.unchecked)} could not be checked and ${i.unchecked === 1 ? 'is' : 'are'} blocked until a check succeeds; they are checked again in the background.`)
  return parts.join(' ')
}
