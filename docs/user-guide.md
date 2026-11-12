# Using dropshelf

This is the guide for the dashboard: signing in, publishing a folder, naming it, choosing how long it
lives, and the handful of things that can go differently. Every button and every message quoted here
is the text the screen actually shows.

If you are an agent or a script rather than a person, read `/docs/agents.md` on your instance
instead, or the OpenAPI document at `/openapi.json`.

## Signing in

Open the instance address, for example `https://drop.example.com`. If you have no session you get a
short page headed **dropshelf** with the line "Sign in to deploy and manage drops." and a **Sign in**
button, which sends you to your organisation's identity provider and back.

Once you are in, the header carries the product name, your name or email with your picture, and an
**Account menu** holding **Profile**, **Tokens**, **Documentation** and **Sign out**. The picture is
the one you uploaded if you have, and your identity provider's if you have not; with neither, the
header shows the first two letters of your name or address instead.

Two things you may see instead:

- **A banner across the top** reading "Open access: this instance has no sign-in. Anyone who can
  reach it is an admin here, and every drop is open to them." That instance is configured with no
  identity provider, so everything you do is done as one shared local account and every drop is
  readable by anyone who can reach the service. It is meant for a laptop or a trusted network. The
  account menu there holds **Profile**, **Tokens** and **Documentation** and no **Sign out**, because
  there is nothing to sign out of: there is no session to end, and pressing it would return you to
  the same page as the same shared account.
- **A page saying your account could not be loaded,** with a **Try again** button. That is the
  server failing to answer, not a rejected sign-in. If the answer says the credential could not be
  checked, the session is fine and retrying in a moment is the right move.

Opening a drop, as opposed to the dashboard, also needs a sign-in. The first time you follow a link
to `something.drop.example.com` the server sends you through the identity provider and back to that
address. One known limitation, and it has no workaround in this version: a drop embedded in an iframe
on a different domain, in Confluence or Slack for instance, cannot log in inside the frame. The
visitor cookie is `SameSite=Lax`, which browsers do not send with a cross-site frame request, so the
frame is answered with the login redirect however many times you have opened the drop in its own tab.
Link to the drop instead of embedding it.

## Publishing a folder

The large dashed target says **"Drag a folder or .zip here, or click to choose a folder"**, with
"A build output folder with index.html at the top, or a zip of one." underneath it. It is a button:
you can drag onto it, click it to open the folder picker, or reach it with the keyboard and press
Enter or Space. Below it, "Or **choose files or a .zip**" opens the plain file picker, which is the
easier route in browsers where the folder picker is awkward.

What to drop is the *contents* of your build output, with `index.html` at the top level. That is what
makes the drop's root address serve your page: the server resolves `/` to `index.html`, so a folder
whose `index.html` sits one directory down publishes fine but its root answers 404.

Three things are left out for you and never uploaded: `.DS_Store`, `Thumbs.db`, and anything under a
path segment called `.git` or `node_modules`. A folder that holds nothing else arrives empty,
and the form says so: "There is nothing to deploy: that folder is empty, or holds only files dropshelf
leaves out, such as .DS_Store, Thumbs.db, .git and node_modules."

While the browser is walking the folder the zone reads **"Reading files"**. If the walk cannot
finish, which happens when a file is removed underneath it or the picker did not really grant
permission, you get "Those files could not be read: ... Try again, or zip the folder and drop the
zip."

### Folder or zip: one real difference

A folder is zipped in your browser, in a background worker, and the zip is what gets uploaded. A zip
you drop is uploaded exactly as it is and is not inspected here at all.

That is the whole reason the missing-`index.html` warning appears for one and not the other. Drop a
folder with no top-level `index.html` and the form warns before you deploy:

> There is no index.html at the top level, so the site root will answer 404. Pages under other
> paths still work.

Drop a zip with the same problem and nothing warns you. The server does notice, and records the
warning in the deploy's manifest, but v0 has no API field carrying it, so no screen can show it.
The deploy succeeds either way; the drop's root address is what answers 404. Surfacing the server's
own manifest warnings is planned alongside the per-drop config file, which is not scheduled yet.

### Choosing a name

Leave the **Drop name** field empty and the server generates one, in the shape `adjective-noun-NN`.
The hint under the field says exactly that: "Leave this empty and the server picks a name."

Type a name and the field checks it as you type, settling for a moment before it asks the server, so
the answer is about the name you have finished typing. Under the field you will see one of:

| What it says | What it means |
| --- | --- |
| Checking that name | The request is in flight. |
| Available | Free right now. |
| Already in use by another drop. | Another live drop holds it. |
| This name is reserved on this instance. | The name is on the instance's reserved list, which covers authentication-flavoured and brand-adjacent names. |
| This name is not valid. | The server rejected the shape. |
| Use 1 to 53 lowercase letters, digits and hyphens, with no hyphen at either end and no double hyphen. | The field itself can see the name breaks the rule, so it says the rule. |
| That name could not be checked, so the server may still refuse it. | The availability request failed. Deploy is not blocked: the server decides in the end. |

