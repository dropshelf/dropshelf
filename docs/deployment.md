# Deploying dropshelf

This is the operator's guide: what has to exist before you start, what the image expects, how to
apply the Kubernetes manifests, how to point it at an identity provider, every configuration key, how
to run it on a single host without Kubernetes, and how to upgrade.

One thing to read before anything else, because it is the trap that eats data rather than a
preference.

> **`server.spoolDir` is emptied at every startup, deliberately.** A spool file belongs to a deploy
> that the replica which created it can no longer finish, so the directory is cleared before the
> first request. It follows that the spool directory, the SQLite database file and the `fs` blob root
> must be three separate directories, and that neither of the latter two may sit inside the spool.
> Configuration validation refuses that nesting at startup and names the setting, so you cannot reach
> it by accident any more. It used to be reachable, and the failure was silent: the server deleted
> both, reported itself ready, served the dashboard, and failed its first deploy while the database
> file had already been unlinked underneath the running process. Postgres and S3 keep nothing on this
> filesystem, so a deployment on those two is not exposed at all.

> **`cache.dir` is also disposable and required.** Its object and temporary files are cleared at
> startup. It may not equal, contain, or be contained by `server.spoolDir` or `storage.fs.root`, and
> the SQLite file named by `database.url` may not sit inside it. Validation names both settings when
> they overlap. Give the cache its own writable volume and never put durable data there.

## 1. Prerequisites

**DNS.** Two records to whatever fronts the service, usually your Ingress controller's load balancer:
`drop.example.com` for the control plane, and a wildcard `*.drop.example.com` for the sites. A
wildcard matches one DNS label, which is exactly what a slug is, so nothing is lost by it.

**A wildcard certificate** covering both names, in a Secret called `dropshelf-tls` in the namespace.
There are two supported ways to get it, and they are alternatives rather than layers:

- **cert-manager with a DNS-01 `ClusterIssuer`.** `deploy/k8s/base/certificate.yaml` requests exactly
  this, for the two names above, from an issuer named `letsencrypt-dns`. Edit the names and the issuer
  reference to match your cluster. It must be DNS-01: a wildcard cannot be issued through HTTP-01 at
  all, because there is no single host to serve the challenge from.
- **A certificate you supply yourself,** from your own PKI or from a load balancer. Delete
  `certificate.yaml` from the base's `resources` list and create the `dropshelf-tls` Secret out of
  band. Leave the Ingress exactly as it is.

What not to do is add a `cert-manager.io/cluster-issuer` annotation to the Ingress. That makes
cert-manager's ingress-shim create a second `Certificate` for the same `dropshelf-tls` Secret, and two
owners of one Secret is a conflict over renewal rather than a redundancy. The Ingress carries no
issuer annotation in either arrangement.

**Object storage.** An S3 bucket, or MinIO or another S3-compatible store. dropshelf never creates the
bucket: create it yourself and give the instance read and write access to it. Credentials come from
the standard AWS chain, so IRSA or workload identity on the ServiceAccount is the preferred route and
`AWS_ACCESS_KEY_ID` and `AWS_SECRET_ACCESS_KEY` are the fallback. The `fs` driver exists and is for a
single host, not for a replicated deployment.

**A metadata database.** SQLite is supported and is limited to one replica, because the database has
a single writer and the volume is `ReadWriteOnce`. For more than one replica you need Postgres 14 or
later.

**An OIDC client** at your identity provider. Section 4 covers Auth0 and section 5 covers the others.
You can also run with `auth.provider: none`, which means no sign-in at all, every request acting as
one synthetic local admin, and every site open to anyone who can reach the service. That is a trusted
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

- **Entrypoint** is `/dropshelf`, with the default command `serve`. The other subcommands are
  `version`, `migrate`, `backup` and `openapi`.
- **`DROPSHELF_CONFIG`** names the configuration file. There is no default: with the variable unset and
  no `--config` flag, dropshelf reads no file at all and runs on defaults plus environment variables,
  which is what lets a container be configured entirely from its environment.
- **UID 65532**, group 65532, and the image sets `USER 65532:65532` itself. Run it with
  `runAsNonRoot`.
- **A read-only root filesystem** is what every deployment here uses. Two writable mounts are
  required: `server.spoolDir`, where deploys spool their uploads, and `cache.dir`, where the object
  cache keeps the files it serves. Both are emptied at startup. SQLite and the `fs` storage driver
  also need writable storage for their durable data when enabled.
