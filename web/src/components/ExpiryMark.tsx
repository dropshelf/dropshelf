import type { Expiry, ExpiryLevel } from '../lib/expiry'

// One mark per level, so colour is never the only signal: the icon differs, and so does the sentence
// beside it. Typed by level rather than by string, which makes the lookup below total.
const marks: Record<ExpiryLevel, { icon: string; cls: string }> = {
  forever: { icon: '○', cls: 'text-muted-foreground' },
  ok: { icon: '●', cls: 'text-success' },
  warning: { icon: '▲', cls: 'text-warning' },
  danger: { icon: '■', cls: 'text-danger' },
  expired: { icon: '✕', cls: 'text-danger' },
}

/**
 * ExpiryMark draws one expiry state: the icon, the colour and the sentence that says how long is
 * left. It is a component of its own rather than a table of icons inside the drops row, because the
 * tokens page says the same thing about a credential, and two tables of five levels are how the two
 * screens come to disagree about what amber means.
 */
export default function ExpiryMark({ expiry }: { expiry: Expiry }) {
  const mark = marks[expiry.level]
  return (
    <span className={mark.cls}>
      <span aria-hidden="true" className="mr-1">{mark.icon}</span>
      <span>{expiry.text}</span>
    </span>
  )
}
