import { Check, Copy, X } from 'lucide-react'
import { useEffect, useState, type Ref } from 'react'
import Button from './Button'
import type { ButtonVariant } from './buttonClass'
import Tooltip from './Tooltip'

type Copied = 'no' | 'yes' | 'failed'

/**
 * Feedback is one copy's answer, numbered, and it says which value it is the answer about.
 *
 * The number is what makes a second copy a new piece of state rather than the same one written
 * again: without it, setting 'yes' over 'yes' changes nothing, React does not re-render, and the
 * timer below goes on counting down from the first click.
 *
 * The value is what stops an answer being read as an answer about something else. Creating a second
 * token while the first copy's two seconds are still running puts a new plaintext under this button,
 * and a "Copied" carried over to it tells the reader they have a token on their clipboard which they
 * have not copied.
 */
type Feedback = { state: Copied; nth: number; text: string }

/**
 * CopyButton is the dashboard's one copy control: the result card copies a drop's address with it and
 * the tokens page copies a plaintext that is shown once. Both need the same three answers, and a
 * clipboard that refuses is the reason it is one component rather than two handlers.
 *
 * The idle label is the caller's, because only the caller knows what is being copied and that is
 * what a screen reader announces: "Copy URL" and "Copy token" name their object. The other two are
 * not the caller's. They are about the copy rather than about the thing copied, and they read the
 * same wherever it happens.
 *
 * variant is the button's weight, outline unless the copy is the one thing the reader must do, as
 * with a token shown once, where it is the primary button. onCopied hears each copy's answer, so a
 * caller that has to know whether the value reached the clipboard (the tokens page asks once before
 * a token nobody copied is closed) does not need a second clipboard handler of its own.
 *
 * icon makes it a square button with a copy icon, for a line whose copy is self-evident beside it:
 * the same three labels become its accessible name and its tooltip, and the icon turns to a tick or a
 * cross for the answer. short is a small button that says Copy, Copied or Not copied beside the same
 * icons, for a box it sits inside, with the three labels as its accessible name.
 */
export default function CopyButton({
  text,
  label,
  variant = 'outline',
  icon = false,
  short = false,
  onCopied,
  ref,
}: {
  text: string
  label: string
  variant?: ButtonVariant
  icon?: boolean
  short?: boolean
  onCopied?: (ok: boolean) => void
  ref?: Ref<HTMLButtonElement>
}) {
  const [copied, setCopied] = useState<Feedback>({ state: 'no', nth: 0, text })
  const labels: Record<Copied, string> = { no: label, yes: 'Copied', failed: 'Copy did not work' }
  // Only an answer about the text now on screen is the reader's answer. A change of text is a
  // different thing to copy, so the button asks to copy it rather than claiming it is already done.
  const shown = copied.text === text ? copied.state : 'no'

  // The label goes back on its own. The timer is cleared when the button goes away, so a result the
  // reader has already moved on from cannot set state, and each copy gets its own two seconds
  // because the effect runs again for every numbered answer.
  useEffect(() => {
    if (copied.state === 'no') return
    const timer = setTimeout(() => setCopied((c) => ({ ...c, state: 'no' })), 2000)
    return () => clearTimeout(timer)
  }, [copied])

  async function copy() {
    let state: Copied = 'yes'
    try {
      await navigator.clipboard.writeText(text)
    } catch {
      // The Clipboard API is missing outside a secure context and a browser may refuse the write, so
      // the button says so instead of leaving a click that did nothing.
      state = 'failed'
    }
    setCopied((c) => ({ state, nth: c.nth + 1, text }))
    onCopied?.(state === 'yes')
  }

  if (icon) {
    const Glyph = shown === 'yes' ? Check : shown === 'failed' ? X : Copy
    return (
      <Tooltip label={labels[shown]}>
        <Button ref={ref} variant={variant} size="icon" aria-label={labels[shown]} onClick={() => void copy()}>
          <Glyph aria-hidden="true" />
        </Button>
      </Tooltip>
    )
  }
  if (short) {
    const Glyph = shown === 'yes' ? Check : shown === 'failed' ? X : Copy
    return (
      <Button ref={ref} variant={variant} size="sm" aria-label={labels[shown]} onClick={() => void copy()} className="shrink-0">
        <Glyph aria-hidden="true" />
        {shown === 'yes' ? 'Copied' : shown === 'failed' ? 'Not copied' : 'Copy'}
      </Button>
    )
  }
  return (
    <Button ref={ref} variant={variant} onClick={() => void copy()}>
      {labels[shown]}
    </Button>
  )
}
