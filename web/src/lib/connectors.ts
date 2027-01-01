import type { KeyboardEvent } from 'react'
import type { ConnectorSource, GrantRef, QueryApproval, ScopeEntry, SourceGrant } from '../api/types'
import { grantKindUI } from './extend'

/** refKey is a binding the way the server writes it and the under filter takes it: email:kari@example.com, everyone, role. */
export function refKey(r: { kind: string; value?: string }): string {
  return r.value ? `${r.kind}:${r.value}` : r.kind
}

/** parseRef reads refKey back. */
export function parseRef(s: string): GrantRef {
  const i = s.indexOf(':')
  if (i < 0) return { kind: s as GrantRef['kind'] }
  return { kind: s.slice(0, i) as GrantRef['kind'], value: s.slice(i + 1) }
}

export const sameRef = (a: { kind: string; value?: string }, b: { kind: string; value?: string }) => a.kind === b.kind && (a.value ?? '') === (b.value ?? '')

/** whoName is a grantee as a sentence names them: a person's email, Everyone, Role, or the value of another kind. */
export function whoName(r: { kind: string; value?: string }): string {
  if (r.kind === 'everyone') return 'Everyone'
  if (r.kind === 'role') return 'Role'
  return r.value ?? ''
}

/** grantName names a grant by who and where: "data-analytics on sales". */
export const grantName = (r: { kind: string; value?: string }, source: string) => `${whoName(r)} on ${source}`

/** bindingCell is a query's binding in a table cell: "sales + marketing", "Everyone", "Role". */
export function bindingCell(bound: GrantRef[]): string {
  return bound.map(whoName).join(' + ')
}

/** bindingSentence is a binding in running text, after "Runs under": "kari@…", "Everyone", or how a registered kind phrases it. */
export function bindingSentence(bound: GrantRef[]): string {
  if (bound.some((r) => r.kind === 'role')) return "Role: the role's full access"
  const one = (r: GrantRef) => (r.kind === 'email' || r.kind === 'everyone' ? whoName(r) : grantKindUI(r.kind).phrase(r.value ?? ''))
  if (bound.length === 1) return one(bound[0])
  return `${listWords(bound.map(one))} together`
}

/** listWords joins words as a sentence does: "a", "a and b", "a, b and c". */
export function listWords(words: string[]): string {
  if (words.length <= 1) return words.join('')
  return `${words.slice(0, -1).join(', ')} and ${words[words.length - 1]}`
}

/** plural is "1 query", "3 queries". */
export function plural(n: number, one: string, many = `${one}s`): string {
  return `${n} ${n === 1 ? one : many}`
}

/** scopeWords is what a grant may read, counted: "Everything", "3 schemas, 2 tables". */
export function scopeWords(g: Pick<SourceGrant, 'all' | 'scope'>, kind?: string): string {
  if (kind === 'http') {
    // Everything on an API is every GET, so a path a grant names beside it is still counted.
    const paths = (g.scope ?? []).filter((e) => e.path).length
    if (g.all) return paths ? `Every GET path, ${paths} more` : 'Every GET path'
    return paths ? plural(paths, 'path') : 'Nothing'
  }
  if (g.all) return 'Everything'
  const entries = g.scope ?? []
  const schemas = entries.filter((e) => !e.table).length
  const tables = entries.length - schemas
  const parts = []
  if (schemas) parts.push(plural(schemas, 'schema'))
  if (tables) parts.push(plural(tables, 'table'))
  return parts.join(', ') || 'Nothing'
}

/** kindOrder is the grant list's order within a source: Everyone, then the other kinds, then people. */
const kindOrder = (kind: string) => (kind === 'everyone' ? 0 : kind === 'email' ? 2 : 1)

export function sortGrants<T extends { kind: string; value?: string }>(gs: T[]): T[] {
  return [...gs].sort((a, b) => kindOrder(a.kind) - kindOrder(b.kind) || (a.value ?? '').localeCompare(b.value ?? ''))
}

/** driverName is the driver as the page says it. */
export const driverName = (d: string) => (d === 'snowflake' ? 'Snowflake' : d === 'postgres' ? 'Postgres' : d === 'mcp' ? 'MCP server' : d === 'http' ? 'HTTP API' : d)

/** SourceKind is a source's kind as the app draws it: one it knows, or other for a kind this version does not know. */
export type SourceKind = 'sql' | 'mcp' | 'documents' | 'http' | 'other'

