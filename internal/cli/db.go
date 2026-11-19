package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/dropshelf/dropshelf/internal/client"
)

// dropshelf db (design 2026-11-11 section 7.7), over the routes of the data migration design.

func init() {
	commands["db"] = command{(*app).db, "a drop's documents: db [find|get|put|export|import|rm|wipe|share] ..."}
}

const dbUsage = `dropshelf db                                  collections, counts, bytes and limits
dropshelf db find <coll> [--where 'f==v']... [--order-by F] [--desc] [--limit N | --all]
dropshelf db get <coll> <id>
dropshelf db put <coll> <id> [--rev N]        the document on stdin
dropshelf db export <coll>                    JSON Lines on stdout
dropshelf db export --all -o DIR              one DIR/<coll>.jsonl per collection
dropshelf db import <coll> FILE [--force] [--yes]
dropshelf db import DIR [--force] [--yes]     each <coll>.jsonl, each atomic on its own
dropshelf db rm <coll> <id>... | --from FILE [--force] --yes
dropshelf db wipe <coll> --yes
dropshelf db share <coll> [--off]             anyone who can open the drop may change its documents`

func (a *app) db(args []string) error {
	sub, rest := a.subcommand(args)
	if sub == "" {
		return a.dbUsage(args)
	}
	switch sub {
	case "find":
		return a.dbFind(rest)
	case "get":
		return a.dbGet(rest)
	case "put":
		return a.dbPut(rest)
	case "export":
		return a.dbExport(rest)
	case "import":
		return a.dbImport(rest)
	case "rm":
		return a.dbRm(rest)
	case "wipe":
		return a.dbWipe(rest)
	case "share":
		return a.dbShare(rest)
	}
	return usage("unknown db command %q:\n%s", sub, dbUsage)
}

// dbClient is the client and the drop a db command acts on.
func (a *app) dbClient() (*client.Client, string, error) {
	slug, _, _, err := a.target()
	if err != nil {
		return nil, "", err
	}
	c, _, err := a.client()
	return c, slug, err
}

func (a *app) dbUsage(args []string) error {
	fs := a.flags("db")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	c, slug, err := a.dbClient()
	if err != nil {
		return err
	}
	d, err := c.DB(a.ctx, slug)
	if err != nil {
		return err
	}
	rows := [][]string{}
	for _, col := range d.Collections {
		shared := "no"
		if col.Shared {
			shared = "yes"
		}
		rows = append(rows, []string{col.Name, fmt.Sprint(col.Docs), fmt.Sprint(col.Bytes), shared})
	}
	text := table([]string{"COLLECTION", "DOCS", "BYTES", "SHARED"}, rows) + fmt.Sprintf("In all: %d documents, %d bytes.\n", d.Docs, d.Bytes)
	if d.Limits.MaxDocsPerDrop > 0 {
		text += fmt.Sprintf("Limits: %d documents, %d bytes per drop.\n", d.Limits.MaxDocsPerDrop, d.Limits.MaxBytesPerDrop)
	}
	return a.out(d, text)
}

// dbShare shares a collection: anyone who can open the drop may then change and delete its
// documents on the drop's page, where by default only a document's creator and the drop's editors
// may. --off takes it back.
func (a *app) dbShare(args []string) error {
	fs := a.flags("db share")
	off := fs.Bool("off", false, "stop sharing it: only a document's creator and the drop's editors may change it")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return usage("db share takes a collection: dropshelf db share checklist")
	}
	c, slug, err := a.dbClient()
	if err != nil {
		return err
	}
	if err := c.SetShared(a.ctx, slug, pos[0], !*off); err != nil {
		return err
	}
	text := fmt.Sprintf("%s is shared: anyone who can open %s can change and delete its documents. A document under a member's own id stays theirs.", pos[0], slug)
	if *off {
		text = fmt.Sprintf("%s is no longer shared: only a document's creator, and the owner, editors and admins of %s, can change or delete it.", pos[0], slug)
	}
	return a.out(map[string]any{"slug": slug, "collection": pos[0], "shared": !*off}, text)
}

