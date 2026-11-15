# Running dropshelf locally

You need Docker and `make`. Nothing else, and no Node: the container image carries the built
dashboard.

## The quick stack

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
questions and upvotes update live in every open tab.

The demos are owned by a disabled system user, not by you, so the dashboard lists them only after an
admin turns on "Show all drops". Delete them from their pages in the dashboard whenever you like.

## The stack with a real sign-in

For the real login flow, with two cookies, the CSRF rules and a genuine OIDC redirect chain:

```bash
make compose-dex
```

Same address, now behind a local Dex. Sign in as `admin@example.com` with the password `password`,
or as `user@example.com` or `viewer@example.com` with the same password to see the non-admin view.
Dex's storage is in memory, so a restart of that container starts from a clean slate.

This stack also turns uploaded assets on, and with them comes
<http://demo-photo-wall.drop.localhost:8080>, a cork photo wall for the month where everyone pins
photos that appear live, with a face under each one.

## Stopping, keeping and inspecting a stack

`make compose-down` tears either stack down and removes the volumes too, so it takes the database
and every deployed drop with it.

Two targets for a stack you want to keep. `make compose-recreate` replaces the app container and
nothing else, which is the fix if a stack that was stopped and started comes back answering
`not ready: spool: ... permission denied` and refusing every deploy: section 6 of
[the runbook](runbook.md) explains that one. `make compose-logs` prints every container's log.

## About `*.localhost`

Drop addresses are subdomains, so `lunch-votes.drop.localhost:8080` has to resolve. Chrome, Firefox
and Edge apply the `*.localhost` rule internally and need no configuration. Safari relies on the
operating system's resolver, which does the same on current macOS (verified on macOS 26) but not on
older releases. `curl` does not apply the rule at all, so reach a drop with `--resolve`:

```bash
curl -sS --resolve lunch-votes.drop.localhost:8080:127.0.0.1 http://lunch-votes.drop.localhost:8080/
```

If your browser or resolver does not cooperate, the fallbacks are a hosts entry per name
(`127.0.0.1 lunch-votes.drop.localhost`, which has to be added for each drop) or a wildcard rule in
a local resolver, for example dnsmasq with `address=/drop.localhost/127.0.0.1`.
