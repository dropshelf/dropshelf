import { expect, test } from 'vitest'
import { grantKindList, policyList, registerGrantKind, registerPolicy, registerSlot, served, slotComponents } from './extend'

// An entry that names a feature is in only while the server serves it; one that names none always is.
registerGrantKind({ kind: 'badge', feature: 'badges', lines: (v) => ({ name: v, line2: 'Badge' }), short: (v) => v, phrase: (v) => v })
registerPolicy({ value: 'slow', title: 'Slow', help: '', holds: true, feature: 'badges' })
const Plain = () => null
const Badged = () => null
registerSlot('test.slot', Plain)
registerSlot('test.slot', Badged, 'badges')

test('an entry needing a feature is left out until the server serves it', () => {
  expect(served(undefined, undefined)).toBe(true)
  expect(served('badges', undefined)).toBe(false)
  expect(served('badges', ['connectors'])).toBe(false)
  expect(served('badges', ['badges'])).toBe(true)

  const badge = grantKindList().find((k) => k.kind === 'badge')!
  expect(served(badge.feature, [])).toBe(false)
  expect(served(badge.feature, ['badges'])).toBe(true)
  expect(policyList(undefined).map((p) => p.value)).toEqual(['open'])
  expect(policyList(['badges']).map((p) => p.value)).toEqual(['open', 'slow'])
  expect(slotComponents('test.slot', [])).toEqual([Plain])
  expect(slotComponents('test.slot', ['badges'])).toEqual([Plain, Badged])
})
