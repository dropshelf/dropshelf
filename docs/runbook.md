# dropshelf runbook

Eleven sections, one procedure or one reference each. Each procedure says what you would see, what
to do, and how to confirm it worked. `docs/deployment.md` covers first-time setup and every
configuration key.

Two facts that come up in several of these, so they are stated once here.

**`server.spoolDir` is emptied at every startup.** The `fs` blob root may therefore not sit inside it.
Validation refuses that nesting at startup and names the setting.

**Requests are not logged.** Neither host class writes a line per request, so a 500 seen by a client
may leave nothing at all in the container log. `/readyz` is the first thing to read when a whole
class of requests is failing, and section 6 is about reading it. Writes are the exception: each
change that succeeds writes one event line, and section 11 is about reading those.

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
Somebody who has left needs more than this: section 10 is the whole offboarding.

**Do this.** From inside the cluster, with the operator toolbox in the server binary:

```bash
kubectl exec -n dropshelf deploy/dropshelf -- /dropshelf-server users disable <email>
```

It takes the address rather than an id, prints what it did and the 30 second bound below, and exits
0. It exits 4 when the account is the last enabled admin, which nothing may disable, and 1 with
`user <email>: not found` for an address nobody has signed in with. The toolbox acts with operator
authority and needs no token.

Or from anywhere, with an admin's token:

```bash
curl -sS -X PATCH "https://drop.example.com/api/v1/admin/users/<id>" \
  -H "Authorization: Bearer $DROPSHELF_TOKEN" -H "Content-Type: application/json" \
  -d '{"disabled": true}'
```

The token has to belong to an admin, since the admin flag comes from the owning user's row either
way. The user id is in `GET /api/v1/admin/users`, or in `dropshelf-server users list --json`. The endpoint
refuses an admin disabling their own account with 400, and disabling the last enabled admin with 409,
because a locked-out instance has no way back in. The dashboard does the same through **Admin**, then
**Users**, then **Disable** on the person's row, and still offers **Disable user** beside an owner in
**Show all drops**.

**What stops, and when.**

| | When |
| --- | --- |
| The dashboard and the API, with a session cookie | Through the API or the dashboard: at once on the replica that served the call, and within 30 seconds on the others. The control plane reads the user row on every request through a per-replica cache of 30 seconds, and the call invalidates only its own replica's copy, so 30 seconds is the cross-replica bound. Through the toolbox: within 30 seconds everywhere, because it runs in a process of its own and invalidates no replica's copy. |
| Their personal access tokens | At once, on every replica. Token authentication reads the owner's row itself rather than through that cache. |
| Signing in again | At once. Login refuses a disabled user with a 403 page. |
| An existing visitor cookie on drop hosts | Within 30 seconds, on every replica. The member's drop cookies are refused within thirty seconds too: a disable sets `users.sessions_valid_after` beside `disabled_at`, and every drop host checks it on every request, through a per-replica cache of 30 seconds that no call invalidates. |
| Their drops | Never. Drops stay up and keep their retention. Transfer them or delete them separately if that is what you want. |

**Confirm.** `dropshelf-server users list` marks the line `disabled`, and the **Users** screen shows the row
as **Disabled**. The PATCH answers with the member, whose `disabledAt` is a timestamp rather than
null. In the dashboard, that person's next action answers 401. The change is an event line,
`user.disable`, section 11.

**Re-enabling** is `dropshelf-server users enable <email>`, **Enable** on the row in **Users**, or the same
PATCH with `{"disabled": false}`. It clears `disabled_at`, and the member can sign in again from the
next request, within the same 30 second bound on other replicas. They do have to sign in again: the
disable signed them out, and `users.sessions_valid_after`, which re-enabling leaves alone, keeps
every cookie they held before it refused.

## 3. Force-expiring a drop

**When.** Something must stop being served sooner than its retention allows.

**Sooner, but not now.** Set a one-day window, which recomputes `expires_at` from the moment of the
call. From inside the cluster:

```bash
kubectl exec -n dropshelf deploy/dropshelf -- /dropshelf-server retention <slug> 1d
```

or through the API:

```bash
curl -sS -X PATCH "https://drop.example.com/api/v1/drops/<slug>" \
  -H "Authorization: Bearer $DROPSHELF_TOKEN" -H "Content-Type: application/json" \
  -d '{"retention":"1d"}'
```

