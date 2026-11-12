import type { Deploy, Drop, Instance, Me } from '../api/types'

/** The instance every dashboard test starts from: the server's defaults, OAuth on. */
export const instance: Instance = {
  version: 't',
  baseURL: 'https://drop.example.com',
  types: ['site'],
  authProvider: 'oidc',
  baseDomain: 'drop.example.com',
  retention: { default: '30d', presets: ['1d', '7d', '30d'], maxCustom: '365d', allowForever: true },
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

export const me: Me = { id: 'A', email: 'alice@example.com', name: 'Alice Lund', admin: false, bio: '', avatarUrl: null, limits: { maxDrops: 100, maxLiveBytes: 2 ** 30 }, agent: { connected: false, clientName: null, hasReadComments: false } }
export const admin: Me = { ...me, id: 'ADMIN', email: 'admin@example.com', name: 'Ada Min', admin: true, limits: { maxDrops: null, maxLiveBytes: null } }
export const bob = { id: 'B', email: 'bob@example.com', name: 'Bob Berg' }

export const liveDeploy: Deploy = { id: 'D1', version: 4, status: 'live', fileCount: 12, totalBytes: 3_900_000, source: 'web', createdAt: '2026-09-07T10:00:00Z' }

/** drop builds one drop of the reader's, overridable field by field. */
export function drop(slug: string, over: Partial<Drop> = {}): Drop {
  return {
    slug,
    type: 'site',
    url: `https://${slug}.drop.example.com`,
    owner: { id: me.id, email: me.email, name: me.name },
    visibility: 'public',
    name: null,
    description: null,
    role: 'owner',
    social: { likes: 0, comments: 0, likedByMe: false, bookmarkedByMe: false, openChangeRequests: 0 },
    retention: '30d',
    expiresAt: new Date(Date.now() + 20 * 86400_000).toISOString(),
    currentDeploy: liveDeploy,
    waitingVersion: null,
    createdAt: '2026-09-01T10:00:00Z',
    updatedAt: new Date(Date.now() - 2 * 3600_000).toISOString(),
    ...over,
  }
}

/** theirs builds a colleague's drop. */
export function theirs(slug: string, over: Partial<Drop> = {}): Drop {
  return drop(slug, { owner: bob, role: null, ...over })
}

/** inHours is an ISO instant that many hours from now. */
export function inHours(h: number): string {
  return new Date(Date.now() + h * 3600_000).toISOString()
}
