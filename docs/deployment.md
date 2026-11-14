# Deploying dropshelf

This is the operator's guide: what has to exist before you start, what the image expects, how to
apply the Kubernetes manifests, how to point it at an identity provider, every configuration key, how
to run it on a single host without Kubernetes, and how to upgrade.

One thing to read before anything else, because it is the trap that eats data rather than a
preference.

> **`server.spoolDir` is emptied at every startup, deliberately.** A spool file belongs to a deploy
> that the replica which created it can no longer finish, so the directory is cleared before the
> first request. It follows that the `fs` blob root may not sit inside the spool directory.
> Configuration validation refuses that nesting at startup and names the setting, so you cannot reach
> it by accident any more. It used to be reachable, and the failure was silent: the server deleted
> the blob root, reported itself ready, served the dashboard, and failed its first deploy. Postgres
> and S3 keep nothing on this filesystem, so a deployment on those two is not exposed at all.

> **`cache.dir` is also disposable and required.** Its object and temporary files are cleared at
> startup. It may not equal, contain, or be contained by `server.spoolDir` or `storage.fs.root`.
> Validation names both settings when they overlap. Give the cache its own writable volume and never
> put durable data there.

## 1. Prerequisites

**DNS.** Two records to whatever fronts the service, usually your Ingress controller's load balancer:
`drop.example.com` for the control plane, and a wildcard `*.drop.example.com` for the drops. A
wildcard matches one DNS label, which is exactly what a slug is, so nothing is lost by it.

**A wildcard certificate** covering both names, in a Secret called `dropshelf-tls` in the namespace.
There are two supported ways to get it, and they are alternatives rather than layers:

- **cert-manager with a DNS-01 `ClusterIssuer`.** The chart's Certificate requests exactly this, for
  the two names above, from the issuer `ingress.tls.certManager.issuerRef` names (`letsencrypt-dns` by
  default). Point it at your cluster's issuer. It must be DNS-01: a wildcard cannot be issued through HTTP-01 at
  all, because there is no single host to serve the challenge from.
- **A certificate you supply yourself,** from your own PKI or from a load balancer. Create the
  Secret out of band and name it in `ingress.tls.existingSecret`; the chart then renders no
  Certificate. Leave the Ingress annotations exactly as they are.

What not to do is add a `cert-manager.io/cluster-issuer` annotation to the Ingress. That makes
cert-manager's ingress-shim create a second `Certificate` for the same `dropshelf-tls` Secret, and two
owners of one Secret is a conflict over renewal rather than a redundancy. The Ingress carries no
issuer annotation in either arrangement.

**Object storage.** An S3 bucket (or MinIO or another S3-compatible store), a Google Cloud Storage
bucket, or an Azure Blob container. Pick one with `storage.driver`; an instance uses exactly one, and
the blocks for the other drivers are ignored. dropshelf never creates the bucket or container: create
it yourself and give the instance read and write access to it. The `fs` driver exists and is for a
single host, not for a replicated deployment.

- **S3.** Credentials come from the standard AWS chain, so IRSA or workload identity on the
  ServiceAccount is the preferred route and `AWS_ACCESS_KEY_ID` and `AWS_SECRET_ACCESS_KEY` are the
  fallback. Readiness runs `HeadBucket`, so the role needs `s3:ListBucket`.
- **Google Cloud Storage** (`driver: gcs`, `storage.gcs.bucket`). Credentials come from Application
  Default Credentials. On GKE, use Workload Identity: annotate the ServiceAccount with
  `iam.gke.io/gcp-service-account: <gsa>@<project>.iam.gserviceaccount.com`, allow it with
  `gcloud iam service-accounts add-iam-policy-binding <gsa>@<project>.iam.gserviceaccount.com
  --role roles/iam.workloadIdentityUser --member "serviceAccount:<project>.svc.id.goog[<namespace>/dropshelf]"`,
  and grant the Google service account `roles/storage.objectAdmin` on the bucket. Readiness lists one
  object under the prefix, so it needs no `storage.buckets.get`, passes on an empty bucket and fails on
  a missing one. `storage.gcs.endpoint` is for an emulator only and turns authentication off.
