# dropshelf

dropshelf is internal hosting for one organisation: drop a folder of built files into the dashboard and
it comes back as a **drop**, a static site at `https://<name>.drop.example.com`, reachable only by
signed-in members, and gone again after its retention period unless you keep it forever.

It exists for the things that are worth sharing and not worth deploying: a build preview, a coverage
report, a design prototype, a one-page dashboard an agent generated. Every deploy is immutable, so
publishing is a pointer flip and rolling forward is another upload. Nothing is a long-lived service
that somebody has to remember to turn off, because retention turns it off for you.

## Try it in five minutes

You need Docker and `make`. Nothing else, and no Node: the container image carries the built
dashboard.

```bash
make compose-up
```

That builds the image, brings up MinIO with its bucket bootstrap, Postgres and one dropshelf
container, and waits for `/readyz`. Open <http://drop.localhost:8080> and drop the folder
`test/fixtures/site` onto the drop zone. This stack runs with `auth.provider: none`, so there is no
sign-in screen and a persistent banner says so: every request is one synthetic local admin.

Two demo drops come up with the stack, and the first `make compose-up` prints their addresses:
<http://demo-welcome.drop.localhost:8080> greets you by name (the local user, on this stack) and
links the guides, and <http://demo-all-hands.drop.localhost:8080> is an all-hands Q&A board where
questions and upvotes update live in every open tab. The Dex stack (`make compose-dex`) also turns
uploaded assets on, and with them comes <http://demo-photo-wall.drop.localhost:8080>, a cork photo wall
for the month where everyone pins photos that appear live, with a face under each one. The demos are
owned by a disabled system user, not
by you, so the dashboard lists them only after an admin turns on "Show all drops"; delete them from
their pages in the dashboard whenever you like.

For the real login flow, with two cookies, the CSRF rules and a genuine OIDC redirect chain:

```bash
make compose-dex
```

Same address, now behind a local Dex. Sign in as `admin@example.com` with the password `password`,
or as `user@example.com` or `viewer@example.com` with the same password to see the non-admin
view. Dex's storage is in
memory, so a restart of that container starts from a clean slate. Tear either stack down with
`make compose-down`, which removes the volumes too, so it takes the database and every deployed drop
with it.

Two targets for a stack you want to keep. `make compose-recreate` replaces the app container and
nothing else, which is the fix if a stack that was stopped and started comes back answering
`not ready: spool: ... permission denied` and refusing every deploy: section 6 of
[the runbook](docs/runbook.md) explains that one. `make compose-logs` prints every container's log.

**About `*.localhost`.** Drop addresses are subdomains, so `lunch-votes.drop.localhost:8080` has to
resolve. Chrome, Firefox and Edge apply the `*.localhost` rule internally and need no
configuration. Safari relies on the operating system's resolver, which does the same on current
macOS (verified on macOS 26) but not on older releases. `curl` does not apply the rule at all, so
reach a drop with `--resolve`:

```bash
curl -sS --resolve lunch-votes.drop.localhost:8080:127.0.0.1 http://lunch-votes.drop.localhost:8080/
```

If your browser or resolver does not cooperate, the fallbacks are a hosts entry per name
(`127.0.0.1 lunch-votes.drop.localhost`, which has to be added for each drop) or a wildcard rule in
a local resolver, for example dnsmasq with `address=/drop.localhost/127.0.0.1`.

## For agents

An agent needs three things, and all three are served by the instance itself rather than living only
in this repository. A fourth is for agents that cannot run a shell.

- `GET /docs/agents.md` is the short imperative guide: get a token, zip, one POST, poll, redeploy,
  change retention, delete. It is served from the binary, so it always matches the running version.
- `skills/dropshelf/SKILL.md` in this repository is the same text with Agent Skills frontmatter, so it
  goes into Claude Code, Codex, Cursor and similar tools unchanged. A test keeps the two copies
  identical. The platform guide beside it, `references/platform.md`, is served rendered for the
  instance at `GET /docs/platform.md`.