- **Ports** 8080 for the application and 9090 for `/metrics`. The metrics listener is separate by
  design and `/metrics` is never routed on 8080, so an Ingress cannot expose it.
- **No healthcheck** is defined, and one cannot be: an exec probe has nothing to run in a distroless
  image. Use HTTP probes against `/healthz` and `/readyz`, both of which are matched by path on any
  host, so no `Host` header trick is needed.
- **Version reporting.** `VERSION` and `COMMIT` are build arguments, because `.dockerignore` excludes
  `.git` and the build has no repository to ask. An image built without them reports `dev (none)`
  from `dropshelf version` and in the `dropshelf_build_info` metric.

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

Set `persistence.enabled: true` with `config.database.driver: sqlite` and
`config.database.url: file:/data/dropshelf.db` for the single-replica shape on a
PersistentVolumeClaim; leave it off for two replicas on Postgres. On the SQLite shape, leave
`DROPSHELF_DATABASE_URL` out of the Secret: an environment variable outranks the file, so a leftover
key points the single replica at Postgres and `file:/data/dropshelf.db` is never read.

GitHub creates a package private on its first push, the chart's as well as the image's. Until the
owner makes both public in the package settings, `helm install` needs `helm registry login ghcr.io`
first, and the pods cannot pull the image at all, because the chart names no image pull secret.

The chart never sets `image.tag` to a moving tag: it defaults to the chart's own `appVersion`, which
is the release the chart was published with, and a render with `latest` or any other floating tag
the chart names, such as `dev` or `main`, fails. An empty `image.tag` is the default and renders the
`appVersion`, so only a chart with no `appVersion` refuses it, and a packaged chart always has one.
Three guards fail a render too: `persistence.enabled` with `autoscaling.enabled`;
`persistence.enabled` without `config.database.driver: sqlite`, or the driver without the claim; and
`migrations.mode: job` with `persistence.enabled`. The migrate hook runs in a pod of its own, which cannot mount the
ReadWriteOnce claim: on a first install the claim does not exist yet, and on an upgrade the running
server still holds it, since the hook runs before `Recreate` stops that pod. So the SQLite shape
migrates at startup, and job mode is for Postgres. A render also fails on
`cert-manager.io/cluster-issuer`, `cert-manager.io/issuer` or `kubernetes.io/tls-acme` in
`ingress.annotations`, because each makes ingress-shim create a second Certificate for the TLS
Secret. The chart's own Certificate object is the one certificate mechanism, and
`ingress.tls.existingSecret` replaces it: name a wildcard Secret you manage and the chart renders no
Certificate, whatever `ingress.tls.certManager.enabled` says. With `ingress.className: nginx` the
body-size and timeout annotations come from `ingress.nginx` and win over the same keys in
`ingress.annotations`.

`helm test dropshelf -n dropshelf` runs a pod that asks the Service for `/readyz`.

**The Kustomize base** under `deploy/k8s/` is the reference rendering of the same decisions, and the
one CI asserts against: `make k8s-render` renders both overlays and both chart shapes and checks the
same values in all four, so the chart cannot drift from the base. Operators who prefer plain
manifests can apply an overlay directly, and the rest of this section walks through that.

**Step one, the configuration.** Edit the chosen overlay's `configmap.yaml`, not the base's, because
the base has none. Both overlays carry a complete `config.yaml` of their own, so
`deploy/k8s/overlays/postgres/configmap.yaml` and `deploy/k8s/overlays/sqlite/configmap.yaml` are
peers. That is deliberate: `config.yaml` is a single YAML string inside a ConfigMap, and a strategic
merge patch cannot change one block of it without restating the whole string, so a base copy plus a
patched copy would silently serve stale values to whoever edited the wrong one. At minimum set
`server.baseDomain`, `server.publicBaseURL`, `server.trustedProxies`, the storage bucket and region,
the OIDC issuer and client id, and `auth.admins.emails`.

