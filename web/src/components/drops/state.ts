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
export type OpenWhere = 'overview' | 'comments' | 'settings' | 'versions' | 'keep' | 'access' | 'name' | 'data'

/**
 * stateWords is the badge for a drop's state, in the design's words: "Draft v5", "Not published",
 * "Uploading 40%", "Upload failed", "Still publishing", "Not confirmed". null is a healthy drop,
 * which wears no badge: quiet means fine. The "dropped" state is the ring, not a badge.
 */
export function stateWords(drop: Drop, state?: CardState): { text: string; tone: 'neutral' | 'warning' | 'danger'; icon: 'pen' | 'upload' | 'alert' | 'dashed' } | null {
  if (state?.kind === 'uploading') return { text: state.percent === null ? 'Publishing' : `Uploading ${state.percent}%`, tone: 'neutral', icon: 'upload' }
  if (state?.kind === 'failed') return { text: 'Upload failed', tone: 'danger', icon: 'alert' }
  if (state?.kind === 'unwatched') return { text: 'Still publishing', tone: 'neutral', icon: 'dashed' }
  if (state?.kind === 'unconfirmed') return { text: 'Not confirmed', tone: 'warning', icon: 'alert' }
  if (state?.kind === 'waiting') return { text: `Draft v${state.version}`, tone: 'neutral', icon: 'pen' }
  if (drop.currentDeploy === null) return { text: 'Not published', tone: 'warning', icon: 'pen' }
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
