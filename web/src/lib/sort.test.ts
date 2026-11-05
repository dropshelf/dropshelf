import { expect, test } from 'vitest'
import type { Drop } from '../api/types'
import { needRank, SORTS, sortDrops } from './sort'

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

test('needRank puts the unpublished first, then the expiring, then the rest, then colleagues', () => {
  expect(needRank(unpublished, 'A', now)).toBe(0)
  expect(needRank(expiring, 'A', now)).toBe(1)
  expect(needRank(healthy, 'A', now)).toBe(2)
  expect(needRank(theirs, 'A', now)).toBe(3)
})

test('the sort orders are the four the menu offers', () => {
  expect(SORTS.map((s) => s.label)).toEqual(['Updated', 'Name', 'Expires', 'Likes', 'Needs attention first'])
})

test('sortDrops orders by each key and leaves the input alone', () => {
  expect(sortDrops(all, 'updated', 'A', now).map((d) => d.slug)).toEqual(['gamma', 'beta', 'zeta', 'alpha'])
  expect(sortDrops(all, 'name', 'A', now).map((d) => d.slug)).toEqual(['alpha', 'beta', 'gamma', 'zeta'])
  expect(sortDrops([healthy, drop('pinned', { expiresAt: null, retention: 'forever' }), expiring], 'expires', 'A', now).map((d) => d.slug)).toEqual(['beta', 'alpha', 'pinned'])
  expect(sortDrops(all, 'attention', 'A', now).map((d) => d.slug)).toEqual(['zeta', 'beta', 'alpha', 'gamma'])
  expect(sortDrops(all, 'name', 'A', now, true).map((d) => d.slug)).toEqual(['zeta', 'gamma', 'beta', 'alpha'])
  expect(all.map((d) => d.slug)).toEqual(['alpha', 'gamma', 'zeta', 'beta'])
})
