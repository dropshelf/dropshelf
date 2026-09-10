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

/**
 * The two shape checks the deploy flow depends on. They exist because an answer that parses as JSON
 * is not yet an answer this flow can follow: a body of `{}` from an accepted upload used to resolve,
 * and the flow then read `status` off nothing and reported the type error as a deploy that failed,
 * which is a claim about the server made out of an answer nobody could read. Every other reader of
 * this API is a query whose failure is one message on one screen; these two answers are the ones the
 * flow steers by, so they are the two that are checked.
 *
 * Each checks what the flow steers by and nothing else, because a check stricter than the dependency
 * would throw away an acceptance over a field this dashboard only prints. So the deploy's id, which
 * is the poll's address, and its status, which the flow branches on, are required, and the site has
 * to be there to be carried, but its own fields are not: a site with no address is one blank link on
 * one card, where discarding the id of a deploy the server has accepted would leave a live deploy
 * nobody can follow.
 *
 * `status` is checked for being a non-empty string rather than for being one of the four above, on
 * purpose: a status this dashboard has never heard of is still the server saying something about the
 * deploy, and the flow deliberately ends on it rather than polling for a pending it will never see.
 * A missing status is not that.
 */
function present(v: unknown): v is string {
  return typeof v === 'string' && v !== ''
}

function fields(v: unknown): Record<string, unknown> | null {
  return typeof v === 'object' && v !== null ? (v as Record<string, unknown>) : null
}

export function isDeploy(v: unknown): v is Deploy {
  const d = fields(v)
  return d !== null && present(d.id) && present(d.status)
}

export function isDeployAccepted(v: unknown): v is DeployAccepted {
  const a = fields(v)
  return a !== null && isDeploy(a.deploy) && fields(a.site) !== null
}
