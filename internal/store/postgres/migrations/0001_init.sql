-- The whole schema, as one migration. Nothing had been deployed when the development history was
-- folded into this file. Once a release has run against a real database this file is frozen: every
-- later change is a new numbered file, and no applied file is edited again.

CREATE TABLE users (
  id                   TEXT PRIMARY KEY,
  email                TEXT NOT NULL UNIQUE,
  name                 TEXT NOT NULL DEFAULT '',
  picture              TEXT NOT NULL DEFAULT '',
  is_admin             BOOLEAN NOT NULL DEFAULT FALSE,
  disabled_at          TIMESTAMPTZ,
  created_at           TIMESTAMPTZ NOT NULL,
  last_login_at        TIMESTAMPTZ NOT NULL,
  -- The profile a member writes for themselves (design 2026-09-14 section 9). Outside the columns a
  -- login rewrites, so a login and an edit cannot revert each other. avatar_hash is the hex SHA-256
  -- of the stored image and doubles as its cache key; null means no upload.
  bio                  TEXT NOT NULL DEFAULT '',
  avatar_hash          TEXT,
  avatar_type          TEXT NOT NULL DEFAULT '',
  -- A session or visitor cookie issued before this instant is refused: logout sets it, and so does
  -- disabling a user (site database design, section 3.2). NULL is a member who never signed out.
  sessions_valid_after TIMESTAMPTZ NULL,
  -- When a member's agent first read comments over MCP: the viewer's hint stops pointing at the agent
  -- once it has (design 2026-10-24 section 5.4).
  agent_read_comments_at TIMESTAMPTZ,
  -- The groups the identity provider named at the last sign-in, when the sign-in reads them. A login
  -- replaces them; nothing else writes them.
  groups               TEXT[] NOT NULL DEFAULT '{}'
);
-- The mechanism that keeps one address to one row is store.CanonicalEmail, which every write and
-- lookup applies, so lower(email) is the identity on every stored value. This index is the belt to
-- those braces: a row written outside those methods still cannot duplicate an address that differs
-- only in case. The byte-exact UNIQUE above is the constraint that actually fires on a duplicate.
CREATE UNIQUE INDEX users_email_lower ON users (lower(email));

