import '../test/extend'
import { expect, test } from 'vitest'
import { bindingCell, bindingSentence, kindWord, listWords, parseRef, pointsTo, refKey, scopeWords, seconds, shortMs, sortGrants, sourceKind, splitDuration, takesGrants } from './connectors'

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
