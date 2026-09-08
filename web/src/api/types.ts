// The shapes GET /api/v1/... answers with. Every field here is in api/openapi.yaml, which the server
// generates from its own route table, so this file is a transcription of the server's contract and
// not a place to invent fields.

export type User = { id: string; email: string; name: string; picture?: string; admin: boolean }
export type Owner = { id: string; email: string; name: string }
export type DeployStatus = 'pending' | 'live' | 'superseded' | 'failed'
export type Deploy = { id: string; status: DeployStatus; fileCount: number; totalBytes: number; source: 'web' | 'api'; error?: string; createdAt: string; finishedAt?: string | null; site?: Site }
export type Site = { slug: string; url: string; owner: Owner; retention: string; expiresAt: string | null; currentDeploy: Deploy | null; createdAt: string; updatedAt: string }
export type Page<T> = { items: T[]; nextCursor?: string }
export type SlugAvailability = { available: boolean; reason?: 'taken' | 'reserved' | 'invalid' }
export type Token = { id: string; name: string; prefix: string; createdAt: string; lastUsedAt: string | null; expiresAt: string }
export type NewToken = Token & { token: string }
export type DeployAccepted = { deploy: Deploy; site: Site }
export type Problem = { type: string; title: string; status: number; detail?: string; instance?: string }
export type Instance = {
  version: string
  authProvider: 'none' | 'oidc'
  baseDomain: string
  retention: { default: string; presets: string[]; maxCustom: string; allowPinned: boolean }
  limits: { maxZipBytes: number; maxFiles: number; maxFileBytes: number; maxTotalBytes: number; maxSitesPerUser: number }
  tokens: { defaultTTL: string; maxTTL: string }
}
