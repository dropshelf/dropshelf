import '../test/extend'
import { expect, test } from 'vitest'
import { bindingCell, bindingSentence, entryKey, httpConfigOf, httpSignInWord, kindWord, sameDoor, listWords, parseRef, pointsTo, refKey, scopeWords, seconds, shortMs, sortGrants, sourceKind, splitDuration, takesGrants } from './connectors'
import { headerError } from './httpForm'

test('a binding reads as the server writes it, and back', () => {
  expect(refKey({ kind: 'crew', value: 'sales' })).toBe('crew:sales')
  expect(refKey({ kind: 'everyone' })).toBe('everyone')
  expect(parseRef('email:kari@example.com')).toEqual({ kind: 'email', value: 'kari@example.com' })
  expect(parseRef('role')).toEqual({ kind: 'role' })
})

test('bindings in cells and sentences', () => {
  expect(bindingCell([{ kind: 'crew', value: 'sales' }, { kind: 'crew', value: 'marketing' }])).toBe('sales + marketing')
  expect(bindingSentence([{ kind: 'crew', value: 'sales' }])).toBe('the crew sales')
  expect(bindingSentence([{ kind: 'crew', value: 'sales' }, { kind: 'crew', value: 'marketing' }])).toBe('the crew sales and the crew marketing together')
  expect(bindingSentence([{ kind: 'role' }])).toBe("Role: the role's full access")
  expect(listWords(['a', 'b', 'c'])).toBe('a, b and c')
})

test('a scope is counted, and grants keep their order', () => {
  expect(scopeWords({ all: true })).toBe('Everything')
  expect(scopeWords({ all: false, scope: [{ schema: 'a' }, { schema: 'b' }, { schema: 'c', table: 't' }] })).toBe('2 schemas, 1 table')
  expect(sortGrants([{ kind: 'email', value: 'b' }, { kind: 'crew', value: 'z' }, { kind: 'everyone' }, { kind: 'crew', value: 'a' }]).map((g) => g.value ?? 'all')).toEqual(['all', 'a', 'z', 'b'])
})

test('durations, places and run times', () => {
  expect(splitDuration('15m')).toEqual({ n: 15, unit: 'm' })
  expect(splitDuration('1d')).toEqual({ n: 24, unit: 'h' })
  expect(seconds({ n: 2, unit: 'm' })).toBe(120)
  expect(pointsTo('postgres', { host: 'db', port: 5432, database: 'sales' })).toBe('db:5432/sales')
  expect(pointsTo('snowflake', { account: 'org-acct' })).toBe('org-acct')
  expect(shortMs(180)).toBe('180 ms')
  expect(shortMs(2400)).toBe('2.4 s')
})

test('a source is named by the kind the server gives it', () => {
  expect(sourceKind({ kind: 'sql' })).toBe('sql')
  expect(sourceKind({ kind: 'mcp' })).toBe('mcp')
  expect(sourceKind({ kind: 'documents' })).toBe('documents')
  expect(sourceKind({ kind: 'future' })).toBe('other')
  expect(sourceKind({})).toBe('other')
  expect(takesGrants({ kind: 'sql' })).toBe(true)
  expect(takesGrants({ kind: 'mcp' })).toBe(false)
  expect(takesGrants({ kind: 'documents' })).toBe(false)
  expect(takesGrants({ kind: 'future' })).toBe(false)
})

test('a kind this app does not know is named by its own name, and points nowhere', () => {
  expect(kindWord('sql')).toBe('Database')
  expect(kindWord('mcp')).toBe('MCP server')
  expect(kindWord('documents')).toBe('Documents')
  expect(kindWord('future')).toBe('future')
  expect(pointsTo('future', { host: 'x', database: 'y' })).toBe('')
  expect(pointsTo('postgres', { host: 'db.internal', port: 5432, database: 'sales' })).toBe('db.internal:5432/sales')
})

test('what a grant admits is named by what it is: a table, or a method and a path', () => {
  expect(entryKey({ schema: 'marketing' })).toBe('marketing')
  expect(entryKey({ database: 'DW', schema: 'sales', table: 'orders' })).toBe('DW.sales.orders')
  expect(entryKey({ method: 'GET', path: '/repos/*/issues' })).toBe('GET /repos/*/issues')
  expect(entryKey({ method: 'POST', path: '/search' })).toBe('POST /search')
})

