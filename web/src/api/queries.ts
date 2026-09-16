import { useInfiniteQuery, useMutation, useQuery, useQueryClient, type QueryClient } from '@tanstack/react-query'
import { api } from './client'
import type { Comment, Instance, NewToken, Page, Site, SitePatch, SlugAvailability, Token, User, Version, Viewer } from './types'

export const keys = {
  me: ['me'] as const,
  instance: ['instance'] as const,
  sites: (all: boolean, q: string) => ['sites', all, q] as const,
  site: (slug: string) => ['site', slug] as const,
  tokens: ['tokens'] as const,
  slug: (slug: string) => ['slug', slug] as const,
  versions: (slug: string) => ['versions', slug] as const,
  viewers: (slug: string) => ['viewers', slug] as const,
  comments: (slug: string) => ['comments', slug] as const,
  bookmarks: ['bookmarks'] as const,
  user: (id: string) => ['user', id] as const,
  userSites: (id: string, q: string) => ['userSites', id, q] as const,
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

/**
 * useSites pages the list the home screen is mostly made of. retry is off, for the reason its
 * neighbours above have one: while a retry is pending the query stays pending, so three attempts
 * behind the default growing delay are about seven seconds of "Loading sites" and no reason on
 * screen. The answers this actually fails with are a 401, which is a lost session that no number of
 * retries recovers, a 400 for a cursor the store did not issue, and a 503 from the store, and the
 * list puts all three in front of the reader with a Try again rather than making them wait.
 */
export function useSites(all: boolean, q: string) {
  return useInfiniteQuery({
    queryKey: keys.sites(all, q),
    retry: false,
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

/**
 * useSite reads one site by name, which is what the update screen is gated on. retry is off for the
 * same reason again, and one more of its own: the likeliest failure here is a 404, for a name that
 * was never a site or for one that has just been deleted, and repeating that request three times
 * only delays the sentence that says so.
 */
export function useSite(slug: string) {
  return useQuery({ queryKey: keys.site(slug), queryFn: () => api<Site>(`/api/v1/sites/${enc(slug)}`), retry: false })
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

/**
 * useTokens reads every token the caller has. retry is off, for the reason its neighbours above have
 * one: a query stays pending while a retry is pending, so three attempts behind the default growing
 * delay are about seven seconds of "Loading tokens" with nothing on screen to act on. The answers
 * this actually fails with are a 401, which is a lost session that no number of retries recovers, and
 * a 503 from the store, and the page puts both in front of the reader with a Try again instead.
 *
 * There is no paging here and it is not an omission: the server never sets nextCursor on this route
 * and TokenRepo.ListByUser takes no limit, so items is the whole list by construction.
 */
export function useTokens() {
  return useQuery({ queryKey: keys.tokens, queryFn: () => api<Page<Token>>('/api/v1/tokens'), retry: false })
}

/**
 * useUpdateRetention changes one site's retention. The answer is the updated site, and both caches
 * that hold it are invalidated rather than written: the lists, and the site detail, which is keyed
 * differently and would otherwise go on showing the old retention and expiry under an open detail
 * screen. Invalidating rather than calling setQueryData with the answer costs one read and buys two
 * things: the server stays the single source of truth for the expiry it derived from the policy, and
 * a detail read that was already in flight when the PATCH answered cannot land afterwards and put
 * the pre-update site back, because the invalidation supersedes it.
 *
 * onSuccess awaits both, which is deliberate and is behaviour the dialog above it depends on: the
 * mutation stays pending through the refetch, so the dialog is still up with Save disabled until the
 * list behind it is right, rather than closing onto a row that still shows the retention and expiry
 * the reader has just changed.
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

/**
 * useUpdateSite changes any subset of a site's retention, name and visibility with one PATCH. On a
 * rename every entry keyed by the old name is removed rather than invalidated, because a refetch of
 * any of them answers 404, and the caller navigates to the new name. Everything else is invalidated,
 * for the reasons useUpdateRetention gives.
 *
 * The detail is not the only one of those entries, which is what makes this a removal of four keys
 * and not one: the versions and the viewers are keyed by name too, so a cache that kept them would
 * hand the old name's history and invitations to whoever opened /sites/<old name> next, and after a
 * rename that address is free for a different site entirely. The two availability answers go for the
 * matching reason: the old name has just become free and the new one has just been taken, so both
 * cached answers now say the opposite of the truth to the next name field that asks.
 */
export function useUpdateSite(slug: string) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (patch: SitePatch) => api<Site>(`/api/v1/sites/${enc(slug)}`, { method: 'PATCH', body: patch }),
    onSuccess: async (site) => {
      if (site.slug !== slug) {
        qc.removeQueries({ queryKey: keys.site(slug) })
        qc.removeQueries({ queryKey: keys.versions(slug) })
        qc.removeQueries({ queryKey: keys.viewers(slug) })
        qc.removeQueries({ queryKey: keys.slug(slug) })
        qc.removeQueries({ queryKey: keys.slug(site.slug) })
      }
      await Promise.all([qc.invalidateQueries({ queryKey: ['sites'] }), qc.invalidateQueries({ queryKey: keys.site(site.slug) })])
    },
  })
}

/**
 * useSiteVersions reads every deploy of one site, newest first. retry is off for the reason its
 * neighbours have one: the likeliest failure is a 404 for a site that has gone, and repeating it
 * only delays the sentence that says so.
 */
export function useSiteVersions(slug: string) {
  return useQuery({ queryKey: keys.versions(slug), queryFn: () => api<Page<Version>>(`/api/v1/sites/${enc(slug)}/deploys`), retry: false })
}

/**
 * usePublishVersion makes one version live. The site detail and the versions list both change: the
 * site now serves a different deploy, and in the history the live mark has moved and the version it
 * moved from is superseded. There is no body, and the request still declares application/json,
 * which api does for every method that is not a read; see the note on it in client.ts.
 */
export function usePublishVersion(slug: string) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (deployId: string) => api<Site>(`/api/v1/sites/${enc(slug)}/deploys/${enc(deployId)}/publish`, { method: 'POST' }),
    onSuccess: async () => {
      await Promise.all([
        qc.invalidateQueries({ queryKey: keys.site(slug) }),
        qc.invalidateQueries({ queryKey: keys.versions(slug) }),
        qc.invalidateQueries({ queryKey: ['sites'] }),
      ])
    },
  })
}

