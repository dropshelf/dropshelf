# Building on the dropshelf platform

Every drop host serves a small platform under `/_dropshelf/` on the drop's own origin, for the
page's own JavaScript: who the visitor is and, when the instance enables them, a document database
with a live stream, uploaded assets and company data. This is the reference for those calls. How a
drop gets deployed is in the type guide and the agents guide (`$DROPSHELF_URL/docs/agents.md`).

<!-- instance -->
Check `platform.db.enabled` on `GET $DROPSHELF_URL/api/v1/instance` before using the database:
when it is `false`, the sections "Store data in a drop" and "Keep tabs in sync" do not apply to
that instance. Check `platform.assets.enabled` the same way before accepting uploads: when it is
`false`, the section "Accept uploaded assets" does not apply. `me` and `users` work on every instance.
<!-- /instance -->

Everything below is same-origin: the page loads `/_dropshelf/dropshelf.js` from its own host, and
the module sends every request there with the visitor's cookie. A failed call throws a
`DropshelfError` with `status` (the HTTP status), `title`, `detail` and, where the refusal has one,
a `code`. Read `detail` first. Over HTTP the same refusal is an `application/problem+json` body
with those fields.

## Who the visitor is

```js
import dropshelf from '/_dropshelf/dropshelf.js';

const me = await dropshelf.me();
// { id, email, name, picture?, avatarUrl, admin, canEdit }
document.querySelector('h1').textContent = `Hi ${me.name}`;
img.src = me.avatarUrl ?? me.picture ?? '/placeholder.svg';

const people = await dropshelf.users(['01J8...', '01J7...']);
// { '01J8...': { name, picture?, avatarUrl }, ... }   unknown ids are left out
```

- `me` is the signed-in member opening the drop, or the owner of the token the request carries.
  `picture` is the identity provider's URL and is absent when there is none; `avatarUrl` is the
  member's uploaded avatar, served by this drop host at `/_dropshelf/avatar/{id}?v=<hash>`, and is
  `null` when there is none. `avatarUrl ?? picture` is the picture the dashboard shows. `admin` is
  the member's flag on this instance.
- `canEdit` is whether the visitor may change what other members stored in this drop: its owner,
  an editor or an admin. Use it to show a control only to those who can use it, for example
  `del.hidden = !(doc.createdBy === me.id || me.canEdit)`. It is read when the page asks, so treat
  it as a hint: the drop host decides every change when it is made.
- `users` labels members by id, up to 100 per call, with the same three fields; the module caches
  answers for the page's lifetime. Use it to show who created a document rather than storing a
  name in the document, since names change and any writer could store any name.
- Put names and every other field into the page with `textContent`, never `innerHTML`.
- Beyond `picture`, identity-provider claims are not exposed.
- There is no switch: these work on every instance.

## Store data in a drop

A drop can store and sync small amounts of data with no backend:

```js
const votes = dropshelf.db.collection('votes');
await votes.create({ place: 'Taco Truck' });             // -> { id, rev, place, createdBy, createdAt, ... }
await votes.put(me.id, { place: 'Taco Truck' });         // one document per member: an id that is a member's is theirs
const vote = await votes.get(id);                        // one document, a 404 when there is none
await votes.patch(id, { score: 5, note: null });         // sets score, removes note
const page = await votes.list({ where: [['place', 'eq', 'Taco Truck']], orderBy: 'createdAt', order: 'desc', limit: 50 });
const people = await dropshelf.users(page.items.map(v => v.createdBy));
await votes.delete(id);
```

- Documents are JSON objects. The server sets `id`, `rev`, `createdBy`, `updatedBy`, `createdAt`
  and `updatedAt` beside your fields, and a body naming them is a 400. `rev` grows with every write
  on the instance, so a first document can carry a high one.
- Collections match `[a-z0-9][a-z0-9_-]{0,63}`, ids `[A-Za-z0-9][A-Za-z0-9_-]{0,127}`. Neither
  starts with `_`.
