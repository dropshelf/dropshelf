# dropshelf runbook

Eight procedures, one per section. Each says what you would see, what to do, and how to confirm it
worked. `docs/deployment.md` covers first-time setup and every configuration key.

Two facts that come up in several of these, so they are stated once here.

**`server.spoolDir` is emptied at every startup.** The spool directory, the SQLite database file and
the `fs` blob root must therefore be three separate directories, and neither of the latter two may
sit inside the spool. Validation refuses that nesting at startup and names the setting.

**Requests are not logged.** Neither host class writes a line per request, so a 500 seen by a client
may leave nothing at all in the container log. `/readyz` is the first thing to read when a whole
class of requests is failing, and section 6 is about reading it.

## 1. Rotating session secrets

**When.** On a schedule, or after a secret has been exposed. Rotation is a prepend, never a replace:
the first secret in the list signs and every secret in the list verifies, which is what lets cookies
issued under the old one keep working while nothing new is signed with it.

**Do this.**

1. Generate a new secret of at least 32 bytes and put it **first** in the list, keeping the old one:

   ```bash
   kubectl -n dropshelf create secret generic dropshelf-secrets \
     --from-literal=DROPSHELF_AUTH_SESSION_SECRETS="$(openssl rand -hex 32),<the current secret>" \
     --from-literal=DROPSHELF_DATABASE_URL='...' \
     --from-literal=DROPSHELF_AUTH_OIDC_CLIENT_SECRET='...' \
     --dry-run=client -o yaml | kubectl apply -f -
   ```

   The variable is a comma separated list precisely for this.

2. Roll the pods, because the value is read at startup:

   ```bash
   kubectl -n dropshelf rollout restart deployment/dropshelf
   kubectl -n dropshelf rollout status deployment/dropshelf
   ```

3. **Wait out `auth.session.ttl`,** 24 hours by default. Every cookie signed with the old secret has
   expired by then, the one captured for the check below included, which is what observation 4 turns
   on.

4. Remove the old secret, leaving only the new one, and roll again.

**Confirm.** Four observations, three of them during the procedure rather than after it, and each
one can come back wrong. Before step 1, sign in to the dashboard in a browser, leave that tab open,
and copy the value of its session cookie: `__Host-dropshelf_session` over https, `dropshelf_session`
over plain http. That one session is what the observations follow. This function replays a captured
value and prints both the answer and any cookie the server re-issued while answering:

```bash
me() { # me <cookie value>
  curl -sS -o /dev/null -D - -w 'status %{http_code}\n' https://drop.example.com/api/v1/me \
    -H "Cookie: __Host-dropshelf_session=$1" \
    | sed -n 's/^[Ss]et-[Cc]ookie: \(__Host-dropshelf_session=[^;]*\).*/renewed \1/p; /^status /p'
}
```

1. **After step 2, the captured cookie still answers `200`.** Every secret in the list verifies, so
   a cookie sealed under the old one is still good. A `401` says the old secret is not in the list
   the running pods hold: step 1 replaced it rather than prepending it, or the roll picked up some
   other value. Every session that has not been re-issued since is already signed out, so put the
   old secret back after the new one, roll, and begin again. A `200` here does not by itself say the
   new secret is loaded; observation 3 is what shows that.

2. **During step 3, that session is re-issued and the new value differs from the old.** Renewal
   happens on the first request past half of `auth.session.ttl`, twelve hours by default, so once
   the session is past that point one page load, or one `me`, prints a `renewed` line carrying a
   value that is not the one you sent. Keep it. No `renewed` line means the session has not reached
   half its TTL yet, so wait and repeat rather than concluding renewal is broken. A session that
   makes no request at all during the wait is never re-issued, which is what observation 4 is about.

