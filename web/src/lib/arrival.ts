import { slugShape } from './slug'

/**
 * What the sign-in screen can know about how the reader got there (design/components/sign-in.md,
 * States). Every 401 reads the same, so the browser keeps two small flags of its own:
 *
 * - SESSION_KEY in localStorage, written once /api/me has answered, says this browser had a session.
 *   A 401 after that is a session that ended rather than a first visit.
 * - SIGNED_OUT_KEY in sessionStorage, written just before the sign-out form posts, says this tab
 *   signed out on purpose. It is read once and then dropped, so a later visit says nothing about it.
 *
 * Storage can be missing or refuse in a private window or with site data blocked. Every access is
 * guarded, and without storage the screen is the first visit, which is never wrong, only less specific.
 */
export const SESSION_KEY = 'od.session'
export const SIGNED_OUT_KEY = 'od.signedOut'

export type Arrival = 'first' | 'ended' | 'signedOut'

function get(store: () => Storage, key: string): string | null {
  try {
    return store().getItem(key)
  } catch {
    return null
  }
}

function set(store: () => Storage, key: string, value: string | null) {
  try {
    if (value === null) store().removeItem(key)
    else store().setItem(key, value)
  } catch {
    // A flag that cannot be kept only makes the sign-in screen less specific.
  }
}

const local = () => window.localStorage
const session = () => window.sessionStorage

/** rememberSession records that /api/me answered, and forgets an older sign-out this tab never showed. */
export function rememberSession() {
  set(local, SESSION_KEY, 'true')
  set(session, SIGNED_OUT_KEY, null)
}

/**
 * noteSignOut runs just before the sign-out request. Signing out ends every session of the account,
 * so the next screen says that, and not that a session ended by itself.
 */
export function noteSignOut() {
  set(session, SIGNED_OUT_KEY, 'true')
  set(local, SESSION_KEY, null)
}

/** readArrival says which of the three the sign-in screen is meeting. It changes nothing. */
export function readArrival(): Arrival {
  if (get(session, SIGNED_OUT_KEY) === 'true') return 'signedOut'
  if (get(local, SESSION_KEY) === 'true') return 'ended'
  return 'first'
}

/** forgetSignOut drops the sign-out flag once the screen has shown it. */
export function forgetSignOut() {
  set(session, SIGNED_OUT_KEY, null)
}

/**
 * dropSlugOf reads the drop a dashboard address points at: /drops/<slug>, and the addresses under
 * it (/drops/<slug>/update). The slug must have the server's shape (slugShape), so an address that could never
 * be a drop gets the plain screen rather than a picture of nothing.
 */
export function dropSlugOf(pathname: string): string | null {
  const m = /^\/drops\/([^/]+)(?:\/.*)?$/.exec(pathname)
  if (!m) return null
  let slug: string
  try {
    slug = decodeURIComponent(m[1])
  } catch {
    return null
  }
  return slugShape(slug) === 'ok' ? slug : null
}