/**
 * useViewers reads who may see a restricted site. enabled is the caller's, because the list is only
 * asked for when the site is restricted and the reader manages it: the route answers 403 to anyone
 * else, and asking anyway would put a refusal on screen under a site the reader can read perfectly
 * well.
 */
export function useViewers(slug: string, enabled: boolean) {
  return useQuery({ queryKey: keys.viewers(slug), queryFn: () => api<Page<Viewer>>(`/api/v1/sites/${enc(slug)}/viewers`), retry: false, enabled })
}

export function useAddViewer(slug: string) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (email: string) => api<Viewer>(`/api/v1/sites/${enc(slug)}/viewers`, { method: 'POST', body: { email } }),
    onSuccess: () => qc.invalidateQueries({ queryKey: keys.viewers(slug) }),
  })
}

export function useRemoveViewer(slug: string) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (email: string) => api<void>(`/api/v1/sites/${enc(slug)}/viewers/${enc(email)}`, { method: 'DELETE' }),
    onSuccess: () => qc.invalidateQueries({ queryKey: keys.viewers(slug) }),
  })
}

/**
 * useDeleteSite deletes one site. The lists are invalidated, and the site's own detail entry is
 * removed rather than invalidated: a refetch of a name that is gone answers 404, so there is nothing
 * to refresh it with. Update reads exactly that entry, which is how a site deleted from the list
 * would otherwise still have a page behind it, rendered from a cache nothing was going to correct.
 */
export function useDeleteSite(slug: string) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: () => api<void>(`/api/v1/sites/${enc(slug)}`, { method: 'DELETE' }),
    onSuccess: async () => {
      qc.removeQueries({ queryKey: keys.site(slug) })
      await qc.invalidateQueries({ queryKey: ['sites'] })
    },
  })
}

