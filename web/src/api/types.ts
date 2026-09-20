// The shapes GET /api/v1/... answers with. Every field here is in api/openapi.yaml, which the server
// generates from its own route table, so this file is a transcription of the server's contract and
// not a place to invent fields.

export type User = { id: string; email: string; name: string; picture?: string; admin: boolean; bio: string; avatarUrl: string | null }
export type Owner = { id: string; email: string; name: string }
/**
 * Profile is a member as anyone may see them. picture is the identity provider's URL and avatarUrl
 * the uploaded one; the dashboard prefers the second, which is why avatarUrl is null rather than
 * absent when nothing has been uploaded: "absent" and "none uploaded" have to be one answer for that
 * choice to be made in one place.
 */
export type Profile = { id: string; email: string; name: string; picture?: string; avatarUrl: string | null; bio: string; siteCount: number; createdAt: string }
/**
 * Social is what a site says about reactions. likes and comments are everyone's and are the server's
 * to say, because two people can react at once; likedByMe and bookmarkedByMe are about the member who
 * asked. A bookmark appears in nobody else's answer, so this is the only place it is ever seen.
 */
export type Social = { likes: number; comments: number; likedByMe: boolean; bookmarkedByMe: boolean }
/** Comment is one remark on a site. body is text and nothing here interprets it. */
export type Comment = { id: string; author: Owner; body: string; createdAt: string }
export type Visibility = 'public' | 'private' | 'restricted'
export type DeployStatus = 'pending' | 'live' | 'ready' | 'superseded' | 'failed'
export type Deploy = { id: string; version: number; status: DeployStatus; fileCount: number; totalBytes: number; source: 'web' | 'api'; error?: string; createdAt: string; finishedAt?: string | null; site?: Site }
export type Site = { slug: string; url: string; owner: Owner; visibility: Visibility; social: Social; retention: string; expiresAt: string | null; currentDeploy: Deploy | null; createdAt: string; updatedAt: string }
/**
 * Version is one deploy as the site's history shows it. previewUrl is the server's own address for
 * looking at that version: an address of the version's own, v<n>--<slug> under the base domain,
 * where n is the deploy's version, so that the site's own address is never put into a preview and
 * always serves the live version. It is absent when the version cannot be previewed, which is
 * purged, pending or failed, and also when no such address can be built. It is never built here,
 * because only the server knows the base domain, which versions still have objects behind them, and
 * whether an address fits. The number in the address is the deploy's own version, which is what the
 * table prints, so the address on screen and the row it sits in name the same thing.
 */
export type Version = Deploy & { createdBy: Owner; purged: boolean; live: boolean; previewUrl?: string }
/** Viewer is one invitation on a restricted site. user is null until that address has logged in. */
export type Viewer = { email: string; user: Owner | null; addedAt: string }
export type Page<T> = { items: T[]; nextCursor?: string }
export type SlugAvailability = { available: boolean; reason?: 'taken' | 'reserved' | 'invalid'; suggestions?: string[] }
export type SitePatch = { retention?: string; slug?: string; visibility?: Visibility }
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
  deploy: { keepHistory: number }
  // The same caps the routes enforce, read from the same configuration, so a form can refuse what
  // the server would refuse before anyone waits for the refusal. Both comment and bio caps are in
  // bytes, not characters.
  social: { maxCommentBytes: number }
  profiles: { maxAvatarBytes: number; maxBioBytes: number }
}

/**
 * The three shape checks the deploy flow depends on. They exist because an answer that parses as JSON
 * is not yet an answer this flow can follow: a body of `{}` from an accepted upload used to resolve,
 * and the flow then read `status` off nothing and reported the type error as a deploy that failed,
 * which is a claim about the server made out of an answer nobody could read. Every other reader of
 * this API is a query whose failure is one message on one screen; these three answers are the ones
 * the flow steers by, so they are the three that are checked.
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
 *
 * `isSite` is the same rule applied to the one site answer a decision is read off, the lookup the
 * unconfirmed card reports. Its dependency is the owner's id, which is what says whether the site of
 * that name is the reader's, and it is the one read there that can throw: everything else on a site
 * is printed. So an owner with an id is required and nothing else is, and a body that has neither
 * becomes a lookup this browser could not read rather than a type error shown to the reader as the
 * reason a name could not be checked.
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

export function isSite(v: unknown): v is Site {
  const s = fields(v)
  if (s === null) return false
  const owner = fields(s.owner)
  return owner !== null && present(owner.id)
}
