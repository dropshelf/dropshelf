# Writing a release's changelog entry

A release has one entry, `docs/changelog/<version>.json`. The notes on the GitHub release and the
website's changelog are both made from it ([`SKILL.md`](SKILL.md) says how). This page is how the
entry is written: the file, the areas, the kinds and the tone.

The house style of the docs applies to every word of an entry
([`../docs-style/SKILL.md`](../docs-style/SKILL.md), section 4).

## Who reads it

- **An operator deciding whether to upgrade.** They pick the version they run and read what is
  between it and the newest: first what they must do, then what they get.
- **A member or an agent builder who follows one part of the product.** They filter by area, or
  read one area's own history.
- **A member whose CLI asks them to upgrade.** They want to know whether anything they use changed.
- **Someone arriving from a link or the feed.** They want to see that the project moves, and what
  the last release brought.

An entry reports. The README sells and the docs explain: an entry never repeats a feature tour or
an install step, it links the docs page.

## The file

One file per release, named by the version with no "v":

```json
{
  "version": "0.2.0",
  "summary": "MCP servers become a second kind of connector, and a member can ask for access.",
  "readFirst": [
    { "area": "agents", "title": "`deploy_site` is gone from the MCP server", "body": "Use `write_drop_files`. A script that names the old tool needs the new one." }
  ],
  "items": [
    { "area": "connectors", "kind": "new", "title": "MCP servers as sources", "body": "A drop's page calls declared tools on your company's MCP servers.", "href": "/docs/use/mcp-data" }
  ]
}
```

- `version`: three numbers. A pre-release (`-rc.N`) gets no file.
- `summary`: one sentence saying what this release is. It is the first line of the notes. A patch
  says what it fixes ("A patch with fixes for the viewer and the MCP server."). A minor names its
  two or three largest changes. The first release says what dropshelf is.
- `readFirst`: only when there is something. See "Read first" below.
- `items`: the changes, each with one `area`, one `kind`, a `title`, a `body` and, where a docs page
  says more, an `href` to it (a site path that starts with `/docs`).

There is no date. A release's date is its tag's, and a file that carries one is refused.

Whether a release is the first, a minor, a patch or a major is read from its number, so the file
does not say it. Keep one item on one line, with a blank line between areas, so a change to one
item is one line in a diff.

Text takes one piece of markup: backticks around a command, a flag, a tool, a key or a value. No
links, bold or lists inside a title or a body.

The format and its checks are in `internal/changelog`. `go test ./internal/changelog/` and
`make release-notes` refuse a file with an unknown field, area or kind, a missing field, a title
that ends with a full stop, a body that does not, an em-dash, or an `href` that is not a docs page.

## The areas

Every change is filed under exactly one area. An area is a part of the product, as a reader thinks
of it. These are the areas, in the order the changelog shows them:

| Key | Short label | Label | What is filed here |
| --- | --- | --- | --- |
| `publishing` | Publishing | Publishing and versions | Putting a drop online and keeping it: uploads, addresses, names, versions, drafts, rollback, retention and expiry, deleting a drop. |
| `access` | Access | Access and sharing | Who gets in: sign-in and the identity provider, sessions, tokens, visibility, the people a drop is shared with, asking for access. |
| `feedback` | Feedback | People and feedback | What people do around a drop: comments, pins, change requests, mentions, reactions, likes, bookmarks, profiles, notifications. |
| `platform` | Platform | Drop platform | What a drop's own page can do: the `dropshelf.js` client, the visitor's identity, the document database, live sync, uploads, limits. |
| `agents` | Agents | Agents, MCP and CLI | How software uses dropshelf: the MCP server and its tools, the CLI and its commands, the REST API, skills and guides, agent sign-in. |
| `connectors` | Connectors | Connectors | Company data in a drop: SQL sources, queries and their checks, MCP servers as sources, connections, the admin's connector settings. |
| `dashboard` | Dashboard | Dashboard and viewer | The web app itself: its shell, lists, search, the viewer and its toolbar, themes, keyboard use. |
| `self-hosting` | Self-hosting | Self-hosting | Running an instance: install, the image and chart, configuration, storage, the database, limits, metrics and logs, backup, the admin panel. |

The short label is what the changelog shows on a chip and next to a group of changes. The label is
the area's full name, used as a heading. The key is what a release file, the changelog's address
(`?area=agents,connectors`) and its feed carry.

### Choosing the area

Most changes can be seen from the dashboard, the CLI and an agent at once, so "where is it" does not
settle the area. Use these rules, in order:

1. **File a change by what the reader can now do, not by where they click.** A new sharing option is
   Access, although its control is in the dashboard and it has a CLI flag. A pinned comment from the
   terminal is Feedback.
2. **Dashboard is for the web app as a thing**: its shell, lists, viewer, themes and layout. A change
   that only moves, restyles or speeds up a screen goes here.
3. **Agents is for the surface as a thing**: a new or changed command, tool, route, guide or sign-in
   for software. A feature that also gained a tool is filed under the feature's own area, and its
   body names the tool.
