import { createContext } from 'react'

/**
 * NotFoundShown is how a page that turns out to have nothing behind it tells the shell, so the
 * breadcrumb says "Not found" rather than the name of a page that is not there. A route the router
 * does not know, and an admin address for a member, are decided from the address alone; a profile
 * only knows after the server has answered. The default does nothing, for a page rendered outside
 * the shell.
 */
export const NotFoundShown = createContext<(shown: boolean) => void>(() => {})