- `GET /openapi.json` is the OpenAPI 3.1 document generated from the route table, and `GET /docs`
  renders it. `GET /llms.txt` points at the other two.
- A drop can know who its visitor is, and store and sync data with no backend: collections of JSON
  documents with a live stream, behind `platform.db.enabled`. The platform guide at
  `GET /docs/platform.md` is the reference, rendered with the instance's switch and limits.
- `dropshelf` is the command-line client, built beside the server (`make build` writes
  `bin/dropshelf`) and attached to each release for macOS, Linux and Windows, with `SHA256SUMS`. It
  carries the same version as the server, from the same tag; `dropshelf version` prints both, and
  `dropshelf upgrade` installs the newest release in the instance's minor line after checking the
  release's signature. A CLI
  a minor version or more away from its instance says so once per command. In a site's folder, `dropshelf push --note "..."` sends only the files that
  changed as a new version, `dropshelf publish` makes it live, and `dropshelf pull` brings in what
  others published, listing any file both sides changed. `dropshelf db` and `dropshelf assets` read,
  export, import and delete a drop's documents and uploaded assets. `dropshelf comments` lists a
  drop's change requests by number, answers and resolves them, and `push --resolve 4` resolves #4
  once the version that fixes it is live; `dropshelf share` shows and changes who can open a drop,
  as the dashboard's sharing panel does. `dropshelf completion bash`
  (or `zsh`, `fish`, `powershell`) prints a script that completes its commands and flags;
  `dropshelf completion --help` shows the line to add to each shell's profile.
- `/mcp` is a Model Context Protocol server over Streamable HTTP. Its tools cover the guide's
  lifecycle, a drop's comments and data, and company data sources, and hand over the platform guide.
  An agent with a shell asks it for a one-time upload ticket and sends the zip with curl; one
  without a shell writes the files that changed with `write_drop_files`, and every other file is
  copied on the server.
  Claude Code and Codex sign in to it with OAuth, a browser approval and no token to paste;
  anything else uses the same personal access token. The dashboard's Connect an agent page has the
  commands. Its instructions say what this instance enables, and it serves the skill itself through
  the MCP Skills extension.

The whole lifecycle is three calls with a personal access token. Further down, the guide gives
drafts, versions and preview a section of their own, another to likes, comments and bookmarks, and
covers rename, visibility and a member's profile alongside retention and deletion:

```bash
curl -sS -X POST "$DROPSHELF_URL/api/v1/drops?type=site&slug=lunch-votes&retention=30d" \
  -H "Authorization: Bearer $DROPSHELF_TOKEN" -H "Content-Type: application/zip" --data-binary @site.zip
curl -sS "$DROPSHELF_URL/api/v1/deploys/$DEPLOY_ID?wait=30s" -H "Authorization: Bearer $DROPSHELF_TOKEN"
curl -sS -X DELETE "$DROPSHELF_URL/api/v1/drops/lunch-votes" -H "Authorization: Bearer $DROPSHELF_TOKEN"
```

The first answers 202 with a deploy id and the drop URL, the second long-polls until the deploy is
terminal, and the third frees the name. Tokens are created by a person in the dashboard under
Tokens; a token cannot mint another token.

## Deploying it

`docs/deployment.md` is the operator's guide: prerequisites, the image, Kubernetes, the identity
provider, every configuration key, the single-host shape and upgrades. `docs/versioning.md` says what each
kind of release promises, how the server and the CLI share one version, and how a change is placed
in a patch, a minor or a major release.

