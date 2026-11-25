---
name: dropshelf
description: Publish a static site or a build output folder as a drop on the organisation's dropshelf instance with one HTTP call, then poll, redeploy, change retention or delete it. Use when asked to publish, share or host a static site, a report, a prototype or a build output internally, or to build a site that knows who its visitor is or stores and syncs data.
---
# Deploying to dropshelf

dropshelf hosts drops for one organisation. A drop is a static site a member publishes at its own address under the instance's domain. You upload a zip, it answers with a URL, and the drop expires after its retention period unless its retention is forever. Only signed-in members of the organisation can open drops.

## Before you start

- `DROPSHELF_URL` is the dashboard origin, for example `https://drop.example.com`, with no trailing slash. It is the page the token came from.
- `DROPSHELF_TOKEN` is a personal access token. A person creates one in the dashboard under Tokens. It starts with `odp_` and is shown once. Send it as `Authorization: Bearer $DROPSHELF_TOKEN` on every request. Tokens cannot create tokens.

Every error is `application/problem+json` with `status` and `title`, plus a `detail` whenever there is something you can change. Read `detail` first.

## Read the type's guide first

Each kind of drop has a guide: `GET /api/v1/types` lists the types, and a site's is at `$DROPSHELF_URL/api/v1/types/site/guide` (over MCP, `get_type_guide`). It says what the folder holds, what is checked, how to make a version from only the files that changed, when a draft may be published and what to do when it may not, what a version covers, and when to back up the drop's data before publishing. Read it before you create or change a drop. Both routes are public.

## With the CLI

With a shell, the `dropshelf` CLI is the shortest path. If it is not installed, `https://drop.example.com/start.md` on your instance says how to install it and sign in. Sign in once (`dropshelf login https://drop.example.com`, or set `DROPSHELF_URL` and `DROPSHELF_TOKEN`), then work in the site's folder:

```bash
dropshelf push --type site --slug lunch-votes --note "First version"   # creates the drop and goes live
dropshelf push --note "Fixed the header typo from Kari's comment"        # a draft: only what changed is sent
dropshelf publish                                                        # makes this folder's last push live
```

Pass `--note` on every push: one line on what the version changes and which comment or request it answers. A later push is a draft unless you add `--publish`. When something was published since the folder's last push, `dropshelf push --publish` and `dropshelf publish` are refused (exit 4) and say who published what; run `dropshelf pull`, which brings those changes into the folder; when a file changed on both sides it writes nothing, lists those files and exits 4; decide every one, then settle them all in one `dropshelf pull`, naming each with `--theirs <path>` or `--mine <path>`; look at the result, then `dropshelf push --publish`. `dropshelf status` shows what the folder changed and what was published since. A version is a set of files: `push`, `pull` and `publish` never touch the drop's documents or uploaded assets, and a draft's preview uses the live data. Before a risky publish (one that changes the shape of stored documents, renames or drops a collection, rewrites or deletes documents, or changes how uploaded assets are named or used) back up outside the site's folder, so the next push does not publish it, with `dropshelf db export --all -o ../lunch-votes-backup/` (and `dropshelf assets pull -o ../lunch-votes-backup/assets/` when assets are involved) and tell the person where the backup is; a change of looks alone needs none. The site guide has the rest.

## Deploy a folder

Without the CLI, upload a zip:

1. Build the site so that `index.html` is at the top of the output folder.
2. Zip the folder's contents, not the folder itself:

```bash
cd dist && zip -qr ../site.zip . && cd ..
```

3. Upload it as a drop of type `site`. `type` is required and is fixed from then on; `GET /api/v1/instance` lists the instance's types under `types`. `slug` is optional; a name is generated when it is missing. `retention` is `1d` to `365d` or `forever` and defaults to the instance default:

```bash
curl -sS -X POST "$DROPSHELF_URL/api/v1/drops?type=site&slug=lunch-votes&retention=30d" \
  -H "Authorization: Bearer $DROPSHELF_TOKEN" \
  -H "Content-Type: application/zip" \
  --data-binary @site.zip
```

The answer is `202` with `deploy.id` and `drop.url`. The upload runs in the background.

4. Wait for the deploy to finish, using the `deploy.id` from the previous answer:

```bash
curl -sS "$DROPSHELF_URL/api/v1/deploys/$DEPLOY_ID?wait=30s" \
  -H "Authorization: Bearer $DROPSHELF_TOKEN"
```

