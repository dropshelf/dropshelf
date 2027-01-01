-- A query of a version may be a request to an API: its method, path, query, body and what narrows
-- the answer, as the queries file declared them. A row is still exactly one thing: a statement, a
-- tool call, a read of a collection, or a request.
ALTER TABLE drop_queries
  ADD COLUMN request JSON,
  DROP CONSTRAINT drop_queries_one_kind,
  ADD CONSTRAINT drop_queries_one_kind CHECK (num_nonnulls(sql, tool, docs, request) = 1);