- `create(data, { id })` creates the document under an id you choose, a 409 when it exists. It is
  how to put a deleted document back under its old id.
- One document per member, `put(me.id, ...)`, holds only if the page counts it that way: any member
  can also `create` other documents in the collection. Tally the documents whose `id` equals their
  `createdBy`, and ignore the rest.
- The data belongs to the drop, not to a deploy: a redeploy or a publish keeps it.
- Anyone who can open the drop can read and create. Only a document's creator, the drop's owner, an
  editor or an admin can update or delete it: `me.canEdit` is true for the last three. Reads follow
  the drop's visibility.
- For documents everyone works on, a checklist or a board, share the collection. Then anyone who
  can open the drop can `patch`, `put` and `delete` its documents, and `updatedBy` says who did. The
  drop's owner or an editor shares it once: `dropshelf db share <collection>`, the
  `share_collection` tool, or `PUT $DROPSHELF_URL/api/v1/drops/<slug>/db/<collection>/shared`.
  - A page cannot share a collection and cannot ask whether one is shared. Share it before the page
    needs it, and show the edit controls to every visitor.
  - A new drop goes live at once, so start it as a draft, share, then publish. With the CLI:
    `dropshelf push --draft --type site --slug <slug>`, `dropshelf db share <collection>`,
    `dropshelf publish`. Over MCP: `write_drop_files` with `publish: false`, `share_collection`,
    `publish_version`.
  - A document under a member's own id stays that member's. A collection of per-member documents
    needs no sharing.
  - A backup holds the documents, not the sharing: share the collection again after restoring into
    a new drop.
- Filters are `[field, op, value]` with ops `eq ne gt gte lt lte in` (`in` takes up to 100 values), at most 8, on top-level fields
  or `id`, `rev`, `createdBy`, `updatedBy`, `createdAt`, `updatedAt`. A missing field equals `null`.
  `list` answers `{ items, next }`; pass `next` back as `after` with the same query, or call
  `all()` for every page.
- Limits are on `GET $DROPSHELF_URL/api/v1/instance` under `platform.db.limits`: documents per drop
  and per member, bytes per document and per drop, writes per minute. A full quota is a 507; the
  write rate is a 429 with `Retry-After`.
### Work on a collection from outside the page

The drop's owner, editors and admins read, export, import, delete from and wipe a collection without
the page. The HTTP routes are under `/api/v1/drops/{slug}/db/{collection}`:

| To | CLI | MCP tool | HTTP |
| --- | --- | --- | --- |
| Read a page of documents | `dropshelf db find <collection>` | `list_documents` | `GET .../docs` |
| Export every document | `dropshelf db export` | `list_documents`, page by page | `GET .../export` |
| Import documents | `dropshelf db import` | `import_collection` | `POST .../import` |
| Delete chosen documents | `dropshelf db rm` | `delete_documents` | `DELETE .../docs` |
| Wipe the collection | `dropshelf db wipe` | `wipe_collection` | `DELETE` on the collection |

The dashboard's Data card exports and wipes too.

- **Read.** `where=field:op:value` (repeat it for more conditions), `orderBy`, `order`, `limit` up
  to 200, and `cursor` set to the previous page's `nextCursor`.
- **Export** streams the collection as JSON Lines, one document per line.
- **Import** merges documents in one transaction. A document that exists is replaced whole, any
  other is created, and over HTTP a line with no `id` gets a new one. `dryRun` checks without
  writing. `force` overwrites documents that changed since you read them.
  - `import_collection` takes up to 1000 documents and 1 MB a call, each with an `id` so a retried
    call cannot duplicate it. A larger collection takes several calls, each one transaction.
  - Over HTTP the body is `application/x-ndjson`, at most `platform.db.limits.maxImportBytes`, a
    413 over it. Send the file with `--data-binary @votes.jsonl`: `-d` strips the newlines and
    joins the file into one invalid line.