If the name is taken, the form offers up to three free ones under it, each your name with a number on
the end. Click one to take it. A reserved or invalid name gets none, because a number on the end does
not make a reserved word free.

The name becomes the whole hostname, `<name>.drop.example.com`, which the field shows the domain part
of beside it. It can be changed later, from the drop's own page. A name freed by a delete, a rename or
an expiry is immediately available to anyone.

### Choosing how long it lives

The fieldset is **"Keep the drop for"**, and its chips are the instance's own presets, by default
**1 day**, **7 days** and **30 days**, plus **Custom** and, where the instance allows
it, **Forever**. Each chip is a real radio button, so arrow keys move between them.

- **A preset or Custom** sets a number of days. Choosing **Custom** opens a **Days** field bounded by
  the instance maximum, with "1 to 365, the most this instance allows" beside it (365 is the
  default; your instance may say something else). A number above the ceiling is clamped to it as you
  type, so the field always shows what will actually be sent.
- **Forever** means the drop never expires. It has to be chosen deliberately; no drop is kept forever by itself.

Below the chips a line previews the outcome: "Expires 15 Sep 2026, 10:04" for a dated policy, or
"Never expires".

### Who can see it, and publishing later

Below the retention chips is a **Visibility** selector with two values:

| What it says | Who can open the drop |
| --- | --- |
| Public: every member can open it | Anyone signed in to this instance. This is the default, and what a new drop gets if you do not touch the selector. |
| Restricted: only people you add | You, admins, and the people you add from the drop's own page. With nobody added, that is you and admins alone. The drop does not have to be published first: a drop whose only upload is a draft has a page like any other, and can be shared from it. |

To anyone else the drop is absent from their list, and the address tells them plainly that the drop
exists, that it is not shared with them, and the name of its owner, so they know who to ask for
access. That is what any member could establish anyway: the name is taken, and the availability check
tells them so if they type it. The page carries the owner's name and nothing else about them, no
email address.

Nobody reaches that page without signing in first. Opening a drop's address asks you to sign in
before the server has even looked the name up, so a passer-by with no account is sent to the sign-in
page rather than to anything that could tell them whether the name is in use.

Under that is a checkbox, ticked by default: **"Publish now. Unticked, this upload is kept as a draft
you can preview and publish from its page in the dashboard."** Unticked, the upload runs to the end and then
stops short of going live, so visitors keep seeing whatever was serving before. On a drop whose only
upload is a draft there is nothing to keep serving, and the address answers a 404 headed **"This drop
is not published yet"**, which says the drop has a version uploaded as a draft and nothing published,
and that its owner chooses which version is live from the dashboard. That is a different page from
the **Publishing** holding page a first deploy shows while it is still going live, because a draft is
not on its way anywhere and reloading will not change it. You publish the draft yourself, from the
drop's dashboard page described below.

The update page does not ask about visibility, because visibility belongs to the drop rather than to
one upload, and its page is where you change it. The publish checkbox is offered there as well.

Then press **Deploy**. **Cancel**, or the **Choose something else** link beside the file summary,
puts you back at the drop zone.

### The three phases, and cancelling

- **"Zipping 412 of 2,000 files"** with a bar. Only for a folder; a zip skips this.
- **"Uploading 63%"**, the percentage coming from the upload itself.
- **"Publishing"**, with an indeterminate bar, while the dashboard polls the server.

A **Cancel** button is offered during the first two phases and not during the third. That is not an
omission. Once the server has answered 202 it owns the deploy, and there is no call that takes it
back.

### The result

A green card headed **Live**, with the full address as text and as a link, the file count and total
size, any warnings, and three controls: **Open in a new tab**, **Copy URL**, and **Deploy another**.
The address is on screen as selectable text as well as inside the link, so a browser that refuses
clipboard access still leaves you something to copy by hand. **Copy URL** briefly becomes "Copied",
or "Copy did not work" if the browser refused.

An upload with **Publish now** unticked gets an amber card headed **"Uploaded as a draft"** instead,
with the same address, file count and size, and "Nothing changed for visitors. Preview it and make it
live when you are ready." Open and Copy are not offered on it, because the address is still serving
the old version and they would tell you nothing about the one you just made. In their place is
**Publish it from its dashboard page**, next to **Deploy another**.

### When it does not go to plan

**A deploy that failed** gives a red card headed **"The deploy failed"** (or **"The update failed"**
on the update page) with the server's own sentence for why: a limit that was exceeded, a zip that
could not be read, a name that was taken. **Try again** keeps your files, because the likeliest
causes are answered by changing something in the same form rather than by dropping the folder again.
If you were updating a drop that was already live, the card also says "The drop is still serving its
previous version:" and links to it, because a failed redeploy changes nothing.

