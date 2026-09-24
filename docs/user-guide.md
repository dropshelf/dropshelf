# Using dropshelf

This is the guide for the dashboard: signing in, publishing a folder, naming it, choosing how long it
lives, and the handful of things that can go differently. Every button and every message quoted here
is the text the screen actually shows.

If you are an agent or a script rather than a person, read `/docs/agents.md` on your instance
instead, or the OpenAPI document at `/openapi.json`.

## Signing in

Open the instance address, for example `https://drop.example.com`. If you have no session you get a
short page headed **dropshelf** with the line "Sign in to deploy and manage sites." and a **Sign in**
button, which sends you to your organisation's identity provider and back.

Once you are in, the header carries the product name, your name or email with your picture, and an
**Account menu** holding **Profile**, **Tokens**, **Documentation** and **Sign out**. The picture is
the one you uploaded if you have, and your identity provider's if you have not; with neither, the
header shows the first two letters of your name or address instead.

Two things you may see instead:

- **A banner across the top** reading "Open access: this instance has no sign-in. Anyone who can
  reach it is an admin here, and every site is open to them." That instance is configured with no
  identity provider, so everything you do is done as one shared local account and every site is
  readable by anyone who can reach the service. It is meant for a laptop or a trusted network. The
  account menu there holds **Profile**, **Tokens** and **Documentation** and no **Sign out**, because
  there is nothing to sign out of: there is no session to end, and pressing it would return you to
  the same page as the same shared account.
- **A page saying your account could not be loaded,** with a **Try again** button. That is the
  server failing to answer, not a rejected sign-in. If the answer says the credential could not be
  checked, the session is fine and retrying in a moment is the right move.

Opening a site, as opposed to the dashboard, also needs a sign-in. The first time you follow a link
to `something.drop.example.com` the server sends you through the identity provider and back to that
address. One known limitation, and it has no workaround in this version: a site embedded in an iframe
on a different domain, in Confluence or Slack for instance, cannot log in inside the frame. The
visitor cookie is `SameSite=Lax`, which browsers do not send with a cross-site frame request, so the
frame is answered with the login redirect however many times you have opened the site in its own tab.
Link to the site instead of embedding it.

## Publishing a folder

The large dashed target says **"Drag a folder or .zip here, or click to choose a folder"**, with
"A build output folder with index.html at the top, or a zip of one." underneath it. It is a button:
you can drag onto it, click it to open the folder picker, or reach it with the keyboard and press
Enter or Space. Below it, "Or **choose files or a .zip**" opens the plain file picker, which is the
easier route in browsers where the folder picker is awkward.

What to drop is the *contents* of your build output, with `index.html` at the top level. That is what
makes the site's root address serve your page: the server resolves `/` to `index.html`, so a folder
whose `index.html` sits one directory down publishes fine but its root answers 404.

Three things are dropped for you and never uploaded: `.DS_Store`, `Thumbs.db`, and anything under a
path segment called `.git` or `node_modules`. A drop that consists of nothing else arrives empty,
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

> There is no index.html at the top level, so the site's root will answer 404. Pages under other
> paths still work.

Drop a zip with the same problem and nothing warns you. The server does notice, and records the
warning in the deploy's manifest, but v0 has no API field carrying it, so no screen can show it.
The deploy succeeds either way; the site's root address is what answers 404. Surfacing the server's
own manifest warnings is planned alongside the per-site config file, which is not scheduled yet.

### Choosing a name

Leave the **Site name** field empty and the server generates one, in the shape `adjective-noun-NN`.
The hint under the field says exactly that: "Leave this empty and the server picks a name."

Type a name and the field checks it as you type, settling for a moment before it asks the server, so
the answer is about the name you have finished typing. Under the field you will see one of:

| What it says | What it means |
| --- | --- |
| Checking that name | The request is in flight. |
| Available | Free right now. |
| Already in use by another site. | Another live site holds it. |
| This name is reserved on this instance. | The name is on the instance's reserved list, which covers authentication-flavoured and brand-adjacent names. |
| This name is not valid. | The server rejected the shape. |
| Use 1 to 53 lowercase letters, digits and hyphens, with no hyphen at either end and no double hyphen. | The field itself can see the name breaks the rule, so it says the rule. |
| That name could not be checked, so the server may still refuse it. | The availability request failed. Deploy is not blocked: the server decides in the end. |

If the name is taken, the form offers up to three free ones under it, each your name with a number on
the end. Click one to take it. A reserved or invalid name gets none, because a number on the end does
not make a reserved word free.

