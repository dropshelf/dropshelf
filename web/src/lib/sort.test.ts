import { expect, test } from 'vitest'
import type { Drop } from '../api/types'
import { direction, needRank, SORTS, sortDrops } from './sort'

const now = new Date('2026-09-07T12:00:00Z')
const at = (h: number) => new Date(now.getTime() + h * 3600_000).toISOString()

function drop(slug: string, over: Partial<Drop> = {}): Drop {
  return {
    slug,
    type: 'site',
    url: `https://${slug}.drop.example.com`,
    owner: { id: 'A', email: 'a@example.com', name: 'Alice' },
    visibility: 'public',
    name: null,
    description: null,
    role: 'owner',
    social: { likes: 0, comments: 0, likedByMe: false, bookmarkedByMe: false, openChangeRequests: 0 },
    retention: '30d',
    expiresAt: at(24 * 20),
    currentDeploy: { id: 'D', version: 1, status: 'live', fileCount: 1, totalBytes: 1, source: 'web', createdAt: at(-1) },
    waitingVersion: null,
    createdAt: at(-48),
    updatedAt: at(-1),
    ...over,
  }
}

const unpublished = drop('zeta', { currentDeploy: null, updatedAt: at(-3) })
const expiring = drop('beta', { expiresAt: at(24 * 2), updatedAt: at(-2) })
const healthy = drop('alpha', { updatedAt: at(-10) })
const theirs = drop('gamma', { owner: { id: 'B', email: 'b@example.com', name: 'Bob' }, role: null, updatedAt: at(-0.5), expiresAt: at(24) })
const all = [healthy, theirs, unpublished, expiring]

test('needRank puts a drop whose Status says something first: the reader\'s draft anywhere, their unpublished and expiring', () => {
  expect(needRank(unpublished, 'A', now)).toBe(0)
  expect(needRank(expiring, 'A', now)).toBe(0)
  expect(needRank(drop('d', { waitingVersion: { id: 'W', version: 2 } }), 'A', now)).toBe(0)
  expect(needRank({ ...theirs, waitingVersion: { id: 'W', version: 2 } }, 'A', now)).toBe(0)
  expect(needRank(healthy, 'A', now)).toBe(1)
  // A colleague's drop running out says nothing to the reader.
  expect(needRank(theirs, 'A', now)).toBe(1)
})

test('direction says how the list is ordered, so the header draws the right arrow', () => {
  expect(direction('updated', false)).toBe('descending')
  expect(direction('likes', false)).toBe('descending')
  expect(direction('name', false)).toBe('ascending')
  expect(direction('expires', false)).toBe('ascending')
  expect(direction('updated', true)).toBe('ascending')
  expect(direction('name', true)).toBe('descending')
})

test('the sort orders are the four the menu offers', () => {
  expect(SORTS.map((s) => s.label)).toEqual(['Recently updated', 'Name A-Z', 'Expiring soon', 'Most liked'])
})

test('sortDrops orders by each key and leaves the input alone', () => {
  expect(sortDrops(all, 'updated', 'A', now).map((d) => d.slug)).toEqual(['gamma', 'beta', 'zeta', 'alpha'])
  expect(sortDrops(all, 'name', 'A', now).map((d) => d.slug)).toEqual(['alpha', 'beta', 'gamma', 'zeta'])
  expect(sortDrops([healthy, drop('pinned', { expiresAt: null, retention: 'forever' }), expiring], 'expires', 'A', now).map((d) => d.slug)).toEqual(['beta', 'alpha', 'pinned'])
  // A status first, the soonest end first within it: beta ends in 2 days, zeta in 20; then gamma (1 day), alpha.
  expect(sortDrops(all, 'attention', 'A', now).map((d) => d.slug)).toEqual(['beta', 'zeta', 'gamma', 'alpha'])
  // Name sorts by what the column shows, the drop's name before its slug.
  expect(sortDrops([drop('aaa', { name: 'Zoo' }), drop('zzz', { name: 'Apple' })], 'name', 'A', now).map((d) => d.slug)).toEqual(['zzz', 'aaa'])
  expect(sortDrops(all, 'name', 'A', now, true).map((d) => d.slug)).toEqual(['zeta', 'gamma', 'beta', 'alpha'])
  expect(all.map((d) => d.slug)).toEqual(['alpha', 'gamma', 'zeta', 'beta'])
})
