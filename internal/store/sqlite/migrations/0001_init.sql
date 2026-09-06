CREATE TABLE users (
  id            TEXT PRIMARY KEY,
  email         TEXT NOT NULL UNIQUE,
  name          TEXT NOT NULL DEFAULT '',
  picture       TEXT NOT NULL DEFAULT '',
  is_admin      INTEGER NOT NULL DEFAULT 0,
  disabled_at   TEXT,
  created_at    TEXT NOT NULL,
  last_login_at TEXT NOT NULL
);

CREATE TABLE user_identities (
  subject       TEXT PRIMARY KEY,
  user_id       TEXT NOT NULL REFERENCES users(id),
  created_at    TEXT NOT NULL,
  last_login_at TEXT NOT NULL
);
CREATE INDEX user_identities_user ON user_identities(user_id);

CREATE TABLE sites (
  id                TEXT PRIMARY KEY,
  slug              TEXT NOT NULL,
  owner_id          TEXT NOT NULL REFERENCES users(id),
  current_deploy_id TEXT,
  retention_days    INTEGER,
  expires_at        TEXT,
  created_at        TEXT NOT NULL,
  updated_at        TEXT NOT NULL,
  deleted_at        TEXT,
  deleted_reason    TEXT,
  lease_until       TEXT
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
  total_bytes   INTEGER NOT NULL DEFAULT 0,
  source        TEXT NOT NULL,
  created_by    TEXT NOT NULL REFERENCES users(id),
  error         TEXT,
  created_at    TEXT NOT NULL,
  finished_at   TEXT,
  superseded_at TEXT,
  purged_at     TEXT,
  lease_until   TEXT,
  -- A pending deploy holds its site's single pending slot, and ClaimLapsedPending can only
  -- reclaim it through a lapsed lease. Without a lease the row would be unreclaimable and the
  -- site could never start another deploy.
  CHECK (status <> 'pending' OR lease_until IS NOT NULL)
);
CREATE UNIQUE INDEX deploys_one_pending ON deploys(site_id) WHERE status = 'pending';
CREATE INDEX deploys_status_lease ON deploys(status, lease_until);
CREATE INDEX deploys_site ON deploys(site_id, created_at);
