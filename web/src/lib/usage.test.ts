import { expect, test } from 'vitest'
import type { Drop, Instance, Me } from '../api/types'
import { dropsShort, dropsWords, limitLines, meterOf, storageShort, storageWords, usageOf, usageWords } from './usage'

const instance: Instance = {
  version: 't',
  baseURL: 'https://drop.example.com',
  types: ['site'],
  authProvider: 'oidc',
  baseDomain: 'drop.example.com',
  retention: { default: '30d', presets: ['1d', '7d', '30d', '90d'], maxCustom: '365d', allowForever: true },
  limits: { maxZipBytes: 100 * 2 ** 20, maxFiles: 5000, maxFileBytes: 25 * 2 ** 20, maxTotalBytes: 500 * 2 ** 20, maxDropsPerUser: 100, maxLiveBytesPerUser: 2 ** 30 },
  tokens: { defaultTTL: '90d', maxTTL: '365d' },
  deploy: { keepHistory: 5, keepDrafts: 5 },
  visibility: { allowPrivate: true },
  social: { maxCommentBytes: 4096 },
  profiles: { maxAvatarBytes: 2097152, maxBioBytes: 1024 },
  platform: { connectors: { enabled: false }, db: { enabled: false }, assets: { enabled: false } },
  mcp: { url: 'https://drop.example.com/mcp', oauth: true },
  features: ['connectors'],
}
const me: Me = { id: 'A', email: 'a@example.com', name: 'Alice', admin: false, bio: '', avatarUrl: null, limits: { maxDrops: 100, maxLiveBytes: 2 ** 30 }, agent: { connected: false, clientName: null, hasReadComments: false } }
const live = (slug: string, totalBytes: number): Drop => ({ name: null, description: null,
  slug,
  type: 'site',
  url: `https://${slug}.drop.example.com`,
  owner: { id: 'A', email: 'a@example.com', name: 'Alice' },
  visibility: 'public',
  role: 'owner',
  social: { likes: 0, comments: 0, likedByMe: false, bookmarkedByMe: false, openChangeRequests: 0 },
  retention: '30d',
  expiresAt: null,
  currentDeploy: { id: 'D', version: 1, status: 'live', fileCount: 1, totalBytes, source: 'web', createdAt: '' },
  waitingVersion: null,
  createdAt: '',
  updatedAt: '',
})

test('meter levels: none, ok, warning at 80%, danger at 95%', () => {
  expect(meterOf(5, null)).toEqual({ used: 5, limit: null, level: 'none' })
  expect(meterOf(5, 0)).toEqual({ used: 5, limit: null, level: 'none' })
  expect(meterOf(11, 100).level).toBe('ok')
  expect(meterOf(79, 100).level).toBe('ok')
  expect(meterOf(80, 100).level).toBe('warning')
  expect(meterOf(94, 100).level).toBe('warning')
  expect(meterOf(95, 100).level).toBe('danger')
  expect(meterOf(100, 100).level).toBe('danger')
  expect(meterOf(101, 100).level).toBe('danger')
})

test('usage reads the own listing and the instance limits, and admins have no limit', () => {
  const drops = [live('a', 50e6), live('b', 49e6), { ...live('c', 1), currentDeploy: null }]
  const u = usageOf(drops, me)
  expect(u.drops).toEqual({ used: 3, limit: 100, level: 'ok' })
  expect(u.storage).toEqual({ used: 99e6, limit: 2 ** 30, level: 'ok' })
  expect(usageWords(u)).toBe('3 of 100 drops · 94.4 MB of 1 GB storage')
  expect(dropsWords(u.drops)).toBe('3 of 100 drops')
  expect(storageWords(u.storage)).toBe('94.4 MB of 1 GB storage')
  expect(dropsShort(u.drops)).toBe('3 of 100')
  expect(storageShort(u.storage)).toBe('94.4 MB of 1 GB')
  // Over the limit reads as over, in the same base as the limit.
  expect(storageShort(meterOf(1.1e9, 2 ** 30))).toBe('1 GB of 1 GB')
  expect(meterOf(1.1e9, 2 ** 30).level).toBe('danger')
  // Just under the limit never reads as over it: decimal rounding said "1.1 GB of 1 GB" beside a ring that was not full.
  expect(storageShort(meterOf(1.06e9, 2 ** 30))).toBe('1010.9 MB of 1 GB')
  // 98.7% full is red: v2 turns a ring red from 95%.
  expect(meterOf(1.06e9, 2 ** 30).level).toBe('danger')

  const admin = usageOf(drops, { ...me, admin: true })
  expect(admin.drops.limit).toBeNull()
  expect(usageWords(admin)).toBe('3 drops · no limit · 99 MB storage · no limit')
  expect(dropsShort(admin.drops)).toBe('3 · no limit')
  expect(storageShort(admin.storage)).toBe('99 MB · no limit')
})

test('limitLines prints the configured numbers in the design words', () => {
  expect(limitLines(instance)).toEqual(['100 MB zipped · 500 MB unpacked', '5,000 files · 25 MB per file', 'Last 5 published versions and 5 drafts kept · only the published one counts toward storage'])
  expect(limitLines({ ...instance, deploy: { keepHistory: 0, keepDrafts: 5 } })[2]).toBe('The published version and 5 drafts kept · only the published one counts toward storage')
  expect(limitLines({ ...instance, deploy: { keepHistory: 1, keepDrafts: 0 } })[2]).toBe('Last 1 published version kept · only the published one counts toward storage')
  expect(limitLines({ ...instance, deploy: { keepHistory: 0, keepDrafts: 0 } })[2]).toBe('Only the published version is kept · it is what counts toward storage')
})

// The rings read the member's own limits from the me answer (design 2026-10-18 section 5): the
// number that applies to them, or null for no limit.
test('usageOf reads the limits on the me answer', () => {
  const drops = [live('a', 1000), live('b', 2000)]
  const own = usageOf(drops, { ...me, limits: { maxDrops: 3, maxLiveBytes: 4000 } })
  expect(own.drops).toMatchObject({ used: 2, limit: 3 })
  expect(own.storage).toMatchObject({ used: 3000, limit: 4000 })
  const free = usageOf(drops, { ...me, limits: { maxDrops: null, maxLiveBytes: null } })
  expect(free.drops.limit).toBeNull()
  expect(free.storage.limit).toBeNull()
})
