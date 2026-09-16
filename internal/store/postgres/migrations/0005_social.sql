-- Likes and bookmarks are one row per member per site, idempotent by their primary key. Comments
-- are one row each and are hard-deleted (design 2026-09-14 D27): nothing in the bucket and nothing
-- cached depends on them, so a soft delete would only slow the author's own delete down.
CREATE TABLE site_likes (
  site_id    TEXT NOT NULL REFERENCES sites(id),
  user_id    TEXT NOT NULL REFERENCES users(id),
  created_at TIMESTAMPTZ NOT NULL,
  PRIMARY KEY (site_id, user_id)
);
CREATE TABLE site_bookmarks (
  site_id    TEXT NOT NULL REFERENCES sites(id),
  user_id    TEXT NOT NULL REFERENCES users(id),
  created_at TIMESTAMPTZ NOT NULL,
  PRIMARY KEY (site_id, user_id)
);
CREATE INDEX site_bookmarks_user ON site_bookmarks(user_id, created_at);
CREATE TABLE site_comments (
  id         TEXT PRIMARY KEY,
  site_id    TEXT NOT NULL REFERENCES sites(id),
  user_id    TEXT NOT NULL REFERENCES users(id),
  body       TEXT NOT NULL,
  created_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX site_comments_site ON site_comments(site_id, created_at);