CREATE TABLE user_identities (
  subject       TEXT PRIMARY KEY,
  user_id       TEXT NOT NULL REFERENCES users(id),
  created_at    TIMESTAMPTZ NOT NULL,
  last_login_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX user_identities_user ON user_identities(user_id);

CREATE TABLE drops (
  id                TEXT PRIMARY KEY,
  slug              TEXT NOT NULL,
  -- One of store.Types, fixed when the drop is created (design 2026-10-02 section 4.1). There is no
  -- default: a code path that forgets the type fails here rather than creating a site.
  type              TEXT NOT NULL CHECK (type IN ('site')),
  owner_id          TEXT NOT NULL REFERENCES users(id),
  current_deploy_id TEXT,
  retention_days    INTEGER,
  expires_at        TIMESTAMPTZ,
  created_at        TIMESTAMPTZ NOT NULL,
  updated_at        TIMESTAMPTZ NOT NULL,
  deleted_at        TIMESTAMPTZ,
  deleted_reason    TEXT,
  lease_until       TIMESTAMPTZ,
  -- public or restricted (design 2026-10-04 section 4), or private: the owner's and admins' alone,
  -- where the people on the list keep their rows and no access (design 2026-10-18 section 4).
  visibility        TEXT NOT NULL DEFAULT 'public' CHECK (visibility IN ('public','restricted','private')),
  -- The drop's name and description (design 2026-10-18 section 2). NULL is "never set", which the
  -- page's title and description fill at the next version going live; an empty string is a person's
  -- "none", which the fill leaves alone. The API answers both as null.
  name              TEXT,
  description       TEXT,
  -- The next number a top-level comment takes (design 2026-11-14 section 1.1), in the statement that
  -- writes the comment, so a deleted comment's number is never handed out again (MAX + 1 would reuse it).
  next_comment_number INT NOT NULL DEFAULT 1
);
CREATE UNIQUE INDEX drops_slug_live ON drops(slug) WHERE deleted_at IS NULL;
CREATE INDEX drops_expires ON drops(expires_at) WHERE deleted_at IS NULL;
CREATE INDEX drops_deleted ON drops(deleted_at) WHERE deleted_at IS NOT NULL;
CREATE INDEX drops_owner ON drops(owner_id);
CREATE INDEX drops_updated ON drops(updated_at, id);

CREATE TABLE deploys (
  id             TEXT PRIMARY KEY,
  drop_id        TEXT NOT NULL REFERENCES drops(id),
  status         TEXT NOT NULL,
  file_count     INTEGER NOT NULL DEFAULT 0,
  total_bytes    BIGINT NOT NULL DEFAULT 0,
  source         TEXT NOT NULL,
  created_by     TEXT NOT NULL REFERENCES users(id),
  error          TEXT,
  created_at     TIMESTAMPTZ NOT NULL,
  finished_at    TIMESTAMPTZ,
  superseded_at  TIMESTAMPTZ,
  purged_at      TIMESTAMPTZ,
  lease_until    TIMESTAMPTZ,
  -- When the reaper started deleting this deploy's objects. Written before the first delete, once,
  -- and never cleared, so a pass that dies between its deletes and purged_at leaves a row nothing
  -- will publish: without it a lapsed lease was all that stood between a half-emptied prefix and a
  -- drop serving it. purged_at still says the deletes finished; a row with this set and purged_at
  -- null is claimed again and its deletes repeated.
  purging_at     TIMESTAMPTZ,
  -- The deploy's number within its drop, counting from 1, which a preview address names:
  -- v7--blog.<baseDomain>. The insert path always supplies it.
  version        INTEGER NOT NULL DEFAULT 0,
  -- What a pending upload holds against its owner's byte quota while it runs: the declared total of
  -- an upload that will publish, 0 for a draft. Read only while the row is pending.
  reserved_bytes BIGINT NOT NULL DEFAULT 0,
  -- note is one line on what the version changes (design 2026-11-11 section 6.10).
  note           TEXT NOT NULL DEFAULT '',
  -- base_id is the version this one was built on; the published version under it is found by
  -- following base_id (design 2026-11-11 section 6.2). held_by is the live version that kept a
  -- version asked to go live as a draft (section 6.3).
  base_id        TEXT REFERENCES deploys(id),
  held_by        TEXT,
  -- plan is a planned version's description (design 2026-11-11 section 6.3): its target file list,
  -- what it still needs sent, and where each unsent file is copied from. publish_wanted is whether
  -- it asked to go live when committed.
  plan           JSONB,
  publish_wanted BOOLEAN NOT NULL DEFAULT FALSE,
  -- A pending deploy holds its drop's single pending slot and is reclaimable only through a lapsed
  -- lease, so a pending row with no lease would block the drop forever.
  CHECK (status <> 'pending' OR lease_until IS NOT NULL)
);
CREATE UNIQUE INDEX deploys_one_pending ON deploys(drop_id) WHERE status = 'pending';
CREATE INDEX deploys_status_lease ON deploys(status, lease_until);
CREATE INDEX deploys_drop ON deploys(drop_id, created_at);
-- The guarantee, not the serialisation: deploys_one_pending already allows one pending deploy per
-- drop, so this fires only if that property is ever broken. A planned row has no number yet (0).
CREATE UNIQUE INDEX deploys_drop_version ON deploys(drop_id, version) WHERE version > 0;
-- base_id references deploys, so a deleted row looks for rows built on it.
CREATE INDEX deploys_base ON deploys(base_id) WHERE base_id IS NOT NULL;

-- One OAuth sign-in by one member in one MCP client (design 2026-10-03). The id is the authorization
-- code's jti, so the primary key is what makes a code single-use. The current refresh token is held
-- twice: hashed, for the lookup, and sealed with the session secrets, for answering the same client
-- refreshing from several processes at once (design section 5.6).
CREATE TABLE oauth_grants (
  id                TEXT PRIMARY KEY,
  user_id           TEXT NOT NULL REFERENCES users(id),
  client_id         TEXT NOT NULL,
  client_name       TEXT NOT NULL,
  refresh_hash      TEXT NOT NULL UNIQUE,
  refresh_sealed    TEXT NOT NULL,
  prev_refresh_hash TEXT UNIQUE,
  rotated_at        TIMESTAMPTZ,
  idle_expires_at   TIMESTAMPTZ NOT NULL,
  expires_at        TIMESTAMPTZ NOT NULL,
  created_at        TIMESTAMPTZ NOT NULL,
  -- kind is mcp for an agent's sign-in and cli for the dropshelf CLI's (design 2026-11-11 section
  -- 7.2); only an agent's counts as an agent connection.
  kind              TEXT NOT NULL DEFAULT 'mcp'
);
CREATE INDEX oauth_grants_user ON oauth_grants(user_id, created_at);
CREATE INDEX oauth_grants_expiry ON oauth_grants(LEAST(idle_expires_at, expires_at));

-- Every authorization code that has been exchanged, by the jti it carries, until the code itself
-- expires. The grant a code made has the same id, but a grant can be deleted (a replay revokes it, a
-- member revokes it in the dashboard) while the code is still inside its lifetime, and the code must
-- stay spent after that. This row is what keeps it spent.
CREATE TABLE oauth_codes (
  jti        TEXT PRIMARY KEY,
  expires_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX oauth_codes_expiry ON oauth_codes(expires_at);

-- A token with a grant_id is an OAuth access token; one without is a personal access token made in
-- the dashboard. Deleting the grant deletes its access tokens.
CREATE TABLE api_tokens (
  id           TEXT PRIMARY KEY,
  user_id      TEXT NOT NULL REFERENCES users(id),
  name         TEXT NOT NULL,
  token_hash   TEXT NOT NULL UNIQUE,
  prefix       TEXT NOT NULL,
  expires_at   TIMESTAMPTZ NOT NULL,
  last_used_at TIMESTAMPTZ,
  created_at   TIMESTAMPTZ NOT NULL,
  grant_id     TEXT REFERENCES oauth_grants(id) ON DELETE CASCADE
);
CREATE INDEX api_tokens_user ON api_tokens(user_id, created_at);
CREATE INDEX api_tokens_grant ON api_tokens(grant_id) WHERE grant_id IS NOT NULL;

-- Upload tickets (design 2026-10-03, uploads): a short-lived, single-use capability to upload one zip
-- to one drop as a draft, so an agent with a shell can send a site's bytes with curl instead of
-- writing them into an MCP tool call. Only the secret's hash is kept. used_at is set by the one
-- statement that redeems a ticket, which is what makes it single-use. drop_id is the drop a ticket
-- for an existing drop is bound to, so a drop deleted or renamed in between is not mistaken for
-- another one holding the name; it is NULL for a ticket that creates its drop.
CREATE TABLE upload_tickets (
  id          TEXT PRIMARY KEY,
  user_id     TEXT NOT NULL REFERENCES users(id),
  token_hash  TEXT NOT NULL UNIQUE,
  slug        TEXT NOT NULL,
  drop_id     TEXT REFERENCES drops(id) ON DELETE CASCADE,
  -- type, base_id and note are what the upload the ticket admits is made with (design 2026-11-11
  -- section 6.9): the drop type for a new drop, the version an existing drop's upload is built on.
  type        TEXT NOT NULL DEFAULT 'site',
  base_id     TEXT,
  note        TEXT NOT NULL DEFAULT '',
  retention   TEXT NOT NULL,
  visibility  TEXT NOT NULL,
  source      TEXT NOT NULL,
  expires_at  TIMESTAMPTZ NOT NULL,
  used_at     TIMESTAMPTZ,
  created_at  TIMESTAMPTZ NOT NULL
);
CREATE INDEX upload_tickets_expiry ON upload_tickets(expires_at);
-- For the cascade when a drop row is deleted.
CREATE INDEX upload_tickets_drop ON upload_tickets(drop_id) WHERE drop_id IS NOT NULL;

-- Browser links (design 2026-11-29): a short-lived, single-use code that signs one browser in to one
-- drop, so an agent can look at the page it built. Only the code's hash is kept, and used_at is set by
-- the one statement that opens a link. A link goes with its drop, and while unopened with the
-- credential that asked for it: a personal token (token_id) or an OAuth sign-in (grant_id), never an
-- OAuth access token, which every refresh replaces.
CREATE TABLE browser_links (
  id         TEXT PRIMARY KEY,
  user_id    TEXT NOT NULL REFERENCES users(id),
  code_hash  TEXT NOT NULL UNIQUE,
  drop_id    TEXT NOT NULL REFERENCES drops(id) ON DELETE CASCADE,
  version    INTEGER,
  path       TEXT NOT NULL DEFAULT '/',
  token_id   TEXT REFERENCES api_tokens(id) ON DELETE CASCADE,
  grant_id   TEXT REFERENCES oauth_grants(id) ON DELETE CASCADE,
  expires_at TIMESTAMPTZ NOT NULL,
  used_at    TIMESTAMPTZ,
  created_at TIMESTAMPTZ NOT NULL,
  CHECK (token_id IS NULL OR grant_id IS NULL)
);
CREATE INDEX browser_links_expiry ON browser_links(expires_at);
-- For the cascades when a drop row, a token or a sign-in is deleted.
CREATE INDEX browser_links_drop ON browser_links(drop_id);
CREATE INDEX browser_links_token ON browser_links(token_id) WHERE token_id IS NOT NULL;
CREATE INDEX browser_links_grant ON browser_links(grant_id) WHERE grant_id IS NOT NULL;

-- A member's own values of limits.maxDropsPerUser and limits.maxLiveBytesPerUser (design 2026-09-25
-- section 6.3). NULL means the instance default; 0 means unlimited, as the keys read.
CREATE TABLE user_quotas (
  user_id        TEXT PRIMARY KEY REFERENCES users(id),
  max_drops      INTEGER,
  max_live_bytes BIGINT
);

-- One row per drop per invited address (design 2026-09-14 section 5.2, roles from design 2026-10-04
-- section 6). email is the canonical form and the invitation key; user_id is filled when the address
-- already has a user, or at that user's next login, and access is decided by user_id alone. A grant
-- counts on every visibility: a viewer grant opens a restricted drop, an editor grant also lets its
-- holder deploy and manage the drop's data.
CREATE TABLE drop_grants (
  drop_id  TEXT NOT NULL REFERENCES drops(id),
  email    TEXT NOT NULL,
  user_id  TEXT REFERENCES users(id),
  role     TEXT NOT NULL DEFAULT 'viewer' CHECK (role IN ('viewer','editor')),
  added_by TEXT NOT NULL REFERENCES users(id),
  added_at TIMESTAMPTZ NOT NULL,
  PRIMARY KEY (drop_id, email)
);
CREATE INDEX drop_grants_user ON drop_grants(user_id);
CREATE INDEX drop_grants_email ON drop_grants(email);

-- Likes and bookmarks are one row per member per drop, idempotent by their primary key. Comments
-- are one row each and are hard-deleted (design 2026-09-14 D27): nothing in the bucket and nothing
-- cached depends on them, so a soft delete would only slow the author's own delete down.
CREATE TABLE drop_likes (
  drop_id    TEXT NOT NULL REFERENCES drops(id),
  user_id    TEXT NOT NULL REFERENCES users(id),
  created_at TIMESTAMPTZ NOT NULL,
  PRIMARY KEY (drop_id, user_id)
);
CREATE TABLE drop_bookmarks (
  drop_id    TEXT NOT NULL REFERENCES drops(id),
  user_id    TEXT NOT NULL REFERENCES users(id),
  created_at TIMESTAMPTZ NOT NULL,
  PRIMARY KEY (drop_id, user_id)
);
CREATE INDEX drop_bookmarks_user ON drop_bookmarks(user_id, created_at);
CREATE TABLE drop_comments (
  id               TEXT PRIMARY KEY,
  drop_id          TEXT NOT NULL REFERENCES drops(id),
  user_id          TEXT NOT NULL REFERENCES users(id),
  body             TEXT NOT NULL,
  created_at       TIMESTAMPTZ NOT NULL,
  -- A comment may answer one top-level comment (design 2026-10-18 section 3). The cascade takes a
  -- comment's replies with it.
  parent_id        TEXT REFERENCES drop_comments(id) ON DELETE CASCADE,
  -- The version and the agent client a comment was written with, and who resolved it, when and on
  -- which live version (design 2026-10-24 section 5.1). Only a top-level comment is resolved;
  -- resolving one resolves its thread. resolved_version may be null on a resolved comment, since a
  -- drop whose only version is a draft has no live version to name.
  version          INT,
  via              TEXT,
  resolved_at      TIMESTAMPTZ,
  resolved_by      TEXT REFERENCES users(id),
  resolved_version INT,
  -- A pinned comment's anchor, stored as the pin script wrote it (design 2026-10-24 section 5.2). Only
  -- a top-level comment is pinned.
  anchor           JSONB,
  -- Every top-level comment's number, unique per drop and never reused; a pin shows it (design
  -- 2026-11-14 section 1.1). A reply has none.
  number           INT,
  -- A change request asks for something to be fixed; anything else is conversation (design 2026-10-24
  -- section 15). Set when the comment is written; its author may switch it by editing. Only a change
  -- request is resolved.
  change_request   BOOLEAN NOT NULL DEFAULT FALSE,
  -- The members a comment tags, in the order given (design 2026-10-24 section 17).
  mentions         TEXT[] NOT NULL DEFAULT '{}' CHECK (cardinality(mentions) <= 10),
  -- When the author last changed the body, the mentions or the change request mark; null on a
  -- comment never edited. No earlier text is kept.
  edited_at        TIMESTAMPTZ,
  CONSTRAINT drop_comments_reply_unresolved CHECK (parent_id IS NULL OR resolved_at IS NULL),
  CONSTRAINT drop_comments_resolved_by CHECK ((resolved_at IS NULL) = (resolved_by IS NULL)),
  CONSTRAINT drop_comments_number_unique UNIQUE (drop_id, number),
  CONSTRAINT drop_comments_reply_unpinned CHECK (parent_id IS NULL OR anchor IS NULL),
  CONSTRAINT drop_comments_numbered CHECK ((parent_id IS NULL) = (number IS NOT NULL)),
  CONSTRAINT drop_comments_reply_no_change_request CHECK (parent_id IS NULL OR NOT change_request),
  CONSTRAINT drop_comments_resolved_change_request CHECK (resolved_at IS NULL OR change_request)
);
CREATE INDEX drop_comments_drop ON drop_comments(drop_id, created_at);
-- The one query that loads a page's replies.
CREATE INDEX drop_comments_parent ON drop_comments(parent_id, created_at, id);
-- Emoji reactions on comments and replies, one row per comment, person and emoji (design 2026-11-09).
-- emoji is a name from the API's fixed list ("thumbsup"), not the character. The cascade takes a
-- comment's reactions with it, and a reply's with its parent.
CREATE TABLE drop_comment_reactions (
  comment_id TEXT NOT NULL REFERENCES drop_comments(id) ON DELETE CASCADE,
  user_id    TEXT NOT NULL REFERENCES users(id),
  emoji      TEXT NOT NULL,
  created_at TIMESTAMPTZ NOT NULL,
  PRIMARY KEY (comment_id, user_id, emoji)
);