- **Delete** takes up to 1000 documents in one transaction: `{"ids": [...]}`, or
  `{"documents": [{"id": ..., "rev": ...}]}` to refuse those changed since you read them unless
  `force`. Ids already gone are reported as `missing`, not refused.

An import answers a report. Nothing is written unless the status is 200, and a dry run answers the
status the import would:

| Status | Meaning | In the report |
| --- | --- | --- |
| 200 | Applied, or a dry run that found nothing wrong | `created`, `replaced`, `unchanged`, `recreated`, `authoredByYou` |
| 422 | Invalid lines | `errors`, each with its line number, and `errorsTotal` |
| 409 | Documents changed since they were read | `conflicts`, each with the `read` and `stored` rev, and `conflictsTotal` |
| 507 | A limit of the drop | `quota` names which |

- `errors` and `conflicts` list at most 100.
- `recreated` counts documents deleted since they were read and created again. `authoredByYou`
  counts new documents an editor's import made theirs.
- A file that names more documents than the drop can hold answers 507 before its lines are checked.
  Otherwise invalid lines answer 422 and conflicts 409, even when the file is also over a limit, and
  `quota` still names the limit. Fix the file before splitting it.
- For the drop's owner or an admin, an import keeps a new document's `createdBy` and `createdAt`.
  That can leave a member over their share of documents, after which their own creates on the page
  answer 507.
- An editor's import makes the editor the author of every document it creates, and refuses one
  whose id is another member's user id.

### What a version covers

A version is a set of files. A drop's collections and uploaded assets belong to the drop, not to a
version:

- A draft's preview reads and writes the drop's live data.
- Publishing or rolling back changes files only. Data stays as the last writer left it.

Before a version that changes the shape of stored documents, renames or drops a collection, rewrites
or deletes documents, or changes how assets are named or used, keep the data and tell the person
where it is. With the CLI, save it outside the site's folder, so the next push does not publish it:
`dropshelf db export --all -o ../my-drop-backup/`, and
`dropshelf assets pull -o ../my-drop-backup/assets/` when assets are involved. Over MCP, page
through each collection with `list_documents`. A change of looks alone needs none of this.

### Changing the shape of your documents

The data belongs to the drop, so publishing an older version does not bring old documents back.
The simplest change is a page that reads both shapes and upgrades a document when it writes it. When
the new version needs every document moved first:

1. Upload the new version as a draft.
2. Read each affected collection and keep the file: it is your backup.
3. Transform the documents, keeping each one's `id` and `rev`. The `rev` is what turns a visitor's
   write in between into a conflict; a document without one is overwritten whatever happened to it.
4. Import with `dryRun`, read the report, then import. On a 409, read those documents again and
   repeat. A document a visitor deleted in between comes back, counted as `recreated`.
5. Delete what the new shape no longer needs with `delete_documents`.
6. Publish the draft straight away: until you do, the live page reads documents in the new shape.

To go back, publish the old version, wipe the collection and import the kept file.

- Do this as the drop's owner or an admin. Their import keeps every document's author. An editor's
  import makes the editor the author, and refuses documents whose id is a member's own.
- An editor never wipes a collection of per-member documents to go back. A dry run before the wipe
  passes, because the documents still exist. The import after it is refused, and the collection
  stays empty until an owner or admin restores it.
- The page sees the collection empty until the import lands, and partly filled between calls when
  it takes several. If the import fails, import the same file again. Anything written since the
  change is lost.

## Keep tabs in sync

```js
// items is the current state after every change, in every open tab.
const stop = votes.sync({ where: [['place', 'eq', 'Taco Truck']], onChange: items => render(items), onError: err => banner(err) });

// The lower-level stream, for a page that keeps its own state.
const stopRaw = votes.subscribe({ onReady, onChange: doc => upsert(doc), onDelete: id => remove(id), onReset });
```