**An upload whose answer never arrived** gives an amber card headed **"It is not known whether the
upload arrived"**. The server takes an upload and starts publishing before your browser has read its
answer, so when that answer is lost, to a dropped connection or to Cancel after the last byte has
gone, nobody on this side can tell you whether a deploy exists. The card says what went out, why the
answer was lost, and what asking about the name found, and it is careful about that last part: a drop
of that name that belongs to somebody else settles that nothing of yours is published under it, and
nothing more, because a name that was yours and then freed can be taken by anybody; and no drop of
that name may only mean the server is still reading your archive, because it records the drop after
it has taken the whole thing. If the server did answer, and only its answer was unreadable, the card
is headed **"Still publishing"** instead and names the drop it created, because a 202 is written only
once the deploy exists.

There is one combination where that answer does settle something, and the card says so: an answer
that was read, and then no drop of that name. The drop is committed before the answer is written, so
one of that name existed and has since gone, most likely to a first deploy that failed, which frees
its name at once. That card is headed **"The drop this upload created is gone"** rather than "Still
publishing", and it does not claim to know which of the two ways it went.

**Check again** asks about the name again and sends nothing. **Try again** is offered wherever the
name is fixed, which is an update or a deploy that asked for a name, and it puts your files back in
the form with that name still in it: sending them again then either publishes the one drop of that
name or is refused as a conflict, so it cannot leave you with two drops. A deploy that asked for no
name is the one case with no **Try again** at all, because a second attempt would ask for a second
generated name; look for it in **Your drops** below, newest first. If the name turns out to belong to
somebody else's drop, the card says so, and the name field is what to change.

**A deploy the page stopped being able to follow** gives an amber card headed **"Still publishing"**:

> The server accepted this deploy and owns it from here. This page stopped being able to read how it
> is getting on: ...

This is not a failure. The server has the deploy and will finish it. The card names the deploy id
and the drop so you can go and look, and offers **Check again**, which asks about that same deploy
rather than uploading anything again, and **Start over**. Two things are worth knowing. The deploy id
lives only on that page, so closing the tab loses it, and how much that costs depends on what becomes
of the drop. For a deploy of a drop that is still there the id is a convenience: the drop's own page
lists every version of that drop, an uploading one and a failed one with its reason among them. The
case where the id is the only handle left is a first deploy that fails, because a failed first deploy
takes its drop with it. The name is freed the moment the deploy fails, so the drop's page then reads
exactly like a name nobody has used, and nothing on any screen names that deploy any more. **Check
again** still answers for it while its rows last, which is until the server purges the deleted drop.
And if the reason the page cannot read the deploy is that the server answered 404 for that id,
**Check again** will answer 404 again.

## Your drops

Below the drop zone is a table headed **Your drops**, with a **Search drops** box that filters by
name, and a **Load more** button when there are more rows than one page. The columns are **Drop**,
**Size**, **Files**, **Expiry**, **Last deploy**, **Reactions** and the actions. The Reactions cell
holds the like and bookmark toggles described under the drop's dashboard page below, on every row you can see
rather than on your own alone.

With nothing to show it says "No drops yet. Drop a folder of static files above and it is served at its own
address for as long as you keep it.", or "No drops match that name." when a
search filtered everything out.

**A drop with no deploy serving** shows "No deploy serving yet" in the Files column and leaves Size
and Last deploy blank. Two different states look like that, a first deploy still running and a first
deploy that failed, and nothing in the row can tell them apart, so the row says only what it knows.

### The expiry column

Colour is never the only signal here. Each level has its own icon and its own sentence:

| Icon | Level | What it says | When |
| --- | --- | --- | --- |
| ○ | Grey | No expiry | The drop has no expiry. |
| ● | Green | Expires in 6 days | More than the warning thresholds away. |
| ▲ | Amber | Expires in 40 hours | Under 48 hours left, or under half the retention period. |
| ■ | Red | Expires in 8 hours | Under 24 hours left. Under a minute it reads "Expires within a minute". |
| ✕ | Red | Expired | The window has closed. |

### What you can do to a drop

**Update**, **Retention** and **Delete** appear on your own rows, and on every row if you are an
admin. Each one names its drop to a screen reader, so a column of ten buttons called Delete is not
ten identical announcements.

**Update** opens a page headed "Update `<name>`" with the drop zone bound to that drop. The name is
fixed and the retention policy is not asked for again. The page says what that means before you
start: "Retention stays unchanged and the expiry clock restarts from this deploy. The current
version keeps serving until the new one is live." So a 7-day drop redeployed today expires seven days
from today, not from when it was first created. If the drop has nothing serving yet, the second
sentence reads "No deploy is serving yet, so the address shows a holding page until this one is
live." instead. **Back to your drops** returns you to the list.

**Retention** opens a dialog headed "Retention for `<name>`" with the same selector as the deploy
form and the note "The expiry is counted from when you save this change." That is what the preview
counts from and what the server does, so the date you see is the date you get. A drop deployed five
days ago and changed to 7 days expires seven days from the change, not two days from now. That rule
is also what keeps shortening a window from expiring a drop behind your back: 1 day on a drop
deployed last week means a day from now, not a day from last week.

