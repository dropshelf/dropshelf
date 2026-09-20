---
name: dropshelf
description: Deploy a static site or a build output folder to the organisation's dropshelf instance with one HTTP call, then poll, redeploy, change retention or delete it. Use when asked to publish, share or host a static site, a report, a prototype or a build output internally.
---
# Deploying to dropshelf

dropshelf hosts static sites for one organisation. You upload a zip, it answers with a URL under the instance's domain, and the site expires after its retention period unless it is pinned. Only signed-in members of the organisation can open the sites.

## Before you start

- `DROPSHELF_URL` is the dashboard origin, for example `https://drop.example.com`, with no trailing slash. It is the page the token came from.
- `DROPSHELF_TOKEN` is a personal access token. A person creates one in the dashboard under Tokens. It starts with `odp_` and is shown once. Send it as `Authorization: Bearer $DROPSHELF_TOKEN` on every request. Tokens cannot create tokens.

Every error is `application/problem+json` with `status` and `title`, plus a `detail` whenever there is something you can change. Read `detail` first.

## Deploy a folder

1. Build the site so that `index.html` is at the top of the output folder.
2. Zip the folder's contents, not the folder itself:

```bash
cd dist && zip -qr ../site.zip . && cd ..
```

3. Upload it. `slug` is optional; a name is generated when it is missing. `retention` is `1d` to `365d` or `pinned` and defaults to the instance default:

```bash
curl -sS -X POST "$DROPSHELF_URL/api/v1/sites?slug=lunch-votes&retention=30d" \
  -H "Authorization: Bearer $DROPSHELF_TOKEN" \
  -H "Content-Type: application/zip" \
  --data-binary @site.zip
```

The answer is `202` with `deploy.id` and `site.url`. The upload runs in the background.

4. Wait for the deploy to finish, using the `deploy.id` from the previous answer:

```bash
curl -sS "$DROPSHELF_URL/api/v1/deploys/$DEPLOY_ID?wait=30s" \
  -H "Authorization: Bearer $DROPSHELF_TOKEN"
```

`status` is `pending`, `live`, `ready`, `failed` or `superseded`. Poll again while it is `pending`. When it is `live` the answer carries `site.url`; open it or hand it to the person you are working for. `ready` is a draft you uploaded with `publish=false`, waiting to be published. When it is `failed`, `error` says why; fix the zip and redeploy. `superseded` means a newer deploy of that site replaced this one, so ask about the newer deploy instead.

## Redeploy

```bash
curl -sS -X POST "$DROPSHELF_URL/api/v1/sites/lunch-votes/deploys" \
  -H "Authorization: Bearer $DROPSHELF_TOKEN" \
  -H "Content-Type: application/zip" \
  --data-binary @site.zip
```

Same `202`, same polling. The old version keeps serving until the new one is live.

## Drafts, versions and preview

Add `publish=false` to either upload and the deploy finishes as `ready` instead of going live. Nothing changes for visitors. List every version of a site, newest first:

```bash
curl -sS "$DROPSHELF_URL/api/v1/sites/lunch-votes/deploys" -H "Authorization: Bearer $DROPSHELF_TOKEN"
```

Each entry says whether it is `live`, and carries a `previewUrl` when it can be looked at: that version's own address, `v<version>--<slug>` under the base domain. Opening it in a browser signed in as the site's owner or an admin serves that version there, and browsing around stays on it. The site's own address is never affected and always serves the live version. A version carries no `previewUrl` when its objects have been purged, when it never finished, or when the address would not fit in a DNS label. Then make any `ready` or `superseded` version the live one, older or newer than the current:

```bash
curl -sS -X POST "$DROPSHELF_URL/api/v1/sites/lunch-votes/deploys/$DEPLOY_ID/publish" -H "Authorization: Bearer $DROPSHELF_TOKEN"
```

The answer is the site with `currentDeploy` now that version. A `410` means the version's files have been purged: the instance keeps a fixed number of versions per site, `deploy.keepHistory` in `GET /api/v1/instance`.

## Likes, comments and bookmarks

Every site answer carries a `social` block: `likes` and `comments` are everyone's counts, `likedByMe` and `bookmarkedByMe` are about you. Likes and comments are visible to everyone who can see the site; a bookmark is yours alone and appears in nobody else's answer.

