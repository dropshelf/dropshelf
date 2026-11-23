-- A small fake warehouse for connectors (design 2026-10-26): marketing and sales schemas with a few
-- rows, a view, a table out of scope, a table of every portable type, and a read-only role that can
-- read only part of it. Development and tests only; the password is published.
--
-- It runs as the init script of the Compose warehouse service, and the connector tests apply it to a
-- database of their own. It is idempotent: running it again changes nothing.

DO $$ BEGIN
  IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'dropshelf_reader') THEN
    CREATE ROLE dropshelf_reader LOGIN PASSWORD 'reader';
  END IF;
END $$;

CREATE SCHEMA IF NOT EXISTS marketing;
CREATE SCHEMA IF NOT EXISTS sales;

CREATE TABLE IF NOT EXISTS marketing.daily_signups (day date NOT NULL, channel text NOT NULL, signups integer NOT NULL);
-- 90 days ending the day the warehouse is made, so a dashboard of the last weeks has data. Each
-- channel has its own level, growth and weekend dip, so no two draw the same line.
INSERT INTO marketing.daily_signups (day, channel, signups)
SELECT current_date - n, c, base + ((89 - n) * growth) / 10 + ((n * 7 + growth * 13) % 11)
  - CASE WHEN extract(isodow FROM current_date - n) >= 6 THEN base / 3 ELSE 0 END
FROM generate_series(0, 89) AS n, (VALUES ('web', 40, 3), ('app', 25, 5), ('tv', 12, 1)) AS ch(c, base, growth)
WHERE NOT EXISTS (SELECT 1 FROM marketing.daily_signups);

CREATE OR REPLACE VIEW marketing.signups_by_channel AS
  SELECT channel, sum(signups) AS signups FROM marketing.daily_signups GROUP BY channel;

CREATE TABLE IF NOT EXISTS marketing.all_types (
  t_text text, t_int integer, t_big bigint, t_numeric numeric, t_nan numeric, t_float double precision,
  t_inf double precision, t_bool boolean, t_date date, t_ts timestamptz, t_json jsonb, t_bytes bytea, t_null text
);
INSERT INTO marketing.all_types
SELECT 'æøå', 42, 9007199254740993, 123456789012345678901234567890, 'NaN', 1.5, 'Infinity', true, '2026-10-26',
       '2026-10-26 10:00:00+02', '{"a": 1}', '\x0102', NULL
WHERE NOT EXISTS (SELECT 1 FROM marketing.all_types);

CREATE TABLE IF NOT EXISTS sales.revenue_by_region (month date NOT NULL, region text NOT NULL, revenue numeric(12, 2) NOT NULL);
INSERT INTO sales.revenue_by_region (month, region, revenue)
SELECT m::date, r, 1000 + extract(month FROM m)::int * 100 + length(r)
FROM generate_series('2026-01-01'::date, '2026-10-01'::date, '1 month') AS m, unnest(ARRAY['north', 'south']) AS r
WHERE NOT EXISTS (SELECT 1 FROM sales.revenue_by_region);

CREATE TABLE IF NOT EXISTS sales.region_owners (region text NOT NULL, email text NOT NULL);
INSERT INTO sales.region_owners (region, email)
SELECT * FROM (VALUES ('north', 'user@example.com'), ('south', 'viewer@example.com')) AS v(region, email)
WHERE NOT EXISTS (SELECT 1 FROM sales.region_owners);

-- A view in marketing over a sales table: a grant of marketing reads its rows through the view and
-- never the table behind it (grants addendum 2). Created after the table it reads.
CREATE OR REPLACE VIEW marketing.region_totals AS
  SELECT region, sum(revenue) AS revenue FROM sales.revenue_by_region GROUP BY region;

-- Read through column grants only: the role may read region and target, never notes. It is still a
-- table the role reads, so the catalog lists it (with those two columns), and a view over it keeps
-- the view rule (final review, Fable 2).
CREATE TABLE IF NOT EXISTS sales.region_targets (region text NOT NULL, target numeric(12, 2) NOT NULL, notes text);
INSERT INTO sales.region_targets SELECT 'north', 100, 'private' WHERE NOT EXISTS (SELECT 1 FROM sales.region_targets);

-- Never granted: the table a scope check must keep out even when a query names it.
CREATE TABLE IF NOT EXISTS sales.secret_costs (month date NOT NULL, cost numeric(12, 2) NOT NULL);
INSERT INTO sales.secret_costs SELECT '2026-10-01', 999 WHERE NOT EXISTS (SELECT 1 FROM sales.secret_costs);

-- A function that writes, for the test that the read-only transaction refuses it. That test runs as
-- the database's owner: dropshelf_reader may not write, which is the first limit, and the transaction
-- is the second.
CREATE OR REPLACE FUNCTION marketing.write_something() RETURNS integer LANGUAGE sql AS
  $fn$ INSERT INTO marketing.daily_signups VALUES ('1999-01-01', 'evil', 1) RETURNING 1 $fn$;

DO $$ BEGIN
  EXECUTE format('GRANT CONNECT ON DATABASE %I TO dropshelf_reader', current_database());
END $$;
GRANT USAGE ON SCHEMA marketing, sales TO dropshelf_reader;
GRANT SELECT ON ALL TABLES IN SCHEMA marketing TO dropshelf_reader;
GRANT SELECT ON sales.revenue_by_region, sales.region_owners TO dropshelf_reader;
GRANT SELECT (region, target) ON sales.region_targets TO dropshelf_reader;
