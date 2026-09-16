-- The profile a member writes for themselves (design 2026-09-14 section 9). Both are outside the
-- columns a login rewrites, and each has its own writer, so a login and an edit cannot revert each
-- other. avatar_hash is the hex SHA-256 of the stored image and doubles as its cache key; null
-- means no upload, and the identity provider's picture stands in.
ALTER TABLE users ADD COLUMN bio TEXT NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN avatar_hash TEXT;
ALTER TABLE users ADD COLUMN avatar_type TEXT NOT NULL DEFAULT '';