**Step one and a half, the image.** `deploy/k8s/base/kustomization.yaml` pins the tag in its `images`
block, and it names a version rather than a tag a later release can be republished under on purpose.
With `:latest`, or with no tag at all, Kubernetes defaults `imagePullPolicy` to `Always`, so a node
reschedule pulls whatever that tag points at now onto a replica set still running the old binary. A
moving tag under another name, `:dev` or `:edge`, defaults to `IfNotPresent` instead and arrives at
the same place by a different route: a node with nothing cached pulls the tag as it is that moment.
Either way that is the mixed-version rollout the N-1 rule in section 8 forbids, arrived at without
anybody deploying anything. Set `newTag` to the release you intend before the first apply.
`make k8s-render` refuses a floating tag, `latest` among them, so this cannot drift back unnoticed; a
digest is accepted, and so is any version scheme of your own. If the image lives somewhere other than
this repository's registry, set `newName` in the same block.

**Step two, the namespace.** Nothing has created it yet. The base declares it and the overlay you
apply in step four brings it with it, but the Secret in step three goes into that namespace and has
to be created after it exists, so apply the base's own file first:

```bash
kubectl apply -f deploy/k8s/base/namespace.yaml
```

Applying the same file declaratively, rather than `kubectl create namespace`, is what lets step four
apply the namespace again without a warning about a resource it did not create.

**Step three, the Secret.** It is not applied by either overlay, because applying a file of
placeholders would be worse than having none. `deploy/k8s/base/secret.example.yaml` is a worked
example; create the real one out of band:

```bash
kubectl -n dropshelf create secret generic dropshelf-secrets \
  --from-literal=DROPSHELF_DATABASE_URL='postgres://dropshelf:...@host:5432/dropshelf?sslmode=require' \
  --from-literal=DROPSHELF_AUTH_OIDC_CLIENT_SECRET='...' \
  --from-literal=DROPSHELF_AUTH_SESSION_SECRETS="$(openssl rand -hex 32)"
```

Add `AWS_ACCESS_KEY_ID` and `AWS_SECRET_ACCESS_KEY` unless the ServiceAccount carries the identity.
On the `sqlite` overlay, leave `DROPSHELF_DATABASE_URL` out: that overlay's `config.yaml` names the
file on the persistent volume, an environment variable outranks the file, and a leftover key here
would point the single replica somewhere else without saying so.

**Step four, apply an overlay.**

```bash
kubectl apply -k deploy/k8s/overlays/postgres
# or
kubectl apply -k deploy/k8s/overlays/sqlite
```

| | `postgres` | `sqlite` |
| --- | --- | --- |
| Replicas | 2 | 1 |
| Strategy | `RollingUpdate`, `maxUnavailable: 0`, `maxSurge: 1` | `Recreate` |
| Storage for metadata | The Secret's `DROPSHELF_DATABASE_URL` | A 5Gi `PersistentVolumeClaim` at `/data` |
| PodDisruptionBudget | `minAvailable: 1` | None, on purpose: with one replica any budget blocks node drains forever |

Sites are immutable and the store is shared, which is why two versions of the server can serve side
by side for the length of a rolling update. The `sqlite` overlay cannot do that: the claim is
`ReadWriteOnce` and the database has one writer, so the old pod has to be gone before the new one
starts, and a rollout there is a short outage. On a CSI driver published with `fsGroupPolicy: None`,
which does not honour the pod's `fsGroup`, that claim needs an init container to `chown /data`
instead.

**The Ingress** carries no annotations by default, because no controller is assumed. For
ingress-nginx, add its tuning to `deploy/k8s/base/ingress.yaml`:

```yaml
nginx.ingress.kubernetes.io/proxy-body-size: 110m
nginx.ingress.kubernetes.io/proxy-read-timeout: "900"
nginx.ingress.kubernetes.io/proxy-send-timeout: "900"
```

The body size must exceed `deploy.maxZipBytes`, which is 100 MiB by default. The two timeouts must
cover `server.timeouts.upload`, 15 minutes by default, which also covers the long poll on
`GET /deploys/{id}?wait=`. Add an `ingressClassName` if the cluster has no default class. The backend
port is named rather than numbered in both rules, so no route there can reach the metrics listener.

