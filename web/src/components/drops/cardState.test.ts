import { expect, test } from 'vitest'
import { drop } from '../../test/fixtures'
import { cardStateOf, stateWords } from './state'

const live = (version: number) => ({ id: `D${version}`, version, status: 'live' as const, fileCount: 1, totalBytes: 1, source: 'web' as const, createdAt: '2026-09-01T10:00:00Z' })

test('an upload running in this session wins over what the server says', () => {
  expect(cardStateOf(drop('a', { waitingVersion: { id: 'D3', version: 3 } }), { kind: 'uploading', percent: 40 })).toEqual({ kind: 'uploading', percent: 40 })
})

test('with nothing from this session, the server\'s waiting version is the badge', () => {
  expect(cardStateOf(drop('a', { waitingVersion: { id: 'D3', version: 3 } }), undefined)).toEqual({ kind: 'waiting', version: 3 })
  expect(cardStateOf(drop('a'), undefined)).toBeUndefined()
})

test('this session\'s waiting version stands until the server catches up, and goes once it is live', () => {
  const uploaded = { kind: 'waiting' as const, version: 5 }
  // The listing has not been refetched yet: v4 is live and the server has not said v5 waits.
  expect(cardStateOf(drop('a', { currentDeploy: live(4) }), uploaded)).toEqual(uploaded)
  // Made live from the toast or Versions: the drop now serves v5, so nothing waits any more.
  expect(cardStateOf(drop('a', { currentDeploy: live(5) }), uploaded)).toBeUndefined()
  // Made live, and a newer draft is waiting on the server: that one is the badge.
  expect(cardStateOf(drop('a', { currentDeploy: live(5), waitingVersion: { id: 'D6', version: 6 } }), uploaded)).toEqual({ kind: 'waiting', version: 6 })
})

// Status colours (design-system.html, rule-status-colour): an upload in progress is teal like its
// bar, a draft and Not published are grey work in progress, a failure is red, and amber is kept for
// what needs the owner soon.
test('a draft and Not published are grey, an upload teal, a failure red', () => {
  expect(stateWords(drop('a'), { kind: 'waiting', version: 3 })).toEqual({ text: 'Draft v3', tone: 'neutral' })
  expect(stateWords(drop('a'), { kind: 'uploading', percent: 40 })).toEqual({ text: 'Uploading 40%', tone: 'accent' })
  expect(stateWords(drop('a', { currentDeploy: null }))).toEqual({ text: 'Not published', tone: 'neutral' })
  expect(stateWords(drop('a'), { kind: 'failed' })?.tone).toBe('danger')
  expect(stateWords(drop('a'), { kind: 'unconfirmed' })?.tone).toBe('warning')
})