-- Notifications for comments (design 2026-10-24 sections 4.3 and 5.1): one row per member and event,
-- with repeats from one actor grouped into the newest unread row through count. Rows go with their
-- drop and their comment, so a list never names something that is gone. A line about access to a
-- drop (design 2026-12-06), someone asking for it or someone being added, names the drop and the
-- person and no comment.
CREATE TABLE notifications (
  id         TEXT PRIMARY KEY,
  user_id    TEXT NOT NULL REFERENCES users(id),
  -- The kinds are the application's to name; a query kind starts with query_ and names a query, and
  -- an access kind starts with access_ and names neither a query nor a comment.
  kind       TEXT NOT NULL CHECK (kind ~ '^[a-z][a-z_]*$'),
  drop_id    TEXT NOT NULL REFERENCES drops(id) ON DELETE CASCADE,
  comment_id TEXT REFERENCES drop_comments(id) ON DELETE CASCADE,
  source_id  TEXT REFERENCES drop_comments(id) ON DELETE CASCADE,
  actor_id   TEXT NOT NULL REFERENCES users(id),
  count      INT NOT NULL DEFAULT 1,
  excerpt    TEXT NOT NULL DEFAULT '',
  -- The query a query kind names (connectors design 2026-10-26 section 8.6). Not source_id, which
  -- the comment kinds already use for the comment that caused the line.
  query_source_id TEXT,
  query_hash      TEXT,
  query_name      TEXT,
  created_at TIMESTAMPTZ NOT NULL,
  read_at    TIMESTAMPTZ,
  CHECK (CASE WHEN kind LIKE 'query\_%'
              THEN comment_id IS NULL AND query_source_id IS NOT NULL AND query_hash IS NOT NULL AND query_name IS NOT NULL
              WHEN kind LIKE 'access\_%'
              THEN comment_id IS NULL AND source_id IS NULL AND query_source_id IS NULL AND query_hash IS NULL AND query_name IS NULL
              ELSE comment_id IS NOT NULL AND query_source_id IS NULL AND query_hash IS NULL AND query_name IS NULL END)
);
CREATE INDEX notifications_user ON notifications(user_id, read_at, created_at DESC);
CREATE INDEX notifications_drop ON notifications(drop_id);
CREATE INDEX notifications_comment ON notifications(comment_id);
CREATE INDEX notifications_source ON notifications(source_id);
CREATE INDEX notifications_read ON notifications(read_at) WHERE read_at IS NOT NULL;
-- One unread ask per person, owner and drop (design 2026-12-06, Repeats): two asks that race each
-- other cannot both land.
CREATE UNIQUE INDEX notifications_access_ask ON notifications(user_id, drop_id, actor_id)
  WHERE kind = 'access_request' AND read_at IS NULL;