/**
 * A reaction is one PUT or DELETE answered with a 204 and nothing else, so every cache that shows the
 * site is invalidated rather than patched: the count is the server's to say, since two people can
 * like at once and an optimistic guess would show a number nobody else's screen agrees with.
 *
 * Neither request carries a body, and neither needs one: the routes take no body, and the CSRF rule
 * the session is checked by is about the media type rather than about content, which api() declares
 * for a PUT whether or not there is anything to send. Sending {} instead would satisfy that rule and
 * misdescribe the request.
 *
 * The keys are every listing a site can appear in, and the count has to agree across all of them: the
 * home list, the site's own page, a member's profile listing and the caller's own bookmarks, which is
 * a listing of whole site representations and so carries a like count of its own.
 */
/**
 * siteCaches is every cache entry that holds a whole site representation, and so every entry whose
 * copy of this site is wrong the moment a reaction or a comment lands on it: the home list, the
 * site's own page, the caller's bookmarks, and a member's profile listing. The bookmarks belong here
 * even for a like, because that route answers with site representations and each of them carries a
 * like count.
 *
 * It is one function rather than four lines copied into four hooks, because the failure a missing key
 * causes is silent: a row and a page showing different numbers for the same site, with nothing on
 * screen to say which is stale.
 */
function siteCaches(qc: QueryClient, slug: string) {
  return [
    qc.invalidateQueries({ queryKey: ['sites'] }),
    qc.invalidateQueries({ queryKey: keys.site(slug) }),
    qc.invalidateQueries({ queryKey: keys.bookmarks }),
    qc.invalidateQueries({ queryKey: ['userSites'] }),
  ]
}

export function useSetLike(slug: string) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (on: boolean) => api<void>(`/api/v1/sites/${enc(slug)}/like`, { method: on ? 'PUT' : 'DELETE' }),
    onSuccess: () => Promise.all(siteCaches(qc, slug)),
  })
}

/**
 * useSetBookmark invalidates the same four keys. A bookmark is private to the member who made it and
 * appears in nobody else's answer, so nothing shared moves here; what moves is bookmarkedByMe on
 * every listing that carries this site, and the caller's own bookmarks listing, which the site has
 * just joined or left.
 */
export function useSetBookmark(slug: string) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (on: boolean) => api<void>(`/api/v1/sites/${enc(slug)}/bookmark`, { method: on ? 'PUT' : 'DELETE' }),
    onSuccess: () => Promise.all(siteCaches(qc, slug)),
  })
}

/**
 * useComments pages one site's thread, oldest first. retry is off for the reason its neighbours have
 * one: the likeliest failure is a 404 for a site that has gone or was never visible, and repeating it
 * three times behind a growing delay only postpones the sentence that says so.
 */
export function useComments(slug: string) {
  return useInfiniteQuery({
    queryKey: keys.comments(slug),
    retry: false,
    queryFn: ({ pageParam }) => api<Page<Comment>>(`/api/v1/sites/${enc(slug)}/comments` + (pageParam ? `?cursor=${enc(pageParam)}` : '')),
    initialPageParam: '',
    getNextPageParam: (last) => last.nextCursor ?? undefined,
  })
}

/**
 * useAddComment posts one comment. The thread is invalidated, and so is every cache that holds the
 * site: the comment count lives on the site representation, so a list holding this site now has a
 * number in it that is one short. Nothing renders that number yet, and the invalidation is here
 * anyway, because a cache left knowingly wrong is a bug waiting for its first reader.
 */
export function useAddComment(slug: string) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (body: string) => api<Comment>(`/api/v1/sites/${enc(slug)}/comments`, { method: 'POST', body: { body } }),
    onSuccess: () => Promise.all([qc.invalidateQueries({ queryKey: keys.comments(slug) }), ...siteCaches(qc, slug)]),
  })
}

export function useDeleteComment(slug: string) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (id: string) => api<void>(`/api/v1/sites/${enc(slug)}/comments/${enc(id)}`, { method: 'DELETE' }),
    onSuccess: () => Promise.all([qc.invalidateQueries({ queryKey: keys.comments(slug) }), ...siteCaches(qc, slug)]),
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