**Now.** Delete it. The toolbox asks for `--yes`, because the name is free the moment it answers:

```bash
kubectl exec -n dropshelf deploy/dropshelf -- /dropshelf-server rm <slug> --yes
```

or:

```bash
curl -sS -X DELETE "https://drop.example.com/api/v1/drops/<slug>" -H "Authorization: Bearer $DROPSHELF_TOKEN"
```

The API answers 204 immediately, and 409 while a deploy of that drop is still running; the toolbox
exits 0, or 4 for that same running deploy. The slug is free from that moment, because the unique
index covers only undeleted rows. Either form records who did it: an admin deleting someone else's
drop, or the toolbox, is `admin.force_delete` in the event log, the owner's own delete is
`drop.delete` (section 11).

**Confirm.** The drop's address stops serving within a minute: expiry is checked against `expires_at`
on every request, so it is exact on the replica that handles it and within the five second slug cache
everywhere else. A deleted drop's address answers a 404 page headed "This drop was deleted" naming the
date, for as long as the soft-deleted row survives, and the generic "No drop at this address" page
after the reaper has purged it. An expired drop answers "This drop expired" naming the date. Neither
page reloads itself.

**What deleting does not do immediately.** The objects go on the reaper's next purge pass, which
claims rows soft-deleted at least ten seconds ago, so files last a little longer than the serving
does. If the point of the exercise is that the bytes are gone, watch
`dropshelf_reaper_processed_total{step="purge"}` move, or look for the reaper's `drop.purge` event
line naming the drop (section 11), and remember that bucket versioning, if you enabled it, keeps its
own copies.

**A retention change is safe to send during a deploy** of the same drop: it writes retention and
nothing else, and the answer describes the drop after the change, so a `currentDeploy` appearing in
the response to a PATCH sent during a first deploy is that deploy having gone live rather than an
error. On Postgres there is one narrow exception: a retention change committing inside the window of a
deploy's flip transaction can be reverted by that flip, because the flip re-reads the drop row under
`READ COMMITTED` without a row lock. It cannot affect what the drop serves, and sending the change
again fixes it.

## 4. A full spool directory

**Symptoms.** Deploys fail with 500 and nothing else changes: `/healthz` is fine, the dashboard
serves, existing drops serve, and reads all work. In the container log there is **nothing**, because
the errors behind that 500 (`deploy: read body: ...` from a failed write, or a failed
`CreateTemp`) are not mapped to a status of their own and unmapped errors are answered 500 without a
log line. `/readyz` answers 503 with `not ready: spool: ...` when the directory cannot take a file at
all, which is the case you can see from outside; a directory that is merely out of space may still
take the probe's empty file and pass.

**Why it fills.** Every deploy spools its compressed upload and then the files it inflates. Four
concurrent 100 MiB deploys is what the chart's spool `emptyDir`, `sizeLimit: 2Gi`, is sized for. Two things
change that arithmetic: raising `deploy.maxZipBytes` or `deploy.maxTotalBytes`, and raising
`deploy.maxConcurrentDeploys`.

**Do this.**

