# docs

The `.mdx` pages under this folder are the source of the documentation at
[dropshelf.ai/docs](https://dropshelf.ai/docs). The docs site copies them at a pinned commit and
renders them as they are, so a page changes in the same commit as the behaviour it describes.

| Folder | Tab on the site |
| --- | --- |
| `(docs)/` | Docs: getting started, using dropshelf, agents and automation. The brackets keep the folder name out of the address. |
| `self-host/` | Self-host: installing, configuring and operating an instance. |
| `reference/` | Reference: the overview pages above the generated REST and MCP reference. |

Each folder's `meta.json` sets the order of its pages. The REST and MCP pages themselves are
generated from `api/openapi.yaml` and `api/mcp.json`.

`make docs-check` checks the pages' front matter and the writing rules a search can enforce.

The `.md` guides beside these folders (`user-guide.md`, `deployment.md`, `runbook.md`,
`architecture.md`, `versioning.md`, `running-locally.md`) are not published on the site. Their
content moves into the MDX pages above, one section at a time.
