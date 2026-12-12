import { cn } from './cn'

/**
 * pinShape is the comment pin exactly as the page draws it (internal/serve/pins_assets/pins.js and
 * design-system.html, Pins on the page): a 26px teardrop, rounded on three corners with its point top
 * left, with a thin white edge drawn inside it and a soft shadow, its number in mono. The colours are the page's own
 * and do not follow the theme, since the page's pins do not either. Posted is #115E59; the active one
 * (shown on the page) adds the light teal ring; resolved is grey and keeps its number; a spot picked
 * but not posted yet is the lighter teal #2DD4BF with no number. Never green: green means done.
 */
const pinShape =
  'inline-grid shrink-0 place-items-center rounded-[4px_13px_13px_13px] font-mono font-semibold text-white shadow-[inset_0_0_0_1.5px_#fff,0_1px_2px_rgba(15,23,42,.25),0_4px_10px_rgba(15,23,42,.18)] select-none'

const sizes = { md: 'size-[26px] text-xs', sm: 'size-[22px] text-[11px]' }

export type PinSize = keyof typeof sizes

export type PinState = 'open' | 'resolved' | 'active' | 'draft'

/** pinClass is the shape in a state and size, for a span or a button. */
export function pinClass({ state = 'open', size = 'md' }: { state?: PinState; size?: keyof typeof sizes } = {}) {
  return cn(pinShape, sizes[size], state === 'resolved' ? 'bg-[#94A3B8]' : state === 'draft' ? 'bg-[#2DD4BF]' : 'bg-[#115E59]', state === 'active' && 'shadow-[inset_0_0_0_1.5px_#fff,0_0_0_3px_#5EEAD4,0_4px_10px_rgba(15,23,42,.18)]')
}