```bash
curl -sS -X PUT "$DROPSHELF_URL/api/v1/sites/lunch-votes/like" -H "Authorization: Bearer $DROPSHELF_TOKEN"
curl -sS -X DELETE "$DROPSHELF_URL/api/v1/sites/lunch-votes/like" -H "Authorization: Bearer $DROPSHELF_TOKEN"

curl -sS -X PUT "$DROPSHELF_URL/api/v1/sites/lunch-votes/bookmark" -H "Authorization: Bearer $DROPSHELF_TOKEN"

curl -sS -X POST "$DROPSHELF_URL/api/v1/sites/lunch-votes/comments" \
  -H "Authorization: Bearer $DROPSHELF_TOKEN" -H "Content-Type: application/json" \
  -d '{"body":"The numbers on slide 3 are from the old export."}'

curl -sS "$DROPSHELF_URL/api/v1/sites/lunch-votes/comments" -H "Authorization: Bearer $DROPSHELF_TOKEN"

curl -sS "$DROPSHELF_URL/api/v1/me/bookmarks" -H "Authorization: Bearer $DROPSHELF_TOKEN"
```

The two `PUT`s are idempotent and take no body, and so does `DELETE`; a browser client on the session cookie still sends `Content-Type: application/json` on them, because the CSRF check requires a declared media type on `PUT`. A comment is text, trimmed, and at most `social.maxCommentBytes` bytes, which `GET /api/v1/instance` reports; nothing interprets what you write. `DELETE /api/v1/sites/{slug}/comments/{id}` removes one, and the author, the site's owner and an admin may. `GET /api/v1/me/bookmarks` is your own list, newest first, and a site you may no longer see drops out of it.

## Change retention, delete, look around

```bash
curl -sS -X PATCH "$DROPSHELF_URL/api/v1/sites/lunch-votes" \
  -H "Authorization: Bearer $DROPSHELF_TOKEN" -H "Content-Type: application/json" \
  -d '{"retention":"pinned"}'

curl -sS -X PATCH "$DROPSHELF_URL/api/v1/sites/lunch-votes" \
  -H "Authorization: Bearer $DROPSHELF_TOKEN" -H "Content-Type: application/json" \
  -d '{"slug":"lunch-votes-2026","visibility":"restricted"}'

curl -sS -X POST "$DROPSHELF_URL/api/v1/sites/lunch-votes-2026/viewers" \
  -H "Authorization: Bearer $DROPSHELF_TOKEN" -H "Content-Type: application/json" \
  -d '{"email":"colleague@example.com"}'

curl -sS -X DELETE "$DROPSHELF_URL/api/v1/sites/lunch-votes" -H "Authorization: Bearer $DROPSHELF_TOKEN"

curl -sS "$DROPSHELF_URL/api/v1/sites?q=lunch" -H "Authorization: Bearer $DROPSHELF_TOKEN"

curl -sS "$DROPSHELF_URL/api/v1/slugs/lunch-votes" -H "Authorization: Bearer $DROPSHELF_TOKEN"
```

A member's profile and sites are at `GET /api/v1/users/{id}` and `GET /api/v1/users/{id}/sites`; the id is the one in a site's `owner`. Your own bio is `PATCH /api/v1/me` with `{"bio":"..."}`.

A site is `public` unless you say otherwise: pass `visibility=private` or `visibility=restricted` on the upload, or PATCH it later. A restricted site is visible to its owner, admins and the addresses you add under `viewers`. A private or restricted site you may not see answers 404, the same as an unknown name.

## Rules the server enforces

- Slugs are 1 to 53 lowercase letters, digits and hyphens, not starting or ending with a hyphen and without `--`. Some names are reserved. `GET /api/v1/slugs/{slug}` says whether one is free before you upload, and when it is taken it lists up to three free alternatives in `suggestions`, each the same name with a number on the end.
- Limits, by default: 100 MB zip, 5000 files, 25 MB per file, 500 MB unpacked. The instance may set others; `413` and `422` answers name the limit that was hit.
- `409` means the slug is taken or a deploy for that site is already running. Wait for it, then retry.
- `503` means this replica has too many deploys in flight, or is shutting down. Wait the `Retry-After` seconds and retry; a draining replica will not free the slot, so another one may answer sooner.
- A `503` on any route can also mean the server could not check your credential. The token is fine: retry in a moment rather than replacing it.
- Only the owner or an admin may redeploy, publish, rename, change or delete a site. Any member may read a public site's metadata; a private or restricted one is a 404 unless you may see it.
- Opening a site needs the visitor to be signed in. A token works there too: `curl -H "Authorization: Bearer $DROPSHELF_TOKEN" "$SITE_URL/"`.

The full API is at `$DROPSHELF_URL/openapi.json` and rendered at `$DROPSHELF_URL/docs`.