The name becomes the whole hostname, `<name>.drop.example.com`, which the field shows the domain part
of beside it. It can be changed later, from the site's own page. A name freed by a delete, a rename or
an expiry is immediately available to anyone.

### Choosing how long it lives

The fieldset is **"Keep the site for"**, and its chips are the instance's own presets, by default
**1 day**, **7 days**, **30 days** and **90 days**, plus **Custom** and, where the instance allows
it, **Pinned**. Each chip is a real radio button, so arrow keys move between them.

- **A preset or Custom** sets a number of days. Choosing **Custom** opens a **Days** field bounded by
  the instance maximum, with "1 to 365, the most this instance allows" beside it (365 is the
  default; your instance may say something else). A number above the ceiling is clamped to it as you
  type, so the field always shows what will actually be sent.
- **Pinned** means the site never expires. It has to be pinned deliberately; nothing pins itself.

Below the chips a line previews the outcome: "Expires 15 Sep 2026, 10:04" for a dated policy, or
"Never expires while pinned".

### Who can see it, and publishing later

Below the retention chips is a **Visibility** selector with three values:

| What it says | Who can open the site |
| --- | --- |
| Public: every member can open it | Anyone signed in to this instance. This is the default, and what a new site gets if you do not touch the selector. |
| Restricted: only people you add | You, admins, and the addresses you invite from the site's own page. The site does not have to be published first: a site whose only upload is a draft has a page like any other, and can be shared from it. |
| Private: only you and admins | You and admins, nobody else. |

To anyone else the site is absent from their list, and the address tells them plainly that the site
exists, that it is not shared with them, and the name of its owner, so they know who to ask for
access. That is what any member could establish anyway: the name is taken, and the availability check
tells them so if they type it. The page carries the owner's name and nothing else about them, no
email address.

Nobody reaches that page without signing in first. Opening a site's address asks you to sign in
before the server has even looked the name up, so a passer-by with no account is sent to the sign-in
page rather than to anything that could tell them whether the name is in use.

Under that is a checkbox, ticked by default: **"Publish now. Unticked, this upload is kept as a draft
you can preview and publish from the site page."** Unticked, the upload runs to the end and then
stops short of going live, so visitors keep seeing whatever was serving before. On a site whose only
upload is a draft there is nothing to keep serving, and the address answers a 404 headed **"This site
is not published yet"**, which says the site has a version uploaded as a draft and nothing published,
and that its owner chooses which version is live from the dashboard. That is a different page from
the **Publishing** holding page a first deploy shows while it is still going live, because a draft is
not on its way anywhere and reloading will not change it. You publish the draft yourself, from the
site page described below.

The update page does not ask about visibility, because visibility belongs to the site rather than to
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
**Publish it from the site page**, next to **Deploy another**.

### When it does not go to plan

**A deploy that failed** gives a red card headed **"The deploy failed"** (or **"The update failed"**
on the update page) with the server's own sentence for why: a limit that was exceeded, a zip that
could not be read, a name that was taken. **Try again** keeps your files, because the likeliest
causes are answered by changing something in the same form rather than by dropping the folder again.
If you were updating a site that was already live, the card also says "The site is still serving its
previous version:" and links to it, because a failed redeploy changes nothing.

**An upload whose answer never arrived** gives an amber card headed **"It is not known whether the
upload arrived"**. The server takes an upload and starts publishing before your browser has read its
answer, so when that answer is lost, to a dropped connection or to Cancel after the last byte has
gone, nobody on this side can tell you whether a deploy exists. The card says what went out, why the
answer was lost, and what asking about the name found, and it is careful about that last part: a site
of that name that belongs to somebody else settles that nothing of yours is published under it, and
nothing more, because a name that was yours and then freed can be taken by anybody; and no site of
that name may only mean the server is still reading your archive, because it records the site after
it has taken the whole thing. If the server did answer, and only its answer was unreadable, the card
is headed **"Still publishing"** instead and names the site it created, because a 202 is written only
once the deploy exists.

There is one combination where that answer does settle something, and the card says so: an answer
that was read, and then no site of that name. The site is committed before the answer is written, so
one of that name existed and has since gone, most likely to a first deploy that failed, which frees
its name at once. That card is headed **"The site this upload created is gone"** rather than "Still
publishing", and it does not claim to know which of the two ways it went.