-- The drop database (site database design, section 4): documents by drop and collection, the
-- per-drop usage row that is also the write lock, and the one sequence that numbers revisions and
-- notifications. Data belongs to the drop, never to a deploy.
CREATE TABLE docs (
  drop_id     TEXT        NOT NULL REFERENCES drops(id) ON DELETE CASCADE,
  collection  TEXT        NOT NULL,
  id          TEXT        NOT NULL,
  rev         BIGINT      NOT NULL,
  data        JSONB       NOT NULL,
  created_by  TEXT        NOT NULL REFERENCES users(id),
  updated_by  TEXT        NOT NULL REFERENCES users(id),
  created_at  TIMESTAMPTZ NOT NULL,
  updated_at  TIMESTAMPTZ NOT NULL,
  PRIMARY KEY (drop_id, collection, id)
);
CREATE INDEX docs_drop_collection_created ON docs (drop_id, collection, created_at, id);
CREATE INDEX docs_drop_collection_updated ON docs (drop_id, collection, updated_at, id);
CREATE INDEX docs_drop_creator            ON docs (drop_id, created_by);

CREATE TABLE db_usage (
  drop_id  TEXT   PRIMARY KEY REFERENCES drops(id) ON DELETE CASCADE,
  docs     INT    NOT NULL DEFAULT 0,
  bytes    BIGINT NOT NULL DEFAULT 0
);

