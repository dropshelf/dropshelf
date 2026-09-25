# dropshelf

dropshelf is internal static site hosting for one organisation: drop a folder of built files into the
dashboard and it comes back as `https://<name>.drop.example.com`, reachable only by signed-in members,
and gone again after its retention period unless you pin it.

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

For the real login flow, with two cookies, the CSRF rules and a genuine OIDC redirect chain:

```bash
make compose-dex
```

Same address, now behind a local Dex. Sign in as `admin@example.com` with the password `password`,
or as `user@example.com` with the same password to see the non-admin view. Dex's storage is in
memory, so a restart of that container starts from a clean slate. Tear either stack down with
`make compose-down`, which removes the volumes too, so it takes the database and every deployed site
with it.

Two targets for a stack you want to keep. `make compose-recreate` replaces the app container and
nothing else, which is the fix if a stack that was stopped and started comes back answering
`not ready: spool: ... permission denied` and refusing every deploy: section 6 of
[the runbook](docs/runbook.md) explains that one. `make compose-logs` prints every container's log.

**About `*.localhost`.** Site addresses are subdomains, so `lunch-votes.drop.localhost:8080` has to
resolve. Chrome, Firefox and Edge apply the `*.localhost` rule internally and need no
configuration. Safari relies on the operating system's resolver, which does the same on current
macOS (verified on macOS 26) but not on older releases. `curl` does not apply the rule at all, so
reach a site with `--resolve`:

```bash
curl -sS --resolve lunch-votes.drop.localhost:8080:127.0.0.1 http://lunch-votes.drop.localhost:8080/
```

If your browser or resolver does not cooperate, the fallbacks are a hosts entry per name
(`127.0.0.1 lunch-votes.drop.localhost`, which has to be added for each site) or a wildcard rule in
a local resolver, for example dnsmasq with `address=/drop.localhost/127.0.0.1`.

## For agents

An agent needs three things, and all three are served by the instance itself rather than living only
in this repository.

- `GET /docs/agents.md` is the short imperative guide: get a token, zip, one POST, poll, redeploy,
  change retention, delete. It is served from the binary, so it always matches the running version.
- `skills/dropshelf/SKILL.md` in this repository is the same text with Agent Skills frontmatter, so it
  drops into Claude Code, Codex, Cursor and similar tools unchanged. A test keeps the two copies
  identical.
- `GET /openapi.json` is the OpenAPI 3.1 document generated from the route table, and `GET /docs`
  renders it. `GET /llms.txt` points at the other two.

The whole lifecycle is three calls with a personal access token. Further down, the guide gives
drafts, versions and preview a section of their own, another to likes, comments and bookmarks, and
covers rename, visibility and a member's profile alongside retention and deletion:

```bash
curl -sS -X POST "$DROPSHELF_URL/api/v1/sites?slug=lunch-votes&retention=30d" \
  -H "Authorization: Bearer $DROPSHELF_TOKEN" -H "Content-Type: application/zip" --data-binary @site.zip
curl -sS "$DROPSHELF_URL/api/v1/deploys/$DEPLOY_ID?wait=30s" -H "Authorization: Bearer $DROPSHELF_TOKEN"
curl -sS -X DELETE "$DROPSHELF_URL/api/v1/sites/lunch-votes" -H "Authorization: Bearer $DROPSHELF_TOKEN"
```

The first answers 202 with a deploy id and the site URL, the second long-polls until the deploy is
terminal, and the third frees the name. Tokens are created by a person in the dashboard under
Tokens; a token cannot mint another token.

## Deploying it

`docs/deployment.md` is the operator's guide: prerequisites, the image, Kubernetes, the identity
provider, every configuration key, the single-host shape and upgrades.

The short version. One image, `ghcr.io/<owner>/dropshelf:<version>`, built from
`gcr.io/distroless/static:nonroot` for `linux/amd64` and `linux/arm64`. It carries no shell, runs as
UID 65532 and expects a read-only root filesystem with two writable mounts, `server.spoolDir` for
uploads and `cache.dir` for the object cache. The recommended install is the Helm chart at
`oci://ghcr.io/<owner>/charts/dropshelf`, published at the same version as the image, with a `config`
value that is rendered verbatim into the server's configuration file. The `deploy/k8s` Kustomize
base is the reference rendering of the same decisions, with a `postgres` overlay of two replicas
behind a RollingUpdate and a `sqlite` overlay of one replica on a PersistentVolumeClaim, and CI
asserts the same values in both the chart and the base. Configuration is one YAML file whose every
key also has a derived environment variable (`server.baseDomain` becomes
`DROPSHELF_SERVER_BASE_DOMAIN`), so a container can be configured entirely from the environment with
no file at all, and secrets never go in the file.