**Check again** asks about the name again and sends nothing. **Try again** is offered wherever the
name is fixed, which is an update or a deploy that asked for a name, and it puts your files back in
the form with that name still in it: sending them again then either publishes the one site of that
name or is refused as a conflict, so it cannot leave you with two sites. A deploy that asked for no
name is the one case with no **Try again** at all, because a second attempt would ask for a second
generated name; look for it in **Your sites** below, newest first. If the name turns out to belong to
somebody else's site, the card says so, and the name field is what to change.

**A deploy the page stopped being able to follow** gives an amber card headed **"Still publishing"**:

> The server accepted this deploy and owns it from here. This page stopped being able to read how it
> is getting on: ...

This is not a failure. The server has the deploy and will finish it. The card names the deploy id
and the site so you can go and look, and offers **Check again**, which asks about that same deploy
rather than uploading anything again, and **Start over**. Two things are worth knowing. The deploy id
lives only on that page, so closing the tab loses it, and how much that costs depends on what becomes
of the site. For a deploy of a site that is still there the id is a convenience: the site's own page
lists every version of that site, an uploading one and a failed one with its reason among them. The
case where the id is the only handle left is a first deploy that fails, because a failed first deploy
takes its site with it. The name is freed the moment the deploy fails, so the site's page then reads
exactly like a name nobody has used, and nothing on any screen names that deploy any more. **Check
again** still answers for it while its rows last, which is until the server purges the deleted site.
And if the reason the page cannot read the deploy is that the server answered 404 for that id,
**Check again** will answer 404 again.

## Your sites

Below the drop zone is a table headed **Your sites**, with a **Search sites** box that filters by
name, and a **Load more** button when there are more rows than one page. The columns are **Site**,
**Size**, **Files**, **Expiry**, **Last deploy**, **Reactions** and the actions. The Reactions cell
holds the like and bookmark toggles described under the site page below, on every row you can see
rather than on your own alone.

With nothing to show it says "No sites yet. A drop site is a folder of static files served at its own
address for as long as you keep it. Drop one above to start.", or "No sites match that name." when a
search filtered everything out.

**A site with no deploy serving** shows "No deploy serving yet" in the Files column and leaves Size
and Last deploy blank. Two different states look like that, a first deploy still running and a first
deploy that failed, and nothing in the row can tell them apart, so the row says only what it knows.

### The expiry column

Colour is never the only signal here. Each level has its own icon and its own sentence:

| Icon | Level | What it says | When |
| --- | --- | --- | --- |
| ○ | Pinned, grey | Pinned | The site has no expiry. |
| ● | Green | Expires in 6 days | More than the warning thresholds away. |
| ▲ | Amber | Expires in 40 hours | Under 48 hours left, or under half the retention period. |
| ■ | Red | Expires in 8 hours | Under 24 hours left. Under a minute it reads "Expires within a minute". |
| ✕ | Red | Expired | The window has closed. |

### What you can do to a site

**Update**, **Retention** and **Delete** appear on your own rows, and on every row if you are an
admin. Each one names its site to a screen reader, so a column of ten buttons called Delete is not
ten identical announcements.

**Update** opens a page headed "Update `<name>`" with the drop zone bound to that site. The name is
fixed and the retention policy is not asked for again. The page says what that means before you
start: "Retention stays unchanged and the expiry clock restarts from this deploy. The current
version keeps serving until the new one is live." So a 7-day site redeployed today expires seven days
from today, not from when it was first created. If the site has nothing serving yet, the second
sentence reads "No deploy is serving yet, so the address shows a holding page until this one is
live." instead. **Back to your sites** returns you to the list.

**Retention** opens a dialog headed "Retention for `<name>`" with the same selector as the deploy
form and the note "The expiry is counted from when you save this change." That is what the preview
counts from and what the server does, so the date you see is the date you get. A site deployed five
days ago and changed to 7 days expires seven days from the change, not two days from now. That rule
is also what keeps shortening a window from expiring a site behind your back: 1 day on a site
deployed last week means a day from now, not a day from last week.

**Save** applies it, and the dialog stays up with Save disabled until the list behind it has been
refreshed, so you are never returned to a row still showing the old value. Changing retention changes
retention and nothing else: it is safe to send while a deploy of the same site is running, and if
that deploy goes live during the request the answer simply describes the site with its new deploy.
On an instance running Postgres there is one narrow exception worth knowing: a retention change that
commits at the exact moment a deploy of the same site publishes can be overwritten by that deploy,
leaving the old window in place. It cannot affect what the site serves, and sending the change again
fixes it.