CREATE SEQUENCE docs_events_seq;

-- Collections whose documents anyone who can open the drop may update and delete, not only their
-- creator. A row is the rule; a collection without one keeps the default. The collection need not
-- hold a document, and wiping it keeps the row.
CREATE TABLE shared_collections (
  drop_id     TEXT        NOT NULL REFERENCES drops(id) ON DELETE CASCADE,
  collection  TEXT        NOT NULL,
  shared_by   TEXT        NOT NULL REFERENCES users(id),
  shared_at   TIMESTAMPTZ NOT NULL,
  PRIMARY KEY (drop_id, collection)
);

-- Assets a drop's visitors upload (design 2026-10-04 section 15). The object is at
-- drops/<drop_id>/_assets/<id>; a pending row is a reservation whose bytes already count in
-- asset_usage, so two concurrent uploads cannot both pass the drop's cap. The reaper releases pending
-- rows older than an hour, or than the upload timeout and a margin, and then deletes their objects.
CREATE TABLE drop_assets (
  drop_id      TEXT        NOT NULL REFERENCES drops(id) ON DELETE CASCADE,
  id           TEXT        NOT NULL,
  name         TEXT        NOT NULL,
  content_type TEXT        NOT NULL,
  size         BIGINT      NOT NULL CHECK (size >= 0),
  sha256       TEXT,
  status       TEXT        NOT NULL CHECK (status IN ('pending','ready')),
  CHECK (status = 'pending' OR sha256 IS NOT NULL),
  created_by   TEXT        NOT NULL REFERENCES users(id),
  created_at   TIMESTAMPTZ NOT NULL,
  PRIMARY KEY (drop_id, id)
);
CREATE INDEX drop_assets_listing ON drop_assets (drop_id, status, created_at DESC, id DESC);
CREATE INDEX drop_assets_pending ON drop_assets (created_at) WHERE status = 'pending';