// whereOps maps the CLI's operators to the API's, longest first.
var whereOps = []struct{ cli, api string }{{"==", "eq"}, {"!=", "ne"}, {">=", "gte"}, {"<=", "lte"}, {">", "gt"}, {"<", "lt"}, {"=", "eq"}}

// apiWhere turns f==v into the API's field:op:value.
func apiWhere(expr string) (string, error) {
	// The operator is the first one in the expression, the longest at that place: a value may hold
	// = or > itself (base64 ends in ==).
	for i := 1; i < len(expr); i++ {
		for _, op := range whereOps {
			if strings.HasPrefix(expr[i:], op.cli) {
				return expr[:i] + ":" + op.api + ":" + expr[i+len(op.cli):], nil
			}
		}
	}
	return "", usage("--where %q: write field==value, or with != > >= < <=", expr)
}

// printDocs writes documents as JSON Lines, or one array with --json.
func (a *app) printDocs(docs []json.RawMessage) error {
	if a.json {
		if docs == nil {
			docs = []json.RawMessage{}
		}
		return a.out(docs, "")
	}
	var b bytes.Buffer
	for _, d := range docs {
		var c bytes.Buffer
		if json.Compact(&c, d) == nil {
			b.Write(c.Bytes())
		} else {
			b.Write(d)
		}
		b.WriteByte('\n')
	}
	_, err := a.env.Stdout.Write(b.Bytes())
	return err
}

func (a *app) dbFind(args []string) error {
	fs := a.flags("db find")
	var where multi
	fs.Var(&where, "where", "field==value, or != > >= < <= (repeatable, at most 8)")
	orderBy := fs.String("order-by", "", "a top-level field, rev, createdAt or updatedAt")
	desc := fs.Bool("desc", false, "newest or largest first")
	limit := fs.Int("limit", 50, "how many documents; past 200, read page after page")
	all := fs.Bool("all", false, "every matching document, page after page")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return usage("db find takes a collection")
	}
	var w []string
	for _, e := range where {
		x, err := apiWhere(e)
		if err != nil {
			return err
		}
		w = append(w, x)
	}
	c, slug, err := a.dbClient()
	if err != nil {
		return err
	}
	if *limit < 1 && !*all {
		return usage("--limit is a number of documents, 1 or more")
	}
	// The API answers at most 200 a page: a larger --limit, or --all, reads page after page.
	var docs []json.RawMessage
	cursor := ""
	for {
		page := 200
		if !*all {
			page = min(*limit-len(docs), 200)
		}
		p, err := c.Docs(a.ctx, slug, pos[0], w, *orderBy, *desc, page, cursor)
		if err != nil {
			return err
		}
		docs = append(docs, p.Items...)
		if client.Val(p.NextCursor) == "" || (!*all && len(docs) >= *limit) {
			break
		}
		cursor = *p.NextCursor
	}
	if len(docs) == 0 && !a.json {
		// On stderr: stdout stays JSON Lines, and silence is not mistaken for a failure.
		if len(w) > 0 {
			a.note("No documents in %s match.", pos[0])
		} else {
			a.note("No documents in %s.", pos[0])
		}
	}
	return a.printDocs(docs)
}

func (a *app) dbGet(args []string) error {
	fs := a.flags("db get")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 2 {
		return usage("db get takes a collection and an id")
	}
	c, slug, err := a.dbClient()
	if err != nil {
		return err
	}
	// The id goes as a JSON string: the API reads 42 or true as a number or a boolean.
	quoted, _ := json.Marshal(pos[1])
	p, err := c.Docs(a.ctx, slug, pos[0], []string{"id:eq:" + string(quoted)}, "", false, 1, "")
	if err != nil {
		return err
	}
	if len(p.Items) == 0 {
		return failure("no document %s in %s", pos[1], pos[0])
	}
	if a.json {
		return a.out(p.Items[0], "")
	}
	return a.printDocs(p.Items[:1])
}

