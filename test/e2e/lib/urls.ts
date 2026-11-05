/**
 * Where the stack is, read once.
 *
 * The Compose stack's host port is overridable, because 8080 is taken on some machines, and
 * DROPSHELF_HOST_PORT is also the port in server.publicBaseURL, so the drop hosts move with it. So
 * nothing else in this suite spells a port: make e2e passes the same variable through E2E_BASE_URL,
 * and the default here is the spec 13.3 value the stack itself defaults to.
 *
 * Dex's own 5556 is the exception and is spelled where it is used: the issuer has to be one string
 * for the browser and for the app container, so it cannot be moved on one side only.
 */
export const baseURL = (process.env.E2E_BASE_URL ?? 'http://drop.localhost:8080').replace(/\/+$/, '')

/** control is baseURL parsed, so the scheme and the host with its port are written once. */
export const control = new URL(baseURL)

/**
 * dropURL is the address a drop with this slug serves at. It is built the way the server builds it
 * in config.ServerConfig.DropURL, an origin with no trailing slash, so a link's href can be
 * compared against it exactly.
 */
export function dropURL(slug: string): string {
  return `${control.protocol}//${slug}.${control.host}`
}

/**
 * onControl is a waitForURL predicate for a path on the control plane. A predicate rather than a
 * regular expression because the host carries a port that would have to be escaped into one.
 */
export function onControl(pathname: string): (url: URL) => boolean {
  return (url) => url.host === control.host && url.pathname === pathname
}