**Save** applies it, and the dialog stays up with Save disabled until the list behind it has been
refreshed, so you are never returned to a row still showing the old value. Changing retention changes
retention and nothing else: it is safe to send while a deploy of the same drop is running, and if
that deploy goes live during the request the answer simply describes the drop with its new deploy.
On an instance running Postgres there is one narrow exception worth knowing: a retention change that
commits at the exact moment a deploy of the same drop publishes can be overwritten by that deploy,
leaving the old window in place. It cannot affect what the drop serves, and sending the change again
fixes it.

**Delete** opens a dialog headed "Delete `<name>`" with "This cannot be undone." and the consequence
in full: "`<host>` will stop working within a minute, and the name becomes available to anyone." The
confirming button repeats the name, **Delete `<name>`**, so it cannot be pressed by muscle memory
from another row. A delete is refused with a message in the dialog while a deploy of that drop is
still running.

What a visitor sees after a delete: for a short window the address answers a page headed **"This drop
was deleted"** naming the date, and once the server has purged the row, which is a few seconds later
plus however long until the next reaper pass, the generic **"No drop at this address"** page. Both
are 404s, and neither reloads itself.

### A drop's dashboard page

Every row carries a **Details** link beside the address, and it opens that drop's own page: the
address, who owns it, the expiry and when it last published, and below that the versions and the
comments. Anyone who can see the drop can open the page. What else it offers follows your role on
the drop, which is the same split the server makes: it refuses those actions to everyone else, so
offering them would be offering something that cannot work. The owner, an **editor** and an admin
get **Rename**, **Upload a new version**, the version actions and the drop's data; only the owner and
an admin get **Sharing** and **Delete**. **Rename** and **Upload a new version** sit under the heading, the second going to the same
update page the list's **Update** button opens. **Back to your drops** returns you to the list.

A drop you may not see reads the same as one that is not there: "There is no drop called `<name>`
that you can see. It may have been deleted, expired, renamed or restricted." The page names all
four, because the server does not tell it which of them happened.

**Like** and **Bookmark** sit on that page under the drop's name and owner, and in the Reactions cell
of every row of the drops list as well. Both
are toggles, and neither is a manager's: anyone who can see the drop can press them. **Like** carries
the count, which is everyone's, and reads **Liked** once yours is in it. The number does not move
until the server has answered, because two people can like at once and a guessed number is a number
no other screen agrees with. **Bookmark** carries no count, because a bookmark is yours alone: nobody
else's screen shows that you made one, and there is no request anyone can send that lists somebody
else's. A press the server refuses leaves the button as it was, with a sentence beside it saying why,
which is the honest thing to show when the last thing on screen is still the last thing the server
said.

**Rename** opens a dialog headed "Rename `<name>`", with "The old address stops working at once;
anyone can take the old name." under it. The **New name** field checks as you type exactly as the
deploy form's does, with the same sentences and the same numbered suggestions under a taken name.
**Save** is only available once a name that is not the current one has come back available, or once
the check has failed outright, in which case the server has the last word. After a save the page
moves to the new name's address, because the old one no longer names a drop.

**Sharing** is two settings, the owner's and admins' alone. **Who can open it** is **Everyone at the
organisation** or **Only people you add**, and changing it saves at once. Under it, **People** lists
everyone the drop is shared with, on either setting, each with a role:

- A **Viewer** can open a restricted drop. On a public drop a viewer gets nothing new, but stays on
  the list, so restricting the drop later keeps them.
- An **Editor** can also upload new versions, publish any kept one, rename the drop, keep it longer,
  resolve change requests and manage its data. An editor cannot change who can see it, add
  people, delete it, or shorten its retention, since an earlier end would delete it sooner. An editor's uploads count against your storage, because it is your
  drop.

Type an address in **Invite by email**, pick the role, and press **Add**. Each row has a role
selector that changes it at once, and **Remove**. Someone who has never signed in to this instance is
listed as **Invited**: the share is by address and takes effect at their first sign-in. A drop can be
shared with at most 200 people. Drops shared with you are under the **Shared with you** link above your
list, each labelled **Editor** or **Viewer**.

**Versions** is a table of every deploy of the drop, newest first, with the columns **Version**,
**Uploaded**, **By**, **Source**, **Size** and **State**. Version is the number this drop gave that
upload, `v1` for its first and one more for each after it, and it is the name the version goes by
everywhere else on the page, in its preview address and in the labels a screen reader reads out.
A number is never reused, so a failed upload keeps its own and the table shows it alongside the ones
that worked. Uploaded is relative ("4 hours ago"), By is the address that sent it, Source is
**Dashboard** or **API**, Size is the file count and the total bytes, and State is one of Published,
Draft, Previous, Uploading, Failed, or **No longer available** for a version whose files the
instance has since deleted. A failed version says why after the word.