The short version. One image, `ghcr.io/<owner>/dropshelf:<version>`, built from
`gcr.io/distroless/static:nonroot` for `linux/amd64` and `linux/arm64`. It carries no shell, runs as
UID 65532 and expects a read-only root filesystem with two writable mounts, `server.spoolDir` for
uploads and `cache.dir` for the object cache. The recommended install is the Helm chart at
`oci://ghcr.io/<owner>/charts/dropshelf`, published at the same version as the image, with a `config`
value that is rendered verbatim into the server's configuration file; it runs two replicas behind a
RollingUpdate by default. Configuration is one YAML file whose every
key also has a derived environment variable (`server.baseDomain` becomes
`DROPSHELF_SERVER_BASE_DOMAIN`), so a container can be configured entirely from the environment with
no file at all, and secrets never go in the file.

## How it works

**Immutable deploys.** A deploy uploads every file under
`drops/<dropId>/<deployId>/` in the bucket, writes a manifest beside them, and then flips the drop's
`current_deploy_id` in one transaction. Nothing is ever overwritten in place, so the object cache and
the manifest cache need no invalidation, a 304 is answered from the manifest without touching the
bucket, and the previous version keeps serving until the new one is live. An upload sent with
`publish=false` finishes as a draft instead, and any kept version can be made live again, so the
pointer may move backwards as well as forwards. The old deploy's objects are deleted by the reaper
once the drop holds more than `deploy.keepHistory` finished versions and a grace period has passed.

**Two caches per replica.** Parsed manifests stay in memory, because the handler consults one on
every request to resolve the path and answer a 304 or a 404 without touching the bucket. Object
bytes are cached on a local disk volume, `cache.dir`, as files named by the hash of their object
key: a byte-bounded LRU with an in-memory index, filled once per key however many visitors miss it
at the same moment, and never able to fail a request, since a cache error falls through to the
bucket. Both caches are per replica and disposable.