4. **Self-hosting is for whoever runs the instance.** A setting, a limit, a metric or an install step
   goes here, even when it switches on a feature of another area. If members also see something
   new, write two items, one for each reader.
5. If two areas still fit, pick the one whose readers would be more surprised to miss it.

One change is one item. Do not repeat an item under a second area to make it easier to find.

### Adding or changing an area

- A key is permanent. It is in every release file, in links people have saved and in the feed, so
  never rename or merge one. A label may be reworded.
- An area is added only when a release has changes for it, never ahead of time. Adding one means a
  new entry in `Areas` in `internal/changelog/changelog.go` and a row in the table above, in the
  same commit. The website keeps the same list with a glyph for each (`AREAS` in its
  `lib/changelog.ts`, and `components/changelog/glyphs.tsx`), and needs the new area before it
  copies a file that uses it.
- Ask the maintainers before adding an area. Do not add one because a release has a change that
  fits badly: rule 5 above places it.

## The kinds

| Kind | Use it for |
| --- | --- |
| `new` | Something the reader could not do before: a feature, a command, a tool, a setting, a page. |
| `improved` | Something that existed and now does more, is clearer or is faster, in a way the reader notices. |
| `fixed` | Something that was wrong and is now right. |

- A patch release changes no surface, so it has no `new` item: only `fixed`, and an `improved` item
  for a change the rules still call a patch, such as a clearer message.
- A removal or a change that breaks something is not a kind. It goes in Read first, and the item
  that replaces it, if there is one, is `new` or `improved`.
- A security fix is `fixed`, comes first in its area, and names its advisory when there is one.
- In the first release every item is `new`.

## Tone

The docs' house style, and on top of it:

- **Title:** what the reader gets, in about six words, with no full stop. A noun phrase or a short
  statement, never a verb in the past tense: "Ask for access", "Every publish is a version",
  "Clearer first pushes". Not "Added access requests".
- **Body:** one sentence, two at most. Say what it does for the reader, in the present tense. Name
  the thing as the reader meets it: the command, the tool, the key, the screen label.
- **A fix** says what was wrong as the reader saw it. The title is the state now ("A draft previews
  in the viewer"), and the body is what went wrong ("The viewer framed no preview on a drop that had
  never been published.").
- Plain and factual. Say what changed, not how hard it was. No "excited", "huge", "blazing", no
  exclamation marks, no emoji.
- No internal story: no issue numbers, no refactors nobody can see, no "under the hood".
- No roadmap. What is not in the release is not mentioned, except a deprecation with the release
  that removes it.
- Every number and name is checked against the code at the tag, not remembered. Leave a count out
  when the sentence works without it.
- If an item needs a paragraph, it needs a docs page, and the item links it with `href`.

The notes print a title in bold with a full stop after it, then the body: "**Ask for access.** A
member who cannot open a drop asks its owner." Read each item that way before you keep it.

## What goes in, and how much

- Write the main changes, not every commit. A change the reader would not notice is left out.
- Several small changes to one thing become one item ("Clearer first pushes"), not three.
- A minor release usually has two to four items in the areas it changed most, and one or none in
  the others. Leave an area out when the release did not change it. Never write "No changes".
- A patch lists every fix a reader could have met.
- Within an area, order the items by how much they matter to the reader, `new` before `improved`
  before `fixed` when in doubt. The notes list a kind's items in the file's order.

## Read first

`readFirst` holds what an operator must know or do before upgrading to this release. The notes list
it before anything else. The changelog gathers these notes, from every release between the version
a reader runs and the newest, into one checklist. So each note must stand alone, without the
release around it.

A note is needed for: a breaking change, a removed tool, command, route or setting, a changed
default (with the setting that restores the old behaviour), a migration and whether it is safe for
the previous line, a raised minimum CLI version, and a deprecation with its removal line.
`docs/versioning.md` says which of these a release may contain.

- `title`: what changed, as a statement: "Kept history is now two settings".
- `body`: what to do, in one or two sentences. Every note says what to do.
- `area`: the area the change belongs to, by the same rules as an item. A note has no `kind`.

Leave `readFirst` out when there is nothing. Never write "No breaking changes".

## Writing the entry

1. Start from `make release-changes`: the commits and the surfaces that changed.
2. Drop what no reader would notice. Group the rest into changes, one per thing the reader gets.
3. Give each change its area by "Choosing the area", and its kind.
4. Write Read first, then the summary, then the items.
5. Run `make release-notes VERSION=vX.Y.Z` and read the notes as a reader would.

## Before you finish

- [ ] The file is named for its version and has no date.
- [ ] Every item has one area by the rules above, and no item appears twice.
- [ ] Every title says what the reader gets, and every body is at most two sentences.
- [ ] Everything that needs action is in `readFirst`, and each note says what to do.
- [ ] Every command, tool, key and number is checked against the code.
- [ ] `go test ./internal/changelog/` passes, and `make release-notes` prints notes that read well.
