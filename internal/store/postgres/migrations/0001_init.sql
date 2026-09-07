CREATE TABLE users (
  id            TEXT PRIMARY KEY,
  email         TEXT NOT NULL UNIQUE,
  name          TEXT NOT NULL DEFAULT '',
  picture       TEXT NOT NULL DEFAULT '',
  is_admin      BOOLEAN NOT NULL DEFAULT FALSE,
  disabled_at   TIMESTAMPTZ,
  created_at    TIMESTAMPTZ NOT NULL,
  last_login_at TIMESTAMPTZ NOT NULL
);

CREATE TABLE user_identities (
  subject       TEXT PRIMARY KEY,
  user_id       TEXT NOT NULL REFERENCES users(id),
  created_at    TIMESTAMPTZ NOT NULL,
  last_login_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX user_identities_user ON user_identities(user_id);

CREATE TABLE sites (
  id                TEXT PRIMARY KEY,
  slug              TEXT NOT NULL,
  owner_id          TEXT NOT NULL REFERENCES users(id),
  current_deploy_id TEXT,
  retention_days    INTEGER,
  expires_at        TIMESTAMPTZ,
  created_at        TIMESTAMPTZ NOT NULL,
  updated_at        TIMESTAMPTZ NOT NULL,
  deleted_at        TIMESTAMPTZ,
  deleted_reason    TEXT,
  lease_until       TIMESTAMPTZ
);
CREATE UNIQUE INDEX sites_slug_live ON sites(slug) WHERE deleted_at IS NULL;
CREATE INDEX sites_expires ON sites(expires_at) WHERE deleted_at IS NULL;
CREATE INDEX sites_deleted ON sites(deleted_at) WHERE deleted_at IS NOT NULL;
CREATE INDEX sites_owner ON sites(owner_id);
CREATE INDEX sites_updated ON sites(updated_at, id);

CREATE TABLE deploys (
  id            TEXT PRIMARY KEY,
  site_id       TEXT NOT NULL REFERENCES sites(id),
  status        TEXT NOT NULL,
  file_count    INTEGER NOT NULL DEFAULT 0,
  total_bytes   BIGINT NOT NULL DEFAULT 0,
  source        TEXT NOT NULL,
  created_by    TEXT NOT NULL REFERENCES users(id),
  error         TEXT,
  created_at    TIMESTAMPTZ NOT NULL,
  finished_at   TIMESTAMPTZ,
  superseded_at TIMESTAMPTZ,
  purged_at     TIMESTAMPTZ,
  lease_until   TIMESTAMPTZ,
  -- A pending deploy holds its site's single pending slot and is reclaimable only through a lapsed
  -- lease, so a pending row with no lease would block the site forever.
  CHECK (status <> 'pending' OR lease_until IS NOT NULL)
);
CREATE UNIQUE INDEX deploys_one_pending ON deploys(site_id) WHERE status = 'pending';
CREATE INDEX deploys_status_lease ON deploys(status, lease_until);
CREATE INDEX deploys_site ON deploys(site_id, created_at);

CREATE TABLE api_tokens (
  id           TEXT PRIMARY KEY,
  user_id      TEXT NOT NULL REFERENCES users(id),
  name         TEXT NOT NULL,
  token_hash   TEXT NOT NULL UNIQUE,
  prefix       TEXT NOT NULL,
  expires_at   TIMESTAMPTZ NOT NULL,
  last_used_at TIMESTAMPTZ,
  created_at   TIMESTAMPTZ NOT NULL
);
CREATE INDEX api_tokens_user ON api_tokens(user_id, created_at);