-- A drop's asset bytes, reserved and stored. Separate from db_usage, which is also the database's
-- per-drop write lock, so an upload's reservation never queues behind document writes.
CREATE TABLE asset_usage (
  drop_id TEXT   PRIMARY KEY REFERENCES drops(id) ON DELETE CASCADE,
  bytes   BIGINT NOT NULL DEFAULT 0 CHECK (bytes >= 0)
);

-- One drop's own limits; a null column is the instance default.
CREATE TABLE drop_limits (
  drop_id        TEXT PRIMARY KEY REFERENCES drops(id) ON DELETE CASCADE,
  max_asset_size  BIGINT CHECK (max_asset_size > 0),
  max_asset_bytes BIGINT CHECK (max_asset_bytes > 0),
  max_doc_bytes  BIGINT CHECK (max_doc_bytes > 0)
);

-- Connectors (design 2026-10-26): sources an admin connects, the grants on them, the queries each
-- version declares, each query's approval per drop, and run counters per day.
CREATE TABLE connector_sources (
  id             TEXT PRIMARY KEY,
  name           TEXT NOT NULL UNIQUE CHECK (name ~ '^[a-z0-9][a-z0-9_-]{0,63}$'),
  kind           TEXT NOT NULL,
  driver         TEXT NOT NULL,
  config         JSONB NOT NULL,
  -- The credential sealed with connectors.secrets, or the name of an environment variable that holds
  -- it; exactly one of the two.
  secret_sealed  BYTEA,
  secret_ref     TEXT,
  -- Durations in whole milliseconds.
  cache_default_ms BIGINT NOT NULL CHECK (cache_default_ms > 0),
  cache_min_ms     BIGINT NOT NULL CHECK (cache_min_ms > 0),
  timeout_ms       BIGINT NOT NULL CHECK (timeout_ms > 0),
  max_rows       INTEGER NOT NULL CHECK (max_rows > 0),
  max_bytes      BIGINT NOT NULL CHECK (max_bytes > 0),
  max_concurrent INTEGER NOT NULL CHECK (max_concurrent > 0),
  created_by     TEXT REFERENCES users(id),            -- NULL when an operator created it
  created_at     TIMESTAMPTZ NOT NULL,
  updated_at     TIMESTAMPTZ NOT NULL,
  -- Moves on every grant change, so a deploy can tell its check is stale (grants addendum 5).
  grants_version BIGINT NOT NULL DEFAULT 0,
  -- A database source has exactly one credential. A source of another kind may keep none: its
  -- members each sign in.
  CHECK (secret_sealed IS NULL OR secret_ref IS NULL),
  CHECK (kind <> 'sql' OR secret_sealed IS NOT NULL OR secret_ref IS NOT NULL)
);

