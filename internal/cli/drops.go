package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"slices"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/dropshelf/dropshelf/internal/client"
)

// Drops, versions, files, types and guides (design 2026-11-11 section 7.3).

func init() {
	commands["list"] = command{(*app).list, "your drops: list [--all] for every drop you may see"}
	commands["get"] = command{(*app).get, "one drop: get [slug]"}
	commands["versions"] = command{(*app).versions, "the drop's versions, newest first"}
	commands["open"] = command{(*app).open, "open the drop, or a version's preview, in the browser: open [--version N]; --link prints a one-time link for a browser of your own: open --link [--version N] [--path P]"}
	commands["rm"] = command{(*app).rm, "delete a drop: rm <slug> --yes"}
	commands["rename"] = command{(*app).rename, "change the drop's address: rename <new-slug>"}
	commands["set"] = command{(*app).set, "change the drop: set [--name N] [--description D] [--retention R]; who can open it is share"}
	commands["ls"] = command{(*app).ls, "a version's files: ls [--version N]"}
	commands["cat"] = command{(*app).cat, "a file of a version: cat <path> [--version N]"}
	commands["types"] = command{(*app).types, "the instance's drop types"}
	commands["guide"] = command{(*app).guide, "a type's guide, or the platform guide for pages that use identity, data or uploads: guide [type | platform [section]]"}
}