**The grace period and the shutdown budget go together.** `terminationGracePeriodSeconds: 60` in the
base is sized for `server.timeouts.shutdown`, 50 seconds, which is how long an in-flight deploy gets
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
the pod on a node with room for both. The overlays set `cache.maxBytes: 8GB`, below the volume on purpose:
a file a request still holds open after eviction keeps its blocks until that handle closes, and a
fill in progress takes space before it is counted, so the index under-reports the volume for moments
at a time, and a pod whose `emptyDir` exceeds its `sizeLimit` is evicted by the kubelet. Raise the two
together. Never give this volume `medium: Memory`: that is a tmpfs, and it puts the cache back in
RAM. The cache is disposable and is emptied at every startup, so a pod restart starts cold; that is
by design, and `make k8s-render` refuses a persistent volume in its place.

**Metrics** are annotated on the pod template for a Prometheus that discovers pods itself
(`prometheus.io/scrape`, `port`, `path`). Under prometheus-operator, add a ServiceMonitor and a metrics
port on the Service instead, and those annotations simply go unread. The Service publishes only
`http`, so metrics stay inside the cluster either way.

**Verifying a render** without applying it: `make k8s-render` renders both overlays and asserts the
deployment values at their YAML paths, so a probe pointing at the wrong path or a UID with an extra
digit fails the check rather than passing a text search.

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
   from the ID token, and a claim that is absent counts as unverified: with
   `requireVerifiedEmail: true` such a login is refused, and it can never attach a new subject to an
   existing account. Database and social connections carry the claim. Where the ID token arrives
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
   and attach to an existing account. If a connection genuinely does not verify addresses, the
   choices are to fix that in the directory or to set `requireVerifiedEmail: false`, which drops the
   check for every connection at once and is a decision to make deliberately.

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

**`requireVerifiedEmail`** needs the provider to put `email_verified: true` in the ID token. Absent
counts as unverified, and such a login is refused. So check the ID token your provider actually
issues before you turn it on. Where the claim is missing, and Entra ID does not emit it by default,
the two ways out are to add it at the provider, through a claims mapping policy or the equivalent, or
to set `requireVerifiedEmail: false` and rely on the directory having verified the address. Dex emits
it for its static password users, which is what the development stack relies on.

**The redirect URI** to register is always `<publicBaseURL>/auth/callback`, and the post-logout URL is
`<publicBaseURL>/`.

**Restricting who may sign in** is `auth.oidc.allowedEmailDomains`, an empty list meaning any
address. It is a domain check on the verified address, not a substitute for configuring the provider's
own access rules.

## 6. Configuration reference

One YAML file, its path from `--config` or `DROPSHELF_CONFIG`. **There is no default path:** with
neither set, dropshelf reads no file and runs on the built-in defaults plus environment overrides.
Precedence is environment variables, then the file, then the defaults.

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

`baseDomain` is a bare hostname: no scheme, no port, no path. `publicBaseURL` must be an http or https
URL whose hostname equals `baseDomain`, with no path other than `/`, no query and no fragment. They
are a coupled pair and validation enforces it, because the router classifies a request by
`baseDomain`, so the dashboard sends `Origin: <scheme>://<baseDomain>` and a `publicBaseURL` on another
host would fail the CSRF check on every write. The origin is normalised the way a browser writes one,
host lower-cased and the scheme's default port dropped.

`trustedProxies` is a list of CIDRs whose `X-Forwarded-For` is honoured. Set it to the Ingress
controller's pod range or client IPs never reach the logs. `metricsListen` may not be empty.
`readHeader` and `idle` must be positive, because net/http reads zero as no limit and that leaves the
listener open to slowloris.

### database

| Key | Default | Environment variable |
| --- | --- | --- |
| `database.driver` | `sqlite` | `DROPSHELF_DATABASE_DRIVER` |
| `database.url` | `file:/data/dropshelf.db` | `DROPSHELF_DATABASE_URL` |
| `database.autoMigrate` | `true` | `DROPSHELF_DATABASE_AUTO_MIGRATE` |

`driver` is `sqlite` or `postgres`. `url` must be a URL with a scheme, `file:/data/dropshelf.db` or
`postgres://user:pass@host/db?sslmode=require`; keyword DSNs are not supported. On `sqlite` the file
may not be inside `server.spoolDir`. The value is never echoed in a validation error, because a URL
carries a password.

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