3. **After step 4, the re-issued value still answers `200`.** Only the new secret is in the list
   now, so a cookie that still verifies can only have been sealed under it: this is the observation
   that the new secret is the one signing. A `401` says the secret that was signing during the wait
   is not the one that survived step 4, either because the new secret was not first in the list or
   because the roll in step 2 never took effect. Everything re-issued during the wait was sealed
   under the old secret and step 4 has just signed all of it out; those people log in again, and the
   order of the list is what to check before the next rotation.

   There is a third cause and it is benign, so check it first: the re-issued value carries its own
   expiry, `now + auth.session.ttl` as of the moment it was re-issued, so once a full TTL has passed
   since that `renewed` line it has aged out on its own, exactly as observation 4 says the captured
   value does. It fails in the safe direction and it looks identical from here, so an operator who
   has not looked at the clock goes off checking list order for nothing.

4. **After step 4, the old secret is out of use, which is the one thing a replay cannot show you.**
   A session cookie carries its own expiry, `now + auth.session.ttl` as of the moment it was issued
   or last re-issued, and that expiry is inside the sealed payload: a secret in the list has to open
   the cookie before anything can read it, and the expiry is checked immediately after
   (`internal/auth/session.go`). So the two refusals are one line apart and indistinguishable from
   out here, both a plain `401`. Step 3 waits a full TTL, so by step 4 the cookie captured before
   step 1 has aged out on its own and answers `401` whether the old secret was removed or not.
   Read what the pods hold instead:

   ```bash
   kubectl -n dropshelf get secret dropshelf-secrets \
     -o go-template='{{index .data "DROPSHELF_AUTH_SESSION_SECRETS" | base64decode}}{{"\n"}}' | tr , '\n'
   kubectl -n dropshelf get pods -l app.kubernetes.io/name=dropshelf \
     -o custom-columns=NAME:.metadata.name,START:.status.startTime
   ```

   The first command prints the list the Secret now holds, which should be one line and should be
   the new secret. Two lines means step 4's edit did not land and the old key is still verifying.
   The second command prints when each pod started, and every one of those has to be later than the
   moment you applied the Secret, because the list reaches the process through `envFrom` at pod
   start: a pod that was not replaced still holds the old key in memory whatever the Secret now
   says, and still accepts cookies sealed under it. A pod older than the edit means the roll did not
   happen or did not finish, so roll again and read both again.

**If you skip step 3** and remove the old secret in one move, everyone whose cookie has not been
re-issued in the meantime is signed out at once and has to log in again. That is inconvenient rather
than damaging, and it is the recovery if a secret has actually leaked: do exactly that, deliberately.
It is also the one timeline in which replaying the captured cookie proves something, because less
than `auth.session.ttl` has passed since it was issued and it has not aged out: `me` on it answers
`200` before the roll and `401` after, and that `401` is the old secret being refused rather than a
cookie expiring. Observations 1 to 3 have no waiting period to happen in, and the sign-out is the
point rather than a fault; observation 4's reading of what the pods hold applies here too.

## 2. Disabling a user

**When.** Somebody has left, or an account is compromised. Disabling is dropshelf's own switch and
does not touch the identity provider; if the account still exists there, deactivate it there too.

**Do this.** Either turn on **Show all sites** in the dashboard header, find one of their sites, and
use **Disable user** beside the owner's email, or call the API directly:

```bash
curl -sS -X PATCH "https://drop.example.com/api/v1/admin/users/<id>" \
  -H "Authorization: Bearer $DROPSHELF_TOKEN" -H "Content-Type: application/json" \
  -d '{"disabled": true}'
```

The token has to belong to an admin, since the admin flag comes from the owning user's row either
way. The user id is the `owner.id` on any of their sites, from `GET /api/v1/sites?all=true`. The
endpoint refuses an admin disabling their own account, since the last admin locking themselves out has
no way back.

**What stops, and when.**

