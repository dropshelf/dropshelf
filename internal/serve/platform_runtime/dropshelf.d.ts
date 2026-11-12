// Types for dropshelf.js, for the dashboard's tests that import the module. Not served: the drop
// host embeds dropshelf.js alone.

export class DropshelfError extends Error {
  status: number
  title: string
  detail: string
  /** set by subscribe and sync: 'unauthenticated' when the credential is gone, 'refused' for 400, 403 or 404 */
  reason?: 'unauthenticated' | 'refused'
}

/** One condition: a field, an op (eq, ne, gt, gte, lt, lte, in) and a value. */
export type Where = [field: string, op: string, value: unknown]

export type Doc = { id: string; rev: number; createdBy: string; updatedBy: string; createdAt: string; updatedAt: string; [field: string]: unknown }

export type ListParams = { where?: Where[]; orderBy?: string; order?: 'asc' | 'desc'; limit?: number; after?: string; signal?: AbortSignal }

export type Page = { items: Doc[]; next: string | null }

export type Person = { name: string; picture?: string; avatarUrl: string | null }

export type Me = Person & { id: string; email: string; admin: boolean }

type Opts = { signal?: AbortSignal }

export interface Collection {
  create(data: object, opts?: Opts & { id?: string }): Promise<Doc>
  get(id: string, opts?: Opts): Promise<Doc>
  patch(id: string, merge: object, opts?: Opts): Promise<Doc>
  put(id: string, data: object, opts?: Opts): Promise<Doc>
  delete(id: string, opts?: Opts): Promise<null>
  list(params?: ListParams): Promise<Page>
  all(params?: ListParams): Promise<Doc[]>
  subscribe(opts?: SubscribeOptions): () => void
  sync(opts: SyncOptions): () => void
}

export type SubscribeOptions = {
  where?: Where[]
  onReady?: (seq: number) => void
  onChange?: (doc: Doc) => void
  onDelete?: (id: string) => void
  onReset?: () => void
  onError?: (err: unknown) => void
}

export type SyncOptions = {
  where?: Where[]
  orderBy?: string
  order?: 'asc' | 'desc'
  onChange: (items: Doc[]) => void
  onError?: (err: unknown) => void
}

/** A file a visitor uploaded. url is relative, so it works on the drop's host and its version hosts. */
export type DropshelfAsset = { id: string; url: string; name: string; type: string; size: number; createdBy: string; createdAt: string }

export type AssetPage = { items: DropshelfAsset[]; next: string | null }

export type AssetListParams = { createdBy?: string; limit?: number; after?: string; signal?: AbortSignal }

export interface AssetsApi {
  upload(file: Blob, opts?: Opts & { name?: string; onProgress?: (fraction: number) => void }): Promise<DropshelfAsset>
  list(params?: AssetListParams): Promise<AssetPage>
  all(params?: Omit<AssetListParams, 'limit' | 'after'>): Promise<DropshelfAsset[]>
  info(id: string, opts?: Opts): Promise<DropshelfAsset>
  delete(id: string, opts?: Opts): Promise<null>
  url(id: string): string
}

/** The drop's effective limits and usage; a capability the instance does not enable is absent. */
export type Limits = {
  db?: { maxBytes: number; usedBytes: number }
  assets?: { maxFileBytes: number; maxBytes: number; usedBytes: number }
}

/** A column of a query's answer, with the source's type name. */
export type QueryColumn = { name: string; type: string }

/** A named query's answer: columns and rows, with when it was read and how long it is cached. */
export type QueryResult = {
  columns: QueryColumn[]
  rows: unknown[][]
  fetchedAt: string
  cachedUntil: string
  /** The rows as objects keyed by column name. */
  objects(): Record<string, unknown>[]
}

/** A connector source the drop reads through its named queries. */
export interface Connection {
  run(name: string, params?: Record<string, string | number | boolean | null | undefined>, opts?: Opts): Promise<QueryResult>
}

declare const dropshelf: {
  me(opts?: Opts): Promise<Me>
  users(ids: string[]): Promise<Record<string, Person>>
  db: { collection(name: string): Collection }
  assets: AssetsApi
  limits(opts?: Opts): Promise<Limits>
  connect(source: string): Connection
}

export default dropshelf
