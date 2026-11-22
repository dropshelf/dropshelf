import type { Expiry, ExpiryLevel } from '../lib/expiry'
import { cn } from './ui/cn'

// One colour per level, and the sentence beside the dot always says how long is left, so colour is
// never the only signal. No expiry is the hollow dot, grey. Typed by level rather than by string,
// which makes the lookup below total.
const tones: Record<ExpiryLevel, string> = {
  forever: "text-text-muted before:shadow-[inset_0_0_0_1.5px_currentColor]",
  ok: 'text-success before:bg-current',
  warning: 'text-warning before:bg-current',
  danger: 'text-danger before:bg-current',
  expired: 'text-danger before:bg-current',
}

/**
 * ExpiryMark draws one expiry state as v2's dot and word (design-system.html, Status: .dotword): the
 * colour and the sentence that says how long is left. It is a component of its own rather than a
 * table inside the drops row, because the tokens page says the same thing about a credential, and two
 * tables of five levels are how the two screens come to disagree about what amber means.
 */
export default function ExpiryMark({ expiry }: { expiry: Expiry }) {
  return (
    <span data-level={expiry.level} className={cn("inline-flex items-center gap-[7px] whitespace-nowrap before:size-[7px] before:shrink-0 before:rounded-full before:content-['']", tones[expiry.level])}>
      <span>{expiry.text}</span>
    </span>
  )
}