**Delete** opens a dialog headed "Delete `<name>`" with "This cannot be undone." and the consequence
in full: "`<host>` will stop working within a minute, and the name becomes available to anyone." The
confirming button repeats the name, **Delete `<name>`**, so it cannot be pressed by muscle memory
from another row. A delete is refused with a message in the dialog while a deploy of that site is
still running.

What a visitor sees after a delete: for a short window the address answers a page headed **"This site
was deleted"** naming the date, and once the server has purged the row, which is a few seconds later
plus however long until the next reaper pass, the generic **"No site at this address"** page. Both
are 404s, and neither reloads itself.

### The site page

Every row carries a **Details** link beside the address, and it opens that site's own page: the
address, who owns it, the expiry and when it last published, and below that the versions and the
comments. Anyone who can see the site can open the page. Rename, visibility and the version actions
appear only if the site is yours or you are an admin, which is the same split the server makes: it
refuses those actions to everyone else, so offering them would be offering something that cannot
work. **Rename** and **Upload a new version** sit under the heading, the second going to the same
update page the list's **Update** button opens. **Back to your sites** returns you to the list.

A site you may not see reads the same as one that is not there: "There is no site called `<name>`
that you can see. It may have been deleted, expired, renamed or made private." The page names all
four, because the server does not tell it which of them happened.

**Like** and **Bookmark** sit on that page under the site's name and owner, and in the Reactions cell
of every row of the sites list as well. Both
are toggles, and neither is a manager's: anyone who can see the site can press them. **Like** carries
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
moves to the new name's address, because the old one no longer names a site.

**Who can see it** is the same three choices the deploy form offers, worded for a site that already
exists, and changing the selector saves at once. Choose **Restricted** and an **Invite by email**
field appears with **Add viewer**, and under it the addresses already invited. With nobody invited
the list reads "Nobody has been invited yet, so only you and admins can open it." An invitee who has
never signed in to this instance is listed with "(has not signed in yet)": the invitation is by
address, and it takes effect at that person's first sign-in, not before. **Remove** beside an address
withdraws it. A site shared this way does not appear in an invitee's own list of sites yet, so send
them its address, which is how they open it.

**Versions** is a table of every deploy of the site, newest first, with the columns **Version**,
**Uploaded**, **By**, **Source**, **Size** and **State**. Version is the number this site gave that
upload, `v1` for its first and one more for each after it, and it is the name the version goes by
everywhere else on the page, in its preview address and in the labels a screen reader reads out.
A number is never reused, so a failed upload keeps its own and the table shows it alongside the ones
that worked. Uploaded is relative ("4 hours ago"), By is the address that sent it, Source is
**Dashboard** or **API**, Size is the file count and the total bytes, and State is one of Live,
Draft, Previous, Uploading, Failed, or **No longer available** for a version whose files the
instance has since deleted. A failed version says why after the word.

Two actions sit on the rows. **Preview** opens that version at an address of its own in a new tab,
`v7--blog.drop.example.com` for v7 of a site called blog. You can click around it there and
every link stays on that version. The site's own address is not touched by any of it: it goes on
serving the live version, to you as much as to everyone else, so there is nothing to switch off when
you have finished looking and no way to leave yourself on an old version by accident. Only you and
other people who manage the site can open a preview address; anyone else is given the same answer
they would get for a name nobody has taken, or, on a site they may not see at all, the same refusal
the site's own address gives them. **Make live** publishes that version: it
becomes what the address serves, the version it replaced becomes Previous, and the expiry clock
restarts as it does for any deploy. It is offered on a draft and on a previous version, not on the
live one and not on one that is no longer available.

Above the table a line says how many versions are kept: "Besides the live one, the newest 5 versions
are kept." on a default instance, or "Only the live version is kept on this instance, so there is no
older one to go back to." where the operator keeps none. Beyond that count the files of the oldest go
a grace period later, and the row stays behind saying **No longer available**, which is history
rather than an error. Such a version can be neither previewed nor made live.

**Comments** is the last section of the page, and it is everyone's: anyone who can see the site reads
the thread and can add to it, and what you write is visible to all of them. Comments are listed
oldest first, each with its author's name or address and how long ago it was written, with a **Load
more** button when there are more than one page of them. With none it says "Nobody has commented
yet."