// table writes rows as aligned columns.
func table(header []string, rows [][]string) string {
	var b strings.Builder
	w := tabwriter.NewWriter(&b, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(w, strings.Join(header, "\t"))
	for _, r := range rows {
		_, _ = fmt.Fprintln(w, strings.Join(r, "\t"))
	}
	_ = w.Flush()
	return b.String()
}

func (a *app) list(args []string) error {
	fs := a.flags("list")
	all := fs.Bool("all", false, "every drop you may see, not only yours")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	c, _, err := a.client()
	if err != nil {
		return err
	}
	drops, err := c.Drops(a.ctx, *all)
	if err != nil {
		return err
	}
	rows := [][]string{}
	for _, d := range drops {
		live := "-"
		if d.CurrentDeploy != nil {
			live = fmt.Sprintf("v%d", d.CurrentDeploy.Version)
		}
		rows = append(rows, []string{d.Slug, d.Type, live, d.Visibility, d.URL})
	}
	if drops == nil {
		drops = []client.Drop{}
	}
	if len(rows) == 0 {
		return a.out(drops, "No drops.")
	}
	return a.out(drops, table([]string{"SLUG", "TYPE", "LIVE", "VISIBILITY", "URL"}, rows))
}

// slugArg is the drop a command names: its argument, -d, or the folder's link.
func (a *app) slugArg(pos []string) (string, error) {
	if len(pos) > 0 {
		return pos[0], nil
	}
	slug, _, _, err := a.target()
	return slug, err
}

// What versions says of a draft that publish would refuse, and what to do about it. A draft the
// live version was built on, a first try that a later push from the same line replaced, needs
// nothing. Any other was started from a version that is no longer live: someone published in
// between, and its changes are not in what is live.
const (
	replacedDraft     = "no, replaced"
	replacedDraftNote = "A replaced draft is one the live version was built on, so live already holds its changes: leave it, old drafts are pruned."
	behindLive        = "no, behind live"
	behindLiveNote    = "A draft behind live was started from a version that is no longer the live one. To publish its changes, run dropshelf pull in its folder, then push again; dropshelf publish <version> --force replaces what is live with it."
)

func (a *app) get(args []string) error {
	fs := a.flags("get")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	slug, err := a.slugArg(pos)
	if err != nil {
		return err
	}
	c, _, err := a.client()
	if err != nil {
		return err
	}
	d, err := c.Drop(a.ctx, slug)
	if err != nil {
		return err
	}
	live := "none"
	if d.CurrentDeploy != nil {
		live = fmt.Sprintf("v%d", d.CurrentDeploy.Version)
	}
	text := fmt.Sprintf("%s (%s)\nAddress:    %s\nOwner:      %s\nVisibility: %s\nRetention:  %s\nLive:       %s\n",
		d.Slug, d.Type, d.URL, d.Owner.Display(), d.Visibility, d.Retention, live)
	if name := client.Val(d.Name); name != "" {
		text += "Name:       " + name + "\n"
	}
	return a.out(d, text)
}

func (a *app) versions(args []string) error {
	fs := a.flags("versions")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	slug, err := a.slugArg(pos)
	if err != nil {
		return err
	}
	c, _, err := a.client()
	if err != nil {
		return err
	}
	vs, err := c.Versions(a.ctx, slug)
	if err != nil {
		return err
	}
	rows := [][]string{}
	behind, replaced := false, false
	// underLive is the versions the live one was built on, by following each version's base.
	underLive := map[string]bool{}
	byID := map[string]*client.Version{}
	var at *client.Version
	for i := range vs {
		byID[vs[i].ID] = &vs[i]
		if vs[i].Live {
			at = &vs[i]
		}
	}
	for at != nil && at.Base != nil && !underLive[*at.Base] {
		underLive[*at.Base] = true
		at = byID[*at.Base]
	}
	for i := range vs {
		v := &vs[i]
		can := "-"
		switch {
		case v.Live:
			can = "live"
		case client.Val(v.Publishable):
			can = "yes"
		case v.Status == "ready" && underLive[v.ID]:
			can = replacedDraft
			replaced = true
		case v.Status == "ready":
			can = behindLive
			behind = true
		}
		rows = append(rows, []string{fmt.Sprintf("v%d", v.Version), versionWord(v), v.CreatedBy.Display(), ago(a.env.Now(), v.CreatedAt), can, client.Val(v.Note)})
	}
	if vs == nil {
		vs = []client.Version{}
	}
	text := table([]string{"VERSION", "STATUS", "BY", "AGE", "PUBLISHABLE", "NOTE"}, rows)
	if replaced {
		text += replacedDraftNote + "\n"
	}
	if behind {
		text += behindLiveNote + "\n"
	}
	return a.out(vs, text)
}

// versionFlag resolves --version, or the live version when it is empty.
func (a *app) versionFlag(c *client.Client, slug, name string) (*client.Version, error) {
	vs, err := c.Versions(a.ctx, slug)
	if err != nil {
		return nil, err
	}
	if name != "" {
		return findVersion(vs, name)
	}
	for i := range vs {
		if vs[i].Live {
			return &vs[i], nil
		}
	}
	return nil, failure("%s has no live version; name one with --version", slug)
}

func (a *app) open(args []string) error {
	fs := a.flags("open")
	version := fs.String("version", "", "a version's preview instead of the drop's address")
	link := fs.Bool("link", false, "print a one-time link that signs a browser of your own in to the drop, and open nothing")
	page := fs.String("path", "", "with --link, the page to land on, such as /about")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if *page != "" && !*link {
		return usage("--path goes with --link")
	}
	slug, err := a.slugArg(pos)
	if err != nil {
		return err
	}
	c, _, err := a.client()
	if err != nil {
		return err
	}
	if *link {
		return a.openLink(c, slug, *version, *page)
	}
	var u string
	if *version == "" {
		d, err := c.Drop(a.ctx, slug)
		if err != nil {
			return err
		}
		u = d.URL
	} else {
		v, err := a.versionFlag(c, slug, *version)
		if err != nil {
			return err
		}
		if client.Val(v.PreviewURL) == "" {
			return failure("v%d has no preview address", v.Version)
		}
		u = *v.PreviewURL
	}
	// Without a terminal (an agent, a script) the address is the answer; a browser would open on a
	// screen nobody is watching.
	if a.env.OpenBrowser != nil && a.env.IsTerminal {
		if err := a.env.OpenBrowser(u); err != nil {
			a.note("Could not open a browser: %v", err)
		}
	}
	return a.out(map[string]any{"url": u}, u)
}

// openLink asks for a browser link and prints it alone on stdout, for an agent to open in a browser of
// its own. No browser is opened: the link is a credential, and the person's browser is not the agent's.
func (a *app) openLink(c *client.Client, slug, version, page string) error {
	n := 0
	if version != "" {
		v, err := a.versionFlag(c, slug, version)
		if err != nil {
			return err
		}
		n = v.Version
	}
	l, err := c.BrowserLink(a.ctx, slug, n, page)
	if err != nil {
		return err
	}
	// On stderr under --json too: an agent is the usual reader, and stdout stays the one document.
	a.note("Open this in your own browser within %s. It works once and signs that browser in to %s for %s. Do not show it or send it anywhere.",
		minutes(time.Duration(l.ExpiresInSeconds)*time.Second), slug, minutes(time.Duration(l.SessionSeconds)*time.Second))
	return a.out(map[string]any{"url": l.URL, "expiresAt": l.ExpiresAt, "sessionSeconds": l.SessionSeconds}, l.URL)
}

// instanceHas says whether the instance lists feature among what it serves now. A read that fails
// answers no: what it decides is only a hint.
func (a *app) instanceHas(c *client.Client, feature string) bool {
	inst, err := c.Instance(a.ctx)
	return err == nil && slices.Contains(inst.Features, feature)
}

// minutes says a duration in whole minutes, rounded up, as the link's note gives it.
func minutes(d time.Duration) string {
	m := int((d + time.Minute - 1) / time.Minute)
	if m == 1 {
		return "1 minute"
	}
	return fmt.Sprintf("%d minutes", m)
}

func (a *app) rm(args []string) error {
	fs := a.flags("rm")
	yes := fs.Bool("yes", false, "really delete it")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return usage("rm takes the drop's slug: dropshelf rm <slug> --yes")
	}
	if !*yes {
		return usage("rm deletes %s and frees its address; run it again with --yes", pos[0])
	}
	c, _, err := a.client()
	if err != nil {
		return err
	}
	if err := c.DeleteDrop(a.ctx, pos[0]); err != nil {
		return err
	}
	return a.out(map[string]any{"slug": pos[0], "deleted": true}, "Deleted "+pos[0]+".")
}