| | When |
| --- | --- |
| The dashboard and the API, with a session cookie | At once on the replica that served the call, and within 30 seconds on the others. The control plane reads the user row on every request through a per-replica cache of 30 seconds, and this endpoint invalidates only its own replica's copy, so 30 seconds is the cross-replica bound. |
| Their personal access tokens | At once, on every replica. Token authentication reads the owner's row itself rather than through that cache. |
| Signing in again | At once. Login refuses a disabled user with a 403 page. |
| An existing visitor cookie on site hosts | Within half of `auth.session.ttl`, twelve hours by default. A site host trusts the cookie until it is renewed, and renewal is what re-reads the row and fails closed. |
| Their sites | Never. Sites stay up and keep their retention. Delete them separately if that is what you want. |

**Confirm.** `GET /api/v1/admin/users/<id>` is not a route, so read the answer of the PATCH itself:
`disabledAt` is a timestamp rather than null. In the dashboard, that person's next action answers
401.

**Re-enabling** is the same call with `{"disabled": false}`, which the dashboard does not offer in
v0. It clears `disabled_at` and the account works again from the next request.

## 3. Force-expiring a site

**When.** Something must stop being served sooner than its retention allows.

**Sooner, but not now.** Set a one-day window, which recomputes `expires_at` from the moment of the
call:

```bash
curl -sS -X PATCH "https://drop.example.com/api/v1/sites/<slug>" \
  -H "Authorization: Bearer $DROPSHELF_TOKEN" -H "Content-Type: application/json" \
  -d '{"retention":"1d"}'
```

**Now.** Delete it:

```bash
curl -sS -X DELETE "https://drop.example.com/api/v1/sites/<slug>" -H "Authorization: Bearer $DROPSHELF_TOKEN"
```

That answers 204 immediately, and 409 while a deploy of that site is still running. The slug is free
from that moment, because the unique index covers only undeleted rows.

**Confirm.** The site's address stops serving within a minute: expiry is checked against `expires_at`
on every request, so it is exact on the replica that handles it and within the five second slug cache
everywhere else. A deleted site's address answers a 404 page headed "This site was deleted" naming the
date, for as long as the soft-deleted row survives, and the generic "No site at this address" page
after the reaper has purged it. An expired site answers "This site expired" naming the date. Neither
page reloads itself.

**What deleting does not do immediately.** The objects go on the reaper's next purge pass, which
claims rows soft-deleted at least ten seconds ago, so files last a little longer than the serving
does. If the point of the exercise is that the bytes are gone, watch
`dropshelf_reaper_processed_total{step="purge"}` move, and remember that bucket versioning, if you
enabled it, keeps its own copies.

**A retention change is safe to send during a deploy** of the same site: it writes retention and
nothing else, and the answer describes the site after the change, so a `currentDeploy` appearing in
the response to a PATCH sent during a first deploy is that deploy having gone live rather than an
error. On Postgres there is one narrow exception: a retention change committing inside the window of a
deploy's flip transaction can be reverted by that flip, because the flip re-reads the site row under
`READ COMMITTED` without a row lock. It cannot affect what the site serves, and sending the change
again fixes it. SQLite is not exposed to it, its transactions being `BEGIN IMMEDIATE`.

## 4. A full spool directory

**Symptoms.** Deploys fail with 500 and nothing else changes: `/healthz` is fine, the dashboard
serves, existing sites serve, and reads all work. In the container log there is **nothing**, because
the errors behind that 500 (`deploy: read body: ...` from a failed write, or a failed
`CreateTemp`) are not mapped to a status of their own and unmapped errors are answered 500 without a
log line. `/readyz` answers 503 with `not ready: spool: ...` when the directory cannot take a file at
all, which is the case you can see from outside; a directory that is merely out of space may still
take the probe's empty file and pass.

**Why it fills.** Every deploy spools its compressed upload and then the files it inflates. Four
concurrent 100 MiB deploys is what the base's `emptyDir` `sizeLimit: 2Gi` is sized for. Two things
change that arithmetic: raising `deploy.maxZipBytes` or `deploy.maxTotalBytes`, and raising
`deploy.maxConcurrentDeploys`.

**Do this.**

- **Raise the volume** to match the limits you have set. In `deploy/k8s/base/deployment.yaml`:

  ```yaml
  - name: spool
    emptyDir:
      sizeLimit: 4Gi
  ```

  An `emptyDir` is node storage, so the size has to fit the node's ephemeral storage as well.

