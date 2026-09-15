-- Three visibility levels (design 2026-09-14 section 5). Every row that exists is public, which is
-- what every site was before the column: readable by any signed-in member.
ALTER TABLE sites ADD COLUMN visibility TEXT NOT NULL DEFAULT 'public';