// importReport prints a report and answers the exit it calls for.
func (a *app) importReport(coll string, r *client.ImportResult) error {
	return a.importReportTo(coll, r, true)
}

// importReportTo prints a report (to stdout when final, else to stderr, so --json output is one
// value per collection) and answers the exit it calls for.
func (a *app) importReportTo(coll string, r *client.ImportResult, final bool) error {
	head := coll
	if !r.Applied {
		head += ", nothing written, would have been"
	}
	text := fmt.Sprintf("%s: %d created, %d replaced, %d unchanged, %d recreated; %d conflicts, %d invalid lines.",
		head, r.Created, r.Replaced, r.Unchanged, r.Recreated, r.ConflictsTotal, r.ErrorsTotal)
	for _, e := range r.Errors {
		text += fmt.Sprintf("\n  line %d: %s", e.Line, e.Reason)
	}
	for _, c := range r.Conflicts {
		text += fmt.Sprintf("\n  conflict: %s, read at rev %d, now rev %d", c.ID, c.Read, c.Stored)
	}
	var failed error
	switch r.Status {
	case 409:
		failed = conflict("%s: documents changed since they were read; nothing was written (--force overwrites them)", coll)
	case 422:
		failed = failure("%s: invalid lines; nothing was written", coll)
	case 507:
		failed = &exitError{code: ExitLimit, msg: fmt.Sprintf("%s: over the drop's %s limit; nothing was written", coll, client.Val(r.Quota))}
	}
	if final && a.json && failed != nil {
		// The report travels in the one error document rather than beside it.
		return detailed(failed, map[string]any{"report": r})
	}
	if final {
		if err := a.out(r, text); err != nil {
			return err
		}
	} else if !a.json {
		a.note("%s", text)
	}
	return failed
}

func (a *app) dbPut(args []string) error {
	fs := a.flags("db put")
	rev := fs.Int64("rev", 0, "write only if the document's rev is still this")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 2 {
		return usage("db put takes a collection and an id, and the document on stdin")
	}
	raw, err := io.ReadAll(a.env.Stdin)
	if err != nil {
		return err
	}
	// The fields stay as written, numbers included: only id and rev are set.
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil {
		return usage("the document on stdin is not one JSON object: %v", err)
	}
	id, _ := json.Marshal(pos[1])
	doc["id"] = id
	if *rev > 0 {
		doc["rev"] = json.RawMessage(fmt.Sprint(*rev))
	} else {
		delete(doc, "rev")
	}
	line, err := client.Encode(doc)
	if err != nil {
		return err
	}
	line = bytes.TrimRight(line, "\n")
	c, slug, err := a.dbClient()
	if err != nil {
		return err
	}
	r, err := c.Import(a.ctx, slug, pos[0], append(line, '\n'), false, false)
	if err != nil {
		return err
	}
	return a.importReport(pos[0], r)
}

func (a *app) dbExport(args []string) error {
	fs := a.flags("db export")
	all := fs.Bool("all", false, "every collection, one file each")
	dir := fs.String("o", "", "with --all, the folder to write into")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	c, slug, err := a.dbClient()
	if err != nil {
		return err
	}
	if !*all {
		if len(pos) != 1 {
			return usage("db export takes a collection, or --all -o DIR")
		}
		rc, err := c.Export(a.ctx, slug, pos[0])
		if err != nil {
			return err
		}
		defer func() { _ = rc.Close() }()
		_, err = io.Copy(a.env.Stdout, rc)
		return err
	}
	if *dir == "" || len(pos) != 0 {
		return usage("db export --all writes one file per collection: db export --all -o DIR")
	}
	out := *dir
	if !filepath.IsAbs(out) {
		out = filepath.Join(a.env.Dir, out)
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	d, err := c.DB(a.ctx, slug)
	if err != nil {
		return err
	}
	var written []string
	for _, col := range d.Collections {
		rc, err := c.Export(a.ctx, slug, col.Name)
		if err != nil {
			return err
		}
		f, err := os.Create(filepath.Join(out, col.Name+".jsonl"))
		if err != nil {
			_ = rc.Close()
			return err
		}
		_, err = io.Copy(f, rc)
		_ = rc.Close()
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return err
		}
		written = append(written, col.Name+".jsonl")
	}
	return a.out(map[string]any{"dir": out, "files": written}, fmt.Sprintf("Wrote %d collections to %s.", len(written), out))
}