- **Or lower the concurrency.** `deploy.maxConcurrentDeploys` is per replica, and beyond it a deploy
  request is refused with 503 and a `Retry-After` rather than being queued, which the client is told
  to retry. Lowering it trades a slower queue for a spool that cannot fill.

- **Or clear it now.** Deleting the pod is the fastest recovery: the `emptyDir` is remade empty, and
  nothing that has to survive lives there. Anything in that directory belongs to a deploy that this
  replica can no longer finish, which is why the server empties it at every startup anyway. On the
  Compose stack the same move is `make compose-recreate`, for the reason section 6 gives.

**Confirm.** `/readyz` answers `ready`, and a real deploy succeeds. A probe alone is not enough here:
the readiness check writes one empty file, so it passes on a directory with a few kilobytes left.

## 5. A stuck pending deploy

**Symptoms.** A site cannot be redeployed: every attempt answers 409 "Deploy in progress". The
dashboard's row shows a site with no deploy serving, or an old one. Usually the replica that held the
deploy died mid-flight.

**How it resolves itself.** A pending deploy carries a lease it renews while it runs. Once
`lease_until` has passed, the reaper's janitor step marks the deploy `failed` with the error
`deploy abandoned: the replica running it stopped renewing its lease`, deletes the objects it had
uploaded, and, if this was a brand-new site with nothing serving, soft-deletes the site row with the
reason `failed_first_deploy`, which frees the slug. The window is `deploy.leaseTTL` (two minutes) plus
up to one `reaper.interval` (one minute), so about three minutes at the defaults, not thirty.

**Do this.** Wait about three minutes and retry. Nothing needs to be run by hand.

**Confirm.** `GET /api/v1/deploys/<id>` reports `status: "failed"` with that error text, and the
redeploy is accepted. `dropshelf_reaper_processed_total{step="janitor_failed"}` moves when the janitor
does the work.

**When to look at the replica that held it.** If the 409 outlives the window by a wide margin, the
reaper is not running or is failing. Check `dropshelf_reaper_last_run_timestamp` against now on every
replica: a value that stops advancing says the loop is stuck, and `dropshelf_reaper_errors_total`
rising says the steps are running and erroring. Then read that replica's log for the step name in the
error. The janitor is not per-replica work, so any healthy replica will do it: the one thing a dead
replica can do is hold the lease until it lapses.

**What the deploy's own failure looks like to the person who started it.** The dashboard has already
left that page in most cases. A site whose *first* deploy was abandoned answers a 404 page headed
"Nothing was published here", not a holding page, because the server established that nothing is
coming. A site that was already live goes on serving the version it had.

## 6. A replica that fails readiness

**Symptoms.** `kubectl get pods` shows the pod running but not ready, and Kubernetes has taken it out
of the Service endpoints. `/healthz` still answers 200, so it is not restarted.

**Read the body. It names the dependency.**

```bash
kubectl -n dropshelf port-forward pod/<pod> 8080:8080
curl -i http://127.0.0.1:8080/readyz
```

`/readyz` probes three things and reports the first that fails, and the answer is cached for five
seconds and served to every caller in that window, so a busy load balancer cannot turn the probe into
traffic of its own.

| Body | Meaning |
| --- | --- |
| `ready` | All three answered. |
| `not ready: store: ...` | The metadata store did not answer a trivial query. Postgres unreachable, credentials wrong, connection pool exhausted. |
| `not ready: blob: ...` | The object store did not answer for the container the objects live in: on `s3` a `HeadBucket` of `storage.s3.bucket`, on `fs` the driver's directories. A bucket name that is wrong, an endpoint that is not the bucket's, credentials that cannot reach it, or credentials without `s3:ListBucket`. |
| `not ready: spool: ...` | `server.spoolDir` could not take a file. The rest of the line is the syscall error, usually `permission denied` or `no such file or directory`. |
| `not ready: shutting down` | The pod has had SIGTERM and is draining on purpose. |

