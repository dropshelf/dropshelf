import { useSlugAvailability } from '../api/queries'
import { SLUG_RULE, slugShape } from '../lib/slug'
import { useDebounced } from './useDebounced'

export type SlugNote = { text: string; tone: 'ok' | 'bad' | 'muted' }

/** slugTones are the text colours of a note's three tones. */
export const slugTones: Record<SlugNote['tone'], string> = { ok: 'text-success', bad: 'text-danger', muted: 'text-muted-foreground' }

/**
 * useSlugCheck is the address field's live check, shared by the deploy dialog and the drop's Details
 * form so both say the same thing in the same words: the shape first, then the server's answer once
 * the typing has rested for 300ms. With active false (an address left as it is) it checks nothing and
 * says nothing.
 *
 * ok is true for an address that may be sent: one that is available, or one that could not be
 * checked, since a failed check is "not known" rather than a refusal and the server has the last word.
 * An empty field is the caller's to judge: the deploy dialog takes it as "make one up".
 */
export function useSlugCheck(slug: string, active = true) {
  const shape = slugShape(slug)
  const debounced = useDebounced(slug, 300)
  const settled = debounced === slug
  const check = useSlugAvailability(debounced, active && settled && slugShape(debounced) === 'ok')

  let note: SlugNote | null = null
  if (!active || shape === 'empty') note = null
  else if (shape === 'invalid') note = { text: SLUG_RULE, tone: 'bad' }
  else if (!settled || check.isPending) note = { text: 'Checking that name', tone: 'muted' }
  else if (check.isError) note = { text: 'That name could not be checked, so the server may still refuse it.', tone: 'muted' }
  else if (check.data?.available) note = { text: 'Available', tone: 'ok' }
  else if (check.data?.reason === 'taken') note = { text: 'Already in use by another drop.', tone: 'bad' }
  else if (check.data?.reason === 'reserved') note = { text: 'This name is reserved on this instance.', tone: 'bad' }
  else note = { text: 'This name is not valid.', tone: 'bad' }

  const ok = shape === 'ok' && settled && (check.isError || (check.data?.available ?? false))
  // Other names to offer under a taken one.
  const suggestions = active && settled && check.data?.reason === 'taken' ? (check.data.suggestions ?? []) : null
  return { shape, note, ok, suggestions }
}
