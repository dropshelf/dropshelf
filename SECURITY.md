# Security

## Reporting a vulnerability

Please do not open a public issue for a security problem. Report it privately through GitHub: on
this repository's **Security** tab, choose **Report a vulnerability**. Include what you found, how
to reproduce it and the version you ran. You will get an answer within a few working days, and a
fix is released before the report is made public.

## Supported versions

Until 1.0, security fixes go into the newest minor release only. [Versioning](docs/versioning.md)
says what each kind of release promises.

## Threat model

The threat model is that users are trusted organisation members, and that every drop is arbitrary
HTML and JavaScript written by one of them and served on a sibling subdomain of the control plane.
## Defences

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
  and fails closed, and the control plane re-reads that row behind a 30 second in-process cache.
  So disabling a user, or changing their admin flag, takes effect at once on the replica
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

## Accepted risks

These risks are accepted rather than mitigated, and each says why:

- **Cookie planting on drop hosts.** A drop can set a cookie named `__Secure-dropshelf_visitor` on
  `.drop.example.com`. Because the payload is encrypted and authenticated, the attacker cannot forge
  another identity. They can plant their own valid visitor cookie, so a victim browsing other drops
  appears to be the attacker, and with the drop database on, the victim's writes on drop hosts are
  attributed to the attacker, who can then edit them. Nothing of the victim's is read: the cookie is
  not readable by a page's script, and likes, comments and the dashboard use the `__Host-` session
  cookie no drop can plant. This is accepted for an instance whose members are named colleagues,
  since every affected document carries the planter's id; a host-only cookie per drop is the
  fix if that stops being true. Signing out, or being disabled, ends every session that holds the member's
  cookies within thirty seconds, through `users.sessions_valid_after`.
- **SVG files can contain scripts.** They execute in the drop's own origin, the same as any HTML the
  same author could upload.
- **Any authenticated user can read any public drop's metadata and content.** A drop's owner can make
  it restricted to the people they add, as viewers or editors. The API then answers such a drop as an unknown name to
  anyone else, and the drop host tells them that it exists and who owns it, which is no more than the
  taken name above already tells them. Every visitor to a drop host is signed in, since the host
  authenticates before it resolves the name, so "public" means every member of the instance rather
  than the open internet. That, and the trust model for public drops, is by design.
- **Slug takeover.** A freed slug can be re-registered by anyone immediately, so a circulated
  link may start pointing at someone else's content. The trust model accepts this.
- **Cross-domain embeds** cannot log in inside the frame.

Reserved slugs are the one place where the residual risk is actively narrowed: `slugs.reserved`
blocks authentication-flavoured and brand-adjacent names, because a colleague-authored page on
`login.drop.example.com` with a valid wildcard certificate is a phishing surface. Any other name can
still host a convincing page, and the trust model accepts that.