**The bucket the probe could not see before.** The blob check used to read one key and treat a missing
object as a reachable store, which it has to be, so nothing it could read told a healthy bucket apart
from a bucket that is not there: on S3 a missing object, a missing bucket and an endpoint that is not
the bucket's all answer a bare 404, and HEAD carries no body to say which. A stack with
`storage.s3.bucket` misspelled therefore reported itself ready and stayed in rotation while every
upload failed. It answers `not ready: blob: ... HeadBucket ... NotFound` now, and that line names the
bucket it asked about. One consequence to know before it surprises you: `HeadBucket` needs
`s3:ListBucket`, which object-level operations do not, so credentials scoped to `GetObject` and
`PutObject` alone will now report not ready. Widen the policy rather than the probe.

**Store versus bucket.** They fail differently and are worth telling apart before you touch anything.
A store failure takes the dashboard and the API with it, because every request reads the user row. A
bucket failure leaves the control plane working and makes sites answer 503 on a cache miss, while a
site whose objects are already in this replica's cache goes on serving. If several replicas fail at
once it is the dependency; if one fails it is that replica.

**The restart trap, which is the one worth recognising on sight.** Symptoms: every deploy answers 500,
identically, in every browser, and this began after the stack was stopped and started or after the
host rebooted. Cause: Docker remounts a `tmpfs` spool mount mode 755 on `start` where it was 1777 on
`create`, so the unprivileged user can no longer write to it. `MkdirAll` at startup still succeeds, so
before the spool check existed the replica reported itself ready and refused every deploy in silence.
Now it answers `not ready: spool: ... permission denied`, and that line is the cue.

The remedy is to **recreate the app container** rather than start it again, because a create
re-establishes the mount's mode and a start does not:

```bash
# the default stack
make compose-recreate
# the dex stack
COMPOSE_PROFILES=dex COMPOSE_APP_SERVICE=dropshelf-dex make compose-recreate
```

The same trap catches the cache tmpfs at `/var/cache/dropshelf`, with one difference in how it shows:
the cache directory is required at startup, so a stack that comes back with that mount mode 755 has
the app container exiting instead of answering `/readyz` with a 503. The error starts with
`cache dir: diskcache: cache failure:` and names the cache path and the failed operation, for example
`create /var/cache/dropshelf/objects: mkdir /var/cache/dropshelf/objects: permission denied`. If old
cache contents remain, the failure can instead name `clear`; a failed scratch-file probe says the
directory `is not writable`. The remedy is the same recreate.

That target is `docker compose up -d --force-recreate --no-deps <the app service>` and then a wait on
`/readyz`. It names no volume and removes none, so Postgres, MinIO, Dex and every deployed site are
untouched: only the container with the broken mount is replaced. A stack brought up on shifted ports
needs the same `DROPSHELF_HOST_PORT` and `DROPSHELF_METRICS_HOST_PORT` here, because the new container
republishes them.

**Do not reach for `make compose-down`.** That target is `docker compose down -v`, and the `-v`
deletes the stack's Postgres and MinIO volumes, so it would answer a mount permission problem by
destroying the database and every stored object. It is the target for starting over from nothing, not
the one for this.

What each step was measured to do on the Compose stack before the disk-cache release, with the
spool as the failing mount. A cache mount that is also unwritable now stops startup earlier:

- `docker compose stop` followed by `start` reproduces the fault. `/healthz` answers 200, sites that
  are already live go on serving, a deploy answers 500, and `/readyz` says
  `not ready: spool: open /tmp/dropshelf/.readyz-2881215967: permission denied`.
- A plain `docker compose up -d` does **not** clear it. Compose finds a container whose configuration
  has not changed, prints `Running`, and leaves the mount exactly as the start left it, so `/readyz`
  answers the same line as before. `--force-recreate` is what turns that no-op into a create.