The box is labelled **Add a comment** and **Post** sends it. Under the box a line counts what you
have typed, "128 of 4096 bytes. Accented and non-Latin letters take more than one byte each.",
because the limit is a number of bytes and not of characters: a Norwegian or Japanese comment reaches
it sooner than an English one of the same length. The count is taken after surrounding space is
trimmed, which is what the server stores, and 4096 is the default; your instance may set another. Go
over it and the line turns red, **Post** is unavailable, and a sentence says by how many bytes. A
comment is plain text and nothing interprets it: line breaks and tabs are kept, and other characters
that do nothing a reader can see are refused.

**Delete** appears on a comment you wrote, and on every comment under a site of yours; an admin sees
it on every comment anywhere. That is the same rule the server applies, so a Delete on screen is
never one that would be refused. A deleted comment is gone rather than hidden.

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
a site's expiry, so a credential that stopped working last month does not read like one that is still
live.

**Revoke** asks first, in a dialog headed "Revoke `<name>`" with "Anything using this token stops
working at once. This cannot be undone.", and the confirming button names the token again.

A token can do almost everything you can: deploy, redeploy, change retention, delete, read any
site's metadata, and open a site. It cannot create or revoke tokens; that needs a session.

## Your profile

**Profile** in the account menu opens your own page. Every member has one, and any member may read
any other's, so what you put there is for the whole instance. Getting to somebody else's is thin in
this version: an admin looking at all sites reaches an owner's page from their address in the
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

Under those is **Sites**, that member's sites in the same table as everywhere else, with a **Search
sites** box of its own. What it shows is what **you** may see, not what its owner sees: their public
sites and the restricted ones you were invited to, never their private ones, unless you are an admin,
who sees every site on the instance. So a member with sites you cannot open reads as "This member has
no sites you can see.", which is the sentence for both a member with nothing and a member with
nothing for you.

**Your bookmarks** follows, on your own page and nowhere else. A bookmark is private: it is listed by
asking the server for your own bookmarks, a request that carries no member id at all, so there is no
way for anyone to ask for somebody else's. With none it says "You have not bookmarked anything yet."
The list holds only sites you can still open, so a site that has been deleted, has expired, or whose
owner has made it private simply drops out of it rather than sitting there as a name you can do
nothing with. Nothing announces it. A site whose owner shares it with you again is back in the list
next time you open it, because the bookmark was never removed, only left out; a site that was deleted
does not come back, since its rows go when the server purges it.

An address that is not a member's answers "There is no member with that id."

## Keyboard and screen readers

Every control is reachable and operable from the keyboard, the drop zone included. Every dialog traps
focus while it is open, closes on Escape or a click outside, and hands focus back to whatever opened
it; where that thing has gone, which is what a delete leaves behind, focus goes to the heading of the
list you were working in. Every live region, the availability note, the phase name, the fresh
plaintext, is in the page before its text changes, so the change is announced rather than missed.

## If you are an admin

Admins see one extra control and one extra action.

**Show all sites** is a switch in the header. Turning it on adds everyone's sites to the list and an
**Owner** column, and lets you Update, change Retention for and Delete any of them.

**Disable user** appears beside an owner's email in that column, on everyone's rows but your own,
because the server refuses to let an admin disable their own account. The dialog is headed "Disable
`<email>`" and says what happens: "They are signed out of the dashboard within thirty seconds, and a
site cookie already in their browser keeps working until it is renewed, within half the session
lifetime. Their sites stay up. An admin can re-enable them from the API." The thirty seconds is the
control plane's own bound: each replica trusts a user row it has read for that long, so the change is
immediate on the replica that handles it and takes up to that long on the others. Whether an account
is already disabled is
not shown, because a site row carries only its owner's id, email and name; the action is idempotent,
so disabling a disabled user changes nothing. Re-enabling is `PATCH /api/v1/admin/users/{id}` with
`{"disabled": false}`, which the dashboard does not offer in v0.

## Limits you may meet

The instance caps the compressed upload, the file count, the per-file size and the total unpacked
size. The defaults are 100 MiB compressed, 5,000 files, 25 MiB per file and 500 MiB unpacked; your
instance may set others, and the message names the limit that was hit.

The form checks what it can before it starts zipping, so you are not left waiting for a refusal. For
a folder that is the file count, the per-file size and the total, all of which it can measure. For a
zip it is the compressed size alone, because what is inside is unknown until the server opens it. The
server is the authority either way, and its refusal is a message on this screen.

There is one more limit that no screen shows: an instance can cap how many live sites one person may
own, 100 by default. Nothing warns you as you approach it, so the way you find out is a deploy
refused with 403 once you are at it. Deleting a site frees a slot at once. Admins are exempt.