`status` is `pending`, `live`, `ready`, `failed` or `superseded`. Poll again while it is `pending`. When it is `live` the answer carries `drop.url`; open it or hand it to the person you are working for. `ready` is a draft you uploaded with `publish=false`, waiting to be published. When it is `failed`, `error` says why; fix the zip and redeploy. `superseded` means a newer deploy of that drop replaced this one, so ask about the newer deploy instead.

## Redeploy

```bash
curl -sS -X POST "$DROPSHELF_URL/api/v1/drops/lunch-votes/deploys?base=$BASE_ID&note=Fixed%20the%20header" \
  -H "Authorization: Bearer $DROPSHELF_TOKEN" \
  -H "Content-Type: application/zip" \
  --data-binary @site.zip
```

Same `202`, same polling. The old version keeps serving until the new one is live. A redeploy needs no `type`; if you send one it must be the drop's own. `base` is the id of the version your files are built on, the one you last uploaded or read; it is required once the drop has been live. `note` is one line on what the version changes. To send only the files that changed, post a JSON plan to the same route instead: the site guide says how.

## Drafts, versions and preview

Add `publish=false` to either upload and the deploy finishes as `ready` instead of going live. Nothing changes for visitors. List every version of a drop, newest first:

```bash
curl -sS "$DROPSHELF_URL/api/v1/drops/lunch-votes/deploys" -H "Authorization: Bearer $DROPSHELF_TOKEN"
```

Each entry says whether it is `live`, and carries a `previewUrl` when it can be looked at: that version's own address, `v<version>--<slug>` under the base domain. Opening it in a browser signed in as the drop's owner, an editor or an admin serves that version there, and browsing around stays on it. The drop's own address is never affected and always serves the live version. A version carries no `previewUrl` when its objects have been purged, when it never finished, or when the address would not fit in a DNS label. Then make a `ready` or `superseded` version the live one, older or newer than the current. A version that was live before always may be (a rollback). A draft goes live only if nothing was published after the version it was built on; otherwise the answer is `409` "Live version moved on", naming who published, when, and which files changed, and the site guide says what to do:

```bash
curl -sS -X POST "$DROPSHELF_URL/api/v1/drops/lunch-votes/deploys/$DEPLOY_ID/publish" -H "Authorization: Bearer $DROPSHELF_TOKEN"
```

The answer is the drop with `currentDeploy` now that version. A `410` means the version's files have been purged: the instance keeps a fixed number of versions per drop, `deploy.keepHistory` in `GET /api/v1/instance`.

Publishing never changes a drop's data: its documents and assets belong to the drop, not to a version. The site guide's "What a version covers" and "Back up before a risky publish" say what that means and what to do first.

## Likes, comments and bookmarks

Every drop answer carries a `social` block: `likes` and `comments` are everyone's counts, `openChangeRequests` counts the top-level comments nobody has resolved, and `likedByMe` and `bookmarkedByMe` are about you. Likes and comments are visible to everyone who can see the drop; a bookmark is yours alone and appears in nobody else's answer.

```bash
curl -sS -X PUT "$DROPSHELF_URL/api/v1/drops/lunch-votes/like" -H "Authorization: Bearer $DROPSHELF_TOKEN"
curl -sS -X DELETE "$DROPSHELF_URL/api/v1/drops/lunch-votes/like" -H "Authorization: Bearer $DROPSHELF_TOKEN"

curl -sS -X PUT "$DROPSHELF_URL/api/v1/drops/lunch-votes/bookmark" -H "Authorization: Bearer $DROPSHELF_TOKEN"

curl -sS -X POST "$DROPSHELF_URL/api/v1/drops/lunch-votes/comments" \
  -H "Authorization: Bearer $DROPSHELF_TOKEN" -H "Content-Type: application/json" \
  -d '{"body":"The numbers on slide 3 are from the old export."}'

curl -sS "$DROPSHELF_URL/api/v1/drops/lunch-votes/comments" -H "Authorization: Bearer $DROPSHELF_TOKEN"
curl -sS "$DROPSHELF_URL/api/v1/drops/lunch-votes/comments?openChangeRequests=true" -H "Authorization: Bearer $DROPSHELF_TOKEN"

curl -sS -X PUT "$DROPSHELF_URL/api/v1/drops/lunch-votes/comments/$COMMENT_ID/resolved" -H "Authorization: Bearer $DROPSHELF_TOKEN"
curl -sS -X DELETE "$DROPSHELF_URL/api/v1/drops/lunch-votes/comments/$COMMENT_ID/resolved" -H "Authorization: Bearer $DROPSHELF_TOKEN"

curl -sS "$DROPSHELF_URL/api/v1/me/bookmarks" -H "Authorization: Bearer $DROPSHELF_TOKEN"
```

