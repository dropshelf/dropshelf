import type { Drop } from '../api/types'

/** hostOf is the address without its scheme, which is what a card, a row and the viewer call a drop. */
export function hostOf(drop: Drop): string {
  return drop.url.replace(/^https?:\/\//, '')
}