Two actions sit on the rows. **Preview** opens that version at an address of its own in a new tab,
`v7--blog.drop.example.com` for v7 of a drop called blog. You can click around it there and
every link stays on that version. The drop's own address is not touched by any of it: it goes on
serving the published version, to you as much as to everyone else, so there is nothing to switch off when
you have finished looking and no way to leave yourself on an old version by accident. Only you and
other people who manage the drop can open a preview address; anyone else is given the same answer
they would get for a name nobody has taken, or, on a drop they may not see at all, the same refusal
the drop's own address gives them. **Publish** publishes that version: it
becomes what the address serves, the version it replaced becomes Previous, and the expiry clock
restarts as it does for any deploy. It is offered on a draft and on a previous version, not on the
published one and not on one that is no longer available.

Above the table a line says how many versions are kept: "Besides the published one, the newest 5 versions
are kept." on a default instance, or "Only the published version is kept on this instance, so there is no
older one to go back to." where the operator keeps none. Beyond that count the files of the oldest go
a grace period later, and the row stays behind saying **No longer available**, which is history
rather than an error. Such a version can be neither previewed nor published.

**Comments** is the last section of the page, and it is everyone's: anyone who can see the drop reads
the thread and can add to it, and what you write is visible to all of them. Comments are listed
oldest first, each with its author's name or address and how long ago it was written, with a **Load
more** button when there are more than one page of them. With none it says "Nobody has commented
yet."

The box is labelled **Add a comment** and **Post** sends it. The limit is a number of bytes and not
of characters, so a Norwegian or Japanese comment reaches it sooner than an English one of the same
length. 4096 is the default; your instance may set another. Go over it and **Post** is unavailable,
with the sentence "Too long, at most 4096 bytes". The count is taken after surrounding space is
trimmed, which is what the server stores. A
comment is plain text and nothing interprets it: line breaks and tabs are kept, and other characters
that do nothing a reader can see are refused.

**Delete** appears only on a comment you wrote; an admin sees it on every comment anywhere. The
drop's owner and its editors resolve change requests but cannot delete other people's comments.
Deleting a comment also deletes the replies under it. That is the same rule the server applies, so a Delete on screen is
never one that would be refused. A deleted comment is gone rather than hidden.

When your instance lets drops accept uploads, the owner, an editor and an admin also see an
**Uploaded assets** row under Data on the page: the assets the drop's visitors uploaded through its
page, with how much room they take against the drop's cap and how large one asset may be. Each row
names the asset, who uploaded it, its size and when, with **Open**, which opens it on the drop's own
address, and **Delete**, which asks first in a dialog named "Delete `<name>`". A deleted asset frees
its room at once, and the drop's pages find it gone. Assets belong to the drop: a new version keeps
them, and they go when the drop does.

### Company data

A drop can show the company's own data, read through a connector source an admin set up. Its
**Settings** then have a **Data** section: each query of the published version with its source, its
state, its cache time, what it **Runs under** (the person or everyone-grant it was published under,
or the source's whole role for an admin's deploy) and its runs and errors over the last seven days.
A query serves visitors as soon as it is published. An admin can deny one, and a denied query shows
the admin's reason. A **Blocked** query stopped because an admin changed the access it runs under,
and says why; it comes back when that access covers it again, or when someone it does cover
publishes it again. People opening the drop see only that the data is blocked, and you are told in
the bell.

### Comments, resolving and notifications

A comment is either ordinary conversation (praise, a question) or a **change request**: something to
fix. The change-request icon (a speech bubble with plus and minus) in the comment box's corner makes the comment you are writing a change request, and
it shows a "Change request" tag; you choose when you write it, and it cannot be changed later. Only a
change request can be **resolved**, with the check at its top right, by the person who wrote it, the
drop's owner, an editor or an admin. A resolved comment folds to one line, "Resolved by" and a name, and a
click opens it again; the same check reopens it. The cards and rows of drops you own or edit count the
change requests still open: "2 unresolved". Ordinary comments never count.

To **mention** someone, type `@` in a comment or reply box and start typing a name or an email: a
short list shows the people who can open the drop. Use the arrow keys and Enter (or Tab), or click, to
pick one, and `@Kari Nordmann` goes into the text. Esc closes the list. The name is picked out in the
posted comment, and the person is told in their bell. You can only mention people who can already
open the drop; mentioning someone never shares it with them. If you delete the name before posting,
they are not mentioned.

The **bell** at the top right of the page, just left of **Connect an agent**, has a red dot while something is new for you: a
comment on a drop you own or edit, a reply in a thread you wrote in or on a drop you own, a comment
that mentions you, or your comment resolved or reopened. A comment that mentions you is one line,
"mentioned you", even when it is also a comment or reply you would have been told about. Several comments from one person on one drop within ten minutes are one line. Choosing a
line opens the drop at that comment; **Mark all read** clears the dot. You are never told about what
you did yourself, or what your own agent did for you.

If you have connected an agent (Connect an agent, below), it can read a drop's unresolved comments,
reply to them and resolve them over MCP, as you. Ask it to "fix the comments on" and the drop's name.
On drops you own or edit, while comments are unresolved, the comments show a hint until your agent has
read comments once; you can dismiss it.

### Comments on a spot of the page

