package cli

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dropshelf/dropshelf/internal/client"
)

func init() {
	commands["status"] = command{(*app).status, "what this folder changed, and what was published since"}
	commands["diff"] = command{(*app).diff, "this folder against its base: diff [path]"}
}

// ago is a time as a person reads it from now.
func ago(now, t time.Time) string {
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
}

// published is what was published since a version was started: the live version when the
// version's root is no longer it, nil otherwise.
func published(versions []client.Version, baseID string) (base, live *client.Version) {
	for i := range versions {
		v := &versions[i]
		if v.ID == baseID {
			base = v
		}
		if v.Live {
			live = v
		}
	}
	if baseID == "" {
		// A folder linked while its drop held only drafts is built on nothing: whatever is live was
		// published since.
		return nil, live
	}
	if base == nil || live == nil || base.Live {
		return base, nil
	}
	root := client.Val(base.Root)
	if root == "" && base.Status == "superseded" {
		root = base.ID
	}
	if root == live.ID {
		return base, nil
	}
	return base, live
}

func versionWord(v *client.Version) string {
	switch {
	case v.Live:
		return "live"
	case v.Status == "ready":
		return "draft"
	case v.Status == "superseded":
		return "was live"
	}
	return v.Status
}

func (a *app) status(args []string) error {
	fs := a.flags("status")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	l, base, err := ReadLink(a.env.Dir)
	if err != nil {
		return err
	}
	if l == nil {
		return usage("this folder is not linked to a drop: run dropshelf link <slug>, or push to create one")
	}
	tree, err := ScanTree(a.env.Dir, base)
	if err != nil {
		return err
	}
	diff := Compare(base, tree.Files)
	c, _, err := a.client()
	if err != nil {
		return err
	}
	versions, err := c.Versions(a.ctx, l.Slug)
	if err != nil {
		return err
	}
	bv, live := published(versions, l.Base)
	out := map[string]any{"slug": l.Slug, "instance": l.Instance, "changes": diff}
	var b strings.Builder
	fmt.Fprintf(&b, "%s on %s\n", l.Slug, l.Instance)
	switch {
	case l.Base == "":
		b.WriteString("No base: nothing pushed or pulled yet.\n")
	case bv == nil:
		b.WriteString("Base: a version the drop no longer lists. Pull before pushing.\n")
	default:
		out["base"] = map[string]any{"id": bv.ID, "version": bv.Version, "status": versionWord(bv)}
		fmt.Fprintf(&b, "Base: v%d (%s)\n", bv.Version, versionWord(bv))
	}
	if diff.Empty() {
		b.WriteString("No changes since the base.\n")
	} else {
		fmt.Fprintf(&b, "Changed since the base: %d added, %d modified, %d removed\n", len(diff.Added), len(diff.Modified), len(diff.Removed))
		for _, p := range diff.Added {
			fmt.Fprintf(&b, "  + %s\n", p)
		}
		for _, p := range diff.Modified {
			fmt.Fprintf(&b, "  ~ %s\n", p)
		}
		for _, p := range diff.Removed {
			fmt.Fprintf(&b, "  - %s\n", p)
		}
	}
	if live != nil {
		at := live.CreatedAt
		if live.FinishedAt != nil {
			at = *live.FinishedAt
		}
		out["publishedSince"] = map[string]any{"id": live.ID, "version": live.Version, "by": live.CreatedBy.Display(), "at": at, "note": client.Val(live.Note)}
		fmt.Fprintf(&b, "Published since: v%d by %s, %s", live.Version, live.CreatedBy.Display(), ago(a.env.Now(), at))
		if note := client.Val(live.Note); note != "" {
			fmt.Fprintf(&b, ": %q", note)
		}
		b.WriteString(". Pull before publishing.\n")
	}
	if _, _, waiting := a.catchUp(c, l.Slug, versions); len(waiting) > 0 {
		out["pendingResolves"] = waiting
		b.WriteString(waitingLine(waiting) + "\n")
	}
	if hint, sources, srcs := a.sourcesHint(c); hint != "" {
		out["sources"] = sources
		if calls := unconnectedCalls(a.env.Dir, srcs); len(calls) > 0 {
			out["queriesNotConnected"] = calls
			for _, name := range calls {
				fmt.Fprintf(&b, "_dropshelf/queries.yaml calls %s, which you are not connected to, so the page cannot show you its data: dropshelf connections connect %s\n", name, name)
			}
		}
		b.WriteString(hint + "\n")
	}
	out = a.withNudge(c, l.Slug, out)
	return a.out(out, strings.TrimRight(b.String(), "\n")+a.nudgeLine(out))
}

// diff prints what the folder changed; with a path, that file's lines against the base's.
func (a *app) diff(args []string) error {
	fs := a.flags("diff")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	l, base, err := ReadLink(a.env.Dir)
	if err != nil {
		return err
	}
	if l == nil {
		return usage("this folder is not linked to a drop")
	}
	tree, err := ScanTree(a.env.Dir, base)
	if err != nil {
		return err
	}
	d := Compare(base, tree.Files)
	if len(pos) == 0 {
		var b strings.Builder
		for _, p := range d.Added {
			fmt.Fprintf(&b, "+ %s\n", p)
		}
		for _, p := range d.Modified {
			fmt.Fprintf(&b, "~ %s\n", p)
		}
		for _, p := range d.Removed {
			fmt.Fprintf(&b, "- %s\n", p)
		}
		if d.Empty() {
			b.WriteString("No changes since the base.\n")
		}
		return a.out(d, b.String())
	}
	p, err := cleanPath(pos[0])
	if err != nil {
		return usage("%v", err)
	}
	var old []byte
	if _, ok := base[p]; ok && l.Base != "" {
		c, _, err := a.client()
		if err != nil {
			return err
		}
		rc, err := c.File(a.ctx, l.Slug, l.Base, p)
		if err != nil {
			return err
		}
		old, err = io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			return err
		}
	}
	cur, err := os.ReadFile(filepath.Join(a.env.Dir, filepath.FromSlash(p)))
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	return a.out(map[string]any{"path": p, "diff": lineDiff(old, cur)}, lineDiff(old, cur))
}

// lineDiff is a minimal line diff, "-" for the base's lines and "+" for the folder's.
func lineDiff(old, cur []byte) string {
	if bytes.Equal(old, cur) {
		return "No changes.\n"
	}
	a, b := lines(old), lines(cur)
	if len(a)*len(b) > 4_000_000 {
		return "The file differs; it is too long to show line by line.\n"
	}
	// Longest common subsequence, then walk it.
	lcs := make([][]int, len(a)+1)
	for i := range lcs {
		lcs[i] = make([]int, len(b)+1)
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}
	var out strings.Builder
	i, j := 0, 0
	for i < len(a) || j < len(b) {
		switch {
		case i < len(a) && j < len(b) && a[i] == b[j]:
			i, j = i+1, j+1
		case i < len(a) && (j == len(b) || lcs[i+1][j] >= lcs[i][j+1]):
			fmt.Fprintf(&out, "-%s\n", a[i])
			i++
		default:
			fmt.Fprintf(&out, "+%s\n", b[j])
			j++
		}
	}
	return out.String()
}

func lines(b []byte) []string {
	var out []string
	s := bufio.NewScanner(bytes.NewReader(b))
	s.Buffer(make([]byte, 64<<10), 16<<20)
	for s.Scan() {
		out = append(out, s.Text())
	}
	return out
}
