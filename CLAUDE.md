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
- Before you write or change docs, read the docs guide in
  [`.claude/skills/docs-style/SKILL.md`](.claude/skills/docs-style/SKILL.md). It covers the page
  types, where a page goes, the house style, and a checklist to run before you finish. Page
  skeletons are in `templates.md` beside it.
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
- To cut a release, follow [`.claude/skills/release/SKILL.md`](.claude/skills/release/SKILL.md). It
  covers choosing the version, writing the entry, tagging, and moving the website to the new release.

## Claude Code

Claude Code loads the docs guide as the `docs-style` skill from `.claude/skills/`. Use it whenever
you touch `docs/` or text the docs site renders as reference. It loads the release guide as the
`release` skill from the same place. Use it when asked to release a version, and whenever you write
or change a file in `docs/changelog/`.