A comment can point at one thing on the website. Press the **pin icon** in the comment box's corner,
or **M**, and the website gets a crosshair and an outline around whatever is under the pointer;
nothing on it can be clicked meanwhile. Click the thing you mean: it stays outlined in green, and the
comment box shows it as a chip in its corner, where the pin icon was, and takes the focus. Write the comment and **Post**. A
numbered pin marks the spot, and the comment shows the same number as a chip. The chip's **×** drops
the spot and brings the pin icon back; **M** picks another spot straight away. **Esc** stops picking, then drops the spot, and
only then closes the viewer.

Clicking a pin opens its comment in the panel; clicking a comment's chip scrolls the website to its
pin, and goes to the right page first when the drop has several. Pins of resolved comments are hidden
until you open the comment. After a new version goes live, each pin finds its element again. When the
element is gone, the comment says "Its spot is no longer on the page." Comments on the page work on the
published version, not while you preview another one. In a browser that does not tell the drop it is shown
in the viewer, the pin icon stays greyed out and says the drop can't take comments on the page;
ordinary comments still work.

### Tokens

**Tokens** in the account menu opens **Personal access tokens**: "A token lets a script or an agent
deploy as you. Send it as `Authorization: Bearer`. Tokens always expire and can be revoked here."

Create one with a **Name** (something like `ci`, `laptop`, `claude`) and an **Expires in** choice,
then **Create token**. The choices are the instance's: the list is clipped to what the instance will
actually honour, because a longer lifetime is capped silently rather than refused, and the instance's
own default is always among them. Most instances offer whole days, but a lifetime can be shorter than
a day, in which case it is named in hours.

The new token appears in a green panel: **"Your new token, shown once. Copy it now."**, the plaintext
itself, **Copy token**, **Done**, and the expiry the server actually granted, which is what to trust
if you asked for longer than the instance allows. There is no second chance to read it. That is the
server's behaviour, not a limitation of this page: only a hash of the token is stored.

The table below lists **Name**, **Token**, **Created**, **Last used**, **Expires** and **Revoke**.
The Token column shows `odp_` and the first eight characters, which is how the token appears in a log
or a CI variable: enough to recognise, not enough to use. Last used reads "Never used" until it has
been, and is updated at most once a minute. The Expires column uses the same icons and thresholds as
a drop's expiry, so a credential that stopped working last month does not read like one that is still
live.

**Revoke** asks first, in a dialog headed "Revoke `<name>`" with "Anything using this token stops
working at once. This cannot be undone.", and the confirming button names the token again.

A token can do almost everything you can: deploy, redeploy, change retention, delete, read any
drop's metadata, and open a drop. It cannot create or revoke tokens; that needs a session.

An app you signed in from with **Connect an agent**, below, is listed here too, under its own name.
Its Token column reads "Signed in from the app" and its Expires column "Renews until" a date: the
app replaces its own token every hour, and the date is when the sign-in ends however often it does.
Revoking it signs the app out at once, with "`<app>` is signed out at once and has to sign in again
to use dropshelf."

### Connect an agent

**Connect an agent** in the account menu, also linked from the Tokens page, has everything needed to
use dropshelf from Claude Code or Codex, with this instance's address already filled in. Pick the
client from the tabs at the top: **Claude Code**, **Codex app**, **Codex CLI** or **Other clients**.

For Claude Code, in a terminal or the Code tab of the Claude desktop app, it is two commands, each
with a copy button:

```
claude mcp add --transport http -s user dropshelf https://drop.example.com/mcp
claude mcp login dropshelf
```

The second opens a browser on dropshelf's own page: "Allow Claude Code to use dropshelf as you?",
naming your address and what the app will be able to do, with **Approve** and **Cancel**. If you are
not signed in to dropshelf, you sign in first and come back to the same page. Approve, close the tab,
and ask Claude to deploy something. `-s user` makes dropshelf available in every project rather than
only in the folder the command ran in.

For Codex the steps are the same in spirit: `codex mcp add dropshelf --url ...` and then
`codex mcp login dropshelf` from a terminal, or **Settings**, **MCP servers**, **Add server** and
**Authenticate** in the Codex app.

You stay signed in as long as you use the app at least once a month, up to the instance's longest
token lifetime. When a sign-in ends, because you revoked it, an admin disabled your account or it
went unused, the two clients behave differently: Claude Code shows "Needs authentication" in `/mcp`,
and choosing it signs you in again; Codex shows dropshelf with no tools and does not ask, so run
`codex mcp login dropshelf` again.

If your instance does not offer sign-in for apps, the page says so and shows each client's setup with
a personal access token instead. A token is also what scripts, CI and any other client use: point it
at `/mcp` on the dashboard's address and send the token as `Authorization: Bearer`. The agent guide
at `/docs/agents.md` has the details under "Connect over MCP".

## Your profile

**Profile** in the account menu opens your own page. Every member has one, and any member may read
any other's, so what you put there is for the whole instance. Getting to somebody else's is thin in
this version: an admin looking at all drops reaches an owner's page from their address in the
**Owner** column, which is a link, and otherwise the only page linked from anywhere is your own.

