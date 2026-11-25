import type { Drop } from '../../api/types'

/**
 * CardState is what the deploy provider says about one drop: an upload running to it, the outcome
 * of one, a draft version waiting to be published, or the just-dropped ring. The card and the list row
 * draw it as a badge; a drop with no state is healthy and wears none.
 */
export type CardState =
  | { kind: 'uploading'; percent: number | null }
  | { kind: 'failed' }
  | { kind: 'unconfirmed' }
  | { kind: 'unwatched' }
  | { kind: 'waiting'; version: number }
  | { kind: 'dropped' }

/** Where a click on a card lands in the viewer. */
export type OpenWhere = 'overview' | 'comments' | 'settings' | 'versions' | 'keep' | 'access' | 'name' | 'data' | 'delete'

/**
 * stateWords is the badge for a drop's state, in the design's words: "Draft v5", "Not published",
 * "Uploading 40%", "Upload failed", "Still publishing", "Not confirmed". null is a healthy drop,
 * which wears no badge: quiet means fine. The "dropped" state is the ring, not a badge. The tone
 * follows v2's status colours (design-system.html, Status and rule-status-colour): teal for an upload
 * in progress, like its bar; amber for what needs the owner soon; red for a failure; grey for the
 * rest. A draft and Not published are grey: work in progress the owner finishes when ready, not a
 * risk.
 */
export function stateWords(drop: Drop, state?: CardState): { text: string; tone: 'neutral' | 'accent' | 'warning' | 'danger' } | null {
  if (state?.kind === 'uploading') return { text: state.percent === null ? 'Publishing' : `Uploading ${state.percent}%`, tone: 'accent' }
  if (state?.kind === 'failed') return { text: 'Upload failed', tone: 'danger' }
  if (state?.kind === 'unwatched') return { text: 'Still publishing', tone: 'neutral' }
  if (state?.kind === 'unconfirmed') return { text: 'Not confirmed', tone: 'warning' }
  if (state?.kind === 'waiting') return { text: `Draft v${state.version}`, tone: 'neutral' }
  if (drop.currentDeploy === null) return { text: 'Not published', tone: 'neutral' }
  return null
}

/**
 * cardStateOf is the state a card or row draws: this session's upload while it has something to
 * say, otherwise the server's waiting version. This session's "waiting" stands only
 * while the drop's live version is older than it, which covers the moment before the listing is
 * refetched after an upload; once that version is live, the server's word is the one that counts.
 */
export function cardStateOf(drop: Drop, session: CardState | undefined): CardState | undefined {
  const server: CardState | undefined = drop.waitingVersion ? { kind: 'waiting', version: drop.waitingVersion.version } : undefined
  if (session?.kind !== 'waiting') return session ?? server
  const live = drop.currentDeploy?.version ?? 0
  return session.version > live ? session : server
}

/**
 * leftTone is the colour of days left (design-system.html, Status): amber under 7 days, red at 2
 * days or fewer, and red for hours, the last hour and Expired. timeBadge already shows only from
 * amber, so this only turns its last two days red.
 */
export function leftTone(t: { short: string; tone: 'warning' | 'danger' }): 'warning' | 'danger' {
  const days = /^(\d+)d$/.exec(t.short)
  return days && Number(days[1]) > 2 ? t.tone : 'danger'
}