-- Who may use a source and what each may read (grants addendum 2): a grantee of a kind the application
-- names (a person by lowercased email, or every member), with everything the role reads or a list of
-- scope entries, and the policy the queries under it follow.
CREATE TABLE connector_grants (
  -- A grant's own id: queries are bound to it, so changing who it is for keeps them.
  id         TEXT PRIMARY KEY,
  source_id  TEXT NOT NULL REFERENCES connector_sources(id) ON DELETE CASCADE,
  kind       TEXT NOT NULL CHECK (kind ~ '^[a-z][a-z_]*$'),
  value      TEXT NOT NULL,
  all_tables BOOLEAN NOT NULL,
  scope      JSONB NOT NULL CHECK (jsonb_typeof(scope) = 'array'),
  policy     TEXT NOT NULL DEFAULT 'open' CHECK (policy ~ '^[a-z][a-z_]*$'),
  visibility TEXT NOT NULL DEFAULT 'any' CHECK (visibility IN ('any', 'restricted')),
  note       TEXT NOT NULL DEFAULT '',
  -- One grant per grantee on a source, checked when the save commits, so two grants may swap who
  -- they are for in one save.
  CONSTRAINT connector_grants_one_each UNIQUE (source_id, kind, value) DEFERRABLE INITIALLY DEFERRED,
  CHECK ((kind = 'everyone') = (value = '')),
  CHECK (all_tables = (scope = '[]'::jsonb))
);

-- A version's queries. The source is not cascaded: a source a kept version names cannot be deleted,
-- and purging a version deletes its rows.
CREATE TABLE drop_queries (
  deploy_id     TEXT NOT NULL REFERENCES deploys(id) ON DELETE CASCADE,
  name          TEXT NOT NULL,
  source_id     TEXT NOT NULL REFERENCES connector_sources(id),
  -- A row is a statement or a tool call with its arguments; sql_hash is its hash either way.
  sql           TEXT,
  tool          TEXT,
  args          JSON,
  sql_hash      TEXT NOT NULL,
  params        JSONB NOT NULL,
  viewer_params TEXT[] NOT NULL DEFAULT '{}',
  cache_ms      BIGINT,
  columns       JSONB NOT NULL,
  -- What the planner reported the query reads, what its text names, and the grants it runs under
  -- (grants addendum 3 and 4).
  relations     JSONB NOT NULL DEFAULT '[]',
  named         JSONB NOT NULL DEFAULT '[]',
  bound_to      JSONB NOT NULL DEFAULT '[]',
  PRIMARY KEY (deploy_id, name),
  CHECK ((sql IS NULL) <> (tool IS NULL)),
  CHECK ((tool IS NULL) = (args IS NULL))
);
CREATE INDEX drop_queries_source ON drop_queries(source_id, sql_hash);