The page leads with the member's picture, name and address, and on somebody else's page their bio is
under those and nothing on it can be changed. On your own page the bio is in the form below instead,
with the two things that are yours to change.

**Bio** is a box with **Save bio** under it, and a line counting what you have typed, "0 of 1024
bytes. Accented and non-Latin letters take more than one byte each." As with a comment, the limit is
in bytes rather than characters and the count is taken after surrounding space is trimmed, 1024 is
the default and your instance may set another, and going over turns the line red and takes **Save
bio** away until you are back under it. A saved bio is shown as text on your page to anyone who
opens it.

**Upload a picture** is a file chooser, and under it the rule: "PNG, JPEG or WebP, up to 2 MB." Those
are the instance's own numbers, read from the server rather than written into this page. Three things
are worth knowing about it. The type is decided by what is actually in the file and not by its name
or by what your browser declares, so a renamed file is refused with a message saying what the bytes
look like. An SVG is refused whatever it is called, deliberately, because an SVG can carry a script.
And a picture is one file per member: uploading again replaces the one before it, everywhere it is
shown, with no trace of the old one. While the upload is in flight the chooser is unavailable and the
page says "Uploading your picture". **Remove picture** appears once you have uploaded one, and takes
you back to whatever your identity provider supplies, or to your initials if it supplies nothing;
there is no button to remove the identity provider's own picture, because it is not this instance's
to remove.

Under those is **Drops**, that member's drops in the same table as everywhere else, with a **Search
drops** box of its own. What it shows is what **you** may see, not what its owner sees: their public
drops and the restricted ones shared with you, never their other restricted ones, unless you are an admin,
who sees every drop on the instance. So a member with drops you cannot open reads as "This member has
no drops you can see.", which is the sentence for both a member with nothing and a member with
nothing for you.

**Your bookmarks** follows, on your own page and nowhere else. A bookmark is private: it is listed by
asking the server for your own bookmarks, a request that carries no member id at all, so there is no
way for anyone to ask for somebody else's. With none it says "You have not bookmarked anything yet."
The list holds only drops you can still open, so a drop that has been deleted, has expired, or whose
owner has restricted without you simply falls out of it rather than sitting there as a name you can do
nothing with. Nothing announces it. A drop whose owner shares it with you again is back in the list
next time you open it, because the bookmark was never removed, only left out; a drop that was deleted
does not come back, since its rows go when the server purges it.

An address that is not a member's answers "There is no member with that id."

## Keyboard and screen readers

Every control is reachable and operable from the keyboard, the drop zone included. Every dialog traps
focus while it is open, closes on Escape or a click outside, and hands focus back to whatever opened
it; where that thing has gone, which is what a delete leaves behind, focus goes to the heading of the
list you were working in. Every live region, the availability note, the phase name, the fresh
plaintext, is in the page before its text changes, so the change is announced rather than missed.

## If you are an admin

Admins see two extra things in the header: an **Admin** link, which opens the admin panel, and the
**Show all drops** switch beside it. Who is an admin is decided by the instance's configuration and
nothing else, so there is no button anywhere that makes somebody one or stops them being one. A
member who is not an admin and types a panel address is shown the ordinary "Nothing here" page, and
the server refuses them the panel's requests either way.

**Show all drops** is the shortcut it has always been. Turning it on adds everyone's drops to the
list and an **Owner** column, and lets you Update, change Retention for and Delete any of them.
**Disable user** appears beside an owner's email in that column, on everyone's rows but your own.
That list cannot say whether an account is already disabled, because a drop row carries only its
owner's id, email and name, and disabling a disabled account changes nothing; the panel's Users
screen is where the state is shown.

The panel has three screens, **Users**, **Drops** and **Settings**, and a fourth, **Connectors**,
where the instance has connectors on, with links between them above the heading. Every change made on them is written to the instance's log as an event line naming
you, which is how an operator answers "who did this" later.

### Users

Every member of the instance, one row each, with the columns **Email**, **Name**, **Drops**, **Live
bytes**, **Last login** and **State**. An admin carries an **Admin** badge beside their name. State
reads **Active** or **Disabled**. Live bytes is the size of the versions currently serving across
that member's drops; kept versions and drafts are not in it.

Two actions sit on each row.

- **Disable**, or **Enable** on a disabled member. Neither is offered on your own row, because the
  server refuses an admin disabling their own account. Disable opens a dialog headed "Disable
  `<email>`" that says what happens: "They are signed out of the dashboard and of every drop within
  thirty seconds. Their drops stay up. An admin can re-enable them from Admin, under Users." The
  thirty seconds is the server's own bound: each replica trusts a user row it has read for that long,
  on the dashboard and on drop hosts alike, so the change is immediate on the replica that handles it
  and takes up to that long on the others. **Enable** acts at once, with no dialog, and the line
  under the heading says so. The last enabled admin cannot be disabled, by you or by anyone: the
  server answers "Another admin must be enabled before this one is disabled." and the member stays
  as they were.