// confirm asks a yes-or-no question in a terminal.
func (a *app) confirm(q string) bool {
	_, _ = fmt.Fprint(a.env.Stderr, q+" [y/N] ")
	answer, _ := a.input().ReadString('\n')
	answer = strings.ToLower(strings.TrimSpace(answer))
	return answer == "y" || answer == "yes"
}

func (a *app) dbImport(args []string) error {
	fs := a.flags("db import")
	force := fs.Bool("force", false, "overwrite documents that changed since they were read")
	yes := fs.Bool("yes", false, "apply without asking")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	c, slug, err := a.dbClient()
	if err != nil {
		return err
	}
	// One collection and a file, or a folder of <coll>.jsonl.
	type job struct{ coll, file string }
	var jobs []job
	switch len(pos) {
	case 2:
		jobs = []job{{pos[0], pos[1]}}
	case 1:
		dir := pos[0]
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(a.env.Dir, dir)
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			return usage("db import takes a collection and a file, or a folder of <coll>.jsonl: %v", err)
		}
		for _, e := range entries {
			if !e.IsDir() && strings.HasSuffix(e.Name(), ".jsonl") {
				jobs = append(jobs, job{strings.TrimSuffix(e.Name(), ".jsonl"), filepath.Join(dir, e.Name())})
			}
		}
		sort.Slice(jobs, func(i, j int) bool { return jobs[i].coll < jobs[j].coll })
		if len(jobs) == 0 {
			return usage("%s holds no .jsonl files", pos[0])
		}
	default:
		return usage("db import takes a collection and a file, or a folder")
	}
	var applied []string
	for _, j := range jobs {
		path := j.file
		if !filepath.IsAbs(path) {
			path = filepath.Join(a.env.Dir, path)
		}
		body, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		// Always a dry run first, so the report is read before anything is written.
		r, err := c.Import(a.ctx, slug, j.coll, body, true, *force)
		if err != nil {
			return a.stoppedAt(applied, err)
		}
		// The dry run's report is the answer only when nothing is applied after it.
		willApply := *yes || a.env.IsTerminal
		if err := a.importReportTo(j.coll, r, !a.json || !willApply || r.Status != 200); err != nil {
			return a.stoppedAt(applied, err)
		}
		switch {
		case *yes:
		case a.env.IsTerminal:
			if !a.confirm(fmt.Sprintf("Apply the import into %s?", j.coll)) {
				a.note("Nothing was written to %s.", j.coll)
				continue
			}
		default:
			a.note("Nothing was written to %s: without a terminal, an import applies only with --yes.", j.coll)
			continue
		}
		if r, err = c.Import(a.ctx, slug, j.coll, body, false, *force); err != nil {
			return a.stoppedAt(applied, err)
		}
		if err := a.importReport(j.coll, r); err != nil {
			return a.stoppedAt(applied, err)
		}
		applied = append(applied, j.coll)
	}
	return nil
}

// stoppedAt says which collections an import of a folder applied before it stopped.
func (a *app) stoppedAt(applied []string, err error) error {
	if len(applied) > 0 {
		a.note("Already applied before this stop: %s.", strings.Join(applied, ", "))
	}
	return err
}

// maxDelete is how many documents one delete names, the API's limit; a delete is all or nothing,
// so a larger set is the caller's to split.
const maxDelete = 1000