**Two host classes.** `drop.example.com` is the control plane: the dashboard, the API, the login
routes and the discovery routes. `*.drop.example.com` is a drop host, and the router classifies a
request by comparing its host with `server.baseDomain`. The two share a listener and share nothing
else: a drop host never reads the dashboard cookie, the control plane never reads the visitor
cookie, drop responses carry `frame-ancestors 'self'` plus the dashboard's host, so the viewer can
show any drop the reader may see and no other page can frame one (every drop shares a site with every
other, so a drop framing a restricted drop would carry the reader's access into a page it controls),
and control-plane responses carry `frame-ancestors 'none'` because clickjacking Delete is not. A version's preview address, `v7--blog.drop.example.com`, is a drop host like any other: one
label, so the wildcard certificate and the wildcard Ingress rule already cover it, and manager-only,
which is what leaves `blog.drop.example.com` free to always serve the live version.

**Two cookies carry identity.** `__Host-dropshelf_session` is the dashboard's. The `__Host-` prefix
means a browser will only accept it from the exact host with `Secure`, `Path=/` and no `Domain`, so a
page on a drop subdomain cannot plant or replace it. `__Secure-dropshelf_visitor` is set with
`Domain=.drop.example.com` and is what lets a signed-in member open a drop. Both are HttpOnly,
encrypted and authenticated, with the cookie kind bound into the associated data so one can never
verify as the other. Over plain http, which is local development only, the prefixes and the `Secure`
flag are dropped.

A third, `__Host-dropshelf_auth`, exists only for the seconds of a login. `docs/deployment.md` has the
table an operator wants.

**Retention and the reaper.** A drop has a policy, `retention_days` or forever, and a derived
`expires_at` that every redeploy recomputes from the deploy time. A background reaper runs every
`reaper.interval` and does four things: expires drops whose window has closed, purges the objects and
rows of drops that are soft-deleted, fails pending deploys whose lease has lapsed because the replica
holding them died, and deletes the objects of finished versions beyond the newest
`deploy.keepHistory` per drop once the grace period has passed.
Every step claims its rows with a leased `UPDATE ... RETURNING`, so several replicas can run the
reaper without doing each other's work twice.

**People.** Every member has a profile page: their picture, a short bio, their drops as the member
asking may see them, and, on your own page, the drops you have bookmarked. Any member who can see a
drop can like it, comment on it and bookmark it, through routes that resolve the drop the way the
rest of the API does, so a drop you may not see answers them as though it did not exist. Likes and
comment counts belong to the drop and are visible to everyone who can see it; a bookmark is private
to the member who made it, is listed by a route that reads the session and takes no member id at
all, and appears in nobody else's answer. An uploaded profile picture is one object per member under
`users/` in the bucket, raster only, replaced in place, and served by the control plane to signed-in
callers rather than read from the bucket by a browser.

**The MCP server is a client of the API.** Every tool at `/mcp` is an HTTP request to the API
handler in the same process, carrying the caller's own bearer token, so the MCP server holds no
store, no bucket and no deploy service, and cannot do anything the API would refuse. The OAuth server
in `internal/oauth` issues ordinary personal access tokens tied to a sign-in, so an MCP client
signed in with OAuth is, to everything past the token check, a token like any other.

## Security notes

The threat model is that users are trusted organisation members, and that every drop is arbitrary
HTML and JavaScript written by one of them and served on a sibling subdomain of the control plane.
The defences that carry the most weight, in order:

- **Object keys are constructed, never extracted.** Nothing from a zip ever touches a filesystem
  tree, so path traversal has no target. The per-segment path rules and the symlink rejection are
  additional layers.
- **The `Origin` check is the CSRF defence,** not `SameSite`. Sibling subdomains are same-site, so a
  `SameSite=Lax` cookie flows from `evil.drop.example.com` to `drop.example.com` and contributes
  nothing. Every unsafe request without a bearer token must carry an `Origin` equal to the control
  plane's; an absent `Origin` may fall back to `Sec-Fetch-Site: same-origin` and nothing else. Form
  content types are rejected with 415. What a write may declare is JSON, zip, JSON Lines for a
  collection import, and the three raster image types the avatar upload takes, and admitting those
  costs nothing: the origin check has already run by then, and none of them is a type an HTML form
  can send, so a cross-origin page asking for one needs a preflight that this API, which sends no
  CORS headers at all, never grants.
- **Frame protection on the control plane,** and none on drop hosts.
- **Two cookies, one of them `__Host-` prefixed,** with the kind bound into the encryption so a
  visitor cookie cannot be presented as a session cookie.
- **Sessions are revocable.** The admin flag is never in the cookie, renewal re-reads the user row
  and fails closed, and the control plane re-reads that row behind a 30 second in-process cache
  (spec 9.3). So disabling a user, or changing their admin flag, takes effect at once on the replica
  that made the change and within 30 seconds on every other one.
- **Slug lookup happens after authentication,** so an unauthenticated client learns nothing about
  which names exist. A signed-in one is still told that a name is taken, whoever holds it and
  whatever its visibility, because the name is taken.
- **A preview address carries no authority of its own.** `v7--blog.drop.example.com` is guessable by
  design, and every request to it is checked for the same manage rights the dashboard checks, against
  a version looked up within that drop rather than filtered afterwards. Every refusal renders the
  same page an address naming nothing gets, so it cannot be used to learn which versions exist.
- **Tokens** are shown once, stored as a SHA-256 hash, always expire, are prefixed `odp_` so secret
  scanners recognise them, and are revocable.
- **Zip handling** caps the compressed size, the per-file and total uncompressed size and the entry
  count, runs structural checks before answering 202, and rejects encrypted entries, unsupported
  compression methods and the reserved `_dropshelf/` prefix.
- **Comments and bios are text.** Trimmed, capped in bytes by `social.maxCommentBytes` and
  `profiles.maxBioBytes`, stored as given and rendered as text. Control characters other than a
  newline, a carriage return and a tab are refused.
- **Avatars are raster only and sniffed.** PNG, JPEG or WebP, decided by the bytes rather than by
  what the upload declared, one object per member, served with `nosniff` and `private` caching so a
  shared cache cannot hand one member's picture to another. SVG is refused because it is a script
  container.
- **The container** is distroless, non-root, has a read-only root filesystem and no shell, and
  `govulncheck` runs in CI against the pinned toolchain.

These risks are accepted rather than mitigated. The list is section 12 of the design document word
for word, cross references included, because a shortened accepted risk is a different risk:

- **Cookie planting on drop hosts.** A drop can set a cookie named `__Secure-dropshelf_visitor` on
  `.drop.example.com`. Because the payload is encrypted and authenticated, the attacker cannot forge
  another identity. They can plant their own valid visitor cookie, so a victim browsing other drops
  appears to be the attacker, and with the drop database on, the victim's writes on drop hosts are
  attributed to the attacker, who can then edit them. Nothing of the victim's is read: the cookie is
  not readable by a page's script, and likes, comments and the dashboard use the `__Host-` session
  cookie no drop can plant. This is accepted for an instance whose members are named colleagues,
  since every affected document carries the planter's id; the per-drop host-only cookie of D13 is the
  fix if that stops being true, and `docs/design/2026-09-29-site-database-and-realtime.md` section 3
  records the assessment. Signing out, or being disabled, ends every session that holds the member's
  cookies within thirty seconds, through `users.sessions_valid_after`.
- **SVG files can contain scripts.** They execute in the drop's own origin, the same as any HTML the
  same author could upload.
- **Any authenticated user can read any public drop's metadata and content.** A drop's owner can make
  it restricted to the people they add, as viewers or editors. The API then answers such a drop as an unknown name to
  anyone else, and the drop host tells them that it exists and who owns it, which is no more than the
  taken name above already tells them. Every visitor to a drop host is signed in, since the host
  authenticates before it resolves the name, so "public" means every member of the instance rather
  than the open internet. That, and the trust model for public drops, is by design.
- **Slug takeover.** A freed slug can be re-registered by anyone immediately (D19), so a circulated
  link may start pointing at someone else's content. The trust model accepts this.
- **Cross-domain embeds** cannot log in inside the frame (section 9.2).

Reserved slugs are the one place where the residual risk is actively narrowed: `slugs.reserved`
blocks authentication-flavoured and brand-adjacent names, because a colleague-authored page on
`login.drop.example.com` with a valid wildcard certificate is a phishing surface. Any other name can
still host a convincing page, and the trust model accepts that.

## Development

Go, the Makefile and Docker for the Compose stack's Postgres are all a backend contributor needs:
`make test`, `make run`, `make dev` and `make smoke` run against it, so `make compose-backends`
first. The dashboard is a separate npm project under `web/`, and the Go build does not depend on it:
when `internal/web/dist` holds no build, the binary serves a committed placeholder page that says to
run `make web`, so a checkout where nobody has ever run Node still builds, tests and lints.

| Target | What it does |
| --- | --- |
| `make dev` | The Go server on 8080 against the Compose Postgres (`make compose-backends` first) with local files, plus Vite on 5173. Open <http://drop.localhost:5173>; Vite proxies `/api`, `/auth`, `/docs`, `/openapi.json` and `/llms.txt` to the Go side and rewrites `Origin` so the CSRF rule holds. |
| `make test` | `go test ./... -race`, using Go's test cache, so only packages whose code changed run again; `go clean -testcache` forces a full run. Needs the Compose stack's Postgres, `make compose-backends` first; every store-backed test runs on a schema of its own there. No browser. |
| `make lint` | `golangci-lint` at the version the Makefile pins, installed if missing. |
| `make cli-dist` | The CLI's release archives in `dist/cli/`, for every platform a release ships, with `SHA256SUMS`, signed into `SHA256SUMS.sig` when `DROPSHELF_RELEASE_SIGNING_KEY` holds the release key. |
| `make release-key` | Prints a new release signing key pair. Once, before the first release, run it twice: both public keys go into `release.TrustedKeys` (`internal/release/release.go`), the first private key into the repository secret `DROPSHELF_RELEASE_SIGNING_KEY`, and the second, the spare, offline. The release workflow refuses to publish a CLI whose `SHA256SUMS` no trusted key signed. |
| `make web-test` | The dashboard's Vitest suite. |
| `make web-lint` | `oxlint --deny-warnings` with the `jsx-a11y` plugin, then `tsc -b --noEmit`. |
| `make e2e` | Playwright against a running `dex` stack, on Chromium and Firefox. Run `make compose-dex` first. |
| `make load` | The k6 acceptance gate against a running `dex` stack. |
| `make smoke` | A whole deploy-and-serve cycle against a locally built binary, with curl, on a schema of its own on the Compose Postgres (`make compose-backends` first). |
| `make image` | The distroless image for the local platform. |
| `make chart-lint` | `helm lint` over the chart, the deployment values asserted in what its defaults render, then every render the chart must refuse, each of which has to fail with its own message. |
| `make chart-install` | Installs the chart on a kind cluster named `dropshelf` with `ct install`, runs `helm test` and uninstalls, after `make image IMAGE=ghcr.io/dropshelf/dropshelf VERSION=ci`. Needs chart-testing's `/etc/ct` files; the Makefile says how a laptop gets them. |
| `make chart-package` | Packages the chart for `VERSION`, a git tag, with `IMAGE` as its `image.repository`, into `CHART_DIST`. |
| `make chart-push` | Packages the chart, then pushes it to the OCI registry beside the image. The release workflow's target. |
| `make chart-verify` | Reads a chart back, the published one or `CHART_REF`, and fails unless its version, `appVersion` and `image.repository` match `VERSION` and `IMAGE`. |
| `make openapi-check` | Regenerates `api/openapi.yaml` and fails if the checked-in copy moved. After `make openapi`, run `make web-api-types` and `make client-types` too. |
| `make web-api-types` | Regenerates the dashboard's API types, `web/src/api/schema.d.ts`, from `api/openapi.yaml` with openapi-typescript. |
| `make web-api-types-check` | Regenerates those types and fails if the checked-in copy moved. |
| `make client-types` | Regenerates the CLI client's API types, `internal/client/types.gen.go`, from `api/openapi.yaml`. |
| `make client-types-check` | Regenerates those types and fails if the checked-in copy moved. |

Two toolchains are pinned, and the pin is the point in both cases.

**Go.** `go.mod` carries a `toolchain` directive naming a full patch version, the Dockerfile's build
stage names the same patch, and `internal/toolchaincheck` fails `make test` if the two ever disagree
or if a workflow overrides either. So `make test` and CI run on the pinned toolchain rather than on
whatever Go a contributor happens to have, which means a contributor with an older Go will see it
download one. Moving the pin is two edits, `go.mod` and the Dockerfile, plus a passing `make test`.
It is worth moving promptly: the toolchain the pipeline used before the pin existed carried 24
standard-library vulnerabilities, all of them fixed in patches that had already been released, so a
stale pin is the failure mode here and a fresh one is not. `make vulncheck` scans the pinned
toolchain deliberately, because that is the toolchain that ships.

**Node.** The dashboard's line is named in `web/package.json`'s `engines` entry and promoted from a
warning to an `npm ci` failure by `web/.npmrc`'s `engine-strict=true`, and the Dockerfile's web stage
and CI's web job use the same major. `engines` on its own is only a warning, which is exactly the
quiet drift the pin exists to prevent.

The design documents and the implementation plans that built v0 and everything after it are
written and kept locally, at `docs/design/` and `docs/plans/`, and are not carried in the history.
The code cites a design by its date and section, and what was decided lives in the commits themselves.

## Stability and compatibility

The `0.x` line makes no compatibility promise: a minor may change any of it. From `1.0`, the public
surface is `/api/v1` and its representations, the configuration keys and the environment variable
derived from each, the image's two writable mounts and two probe paths, and the Helm chart's values.
A breaking change to any of them is a major version. The dashboard's markup, the metric names and the
shapes of log lines are not covered.

## License

Apache-2.0. See `LICENSE`.