## How it works

**Immutable deploys.** A deploy uploads every file under
`sites/<siteId>/<deployId>/` in the bucket, writes a manifest beside them, and then flips the site's
`current_deploy_id` in one transaction. Nothing is ever overwritten in place, so the object cache and
the manifest cache need no invalidation, a 304 is answered from the manifest without touching the
bucket, and the previous version keeps serving until the new one is live. An upload sent with
`publish=false` finishes as a draft instead, and any kept version can be made live again, so the
pointer may move backwards as well as forwards. The old deploy's objects are deleted by the reaper
once the site holds more than `deploy.keepHistory` finished versions and a grace period has passed.

**Two caches per replica.** Parsed manifests stay in memory, because the handler consults one on
every request to resolve the path and answer a 304 or a 404 without touching the bucket. Object
bytes are cached on a local disk volume, `cache.dir`, as files named by the hash of their object
key: a byte-bounded LRU with an in-memory index, filled once per key however many visitors miss it
at the same moment, and never able to fail a request, since a cache error falls through to the
bucket. Both caches are per replica and disposable.

**Two host classes.** `drop.example.com` is the control plane: the dashboard, the API, the login
routes and the discovery routes. `*.drop.example.com` is a site host, and the router classifies a
request by comparing its host with `server.baseDomain`. The two share a listener and share nothing
else: a site host never reads the dashboard cookie, the control plane never reads the visitor
cookie, site responses carry no frame restrictions because embedding one site in another is a
feature, and control-plane responses carry `frame-ancestors 'none'` because clickjacking Delete is
not. A version's preview address, `v7--blog.drop.example.com`, is a site host like any other: one
label, so the wildcard certificate and the wildcard Ingress rule already cover it, and manager-only,
which is what leaves `blog.drop.example.com` free to always serve the live version.

**Two cookies carry identity.** `__Host-dropshelf_session` is the dashboard's. The `__Host-` prefix
means a browser will only accept it from the exact host with `Secure`, `Path=/` and no `Domain`, so a
page on a site subdomain cannot plant or replace it. `__Secure-dropshelf_visitor` is set with
`Domain=.drop.example.com` and is what lets a signed-in member open a site. Both are HttpOnly,
encrypted and authenticated, with the cookie kind bound into the associated data so one can never
verify as the other. Over plain http, which is local development only, the prefixes and the `Secure`
flag are dropped.

A third, `__Host-dropshelf_auth`, exists only for the seconds of a login. `docs/deployment.md` has the
table an operator wants.

**Retention and the reaper.** A site has a policy, `retention_days` or pinned, and a derived
`expires_at` that every redeploy recomputes from the deploy time. A background reaper runs every
`reaper.interval` and does four things: expires sites whose window has closed, purges the objects and
rows of sites that are soft-deleted, fails pending deploys whose lease has lapsed because the replica
holding them died, and deletes the objects of finished versions beyond the newest
`deploy.keepHistory` per site once the grace period has passed.
Every step claims its rows with a leased `UPDATE ... RETURNING`, so several replicas can run the
reaper without doing each other's work twice.

**People.** Every member has a profile page: their picture, a short bio, their sites as the member
asking may see them, and, on your own page, the sites you have bookmarked. Any member who can see a
site can like it, comment on it and bookmark it, through routes that resolve the site the way the
rest of the API does, so a site you may not see answers them as though it did not exist. Likes and
comment counts belong to the site and are visible to everyone who can see it; a bookmark is private
to the member who made it, is listed by a route that reads the session and takes no member id at
all, and appears in nobody else's answer. An uploaded profile picture is one object per member under
`users/` in the bucket, raster only, replaced in place, and served by the control plane to signed-in
callers rather than read from the bucket by a browser.

## Security notes

The threat model is that users are trusted organisation members, and that every site is arbitrary
HTML and JavaScript written by one of them and served on a sibling subdomain of the control plane.
The defences that carry the most weight, in order:

- **Object keys are constructed, never extracted.** Nothing from a zip ever touches a filesystem
  tree, so path traversal has no target. The per-segment path rules and the symlink rejection are
  additional layers.
- **The `Origin` check is the CSRF defence,** not `SameSite`. Sibling subdomains are same-site, so a
  `SameSite=Lax` cookie flows from `evil.drop.example.com` to `drop.example.com` and contributes
  nothing. Every unsafe request without a bearer token must carry an `Origin` equal to the control
  plane's; an absent `Origin` may fall back to `Sec-Fetch-Site: same-origin` and nothing else. Form
  content types are rejected with 415. What a write may declare is JSON, zip and the three raster
  image types the avatar upload takes, and admitting those three costs nothing: the origin check has
  already run by then, and an image type is not one an HTML form can send, so a cross-origin page
  asking for one needs a preflight that this API, which sends no CORS headers at all, never grants.
