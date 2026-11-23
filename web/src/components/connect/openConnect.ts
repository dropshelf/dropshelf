import { createContext, useContext } from 'react'

/**
 * OpenConnect opens the header's Connect your agent dialog over whatever page is on screen. The app
 * shell provides it; outside the shell (a component rendered on its own) there is none, and a caller
 * falls back to the /connect address, which opens the same dialog over Home.
 */
export const OpenConnect = createContext<(() => void) | null>(null)

/** useOpenConnect is the shell's opener, or null outside it. */
export const useOpenConnect = () => useContext(OpenConnect)
