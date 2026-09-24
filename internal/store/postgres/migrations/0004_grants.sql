-- One row per site per invited address (design 2026-09-14 section 5.2). email is the canonical form
-- and the invitation key; user_id is filled when the address already has a user, or at that user's
-- next login, and access is decided by user_id alone. role is viewer for now; editors, if they
-- come (docs/design/deferred-tasks.md section 1), add a value here rather than a second table.
CREATE TABLE site_grants (
  site_id  TEXT NOT NULL REFERENCES sites(id),
  email    TEXT NOT NULL,
  user_id  TEXT REFERENCES users(id),
  role     TEXT NOT NULL DEFAULT 'viewer',
  added_by TEXT NOT NULL REFERENCES users(id),
  added_at TIMESTAMPTZ NOT NULL,
  PRIMARY KEY (site_id, email)
);
CREATE INDEX site_grants_user ON site_grants(user_id);
CREATE INDEX site_grants_email ON site_grants(email);
