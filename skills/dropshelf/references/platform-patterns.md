# Platform patterns

A drop is static files, and its page can still know its visitor, store and sync documents, and take
uploads, through one module every drop serves. This is the short start: four patterns and the rules
that bite. The platform guide is the full reference, with this instance's limits, paging, company
data and changing the shape of stored documents. Read it when a page needs more than this:
`dropshelf guide platform` with the CLI, `references/platform.md` in the dropshelf skill, or
`/docs/platform.md` on the instance.

Storing documents and taking uploads are switched on per instance. The platform guide's first
paragraph says what this one has on; where one is off, its calls answer 404.

```js
import dropshelf from '/_dropshelf/dropshelf.js';
const me = await dropshelf.me();   // { id, email, name, picture?, avatarUrl, admin, canEdit }
```

## One document per member, with a live tally

A vote, a sign-up, an RSVP: each member has one document, under their own id.

```js
const votes = dropshelf.db.collection('votes');
await votes.put(me.id, { place: 'Pho House' });          // creates it, or replaces the member's own
await votes.delete(me.id);                               // takes it back
votes.sync({ onChange: async (docs) => {
  const mine = docs.filter((d) => d.id === d.createdBy); // count only a member's own document
  const people = await dropshelf.users(mine.map((d) => d.createdBy)); // { id: { name, picture?, avatarUrl } }
  render(mine, people);
}, onError: (err) => showError(err) });
```

`sync` calls `onChange` once when the first list has loaded, with an empty array when there is
nothing, and again after every change, in every open tab. It returns a function that stops it. A
member's picture is `avatarUrl ?? picture`: `avatarUrl` is `null` when they uploaded none. This
collection needs no sharing.

## A list everyone edits

A checklist, a board: any visitor changes any document. By default only a document's creator, and
the drop's owner, editors and admins, may change it, so share the collection first. A page cannot.

```bash
dropshelf push --draft --type site --slug release-checklist --note "First version"   # a first push would go live at once
dropshelf db share items
dropshelf publish
```

```js
const items = dropshelf.db.collection('items');
await items.create({ text: 'Tag the release', done: false });
await items.patch(id, { done: true });                   // merges; a key set to null is removed
await items.delete(id);
items.sync({ onChange: render, onError: showError });
```

Show the edit controls to every visitor. `updatedBy` says who changed a document last; store who
ticked it yourself if the page shows that. A document under a member's own id stays that member's
even in a shared collection, so give a shared list's documents ids of their own.

## A photo with its document

An uploaded file is an asset. A document names it by id, and the page builds its address.

```js
const photos = dropshelf.db.collection('photos');
const f = await dropshelf.assets.upload(file, { onProgress: (p) => bar.value = p }); // p is 0 to 1
try {
  await photos.create({ asset: f.id, caption: captionInput.value });
} catch (err) {
  await dropshelf.assets.delete(f.id);                   // no document, so no orphan
  throw err;
}
img.src = dropshelf.assets.url(doc.asset);
// To remove one: the document first, then the asset.
await photos.delete(doc.id);
await dropshelf.assets.delete(doc.asset);
```

## A control only some visitors may use

```js
deleteButton.hidden = !(doc.createdBy === me.id || me.canEdit);
```

`me.canEdit` is true for the drop's owner, an editor and an admin, the people who may change what
others stored. It is a hint for what to show: the drop's host decides every change when it is made.

## The rules that bite

- Only a document's creator, the drop's owner, an editor or an admin may change or delete it, unless
  its collection is shared. A document under a member's own id stays theirs even then.
- A draft's preview reads and writes the drop's live data. Mark test entries, remove them, and say
  what you added or deleted.
- Before a version that changes the shape of stored documents, back the data up outside the site's
  folder: `dropshelf db export --all -o ../backup/`.
- Put names and every stored value into the page with `textContent`, never `innerHTML`.
- Store an asset's id in a document, never its URL: any member can write any string there.
- One document per member holds only if the page counts it that way: tally the documents whose `id`
  equals their `createdBy`.
- A write from the CLI (`dropshelf db put`, `import`, `rm`, `wipe`) reaches open pages as a reset,
  where a page's own write arrives at once: `sync` lists again after a pause of up to 10 seconds,
  and a page that uses `subscribe` lists again in `onReset`.

## The calls

- `dropshelf.me()`, `dropshelf.users(ids)`, `dropshelf.limits()`.
- A collection, `dropshelf.db.collection(name)`: `create(data, { id })`, `get(id)`, `put(id, data)`,
  `patch(id, merge)`, `delete(id)`, `list({ where, orderBy, order, limit, after })`,
  `sync({ where, orderBy, order, onChange, onError })`,
  `subscribe({ where, onReady, onChange, onDelete, onReset, onError })`.
- `dropshelf.assets`: `upload(file, { name, onProgress })`, `list(params)`, `delete(id)`, `url(id)`.

To check a page's calls without a browser, `dropshelf fetch /_dropshelf/me` and
`dropshelf fetch /_dropshelf/db/<collection>` send the same requests as the signed-in member.