The two `PUT`s are idempotent and take no body, and so does `DELETE`; a browser client on the session cookie still sends `Content-Type: application/json` on them, because the CSRF check requires a declared media type on `PUT`. A comment is text, trimmed, and at most `social.maxCommentBytes` bytes, which `GET /api/v1/instance` reports; nothing interprets what you write. `DELETE /api/v1/drops/{slug}/comments/{id}` removes one, and the author, the drop's owner, an editor or an admin may. `GET /api/v1/me/bookmarks` is your own list, newest first, and a drop you may no longer see falls out of it.

A comment is either a change request (`"changeRequest": true`, set when it is written and never changed: something to fix) or conversation (praise, a question, a remark). Only a change request can be resolved, with `PUT .../comments/{id}/resolved`, and reopened with `DELETE` on the same path; both are idempotent and answer the comment with its replies, and the author, the drop's owner, an editor or an admin may. Resolving a comment that is not a change request is a 400. The comment's author is told, and can reopen it. `?openChangeRequests=true` lists only the change requests nobody has resolved yet, and `openChangeRequests` counts them. When you change a drop people comment on: read its open change requests first and fix them, leave conversation alone, and after deploying reply on each change request the new version fixes, saying what changed, then resolve it. Post `"changeRequest": true` yourself only for something that needs fixing.

