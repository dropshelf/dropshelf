---
name: dropshelf-cli
description: Publish and update drops (static sites hosted on the organisation's dropshelf instance) from a folder with the dropshelf command, and read or change a drop's data. Use whenever the dropshelf command is installed and you are asked to publish, share, host, update, roll back or pull a site, a report, a prototype or a build output, or to work with a drop's documents or uploaded assets. Prefer it over the HTTP API or MCP tools for work on a folder.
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
- To build a site that knows who its visitor is, or stores and syncs data, read the platform guide at
  `<instance>/docs/platform.md` first, the instance `dropshelf whoami` names.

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

## A drop's data

A version is a set of files. Pushing, pulling and publishing never touch the drop's documents or
uploaded assets, and a draft's preview uses the live data.

- `dropshelf db` reads and changes the drop's documents: `dropshelf db find <collection>`,
  `dropshelf db get <collection> <id>`, `dropshelf db export --all -o <folder>`.
- `dropshelf assets` lists what visitors uploaded; `dropshelf assets pull -o <folder>` downloads them.
- Before a risky publish (one that changes the shape of stored documents, renames or drops a
  collection, rewrites or deletes documents, or changes how assets are named or used), back up outside
  the site's folder, so the next push does not publish the backup:
  `dropshelf db export --all -o ../lunch-votes-backup/`, and
  `dropshelf assets pull -o ../lunch-votes-backup/assets/` when assets are involved. Tell the person
  where the backup is. A change of looks alone needs none.

## Exit codes

0 done; 1 failed; 2 the command was used wrong; 3 not signed in; 4 refused because something changed
(pull first); 5 a limit of the instance was reached; 6 the instance does not enable the feature.
Read the message on stderr: it says what to do next.
