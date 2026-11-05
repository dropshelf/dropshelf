import { createContext, useContext } from 'react'

export type ToastAction = { label: string; onClick: () => void }
export type ToastOptions = { role?: 'status' | 'alert' }
export type ToastApi = { show: (message: string, actions?: ToastAction[], opts?: ToastOptions) => void }

/** Current is the toast on screen, as the echo inside a modal mirrors it. */
export type ToastCurrent = { nth: number; message: string; role: 'status' | 'alert' }

/**
 * ToastEchoApi is what a modal's echo reads: the current toast, the id of the most recently opened
 * modal (the one that echoes), and register, which a modal calls on mount and whose answer it calls
 * on unmount.
 */
export type ToastEchoApi = { current: ToastCurrent | null; top: string | null; register: (id: string) => () => void }

/**
 * ToastContext holds show alone, and its value never changes, so a toast never re-renders the
 * components that can raise one and an effect that lists the toast as a dependency is not torn down
 * by its own toast. What changes with every toast and every modal lives in ToastEchoContext, which
 * only the echo reads.
 */
export const ToastContext = createContext<ToastApi | null>(null)
export const ToastEchoContext = createContext<ToastEchoApi | null>(null)

/** useToast is how anything shows a toast. Outside a provider (a unit test of a leaf) it is a no-op. */
export function useToast(): ToastApi {
  const ctx = useContext(ToastContext)
  return ctx ?? noop
}

const noop: ToastApi = { show: () => {} }

/** useToastEcho is what a modal's echo reads. Outside a provider nothing is echoed. */
export function useToastEcho(): ToastEchoApi {
  const ctx = useContext(ToastEchoContext)
  return ctx ?? noEcho
}

const noEcho: ToastEchoApi = { current: null, top: null, register: () => () => {} }