- After the recreate, `/readyz` answers `ready` and a deploy answers 202. The Postgres system
  identifier, the row counts and the objects in the bucket are the same as before the drill, and the
  two volumes' creation timestamps are unchanged, which is what says they were never replaced.

On Kubernetes the equivalent is deleting the pod, so the `emptyDir` is made afresh. Note the shape of
it: a daemon restart or a host reboot *starts* containers, so a reboot can leave a spool-only fault
that answers `/healthz` and refuses every deploy, or an unwritable cache that stops startup.

**The one failure mode that is not covered.** A filesystem wedged for longer than a second is reported
as a probe timeout by the kubelet, whose `timeoutSeconds` is unset and so 1: with `failureThreshold: 2`
the pod leaves the endpoints while `/healthz` keeps answering, so it is pulled from rotation and not
restarted. That is the right treatment, since a spool that cannot take an empty file inside a second
cannot take a 100 MiB upload.

## 7. Upgrading, with a backup first

**Back up first.** There are no down migrations, and every migration is compatible only with the
previous minor release's binary.

**SQLite.** `dropshelf backup <path>` runs `VACUUM INTO`, so it takes a consistent copy while the
server is running:

```bash
kubectl -n dropshelf exec deployment/dropshelf -- /dropshelf backup /data/backup-$(date +%F).db
```

`/data` is the persistent volume, which is the only writable place besides the spool and the cache
directory, both of which are emptied at every startup so neither is the place for this. It prints
`backup written to <path>`.

**Getting the file off the cluster needs a second pod, not `kubectl cp`.** That command runs `tar`
inside the container and this image has none, so it fails. Attach the same claim to a throwaway pod
that does have a shell and copy from there, or take a volume snapshot through your storage class,
which is the better answer where it exists.

Restore by stopping the single replica, replacing the file, and starting it again:
`kubectl -n dropshelf scale deployment/dropshelf --replicas=0`, put the file in place through that same
second pod, then scale back to 1. Do not replace the file under a running process.

**Postgres.** Standard tooling, from a machine that can reach the database:

```bash
pg_dump --format=custom --file=dropshelf-$(date +%F).dump "$DROPSHELF_DATABASE_URL"
```

or a managed snapshot, which is usually the better answer. Restore with `pg_restore` into an empty
database, point `database.url` at it, and start.

**The bucket is the other half of the state,** and neither command above touches it. A metadata backup
restored beside a bucket that has moved on gives you sites whose objects are gone and objects no row
points at. If the organisation needs deleted or expired sites to be recoverable, enable bucket
versioning or replication: dropshelf keeps nothing once the reaper has purged it.

**Then the upgrade.** Change the image tag and apply:

```bash
kubectl -n dropshelf set image deployment/dropshelf dropshelf=ghcr.io/<owner>/dropshelf:v0.2.0
kubectl -n dropshelf rollout status deployment/dropshelf
```

or edit `newTag` in the Kustomize base's `images` block and `kubectl apply -k` the overlay, which is
the version that stays in git.

With `autoMigrate: true` the new pods migrate at startup under a lock, so replicas starting together
serialise. To keep migrations off the serving path, set `autoMigrate: false` and run them first, as a
Job or an init container. `dropshelf migrate` never opens a listener, which is what makes that safe,
and it prints `migrations applied`. It needs the same configuration the server does, so give the Job
the Deployment's own ConfigMap and Secret rather than running the image bare, which would fail
validation for a missing `server.baseDomain`:

```yaml
apiVersion: batch/v1
kind: Job
metadata:
  name: dropshelf-migrate
spec:
  template:
    spec:
      restartPolicy: Never
      serviceAccountName: dropshelf
      containers:
        - name: migrate
          image: ghcr.io/<owner>/dropshelf:v0.2.0
          args: ["migrate"]
          env:
            - name: DROPSHELF_CONFIG
              value: /etc/dropshelf/config.yaml
          envFrom:
            - secretRef:
                name: dropshelf-secrets
          volumeMounts:
            - name: config
              mountPath: /etc/dropshelf
              readOnly: true
      volumes:
        - name: config
          configMap:
            name: dropshelf-config
```

