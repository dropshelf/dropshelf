package cli

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/dropshelf/dropshelf/internal/client"
)

// dropshelf share (design 2026-11-14 section 2): who can open a drop, as the dashboard's sharing
// panel shows it. One place for the drop's visibility and the people it is shared with.

func init() {
	commands["share"] = command{(*app).share, "who can open the drop: share [addresses...] [--can view|edit] [--remove addresses] [--visibility V]"}
}

// visibilityLabel and visibilityHelp are the sharing panel's words.
var visibilityLabel = map[string]string{"private": "Private", "restricted": "Restricted", "public": "Public"}

var visibilityHelp = map[string]string{
	"private":    "only you and admins can open it.",
	"restricted": "only the people below, and admins, can open it.",
	"public":     "every member can open it. Invite people to let them edit.",
}

// newDropOpenTo is who can open a drop as its first push says it, by visibility.
var newDropOpenTo = map[string]string{
	"private":    "only you and admins can open it",
	"restricted": "only you, the people you share it with and admins can open it",
	"public":     "every member can open it",
}

// openTo is the line a first push adds about the new drop's visibility: what it is now that the
// drop is live, or what it will be when a first draft is published.
func openTo(visibility string, live bool) string {
	start := "It is"
	if !live {
		start = "When published it is"
	}
	return fmt.Sprintf("%s %s: %s. dropshelf share changes that.", start, visibilityLabel[visibility], newDropOpenTo[visibility])
}

var roleLabel = map[string]string{"viewer": "Can view", "editor": "Can edit"}

// parseAddresses reads addresses given as arguments, split on commas and spaces, once each whatever
// their case, in the order given.
func parseAddresses(args []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, arg := range args {
		for _, x := range strings.FieldsFunc(arg, func(r rune) bool { return r == ',' || r == ' ' }) {
			x = strings.ToLower(strings.TrimSpace(x))
			if x != "" && !seen[x] {
				seen[x] = true
				out = append(out, x)
			}
		}
	}
	return out
}

func (a *app) share(args []string) error {
	fs := a.flags("share")
	can := fs.String("can", "", "view or edit, for the addresses given: edit on a public drop, view otherwise")
	var remove multi
	fs.Var(&remove, "remove", "stop sharing with these addresses (repeatable, or comma-separated)")
	vis := fs.String("visibility", "", "who can open it: private, restricted or public")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	role := ""
	switch *can {
	case "":
	case "view":
		role = "viewer"
	case "edit":
		role = "editor"
	default:
		return usage("--can is view or edit, not %q", *can)
	}
	if *vis != "" && visibilityLabel[*vis] == "" {
		return usage("--visibility is private, restricted or public, not %q", *vis)
	}
	adds, removes := parseAddresses(pos), parseAddresses(remove)
	c, slug, err := a.dbClient()
	if err != nil {
		return err
	}
	refused := func(err error) error {
		var p *client.Problem
		if errors.As(err, &p) && p.Status == http.StatusForbidden {
			return failure("only the owner or an admin can change who has access to %s.", slug)
		}
		return err
	}
	d, err := c.Drop(a.ctx, slug)
	if err != nil {
		return err
	}
	// Visibility first, so the role a new address gets by default follows it.
	if *vis != "" && *vis != d.Visibility {
		if d, err = a.patch(c, slug, map[string]string{"visibility": *vis}); err != nil {
			return refused(err)
		}
		a.note("%s is now %s.", slug, visibilityLabel[d.Visibility])
	}
	// Someone already there keeps their role unless --can names one: re-sharing never demotes.
	present := map[string]bool{}
	if len(adds) > 0 && role == "" {
		before, err := c.People(a.ctx, slug)
		if err != nil {
			return refused(err)
		}
		for _, p := range before {
			present[strings.ToLower(p.Email)] = true
		}
	}
	for _, email := range adds {
		r := role
		if r == "" && !present[email] {
			r = "viewer"
			if d.Visibility == "public" {
				r = "editor"
			}
		}
		g, err := c.AddPerson(a.ctx, slug, email, r)
		if err != nil {
			return refused(err)
		}
		r = g.Role
		switch {
		case d.Visibility == "public" && r == "viewer":
			a.note("Shared %s with %s (Can view). Every member can view already.", slug, email)
		case d.Visibility == "private":
			a.note("Shared %s with %s (%s); they get access once it is Restricted or Public.", slug, email, roleLabel[r])
		default:
			a.note("Shared %s with %s (%s).", slug, email, roleLabel[r])
		}
	}
	for _, email := range removes {
		if err := c.RemovePerson(a.ctx, slug, email); err != nil {
			return refused(err)
		}
		a.note("Stopped sharing %s with %s.", slug, email)
	}
	people, err := c.People(a.ctx, slug)
	if err != nil {
		return refused(err)
	}
	if people == nil {
		people = []client.Grant{}
	}
	me, _ := c.Me(a.ctx)
	return a.out(map[string]any{"visibility": d.Visibility, "owner": d.Owner, "people": people}, a.shareText(slug, d, people, me))
}

// shareText is the sharing panel in lines: who can open the drop, then its owner and its people.
func (a *app) shareText(slug string, d *client.Drop, people []client.Grant, me *client.Me) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s is %s: %s\n", slug, visibilityLabel[d.Visibility], visibilityHelp[d.Visibility])
	row := func(who, what, extra string) {
		line := fmt.Sprintf("  %-20s %s", who, what)
		if extra != "" {
			line += "   " + extra
		}
		b.WriteString(strings.TrimRight(line, " ") + "\n")
	}
	if d.Visibility == "private" {
		if len(people) > 0 {
			b.WriteString("Kept for when it is Restricted or Public:\n")
		}
	} else {
		owner := d.Owner.Display()
		if me != nil && me.ID == d.Owner.ID {
			owner += " (you)"
		}
		row(owner, "Owner", "")
	}
	for _, p := range people {
		who, extra := p.Email, "(not signed in yet)"
		if p.User != nil {
			who, extra = p.User.Display(), ""
		}
		if d.Visibility == "public" && p.Role == "viewer" {
			extra = "Every member can view already."
		}
		row(who, roleLabel[p.Role], extra)
	}
	return strings.TrimRight(b.String(), "\n")
}
