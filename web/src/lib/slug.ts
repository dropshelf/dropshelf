/**
 * SLUG_PATTERN is internal/slug/slug.go's own regexp, character for character (spec 9.5): 1 to 53
 * lowercase letters, digits and hyphens, with no hyphen at either end. 53 rather than a DNS label's
 * 63 because a preview address is v<n>--<slug> in one label and eight characters are reserved for
 * the version.
 */
export const SLUG_PATTERN = /^[a-z0-9]([a-z0-9-]{0,51}[a-z0-9])?$/

/**
 * DOUBLE_HYPHEN is the rest of the server's rule. slug.Validate rejects -- as well as the pattern,
 * because xn-- is the punycode prefix and a name that looks like an encoded label is a phishing
 * surface, so a shape check that stopped at the pattern would call lunch--votes valid and then be
 * contradicted by the availability endpoint answering "invalid".
 */
const DOUBLE_HYPHEN = '--'

/**
 * slugShape is the client-side echo of the server's rule. empty is its own answer rather than an
 * error: an empty field means the server generates a name (spec 9.5), which is a supported deploy.
 */
export function slugShape(s: string): 'empty' | 'invalid' | 'ok' {
  if (s === '') return 'empty'
  return SLUG_PATTERN.test(s) && !s.includes(DOUBLE_HYPHEN) ? 'ok' : 'invalid'
}

/** SLUG_RULE is the one sentence that states the rule above, for a field that has just broken it. */
export const SLUG_RULE = 'Use 1 to 53 lowercase letters, digits and hyphens, with no hyphen at either end and no double hyphen.'