// patch changes a drop and answers a taken name with its free alternatives.
func (a *app) patch(c *client.Client, slug string, fields map[string]string) (*client.Drop, error) {
	d, err := c.PatchDrop(a.ctx, slug, fields)
	var p *client.Problem
	if errors.As(err, &p) && p.Status == http.StatusConflict && fields["slug"] != "" {
		alts, _ := c.SlugSuggestions(a.ctx, fields["slug"])
		msg := fmt.Sprintf("%s is taken", fields["slug"])
		if len(alts) > 0 {
			msg += "; free: " + strings.Join(alts, ", ")
		}
		return nil, conflict("%s", msg)
	}
	return d, err
}

func (a *app) rename(args []string) error {
	fs := a.flags("rename")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return usage("rename takes the new address: dropshelf rename <new-slug>")
	}
	slug, l, base, err := a.target()
	if err != nil {
		return err
	}
	c, _, err := a.client()
	if err != nil {
		return err
	}
	d, err := a.patch(c, slug, map[string]string{"slug": pos[0]})
	if err != nil {
		return err
	}
	// The folder follows its drop to the new address.
	if l != nil && l.Slug == slug {
		l.Slug = d.Slug
		if err := WriteLink(a.env.Dir, l, base); err != nil {
			return err
		}
	}
	return a.out(d, fmt.Sprintf("%s is now %s, at %s.", slug, d.Slug, d.URL))
}

func (a *app) set(args []string) error {
	fs := a.flags("set")
	var name, desc, vis, ret string
	fs.StringVar(&name, "name", "", "the drop's name")
	fs.StringVar(&desc, "description", "", "the drop's description")
	fs.StringVar(&vis, "visibility", "", "moved: dropshelf share --visibility sets who can open the drop")
	fs.StringVar(&ret, "retention", "", "1d to 365d, or forever")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	fields := map[string]string{}
	given := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { given[f.Name] = true })
	if given["visibility"] {
		// Who can open a drop is one place, as in the dashboard's sharing panel.
		return usage("visibility is set with dropshelf share --visibility %s, beside the people the drop is shared with", vis)
	}
	for k, v := range map[string]string{"name": name, "description": desc, "retention": ret} {
		if given[k] {
			fields[k] = v
		}
	}
	if len(fields) == 0 {
		return usage("set takes at least one of --name, --description, --retention; who can open the drop is dropshelf share")
	}
	slug, err := a.slugArg(pos)
	if err != nil {
		return err
	}
	c, _, err := a.client()
	if err != nil {
		return err
	}
	d, err := a.patch(c, slug, fields)
	if err != nil {
		return err
	}
	keys := make([]string, 0, len(fields))
	for k := range fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return a.out(d, fmt.Sprintf("Changed %s of %s.", strings.Join(keys, ", "), d.Slug))
}

