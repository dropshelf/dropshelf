---
name: dropshelf-cli
description: Publish and update drops (static sites hosted on the organisation's dropshelf instance) from a folder with the dropshelf command, and read or change a drop's data. Use whenever the dropshelf command is installed and you are asked to publish, share, host, update, roll back or pull a site, a report, a prototype or a build output, to read and answer the comments people left on a drop, to share it, to work with a drop's documents or uploaded assets, or to build a page on the company's own data (a dashboard, a report, a tracker fed by a database or an MCP server the instance connects). Prefer it over the HTTP API or MCP tools for work on a folder.
---
# Working on drops with the dropshelf CLI

`dropshelf` publishes a folder as a drop on the organisation's dropshelf instance and keeps it in step
with it. A drop is a static site at its own address under the instance's domain. Each push makes a
version from only the files that changed. A version is a draft until it is published.

## Before you start

- `dropshelf whoami` names the person and the instance this machine is signed in to. If it fails,
  ask the person to run `dropshelf login <instance>` in their own terminal. Never ask for a password
  or a token in the chat.
- `dropshelf types` lists the drop types the instance accepts, and `dropshelf guide <type>` prints a
  type's guide: what the folder holds, what is checked, and the rules for publishing. Read it before
  you create or change a drop of that type. The guide comes from the instance, so it is always the
  instance's own rules and limits.
- To build a site that knows who its visitor is, stores and syncs data, takes uploads or shows
  company data, first read `references/platform-patterns.md` beside this file
  (`dropshelf skills show platform-patterns` prints it): five patterns and the rules that bite.
  `dropshelf guide platform` is the full reference; run it for this instance's limits and for what
  the patterns leave out, such as paging, a query's parameter types and changing the shape of stored
  documents. For company data, also see "Company data" below.

## Publish a folder

Work in the site's built folder, with `index.html` at its top.

```bash
dropshelf push --type site --slug lunch-votes --note "First version"   # creates the drop and goes live
dropshelf push --note "Fixed the header typo from Kari's comment"        # a draft: only what changed is sent
dropshelf publish                                                        # makes this folder's last push live
```

- To work on a drop that already exists, start in a new empty folder: `dropshelf link <slug>` writes
  the live files into it and links it. `dropshelf checkout -d <slug> <version> <dir>` does the same
  with another version.
- A first push says who can open the new drop, such as "It is Public: every member can open it."
  The instance chose that. Tell the person, and when the content is not for everyone add
  `--visibility restricted` to the first push.
- Pass `--note` on every push: one line on what the version changes and which comment or request it
  answers.
- After the first, a push is a draft unless you add `--publish`.
- `dropshelf status` shows what the folder changed since its last push or pull, and anything published
  since. `dropshelf diff` shows the changed files. `dropshelf versions` lists the drop's versions.

## When something was published since

A publish goes through only if nothing was published after the version the folder was built on.
Otherwise `dropshelf push --publish` and `dropshelf publish` stop with exit 4 and say who published
what. Then:

1. `dropshelf pull` brings the published changes into the folder. When a file changed on both sides
   it writes nothing, lists those files and exits 4.
2. Decide every listed file, then settle them all in one `dropshelf pull`, naming each file with
   `--theirs <path>` (take the published one) or `--mine <path>` (keep yours), for example
   `dropshelf pull --theirs index.html --mine data.js`. A pull that leaves any of them undecided
   writes nothing. Never pick for the person when the choice is not clear: show both and ask.
3. Look at the result, then `dropshelf push --publish`.

Never use `--force` to get past a refusal unless the person asked for it after seeing what it
replaces.

## Feedback

People comment on a drop in the dashboard, often pinned to a spot on the page. Every comment has a
number on its drop, as people write it: #4. A change request asks for a fix; other comments are
conversation.

- Run `dropshelf comments` before you change a drop, and whenever `dropshelf push` or
  `dropshelf status` ends with open change requests. It lists them, newest first, with where each is
  pinned ("on /, the heading \"Team lunch\"") and its replies. `dropshelf comments --all` adds the
  conversation and what is resolved.
- Fix the change requests you were asked to work on and leave conversation alone. If a request is
  unclear, ask the person rather than guess.
- Push the fix with a note that names the comment and with `--resolve`, for example
  `dropshelf push --publish --note "Bigger title, from #4" --resolve 4`. When the version is live,
  each comment is answered "Fixed in vN: <note>" and resolved. On a draft they wait, and are resolved
  when a version from this folder goes live, however it is published.
- When you have pushed a draft to look at its preview first, name them as you publish it:
  `dropshelf publish --resolve 4`. The answer carries the version's note.
- `dropshelf comments reply 4 "Made it twice as large in v7" --resolve` answers one without a push.
  Never resolve a comment whose fix is not live, and never one you did not fix.
- Give each comment its own answer, on `push` or `publish`:
  `--resolve '4=The title is twice as large' --resolve '5=Added the date'`. A plain
  `--resolve 4,5` answers both with the version's note, so use it only when that note answers each
  of them. `--resolve '4,5=One fix for both'` shares one answer.
- To leave feedback yourself, `dropshelf comments add "The footer overlaps the form" --change-request`
  writes a change request, and the same without `--change-request` writes conversation.
- Pin a change request to the element it is about with `--on` and a CSS selector, by id where the
  page has one: `dropshelf comments add "Too small" --change-request --on '#title'`. `--page /about`
  names another page. The selector must find one element in the live page as the drop serves it.
  For an element the page's script draws, such as a row of a list, pin its container (`--on '#list'`)
  or add `--tag li`, which posts the pin unchecked.

## Sharing

- `dropshelf share` shows who can open the drop: Private, Restricted or Public, and the people it is
  shared with.
- When asked to share it, `dropshelf share kari@example.com`. That gives Can view on a restricted
  drop; add `--can edit` only when the person asked for editing. Someone already there keeps their
  role unless you name one.
- Change `--visibility` only when the person asked for it: Public opens the drop to every member of
  the organisation. Never remove people (`--remove`) or narrow the visibility unasked.

## A drop's data

A version is a set of files. Pushing, pulling and publishing never touch the drop's documents or
uploaded assets, and a draft's preview uses the live data: a vote, an upload or a delete you make
while testing a preview changes what visitors see. Test with entries marked as tests, remove them
afterwards, and tell the person what you added or deleted.

- `dropshelf db` reads and changes the drop's documents: `dropshelf db find <collection>`,
  `dropshelf db get <collection> <id>`, `dropshelf db export --all -o <folder>`.
- On a page, a member who cannot edit the drop can change only the documents they created. When a
  page needs everyone to change the same documents (a shared checklist, a board), run
  `dropshelf db share <collection>` before you publish it: then anyone who can open the drop can
  change and delete that collection's documents, and the page shows its edit controls to everyone.
  On a new drop, where a first push goes live at once, the order is
  `dropshelf push --draft --type site --slug <slug>`, then `dropshelf db share <collection>`, then
  `dropshelf publish`. A collection with one document per member, under the member's own id, needs
  no sharing.
  `dropshelf db` shows which collections are shared, and `--off` takes it back. Tell the person you
  shared it.
- `dropshelf assets` lists what visitors uploaded; `dropshelf assets pull -o <folder>` downloads them.
- To remove what a test left behind, `dropshelf db rm <collection> <id>... --yes` deletes documents
  and `dropshelf assets rm <id>... --yes` deletes assets. Delete only entries you made, unless the
  person asked for more.
- Before a risky publish (one that changes the shape of stored documents, renames or drops a
  collection, rewrites or deletes documents, or changes how assets are named or used), back up outside
  the site's folder, so the next push does not publish the backup:
  `dropshelf db export --all -o ../lunch-votes-backup/`, and
  `dropshelf assets pull -o ../lunch-votes-backup/assets/` when assets are involved. Tell the person
  where the backup is. A change of looks alone needs none.

## Company data

A drop can show the company's own data, live, through the data sources an admin connected to the
instance: databases, and MCP servers such as an issue tracker. Before you build anything that shows
company data, run `dropshelf sources` to see what this instance has. `whoami` and `status` end with a
line when there are sources.

- The page reads a source through a query declared in `_dropshelf/queries.yaml` and called by name
  from the page. Never fetch the data yourself, with your own tools or your own MCP servers, and
  write it into the page: that is a snapshot that goes stale, and it shows every visitor what only
  you may see.
- Who sees what depends on the source. A query on an MCP server runs with each visitor's own
  connection, so each sees what their own access returns. A query on a database runs under the
  publisher's grant, and everyone who can open the drop sees the same answer. So before the first
  push of a page with database queries, settle who should see it: ask the person unless they said,
  and add `--visibility restricted` to the first push when it is not for every member.
- `dropshelf sources show <source>` lists what a source holds: an MCP server's tools with their
  arguments, or the tables and columns your grants admit on a database.
- `dropshelf sources show <source> <tool>` (or `<table>`) prints one in full, a queries.yaml entry
  for it, and the page's call, to paste and adjust. The page runs a query by its name:

  ```js
  import dropshelf from '/_dropshelf/dropshelf.js'   // in a <script type="module">
  const res = await dropshelf.connect('<source>').run('<query>', { from: '2026-11-01' })
  // a tool's answer is res.result; a table's rows are res.objects(); res.fetchedAt says when
  ```
- Try a call before you build on it, to see the real shape of the answer:
  `dropshelf sources run <source> <tool> --args '{"status": "open"}'`, or on a database
  `dropshelf sources run <source> --sql 'SELECT ...' --param from=2026-11-01`.
- A server you are not connected to shows no tools until you connect, since they are read with your
  own connection. `dropshelf sources` says how each server signs you in. For one that signs in in a
  browser, run `dropshelf connections connect <source>` and show the person the link it prints. For
  one that takes a token, ask the person to run `dropshelf connections connect <source> --token` in
  their own terminal and paste the token there. Wait until they say it is done. Never ask for a
  token in the chat, and never look for one in files or config.
- When no source holds what the person asks for, or a tool they need is not allowed, say so: an admin
  adds sources and decides which tools a drop may call. Do not work around it with copied data.
- The patterns file's "Live company data" is a whole example, a queries file and the page that reads
  it. Only for what it leaves out, such as a query's parameter types and viewer parameters, read
  `dropshelf guide platform`, section "Read company data", rather than the whole guide.

## Check a page without a browser

`dropshelf fetch` requests a path on the drop's own address, signed in as the person the CLI is
signed in as. Use it to check your work when you have no signed-in browser; `curl` on a drop's
address answers 401, because it carries no sign-in.

- `dropshelf fetch /` prints the page as the drop serves it, and `dropshelf fetch / --version 3`
  reads a draft's preview.
- `dropshelf fetch /_dropshelf/me` shows who the page sees and whether they can edit.
- `dropshelf fetch '/_dropshelf/connect/<source>/<query>?from=2026-11-01'` runs a deployed query as
  the page's `dropshelf.connect(source).run(query, params)` does, with its parameters in the query
  string, and answers what the page gets.
- `dropshelf fetch /_dropshelf/db/votes` lists a collection as the page reads it. With
  `--data '{"place":"Pho"}'` it creates a document as the page would. On
  `/_dropshelf/db/votes/<id>`, `-X PATCH` merges fields in, `-X PUT` replaces the document or
  creates it under that id (the page's `put`), and `-X DELETE` deletes it.
- `-i` prints the answer's status line and headers before its body.
- `dropshelf fetch /_dropshelf/assets --file photo.png` uploads a file as a visitor would.

It runs no JavaScript: it shows what the page is sent and what the page's calls answer, not what
the page draws. Say so when you report what you tested. What it writes is the drop's live data, on
a preview too, so mark test entries and remove them.

## Exit codes

0 done; 1 failed; 2 the command was used wrong; 3 not signed in; 4 refused because something changed
(pull first); 5 a limit of the instance was reached; 6 the instance does not enable the feature.
Read the message on stderr: it says what to do next. With `--json`, a failure is also one document
on stdout, `{"error": {"code": "conflict", "exit": 4, "message": "...", "details": {...}}}`, where
details holds what the command found, such as the conflicting files.