`driver` is `s3` or `fs`. Set `endpoint` and `forcePathStyle: true` for MinIO. `checksums` is `auto`,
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
| `auth.oidc.requireVerifiedEmail` | `true` | `DROPSHELF_AUTH_OIDC_REQUIRE_VERIFIED_EMAIL` |
| `auth.admins.emails` | empty | `DROPSHELF_AUTH_ADMINS_EMAILS` |
| `auth.admins.claim.name` | empty | `DROPSHELF_AUTH_ADMINS_CLAIM_NAME` |
| `auth.admins.claim.values` | empty | `DROPSHELF_AUTH_ADMINS_CLAIM_VALUES` |
| `auth.session.secrets` | empty, **at least one required for oidc** | `DROPSHELF_AUTH_SESSION_SECRETS` |
| `auth.session.ttl` | `24h` | `DROPSHELF_AUTH_SESSION_TTL` |

`provider` is `oidc` or `none`. Each session secret must be at least 32 bytes; the first signs and all
of them verify, which is what makes rotation a prepend. `ttl` must be positive, and renewal happens
past half of it.

### Cookies

An instance sets three cookies, two of which a signed-in person carries all the time. Every one of
them is `HttpOnly`, `SameSite=Lax` and `Path=/`, and every one loses its name prefix and its `Secure`
flag when `publicBaseURL` is http, because browsers refuse a prefixed cookie over plain http. That is
the only thing the scheme changes about them, and it is why a proxy terminating TLS must be matched
by an https `publicBaseURL`.

| Cookie over https | Over http | Host | What it is |
| --- | --- | --- | --- |
| `__Host-dropshelf_session` | `dropshelf_session` | the control plane only | The dashboard and API session. Encrypted and authenticated with `auth.session.secrets`, lifetime `auth.session.ttl`, renewed past half of it. |
| `__Secure-dropshelf_visitor` | `dropshelf_visitor` | `Domain=.<baseDomain>`, so every site host | What lets a signed-in member open a site. Same encryption and lifetime as the session cookie, and the cookie kind is bound into the encryption so neither can verify as the other. |
| `__Host-dropshelf_auth` | `dropshelf_auth` | the control plane only | The login state between `/auth/login` and `/auth/callback`, ten minutes at most, cleared as the callback consumes it. It exists only during a sign-in. |