test('an API is a kind the app knows, which takes grants', () => {
  expect(sourceKind({ kind: 'http' })).toBe('http')
  expect(takesGrants({ kind: 'http' })).toBe(true)
  expect(kindWord('http')).toBe('HTTP API')
  expect(pointsTo('http', { baseUrl: 'https://api.github.com/v3' })).toBe('https://api.github.com/v3')
  expect(httpSignInWord('none')).toBe('No sign-in')
  expect(httpSignInWord('bearer')).toBe('Bearer token')
  expect(httpSignInWord('basic')).toBe('Basic')
  expect(httpSignInWord('header')).toBe('Header')
  expect(httpConfigOf({ config: { baseUrl: 'https://a.example', auth: 'header', header: 'X-Key' } } as never).header).toBe('X-Key')
})

test('what an API grant admits is counted as paths', () => {
  expect(scopeWords({ all: true }, 'http')).toBe('Every GET path')
  expect(scopeWords({ all: false, scope: [{ method: 'GET', path: '/a' }] }, 'http')).toBe('1 path')
  expect(scopeWords({ all: false, scope: [{ method: 'GET', path: '/a' }, { method: 'POST', path: '/b' }] }, 'http')).toBe('2 paths')
  expect(scopeWords({ all: true, scope: [{ method: 'POST', path: '/b' }] }, 'http')).toBe('Every GET path, 1 more')
  expect(scopeWords({ all: false, scope: [] }, 'http')).toBe('Nothing')
  expect(scopeWords({ all: true })).toBe('Everything')
  expect(entryKey({ method: 'GET', path: '/a' })).not.toBe(entryKey({ method: 'POST', path: '/a' }))
  expect(entryKey({ schema: 's', table: 't' })).not.toBe(entryKey({ schema: 's' }))
})

// The stored credential goes where it was typed for: another host, sign-in, user or header name
// needs it typed again. What does not move it does not ask.
test('a credential is kept only while it is sent to the same door', () => {
  const was = { baseUrl: 'https://api.example.com/v1', auth: 'bearer' }
  expect(sameDoor(was, { ...was, baseUrl: 'https://api.example.com/v2' })).toBe(true)
  expect(sameDoor(was, { ...was, baseUrl: 'https://API.example.com:443/v1' })).toBe(true)
  expect(sameDoor(was, { ...was, baseUrl: 'https://api.example.com:8443/v1' })).toBe(false)
  expect(sameDoor(was, { ...was, baseUrl: 'https://evil.example.com/v1' })).toBe(false)
  expect(sameDoor(was, { ...was, baseUrl: 'http://api.example.com/v1' })).toBe(false)
  expect(sameDoor(was, { ...was, auth: 'header', header: 'X-Key' })).toBe(false)
  expect(sameDoor({ ...was, auth: 'basic', user: 'a' }, { ...was, auth: 'basic', user: 'b' })).toBe(false)
  expect(sameDoor({ ...was, auth: 'header', header: 'X-Key' }, { ...was, auth: 'header', header: 'x-key' })).toBe(true)
  expect(sameDoor({ ...was, auth: 'header', header: 'X-Key' }, { ...was, auth: 'header', header: 'X-Other' })).toBe(false)
  expect(sameDoor(was, { ...was, rootCert: 'PEM' })).toBe(false)
  expect(sameDoor(was, { ...was, baseUrl: 'not a url' })).toBe(false)
})

test('a fixed header the server would refuse is said while it is typed', () => {
  const at = (rows: { name: string; value: string }[], i: number, f = { auth: 'bearer', header: '' }) => headerError(rows, i, f)
  expect(at([{ name: 'Accept', value: 'application/json' }], 0)).toBe('')
  expect(at([{ name: '', value: '' }], 0)).toBe('')
  expect(at([{ name: '', value: 'x' }], 0)).toBe('Name the header.')
  for (const name of ['Authorization', 'authorization', 'Cookie']) expect(at([{ name, value: 'x' }], 0)).toBe('The credential is set under Sign-in, not here.')
  expect(at([{ name: 'X-Api-Key', value: 'x' }], 0, { auth: 'header', header: 'x-api-key' })).toBe('The credential is set under Sign-in, not here.')
  for (const name of ['Host', 'Content-Length', 'Content-Type', 'Accept-Encoding', 'Connection', 'Upgrade', 'Transfer-Encoding', 'User-Agent', 'Proxy-Authorization']) expect(at([{ name, value: 'x' }], 0)).toBe('The request sets this header itself.')
  for (const name of ['X-HTTP-Method-Override', 'X-Method-Override', 'X-HTTP-Method']) expect(at([{ name, value: 'POST' }], 0)).toBe('A header may not change the method of a call.')
  const twice = [{ name: 'Accept', value: 'a' }, { name: 'accept', value: 'b' }]
  expect(at(twice, 0)).toBe('')
  expect(at(twice, 1)).toBe('This header is here twice.')
})
