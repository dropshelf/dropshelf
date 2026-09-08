import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { api } from './client'
import type { Deploy, Instance, NewToken, Page, Site, SlugAvailability, Token, User } from './types'

export const keys = {
  me: ['me'] as const,
  instance: ['instance'] as const,
  sites: (all: boolean, q: string) => ['sites', all, q] as const,
  site: (slug: string) => ['site', slug] as const,
  deploy: (id: string) => ['deploy', id] as const,
  tokens: ['tokens'] as const,
  slug: (slug: string) => ['slug', slug] as const,
}

const enc = encodeURIComponent

export function useMe() {
  return useQuery({ queryKey: keys.me, queryFn: () => api<User>('/api/v1/me'), retry: false, staleTime: 30_000 })
}

export function useInstance() {
  return useQuery({ queryKey: keys.instance, queryFn: () => api<Instance>('/api/v1/instance'), staleTime: Infinity })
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

export function useSlugAvailability(slug: string, enabled: boolean) {
  return useQuery({
    queryKey: keys.slug(slug),
    queryFn: () => api<SlugAvailability>(`/api/v1/slugs/${enc(slug)}`),
    enabled,
    staleTime: 5_000,
  })
}

/** useDeploy long-polls while the deploy is pending: each request waits up to 25 seconds server-side. */
export function useDeploy(id: string | null) {
  return useQuery({
    queryKey: keys.deploy(id ?? ''),
    queryFn: () => api<Deploy>(`/api/v1/deploys/${enc(id ?? '')}?wait=25s`),
    enabled: id !== null,
    refetchInterval: (query) => (query.state.data?.status === 'pending' ? 250 : false),
    retry: 3,
  })
}

export function useTokens() {
  return useQuery({ queryKey: keys.tokens, queryFn: () => api<Page<Token>>('/api/v1/tokens') })
}

export function useUpdateRetention(slug: string) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (retention: string) => api<Site>(`/api/v1/sites/${enc(slug)}`, { method: 'PATCH', body: { retention } }),
    onSuccess: () => qc.invalidateQueries({ queryKey: ['sites'] }),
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
