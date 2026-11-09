import { cn } from './cn'

/**
 * pinShape is the comment pin exactly as the page draws it (internal/serve/pins_assets/pins.js): a
 * 26px teardrop, rounded on three corners with its point top left, teal-800 with a 2px white edge and
 * a small shadow, its number in mono. The comment card, a folded resolved row and the comment box's
 * Pin to page all use it, so a comment and its spot on the page match by eye. The colours are the
 * page's own and do not follow the theme, since the page's pins do not either. A resolved pin is
 * slate-400 with a check; the active one (shown on the page) gets the teal-300 ring.
 */
const pinShape =
  'inline-grid shrink-0 place-items-center rounded-[3px_13px_13px_13px] border-2 border-white font-mono font-semibold text-white shadow-[0_2px_6px_rgba(15,23,42,.35)] select-none'

const sizes = { md: 'size-[26px] text-xs', sm: 'size-[22px] text-[11px]' }

export type PinSize = keyof typeof sizes

export type PinState = 'open' | 'resolved' | 'active'

/** pinClass is the shape in a state and size, for a span or a button. */
export function pinClass({ state = 'open', size = 'md' }: { state?: PinState; size?: keyof typeof sizes } = {}) {
  return cn(pinShape, sizes[size], state === 'resolved' ? 'bg-[#94A3B8]' : 'bg-[#115E59]', state === 'active' && 'shadow-[0_0_0_3px_#5EEAD4,0_2px_6px_rgba(15,23,42,.35)]')
}