On the `sqlite` overlay this has to mount the same `ReadWriteOnce` claim, so the Job and the
Deployment cannot run at once: scale to zero, run the Job, scale back.

**Confirm.** `kubectl rollout status` returns, every pod is ready, and the running version is what you
asked for: `dropshelf_build_info{version="...",commit="..."}` on `/metrics`, or
`kubectl -n dropshelf exec deployment/dropshelf -- /dropshelf version`. Then deploy a small site and open
it, because readiness proves the dependencies answer and not that the loop works.

**Rolling back** is the previous image tag, and that is all: sites are immutable, so an older binary
serves the same deploys. What does not roll back is the schema. Going back more than one minor version
is not supported.

## 8. Reading the metrics

`/metrics` is on `server.metricsListen`, port 9090, and never on the main listener, so it is not
reachable through the Ingress. Everything is prefixed `dropshelf_`.

| Metric | Labels | What it tells you |
| --- | --- | --- |
| `http_requests_total` | `host_class`, `method`, `code` | `host_class` is `control` or `site`. The first split to make on any incident. |
| `http_request_duration_seconds` | `host_class`, `route` | `route` is the route pattern on the control plane and the constant `site` for every site host, so a slug never becomes a label. |
| `cache_hits_total`, `cache_misses_total`, `cache_bytes`, `cache_objects` | `cache` = `object` or `manifest` | A hit ratio that collapses after a deploy is normal: deploys are immutable, so a new deploy is a new set of keys. `cache_bytes{cache="object"}` is indexed disk bytes under `cache.dir`; the manifest cache is memory. |
| `cache_errors_total` | `cache`, `op` = `fill`, `open` or `evict` | Each cache-owned failure reported by the hook, including failures recovered within a request. A rising rate can mean more bucket traffic: see section 9. |
| `blob_ops_total`, `blob_op_errors_total`, `blob_op_duration_seconds` | `op` | Bucket traffic and bucket failures. Errors here with readiness still green means intermittent. |
| `deploys_total` | `status`, `source` | `source` is `web` for a session and `api` for a bearer token. |
| `deploy_duration_seconds`, `deploys_in_flight` | | `deploys_in_flight` sitting at `deploy.maxConcurrentDeploys` is why clients are getting 503s. |
| `sites_live` | | Live sites, refreshed once per reaper tick. |
| `reaper_processed_total` | `step` = `expire`, `purge`, `janitor_failed`, `janitor_purged`, `superseded` | What the reaper actually did. |
| `reaper_errors_total` | | One increment per failing step per tick. |
| `reaper_last_run_timestamp` | | Unix seconds of the last tick. |
| `build_info` | `version`, `commit` | Which build is answering. |

Three readings worth knowing before you need them.

**A rising `reaper_errors_total`** means one or more reaper steps are failing every tick, and the
steps are independent so the others still run. The consequence is not lost data but cleanup not done.
An expired site still stops serving on time, because serving checks `expires_at` on every request
(section 3), and what the failing expire step withholds is the soft delete that follows: the row is
not marked deleted, so its name is not freed for reuse and its objects are not eligible for the purge
pass. Deleted sites' objects stay in the bucket for the same reason, and abandoned deploys go on
holding their sites' pending slot, which is what users see as a lasting 409. The cause is almost
always the bucket refusing deletes or the store refusing writes. The step name is in the log line;
`reaper_processed_total` tells you which steps are still completing. Note that a failure leaves the
rows alone and the lease lapses, so the next sweep retries: a transient failure needs no intervention.

**A flat `sites_live`** is ambiguous, and the ambiguity is the point. The gauge is written once per
reaper tick, so a genuinely quiet instance and a reaper that has stopped running look identical.
Disambiguate with `reaper_last_run_timestamp`: if that is advancing, the flat gauge is real. If it is
not, the loop has stopped and the gauge is stale, and so is every `reaper_processed_total`.

