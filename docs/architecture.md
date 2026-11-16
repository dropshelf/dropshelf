# How dropshelf works

This is the shape of the server for operators and contributors: how a deploy becomes live, what is
cached where, how the two kinds of host are kept apart, and what runs in the background. [Deploying
dropshelf](deployment.md) has the configuration keys named here, and [Security](../SECURITY.md) the
defences that rest on this design.

## The deployable

One image, `ghcr.io/dropshelf/dropshelf:<version>`, built from `gcr.io/distroless/static:nonroot`
for `linux/amd64` and `linux/arm64`. It carries no shell, runs as UID 65532 and expects a read-only
root filesystem with two writable mounts, `server.spoolDir` for uploads and `cache.dir` for the
object cache. The recommended install is the Helm chart at
`oci://ghcr.io/dropshelf/charts/dropshelf`, published at the same version as the image, with a
`config` value that is rendered verbatim into the server's configuration file; it runs two replicas
behind a RollingUpdate by default. Configuration is one YAML file whose every key also has a derived
environment variable (`server.baseDomain` becomes `DROPSHELF_SERVER_BASE_DOMAIN`), so a container
can be configured entirely from the environment with no file at all, and secrets never go in the
file.

## Immutable deploys

A deploy uploads every file under `drops/<dropId>/<deployId>/` in the bucket, writes a manifest
beside them, and then flips the drop's `current_deploy_id` in one transaction. Nothing is ever
overwritten in place, so the object cache and the manifest cache need no invalidation, a 304 is
answered from the manifest without touching the bucket, and the previous version keeps serving until
the new one is live. An upload sent with `publish=false` finishes as a draft instead, and any kept
version can be made live again, so the pointer may move backwards as well as forwards. The old
deploy's objects are deleted by the reaper once the drop holds more than `deploy.keepHistory`
finished versions and a grace period has passed.

## Two caches per replica

Parsed manifests stay in memory, because the handler consults one on every request to resolve the
path and answer a 304 or a 404 without touching the bucket. Object bytes are cached on a local disk
volume, `cache.dir`, as files named by the hash of their object key: a byte-bounded LRU with an
in-memory index, filled once per key however many visitors miss it at the same moment, and never
able to fail a request, since a cache error falls through to the bucket. Both caches are per replica
and disposable.

## Two host classes

`drop.example.com` is the control plane: the dashboard, the API, the login routes and the discovery
routes. `*.drop.example.com` is a drop host, and the router classifies a request by comparing its
host with `server.baseDomain`. The two share a listener and share nothing else: a drop host never
reads the dashboard cookie, the control plane never reads the visitor cookie, drop responses carry
`frame-ancestors 'self'` plus the dashboard's host, so the viewer can show any drop the reader may
see and no other page can frame one (every drop shares a site with every other, so a drop framing a
restricted drop would carry the reader's access into a page it controls), and control-plane
responses carry `frame-ancestors 'none'` because clickjacking Delete is not. A version's preview
address, `v7--blog.drop.example.com`, is a drop host like any other: one label, so the wildcard
certificate and the wildcard Ingress rule already cover it, and manager-only, which is what leaves
`blog.drop.example.com` free to always serve the live version.

## Two cookies carry identity

`__Host-dropshelf_session` is the dashboard's. The `__Host-` prefix means a browser will only accept
it from the exact host with `Secure`, `Path=/` and no `Domain`, so a page on a drop subdomain cannot
plant or replace it. `__Secure-dropshelf_visitor` is set with `Domain=.drop.example.com` and is what
lets a signed-in member open a drop. Both are HttpOnly, encrypted and authenticated, with the cookie
kind bound into the associated data so one can never verify as the other. Over plain http, which is
local development only, the prefixes and the `Secure` flag are dropped.

A third, `__Host-dropshelf_auth`, exists only for the seconds of a login. [Deploying
dropshelf](deployment.md) has the table an operator wants.

## Retention and the reaper

A drop has a policy, `retention_days` or forever, and a derived `expires_at` that every redeploy
recomputes from the deploy time. A background reaper runs every `reaper.interval` and does four
things: expires drops whose window has closed, purges the objects and rows of drops that are
soft-deleted, fails pending deploys whose lease has lapsed because the replica holding them died,
and deletes the objects of finished versions beyond the newest `deploy.keepHistory` per drop once
the grace period has passed. Every step claims its rows with a leased `UPDATE ... RETURNING`, so
several replicas can run the reaper without doing each other's work twice.

## People

Every member has a profile page: their picture, a short bio, their drops as the member asking may
see them, and, on your own page, the drops you have bookmarked. Any member who can see a drop can
like it, comment on it and bookmark it, through routes that resolve the drop the way the rest of the
API does, so a drop you may not see answers them as though it did not exist. Likes and comment
counts belong to the drop and are visible to everyone who can see it; a bookmark is private to the
member who made it, is listed by a route that reads the session and takes no member id at all, and
appears in nobody else's answer. An uploaded profile picture is one object per member under `users/`
in the bucket, raster only, replaced in place, and served by the control plane to signed-in callers
rather than read from the bucket by a browser.

## The MCP server is a client of the API

Every tool at `/mcp` is an HTTP request to the API handler in the same process, carrying the
caller's own bearer token, so the MCP server holds no store, no bucket and no deploy service, and
cannot do anything the API would refuse. The OAuth server in `internal/oauth` issues ordinary
personal access tokens tied to a sign-in, so an MCP client signed in with OAuth is, to everything
past the token check, a token like any other.