-- A query's approval in one drop: per drop, source and hash, never per version.
CREATE TABLE query_approvals (
  drop_id     TEXT NOT NULL REFERENCES drops(id) ON DELETE CASCADE,
  source_id   TEXT NOT NULL REFERENCES connector_sources(id) ON DELETE CASCADE,
  sql_hash    TEXT NOT NULL,
  state       TEXT NOT NULL CHECK (state IN ('approved', 'pending', 'denied', 'blocked')),
  reason      TEXT NOT NULL DEFAULT '',
  prior_state TEXT CHECK (prior_state IN ('approved', 'pending', 'denied')),
  decided_by  TEXT REFERENCES users(id),
  decided_at  TIMESTAMPTZ NOT NULL,
  first_name  TEXT NOT NULL,
  note        TEXT NOT NULL DEFAULT '',  -- the admins' own words, kept across decisions
  PRIMARY KEY (drop_id, source_id, sql_hash)
);

-- A member's sign-in to a source that signs each member in. secret_sealed is the token set.
CREATE TABLE connector_connections (
  source_id     TEXT NOT NULL REFERENCES connector_sources(id) ON DELETE CASCADE,
  user_id       TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  secret_sealed BYTEA NOT NULL,
  state         TEXT NOT NULL CHECK (state IN ('connected', 'needs_reauth')),
  expires_at    TIMESTAMPTZ,
  connected_at  TIMESTAMPTZ NOT NULL,
  last_used_at  TIMESTAMPTZ NOT NULL,
  last_error    TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (source_id, user_id)
);
CREATE INDEX connector_connections_user ON connector_connections (user_id);

-- A member's confirmation of one query of a drop, by its source and hash.
CREATE TABLE query_consents (
  drop_id      TEXT NOT NULL REFERENCES drops(id) ON DELETE CASCADE,
  source_id    TEXT NOT NULL REFERENCES connector_sources(id) ON DELETE CASCADE,
  sql_hash     TEXT NOT NULL,
  user_id      TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  confirmed_at TIMESTAMPTZ NOT NULL,
  PRIMARY KEY (drop_id, source_id, sql_hash, user_id)
);
CREATE INDEX query_consents_user ON query_consents (user_id);
CREATE INDEX query_consents_source ON query_consents (source_id, sql_hash);

-- A member's stored choice for one drop. No row is the drop's default.
CREATE TABLE drop_access_choices (
  drop_id TEXT NOT NULL REFERENCES drops(id) ON DELETE CASCADE,
  user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  access  TEXT NOT NULL CHECK (access = 'viewer'),
  PRIMARY KEY (drop_id, user_id)
);
CREATE INDEX drop_access_choices_user ON drop_access_choices (user_id);
CREATE INDEX query_approvals_decided ON query_approvals(decided_at DESC);
CREATE INDEX query_approvals_source ON query_approvals(source_id);

-- Runs per query per day. drop_id is not a foreign key: it is '-' for run_query, and the drop purge
-- deletes a drop's rows explicitly.
CREATE TABLE query_stats (
  drop_id     TEXT NOT NULL,
  source_id   TEXT NOT NULL,
  sql_hash    TEXT NOT NULL,
  day         DATE NOT NULL,
  runs        BIGINT NOT NULL DEFAULT 0,
  cache_hits  BIGINT NOT NULL DEFAULT 0,
  errors      BIGINT NOT NULL DEFAULT 0,
  total_ms    BIGINT NOT NULL DEFAULT 0,
  max_ms      BIGINT NOT NULL DEFAULT 0,
  last_run_at TIMESTAMPTZ,
  last_error  TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (drop_id, source_id, sql_hash, day)
);
CREATE INDEX query_stats_day ON query_stats(day);