/** sourceKind reads the kind the server gives a source. A name the app does not know is other, never a guess. */
export function sourceKind(src: { kind?: string }): SourceKind {
  return src.kind === 'sql' || src.kind === 'mcp' || src.kind === 'documents' || src.kind === 'http' ? src.kind : 'other'
}

/** takesGrants is whether a source's kind takes grants: who may use it, and what each may read. */
export const takesGrants = (src: { kind?: string }) => sourceKind(src) === 'sql' || sourceKind(src) === 'http'

/** kindWord is a source's kind in words, which every row, header and query shows beside its icon. A kind the app does not know is named as the server names it. */
export function kindWord(kind: string): string {
  const known = sourceKind({ kind })
  switch (known) {
    case 'sql':
      return 'Database'
    case 'mcp':
      return 'MCP server'
    case 'documents':
      return 'Documents'
    case 'http':
      return 'HTTP API'
    case 'other':
      return kind || 'Source'
    default:
      // A kind added to SourceKind has to say here what it is called.
      return known satisfies never
  }
}

/** signInWord is how members sign in to an MCP server, as its row and header say it. */
export const signInWord = (auth: string | number | undefined) => (auth === 'none' ? 'No sign-in' : auth === 'token' ? 'Token' : 'OAuth')

/** sourcePath is a source's page, at one of its tabs. */
export const sourcePath = (name: string, tab?: string) => `/admin/connectors/sources/${encodeURIComponent(name)}${tab ? `/${tab}` : ''}`

/**
 * runsWith is whose access a query that calls an MCP server runs with: each visitor's own, or
 * nobody's on a server that asks for no sign-in.
 */
export function runsWith(source?: ConnectorSource): { who: string; how: string; sentence: string } {
  if (source && mcpConfigOf(source).auth === 'none') return { who: 'Nobody', how: 'No sign-in', sentence: "nobody's access" }
  return { who: 'Each visitor', how: 'Their own access', sentence: "each visitor's own access" }
}

type Config = Record<string, string | number | undefined>

/** configOf is a source's driver fields, which the generated type cannot describe. */
export const configOf = (s: ConnectorSource) => s.config as unknown as Config

/** pointsTo is where a source points: db.internal:5432/sales, the Snowflake account, or a server's address. A driver the app does not know points nowhere it can say. */
export function pointsTo(driver: string, c: Config): string {
  if (driver === 'mcp') return String(c.url ?? '')
  if (driver === 'http') return String(c.baseUrl ?? '')
  if (driver === 'snowflake') return String(c.account ?? '')
  if (driver !== 'postgres') return ''
  const port = c.port ? `:${c.port}` : ''
  return `${c.host ?? ''}${port}/${c.database ?? ''}`
}

/** McpConfig is the driver fields of a source that is an MCP server. */
export type McpConfig = { url?: string; auth?: string; allow?: string; oauthClientId?: string; oauthIssuer?: string; tools?: string[]; drops?: string; policy?: string; access?: string }

export const mcpConfigOf = (s: ConnectorSource): McpConfig => (s.config ?? {}) as unknown as McpConfig

/** HttpConfig is the driver fields of a source that is an API. */
export type HttpConfig = { baseUrl?: string; auth?: string; user?: string; header?: string; headers?: Record<string, string>; private?: boolean; rootCert?: string; checkPath?: string; note?: string; docs?: string }

export const httpConfigOf = (s: Pick<ConnectorSource, 'config'>): HttpConfig => (s.config ?? {}) as unknown as HttpConfig

/** httpSignInWord is how an API source signs in, as its row, header and form say it. */
export const httpSignInWord = (auth: string | undefined) => (auth === 'bearer' ? 'Bearer token' : auth === 'basic' ? 'Basic' : auth === 'header' ? 'Header' : 'No sign-in')

const originOf = (url: string | undefined) => {
  try {
    const u = new URL((url ?? '').trim())
    return u.protocol === 'https:' || u.protocol === 'http:' ? u.origin : ''
  } catch {
    return ''
  }
}

/**
 * sameDoor is whether an API source's credential would be sent where, and as, it was stored for:
 * the same scheme, host and port, the same sign-in, user and header name, under the same root
 * certificate. Where it is not, the server does not keep the credential and asks for it again.
 */
