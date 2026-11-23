import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { api } from './client'
import { connectorKeys } from './connectors'
import type { components } from './schema'
import type { Connection, DropAccess, SourceMember, SourceTool } from './types'

/** MemberSource is a source the member may use, with their scope, the grants that name them and, for an MCP server, their tools and sign-in. */
export type MemberSource = components['schemas']['MemberSource']

const enc = encodeURIComponent

export const connectionKeys = {
  all: ['connections'] as const,
  sources: ['memberSources'] as const,
  access: (slug: string) => ['dropAccess', slug] as const,
  tools: (id: string) => ['admin', 'connectors', 'tools', id] as const,
  members: (id: string) => ['admin', 'connectors', 'members', id] as const,
}

/** useConnections is every MCP server an admin has connected, with the member's own connection to it. */
export function useConnections(enabled = true) {
  return useQuery({
    queryKey: connectionKeys.all,
    enabled,
    retry: false,
    queryFn: () => api<{ connections: Connection[] }>('/api/v1/connections').then((r) => r.connections),
  })
}

/**
 * useMemberSources is every source the member may use (GET /api/v1/connectors): databases a grant
 * names them on, and every MCP server, each with the member's scope, grants and sign-in.
 */
export function useMemberSources(enabled = true) {
  return useQuery({
    queryKey: connectionKeys.sources,
    enabled,
    retry: false,
    staleTime: 5 * 60_000,
    queryFn: () => api<{ sources: MemberSource[] }>('/api/v1/connectors').then((r) => r.sources),
  })
}

/**
 * useConnect connects the member to a source: with a token for a server that takes one, or by
 * answering the address of the server's own sign-in page, which the caller sends the browser to.
 */
export function useConnect() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: ({ source, token, returnTo }: { source: string; token?: string; returnTo?: string }) =>
      api<{ authorizeUrl: string } | undefined>(`/api/v1/connections/${enc(source)}/connect`, { method: 'POST', body: token ? { token } : returnTo ? { returnTo } : {} }),
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: connectionKeys.all })
      void qc.invalidateQueries({ queryKey: connectionKeys.sources })
      void qc.invalidateQueries({ queryKey: ['dropAccess'] })
      void qc.invalidateQueries({ queryKey: ['dropQueries'] })
      void qc.invalidateQueries({ queryKey: connectorKeys.all })
    },
  })
}

/** useDisconnect forgets the member's connection; the queries that ran with it are blocked. */
export function useDisconnect() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (source: string) => api<undefined>(`/api/v1/connections/${enc(source)}`, { method: 'DELETE' }),
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: connectionKeys.all })
      void qc.invalidateQueries({ queryKey: connectionKeys.sources })
      void qc.invalidateQueries({ queryKey: ['dropAccess'] })
      void qc.invalidateQueries({ queryKey: ['dropQueries'] })
      void qc.invalidateQueries({ queryKey: connectorKeys.all })
    },
  })
}

/** useSourceTools is an MCP server's tools, read with the admin's own connection: a 409 means they are not connected. */
export function useSourceTools(id: string | undefined, enabled: boolean) {
  return useQuery({
    queryKey: connectionKeys.tools(id ?? ''),
    enabled: !!id && enabled,
    retry: false,
    queryFn: () => api<{ ok: boolean; tools?: SourceTool[] }>(`/api/v1/admin/connectors/${enc(id ?? '')}/test`, { method: 'POST', body: {} }).then((r) => r.tools ?? []),
  })
}

/** useSourceMembers is the members connected to an MCP server, each with their state and what runs with their access. */
export function useSourceMembers(id: string | undefined) {
  return useQuery({
    queryKey: connectionKeys.members(id ?? ''),
    enabled: !!id,
    retry: false,
    queryFn: () => api<{ members: SourceMember[] }>(`/api/v1/admin/connectors/${enc(id ?? '')}/members`).then((r) => r.members),
  })
}

/** useDropAccess is the servers a drop's calls sign this member in to; a 404 means the drop has none. */
export function useDropAccess(slug: string, enabled = true) {
  return useQuery({
    queryKey: connectionKeys.access(slug),
    enabled,
    retry: false,
    queryFn: () => api<DropAccess>(`/api/v1/drops/${enc(slug)}/access`),
  })
}

/** ServerProbe is what a check of an MCP server's address found: three steps, and what to save. */
export type ServerProbe = {
  steps: { id: 'connect' | 'signin' | 'provider'; state: 'ok' | 'failed' | 'none' | 'skipped'; detail: string }[]
  auth: '' | 'oauth' | 'token' | 'none'
  issuer: string
  registersClients: boolean
  /** For a server that asks nobody to sign in: how many tools it offers, and how many say they only read. */
  tools?: { offered: number; readOnly: number }
}

/**
 * useProbeServer checks an address before it is added as a source: whether an MCP server answers
 * there and how it says members sign in. It runs for a whole address only, and again when the
 * address changes; nothing is saved by it.
 */
export function useProbeServer(url: string) {
  return useQuery({
    queryKey: ['admin', 'connectors', 'probe', url],
    enabled: url !== '',
    retry: false,
    staleTime: 30_000,
    // Asked when the address changes, and not again behind the admin's back.
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
    queryFn: () => api<ServerProbe>('/api/v1/admin/connectors/probe', { method: 'POST', body: { url } }),
  })
}
