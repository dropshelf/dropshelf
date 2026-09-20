-- A deploy's version is its number within its site, counting from 1, and it is what a preview
-- address names: v7--blog.<baseDomain>. DEFAULT 0 is a migration artefact only. Neither driver can
-- add a NOT NULL column without one to a table that already holds rows, and the insert path always
-- supplies a value, so nothing after this migration relies on the default.
ALTER TABLE deploys ADD COLUMN version INTEGER NOT NULL DEFAULT 0;

-- Number the rows a developer database already holds, in the order ListBySite reads them, so the
-- history is numbered the way they have been reading it. Ties fall to the primary key, so the count
-- is a dense 1..n per site and cannot repeat.
UPDATE deploys SET version = (
  SELECT COUNT(*) FROM deploys d2
  WHERE d2.site_id = deploys.site_id
    AND (d2.created_at < deploys.created_at
         OR (d2.created_at = deploys.created_at AND d2.id <= deploys.id))
);

-- The guarantee, not the serialisation: deploys_one_pending already allows one pending deploy per
-- site, so this fires only if that property is ever broken.
CREATE UNIQUE INDEX deploys_site_version ON deploys(site_id, version);