func (a *app) ls(args []string) error {
	fs := a.flags("ls")
	version := fs.String("version", "", "the version; the live one when omitted")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	slug, err := a.slugArg(pos)
	if err != nil {
		return err
	}
	c, _, err := a.client()
	if err != nil {
		return err
	}
	v, err := a.versionFlag(c, slug, *version)
	if err != nil {
		return err
	}
	files, err := c.VersionFileList(a.ctx, slug, v.ID)
	if err != nil {
		return err
	}
	rows := [][]string{}
	for _, f := range files {
		h := f.SHA256
		if len(h) > 12 {
			h = h[:12]
		}
		rows = append(rows, []string{f.Path, fmt.Sprint(f.Size), h, f.ContentType})
	}
	if files == nil {
		files = []client.VersionFile{}
	}
	return a.out(files, table([]string{"PATH", "SIZE", "SHA256", "TYPE"}, rows))
}

func (a *app) cat(args []string) error {
	fs := a.flags("cat")
	version := fs.String("version", "", "the version; the live one when omitted")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return usage("cat takes one path: dropshelf cat <path>")
	}
	slug, _, _, err := a.target()
	if err != nil {
		return err
	}
	c, _, err := a.client()
	if err != nil {
		return err
	}
	v, err := a.versionFlag(c, slug, *version)
	if err != nil {
		return err
	}
	rc, err := c.File(a.ctx, slug, v.ID, pos[0])
	if err != nil {
		return err
	}
	defer func() { _ = rc.Close() }()
	// The bytes as they are, binary included.
	_, err = io.Copy(a.env.Stdout, rc)
	return err
}

func (a *app) types(args []string) error {
	fs := a.flags("types")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	c, _, err := a.client()
	if err != nil {
		return err
	}
	ts, err := c.Types(a.ctx)
	if err != nil {
		return err
	}
	var b strings.Builder
	for _, t := range ts {
		fmt.Fprintf(&b, "%-8s %s\n", t.Type, t.Summary)
	}
	return a.out(ts, b.String())
}

// platformGuide is the word guide takes for the platform guide in place of a type.
const platformGuide = "platform"

// guideSection finds one "## " section of the platform guide: the one whose heading is want, or the
// only one whose heading contains it, whatever the case. It answers the heading and the section's
// text, heading included. No match, or more than one, is a usage error that lists the headings.
func guideSection(guide, want string) (string, string, error) {
	want = strings.ToLower(strings.TrimSpace(want))
	parts := strings.Split("\n"+guide, "\n## ")[1:]
	var headings, found []string
	texts := map[string]string{}
	for _, p := range parts {
		heading, _, _ := strings.Cut(p, "\n")
		heading = strings.TrimSpace(heading)
		headings = append(headings, heading)
		texts[heading] = "## " + strings.TrimRight(p, "\n") + "\n"
		if strings.ToLower(heading) == want {
			return heading, texts[heading], nil
		}
		if strings.Contains(strings.ToLower(heading), want) {
			found = append(found, heading)
		}
	}
	if len(found) == 1 {
		return found[0], texts[found[0]], nil
	}
	problem := "no section of the platform guide matches %q"
	if len(found) > 1 {
		problem = "%q matches more than one section of the platform guide"
	}
	return "", "", usage(problem+". The sections are: %s. Give one, or none for the whole guide.", want, strings.Join(headings, "; "))
}

func (a *app) guide(args []string) error {
	fs := a.flags("guide")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	c, _, err := a.client()
	if err != nil {
		return err
	}
	typ := ""
	if len(pos) > 0 && pos[0] == platformGuide {
		g, err := c.PlatformGuide(a.ctx)
		if err != nil {
			return err
		}
		if len(pos) == 1 {
			return a.out(map[string]any{"type": platformGuide, "guide": g}, g)
		}
		// One section of it, by its heading or a word of it, for a reader who knows what they are
		// after: the whole guide is some 27,000 characters.
		heading, text, err := guideSection(g, strings.Join(pos[1:], " "))
		if err != nil {
			return err
		}
		return a.out(map[string]any{"type": platformGuide, "section": heading, "guide": text}, text)
	}
	if len(pos) > 0 {
		typ = pos[0]
	} else {
		slug, _, _, err := a.target()
		if err != nil {
			return usage("name the type: dropshelf guide site, or run it in a linked folder; dropshelf guide platform is the platform guide")
		}
		d, err := c.Drop(a.ctx, slug)
		if err != nil {
			return err
		}
		typ = d.Type
	}
	g, err := c.Guide(a.ctx, typ)
	if err != nil {
		return err
	}
	return a.out(map[string]any{"type": typ, "guide": g}, g)
}