Every top-level comment carries `number`, its number on the drop (never reused; people write it as #4), and the comment routes take it in place of the id, as does `parentId` when you reply. A comment can be pinned to a spot on the drop's page; the pin shows the same number, and the comment carries `anchor`: `path` is the page it was made on (the pathname without a trailing `index.html`, plus a `#/` or `#!` route), `selector` a CSS selector built from ids and `nth-of-type` steps, `tag` the element's tag, `text` the start of its visible text, and `box` where it was (`x` and `w` as shares of the page's width, `y` and `h` in pixels from the top) at a frame `width`. Use them to find what the comment points at in your source: the text and the ids in the selector are usually enough. Pins are placed in the dashboard; an agent reads them and does not write them.

## Change retention, delete, look around

```bash
curl -sS -X PATCH "$DROPSHELF_URL/api/v1/drops/lunch-votes" \
  -H "Authorization: Bearer $DROPSHELF_TOKEN" -H "Content-Type: application/json" \
  -d '{"retention":"forever"}'

curl -sS -X PATCH "$DROPSHELF_URL/api/v1/drops/lunch-votes" \
  -H "Authorization: Bearer $DROPSHELF_TOKEN" -H "Content-Type: application/json" \
  -d '{"slug":"lunch-votes-2026","visibility":"restricted"}'

curl -sS -X POST "$DROPSHELF_URL/api/v1/drops/lunch-votes-2026/people" \
  -H "Authorization: Bearer $DROPSHELF_TOKEN" -H "Content-Type: application/json" \
  -d '{"email":"colleague@example.com","role":"editor"}'

curl -sS -X DELETE "$DROPSHELF_URL/api/v1/drops/lunch-votes" -H "Authorization: Bearer $DROPSHELF_TOKEN"

curl -sS "$DROPSHELF_URL/api/v1/drops?q=lunch&type=site" -H "Authorization: Bearer $DROPSHELF_TOKEN"

curl -sS "$DROPSHELF_URL/api/v1/slugs/lunch-votes" -H "Authorization: Bearer $DROPSHELF_TOKEN"
```

A drop's type cannot be changed, so a PATCH naming `type` is refused with the title `Type cannot change`. `GET /api/v1/drops`, `/api/v1/users/{id}/drops` and `/api/v1/admin/drops` take `type`, repeated for several; without it they list all drops. A member's profile and drops are at `GET /api/v1/users/{id}` and `GET /api/v1/users/{id}/drops`; the id is the one in a drop's `owner`. Your own bio is `PATCH /api/v1/me` with `{"bio":"..."}`.

A drop is `public` unless you say otherwise: pass `visibility=restricted` on the upload, or PATCH it later. A restricted drop is visible to its owner, admins and the people added under `people`. Each person is a `viewer` or an `editor`; an editor can also redeploy, publish, rename it, extend its retention and manage its data. Adding someone already added changes their role when you name one. A restricted drop you may not see answers 404, the same as an unknown name.

## Build a site that uses the platform

A site's page can ask who its visitor is and, when the instance enables them, store and sync JSON
documents and accept uploaded assets with no backend, through `/_dropshelf/dropshelf.js` on the drop's
own host. Before writing
such a site, read `references/platform-patterns.md`, served at
`$DROPSHELF_URL/docs/platform-patterns.mcp.md`: five patterns and the rules that bite, with every
step outside the page in MCP tools (`/docs/platform-patterns.md` has them in `dropshelf` commands). The full
reference is `references/platform.md`, served at `$DROPSHELF_URL/docs/platform.md`;
over MCP, `get_platform_guide` answers the patterns first, and one section of the reference or
all of it when asked. The reference carries the instance's switches and limits, and
what the patterns leave out, such as paging and changing the shape of stored documents.

## Read company data

Where the instance enables connectors (`platform.connectors.enabled` in `GET /api/v1/instance`), an
admin connects databases as sources and gives people grants on them, each with what they may
read. A drop's page reads them through named queries. To write one:

1. **Discover.** `GET /api/v1/connectors` lists the sources you may use, each with its driver (the
   SQL dialect), your scope on it (everything, or the schemas and tables your grants name), and
   the grants that name you, with whether only restricted or private drops may run queries under
   them. `GET /api/v1/connectors/{name}` lists the tables and views your scope admits, with their
   columns and types. A table you may read only through a view is not listed: read it through the
   view, never by its own name. Over MCP, `list_sources` and `describe_source`.
2. **Try.** `POST /api/v1/connectors/{name}/run` with `{"sql": "...", "params": {"from": "2026-10-01"}}`
   runs one SELECT, checked as a deploy checks it, at most 100 rows, never cached. Over MCP,
   `run_query`.
3. **Declare.** Put the queries in `_dropshelf/queries.yaml` in the site, each with a name, its
   source and its SQL, with `:name` placeholders for parameters. The page reads one with
   `dropshelf.connect('sales').run('daily_signups', {from: '2026-10-01'})`. Each query runs under one
   of your grants: the deploy picks the narrowest that covers it, or the smallest set of them that
   together cover it (a join across two grants), or the query names one with `as: everyone` or
   `as: email:<address>` (the kind in lower case; `role`, the source's whole role, is for
   an admin's deploy only). The platform guide has the file's format, the parameter types and the
   viewer parameters.
4. **Deploy.** The answer's `queries` lists each query with its state and what it runs under
   (`boundTo`). `approved` runs for visitors, from the moment it deploys. `denied` is an admin's
   refusal, and `get_drop` shows their reason. A query none of your grants covers, that names a
   table your scope admits only through a view, that writes, or that names a source you may not use
   refuses the deploy, and the answer says why. This holds for every query in the file, so a query a
   teammate wrote that your grants do not cover stops your redeploy too. When an admin narrows or removes the grant a query runs under, it is
   `blocked` until the grant covers it again or someone it does cover redeploys it. Later,
   `GET /api/v1/drops/{slug}/queries` and `get_drop` show the live version's queries.

## Connect over MCP

If your agent runtime speaks the Model Context Protocol, connect it to the instance's MCP server.
With a shell as well, it uses both: MCP for control and curl, with an upload ticket, for the bytes.

- Endpoint: `$DROPSHELF_URL/mcp`, Streamable HTTP, stateless.
- Authentication: either the same personal access token, as `Authorization: Bearer $DROPSHELF_TOKEN`,
  or, where the instance offers it (`mcp.oauth` in `GET /api/v1/instance`), an OAuth sign-in: the
  member adds the endpoint to Claude Code or Codex and approves in a browser, and the client renews
  its own token. `$DROPSHELF_URL/.well-known/oauth-protected-resource` names the authorization
  server. The dashboard's Connect an agent page has the commands for each client.
- Tools: `list_drops`, `get_drop`, `list_versions`, `write_drop_files`, `list_drop_files`,
  `read_drop_files`, `get_type_guide`, `create_upload`, `publish_version`, `rename_drop`, `set_retention`, `set_visibility`, `list_people`, `add_person`,
  `remove_person`, `delete_drop`, `list_comments`, `add_comment`, `reply_to_comment`, `resolve_comment`,
  `fetch_from_drop` and `get_platform_guide`; where the instance enables the drop
  database, also `list_collections`, `list_documents`, `import_collection`, `delete_documents`,
  `wipe_collection` and `share_collection`; where it enables connectors, also `list_sources`, `describe_source` and
  `run_query`. They do what the routes above do, with
  the same rules and the same refusals, and `fetch_from_drop` does what a request to the drop's own
  address with your token does. `add_comment` writes a comment or, with `change_request`, a
  change request, and `reply_to_comment` with `resolve` answers one and resolves it in the same call.
  `fetch_from_drop` sends one request to a drop's own address as you, the page or a `/_dropshelf/`
  route, on the live drop or with `version` on a draft's preview. `share_collection` lets every
  visitor change a collection's documents, which a page cannot set for itself.
  `get_platform_guide` answers the platform patterns with this instance's switches and limits; with
  `section` it answers one section of the platform guide rendered for this instance, and with
  `section` `all` the whole of it, the `dropshelf://docs/platform` resource. `get_type_guide` hands over a type's guide,
  as `dropshelf://types/{type}/guide`. `write_drop_files` and `create_upload` create a drop or make a
  new version of one; every other tool works on any drop by its slug.
- **With a shell, upload with a ticket.** Build the site on disk first. When it is finished, and not
  before, call `create_upload` with the slug, a `note`, and for a drop that has been live the `base`
  your files are built on (for a new drop, its `type` and optionally its `retention` and `visibility`).
  It answers a ticket and the exact command; run it from the site's folder:

  ```sh
  cd site && zip -qr - . -x '.*' -x '*/.*' | curl -sS -X POST "$DROPSHELF_URL/api/v1/uploads" \
    -H "X-Dropshelf-Upload: $TICKET" -H "Content-Type: application/zip" --data-binary @-
  ```

  The upload is a draft. Call `publish_version` with the slug and the `deploy.version` it answered;
  it waits for the upload to finish and makes it live. The 202 answer is sent while the deploy is
  still pending, so its `fileCount` and `totalBytes` read 0 until it finishes; that is not an empty
  upload. A ticket works for one upload, to one drop,
  and expires ten minutes after it is issued, which is why it is the last step and never the first.
  `-x '.*' -x '*/.*'` keeps dotfiles such as `.git` and `.env` out of the site. A 401 means the
  ticket is used or expired: ask for another. An upload the deploy rules refuse (a rejected zip, a
  deploy already running) leaves the ticket usable, so fix the cause and send it again. A 409 "Drop
  changed" (the drop was deleted, renamed or is no longer yours) or "Slug taken" (someone took a new
  drop's name first) spends the ticket: ask for a new one. This sends the zip from disk, so the model
  never writes the site's bytes into a tool call, and a change is a local edit and another upload.
- **Without a shell, `write_drop_files`.** It takes the files that changed, at most 5 MB inline, and
  copies every other file from the version you name as `base`; a file a kept version already holds
  can be given by `sha256` and `size` from `list_drop_files`. It waits for the version and answers it:
  live for a new drop, a draft otherwise unless you pass `publish`. One call per round of fixes.
- Resources: `dropshelf://docs/agents` is this guide, `dropshelf://docs/platform` is the platform
  guide rendered for this instance, `dropshelf://instance` is the instance's limits, rules and
  platform switches, and `dropshelf://drops/{slug}` is one drop.
- The server's instructions say what this instance enables, and it serves this skill through the
  MCP Skills extension (`skills/list`, `skills/get`), so a host that supports it loads this file,
  `references/platform-patterns.md` and `references/platform.md` from the instance, verified by
  digest, with nothing copied from a repository.

A taken name comes back as a tool error whose structured content carries `suggestions`. A drop you
may not see is "no such drop".

## Rules the server enforces

- Slugs are 1 to 53 lowercase letters, digits and hyphens, not starting or ending with a hyphen and without `--`. Some names are reserved. `GET /api/v1/slugs/{slug}` says whether one is free before you upload, and when it is taken it lists up to three free alternatives in `suggestions`, each the same name with a number on the end.
- Limits, by default: 100 MB zip, 5000 files, 25 MB per file, 500 MB unpacked. The instance may set others; `413` and `422` answers name the limit that was hit.
- `400` with the title `Invalid type` means a create named no type, or an upload named an unknown type or more than one. `Type cannot change` means a PATCH named `type`, or a redeploy named a type other than the drop's.
- `409` means the slug is taken, a deploy for that drop is already running (wait for it, then retry), or the drop already has the 200 people it can be shared with.
- `503` means this replica has too many deploys in flight, or is shutting down. Wait the `Retry-After` seconds and retry; a draining replica will not free the slot, so another one may answer sooner.
- A `503` on any route can also mean the server could not check your credential. The token is fine: retry in a moment rather than replacing it.
- Only the owner, an editor or an admin may redeploy, publish, rename or change retention, and an editor's retention may not end sooner than the drop's current one. Only the owner or an admin may change visibility or people, or delete a drop. Any member may read a public drop's metadata; a restricted one is a 404 unless you may see it.
- Opening a drop needs the visitor to be signed in. A token works there too: `curl -H "Authorization: Bearer $DROPSHELF_TOKEN" "$DROP_URL/"`.

The full API is at `$DROPSHELF_URL/openapi.json` and rendered at `$DROPSHELF_URL/docs`.