`sync` is the right call for a tally, a board or a dashboard:

- It calls `onChange` once when the first list has loaded, with an empty array when the collection
  is empty, and after that whenever something changed.
- It hands over the documents in the order `orderBy` and `order` ask for, as `list` would, with a
  new document in its place. With neither, the oldest comes first.
- It loads every document that matches, 200 at a time, and takes no `limit`. Narrow a large
  collection with `where`.

For a long list shown a page at a time, use `list` with `limit` and `after`, and `subscribe` for the
changes, as below.

`sync` and `subscribe` both take `onError(err)`:

- `err.reason` of `'unauthenticated'` (the visitor's sign-in ended) or `'refused'` (the drop is
  gone, or closed to them) means the stream has stopped for good.
- Any other error is one failed connection, and the stream connects again on its own.
- `sync` does not call `onChange` when the stream reconnects. Clear an error banner from
  `subscribe`'s `onReady`, which runs every time the stream is connected.

A stream is one server-sent-events connection per synced collection. Keep the number small: a
browser allows about six connections per host on HTTP/1.1.

```js
// A long list, a page at a time: list reads the pages, subscribe brings what changes meanwhile.
const photos = dropshelf.db.collection('photos');
const shown = new Map();                     // id -> document
let next = null;                             // the cursor of the next older page
const keep = (d) => { const have = shown.get(d.id); if (!have || have.rev < d.rev) shown.set(d.id, d); };
async function more() {
  const page = await photos.list({ orderBy: 'createdAt', order: 'desc', limit: 30, after: next });
  page.items.forEach(keep);
  next = page.next;                          // null on the last page: hide "Load more"
  render([...shown.values()]);
}
const stop = photos.subscribe({
  onChange: (d) => { keep(d); render([...shown.values()]); },               // created or changed
  onDelete: (id) => { shown.delete(id); render([...shown.values()]); },
  onReset: () => { shown.clear(); next = null; more(); },                   // start again from the first page
});
await more();
```

`render` sorts what it is given, since a change can arrive for any document. A cursor is a place in
the order, so it stays good while documents are added and deleted; pass it back with the same
`where`, `orderBy` and `order`. Documents with the same `createdAt` are ordered by `id`.

A write from outside the page reaches open pages as one `reset`, not a change per document. That is
an import, a delete of several documents or a wipe: `dropshelf db put`, `import`, `rm` and `wipe`,
and the tools `import_collection`, `delete_documents` and `wipe_collection`. `sync` then lists again
after a random pause of up to 10 seconds, so such a write can take that long to show in a page.

## Accept uploaded assets

A drop can take assets from its visitors, screenshots, photos, audio, video and documents, with no
backend:

```js
const f = await dropshelf.assets.upload(input.files[0], { onProgress: (p) => bar.value = p });
// -> { id, url, name, type, size, createdBy, createdAt }
img.src = f.url;                                   // same origin, follows the drop's visibility
await votes.create({ place: 'Pho', photo: f.id }); // keep the id in a document; assets have no stream
const mine = await dropshelf.assets.list({ createdBy: me.id });
await dropshelf.assets.delete(f.id);
const { assets } = await dropshelf.limits();        // { maxFileBytes, maxBytes, usedBytes }
```

- `onProgress` is called with the fraction sent so far, from 0 to 1.
- `upload(file, { name })` stores the asset under that name where the file's own would not do, a
  pasted image or a resized copy for example.
- Keep an asset's `id` in a document, never its URL, and build the address when you show it:
  `img.src = dropshelf.assets.url(doc.photo)` answers `/_dropshelf/assets/<id>`. Any member can
  write any string into a document, so a stored URL could point outside the drop.
- An asset and the document that names it are two things, with no one call for both. After an
  upload, create the document at once, and delete the asset if that fails. To remove a photo,
  delete the document first and the asset second: a failure between the two then leaves an asset
  no page shows, which `dropshelf assets` lists, where the other order leaves a broken picture.