- **Raise the volume** to match the limits you have set, in your chart values:

  ```yaml
  volumes:
    spool:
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

**Symptoms.** A drop cannot be redeployed: every attempt answers 409 "Deploy in progress". The
dashboard's row shows a drop with no deploy serving, or an old one. Usually the replica that held the
deploy died mid-flight.

**How it resolves itself.** A pending deploy carries a lease it renews while it runs. Once
`lease_until` has passed, the reaper's janitor step marks the deploy `failed` with the error
`deploy abandoned: the replica running it stopped renewing its lease`, deletes the objects it had
uploaded, and, if this was a brand-new drop with nothing serving, soft-deletes the drop row with the
reason `failed_first_deploy`, which frees the slug. The window is `deploy.leaseTTL` (two minutes) plus
up to one `reaper.interval` (one minute), so about three minutes at the defaults, not thirty.

**Do this.** Wait about three minutes and retry. Nothing needs to be run by hand.

**Confirm.** `GET /api/v1/deploys/<id>` reports `status: "failed"` with that error text, and the
redeploy is accepted. `dropshelf_reaper_processed_total{step="janitor_failed"}` moves when the janitor
does the work.

**A plan nobody committed.** A version made from changed files starts as a plan (status `planned`),
which holds no slot and blocks nothing. One that is not committed within ten minutes is closed by the
reaper's `plans` step: it is marked `failed` with "The plan expired before it was committed.", its
objects go in the same tick, and a drop that plan created, with nothing else of it published or on
its way, is soft-deleted, which frees the name. `dropshelf_reaper_processed_total{step="plans_expired"}`
moves when it does.

**When to look at the replica that held it.** If the 409 outlives the window by a wide margin, the
reaper is not running or is failing. Check `dropshelf_reaper_last_run_timestamp` against now on every
replica: a value that stops advancing says the loop is stuck, and `dropshelf_reaper_errors_total`
rising says the steps are running and erroring. Then read that replica's log for the step name in the
error. The janitor is not per-replica work, so any healthy replica will do it: the one thing a dead
replica can do is hold the lease until it lapses.

**What the deploy's own failure looks like to the person who started it.** The dashboard has already
left that page in most cases. A drop whose *first* deploy was abandoned answers a 404 page headed
"Nothing was published here", not a holding page, because the server established that nothing is
coming. A drop that was already live goes on serving the version it had.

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
| `not ready: blob: ...` | The object store did not answer for the container the objects live in: on `s3` a `HeadBucket` of `storage.s3.bucket`, on `gcs` and `azure` a listing of one object under the prefix (`gcs: health: ...`, `azure: health: ...`), on `fs` the driver's directories. A bucket name that is wrong, an endpoint that is not the bucket's, credentials that cannot reach it, or credentials without `s3:ListBucket`. |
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
bucket failure leaves the control plane working and makes drops answer 503 on a cache miss, while a
drop whose objects are already in this replica's cache goes on serving. If several replicas fail at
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
`/readyz`. It names no volume and removes none, so Postgres, MinIO, Dex and every deployed drop are
untouched: only the container with the broken mount is replaced. A stack brought up on shifted ports
needs the same `DROPSHELF_HOST_PORT` and `DROPSHELF_METRICS_HOST_PORT` here, because the new container
republishes them.

**Do not reach for `make compose-down`.** That target is `docker compose down -v`, and the `-v`
deletes the stack's Postgres and MinIO volumes, so it would answer a mount permission problem by
destroying the database and every stored object. It is the target for starting over from nothing, not
the one for this.

What each step was measured to do on the Compose stack before the disk-cache release, with the
spool as the failing mount. A cache mount that is also unwritable now stops startup earlier:

- `docker compose stop` followed by `start` reproduces the fault. `/healthz` answers 200, drops that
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

**Postgres.** Standard tooling, from a machine that can reach the database:

```bash
pg_dump --format=custom --file=dropshelf-$(date +%F).dump "$DROPSHELF_DATABASE_URL"
```

or a managed snapshot, which is usually the better answer. Restore with `pg_restore` into an empty
database, point `database.url` at it, and start.

**The bucket is the other half of the state,** and the command above does not touch it. A metadata backup
restored beside a bucket that has moved on gives you drops whose objects are gone and objects no row
points at. If the organisation needs deleted or expired drops to be recoverable, enable bucket
versioning or replication: dropshelf keeps nothing once the reaper has purged it.

**Then the upgrade.** Change the image tag and apply:

```bash
kubectl -n dropshelf set image deployment/dropshelf dropshelf=ghcr.io/<owner>/dropshelf:v0.2.0
kubectl -n dropshelf rollout status deployment/dropshelf
```

or `helm upgrade` to the chart version that carries the release, which is the version that stays in
your values.

With `autoMigrate: true` the new pods migrate at startup under a lock, so replicas starting together
serialise. To keep migrations off the serving path, set `autoMigrate: false` and run them first, as a
Job or an init container. `dropshelf-server migrate` never opens a listener, which is what makes that safe,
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

**Confirm.** `kubectl rollout status` returns, every pod is ready, and the running version is what you
asked for: `dropshelf_build_info{version="...",commit="..."}` on `/metrics`, or
`kubectl -n dropshelf exec deployment/dropshelf -- /dropshelf-server version`. Then deploy a small drop and open
it, because readiness proves the dependencies answer and not that the loop works.

**Rolling back** is the previous image tag, and that is all: drops are immutable, so an older binary
serves the same deploys. What does not roll back is the schema. Going back more than one minor version
is not supported.

## 8. Reading the metrics

`/metrics` is on `server.metricsListen`, port 9090, and never on the main listener, so it is not
reachable through the Ingress. Everything is prefixed `dropshelf_`.

| Metric | Labels | What it tells you |
| --- | --- | --- |
| `http_requests_total` | `host_class`, `method`, `code` | `host_class` is `control` or `drop`. The first split to make on any incident. |
| `http_request_duration_seconds` | `host_class`, `route` | `route` is the route pattern on the control plane and the constant `drop` for every drop host, so a slug never becomes a label. |
| `cache_hits_total`, `cache_misses_total`, `cache_bytes`, `cache_objects` | `cache` = `object` or `manifest` | A hit ratio that collapses after a deploy is normal: deploys are immutable, so a new deploy is a new set of keys. `cache_bytes{cache="object"}` is indexed disk bytes under `cache.dir`; the manifest cache is memory. |
| `cache_errors_total` | `cache`, `op` = `fill`, `open` or `evict` | Each cache-owned failure reported by the hook, including failures recovered within a request. A rising rate can mean more bucket traffic: see section 9. |
| `blob_ops_total`, `blob_op_errors_total`, `blob_op_duration_seconds` | `op` | Bucket traffic and bucket failures, for whichever driver is configured; the log line's prefix (`s3:`, `gcs:`, `azure:`) names it. Errors here with readiness still green means intermittent. |
| `deploys_total` | `status`, `source` | `source` is `web` for a session and `api` for a bearer token. |
| `deploy_duration_seconds`, `deploys_in_flight` | | `deploys_in_flight` sitting at `deploy.maxConcurrentDeploys` is why clients are getting 503s. |
| `drops_live` | `type` | Live drops by type, refreshed once per reaper tick. The series exists from startup, at zero. |
| `reaper_processed_total` | `step` = `expire`, `purge`, `janitor_failed`, `janitor_purged`, `superseded`, `oauth`, `uploads`, `assets_pending` | What the reaper actually did. |
| `reaper_errors_total` | | One increment per failing step per tick. |
| `reaper_last_run_timestamp` | | Unix seconds of the last tick. |
| `build_info` | `version`, `commit` | Which build is answering. |
| `connector_runs_total` | `source`, `result` = `ok`, `timeout`, `too_large`, `busy`, `error` | Queries run against a connector source, cache hits not counted. `busy` means every connection was taken for longer than the source's timeout. |
| `connector_run_duration_seconds` | `source` | How long the source took. |
| `connector_cache_hits_total` | `source` | Answers served from a replica's memory. A low ratio against `runs_total` on a busy dashboard means its cache time is short. |
| `connector_runs_in_flight` | `source` | Queries running now; at the source's `maxConcurrent` is when visitors start getting 503. |

Three readings worth knowing before you need them.

**A rising `reaper_errors_total`** means one or more reaper steps are failing every tick, and the
steps are independent so the others still run. The consequence is not lost data but cleanup not done.
An expired drop still stops serving on time, because serving checks `expires_at` on every request
(section 3), and what the failing expire step withholds is the soft delete that follows: the row is
not marked deleted, so its name is not freed for reuse and its objects are not eligible for the purge
pass. Deleted drops' objects stay in the bucket for the same reason, and abandoned deploys go on
holding their drops' pending slot, which is what users see as a lasting 409. The cause is almost
always the bucket refusing deletes or the store refusing writes. The step name is in the log line;
`reaper_processed_total` tells you which steps are still completing. Note that a failure leaves the
rows alone and the lease lapses, so the next sweep retries: a transient failure needs no intervention.

**A flat `drops_live`** is ambiguous, and the ambiguity is the point. The gauge is written once per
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
rise while cache hits stay flat and latency rises. The cache itself cannot fail a drop request:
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
  be separate from the spool and the blob root, with no overlap in either direction.
- **A digest mismatch.** The cache refused bytes the bucket returned because they do not match the
  SHA-256 the deploy recorded. The handler then attempts to serve from the bucket anyway. Check the
  object in the bucket against its manifest entry; if the bucket's copy is wrong, redeploy the drop.

**Confirm.** `dropshelf_cache_errors_total{cache="object"}` stops rising, indexed bytes grow again
as new objects are cached, and `dropshelf_cache_hits_total{cache="object"}` moves with repeat traffic.
The byte and object gauges refresh after a miss even when `Cache.Open` fails, so removals of stale
entries and failed-publication cleanup are reflected; they still exclude in-flight and unindexed
files and blocks held by open readers after eviction.

## 10. Offboarding a member

**When.** Somebody has left, and what they owned has to keep working under someone else.

Every step below is the operator toolbox, from inside the cluster. The toolbox never migrates: on a
database with no dropshelf tables, or one at an older migration than the binary expects, it changes
nothing and exits 1 with a message that names the database, and the fix is to start the server on it
or to run `dropshelf-server migrate` with the same `--config`.

**Do this.**

1. **Disable them,** which is section 2, and ends their sessions and tokens:

   ```bash
   kubectl exec -n dropshelf deploy/dropshelf -- /dropshelf-server users disable leaver@example.com
   ```

2. **Give their drops to whoever looks after them now.** Every live drop moves, addresses, versions,
   retention and visibility unchanged, one transfer at a time. The recipient has to have signed in
   at least once, and their own drop cap and storage quota are not checked, because refusing an
   offboarding halfway is worse than a recipient over quota: they keep what they were given, and
   where a limit applies to them, only an upload that does not fit is refused.

   ```bash
   kubectl exec -n dropshelf deploy/dropshelf -- /dropshelf-server users transfer \
     leaver@example.com keeper@example.com
   ```

   It prints how many drops moved and their names. A failure partway stops there and prints the
   drops that moved before it; running the same line again moves the rest, because it always starts
   from what the leaver still owns.

3. **Revoke their tokens.** Disabling already stops every one of them at once, because a bearer
   request reads the owner's row. Revoking them as well means a later re-enable does not bring back
   credentials that are sitting in a CI variable somewhere:

   ```bash
   kubectl exec -n dropshelf deploy/dropshelf -- /dropshelf-server tokens list --user leaver@example.com
   kubectl exec -n dropshelf deploy/dropshelf -- /dropshelf-server tokens revoke <id>
   ```

   The first column of the listing is the id; run the second line once for each. The `odp_` and
   eight characters beside it are how each token begins, which is how to find the CI variables and
   scripts that used it.

The dashboard does the first two steps from **Admin**, **Users**, with **Disable** and **Transfer
all** on the leaver's row. The third has no screen: an admin without cluster access revokes each
token with `DELETE /api/v1/admin/tokens/<id>`, which is the same write as the toolbox's and writes
the same event line. The id is the `target` of the token's `token.create` line (section 11).

**Confirm.** The toolbox's `users list` shows the leaver `disabled` with 0 drops and the keeper
with theirs added, `list --owner leaver@example.com` prints nothing, and `tokens list --user
leaver@example.com` prints nothing. The dashboard's **Users** screen says the same.

Every step is an event line with `actor_kind=operator`, `source=cli` and the pod's hostname in
`details.host`: `user.disable`, one `drop.transfer` per drop, and one `token.revoke` per token.
Section 11 says where they go.

## 11. Reading the event log

Every change writes one log record with the message `event` at Info: from the API and the dashboard,
from the operator toolbox, and from the reaper when it expires or purges a drop. All of them go to
the container log with every other line. The toolbox is a process of its own that `kubectl exec`
starts beside the server, with its own standard error, so it writes each event line twice: to that
standard error, which comes back to your terminal, and to the server's, which is the container log.
The second copy needs the toolbox to be able to open the server's standard error, which it can when
both run as the same user, as they do in the image; where it cannot, the toolbox says nothing about
it and the terminal's copy is the only one. There is no audit table: the log store is the history, and it keeps
what its own retention keeps. `log.level: warn` or `error` drops these records along with the rest of
Info, so an instance that needs the history runs at `info` or `debug`.

**The fields.** These names and no others, from one helper, so a query written against one event
works against all of them. A field with nothing to say is left off rather than written empty.

| Field | What it holds |
| --- | --- |
| `event` | The event name, from the list below. |
| `actor_kind` | `user` for a member, whether through a session or a token; `operator` for the toolbox; `system` for the reaper. |
| `actor` | The member's user id. Absent for `operator` and `system`. |
| `source` | `web` for a session, `api` for a bearer token, `cli` for the toolbox, `reaper` for the reaper. |
| `target_kind` | `drop`, `user`, `token`, `grant` or `comment`. |
| `target` | The drop's name, the user id, the token id, the invited address, or the comment id. |
| `request_id` | The request's id. Absent outside HTTP. |
| `ip` | The address the request came from. When the connection is from an address in `server.trustedProxies`, it is the rightmost `X-Forwarded-For` entry that is not itself a trusted proxy; otherwise the connection's own address, which behind an Ingress that is not listed there is the Ingress, not the person. Absent outside HTTP. |
| `ua` | The request's `User-Agent`. Absent outside HTTP. |
| `details` | A small object where the event has more to say, listed below. A toolbox write adds `host`, the pod's hostname. |

The record also carries what every log line does, `time`, `level` and `msg`, and a `component`
naming the part of the server that wrote it; query on `msg` and the fields above, not on
`component`.

**The events.**

| Event | `details` |
| --- | --- |
| `drop.create`, `drop.deploy`, `drop.draft` | `deploy`, `version`. Written when the upload is accepted, so a deploy that then failed still has one. `drop.create` is a new drop, `drop.deploy` a new version of an existing one, `drop.draft` an upload kept as a draft. |
| `drop.publish` | `deploy`, `version`: a draft or a kept version made live. |
| `drop.rename` | `from`, `to`. The target is the new name. |
| `drop.visibility`, `drop.retention` | `from`, `to`. |
| `drop.db.wipe` | `collection` and `docs`, the number of documents deleted: an owner or admin emptying a collection of the drop database. |
| `drop.asset.delete` | `asset`, `name` and `size`: an owner, editor or admin deleting a visitor's uploaded asset from the dashboard. A visitor deleting their own asset on the drop host is counted in metrics, not logged. |
| `drop.delete` | `type` only: the owner deleting their own drop. |
| `admin.force_delete` | `owner`, the owner's user id: an admin or the toolbox deleting a drop they do not own. |
| `drop.transfer` | `from`, `to`, both user ids. A transfer of every drop is one of these per drop. |
| `drop.expire`, `drop.purge` | `dropId`, the drop's id, and `expiresAt` or `reason`. Written by the reaper. |
| `grant.add`, `grant.remove` | `drop`, the drop's name, and `role`, `viewer` or `editor`: a person added to, or removed from, a drop of either visibility. |
| `grant.update` | `drop`, `from` and `to`, the old and new role: a person already added given another role. |
| `comment.delete` | `author`, a user id, and `drop`, the drop's name: only when someone other than the author deletes a comment. |
| `token.create`, `token.revoke` | `name` and `expiresAt` on a create. |
| `user.disable`, `user.enable` | `email`. |

Every `drop.*` event, and `admin.force_delete`, also carries `type`, the drop's type.

A request that changes several things writes one record per change: a drop PATCH with a new name
and a new retention writes `drop.rename` and `drop.retention`. Disabling a member who is already disabled, or
enabling one who is not, changes nothing and writes none. Posting a comment, likes, bookmarks, bios and pictures are not
events. A drop's name is freed by a delete and can be taken again, so the same `target` can name two
drops over time; the reaper's records carry the drop's id in `details.dropId` for that reason, and for
the others the time is what tells them apart.

**Three queries.** Written against `kubectl logs`, which is enough when the pods still hold the
lines; the same filters on the same fields work in whatever store the logs are shipped to, and that
store is where anything older than the pods' current and previous containers lives. `--tail=-1` is
needed because `kubectl logs` with a label selector otherwise prints only the last ten lines of each
pod. With `log.format: text` the lines are `key=value`, and `grep` on the same fields does the job.

```bash
events() { # events <since> <jq condition>
  kubectl -n dropshelf logs -l app.kubernetes.io/name=dropshelf --since="$1" --tail=-1 \
    | jq -cR "fromjson? | select(.msg == \"event\" and ($2))"
}

