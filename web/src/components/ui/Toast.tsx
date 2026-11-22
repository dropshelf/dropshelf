import { X } from 'lucide-react'
import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { ToastContext, ToastEchoContext, type ToastAction, type ToastCurrent, type ToastOptions } from '../../hooks/useToast'

type Toast = { nth: number; message: string; actions: ToastAction[]; role: 'status' | 'alert' }

const LIFETIME = 6000

/**
 * ToastProvider renders the one toast the dashboard shows at a time, bottom center, on the inverse
 * surface: a named region whose toast is a status, so it is announced when it arrives, with up to
 * two actions and a dismiss, gone on its own after six seconds. A second message replaces the
 * first and restarts the clock; the nth counter is what makes the same message twice two toasts.
 */
export function ToastProvider({ children }: { children: ReactNode }) {
  const [toast, setToast] = useState<Toast | null>(null)
  const nth = useRef(0)
  // The open modals, in the order they opened; the last one echoes the toast (ToastEcho).
  const [modals, setModals] = useState<string[]>([])
  const register = useCallback((id: string) => {
    setModals((m) => [...m, id])
    return () => setModals((m) => m.filter((x) => x !== id))
  }, [])

  // A refusal is an alert, so it is announced at once; everything else is a status.
  const show = useCallback((message: string, actions: ToastAction[] = [], opts: ToastOptions = {}) => {
    nth.current += 1
    setToast({ nth: nth.current, message, actions: actions.slice(0, 2), role: opts.role ?? 'status' })
  }, [])

  useEffect(() => {
    if (!toast) return
    const timer = setTimeout(() => setToast((t) => (t?.nth === toast.nth ? null : t)), LIFETIME)
    return () => clearTimeout(timer)
  }, [toast])

  const current = useMemo<ToastCurrent | null>(() => (toast ? { nth: toast.nth, message: toast.message, role: toast.role } : null), [toast])
  const top = modals.length > 0 ? modals[modals.length - 1] : null
  const value = useMemo(() => ({ show }), [show])
  const echo = useMemo(() => ({ current, top, register }), [current, top, register])

  return (
    <ToastContext.Provider value={value}>
      <ToastEchoContext.Provider value={echo}>{children}</ToastEchoContext.Provider>
      <div role="region" aria-label="Notifications" data-toast-region className="pointer-events-none fixed inset-x-4 bottom-6 z-[120] flex justify-center">
        {/* The live region is always in the page, so the first message is announced too; a refusal
            is assertive. While a modal is open, Radix hides everything outside it from assistive
            technology, so the top modal's ToastEcho announces the toast instead. */}
        <div aria-live={toast?.role === 'alert' ? 'assertive' : 'polite'} aria-atomic="true" className="contents">
        {toast && (
          <div data-toast role={toast.role === 'alert' ? 'alert' : undefined} className="pointer-events-auto flex min-h-10 max-w-full items-center gap-3 rounded-card bg-inverse py-1.5 pr-1.5 pl-3.5 text-label font-medium text-inverse-text shadow-e3 motion-safe:animate-in motion-safe:fade-in motion-safe:slide-in-from-bottom-1">
            <span className="min-w-0">{toast.message}</span>
            {toast.actions.map((a) => (
              <button
                key={a.label}
                type="button"
                onClick={a.onClick}
                className="shrink-0 rounded-sm px-2 py-1.5 font-semibold text-inverse-text opacity-70 hover:opacity-100 focus-ring"
              >
                {a.label}
              </button>
            ))}
            <button type="button" aria-label="Dismiss" onClick={() => setToast(null)} className="grid size-7 shrink-0 place-items-center rounded-sm opacity-70 hover:bg-inverse-text/10 hover:opacity-100 focus-ring">
              <X className="size-4" aria-hidden="true" />
            </button>
          </div>
        )}
        </div>
      </div>
    </ToastContext.Provider>
  )
}