func (a *app) dbRm(args []string) error {
	fs := a.flags("db rm")
	from := fs.String("from", "", "a JSON Lines file whose lines name the documents (id and rev) to delete")
	force := fs.Bool("force", false, "delete documents whose rev changed")
	yes := fs.Bool("yes", false, "really delete them")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) < 1 || (len(pos) == 1 && *from == "") || (len(pos) > 1 && *from != "") {
		return usage("db rm takes a collection and ids, or a collection and --from FILE")
	}
	c, slug, err := a.dbClient()
	if err != nil {
		return err
	}
	var r *client.DeleteResult
	if *from != "" {
		path := *from
		if !filepath.IsAbs(path) {
			path = filepath.Join(a.env.Dir, path)
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var docs []client.DeleteDocumentsDocuments
		for i, line := range bytes.Split(b, []byte("\n")) {
			if len(bytes.TrimSpace(line)) == 0 {
				continue
			}
			var d client.DeleteDocumentsDocuments
			if err := json.Unmarshal(line, &d); err != nil || d.ID == "" {
				return usage("line %d of %s names no document id", i+1, *from)
			}
			docs = append(docs, d)
		}
		if len(docs) > maxDelete {
			return usage("%s names %d documents and one delete takes at most %d; split the file", *from, len(docs), maxDelete)
		}
		if !*yes {
			return a.rmNeedsYes(len(docs), pos[0])
		}
		r, err = c.DeleteDocs(a.ctx, slug, pos[0], nil, docs, *force)
		if err != nil {
			return err
		}
	} else if ids, bad := rmIDs(pos[1:]); bad != "" {
		return usage("%q is not a document id: ids are letters, digits, - and _, one per argument or separated by spaces or commas", bad)
	} else if len(ids) > maxDelete {
		return usage("one delete takes at most %d ids", maxDelete)
	} else if !*yes {
		return a.rmNeedsYes(len(ids), pos[0])
	} else if r, err = c.DeleteDocs(a.ctx, slug, pos[0], ids, nil, *force); err != nil {
		return err
	}
	var failed error
	if r.Status == 409 {
		failed = conflict("documents changed since they were read; nothing was deleted (--force deletes them)")
		if a.json {
			return detailed(failed, map[string]any{"report": r})
		}
	}
	if err := a.out(r, fmt.Sprintf("%d deleted, %d missing, %d conflicts.", r.Deleted, len(r.Missing), len(r.Conflicts))); err != nil {
		return err
	}
	return failed
}

func (a *app) dbWipe(args []string) error {
	fs := a.flags("db wipe")
	yes := fs.Bool("yes", false, "really delete every document")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return usage("db wipe takes a collection")
	}
	if !*yes {
		return usage("db wipe deletes every document of %s; run it again with --yes", pos[0])
	}
	c, slug, err := a.dbClient()
	if err != nil {
		return err
	}
	if err := c.Wipe(a.ctx, slug, pos[0]); err != nil {
		return err
	}
	return a.out(map[string]any{"collection": pos[0], "wiped": true}, "Wiped "+pos[0]+".")
}

// rmIDs is the ids db rm was given, each once. Ids hold no spaces or commas, so an argument that
// holds several, as a shell variable does when the shell does not split it, is taken apart. bad is
// the first one that is no document id.
func rmIDs(args []string) (ids []string, bad string) {
	seen := map[string]bool{}
	for _, arg := range args {
		for _, id := range strings.FieldsFunc(arg, func(r rune) bool { return r == ',' || unicode.IsSpace(r) }) {
			if !docIDPattern.MatchString(id) {
				return nil, id
			}
			if !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
	}
	return ids, ""
}

// docIDPattern is the server's rule for a document id.
var docIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`)

// rmNeedsYes is db rm without --yes: it deletes nothing and says how many it would, like rm, db wipe
// and assets rm.
func (a *app) rmNeedsYes(n int, coll string) error {
	return usage("db rm deletes %s from %s; run it again with --yes", plural(n, "1 document", strconv.Itoa(n)+" documents"), coll)
}