- **Frame protection on the control plane,** and none on site hosts.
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
  a version looked up within that site rather than filtered afterwards. Every refusal renders the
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

- **Cookie planting on site hosts.** A site can set a cookie named `__Secure-dropshelf_visitor` on
  `.drop.example.com`. Because the payload is encrypted and authenticated, the attacker cannot forge
  another identity. They can plant their own valid visitor cookie, so a victim browsing other sites
  may appear to be the attacker. In v0 the visitor identity only gates access, so the impact is nil.
  Before v2 makes that identity authoritative (the identity API and document database writes), the
  per-site host-only cookie described in D13 must be adopted: a visitor without a valid `__Host-`
  cookie on the site host is bounced to the control plane, which mints a one-time code bound to that
  host, and the site's reserved callback path sets a host-only cookie. The v2 doc carries this as a
  prerequisite.
- **SVG files can contain scripts.** They execute in the site's own origin, the same as any HTML the
  same author could upload.
- **Any authenticated user can read any public site's metadata and content.** A site's owner can make
  it private, or restricted to named addresses. The API then answers such a site as an unknown name to
  anyone else, and the site host tells them that it exists and who owns it, which is no more than the
  taken name above already tells them. Every visitor to a site host is signed in, since the host
  authenticates before it resolves the name, so "public" means every member of the instance rather
  than the open internet. That, and the trust model for public sites, is by design.
- **Slug takeover.** A freed slug can be re-registered by anyone immediately (D19), so a circulated
  link may start pointing at someone else's content. The trust model accepts this.
- **Cross-domain embeds** cannot log in inside the frame (section 9.2).

Reserved slugs are the one place where the residual risk is actively narrowed: `slugs.reserved`
blocks authentication-flavoured and brand-adjacent names, because a colleague-authored page on
`login.drop.example.com` with a valid wildcard certificate is a phishing surface. Any other name can
still host a convincing page, and the trust model accepts that.

## Development

Go and the Makefile are all a backend contributor needs. The dashboard is a separate npm project
under `web/`, and the Go build does not depend on it: when `internal/web/dist` holds no build, the
binary serves a committed placeholder page that says to run `make web`, so a checkout where nobody
has ever run Node still builds, tests and lints.

| Target | What it does |
| --- | --- |
| `make dev` | The Go server on 8080 with sqlite and local files, plus Vite on 5173. Open <http://drop.localhost:5173>; Vite proxies `/api`, `/auth`, `/docs`, `/openapi.json` and `/llms.txt` to the Go side and rewrites `Origin` so the CSRF rule holds. |
| `make test` | `go test ./... -race`. Hermetic by design: no Docker, no network, no browser. |
| `make lint` | `golangci-lint` at the version the Makefile pins, installed if missing. |
| `make web-test` | The dashboard's Vitest suite. |
| `make web-lint` | `oxlint --deny-warnings` with the `jsx-a11y` plugin, then `tsc -b --noEmit`. |
| `make e2e` | Playwright against a running `dex` stack, on Chromium and Firefox. Run `make compose-dex` first. |
| `make load` | The k6 acceptance gate against a running `dex` stack. |
| `make smoke` | A whole deploy-and-serve cycle against a locally built binary, with curl. |
| `make image` | The distroless image for the local platform. |
| `make k8s-render` | Renders both Kustomize overlays and both chart shapes and asserts the deployment values in what came out. |
| `make chart-lint` | `helm lint` over the chart, then every render the chart must refuse, each of which has to fail with its own message. |
| `make chart-install` | Installs the chart on a kind cluster named `dropshelf` with `ct install`, runs `helm test` and uninstalls, after `make image IMAGE=ghcr.io/dropshelf/dropshelf VERSION=ci`. Needs chart-testing's `/etc/ct` files; the Makefile says how a laptop gets them. |
| `make chart-package` | Packages the chart for `VERSION`, a git tag, with `IMAGE` as its `image.repository`, into `CHART_DIST`. |
| `make chart-push` | Packages the chart, then pushes it to the OCI registry beside the image. The release workflow's target. |
| `make chart-verify` | Reads a chart back, the published one or `CHART_REF`, and fails unless its version, `appVersion` and `image.repository` match `VERSION` and `IMAGE`. |
| `make openapi-check` | Regenerates `api/openapi.yaml` and fails if the checked-in copy moved. |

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