- The body is the file itself. An asset is at most `maxFileBytes` and the drop holds at most `maxBytes`
  in all. Read both from `dropshelf.limits()`, which answers this drop's limits, rather than assuming
  them. A full drop is a 507, too large a file a 413, too many uploads a 429,
  and a server taking all the uploads it can a 503.
- A member uploads at most two assets to a drop at once, and four across drops. `upload` waits its
  turn so a page never sends more than two, and checks the drop's limits first, so an asset too large
  or a full drop is thrown before a byte is sent. Retry a 429 or a 503 after its `Retry-After`.
- PNG, JPEG, GIF, WebP and AVIF images, audio and video open in the page. Every other asset,
  including SVG, HTML and PDF, downloads when opened in a tab, and every asset is served sandboxed,
  because the drop's assets share the drop's origin. An SVG in an `<img>` still shows, as a static
  image with no script. A PNG, JPEG, GIF or WebP whose bytes are not that image is
  stored as a download.
- Anyone who can open the drop can upload, list and open assets. The uploader, the drop's owner, an
  editor or an admin can delete one. An asset's link opens from a chat or an email for anyone who can
  open the drop.
- Assets belong to the drop: a redeploy keeps them, and they are deleted with the drop.

## Read company data

A drop can read the company's own data, a warehouse or a database, through a connector source an
admin has set up. The page never sends SQL and never holds a credential: it calls a query by name,
and dropshelf runs it as the source's read-only role, inside the scope the admin approved.

Declare the queries in `_dropshelf/queries.yaml` at the root of the folder you deploy:

```yaml
queries:
  daily_signups:
    source: sales                     # a source you may use: dropshelf sources, or list_sources over MCP
    sql: |
      SELECT day, channel, signups
      FROM marketing.daily_signups
      WHERE day >= :from AND day < :to
      ORDER BY day
    params:
      from: { type: date }
      to:   { type: date, default: today }
    cache: 1h                         # optional; at least the source's minimum
```

```js
const res = await dropshelf.connect('sales').run('daily_signups', { from: '2026-10-01' });
// { columns: [{ name, type }], rows: [[...], ...], fetchedAt, cachedUntil }
const rows = res.objects();   // [{ day, channel, signups }, ...]
el.textContent = `Updated ${new Date(res.fetchedAt).toLocaleTimeString()}`;
```

The call is `GET /_dropshelf/connect/<source>/<query>`, its parameters in the query string
(`/_dropshelf/connect/sales/daily_signups?from=2026-10-01`). `dropshelf fetch` on that path, or the
`fetch_from_drop` tool, runs a deployed query as the page does.

- `sql` is one SELECT (or `WITH ... SELECT`) in the source's own dialect. A deploy checks every query
  against the database's plan and refuses one that writes, reads outside the source's scope, or calls
  a function that reads data the plan cannot show; the refusal names the query and the reason.
- Parameter types: `string` (at most 1,000 characters), `int`, `number`, `bool`, `date`
  (`YYYY-MM-DD`; default `today`), `timestamp` (RFC 3339; default `now`) and `enum` with `values`. A
  parameter without a `default` is required. Values travel in the query string; a wrong one is a 400
  naming it.
- Viewer parameters are filled by dropshelf from the signed-in visitor and are never declared or
  passed: `:viewer_id` and `:viewer_email`. A `:viewer_` name the instance does not fill refuses
  the deploy.
- Column types are `string`, `int`, `number`, `bool`, `date`, `timestamp`, `json` and `bytes`
  (base64). An integer beyond JavaScript's safe range, and every decimal, arrive as strings so no
  digit is lost: convert with `Number()` only when you know it fits.
- Column names are the database's own. Snowflake answers an unquoted name in upper case (`DAY`), so
  alias it in double quotes, `day AS "day"`, for the name the page reads.
