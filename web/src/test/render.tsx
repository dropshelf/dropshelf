import type { ReactNode } from 'react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render } from '@testing-library/react'
import { MemoryRouter } from 'react-router'
import { ToastProvider } from '../components/ui/Toast'
import { TooltipProvider } from '../components/ui/Tooltip'

/**
 * renderApp mounts ui with a fresh QueryClient (no retries, so failures surface at once), the tooltip
 * and toast providers the real app wraps everything in, and a memory router. The providers are passed as the wrapper rather than wrapped around ui, because
 * React Testing Library only reapplies the wrapper on rerender: wrapping ui directly would drop
 * both providers the moment a test rerenders with new props.
 *
 * gcTime is 0 by default, so an answer is dropped the moment nothing is reading it and no test
 * inherits another's state. A test about the cache itself has to raise it: with a gcTime of 0 every
 * entry a screen stops reading is thrown away at once, which hides the whole class of bug where two
 * things share one entry, because the shared entry never survives long enough to be handed to the
 * second of them. The real app runs on the default five minutes.
 */
export function renderApp(ui: ReactNode, opts: { route?: string; gcTime?: number; state?: unknown } = {}) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: opts.gcTime ?? 0 }, mutations: { retry: false } } })
  const Providers = ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={client}>
      <TooltipProvider>
        <ToastProvider>
          <MemoryRouter initialEntries={[opts.state === undefined ? (opts.route ?? '/') : { pathname: opts.route ?? '/', state: opts.state }]}>{children}</MemoryRouter>
        </ToastProvider>
      </TooltipProvider>
    </QueryClientProvider>
  )
  return render(ui, { wrapper: Providers })
}