export function sameDoor(was: HttpConfig, now: HttpConfig): boolean {
  return originOf(now.baseUrl) !== '' && doorKey(was) === doorKey(now)
}

/**
 * doorKey is where, and as what, a config would send a credential, as one text: two configs with
 * the same key send it to the same place in the same way. An address with no origin yet, such as
 * one half typed, stands as it is written, so an edit elsewhere in the form does not change the key.
 */
export function doorKey(c: HttpConfig): string {
  const base = c.baseUrl ?? ''
  return JSON.stringify([originOf(base) || base.trim(), c.auth ?? '', c.user ?? '', (c.header ?? '').toLowerCase(), (c.rootCert ?? '').trim()])
}

export type Unit = 's' | 'm' | 'h'

/** splitDuration reads the server's short duration ("15m", "90s", "1h", "1d") as a number and a unit. */
export function splitDuration(d: string): { n: number; unit: Unit } {
  const m = d.match(/^(\d+)([smhd])$/)
  if (!m) return { n: 0, unit: 'm' }
  const n = Number(m[1])
  if (m[2] === 'd') return { n: n * 24, unit: 'h' }
  return { n, unit: m[2] as Unit }
}

/** seconds is a short duration in seconds, for comparing two of them. */
export function seconds(d: { n: number; unit: Unit }): number {
  return d.n * (d.unit === 'h' ? 3600 : d.unit === 'm' ? 60 : 1)
}

/** entryKey names a scope entry: "sales" for a schema, "sales.revenue" for a table, the database first on Snowflake, and "GET /items" for a method and a path on an API. */
export function entryKey(e: ScopeEntry): string {
  if (e.path) return `${e.method ?? 'GET'} ${e.path}`
  return [e.database, e.schema, e.table].filter(Boolean).join('.')
}

/** shortMs is a run time as the tables say it: "180 ms", "2.4 s". */
export function shortMs(ms: number): string {
  if (ms < 1000) return `${Math.round(ms)} ms`
  return `${(ms / 1000).toFixed(ms < 10_000 ? 1 : 0)} s`
}

/** NOTE_MAX bounds an admin's note on a grant or a query, in characters, as the server does. */
export const NOTE_MAX = 500

/** noteLength counts a note as the server does: characters, after trimming its ends. */
export const noteLength = (s: string) => [...s.trim()].length

/** queryKey is a query in a drop as the address names it: drop/source/hash. */
export const queryKey = (q: QueryApproval) => `${q.drop.slug}/${q.source.name}/${q.hash}`

/**
 * rowKeys moves the focus between a table's rows with ↓ and ↑, from the element in a row that
 * carries attr to the same element in the next or previous row. It goes on that element.
 */
export function rowKeys(attr: string) {
  return (e: KeyboardEvent<HTMLElement>) => {
    if (e.key !== 'ArrowDown' && e.key !== 'ArrowUp') return
    const from = (e.target as HTMLElement).closest(`[${attr}]`)
    if (!from) return
    const table = e.currentTarget.closest('table')
    if (!table) return
    const all = [...table.querySelectorAll<HTMLElement>(`[${attr}]`)]
    const next = all[all.indexOf(from as HTMLElement) + (e.key === 'ArrowDown' ? 1 : -1)]
    if (next) {
      e.preventDefault()
      next.focus()
    }
  }
}

/** CallRequest is the request a query on an API sends, as the server gives it with the query. Its query and body hold any JSON, which the generated type cannot say. */
export type CallRequest = Omit<NonNullable<QueryApproval['request']>, 'query' | 'body'> & { query?: Record<string, unknown>; body?: Record<string, unknown> }

/** callOf is a query's request, when it is a call on an API. */
export const callOf = (q: { request?: QueryApproval['request'] }): CallRequest | undefined => (q.request ? (q.request as CallRequest) : undefined)

/** callWords is a call in a line: its method and its path, as a queries file writes them. */
export const callWords = (c: CallRequest) => `${c.method ?? 'GET'} ${c.path ?? ''}`

/** uniqueEntries is a scope's entries with each thing said once: two grants that name the same path or table add one entry. */
export function uniqueEntries(entries: ScopeEntry[] | undefined): ScopeEntry[] {
  const seen = new Set<string>()
  return (entries ?? []).filter((e) => {
    const k = entryKey(e)
    if (seen.has(k)) return false
    seen.add(k)
    return true
  })
}
