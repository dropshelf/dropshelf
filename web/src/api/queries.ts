import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { api } from './client'
import type { Instance, NewToken, Page, Site, SlugAvailability, Token, User } from './types'

export const keys = {
  me: ['me'] as const,
  instance: ['instance'] as const,
  sites: (all: boolean, q: string) => ['sites', all, q] as const,
  site: (slug: string) => ['site', slug] as const,
  tokens: ['tokens'] as const,
  slug: (slug: string) => ['slug', slug] as const,
}

const enc = encodeURIComponent

export function useMe() {
  return useQuery({ queryKey: keys.me, queryFn: () => api<User>('/api/v1/me'), retry: false, staleTime: 30_000 })
}

/**
 * useInstance reads the instance settings the shell and every later form depend on. retry is off, as
 * it is for useMe and for the same two reasons: the shell blocks on this answer, so each retry behind
 * the default growing delay is another second of Loading rather than an error the reader can act on,
 * and a 401 here is a lost session, which no number of retries recovers. The reader retries by hand
 * from the failure screen instead.
 */
export function useInstance() {
  return useQuery({ queryKey: keys.instance, queryFn: () => api<Instance>('/api/v1/instance'), retry: false, staleTime: Infinity })
}

export function useSites(all: boolean, q: string) {
  return useInfiniteQuery({
    queryKey: keys.sites(all, q),
    queryFn: ({ pageParam }) => {
      const params = new URLSearchParams()
      if (all) params.set('all', 'true')
      if (q) params.set('q', q)
      if (pageParam) params.set('cursor', pageParam)
      const qs = params.toString()
      return api<Page<Site>>('/api/v1/sites' + (qs ? `?${qs}` : ''))
    },
    initialPageParam: '',
    getNextPageParam: (last) => last.nextCursor ?? undefined,
  })
}

export function useSite(slug: string) {
  return useQuery({ queryKey: keys.site(slug), queryFn: () => api<Site>(`/api/v1/sites/${enc(slug)}`) })
}

/**
 * useSlugAvailability answers the name field as it is typed into. retry is off: the default is three
 * attempts with 1s, 2s and 4s of backoff while status stays pending, which under a field being typed
 * into means about seven seconds of an indicator that says nothing at all, and by then the reader has
 * usually typed something else and this answer is about the wrong name. The form treats a failed
 * check as "not known" rather than as a refusal, because an unavailable name is an answer the server
 * gives with a 200 and the server has the last word on a name either way.
 */
export function useSlugAvailability(slug: string, enabled: boolean) {
  return useQuery({
    queryKey: keys.slug(slug),
    queryFn: () => api<SlugAvailability>(`/api/v1/slugs/${enc(slug)}`),
    enabled,
    retry: false,
    staleTime: 5_000,
  })
}

// A deploy is not read through TanStack Query. The one thing that watches a deploy is the flow in
// hooks/useDeployFlow, which is a sequence rather than a subscription: it zips, uploads, and only
// then has an id to poll, it has to stop polling the moment the reader cancels or leaves, and its
// retry policy is about one long poll that could not be answered rather than about a query key. A
// useDeploy hook here would be a second way to do that with no consumer, so there is none.

export function useTokens() {
  return useQuery({ queryKey: keys.tokens, queryFn: () => api<Page<Token>>('/api/v1/tokens') })
}

/**
 * useUpdateRetention changes one site's retention. The answer is the updated site, and both caches
 * that hold it are invalidated rather than written: the lists, and the site detail, which is keyed
 * differently and would otherwise go on showing the old retention and expiry under an open detail
 * screen. Invalidating rather than calling setQueryData with the answer costs one read and buys two
 * things: the server stays the single source of truth for the expiry it derived from the policy, and
 * a detail read that was already in flight when the PATCH answered cannot land afterwards and put
 * the pre-update site back, because the invalidation supersedes it.
 */
export function useUpdateRetention(slug: string) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (retention: string) => api<Site>(`/api/v1/sites/${enc(slug)}`, { method: 'PATCH', body: { retention } }),
    onSuccess: async () => {
      await Promise.all([qc.invalidateQueries({ queryKey: ['sites'] }), qc.invalidateQueries({ queryKey: keys.site(slug) })])
    },
  })
}

export function useDeleteSite(slug: string) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: () => api<void>(`/api/v1/sites/${enc(slug)}`, { method: 'DELETE' }),
    onSuccess: () => qc.invalidateQueries({ queryKey: ['sites'] }),
  })
}

export function useCreateToken() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (body: { name: string; expiresIn?: string }) => api<NewToken>('/api/v1/tokens', { method: 'POST', body }),
    onSuccess: () => qc.invalidateQueries({ queryKey: keys.tokens }),
  })
}

export function useRevokeToken() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (id: string) => api<void>(`/api/v1/tokens/${enc(id)}`, { method: 'DELETE' }),
    onSuccess: () => qc.invalidateQueries({ queryKey: keys.tokens }),
  })
}

export function useSetUserDisabled() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: ({ id, disabled }: { id: string; disabled: boolean }) => api<unknown>(`/api/v1/admin/users/${enc(id)}`, { method: 'PATCH', body: { disabled } }),
    onSuccess: () => qc.invalidateQueries({ queryKey: ['sites'] }),
  })
}