No cookie says which version a site shows. A preview is an address, `v<n>--<slug>.<baseDomain>`,
rather than a mode a site's own address is put into, so there is no preview state in a browser for an
operator to reason about and none of the cookies above has anything to do with it. The address is
described under [preview hosts](#preview-hosts) below.

`POST /auth/logout` clears the session and the visitor cookie, which is all there is to clear.

### preview hosts

A manager previewing one version of a site is served it at `v<n>--<slug>.<baseDomain>`, where `<n>`
is that version's number within its site: `v7--blog.<baseDomain>` is the seventh deploy of `blog`. It
is a name of the site's base domain like any site host. Three things follow that an operator should
know before a rollout.

It is **one DNS label**, so the wildcard certificate and the wildcard Ingress rule this document
already prescribes cover it with no change: `*.<baseDomain>` matches `v7--blog` exactly as it matches
`blog`. Nothing needs a second wildcard, which TLS could not give. The label is built this way rather
than as `v7.blog.<baseDomain>` for precisely that reason. `--` is safe as the separator because a
slug may never contain it. Eight characters of the label are reserved for the version, which is why a
slug may be at most 53 characters rather than the 63 a label allows: `8 + 2 + 53` is that 63. The
reservation is fixed rather than fitted to the version in hand, so every site has a preview address
by construction rather than by luck, and keeps it however many times it is deployed.

It is **the same origin rules as any site host**: the visitor cookie is scoped to `Domain=<baseDomain>`
and so reaches it, and a manager who is signed out is bounced through the control plane's login and
returned to the preview host, because the return address is checked as one label under the base domain.

What it is **not** is public. The host carries no authority of its own: every request to it is checked
for the same manage rights the dashboard checks, and anything else is answered with the page an
address that names nothing gets, so the refusal cannot be used to learn which versions exist. The
version is looked up within the site the slug resolved to, so one site's name can never reach
another site's version. Responses carry `Cache-Control: private, no-store` and
`X-Dropshelf-Preview: <deployId>`, which are worth knowing when a proxy or a CDN in front of the site
hosts is being debugged: the header says at a glance that an answer came from a version's own host
rather than from what visitors see, and the `no-store` is there because those bytes must never be
stored where a visitor can be handed them. The header carries the deploy id and not the version
number, because that is the handle the API's other routes take and it is the same whichever way the
address is spelled.

If anything in front of the cluster pins exact host names rather than the wildcard, a CDN host
allowlist or a WAF rule, it has to admit these names too or previewing stops working while the sites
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
| `limits.maxSitesPerUser` | `100` | `DROPSHELF_LIMITS_MAX_SITES_PER_USER` |
| `tokens.defaultTTL` | `90d` | `DROPSHELF_TOKENS_DEFAULT_TTL` |
| `tokens.maxTTL` | `365d` | `DROPSHELF_TOKENS_MAX_TTL` |

`maxConcurrentDeploys` is per replica: beyond it a deploy request is refused with 503 and a
`Retry-After`, and the client should retry, possibly against another replica. `leaseTTL` is how long a
pending deploy's lease lives, so a replica that dies blocks redeploys to that site for about that long
rather than forever. `limits.maxSitesPerUser` counts live sites owned, `0` disables the limit, and
admins are exempt. Both token lifetimes must be positive and `defaultTTL` may not exceed `maxTTL`; a
request asking for longer than `maxTTL` is capped silently, not refused, so the response's `expiresAt`
is the authority.

`keepHistory` is how many finished versions each site keeps besides the live one, drafts included,
ranked by upload time. Beyond that count a version's objects are purged once `supersededGracePeriod`
has passed and it can no longer be previewed or published; its row stays so the dashboard can say so.
`0` keeps no version history at all, which is the way to get the old storage profile back if that is
what you want. Be aware of what it costs: the ranking covers drafts and superseded versions together,
so with `0` a draft is purged as soon as `supersededGracePeriod` has passed since it finished
uploading. A draft not published inside that window is gone, which in practice turns drafts off. It
is not the pre-versions behaviour, which never touched a draft, because drafts did not exist then.

Unlike retention, a token lifetime is not held to whole days. `12h` is a legitimate value, and the
server then renders it in Go's own duration format, `12h0m0s`, wherever it reports it.

### retention and slugs

| Key | Default | Environment variable |
| --- | --- | --- |
| `retention.default` | `7d` | `DROPSHELF_RETENTION_DEFAULT` |
| `retention.presets` | `[1d, 7d, 30d, 90d]` | `DROPSHELF_RETENTION_PRESETS` |
| `retention.maxCustom` | `365d` | `DROPSHELF_RETENTION_MAX_CUSTOM` |
| `retention.allowPinned` | `true` | `DROPSHELF_RETENTION_ALLOW_PINNED` |
| `slugs.reserved` | 26 names, see below | `DROPSHELF_SLUGS_RESERVED` |

Every retention value must be a positive whole number of days, and validation enforces it: retention
is stored and computed in whole days below the configuration, so `12h` would floor to zero and every
new site would expire the moment it was created. `default` may not exceed `maxCustom`, and neither may
any preset. The presets drive the dashboard's chips; the API accepts any `Nd` from `1d` to `maxCustom`,
and `pinned` when `allowPinned` is true.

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
contain, or be contained by `server.spoolDir`, `storage.fs.root`, or the directory containing the
SQLite file named by `database.url`; validation names both settings when they overlap. `maxBytes`
bounds the indexed files in that directory and is disk, not memory: size it below the volume behind
it, 80 percent is the shipped ratio, for the reasons the Kubernetes section gives. `maxObjectBytes`
is the cut-off above which an object streams from the bucket uncached on every request; it may not
exceed `maxBytes`. `manifestMaxBytes` is the one cache that stays in memory, because a parsed
manifest is consulted on every request: it bounds the JSON as fetched, while what the cache retains
is the parsed manifest, which measures 1.3 to 1.6 times its own encoding, which is why the default
is 40MB against a 512Mi container. `log.level` is `debug`, `info`, `warn` or `error`; `log.format` is
`json` or `text`.

### Secrets

Four variables an operator supplies rather than writing into the file:

| Variable | Used for |
| --- | --- |
| `DROPSHELF_DATABASE_URL` | `database.url`, which carries a password |
| `DROPSHELF_AUTH_OIDC_CLIENT_SECRET` | `auth.oidc.clientSecret` |
| `DROPSHELF_AUTH_SESSION_SECRETS` | `auth.session.secrets`, comma separated for rotation |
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

### The single-replica shape on SQLite and local files

The smallest deployment is one container, one SQLite file and a directory of blobs. It is a single
replica by definition: SQLite has one writer, and the object cache and manifest cache are per process.

Prepare a dedicated host cache directory with capacity above the default `cache.maxBytes: 1GB`,
leaving at least 20 percent headroom. The directory must be writable by the container's UID 65532;
on a Linux Docker host, create it and set its owner before running the container:

```bash
mkdir -p ./dropshelf-cache
sudo chown 65532:65532 ./dropshelf-cache
docker run --rm --read-only --tmpfs /tmp/dropshelf:mode=1777 \
  -v "$PWD/dropshelf-cache:/var/cache/dropshelf" \
  -e DROPSHELF_CACHE_DIR=/var/cache/dropshelf \
  -e DROPSHELF_SERVER_SPOOL_DIR=/tmp/dropshelf/spool \
  -e DROPSHELF_SERVER_BASE_DOMAIN=drop.localhost \
  -e DROPSHELF_SERVER_PUBLIC_BASE_URL=http://drop.localhost:8080 \
  -e DROPSHELF_DATABASE_URL=file:/tmp/dropshelf/o.db \
  -e DROPSHELF_STORAGE_DRIVER=fs \
  -e DROPSHELF_STORAGE_FS_ROOT=/tmp/dropshelf/blobs \
  -e DROPSHELF_AUTH_PROVIDER=none \
  -p 8080:8080 ghcr.io/dropshelf/dropshelf:dev serve
```

That is a throwaway for site data: the database and blobs are on a `tmpfs` and go with the container.
Note the shape of it, because it is the shape a real single-host deployment needs too.
**Three sibling directories.** The spool is `/tmp/dropshelf/spool`, the database is
`/tmp/dropshelf/o.db` and the blob root is `/tmp/dropshelf/blobs`, and none of the three is inside
another. Leaving `server.spoolDir` at its default of `/tmp/dropshelf` with a database at
`file:/tmp/dropshelf/o.db` is the natural mistake, and
validation refuses it by name: the spool directory is emptied at every startup, so both would be
deleted before the first request.

The fourth directory, the object cache at `/var/cache/dropshelf`, is the dedicated host bind mount
in the command above. It must be writable and is cleared at startup even though its host directory
survives the container. Validation refuses overlap in either direction with the spool and the blob
root, and a SQLite file inside the cache, so the cache is outside all three. A bind mount has no automatic size
limit: provision its filesystem above `cache.maxBytes` and monitor its free space.

For something durable, provide three mounts:

- a volume at `/data` with `DROPSHELF_DATABASE_URL=file:/data/dropshelf.db` and
  `DROPSHELF_STORAGE_FS_ROOT=/data/blobs`, which are the defaults,
- a writable mount at `/tmp/dropshelf` for the spool, which may be a `tmpfs` and holds nothing that
  has to survive,
- and a writable mount at `/var/cache/dropshelf` for the object cache, sized above `cache.maxBytes`,
  which may also be a `tmpfs` if the host has the memory and holds nothing that has to survive.

The container writes as UID 65532, so a mounted host directory has to be writable by that uid.

## 8. Upgrades

**Back up first.** `docs/runbook.md` has the procedure for both drivers. This is not a formality: there
are no down migrations.

**Rotating a secret does not roll the pods, on the chart.** The chart hashes the ConfigMap into the
pod template, so a configuration change rolls the Deployment by itself. It cannot hash a Secret it
does not render, so after changing a value in `secrets.existingSecret`, run
`kubectl -n dropshelf rollout restart deployment/dropshelf`. The failure is silent otherwise: the old
credential stays in the running pods until something else restarts them.

**The cache volume, from the release that moves the object cache to disk.** That release adds a
required directory, `cache.dir`, and a deployment that upgrades without providing it fails at startup
with the directory named in the error, because the root filesystem is read-only. Before applying it,
add the `cache` volume and mount from `deploy/k8s/base/deployment.yaml`, its `12Gi` ephemeral-storage
request, and `cache.maxBytes` from the overlay ConfigMaps to your own manifests. Keep `cache.dir`
at the mounted default `/var/cache/dropshelf`, or set `DROPSHELF_CACHE_DIR` to a writable path and
size `DROPSHELF_CACHE_MAX_BYTES` below its capacity. Compose needs the second tmpfs and
`cache.maxBytes: 100MB` from the shipped configs.
There is no fallback to the old in-memory cache, by decision;
The 2026-09-13 disk object cache design has the reasoning. Local development needs nothing
moved: `deploy/dev/config.yaml` adds `cache.dir: .dropshelf-dev/cache` beside the spool, the blob root
and the database file, which stay where they were.

**Version history is on by default, from the release that adds it.** An instance that upgrades with no
`deploy.keepHistory` key in its configuration starts keeping up to five finished versions per site
besides the live one, drafts included, where it used to keep the live one alone. Nothing fails and
nothing has to be added, but storage grows with it: a site whose author uploads often costs up to six
times what it did, bounded by how many versions that author uploads and by
`deploy.supersededGracePeriod`, after which everything beyond the kept count is purged. To keep the
old storage profile, set `deploy.keepHistory: 0` (`DROPSHELF_DEPLOY_KEEP_HISTORY=0`) with the upgrade.
Read what that costs in section 6 first, because the same ranking covers drafts: with `0` an
unpublished draft is purged once `deploy.supersededGracePeriod` has passed since it finished
uploading, which in practice turns drafts off.

**Members can write on each other's sites, from the release that adds people.** Likes, bookmarks,
comments and profiles arrive switched on and no key turns them off, so from that upgrade any member
who can see a site can like, bookmark and comment on it, and every member has a profile page any
other member can read. Two things follow for an operator. The database grows by three small tables,
whose rows the reaper removes with the site they belong to, and by three columns on the user row. The
bucket gains one object per member who uploads a picture, at `users/<user id>/avatar`, bounded by
`profiles.maxAvatarBytes` and replaced in place rather than accumulated, so the ceiling is the member
count times that cap. If your instance wants smaller comments or smaller pictures than the defaults,
set `social.maxCommentBytes` and `profiles.maxAvatarBytes` with the upgrade rather than after it: a
cap bounds what is written from the moment it is applied and never touches what is already stored.

Comments are the one growth here you cannot size in advance. Nothing caps how many a site or a member
may have and no route is rate limited, so `social.maxCommentBytes` bounds one comment and not the
total. What bounds the total today is retention: a comment belongs to a site, and the reaper deletes a
site's comments when it purges the site, so a thread on a site with a retention window goes when that
window closes and only a pinned site keeps one indefinitely. The levers if that is not enough are a
smaller `social.maxCommentBytes`, a rate limit in front of the instance at the Ingress, and deleting
comments, which an admin may do on any of them.

**Migrations.** With `database.autoMigrate: true`, the default, every replica migrates at startup under
`pg_advisory_xact_lock` on Postgres and `BEGIN IMMEDIATE` on SQLite, so replicas starting at once
serialise and the second finds nothing to do. To keep schema changes out of the serving path instead,
set `autoMigrate: false` and run `dropshelf migrate` as a Job or an init container: it applies the
schema and exits without ever opening a listener. On the chart, `migrations.mode: job` is that Job
for the Postgres shape; the SQLite shape keeps startup migrations, because a separate pod cannot
mount the ReadWriteOnce claim the server holds.

**The N-1 rule.** Every migration is compatible with the previous minor release's binary, because a
rolling update runs old and new pods against the new schema at the same time. So upgrade one minor
version at a time, and do not skip a release. On the `sqlite` overlay the question does not arise,
since `Recreate` means the old pod is gone before the new one starts.

**The upgrade itself** is a change of image tag: edit `newTag` in the base's `images` block, or set it
on the overlay, and apply. On the `postgres` overlay this is a rolling update with no downtime, since
sites are immutable and two versions can serve side by side. On the `sqlite` overlay it is a short
outage. The tag has to be a fixed one; `make k8s-render` refuses `:latest` and the other moving names,
because upgrading by leaving a moving tag in place is how the N-1 rule above gets broken by a node
event rather than by a decision.

Versioning is semver. The v0 phase ships as `0.x` releases. Pre-release tags such as `v0.1.0-rc.1`
publish that tag alone and never `:latest`; section 2 has the whole rule.

## What is not here

Deliberately absent from v0, and named so nobody goes looking: there is no Helm chart, no CLI, no MCP
server, no rollback to a previous deploy, and no admin panel beyond disabling a user. Backups of the
bucket are the operator's own arrangement: enable bucket versioning or replication if the organisation
needs deleted sites to be recoverable, because dropshelf itself does not keep them.