**`deploys_total{status="failed"}` rising with nothing in the log** is the case section 4 describes.
Requests are not logged, and a deploy failure that is not one of the mapped conditions is answered 500
without a log line, so `/readyz` is where the cause is, not the log.

**Alerts worth having.** `reaper_last_run_timestamp` older than a few multiples of `reaper.interval`;
`reaper_errors_total` increasing over a window; `cache_errors_total` increasing over a window,
which can mean a replica serving misses from the bucket repeatedly; `deploys_in_flight` at the
configured maximum for longer than a deploy takes; the 5xx rate on `host_class="control"`; and
readiness itself, which Kubernetes is already watching.

## 9. The object cache volume

**Symptoms.** `dropshelf_cache_errors_total{cache="object"}` is rising on a replica. Repeated fill
failures send misses through the bucket, so bucket gets (`dropshelf_blob_ops_total{op="get"}`) can
rise while cache hits stay flat and latency rises. The cache itself cannot fail a site request:
when it cannot supply a file, the handler streams from the bucket, whose own failures can still
make a request fail. Readiness stays green on purpose when only the cache fails at runtime; removing
a replica that can still serve from the bucket would reduce capacity. An unusable directory at
startup instead prevents the server from starting, as section 6 describes.

**What `op` tells you.** `fill` covers the cache's own write, publication and cleanup failures:
disk full, permissions, or bytes not matching the manifest. Size and digest mismatches are logged
at error level because they point to the bucket or transfer. `open` means an indexed file could not
be opened, or a newly filled file was evicted before its caller opened it. A missing indexed file is
dropped and refilled on the same request; if that succeeds, the request uses the new cached file.
`evict` is an unlink that failed, leaving bytes on the volume that the index no longer counts.
The fill that triggered a failed eviction falls back to the bucket. A hook event counts a reported
failure, not necessarily a request that streamed: one request can recover an open failure, and one
failed operation can also report a separate cleanup failure.

**Do this.**

- **Read the log line.** The central cache error hook logs every reported `fill`, `open` and `evict`
  failure once as `object cache failed`, with `op` and `error`, and increments the matching counter.
  The level is warn, except size or digest mismatches at error. A shared fill failure is not logged
  again for every waiter. `no space left on device` and `permission denied` point at the volume;
  a digest mismatch names the key and the actual and expected digest in the error.
- **A full volume.** `cache.maxBytes` is meant to sit at about 80 percent of the volume's
  `sizeLimit`, because files a request still holds open after eviction keep their blocks and fills
  in flight take space before they are counted. Failed unlinks also leave unindexed files. Check
  the volume and node's actual free space, since `dropshelf_cache_bytes{cache="object"}` reports the
  index rather than total filesystem usage. Raise the `emptyDir` and `cache.maxBytes` together, or
  lower `cache.maxBytes`. Deleting the pod empties the volume; the cache is disposable, so it needs
  no backup, and replacement starts cold.
- **An unwritable directory.** On the Compose stack this is the tmpfs restart trap of section 6,
  and the fix is `make compose-recreate`. On Kubernetes, check that the `cache` volume is mounted
  at `cache.dir` and that the pod's `fsGroup` is honoured by the volume's driver. The directory must
  be separate from the spool and the blob root, with no overlap in either direction, and the SQLite
  file may not sit inside it.
- **A digest mismatch.** The cache refused bytes the bucket returned because they do not match the
  SHA-256 the deploy recorded. The handler then attempts to serve from the bucket anyway. Check the
  object in the bucket against its manifest entry; if the bucket's copy is wrong, redeploy the site.

**Confirm.** `dropshelf_cache_errors_total{cache="object"}` stops rising, indexed bytes grow again
as new objects are cached, and `dropshelf_cache_hits_total{cache="object"}` moves with repeat traffic.
The byte and object gauges refresh after a miss even when `Cache.Open` fails, so removals of stale
entries and failed-publication cleanup are reflected; they still exclude in-flight and unindexed
files and blocks held by open readers after eviction.
