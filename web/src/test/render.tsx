import type { ReactNode } from 'react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render } from '@testing-library/react'
import { MemoryRouter } from 'react-router'

/**
 * renderApp mounts ui with a fresh QueryClient (no retries, so failures surface at once) and a
 * memory router. The providers are passed as the wrapper rather than wrapped around ui, because
 * React Testing Library only reapplies the wrapper on rerender: wrapping ui directly would drop
 * both providers the moment a test rerenders with new props.
 */
export function renderApp(ui: ReactNode, opts: { route?: string } = {}) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: 0 }, mutations: { retry: false } } })
  const Providers = ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={client}>
      <MemoryRouter initialEntries={[opts.route ?? '/']}>{children}</MemoryRouter>
    </QueryClientProvider>
  )
  return render(ui, { wrapper: Providers })
}
