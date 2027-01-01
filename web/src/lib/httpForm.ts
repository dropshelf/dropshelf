import type { ConnectorSource, ScopeEntry } from '../api/types'
import { httpConfigOf, sameDoor, type HttpConfig } from './connectors'

export type HeaderRow = { name: string; value: string }

/** HttpForm is an API source's connection fields as the form holds them: every field a string, the fixed headers as rows. */
export type HttpForm = { baseUrl: string; auth: string; user: string; header: string; headers: HeaderRow[]; private: boolean; rootCert: string; checkPath: string; note: string; docs: string }

export const emptyForm: HttpForm = { baseUrl: '', auth: 'bearer', user: '', header: '', headers: [], private: false, rootCert: '', checkPath: '', note: '', docs: '' }

export function formOf(source: ConnectorSource): HttpForm {
  const c = httpConfigOf(source)
  return {
    baseUrl: c.baseUrl ?? '',
    auth: c.auth ?? 'none',
    user: c.user ?? '',
    header: c.header ?? '',
    headers: Object.entries(c.headers ?? {}).map(([name, value]) => ({ name, value })),
    private: c.private === true,
    rootCert: c.rootCert ?? '',
    checkPath: c.checkPath ?? '',
    note: c.note ?? '',
    docs: c.docs ?? '',
  }
}

/** configOf is the form as the server takes it: what the sign-in chosen does not use, and what is empty, is left out. */
export function configOf(f: HttpForm): HttpConfig {
  const out: HttpConfig = { baseUrl: f.baseUrl.trim(), auth: f.auth }
  if (f.auth === 'basic' && f.user.trim()) out.user = f.user.trim()
  if (f.auth === 'header' && f.header.trim()) out.header = f.header.trim()
  const headers = Object.fromEntries(f.headers.filter((h) => h.name.trim()).map((h) => [h.name.trim(), h.value]))
  if (Object.keys(headers).length) out.headers = headers
  if (f.private) out.private = true
  if (f.rootCert.trim()) out.rootCert = f.rootCert.trim()
  if (f.checkPath.trim()) out.checkPath = f.checkPath.trim()
  if (f.note.trim()) out.note = f.note.trim()
  if (f.docs.trim()) out.docs = f.docs.trim()
  return out
}

/** credentialWord is what the credential of a sign-in is called: a token, a password, a header value. */
export const credentialWord = (auth: string | undefined) => (auth === 'basic' ? 'password' : auth === 'header' ? 'header value' : 'token')

/** The names a fixed header may not have, as the server refuses them: a credential's, the request's own, and one that changes a call's method. */
const credentialHeaders = ['authorization', 'cookie']
const requestHeaders = ['host', 'content-length', 'transfer-encoding', 'connection', 'upgrade', 'content-type', 'accept-encoding', 'user-agent']
const methodHeaders = ['x-http-method-override', 'x-method-override', 'x-http-method']

/** headerError is what is wrong with one fixed header as typed, or nothing. */
export function headerError(rows: HeaderRow[], i: number, f: Pick<HttpForm, 'auth' | 'header'>): string {
  const name = rows[i].name.trim().toLowerCase()
  if (!name) return rows[i].value.trim() ? 'Name the header.' : ''
  if (credentialHeaders.includes(name) || (f.auth === 'header' && name === f.header.trim().toLowerCase())) return 'The credential is set under Sign-in, not here.'
  if (requestHeaders.includes(name) || name.startsWith('proxy-')) return 'The request sets this header itself.'
  if (methodHeaders.includes(name)) return 'A header may not change the method of a call.'
  if (rows.findIndex((h) => h.name.trim().toLowerCase() === name) !== i) return 'This header is here twice.'
  return ''
}

/** headersWrong is whether any fixed header is one the server would refuse. */
export const headersWrong = (f: HttpForm) => f.headers.some((_, i) => headerError(f.headers, i, f) !== '')

