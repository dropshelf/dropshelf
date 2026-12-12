# CLAUDE.md

Notes for coding agents working on dropshelf, and for the people working with them.
[CONTRIBUTING.md](CONTRIBUTING.md) has the full toolchain and every Make target.

## Build and test

- You need Go, Make and Docker. Start Postgres with `make compose-backends`, then run `make test`
  and `make lint`.
- For dashboard changes under `web/`, also run `make web-test` and `make web-lint`.
- To try the whole app, run `make compose-dex` and sign in at <http://drop.localhost:8080> as
  `admin@example.com` with the password `123`. `make e2e` runs the browser tests against that stack.

## Keep the docs with the code

- `docs/` is the source of [dropshelf.ai/docs](https://dropshelf.ai/docs). When you add or change a
  feature, a flag, a config key, a route or an MCP tool, update the page that describes it in the
  same commit.
- Read the [docs guide](contributing/docs-style/README.md) before writing, moving, splitting
  or reviewing pages in `docs/` or changing the README's documentation links. Use the
  [page templates](contributing/docs-style/templates.md) for new pages.
- Follow the same guide for text the site renders as reference. This includes Helm values,
  config field descriptions, CLI help and flags, OpenAPI descriptions and MCP tool descriptions.
- Reference pages are generated from code. Fix the text at its source, then regenerate:
  `make openapi` (then `make web-api-types` and `make client-types`), `make mcp`,
  `make config-docs`, `make chart-docs` and `make cli-docs`. CI fails when a generated file is out
  of date.

## Conventions

- Every change comes with tests.
- Write British spelling, lowercase "dropshelf" and no em-dashes, in docs, UI text and commit
  messages.
- Open an issue before anything larger than a small fix. Report security problems through
  [SECURITY.md](SECURITY.md), not a public issue.
- `CLAUDE.md` repeats this file for Claude Code. Change both together; a test checks they match.

## Releases

- [docs/versioning.md](docs/versioning.md) says what a patch, a minor and a major release may change.
- A release is written once, as `docs/changelog/<version>.json`. The website's changelog and the notes
  on the GitHub release are both written from that file.
- Follow the [release guide](contributing/release/README.md) when preparing or tagging a release
  or release candidate. Wait for approval before committing, pushing or tagging.
- Read that guide and the [changelog guide](contributing/release/entry.md) before editing
  `docs/changelog/` or GitHub release notes, or adding or renaming a changelog area.
