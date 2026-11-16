# docs

The `.mdx` pages under this folder are the source of the documentation at
[dropshelf.ai/docs](https://dropshelf.ai/docs). The docs site copies them at a pinned commit and
renders them as they are, so a page changes in the same commit as the behaviour it describes.

| Folder | Tab on the site |
| --- | --- |
| `(docs)/` | Docs: getting started, using dropshelf, agents and automation. The brackets keep the folder name out of the address. |
| `self-host/` | Self-host: installing, configuring and operating an instance. |
| `reference/` | Reference: configuration, Helm values, CLI, REST, MCP, the in-page JavaScript API, limits, the glossary, and the project pages. |

Each folder's `meta.json` sets the order of its pages. The REST and MCP pages themselves are
generated from `api/openapi.yaml` and `api/mcp.json`.

`make docs-check` checks the pages' front matter and the writing rules a search can enforce.

The `.md` files beside these folders are not published. `versioning.md` is for maintainers: how a
change is classed, release branches and the release checklist. The others (`user-guide.md`,
`deployment.md`, `runbook.md`, `architecture.md`, `running-locally.md`) point to the pages that
replaced them.

Every page is one type: a tutorial, a how-to, a concept, a reference or a troubleshooting page. Write
short, plain sentences in British English, with no history and no plans. Fix generated reference at
its source in the code, never in a copy.