/** missingOf is what the connection still needs before it can be sent, in order, each with the field to go to: the address, and what the sign-in chosen is made of. The credential is the caller's to add, who knows whether one is stored. */
export function missingOf(f: HttpForm): { word: string; field: string }[] {
  const out: { word: string; field: string }[] = []
  if (!f.baseUrl.trim()) out.push({ word: 'a base address', field: 'baseUrl' })
  if (f.auth === 'basic' && !f.user.trim()) out.push({ word: 'a user', field: 'user' })
  if (f.auth === 'header' && !f.header.trim()) out.push({ word: 'a header name', field: 'header' })
  return out
}

/** aWord is a credential's word with its article: a token, a password, a header value. */
export const aCredential = (auth: string | undefined) => `a ${credentialWord(auth)}`

/**
 * mustType is whether the credential has to be typed before a save: a new source that signs in, a
 * source that did not sign in and now does, and one whose credential would be sent somewhere else
 * than it was stored for. retype is the last of these: something stored is not kept.
 */
export function credentialNeed(source: ConnectorSource | null, f: HttpForm): { mustType: boolean; retype: boolean } {
  if (f.auth === 'none') return { mustType: false, retype: false }
  if (!source) return { mustType: true, retype: false }
  const was = httpConfigOf(source)
  if ((was.auth ?? 'none') === 'none' || !source.secret) return { mustType: true, retype: false }
  const moved = !sameDoor(was, configOf(f))
  return { mustType: moved, retype: moved }
}

/**
 * pathError is what is wrong with a path pattern as typed, or nothing: the rules the server holds a
 * grant's path to that a person trips over while typing. An empty path has no error; it is just not
 * there yet. What the server refuses beyond these is said when the grant is saved.
 */
export function pathError(path: string): string {
  if (path === '') return ''
  if (!path.startsWith('/')) return 'A path starts with /.'
  if (/\s/.test(path)) return 'A path has no spaces.'
  if (path.includes('?')) return 'A path has no query string: a call adds its own.'
  if (path.includes('#')) return 'A path has no # part.'
  // How an API's own documentation writes a part that varies: {owner}, {{owner}}, :owner.
  if (/[{}]/.test(path)) return 'Write * for a part a call fills in.'
  const parts = path.slice(1).split('/')
  for (const [i, part] of parts.entries()) {
    const last = i === parts.length - 1
    if (part === '' && !last) return 'A path has no empty part.'
    if (part === '.' || part === '..') return 'A path has no . or .. part.'
    if (part.startsWith(':')) return 'Write * for a part a call fills in.'
    if (part === '**' && !last) return '** goes at the end.'
    if (part.includes('*') && part !== '*' && part !== '**') return '* stands for a whole part of a path, between two slashes.'
  }
  return ''
}

/** pathRowError is pathError for one row of a grant, or that an earlier row already says the same. */
export function pathRowError(entries: ScopeEntry[], i: number): string {
  const e = entries[i]
  const path = e.path ?? ''
  const wrong = pathError(path)
  if (wrong || path === '') return wrong
  const first = entries.findIndex((x) => (x.method ?? 'GET') === (e.method ?? 'GET') && (x.path ?? '') === path)
  return first !== i ? 'This path is here twice.' : ''
}

/** pathsOf is the rows of a grant that are filled: a row left empty is not there yet, and is never sent. */
export const pathsOf = (v: { scope: ScopeEntry[] }): ScopeEntry[] => v.scope.filter((e) => (e.path ?? '') !== '')

/** pathsComplete is whether what a grant on an API admits can be saved: every GET, or at least one filled row and none of them wrong. */
export function pathsComplete(v: { all: boolean; scope: ScopeEntry[] }): boolean {
  if (v.all) return true
  return pathsOf(v).length > 0 && v.scope.every((_, i) => pathRowError(v.scope, i) === '')
}