# Who deleted lunch-votes, or whether it expired
events 720h '.target == "lunch-votes" and (.event | IN("drop.delete", "admin.force_delete", "drop.expire"))'

# Everything one member did in the last day; the id is in the toolbox's `users list --json`
events 24h '.actor == "01J9ZK3Q8V6N2W4XJ5T7B0C1DE"'

# Every operator write from inside the cluster in the last week
events 168h '.actor_kind == "operator"'
```

An operator's record is in the log of the pod the toolbox ran in, and its `details.host` names that
pod.

## 12. Removing the demo drops

A first install with `demo.install: true`, and every `make compose-up` or `make compose-dex`,
installs `demo-welcome`, with the drop database on `demo-all-hands`, and with uploaded assets on as well
`demo-photo-wall`, owned by the disabled
system user `dropshelf demo` (`demo@dropshelf.invalid`). They are ordinary public drops kept forever:
remove one from its page in the dashboard as an admin, or from inside the cluster:

    kubectl -n dropshelf exec deploy/dropshelf -- /dropshelf-server rm demo-welcome --yes

A removed demo is not reinstalled by an upgrade. To bring the demos back, run the installer with
`--again`, which adds only what is missing and never touches a drop that exists:

    kubectl -n dropshelf exec deploy/dropshelf -- /dropshelf-server demo install --again

An instance installed before the all-hands board replaced the lunch poll keeps `demo-lunch-vote`
and has no `demo-all-hands`, since the installer runs once. Remove the old demo and add the new one:

    kubectl -n dropshelf exec deploy/dropshelf -- /dropshelf-server rm demo-lunch-vote --yes
    kubectl -n dropshelf exec deploy/dropshelf -- /dropshelf-server demo install --again

The system user stays: it owns nothing else, cannot sign in, and `dropshelf-server users list` shows it as
disabled. Leave it; its identity row is what tells the installer the demos were installed once.

## 13. Connectors

Sources are managed on the admin panel's Connectors page; the toolbox covers what an operator needs
without a browser:

    kubectl -n dropshelf exec deploy/dropshelf -- /dropshelf-server connectors list
    kubectl -n dropshelf exec deploy/dropshelf -- /dropshelf-server connectors show sales
    kubectl -n dropshelf exec deploy/dropshelf -- /dropshelf-server connectors delete sales

A source that kept versions of a drop still read cannot be deleted; the refusal names the drops.

**Rotating `connectors.secrets`.** Put the new secret first in `DROPSHELF_CONNECTORS_SECRETS` (comma
separated) and roll the pods, so every replica opens both. Then seal every stored credential with the
new one:

    kubectl -n dropshelf exec deploy/dropshelf -- /dropshelf-server connectors reseal

It writes a `connector.secrets.reseal` event with the count. Once it has run, remove the old secret and
roll again. A credential held in an `DROPSHELF_CONNECTOR_*` variable is not sealed and is rotated by
changing the variable on every replica.

**A query that answers 403 "blocked".** An admin narrowed or removed the grant the query runs under,
and it no longer covers what the query reads. A grant change re-checks every query on the source
before the admin's save answers, and a publish, a draft becoming ready or a purge re-checks the
drop's queries in the background; each block and unblock is a `query.block` or `query.unblock`
event naming the drop, the source, the query and the kind of grant it runs under. A re-check that
could not read the source's tables blocks what it cannot decide as "could not be checked" and tries
again in the background; Check again on the Connectors page (`POST
/api/v1/admin/connectors/{id}/recheck`) does it at once. The query returns to what it was when its
grant covers it again or someone the grants cover deploys it again, unless an admin has denied it
since.

**A source that stops answering.** Visitors get 502 and the drop's managers see the database's own
message on the version's preview address. Test connection on the Connectors page signs in and reads
the catalog afresh. A wrong credential, a database that refuses the pods' network, or a role whose
grants changed are the usual causes. `connector_runs_total{result="error"}` rising on one source while
others are healthy says it is that source.

## Publishing over a refusal

A draft goes live only if nothing was published after the version it was built on; otherwise the
publish is refused with 409 "Live version moved on", naming who published what. The writer's own
answer is to pull those changes in and publish again. When a person has decided to replace what was
published since, the dashboard's dialog offers "Publish anyway", the CLI has `dropshelf publish
--force`, and the operator's toolbox has `dropshelf-server publish <slug> <version> --force`, which
exits 4 on the refusal without it. Rolling back to a version that was live before is never refused.