- **Azure Blob Storage** (`driver: azure`, `storage.azure.account`, `storage.azure.container`).
  Credentials come from `DefaultAzureCredential`. On AKS, use Workload Identity: a user-assigned
  identity with a federated credential for the `dropshelf` ServiceAccount, the ServiceAccount annotated
  with `azure.workload.identity/client-id: <client id>`, the pods labelled
  `azure.workload.identity/use: "true"` (the chart's `podLabels`), and Storage Blob Data Contributor on
  the container. Outside Azure, put `DROPSHELF_STORAGE_AZURE_CONNECTION_STRING` in the Secret instead.
  Readiness lists one blob under the prefix, so it passes on an empty container and fails on a missing
  one.

**A metadata database.** Postgres 14 or later. It is required: dropshelf has no embedded database,
and a configuration with no `database.url` refuses to start. The Compose stack ships one for a
laptop.

**An OIDC client** at your identity provider. Section 4 covers Auth0 and section 5 covers the others.
You can also run with `auth.provider: none`, which means no sign-in at all, every request acting as
one synthetic local admin, and every drop open to anyone who can reach the service. That is a trusted
network or an authenticating proxy in front, and the dashboard says so with a permanent banner.

Kubernetes 1.28 or later.

## 2. The image

```
ghcr.io/<owner>/dropshelf:<version>
```

Built for `linux/amd64` and `linux/arm64` from `gcr.io/distroless/static:nonroot`. The base carries a
CA bundle, which OIDC discovery and S3 over HTTPS both need, and nothing else: no shell, no package
manager, no `curl`. Its measured size when this was written was 10.0 MiB compressed and 30.1 MiB
unpacked.

- **Entrypoint** is `/dropshelf-server`, with the default command `serve`. The other subcommands are
  `version`, `migrate`, `openapi` and the operator toolbox: the drop verbs (`list`, `get`, `versions`, `publish`, `retention`,
  `visibility`, `transfer`, `rm`), `users`, `tokens` and `demo`.
- **`DROPSHELF_CONFIG`** names the configuration file. There is no default: with the variable unset and
  no `--config` flag, dropshelf reads no file at all and runs on defaults plus environment variables,
  which is what lets a container be configured entirely from its environment.
- **UID 65532**, group 65532, and the image sets `USER 65532:65532` itself. Run it with
  `runAsNonRoot`.
- **A read-only root filesystem** is what every deployment here uses. Two writable mounts are
  required: `server.spoolDir`, where deploys spool their uploads, and `cache.dir`, where the object
  cache keeps the files it serves. Both are emptied at startup. The `fs` storage driver also needs
  writable storage for its blobs when enabled.
- **Ports** 8080 for the application and 9090 for `/metrics`. The metrics listener is separate by
  design and `/metrics` is never routed on 8080, so an Ingress cannot expose it.
- **No healthcheck** is defined, and one cannot be: an exec probe has nothing to run in a distroless
  image. Use HTTP probes against `/healthz` and `/readyz`, both of which are matched by path on any
  host, so no `Host` header trick is needed.
- **Version reporting.** `VERSION` and `COMMIT` are build arguments, because `.dockerignore` excludes
  `.git` and the build has no repository to ask. An image built without them reports `dev (none)`
  from `dropshelf-server version` and in the `dropshelf_build_info` metric.

**Which tags a release publishes.** A `v*` tag on the repository builds and pushes the
multi-architecture image under that tag name unchanged, so `v0.1.0` is published as `v0.1.0`. Whether
`:latest` moves depends on the tag:

- **A release,** `vMAJOR.MINOR.PATCH` and nothing more, publishes its own tag and `:latest`, on the
  same build, so both names are one digest. The release run reads that back from the registry and
  fails if `:latest` is not the index it just pushed.
- **A pre-release,** anything with a suffix such as `v0.1.0-rc.1`, publishes its own tag alone.
  `:latest` is not touched and still names whatever it named before, so a candidate is never served
  to somebody who pulled the default tag, and a candidate cut after a release cannot replace it.
  Deploying a candidate means naming its tag; there is no channel to subscribe to.

`:latest` is the only tag a release re-points. A version tag is written by the single run its git tag
triggers, so pointing one somewhere else means moving the git tag and releasing again, and no
workflow here deletes a published tag.

## 3. Kubernetes

The recommended install is the Helm chart, published to the same registry as the image:

```bash
kubectl create namespace dropshelf
kubectl -n dropshelf create secret generic dropshelf-secrets \
  --from-literal=DROPSHELF_DATABASE_URL='postgres://dropshelf:...@host:5432/dropshelf?sslmode=require' \
  --from-literal=DROPSHELF_AUTH_OIDC_CLIENT_SECRET='...' \
  --from-literal=DROPSHELF_AUTH_SESSION_SECRETS="$(openssl rand -hex 32)" \
  --from-literal=AWS_ACCESS_KEY_ID='...' \
  --from-literal=AWS_SECRET_ACCESS_KEY='...'
helm install dropshelf oci://ghcr.io/<owner>/charts/dropshelf --version <version> -n dropshelf -f values.yaml
```

`values.yaml` is yours: at minimum `config.server.baseDomain`, `config.server.publicBaseURL`,
`config.server.trustedProxies`, the storage bucket and region, the OIDC issuer and client id, and
`config.auth.admins.emails`. The `config` block is rendered verbatim into the ConfigMap, so section 6
of this guide is the reference for every key under it. Everything outside `config` shapes Kubernetes
objects, and `helm show values oci://ghcr.io/<owner>/charts/dropshelf --version <version>` prints the
defaults with the comment each one carries. The chart creates no Secret and no Namespace, and every
key of `secrets.existingSecret` becomes an environment variable in the pods.

The bucket needs credentials. The preferred route is workload identity: leave the two `AWS_` keys
out of the Secret and give the ServiceAccount the identity through `serviceAccount.annotations`, an
IRSA role (`eks.amazonaws.com/role-arn`) or your platform's equivalent, which the S3 driver picks up
through the standard AWS credential chain. The two keys in the command above are the fallback, for
a cluster with no workload identity.

The chart runs Postgres only. A values file from before 2026-09-29 that still sets
`persistence.enabled` or `config.database.driver: sqlite` fails at render time with a message naming
the key; the single-replica SQLite shape and its claim are gone. A claim an earlier release kept is
left in place. With the `fs` storage driver it holds every drop's files as well as the old database,
so copy out what you need before `kubectl -n dropshelf delete pvc dropshelf-data` removes it. Two
replicas behind a RollingUpdate is the default, and `replicaCount: 1` is fine for a small install,
since the database is shared; below two replicas the chart renders no PodDisruptionBudget, because a
budget on one replica would block every node drain.

The chart still accepts the `fs` storage driver, as a single-replica choice that is not durable: the
chart mounts no volume for it, so its root has to sit on the spool `emptyDir`, beside
`server.spoolDir` rather than inside it (for example `server.spoolDir: /tmp/dropshelf/spool` and
`storage.fs.root: /tmp/dropshelf/blobs`), and every deployed file goes with the pod. The kind install
test runs that way. Use `s3` for anything that has to survive a restart.

**Demo drops.** `demo.install: true` installs public demo drops, kept forever, on the first install and
never on an upgrade: `demo-welcome`, a page that greets the visitor by name; when
`config.platform.db.enabled` is true, `demo-all-hands`, a live all-hands Q&A board; and when
`config.platform.assets.enabled` is true as well, `demo-photo-wall`, a month-by-month cork photo wall
whose visitors pin their own photos. The photo wall ships twelve photos, about 1 MB, in the binary. A `post-install`
hook runs `dropshelf-server demo install` with the release's ConfigMap, Secret and ServiceAccount; the drops
are owned by a system user, `dropshelf demo`, that is disabled from the start and can never sign in.
Helm does not wait for the server pods before a `post-install` hook, so with `migrations.mode:
startup` the Job migrates an empty database itself, under the same lock the servers take. The option
is refused with `config.storage.driver: fs`, because the Job's files would land on its own pod. An
admin removes a demo from its page in the dashboard or from inside the cluster with `kubectl -n dropshelf exec
deploy/dropshelf -- /dropshelf-server rm demo-welcome --yes`; a removed demo stays removed, and
`dropshelf-server demo install --again` brings a missing one back (runbook section 12).

GitHub creates a package private on its first push, the chart's as well as the image's. Until the
owner makes both public in the package settings, `helm install` needs `helm registry login ghcr.io`
first, and the pods cannot pull the image at all, because the chart names no image pull secret.

The chart never sets `image.tag` to a moving tag: it defaults to the chart's own `appVersion`, which
is the release the chart was published with, and a render with `latest` or any other floating tag
the chart names, such as `dev` or `main`, fails. An empty `image.tag` is the default and renders the
`appVersion`, so only a chart with no `appVersion` refuses it, and a packaged chart always has one.
One guard fails a render too: a values file that still names `config.database.driver: sqlite` or
`persistence.enabled`, both of which the chart no longer has. A render also fails on
`cert-manager.io/cluster-issuer`, `cert-manager.io/issuer` or `kubernetes.io/tls-acme` in
`ingress.annotations`, because each makes ingress-shim create a second Certificate for the TLS
Secret. The chart's own Certificate object is the one certificate mechanism, and
`ingress.tls.existingSecret` replaces it: name a wildcard Secret you manage and the chart renders no
Certificate, whatever `ingress.tls.certManager.enabled` says. With `ingress.className: nginx` the
body-size and timeout annotations come from `ingress.nginx` and win over the same keys in
`ingress.annotations`.

`helm test dropshelf -n dropshelf` runs a pod that asks the Service for `/readyz`.

Drops are immutable and the store is shared, which is why two versions of the server can serve side
by side for the length of a rolling update.

**The Ingress** carries no annotations by default, because no controller is assumed. With
`ingress.className: nginx` the chart adds ingress-nginx's body-size and timeout annotations from
`ingress.nginx` (`proxyBodySize`, `proxyReadTimeout`, `proxySendTimeout`).

The body size must exceed `deploy.maxZipBytes`, which is 100 MiB by default. The two timeouts must
cover `server.timeouts.upload`, 15 minutes by default, which also covers the long poll on
`GET /deploys/{id}?wait=`. Add an `ingressClassName` if the cluster has no default class. The backend
port is named rather than numbered in both rules, so no route there can reach the metrics listener.

**HTTP/2 at the edge is required when `platform.db` is on.** Each open tab holds one server-sent
event stream per synced collection, and browsers allow about six HTTP/1.1 connections per host, so
two synced collections in three tabs would starve a drop's own page loads on HTTP/1.1. The chart's
Ingress serves HTTP/2 with TLS as ingress-nginx does by default; the Compose stack is plain HTTP/1.1
and carries that limit, which is fine for one developer and no more.

Every drop host reserves `/_dropshelf/` for the platform routes and the client module
(`/_dropshelf/dropshelf.js`): no deploy can occupy a path under it, and the Ingress routes it to the
same backend as the rest of the drop host, so nothing is added for it.

`/mcp`, the MCP server for agents, the OAuth routes MCP clients sign in through (`/oauth/authorize`,
`/oauth/token`) and the two OAuth metadata documents under `/.well-known/` are control-plane routes
like `/api/v1`, so the control-plane host's rule already routes them and needs nothing added.

**OAuth for MCP clients.** With `auth.provider: oidc`, the instance is also a small OAuth server, so
Claude Code and Codex sign in with a browser instead of a pasted token (design 2026-10-03). It
needs nothing inbound beyond what members already reach: the browser step and every request the
clients make come from the member's own machine, so an instance reachable only over the VPN works.
Outbound, each replica fetches the allowed clients' metadata documents from `claude.ai` and
`chatgpt.com` over HTTPS, honouring `HTTPS_PROXY`; an instance with no way out can pin each client in
`auth.oauth.clients` instead, with its `name` and `redirectURIs`, and then fetches nothing. Chat apps
hosted by Anthropic or OpenAI connect from those companies' networks and are not covered: they need
the instance reachable from there. Set `auth.oauth.enabled: false` to keep personal access tokens
as the only way in. Two limits apply to files written inline through `write_drop_files`. A version
made that way carries at most 5 MB of content after decoding, and more is refused with a message
saying to give larger files by hash or to upload with the curl recipe. The MCP transport caps the
whole request at 8 MiB on the wire, which leaves room for base64 and JSON around content near
5 MB, and a request over that is refused by the transport with a bare `413` before the tool runs. The
proxy body size above is larger than both.

**The grace period and the shutdown budget go together.** `terminationGracePeriodSeconds: 60` in the
chart is sized for `server.timeouts.shutdown`, 50 seconds, which is how long an in-flight deploy gets
after SIGTERM before it is cancelled. Shortening the grace period without shortening that budget
kills deploys the server still believes it may finish. Validation also refuses a `timeouts.default`
longer than `timeouts.shutdown`, because the listeners drain on the first budget and in-flight
deploys on the second, and with the deploy budget the shorter of the two a request admitted late in
the drain would be launched and cancelled at once.

**Resources** are 250m CPU and 256Mi memory requested, with a 512Mi memory limit and no CPU limit.
The memory limit is what the manifest cache size is chosen against: the process reads its cgroup
memory limit at startup and sets Go's soft memory limit to 80 percent of it, leaving the rest to the
page cache, goroutine stacks and the runtime's own overhead. Setting `GOMEMLIMIT` yourself overrides that, because
the runtime honours it before this code runs; either way the startup log carries a `memory limit` line
naming the value and where it came from. There is no CPU limit on purpose: a limit throttles the deploy
worker pool and the zip inflation for no benefit, since the request already reserves the share, and
the performance targets in the design document are stated for one full vCPU.

**The cache volume** is a second `emptyDir`, named `cache`, mounted at `/var/cache/dropshelf` with
`sizeLimit: 10Gi`, and the container requests `12Gi` of `ephemeral-storage`: the cache volume plus the
spool's 2Gi, since both `emptyDir`s count against the pod's ephemeral storage, so the scheduler places
the pod on a node with room for both. The chart sets `cache.maxBytes: 8GB`, below the volume on purpose:
a file a request still holds open after eviction keeps its blocks until that handle closes, and a
fill in progress takes space before it is counted, so the index under-reports the volume for moments
at a time, and a pod whose `emptyDir` exceeds its `sizeLimit` is evicted by the kubelet. Raise the two
together. Never give this volume `medium: Memory`: that is a tmpfs, and it puts the cache back in
RAM. The cache is disposable and is emptied at every startup, so a pod restart starts cold; that is
by design, and `make chart-lint` fails a render that puts a persistent volume in its place.

**Metrics** are annotated on the pod template for a Prometheus that discovers pods itself
(`prometheus.io/scrape`, `port`, `path`). Under prometheus-operator, add a ServiceMonitor and a metrics
port on the Service instead, and those annotations simply go unread. The Service publishes only
`http`, so metrics stay inside the cluster either way.

**Verifying a render** without applying it: `make chart-lint` lints the chart, asserts the deployment
values in what its defaults render as typed fields (`charts/render_test.go`), so a probe pointing at
the wrong path or a UID with an extra digit fails the check rather than passing a text search, and
then renders every setting the chart refuses.

## 4. Auth0

1. **Create a Regular Web Application.** Note the domain, the client id and the client secret.
2. **Allowed Callback URLs:** `https://drop.example.com/auth/callback`.
3. **Allowed Logout URLs:** `https://drop.example.com/`. `POST /auth/logout` clears the session and
   visitor cookies, the two that carry identity, and then redirects to the provider's logout endpoint
   with this as the `returnTo`, which Auth0 refuses unless it is allow-listed. The Cookies table in
   section 6 lists all four and says which ones a logout cannot reach.
4. **Configuration:**

   ```yaml
   auth:
     provider: oidc
     oidc:
       issuer: https://your-tenant.eu.auth0.com/
       clientId: your-client-id
       requireVerifiedEmail: true
     admins:
       emails: [you@example.com]
   ```

   The client secret and the session secrets come from the environment, never from this file.

5. **`email_verified` and enterprise connections.** dropshelf reads the standard `email_verified` claim
   from the ID token, and a claim that is absent counts as unverified: such a login is always
   refused. Database and social connections carry the claim. Where the ID token arrives
   without it, a post-login Action copies the value from the user profile:

   ```javascript
   exports.onExecutePostLogin = async (event, api) => {
     if (typeof event.user.email_verified === 'boolean') {
       api.idToken.setCustomClaim('email_verified', event.user.email_verified)
     }
   }
   ```

   This copies and never decides. `event.user.email_verified` is the provider's own answer, so a
   connection that says the address is unverified stays unverified and its login is still refused;
   the Action only carries an answer that exists into the token that dropshelf reads. Write it the
   other way, as `setCustomClaim('email_verified', true)` for connections you list, and you have
   manufactured the answer instead of copying it, which turns a directory that does not verify
   addresses into one that appears to, and appearing to is what decides which identities can sign in
   and attach to an existing account. A connection that genuinely does not verify addresses has to be
   fixed in the directory; dropshelf does not admit unverified addresses.

   Two things about the shape of this Action. `email_verified` is a standard OIDC claim rather than
   a custom one, so its name is fixed by the specification and the namespacing convention the admin
   claim below follows has nothing to say about it. And whether an Action may set a given standard
   claim at all is decided by Auth0's own restricted-claims list, so confirm `email_verified`
   against their current documentation rather than against this paragraph.

6. **Admins from roles.** Two shapes are supported, and they are additive: a listed address, or a
   configured claim carrying a configured value.

   ```yaml
   auth:
     admins:
       emails: [you@example.com]
       claim:
         name: https://drop.example.com/roles
         values: [dropshelf-admin]
   ```

   The claim name in the example is a namespaced URI, and that is a convention rather than anything
   dropshelf imposes: `IsAdmin` in `internal/auth/login.go` looks the configured name up verbatim in
   the ID token's claims, so the name to configure is whichever one your provider actually emits.
   Namespacing is worth doing because `roles` is not one of the claims OIDC defines, so an
   unqualified name can collide with a claim something else puts in the same token where a URI on a
   domain you own cannot, and because namespacing custom claims is what Auth0's own documentation
   recommends. Which names a provider will carry in an ID token, and under what conditions, is the
   provider's rule and not this repository's, so read their current documentation before you debug a
   claim that is not arriving. Add the roles with a post-login Action:

   ```javascript
   exports.onExecutePostLogin = async (event, api) => {
     api.idToken.setCustomClaim('https://drop.example.com/roles', event.authorization?.roles ?? [])
   }
   ```

   dropshelf accepts the claim as either a single string or an array of strings, which is how Auth0
   roles arrive, and a match against any configured value makes the user an admin. The flag is
   recomputed at every login and is never stored in the cookie, so removing a role takes effect the
   next time that person signs in, and disabling the account takes effect at once.

## 5. Any other OIDC provider

Entra ID, Okta, Keycloak and Dex all work the same way. Three values, and only three:

```yaml
auth:
  provider: oidc
  oidc:
    issuer: https://login.microsoftonline.com/<tenant>/v2.0
    clientId: <client id>
```

with `DROPSHELF_AUTH_OIDC_CLIENT_SECRET` in the environment. The issuer must be the value whose
`/.well-known/openid-configuration` document describes the provider; discovery runs once at startup
and a failure is fatal, so a wrong issuer is a crash loop with a clear message rather than a broken
login later. The flow is the authorization code flow with PKCE and a nonce, and `prompt` is left
unset so an existing session at the provider completes silently.

**Scopes** default to `[openid, profile, email]`. `email` is not optional: dropshelf identifies people
by address, and an identity that carries no address at all is refused rather than matched against the
other accounts that have none.

**A verified address is required.** The provider has to put `email_verified: true` in the ID token;
absent counts as unverified, and such a login is refused. `requireVerifiedEmail` stays `true`, and
validation refuses `false`. Where the claim is missing, and Entra ID does not emit it by default, add
it at the provider through a claims mapping policy or the equivalent, or set
`assumeEmailVerified: true`, which counts a token with no `email_verified` claim as verified and still
refuses one that says `false`. Set it only when your organisation controls every address the
directory admits, guest and federated users included: the address is what admin rights, shares and
account linking are keyed on. Dex emits the claim for its static password users, which is what the
development stack relies on.

**The redirect URI** to register is always `<publicBaseURL>/auth/callback`, and the post-logout URL is
`<publicBaseURL>/`.

**Restricting who may sign in** is `auth.oidc.allowedEmailDomains`, an empty list meaning any
address. It is a domain check on the verified address, not a substitute for configuring the provider's
own access rules.

## 6. Configuration reference

One YAML file, its path from `--config` or `DROPSHELF_CONFIG`. **There is no default path:** with
neither set, dropshelf reads no file and runs on the built-in defaults plus environment overrides.
Precedence is environment variables, then the file, then the defaults.

**Renamed keys.** What dropshelf hosts is now called a drop, and the keys that said site say drop:
`limits.maxSitesPerUser` is `limits.maxDropsPerUser`, and every `platform.db` key ending in `PerSite`
ends in `PerDrop`. A file or an environment variable that still names an old key stops the server at
startup with a message naming the new one, so an old setting is never silently ignored.

**The environment rule.** Join the key path with underscores, split camelCase words at each
upper-case letter keeping acronyms together, upper-case the result and prefix `DROPSHELF_`. So
`server.baseDomain` is `DROPSHELF_SERVER_BASE_DOMAIN`, `auth.oidc.clientSecret` is
`DROPSHELF_AUTH_OIDC_CLIENT_SECRET`, and `tokens.defaultTTL` is `DROPSHELF_TOKENS_DEFAULT_TTL`. List
values are comma separated. Every key below has such a variable, and the table names it.

Values in the file may also reference the environment as `${VAR}` or `${VAR:-default}`. The expansion
runs over the whole file before the YAML is parsed, comments included, so naming an unset variable
without a default is a startup error even inside a commented-out block.

**Sizes** parse as binary multiples: `100MB` is 100 MiB. **Durations** use Go syntax plus `d` for a
period of 24 hours.

Validation runs at startup and reports every problem at once rather than the first. Secrets are
redacted from logs and from the startup configuration dump.

### server

| Key | Default | Environment variable |
| --- | --- | --- |
| `server.baseDomain` | none, **required** | `DROPSHELF_SERVER_BASE_DOMAIN` |
| `server.publicBaseURL` | none, **required** | `DROPSHELF_SERVER_PUBLIC_BASE_URL` |
| `server.listen` | `:8080` | `DROPSHELF_SERVER_LISTEN` |
| `server.metricsListen` | `:9090` | `DROPSHELF_SERVER_METRICS_LISTEN` |
| `server.trustedProxies` | empty | `DROPSHELF_SERVER_TRUSTED_PROXIES` |
| `server.spoolDir` | `/tmp/dropshelf` | `DROPSHELF_SERVER_SPOOL_DIR` |
| `server.timeouts.readHeader` | `10s` | `DROPSHELF_SERVER_TIMEOUTS_READ_HEADER` |
| `server.timeouts.idle` | `2m` | `DROPSHELF_SERVER_TIMEOUTS_IDLE` |
| `server.timeouts.upload` | `15m` | `DROPSHELF_SERVER_TIMEOUTS_UPLOAD` |
| `server.timeouts.longPollMax` | `1m` | `DROPSHELF_SERVER_TIMEOUTS_LONG_POLL_MAX` |
| `server.timeouts.default` | `30s` | `DROPSHELF_SERVER_TIMEOUTS_DEFAULT` |
| `server.timeouts.shutdown` | `50s` | `DROPSHELF_SERVER_TIMEOUTS_SHUTDOWN` |

`server.timeouts.default` is also how long a request body may take to arrive, on every route that
has no budget of its own. Zip and file uploads, a database import and an MCP tool call read under
`server.timeouts.upload` instead. The deadline ends when the body does, so a long poll or a stream
that runs on afterwards is not cut short by it.

`baseDomain` is a bare hostname: no scheme, no port, no path. `publicBaseURL` must be an http or https
URL whose hostname equals `baseDomain`, with no path other than `/`, no query and no fragment. They
are a coupled pair and validation enforces it, because the router classifies a request by
`baseDomain`, so the dashboard sends `Origin: <scheme>://<baseDomain>` and a `publicBaseURL` on another
host would fail the CSRF check on every write. The origin is normalised the way a browser writes one,
host lower-cased and the scheme's default port dropped.

`trustedProxies` is a list of CIDRs whose `X-Forwarded-For` is honoured. Set it to the Ingress
controller's pod range or client IPs never reach the logs: an event record's `ip` is the connection's
address unless that address is in one of these ranges. `metricsListen` may not be empty.
`readHeader` and `idle` must be positive, because net/http reads zero as no limit and that leaves the
listener open to slowloris.

### database

| Key | Default | Environment variable |
| --- | --- | --- |
| `database.driver` | `postgres` | `DROPSHELF_DATABASE_DRIVER` |
| `database.url` | *(none, required)* | `DROPSHELF_DATABASE_URL` |
| `database.autoMigrate` | `true` | `DROPSHELF_DATABASE_AUTO_MIGRATE` |

`driver` is `postgres`. `url` is required and must be a URL with a scheme,
`postgres://user:pass@host/db?sslmode=require`; keyword DSNs are not supported, and a `file:` URL or
`driver: sqlite` is refused with a message that says the driver was removed. The value is never
echoed in a validation error, because a URL carries a password.

**Removed.** The `sqlite` driver, the `dropshelf backup` command, the chart's `persistence` values and
the Kustomize `sqlite` overlay were removed on 2026-09-29 (design `2026-09-29-remove-sqlite`). An
install that ran on SQLite has no migration path: its users, grants, tokens, comments, likes,
bookmarks, profiles and version history are not carried over, and its drops are
redeployed. The `dropshelf-data` claim either shape made is left in place for you to copy from and
delete.

### storage

| Key | Default | Environment variable |
| --- | --- | --- |
| `storage.driver` | `s3` | `DROPSHELF_STORAGE_DRIVER` |
| `storage.s3.bucket` | none, **required for s3** | `DROPSHELF_STORAGE_S3_BUCKET` |
| `storage.s3.region` | `eu-north-1` | `DROPSHELF_STORAGE_S3_REGION` |
| `storage.s3.endpoint` | empty | `DROPSHELF_STORAGE_S3_ENDPOINT` |
| `storage.s3.prefix` | empty | `DROPSHELF_STORAGE_S3_PREFIX` |
| `storage.s3.forcePathStyle` | `false` | `DROPSHELF_STORAGE_S3_FORCE_PATH_STYLE` |
| `storage.s3.checksums` | `auto` | `DROPSHELF_STORAGE_S3_CHECKSUMS` |
| `storage.fs.root` | `/data/blobs` | `DROPSHELF_STORAGE_FS_ROOT` |
| `storage.gcs.bucket` | none, **required for gcs** | `DROPSHELF_STORAGE_GCS_BUCKET` |
| `storage.gcs.prefix` | empty | `DROPSHELF_STORAGE_GCS_PREFIX` |
| `storage.gcs.endpoint` | empty, an emulator only | `DROPSHELF_STORAGE_GCS_ENDPOINT` |
| `storage.azure.account` | none, **required for azure** without a connection string or endpoint | `DROPSHELF_STORAGE_AZURE_ACCOUNT` |
| `storage.azure.container` | none, **required for azure** | `DROPSHELF_STORAGE_AZURE_CONTAINER` |
| `storage.azure.prefix` | empty | `DROPSHELF_STORAGE_AZURE_PREFIX` |
| `storage.azure.endpoint` | empty | `DROPSHELF_STORAGE_AZURE_ENDPOINT` |
| `storage.azure.connectionString` | empty, a secret | `DROPSHELF_STORAGE_AZURE_CONNECTION_STRING` |

`driver` is `s3`, `fs`, `gcs` or `azure`, and only that driver's keys are read. On `azure`, `endpoint`
is the full https service URL, which names the account, for a sovereign cloud; Azurite and any
store reached without Entra ID use `connectionString` instead. Set `endpoint` and `forcePathStyle: true` for MinIO. `checksums` is `auto`,
`whenRequired` or `whenSupported`: `auto` means the AWS SDK's own default on AWS and `whenRequired`
when an endpoint is set, which is what keeps older S3-compatible stores working. On `fs`, `root` may
not be inside `server.spoolDir`.

### auth

| Key | Default | Environment variable |
| --- | --- | --- |
| `auth.provider` | `oidc` | `DROPSHELF_AUTH_PROVIDER` |
| `auth.oidc.issuer` | none, **required for oidc** | `DROPSHELF_AUTH_OIDC_ISSUER` |
| `auth.oidc.clientId` | none, **required for oidc** | `DROPSHELF_AUTH_OIDC_CLIENT_ID` |
| `auth.oidc.clientSecret` | none, **required for oidc** | `DROPSHELF_AUTH_OIDC_CLIENT_SECRET` |
| `auth.oidc.scopes` | `[openid, profile, email]` | `DROPSHELF_AUTH_OIDC_SCOPES` |
| `auth.oidc.allowedEmailDomains` | empty, meaning any | `DROPSHELF_AUTH_OIDC_ALLOWED_EMAIL_DOMAINS` |
| `auth.oidc.requireVerifiedEmail` | `true`, and `false` is refused | `DROPSHELF_AUTH_OIDC_REQUIRE_VERIFIED_EMAIL` |
| `auth.oidc.assumeEmailVerified` | `false` | `DROPSHELF_AUTH_OIDC_ASSUME_EMAIL_VERIFIED` |
| `auth.admins.emails` | empty | `DROPSHELF_AUTH_ADMINS_EMAILS` |
| `auth.admins.claim.name` | empty | `DROPSHELF_AUTH_ADMINS_CLAIM_NAME` |
| `auth.admins.claim.values` | empty | `DROPSHELF_AUTH_ADMINS_CLAIM_VALUES` |
| `auth.session.secrets` | empty, **at least one required for oidc** | `DROPSHELF_AUTH_SESSION_SECRETS` |
| `auth.session.ttl` | `24h` | `DROPSHELF_AUTH_SESSION_TTL` |
| `auth.oauth.enabled` | `true`; ignored with `auth.provider: none` | `DROPSHELF_AUTH_OAUTH_ENABLED` |
| `auth.oauth.accessTokenTTL` | `1h`, from 5m to 24h | `DROPSHELF_AUTH_OAUTH_ACCESS_TOKEN_TTL` |
| `auth.oauth.idleTTL` | `30d`, at most `tokens.maxTTL` | `DROPSHELF_AUTH_OAUTH_IDLE_TTL` |
| `auth.oauth.clients` | Claude Code and Codex, see below | file only |

`provider` is `oidc` or `none`. Each session secret must be at least 32 bytes; the first signs and all
of them verify, which is what makes rotation a prepend. `ttl` must be positive, and renewal happens
past half of it.

The `dropshelf` CLI signs in through the same server as a client the instance serves itself, at
`/oauth/clients/dropshelf-cli.json`: it is always allowed, needs no entry below, and is never
fetched. Its sign-ins are kept apart from agents' (they do not count as a connected agent), and
`dropshelf logout` revokes one through `POST /oauth/revoke`. Where OAuth is off, `dropshelf login
--token` takes a personal access token instead.

`auth.oauth.clients` is the allowlist of MCP clients that may sign in. An entry names one client by
the URL of its metadata document (`id`), or every document under a URL prefix (`idPrefix`, ending in
`/`). The default is:

```yaml
auth:
  oauth:
    clients:
      - id: https://claude.ai/oauth/claude-code-client-metadata
      - idPrefix: https://chatgpt.com/oauth/codex/
```

A list in the file replaces the default rather than adding to it. An `id` entry may pin its client
with `name` and `redirectURIs`, and is then never fetched: redirect URIs are `http` to `localhost`,
`127.0.0.1` or `[::1]`, any port, or `https`. A sign-in lasts while its app refreshes at least once
per `idleTTL`, and never longer than `tokens.maxTTL`; each one is listed on the member's Tokens page,
where revoking it signs the app out. The authorization codes and the copy of each refresh token are
sealed with `auth.session.secrets`, so rotating those keeps working as it does for cookies.

### Cookies

An instance sets three cookies, two of which a signed-in person carries all the time. Every one of
them is `HttpOnly`, `SameSite=Lax` and `Path=/`, and every one loses its name prefix and its `Secure`
flag when `publicBaseURL` is http, because browsers refuse a prefixed cookie over plain http. That is
the only thing the scheme changes about them, and it is why a proxy terminating TLS must be matched
by an https `publicBaseURL`.

| Cookie over https | Over http | Host | What it is |
| --- | --- | --- | --- |
| `__Host-dropshelf_session` | `dropshelf_session` | the control plane only | The dashboard and API session. Encrypted and authenticated with `auth.session.secrets`, lifetime `auth.session.ttl`, renewed past half of it. Refused within thirty seconds of a sign-out or a disable, through `users.sessions_valid_after`. |
| `__Secure-dropshelf_visitor` | `dropshelf_visitor` | `Domain=.<baseDomain>`, so every drop host | What lets a signed-in member open a drop. Same encryption and lifetime as the session cookie, and the cookie kind is bound into the encryption so neither can verify as the other. Checked against the user row on every request through a thirty-second cache, so a sign-out or a disable ends it within that window. |
| `__Host-dropshelf_auth` | `dropshelf_auth` | the control plane only | The login state between `/auth/login` and `/auth/callback`, ten minutes at most, cleared as the callback consumes it. It exists only during a sign-in. |

The sign-out compares a cookie's issue time, stamped by the replica that minted it, with the sign-out
instant, stamped by the replica that recorded it, so the replicas' clocks must agree to within a
second. Keep them on NTP, as a Kubernetes node already is.

No cookie says which version a drop shows. A preview is an address, `v<n>--<slug>.<baseDomain>`,
rather than a mode a drop's own address is put into, so there is no preview state in a browser for an
operator to reason about and none of the cookies above has anything to do with it. The address is
described under [preview hosts](#preview-hosts) below.

`POST /auth/logout` clears the session and the visitor cookie, which is all there is to clear.

### preview hosts

A manager previewing one version of a drop is served it at `v<n>--<slug>.<baseDomain>`, where `<n>`
is that version's number within its drop: `v7--blog.<baseDomain>` is the seventh deploy of `blog`. It
is a name under the base domain, like any drop host. Three things follow that an operator should
know before a rollout.

It is **one DNS label**, so the wildcard certificate and the wildcard Ingress rule this document
already prescribes cover it with no change: `*.<baseDomain>` matches `v7--blog` exactly as it matches
`blog`. Nothing needs a second wildcard, which TLS could not give. The label is built this way rather
than as `v7.blog.<baseDomain>` for precisely that reason. `--` is safe as the separator because a
slug may never contain it. Eight characters of the label are reserved for the version, which is why a
slug may be at most 53 characters rather than the 63 a label allows: `8 + 2 + 53` is that 63. The
reservation is fixed rather than fitted to the version in hand, so every drop has a preview address
by construction rather than by luck, and keeps it however many times it is deployed.

It is **the same origin rules as any drop host**: the visitor cookie is scoped to `Domain=<baseDomain>`
and so reaches it, and a manager who is signed out is bounced through the control plane's login and
returned to the preview host, because the return address is checked as one label under the base domain.

What it is **not** is public. The host carries no authority of its own: every request to it is checked
for the same manage rights the dashboard checks, and anything else is answered with the page an
address that names nothing gets, so the refusal cannot be used to learn which versions exist. The
version is looked up within the drop the slug resolved to, so one drop's name can never reach
another drop's version. Responses carry `Cache-Control: private, no-store` and
`X-Dropshelf-Preview: <deployId>`, which are worth knowing when a proxy or a CDN in front of the drop
hosts is being debugged: the header says at a glance that an answer came from a version's own host
rather than from what visitors see, and the `no-store` is there because those bytes must never be
stored where a visitor can be handed them. The header carries the deploy id and not the version
number, because that is the handle the API's other routes take and it is the same whichever way the
address is spelled.

If anything in front of the cluster pins exact host names rather than the wildcard, a CDN host
allowlist or a WAF rule, it has to admit these names too or previewing stops working while the drops
themselves keep serving.

### deploy, limits and tokens

| Key | Default | Environment variable |
| --- | --- | --- |
| `deploy.maxZipBytes` | `100MB` | `DROPSHELF_DEPLOY_MAX_ZIP_BYTES` |
| `deploy.maxFiles` | `5000` | `DROPSHELF_DEPLOY_MAX_FILES` |
| `deploy.maxFileBytes` | `25MB` | `DROPSHELF_DEPLOY_MAX_FILE_BYTES` |
| `deploy.maxTotalBytes` | `500MB` | `DROPSHELF_DEPLOY_MAX_TOTAL_BYTES` |
| `deploy.uploadConcurrency` | `16` | `DROPSHELF_DEPLOY_UPLOAD_CONCURRENCY` |
| `deploy.maxConcurrentDeploys` | `4` | `DROPSHELF_DEPLOY_MAX_CONCURRENT_DEPLOYS` |
| `deploy.leaseTTL` | `2m` | `DROPSHELF_DEPLOY_LEASE_TTL` |
| `deploy.supersededGracePeriod` | `1m` | `DROPSHELF_DEPLOY_SUPERSEDED_GRACE_PERIOD` |
| `deploy.keepHistory` | `5` | `DROPSHELF_DEPLOY_KEEP_HISTORY` |
| `deploy.keepDrafts` | `5` | `DROPSHELF_DEPLOY_KEEP_DRAFTS` |
| `limits.maxDropsPerUser` | `100` | `DROPSHELF_LIMITS_MAX_DROPS_PER_USER` |
| `limits.maxLiveBytesPerUser` | `0` (unlimited) | `DROPSHELF_LIMITS_MAX_LIVE_BYTES_PER_USER` |
| `tokens.defaultTTL` | `90d` | `DROPSHELF_TOKENS_DEFAULT_TTL` |
| `tokens.maxTTL` | `365d` | `DROPSHELF_TOKENS_MAX_TTL` |

`maxConcurrentDeploys` is per replica: beyond it a deploy request is refused with 503 and a
`Retry-After`, and the client should retry, possibly against another replica. `leaseTTL` is how long a
pending deploy's lease lives, so a replica that dies blocks redeploys to that drop for about that long
rather than forever. `limits.maxDropsPerUser` counts live drops owned, `0` disables the limit, and
admins are exempt. `limits.maxLiveBytesPerUser` counts the bytes of a member's live deploys across
their drops, kept versions and drafts excluded, plus the declared size of their uploads still
running, which each hold their size until they finish, with `0` and the admin exemption reading as
they do for the drop cap. An upload
on a replica that died still holds its size until the reaper marks it failed, which it does once
the lease has lapsed, so for up to `deploy.leaseTTL` plus one `reaper.interval` a member can be
refused space they appear to have. Both token lifetimes must be positive and `defaultTTL` may not
exceed `maxTTL`; a request asking for longer than `maxTTL` is capped silently, not refused, so the
response's `expiresAt` is the authority.

`keepHistory` is how many versions that were live before each drop keeps besides the live one,
ranked by when each stopped being live, so the version you rolled back from stays a rollback target.
`keepDrafts` is how many drafts, versions that were never live, each drop keeps, ranked by upload
time and counted apart, so a run of drafts never pushes a published version out. A draft whose own
author has since built a newer version on it is replaced and goes regardless, and a version that a
kept draft was started from stays, so the draft can still be compared with what is live. Beyond
those counts a version's objects are purged once `supersededGracePeriod` has passed and it can no
longer be previewed or published; its row stays so the dashboard can say so. `0` keeps none of that
kind: with `keepDrafts: 0` a draft is purged as soon as `supersededGracePeriod` has passed since it
finished uploading, which in practice turns drafts off.

Unlike retention, a token lifetime is not held to whole days. `12h` is a legitimate value, and the
server then renders it in Go's own duration format, `12h0m0s`, wherever it reports it.

### retention and slugs

| Key | Default | Environment variable |
| --- | --- | --- |
| `retention.default` | `30d` | `DROPSHELF_RETENTION_DEFAULT` |
| `retention.presets` | `[1d, 7d, 30d]` | `DROPSHELF_RETENTION_PRESETS` |
| `retention.maxCustom` | `365d` | `DROPSHELF_RETENTION_MAX_CUSTOM` |
| `retention.allowForever` | `true` | `DROPSHELF_RETENTION_ALLOW_FOREVER` |
| `slugs.reserved` | 26 names, see below | `DROPSHELF_SLUGS_RESERVED` |
| `visibility.allowPrivate` | `false` | `DROPSHELF_VISIBILITY_ALLOW_PRIVATE` |

Every retention value must be a positive whole number of days, and validation enforces it: retention
is stored and computed in whole days below the configuration, so `12h` would floor to zero and every
new drop would expire the moment it was created. `default` may not exceed `maxCustom`, and neither may
any preset. The presets drive the dashboard's chips; the API accepts any `Nd` from `1d` to `maxCustom`,
and `forever` when `allowForever` is true. `retention.allowPinned` was renamed to
`retention.allowForever` before the first release; a configuration that still names it is refused at
startup.

The default reserved list is `www, api, admin, mail, static, assets, docs, status, auth, login,
logout, signin, sso, oauth, account, accounts, secure, security, password, mcp, cli, dropshelf, help,
support, it, hr`. Setting the key replaces the list rather than adding to it.

### social and profiles

| Key | Default | Environment variable |
| --- | --- | --- |
| `social.maxCommentBytes` | `4096` | `DROPSHELF_SOCIAL_MAX_COMMENT_BYTES` |
| `profiles.maxAvatarBytes` | `2MB` | `DROPSHELF_PROFILES_MAX_AVATAR_BYTES` |
| `profiles.maxBioBytes` | `1024` | `DROPSHELF_PROFILES_MAX_BIO_BYTES` |

None of these three has to be set. An instance with no `social` or `profiles` block in its
configuration takes comments of up to 4096 bytes, bios of up to 1024 and pictures of up to 2 MiB, and
every member can like, bookmark, comment and upload a picture from its first start. There is no key
that turns any of that off: all three values must be positive, so a zero is a startup error rather
than a way to disable the feature.

The cap is in bytes and not in characters, because it bounds what is stored: a comment of accented or
non-Latin text reaches it sooner than one of the same number of ASCII characters. It is applied after
the body is trimmed of surrounding space, and `GET /api/v1/instance` reports it under `social`, so the
dashboard's own counter is this value rather than a second copy of it. It must be positive.

The bio is held to `profiles.maxBioBytes` by the same rule, trimmed first and counted in bytes. The
avatar is one object per member in the bucket, under `users/<user id>/avatar`: PNG, JPEG or WebP,
never SVG, and the type is decided by the bytes rather than by what the upload declared. A new
picture replaces that object in place, so the bucket holds at most one per member and needs no
cleanup pass; the address it is served at carries the picture's hash, so a replacement is a new
address and the year-long private cache in front of it never has to be invalidated. Removing a
picture clears the row and deletes the object. Both values are reported by `GET /api/v1/instance`
under `profiles`, and both must be positive.

### platform

| Key | Default | Environment variable |
| --- | --- | --- |
| `platform.db.enabled` | `false` | `DROPSHELF_PLATFORM_DB_ENABLED` |
| `platform.db.maxCollectionsPerDrop` | `50` | `DROPSHELF_PLATFORM_DB_MAX_COLLECTIONS_PER_DROP` |
| `platform.db.maxDocsPerDrop` | `20000` | `DROPSHELF_PLATFORM_DB_MAX_DOCS_PER_DROP` |
| `platform.db.maxDocsPerMemberPerDrop` | `5000` | `DROPSHELF_PLATFORM_DB_MAX_DOCS_PER_MEMBER_PER_DROP` |
| `platform.db.maxDocBytes` | `64KB` | `DROPSHELF_PLATFORM_DB_MAX_DOC_BYTES` |
| `platform.db.maxBytesPerDrop` | `64MB` | `DROPSHELF_PLATFORM_DB_MAX_BYTES_PER_DROP` |
| `platform.db.maxImportBytes` | `16MB` | `DROPSHELF_PLATFORM_DB_MAX_IMPORT_BYTES` |
| `platform.db.writesPerMinutePerMember` | `300` | `DROPSHELF_PLATFORM_DB_WRITES_PER_MINUTE_PER_MEMBER` |
| `platform.db.maxSubscribersPerDrop` | `500` | `DROPSHELF_PLATFORM_DB_MAX_SUBSCRIBERS_PER_DROP` |
| `platform.db.maxSubscribersPerMember` | `20` | `DROPSHELF_PLATFORM_DB_MAX_SUBSCRIBERS_PER_MEMBER` |
| `platform.db.maxSubscribers` | `5000` | `DROPSHELF_PLATFORM_DB_MAX_SUBSCRIBERS` |
| `platform.db.heartbeat` | `25s` | `DROPSHELF_PLATFORM_DB_HEARTBEAT` |
| `platform.db.replayBufferBytes` | `32MB` | `DROPSHELF_PLATFORM_DB_REPLAY_BUFFER_BYTES` |
| `platform.db.subscriberQueue` | `256` | `DROPSHELF_PLATFORM_DB_SUBSCRIBER_QUEUE` |

The drop database (design `2026-09-29-site-database-and-realtime`): every drop host serves
`/_dropshelf/db/{collection}` and a change stream when `enabled` is true. Off by default; an instance
with it off answers those routes 404 and reports `platform.db.enabled: false`, and the platform
guide it serves at `/docs/platform.md` says so in its first paragraph. Data lives in the
instance's Postgres and is deleted with the drop. The subscriber limits and the replay buffer are
per replica: subscriptions are connections. Every limit is validated at startup whether or not the
switch is on, so turning it on never meets a value nobody checked. `subscriberQueue` times
`maxDocBytes` must not exceed 64 MB, which bounds one slow tab's memory.

| Key | Default | Environment variable |
| --- | --- | --- |
| `platform.assets.enabled` | `false` | `DROPSHELF_PLATFORM_ASSETS_ENABLED` |
| `platform.assets.maxFileBytes` | `25MB` | `DROPSHELF_PLATFORM_ASSETS_MAX_FILE_BYTES` |
| `platform.assets.maxBytesPerDrop` | `500MB` | `DROPSHELF_PLATFORM_ASSETS_MAX_BYTES_PER_DROP` |
| `platform.assets.writesPerMinutePerMember` | `30` | `DROPSHELF_PLATFORM_ASSETS_WRITES_PER_MINUTE_PER_MEMBER` |

Uploaded assets (design `2026-10-04-editors-cloud-storage-and-files`, Part C): every drop host serves
`/_dropshelf/assets` when `enabled` is true, so a drop's visitors can upload files of any type, as assets, which
the drop serves from its own origin. Off by default; an instance with it off answers those routes
404 and reports `platform.assets.enabled: false`. An asset is at most `maxFileBytes` and a drop holds at
most `maxBytesPerDrop` of assets. `writesPerMinutePerMember` counts uploads and deletes together. `maxFileBytes` may not exceed `maxBytesPerDrop`.

Assets stream through the drop host into the configured storage driver, under the drop's prefix, so
they need nothing of the bucket beyond what deploys already use, and they are deleted with the drop.
Each upload is first written to `server.spoolDir`: a replica takes at most sixteen at once, and one
member at most two per drop and four in all, so size the spool volume for sixteen of the largest file
any drop may take on top of the deploy spool. `server.timeouts.upload` bounds each upload's body and
must be positive when assets are on, and a body that sends nothing for 30 seconds is cut off. A
reservation whose upload never finished, from a replica that died mid-upload, is released by the
reaper's assets step, counted as `assets_pending` in `dropshelf_reaper_processed_total`, once it is older than an hour, or than the upload timeout plus five
minutes when that is longer. A proxy in front must accept request bodies as large as the largest file any drop may take.

### connectors

| Key | Default | Environment variable |
| --- | --- | --- |
| `connectors.enabled` | `false` | `DROPSHELF_CONNECTORS_ENABLED` |
| `connectors.secrets` | empty, **at least one required when enabled** | `DROPSHELF_CONNECTORS_SECRETS` |
| `connectors.cacheBytes` | `64MB` | `DROPSHELF_CONNECTORS_CACHE_BYTES` |
| `connectors.runsPerMinutePerDrop` | `120` | `DROPSHELF_CONNECTORS_RUNS_PER_MINUTE_PER_DROP` |
| `connectors.defaults.cache` | `15m` | `DROPSHELF_CONNECTORS_DEFAULTS_CACHE` |
| `connectors.defaults.minCache` | `1m` | `DROPSHELF_CONNECTORS_DEFAULTS_MIN_CACHE` |
| `connectors.defaults.maxRows` | `10000` | `DROPSHELF_CONNECTORS_DEFAULTS_MAX_ROWS` |
| `connectors.defaults.maxBytes` | `5MB` | `DROPSHELF_CONNECTORS_DEFAULTS_MAX_BYTES` |
| `connectors.defaults.timeout` | `30s` | `DROPSHELF_CONNECTORS_DEFAULTS_TIMEOUT` |
| `connectors.defaults.maxConcurrent` | `4` | `DROPSHELF_CONNECTORS_DEFAULTS_MAX_CONCURRENT` |

Connectors (design `2026-10-26-connectors`) let a drop read company data through a source an admin
connects on the admin panel's Connectors page: a Postgres database or a Snowflake account. A drop declares named,
parameterised queries in `_dropshelf/queries.yaml`; a deploy checks each against the database's own
plan, and the drop host runs them as the source's role and caches the answers in each replica's memory,
`cacheBytes` at most. Nothing a query returns is stored. Off by default; an instance with it off refuses
a queries file and answers the routes 404.

`secrets` seal the sources' credentials in the database, at least 32 bytes each: the first seals,
every one opens, so rotation is putting a new one first, running `dropshelf-server connectors reseal`, then
removing the old (runbook section 13). They are separate from the session secrets. A source's
credential may instead name an environment variable, `${DROPSHELF_CONNECTOR_SALES}`, whose name must
start with `DROPSHELF_CONNECTOR_`; set it on every replica. The `defaults` are what a new source starts
with; an admin changes them per source, never above 100,000 rows, 50 MB, a 5 minute timeout or 32
connections, and never with a minimum cache time above the default.

**The role is the hard limit.** Connect each source as a role that can only read what drops may read.
On the admin panel each source then gets grants: a person or everyone, each with everything
the role reads or a set of schemas and tables. dropshelf checks every query against the grant it runs
under, through the database's planner, keeps a table that a grant admits only behind a view from
being named, and refuses functions that read data a plan cannot show; the role is what holds if all
of that were wrong. One role can serve several people with different grants; someone who must
never reach a table at all is safer with a source of their own on a narrower role. For Postgres:

```sql
CREATE ROLE dropshelf_reader LOGIN PASSWORD '...';
GRANT CONNECT ON DATABASE warehouse TO dropshelf_reader;
GRANT USAGE ON SCHEMA marketing TO dropshelf_reader;
GRANT SELECT ON ALL TABLES IN SCHEMA marketing TO dropshelf_reader;
ALTER DEFAULT PRIVILEGES IN SCHEMA marketing GRANT SELECT ON TABLES TO dropshelf_reader;
```

Give it nothing else: no write grant, no `pg_read_server_files`, no extensions such as `dblink`. Each
run happens in a read-only transaction with a statement timeout, and Postgres 12 or later is needed
for the plan check. The pods need network access to every database an admin connects; with network
policies in place, allow egress to them. `maxConcurrent` connections per source per replica are open
while it is in use, and close after ten idle minutes.

For Snowflake, a source signs in as a service user with a key pair, never a password, and runs on a
warehouse of its own, so its cost is easy to see and to cap. As an admin:

```sql
CREATE ROLE DROPSHELF_READER;
CREATE WAREHOUSE DROPSHELF_XS WAREHOUSE_SIZE = XSMALL AUTO_SUSPEND = 60 AUTO_RESUME = TRUE INITIALLY_SUSPENDED = TRUE;
GRANT USAGE ON WAREHOUSE DROPSHELF_XS TO ROLE DROPSHELF_READER;
GRANT USAGE ON DATABASE ANALYTICS TO ROLE DROPSHELF_READER;
GRANT USAGE ON SCHEMA ANALYTICS.MARKETING TO ROLE DROPSHELF_READER;
GRANT SELECT ON ALL TABLES IN SCHEMA ANALYTICS.MARKETING TO ROLE DROPSHELF_READER;
GRANT SELECT ON FUTURE TABLES IN SCHEMA ANALYTICS.MARKETING TO ROLE DROPSHELF_READER;
GRANT SELECT ON ALL VIEWS IN SCHEMA ANALYTICS.MARKETING TO ROLE DROPSHELF_READER;
CREATE USER DROPSHELF TYPE = SERVICE DEFAULT_ROLE = DROPSHELF_READER DEFAULT_WAREHOUSE = DROPSHELF_XS
  RSA_PUBLIC_KEY = 'MIIBIjANBgkqh...';
GRANT ROLE DROPSHELF_READER TO USER DROPSHELF;
```

The key pair comes from `openssl genrsa 2048 | openssl pkcs8 -topk8 -inform PEM -out dropshelf.p8
-nocrypt` and `openssl rsa -in dropshelf.p8 -pubout`; the public key, without its header lines, goes
in `RSA_PUBLIC_KEY`, and the private key, `dropshelf.p8` as it is (`BEGIN PRIVATE KEY`), is the
source's credential. The source's config is `account` (the account identifier, `myorg-myaccount`),
`user`, `role`, `warehouse` and `database`, the default for unqualified names; the catalog and the
scope cover every database the role can read. Give the role nothing else, and no access to the
`SNOWFLAKE` database: dropshelf refuses `RESULT_SCAN`, `LAST_QUERY_ID`, the `SYSTEM$` functions and
the query, login and access history in queries, and the role is the limit behind that. Each run
carries a statement timeout and the query tag `dropshelf:<drop>:<query>`, so the warehouse's query
history attributes its time to a drop.

### cache, reaper and log

| Key | Default | Environment variable |
| --- | --- | --- |
| `cache.dir` | `/var/cache/dropshelf`, **required** | `DROPSHELF_CACHE_DIR` |
| `cache.maxBytes` | `1GB` | `DROPSHELF_CACHE_MAX_BYTES` |
| `cache.maxObjectBytes` | `64MB` | `DROPSHELF_CACHE_MAX_OBJECT_BYTES` |
| `cache.manifestMaxBytes` | `40MB` | `DROPSHELF_CACHE_MANIFEST_MAX_BYTES` |
| `reaper.interval` | `1m` | `DROPSHELF_REAPER_INTERVAL` |
| `log.level` | `info` | `DROPSHELF_LOG_LEVEL` |
| `log.format` | `json` | `DROPSHELF_LOG_FORMAT` |

`cache.dir` is where the object cache keeps its files, on a writable volume of its own. It is created
and emptied at startup, and the server refuses to start if it cannot write there. It may not equal,
contain, or be contained by `server.spoolDir` or `storage.fs.root`; validation names both settings
when they overlap. `maxBytes`
bounds the indexed files in that directory and is disk, not memory: size it below the volume behind
it, 80 percent is the shipped ratio, for the reasons the Kubernetes section gives. `maxObjectBytes`
is the cut-off above which an object streams from the bucket uncached on every request; it may not
exceed `maxBytes`. `manifestMaxBytes` is the one cache that stays in memory, because a parsed
manifest is consulted on every request: it bounds the JSON as fetched, while what the cache retains
is the parsed manifest, which measures 1.3 to 1.6 times its own encoding, which is why the default
is 40MB against a 512Mi container. `log.level` is `debug`, `info`, `warn` or `error`; `log.format` is
`json` or `text`.

Every change also writes one `event` record at Info: a deploy, a publish, a rename, a delete, a
disable, a transfer, the reaper's expiry and purge, and the rest of the writes the
runbook lists. Its field set is fixed, `event`, `actor_kind`, `actor`, `source`, `target_kind`,
`target`, `request_id`, `ip`, `ua` and `details`, so one query shape answers "who deleted this drop"
or "who disabled this account" for every event. There is no audit table: these records, in whatever
store the cluster ships its logs to, are the history, so a `log.level` of `warn` or `error` turns the
history off with the rest of Info. The operator toolbox writes its records to the container log
too, by opening the server's standard error, as well as to the terminal of the `kubectl exec` that
ran it. `docs/runbook.md` section 11 has the fields, the event names and example queries.

### Secrets

Four variables an operator supplies rather than writing into the file:

| Variable | Used for |
| --- | --- |
| `DROPSHELF_DATABASE_URL` | `database.url`, which carries a password |
| `DROPSHELF_AUTH_OIDC_CLIENT_SECRET` | `auth.oidc.clientSecret` |
| `DROPSHELF_AUTH_SESSION_SECRETS` | `auth.session.secrets`, comma separated for rotation |
| `DROPSHELF_CONNECTORS_SECRETS` | `connectors.secrets`, comma separated for rotation, when connectors are on |
| `DROPSHELF_CONNECTOR_*` | A connector source's credential, when the admin wrote `${DROPSHELF_CONNECTOR_NAME}` instead of a value |
| `AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY` | The S3 driver, when not using IRSA or instance credentials |

Write the client secret as a variable rather than as a `${...}` reference in the file: a client secret
is arbitrary text that can carry characters YAML reads as syntax, and the environment override never
passes through the YAML parser.

## 7. Running without Kubernetes

### The Compose stack as a single-host deployment

`deploy/compose/docker-compose.yaml` is a development stack, and it is also the shortest path to a
working single host. It runs MinIO with a bucket bootstrap, Postgres, and one dropshelf container with
a read-only root filesystem, a `tmpfs` spool, a separate 128 MB `tmpfs` at `/var/cache/dropshelf`, and
the spec's resource ceiling. Both profiles set `cache.maxBytes: 100MB` below that cache mount's
capacity. This tmpfs deliberately keeps the development load gate's cache budget in RAM; Kubernetes
uses disk. What to change before it is anything but a laptop:

- **`server.publicBaseURL` and `server.baseDomain`** in `deploy/compose/config.yaml`, to the real
  names. Then the DNS records from section 1, pointing at this host.
- **TLS in front.** The container speaks plain http. Put a reverse proxy or a load balancer in front
  of it holding the wildcard certificate, and set `publicBaseURL` to the `https://` address, which is
  what turns the cookie prefixes and the `Secure` flag back on. Set `server.trustedProxies` to the
  proxy's address.
- **An identity provider.** The default profile is `auth.provider: none`, which is open access. Use
  `deploy/compose/config.dex.yaml` as the shape of an OIDC configuration and point it at your real
  provider.
- **Every credential in the file.** The MinIO root user, the Postgres password, the Dex client secret
  and the session secret in that Compose file are development values, committed on purpose because
  they never leave a laptop. All of them have to be replaced.
- **MinIO and Postgres.** Both keep their data in named volumes with no backup. For anything that
  matters, point the instance at a managed database and a real bucket instead.

### The single-host shape on Postgres and local files

The smallest deployment is one container beside a Postgres, with a directory of blobs. It is a
single replica by definition: the object cache and manifest cache are per process, and the `fs`
driver is one host's disk.

Prepare a dedicated host cache directory with capacity above the default `cache.maxBytes: 1GB`,
leaving at least 20 percent headroom. The directory must be writable by the container's UID 65532;
on a Linux Docker host, create it and set its owner before running the container. The command below
reaches a Postgres on the host, such as the Compose stack's (`make compose-backends`):

```bash
mkdir -p ./dropshelf-cache
sudo chown 65532:65532 ./dropshelf-cache
docker run --rm --read-only --tmpfs /tmp/dropshelf:mode=1777 \
  -v "$PWD/dropshelf-cache:/var/cache/dropshelf" \
  -e DROPSHELF_CACHE_DIR=/var/cache/dropshelf \
  -e DROPSHELF_SERVER_SPOOL_DIR=/tmp/dropshelf/spool \
  -e DROPSHELF_SERVER_BASE_DOMAIN=drop.localhost \
  -e DROPSHELF_SERVER_PUBLIC_BASE_URL=http://drop.localhost:8080 \
  --add-host=host.docker.internal:host-gateway \
  -e DROPSHELF_DATABASE_URL='postgres://dropshelf:dropshelf@host.docker.internal:5432/dropshelf?sslmode=disable' \
  -e DROPSHELF_STORAGE_DRIVER=fs \
  -e DROPSHELF_STORAGE_FS_ROOT=/tmp/dropshelf/blobs \
  -e DROPSHELF_AUTH_PROVIDER=none \
  -p 8080:8080 ghcr.io/dropshelf/dropshelf:dev serve
```

That is a throwaway for drop data: the blobs are on a `tmpfs` and go with the container, while the
rows stay in the database. Note the shape of it, because it is the shape a real single-host
deployment needs too. **Two sibling directories.** The spool is `/tmp/dropshelf/spool` and the blob
root is `/tmp/dropshelf/blobs`, and neither is inside the other. Leaving `server.spoolDir` at its
default of `/tmp/dropshelf` with the blob root under it is the natural mistake, and validation
refuses it by name: the spool directory is emptied at every startup, so the blobs would be deleted
before the first request.

The third directory, the object cache at `/var/cache/dropshelf`, is the dedicated host bind mount in
the command above. It must be writable and is cleared at startup even though its host directory
survives the container. Validation refuses overlap in either direction with the spool and the blob
root, so the cache is outside both. A bind mount has no automatic size limit: provision its
filesystem above `cache.maxBytes` and monitor its free space.

For something durable, provide three mounts:

- a volume for the blobs at `/data/blobs` with `DROPSHELF_STORAGE_FS_ROOT=/data/blobs`, which is the
  default,
- a writable mount at `/tmp/dropshelf` for the spool, which may be a `tmpfs` and holds nothing that
  has to survive,
- and a writable mount at `/var/cache/dropshelf` for the object cache, sized above `cache.maxBytes`,
  which may also be a `tmpfs` if the host has the memory and holds nothing that has to survive.

The database is Postgres, wherever you run it; there is no file to mount.

The container writes as UID 65532, so a mounted host directory has to be writable by that uid.

## 8. Upgrades

**Back up first.** `docs/runbook.md` has the procedure. This is not a formality: there
are no down migrations.

**Rotating a secret does not roll the pods, on the chart.** The chart hashes the ConfigMap into the
pod template, so a configuration change rolls the Deployment by itself. It cannot hash a Secret it
does not render, so after changing a value in `secrets.existingSecret`, run
`kubectl -n dropshelf rollout restart deployment/dropshelf`. The failure is silent otherwise: the old
credential stays in the running pods until something else restarts them.

**The cache volume, from the release that moves the object cache to disk.** That release adds a
required directory, `cache.dir`, and a deployment that upgrades without providing it fails at startup
with the directory named in the error, because the root filesystem is read-only. Before applying it,
add the `cache` volume and mount the chart renders, its `12Gi` ephemeral-storage request, and
`cache.maxBytes` from the chart's `config` to your own manifests, or upgrade through the chart. Keep `cache.dir`
at the mounted default `/var/cache/dropshelf`, or set `DROPSHELF_CACHE_DIR` to a writable path and
size `DROPSHELF_CACHE_MAX_BYTES` below its capacity. Compose needs the second tmpfs and
`cache.maxBytes: 100MB` from the shipped configs.
There is no fallback to the old in-memory cache, by decision;
The 2026-09-13 disk object cache design has the reasoning. Local development needs nothing
moved: `deploy/dev/config.yaml` adds `cache.dir: .dropshelf-dev/cache` beside the spool and the blob
root, which stay where they were.

**Private drops wait for the operator, from the release that adds them.** That release reads the
`private` visibility everywhere, but refuses to write it until `visibility.allowPrivate` is true
(`DROPSHELF_VISIBILITY_ALLOW_PRIVATE=true`), and the dashboard hides the choice until then. The
reason is the N-1 rule below: the release before reads an unknown visibility as restricted, so a
pod of it still running during the rolling update would let the people on a private drop's list
open it. Turn the setting on once every pod runs the new release. A single-replica instance, like
the Compose stack, can have it on from the start.

**Version history is on by default, from the release that adds it.** An instance that upgrades with no
`deploy.keepHistory` key in its configuration starts keeping up to five finished versions per drop
besides the live one, drafts included, where it used to keep the live one alone. Nothing fails and
nothing has to be added, but storage grows with it: a drop whose author uploads often costs up to six
times what it did, bounded by how many versions that author uploads and by
`deploy.supersededGracePeriod`, after which everything beyond the kept count is purged. To keep the
old storage profile, set `deploy.keepHistory: 0` (`DROPSHELF_DEPLOY_KEEP_HISTORY=0`) with the upgrade.
Read what that costs in section 6 first, because the same ranking covers drafts: with `0` an
unpublished draft is purged once `deploy.supersededGracePeriod` has passed since it finished
uploading, which in practice turns drafts off.

**Members can write on each other's drops, from the release that adds people.** Likes, bookmarks,
comments and profiles arrive switched on and no key turns them off, so from that upgrade any member
who can see a drop can like, bookmark and comment on it, and every member has a profile page any
other member can read. Two things follow for an operator. The database grows by three small tables,
whose rows the reaper removes with the drop they belong to, and by three columns on the user row. The
bucket gains one object per member who uploads a picture, at `users/<user id>/avatar`, bounded by
`profiles.maxAvatarBytes` and replaced in place rather than accumulated, so the ceiling is the member
count times that cap. If your instance wants smaller comments or smaller pictures than the defaults,
set `social.maxCommentBytes` and `profiles.maxAvatarBytes` with the upgrade rather than after it: a
cap bounds what is written from the moment it is applied and never touches what is already stored.

Comments are the one growth here you cannot size in advance. Nothing caps how many a drop or a member
may have and no route is rate limited, so `social.maxCommentBytes` bounds one comment and not the
total. What bounds the total today is retention: a comment belongs to a drop, and the reaper deletes a
drop's comments when it purges the drop, so a thread on a drop with a retention window goes when that
window closes and only a drop kept forever keeps one indefinitely. The levers if that is not enough are a
smaller `social.maxCommentBytes`, a rate limit in front of the instance at the Ingress, and deleting
comments, which an admin may do on any of them.

**Migrations.** With `database.autoMigrate: true`, the default, every replica migrates at startup
under `pg_advisory_xact_lock`, so replicas starting at once serialise and the second finds nothing
to do. To keep schema changes out of the serving path instead, set `autoMigrate: false` and run
`dropshelf-server migrate` as a Job or an init container: it applies the schema and exits without ever
opening a listener. On the chart, `migrations.mode: job` is that Job.

The schema ships as one migration, `internal/store/postgres/migrations/0001_init.sql`. From the first
release on, a migration that has run anywhere is never edited: every schema change is a new numbered
file after it.

**The N-1 rule.** Every migration is compatible with the previous minor release's binary, because a
rolling update runs old and new pods against the new schema at the same time. So upgrade one minor
version at a time, and do not skip a release.

**The upgrade itself** is a change of chart version, which carries its image tag: `helm upgrade` with
the new `--version`. This is a rolling update with no downtime, since drops are immutable and two
versions can serve side by side. The tag has to be a fixed one; the chart refuses
`:latest` and the other moving names, because upgrading by leaving a moving tag in place is how the
N-1 rule above gets broken by a node event rather than by a decision.

Versioning is semver. The v0 phase ships as `0.x` releases. Pre-release tags such as `v0.1.0-rc.1`
publish that tag alone and never `:latest`; section 2 has the whole rule.

**Members set the CLI up from the dashboard.** The "Connect an agent" dialog offers the `dropshelf`
CLI or MCP. For the CLI it gives one line to paste into an agent, which points it at
`<publicBaseURL>/start.md`: a public page, the same for every caller, that tells the agent how to
install this instance's release from GitHub (or the mirror in `DROPSHELF_DOWNLOAD_URL`), check it,
upgrade it and sign in. A member setting up by hand instead pastes one line into a terminal:
`curl -fsSL <publicBaseURL>/install.sh | sh` on macOS and Linux, or
`irm <publicBaseURL>/install.ps1 | iex` in Windows PowerShell. Both scripts are public pages of the
instance, filled in with its address and version: they download that release from GitHub (or the
mirror in `DROPSHELF_DOWNLOAD_URL`), check it against the release's `SHA256SUMS`, install it in the
member's home directory and sign in. After signing in, `dropshelf login` offers the CLI's own
skill, `dropshelf-cli`, for the agents it finds (Claude Code, Codex, Cursor, OpenCode), and
`dropshelf skills` installs, shows, refreshes and removes it. The skill teaches the feedback loop
(`dropshelf comments`, and `push --resolve` to resolve a comment once its fix is live) and sharing
(`dropshelf share`). It needs a public `publicBaseURL`
reachable from members' machines, and nothing else to configure.

**The CLI follows the instance.** The `dropshelf` CLI is released from the same tag as the server,
and the two are tested as a pair. Every control-plane answer carries the server's version in a
`Dropshelf-Version` header, so after an upgrade each member's CLI notices on its next command and, when
it is a minor version or more apart, prints one line suggesting `dropshelf upgrade`. That installs the
newest release in the instance's minor line, so a CLI fix shipped in a patch reaches members whose
instance has not moved yet. A CLI a patch apart says nothing. Until 1.0, minor releases may change the
API, so a CLI should be on the instance's minor version; `docs/versioning.md` has the whole rule. A release whose API change breaks older CLIs raises
the minimum it accepts and says so in its notes; the server then names that minimum in a
`Dropshelf-Min-Cli-Version` header and answers an older CLI with 426 and the command to run.

`dropshelf upgrade` downloads from the project's GitHub releases. Where members cannot reach GitHub,
mirror each release's files with the same layout (`<base>/download/<tag>/<file>`, and
`<base>/latest/download/<file>` for the newest) and have members set `DROPSHELF_DOWNLOAD_URL` to the
base. The CLI checks every download against `SHA256SUMS` and that file's signature, made with a key
compiled into the CLI, so a mirror cannot change what is installed. A CLI installed by Homebrew, Scoop
or a system package is left to that package manager, and in CI (`CI` set) the command does nothing:
pin the CLI's version in the job instead.

## What is not here

Deliberately absent, and named so nobody goes looking: there is no audit table. The operator toolbox is in the server binary, the drop verbs (`dropshelf-server list`, `get`, `rm`, ...), `dropshelf-server users`
and `dropshelf-server tokens` run through `kubectl exec`, and the runbook's recipes use it. Every toolbox
write has an API route an admin can call, which makes it through the same code, and the dashboard,
with the admin panel whose Users, Drops and Settings screens the user guide describes, covers all of
them but one: revoking another member's token has no screen, and is the toolbox's
`tokens revoke` or `DELETE /api/v1/admin/tokens/{id}`. Every write from any of them is an event
line (section 6). Backups of the bucket are the operator's own arrangement: enable bucket
versioning or replication if the organisation needs deleted drops to be recoverable, because
dropshelf itself does not keep them.