- **Transfer all**, on a member who owns any drops, opens "Transfer all drops of `<email>`" with an
  **Email of the new owner** field. Every live drop the member owns moves to that person, address,
  versions and all, whatever the new owner's own limits. This is the offboarding step: disable the
  person, then give their drops to whoever looks after them now. A transfer that stops partway has
  moved the drops before it, and running it again finishes the job.

### Drops

Every live drop on the instance, with four filters above the table: **Expiring** (within 7 or 30
days), **Size** (larger than 10MB, 100MB or 1GB), **Owner**, which takes an email address, and a
**Search drops** box that matches names. The columns are **Drop**, with the same **Details** link
the drops list has, **Owner**, which links to that member's profile, **Visibility**, **Retention**,
**Expiry** and **Live bytes**. An owner address that is nobody's says "No member has that address."
rather than listing everything.

Each row offers **Transfer**, **Retention** and **Delete**. Transfer opens "Transfer `<slug>`" and
gives that one drop to the member with the address you type, as it is and whatever their own limits;
the previous owner can no longer change it. Retention and Delete are the dialogs the drops list uses,
and they do the same thing here.

### Settings

What the instance runs with, read-only, as the replica that answered runs it: the **Version**, when
the **Reaper last ran** on that replica, and the effective **Configuration** as YAML with every secret
redacted by the server, with a **Copy configuration** button. Behind a load balancer the next read
may come from another replica, which has its own reaper clock, so a reaper time that jumps between
reads is two replicas and not a fault.

### Connectors

Where the company's databases are connected, who may read what, and what drops ask them. Three tabs,
each at its own address, in the order of the work.

**Sources** lists each connected database with how many grants it has, how many drops read it, how
many queries wait for you and how many runs failed today; each count is a link to where it is acted
on. **Add source**, or a source's name, opens it in a window over the page: **Connection** (the
driver's fields and the credential), **Test connection**, which signs in with the fields as typed,
before you save or after a change, and **Limits**, the cache times and run limits every query on the
source keeps to. The credential is written once and never shown again: afterwards the field says
**Set**, with **Replace**. One **Save** at the foot saves Connection and Limits together, and
**Delete source…** asks inside the window; a source that kept versions of drops still read cannot be
deleted, and the window lists those drops. A new source can be used by admins only, until it has a
grant.

**Grants** says who may use a source and what each may read. A grant is for one person or
**Everyone**, on one source, with what they may read (**Everything** the source's login can read, or
the schemas and tables you tick), its rules and an optional note for other admins. A query under a
grant runs as soon as it is published. **Restricted and private drops only** keeps a grant's data off
public drops. Before you save,
the window says what saving changes ("Saving blocks 3 queries in 2 drops."), since queries a grant no
longer covers are blocked at once. Changing who a grant is for moves it to that grantee,
with the queries published under it. Two admins editing one source's grants at once cannot overwrite
each other: the second is asked to reload.

**Queries** lists every query of every drop, with what each runs under and its last seven days,
blocked ones first. A query opens in a window with its SQL, its numbers, the reason it is blocked if it is, and a note of your own, which
only admins see. **Deny…** there stops the query everywhere, with a reason its drop's owner and
editors see, and **Approve** lets a denied query run again. A blocked query comes back when its
grant covers it again; a denied one stays off until an admin approves it.

### What does not apply to you

An admin is not held to the drop cap or to the storage quota, for their own uploads and for what
they do to other people's drops: publishing a version of someone else's drop, or moving drops to a
member, is not refused for that member's limits either.

## Limits you may meet

The instance caps the compressed upload, the file count, the per-file size and the total unpacked
size. The defaults are 100 MiB compressed, 5,000 files, 25 MiB per file and 500 MiB unpacked; your
instance may set others, and the message names the limit that was hit.

The form checks what it can before it starts zipping, so you are not left waiting for a refusal. For
a folder that is the file count, the per-file size and the total, all of which it can measure. For a
zip it is the compressed size alone, because what is inside is unknown until the server opens it. The
server is the authority either way, and its refusal is a message on this screen.

Two more limits are shown on no screen of yours. The first: an instance can cap how many live drops
one person may own, 100 by default. Nothing warns you as you approach it, so the way you find out is
a deploy refused with 403 once you are at it. Deleting a drop frees a slot at once. Admins are
exempt.

The second: the instance may cap the storage your live drops take together. Only what is live
counts: the version each of your drops is serving, plus an upload to one of your drops that is still
running, yours or an editor's, which holds its size until it finishes. An editor's upload to your
drop counts against your quota, not theirs, and is refused with the same sentence when your quota is
full. Kept versions and drafts are not counted, so keeping history costs you nothing, and redeploying a drop does not
count the version it replaces. An upload that would take you past the quota is refused with 403
before anything is unpacked, and the deploy card gives the server's sentence, which names both
numbers: "Your storage quota is 5368709120 bytes and 5100000000 are in use. Delete a drop or shrink
this one before uploading more." **Publish** on a draft or an older version is checked the same
way, because it makes bytes live that were not counted before. Deleting a drop frees its room at
once, and so does making a smaller version live. Admins are exempt from this one as well.