- Answers are cached: 15 minutes by default, or the query's `cache`, never less than the source's
  minimum. `fetchedAt` says when the numbers were read. Everyone opening the drop shares one answer,
  except for a query with viewer parameters, which is cached per visitor.
- What a query may read is a grant's: an admin gives people grants on a source, each with
  a scope, and each query runs under the narrowest grant of the deployer's that covers it, or the
  smallest set of them that together cover it, or the one its entry names with `as: everyone` or
  `as: email:<address>` (`role`, the source's whole role, for an admin's deploy only). A table a scope
  admits only behind a view is read through the view and never named. Narrowing or removing that
  grant blocks the query: the live address answers 403 ("blocked since its source's access
  changed") until the grant covers it again or someone it does cover redeploys it.
- A query serves as soon as it deploys. A query an admin denied answers 403 with the admin's reason.
- Errors: 400 a parameter, 403 denied or blocked, 404 no such query in this version, 422 too many rows or
  too large an answer (aggregate or add a `LIMIT`), 429 too many queries this minute and 503 the
  source is busy (both with `Retry-After`), 502 the source failed, 504 the query ran too long.

### A source that is an MCP server

A source can be an MCP server an admin has added (`kind: mcp` in `list_sources`, "MCP server" in
`dropshelf sources`). Its queries call a
tool in place of running SQL, and each call runs with a member's own connection to the server, so
the server decides what that member sees. No grant applies.

```yaml
queries:
  open_tickets:
    source: tickets                   # an MCP source: dropshelf sources show tickets, or describe_source over MCP, lists its tools
    tool: search_tickets              # a tool the source allows: by default, any that says it only reads
    args:                             # the tool's arguments, as an object
      status: open
      team: "{{team}}"
    params:
      team: { type: enum, values: [support, sales], default: support }
```

```js
const res = await dropshelf.connect('tickets').run('open_tickets', { team: 'sales' });
// { result, access: 'viewer' | 'none', fetchedAt, cachedUntil }
```

- A source lets a drop call every tool that says of itself that it only reads (`allow: readonly` in
  `list_sources`), only the tools its admin listed (`allow: listed`), or every tool it has
  (`allow: all`). On a `readonly` source a tool that writes, or says nothing about itself, never
  runs, and a publish says so when it can reach the server. On an `all` source a query may call a
  tool that writes.
- A source with `auth: none` asks nobody to sign in: there is nothing to connect to, and visitors
  share one cached answer unless the query has viewer parameters. The answer has
  `access: "none"`.
- `result` is what the tool returned: its structured content, or its text, parsed when it is JSON.
- A visitor changes only declared parameters. `{{name}}` as a whole argument takes any type; inside
  longer text it takes `enum`, `int`, `number`, `bool`, `date` or `timestamp`, never `string`.
  `{{viewer_id}}` and `{{viewer_email}}` are whole arguments only. `args` is at most 64 KB and takes
  no YAML anchors or aliases.
- On a server that signs members in, a call runs with each visitor's own connection, so every
  visitor sees what their access returns. Publishing needs no connection and no confirmation.
  Answers are cached per visitor, and `access` in the answer is `viewer`.
- A visitor connects with `dropshelf connections connect <source>`, or on **Connections** in the
  dashboard's account menu. **Data** in the dashboard's toolbar lists the servers a drop calls. A
  visitor with no connection gets code `connect_required`; one whose sign-in ran out gets
  `reconnect_required`.
- A call is blocked (403, code `blocked`) for everyone while its source does not allow its tool.
- Every refusal of `run` carries a `code`: `bad_parameter`, `pending`, `denied`, `blocked`,
  `connect_required`, `reconnect_required`, `too_large`, `rate_limited`, `source_failed`,
  `tool_error`, `busy`, `timeout`.

## Routes behind the calls

Every call of `dropshelf.js` is one request to the drop's own address. A page uses the module. The
requests are for checking a drop from outside the page: with the `fetch_from_drop` tool,
`dropshelf fetch`, or `curl` and a token. Bodies and answers are JSON, and a refusal is a problem
document with a `status`.

| Call | Request |
| --- | --- |
| `me()` | `GET /_dropshelf/me` |
| `users(ids)` | `GET /_dropshelf/users?id=<id>,<id>`, at most 100 ids. Unknown ids are left out, and a request with no `id` is a 400. |
| `limits()` | `GET /_dropshelf/limits` |
| `collection(c).list(params)` | `GET /_dropshelf/db/<c>`, with `where=<field>:<op>:<value>`, `orderBy`, `order`, `limit` and `after`. A value is plain text or JSON: `place:eq:Pho` and `place:eq:"Pho"` match the same documents, and JSON keeps a string that looks like a number a string. The answer is `{items, next}`. |
| `create(data)` | `POST /_dropshelf/db/<c>`, or `POST /_dropshelf/db/<c>?id=<id>` to choose the id |
| `get(id)` | `GET /_dropshelf/db/<c>/<id>` |
| `put(id, data)` | `PUT /_dropshelf/db/<c>/<id>`: 201 when it creates, 200 when it replaces |
| `patch(id, merge)` | `PATCH /_dropshelf/db/<c>/<id>` |
| `delete(id)` | `DELETE /_dropshelf/db/<c>/<id>`, answered 204 |
| `sync(...)` | `GET /_dropshelf/db/<c>/_events`, a live stream that a single request cannot read |
| `assets.upload(file)` | `POST /_dropshelf/assets`, the body is the file, with its `Content-Type` and an `X-Dropshelf-Filename` header |
| `assets.list(params)` | `GET /_dropshelf/assets`, with `createdBy`, `limit` and `after` |
| `assets.info(id)`, `assets.url(id)` | `GET /_dropshelf/assets/<id>/info`, and `GET /_dropshelf/assets/<id>` for the bytes |
| `assets.delete(id)` | `DELETE /_dropshelf/assets/<id>` |
| `connect(source).run(name, args)` | `GET /_dropshelf/connect/<source>/<name>`, the arguments as query parameters |

A write from outside the page changes the drop's real documents, on a draft's preview too.

## Rules the drop host enforces

- `GET` and `HEAD` for pages; any method under `/_dropshelf/`. A request whose `Sec-Fetch-Site` is
  not `same-origin`, a write whose `Origin` is not the drop's, or a write whose body is not
  `application/json`, is refused: the platform is for the drop's own page, never for another drop.
  There is no CORS on `/_dropshelf/`. Two exceptions: an asset upload's body is the file, and opening
  a file's link from another site in a tab is allowed.
- A visitor who may not see the drop gets a 404 on every route, as for the drop's pages.
- On a version host (`v3--<name>`) only the drop's owner, editors and admins reach the platform,
  against the same data as the live drop.
- Every answer is `Cache-Control: no-store` except `dropshelf.js`, the avatar route and a file's
  bytes, which are `private, no-cache` with the file's hash as its ETag.

## Tokens

A personal access token works on a drop host too: an agent or a CI job can
`curl -H "Authorization: Bearer $DROPSHELF_TOKEN" -H "Content-Type: application/json" -d '{"place":"Pho"}' "$DROP_URL/_dropshelf/db/votes"`.
The request is attributed to the token's user and follows the same rules as the browser. A revoked
token stops at once.

Two ways to send the same requests with no token to handle, to check a page's calls without a
browser:

- With the CLI signed in, `dropshelf fetch /_dropshelf/db/votes`. `--data` and `-X` write, `--file`
  uploads, and `--version 3` asks a draft's preview.
- Over MCP, `fetch_from_drop` with `path`, and `method`, `body` and `version` for the same.
