package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/cli/clitest"
)

// dropshelf db (design 2026-11-11 section 7.7).

func dbEnv(t *testing.T) (*clitest.Server, *tenv) {
	t.Helper()
	s := clitest.New(t)
	s.AddDrop("votes", clitest.Alice, map[string]string{"index.html": "x"})
	s.SetDocs("votes", "ballots", clitest.Doc{"id": "b1", "rev": int64(1), "choice": "pizza"}, clitest.Doc{"id": "b2", "rev": int64(3), "choice": "tacos"})
	s.SetDocs("votes", "rooms", clitest.Doc{"id": "r1", "rev": int64(1), "name": "Fjord"})
	e := newTEnv(t)
	e.signedIn(s)
	return s, e
}

func TestDbListsCollections(t *testing.T) {
	_, e := dbEnv(t)
	require.Equal(t, ExitOK, e.run("db", "-d", "votes"), e.err.String())
	require.Contains(t, e.out.String(), "COLLECTION  DOCS  BYTES  SHARED\nballots     2     20     no\nrooms       1     10     no\n")
	require.Contains(t, e.out.String(), "In all: 3 documents")
}

func TestFindPagesWithAll(t *testing.T) {
	s, e := dbEnv(t)
	var many []clitest.Doc
	for i := range 450 {
		many = append(many, clitest.Doc{"id": fmt.Sprintf("d%03d", i), "rev": int64(1)})
	}
	s.SetDocs("votes", "many", many...)
	require.Equal(t, ExitOK, e.run("db", "find", "many", "-d", "votes", "--all"), e.err.String())
	require.Equal(t, 450, strings.Count(e.out.String(), "\n"))
	require.Equal(t, ExitOK, e.run("db", "find", "many", "-d", "votes", "--limit", "5"))
	require.Equal(t, 5, strings.Count(e.out.String(), "\n"))
	require.Equal(t, ExitOK, e.run("db", "find", "ballots", "-d", "votes", "--where", "choice==tacos", "--json"))
	require.Contains(t, e.out.String(), `"b2"`)
	require.NotContains(t, e.out.String(), `"b1"`)
}

func TestGetOneDocument(t *testing.T) {
	s, e := dbEnv(t)
	require.Equal(t, ExitOK, e.run("db", "get", "ballots", "b2", "-d", "votes"), e.err.String())
	require.Equal(t, `{"choice":"tacos","id":"b2","rev":3}`+"\n", e.out.String())
	sawWhere := false
	for _, u := range s.SawURLs() {
		sawWhere = sawWhere || strings.Contains(u, "where=id%3Aeq%3A%22b2%22")
	}
	require.True(t, sawWhere, `the fake saw where=id:eq:"b2"`)
	require.Equal(t, ExitFailure, e.run("db", "get", "ballots", "nope", "-d", "votes"))
}

func TestPutWithRevIsRefusedWhenTheDocumentChanged(t *testing.T) {
	s, e := dbEnv(t)
	e.stdin = `{"choice":"sushi"}`
	require.Equal(t, ExitConflict, e.run("db", "put", "ballots", "b2", "--rev", "2", "-d", "votes"))
	require.Equal(t, "tacos", s.Docs("votes", "ballots")[1]["choice"], "nothing written")
	e.stdin = `{"choice":"sushi"}`
	require.Equal(t, ExitOK, e.run("db", "put", "ballots", "b2", "--rev", "3", "-d", "votes"), e.err.String())
	require.Equal(t, "sushi", s.Docs("votes", "ballots")[1]["choice"])
}

func TestExportAllWritesOneFilePerCollection(t *testing.T) {
	_, e := dbEnv(t)
	require.Equal(t, ExitOK, e.run("db", "export", "--all", "-o", "backup", "-d", "votes"), e.err.String())
	b, err := os.ReadFile(filepath.Join(e.dir, "backup", "ballots.jsonl"))
	require.NoError(t, err)
	require.Equal(t, 2, strings.Count(string(b), "\n"))
	_, err = os.Stat(filepath.Join(e.dir, "backup", "rooms.jsonl"))
	require.NoError(t, err)
	require.Equal(t, ExitOK, e.run("db", "export", "rooms", "-d", "votes"))
	require.Contains(t, e.out.String(), `"Fjord"`)
}

func TestImportDryRunsFirstAndAsks(t *testing.T) {
	s, e := dbEnv(t)
	write(t, e.dir, map[string]string{"new.jsonl": `{"id":"b3","choice":"curry"}` + "\n"})
	e.terminal, e.stdin = true, "n\n"
	require.Equal(t, ExitOK, e.run("db", "import", "ballots", "new.jsonl", "-d", "votes"), e.err.String())
	require.Equal(t, []string{"dryRun=true"}, s.Imports, "one request, a dry run")
	require.Contains(t, e.out.String(), "1 created")
	require.Len(t, s.Docs("votes", "ballots"), 2)
	e.stdin = "y\n"
	require.Equal(t, ExitOK, e.run("db", "import", "ballots", "new.jsonl", "-d", "votes"), e.err.String())
	require.Len(t, s.Docs("votes", "ballots"), 3)
}

func TestImportWithoutATerminalNeedsYes(t *testing.T) {
	s, e := dbEnv(t)
	write(t, e.dir, map[string]string{"new.jsonl": `{"id":"b3","choice":"curry"}` + "\n"})
	require.Equal(t, ExitOK, e.run("db", "import", "ballots", "new.jsonl", "-d", "votes"), e.err.String())
	require.Contains(t, e.err.String(), "--yes")
	require.Len(t, s.Docs("votes", "ballots"), 2)
	require.Equal(t, ExitOK, e.run("db", "import", "ballots", "new.jsonl", "-d", "votes", "--yes"), e.err.String())
	require.Len(t, s.Docs("votes", "ballots"), 3)
}

func TestImportConflictExits4(t *testing.T) {
	s, e := dbEnv(t)
	write(t, e.dir, map[string]string{"old.jsonl": `{"id":"b2","rev":2,"choice":"stale"}` + "\n"})
	require.Equal(t, ExitConflict, e.run("db", "import", "ballots", "old.jsonl", "-d", "votes", "--yes"))
	require.Equal(t, "tacos", s.Docs("votes", "ballots")[1]["choice"])
	write(t, e.dir, map[string]string{"bad.jsonl": "not json\n"})
	require.Equal(t, ExitFailure, e.run("db", "import", "ballots", "bad.jsonl", "-d", "votes", "--yes"))
	require.Contains(t, e.out.String(), "line 1")
}

func TestImportDirStopsAtTheFirstFailure(t *testing.T) {
	s, e := dbEnv(t)
	write(t, e.dir, map[string]string{"dump/a.jsonl": `{"id":"a1"}` + "\n", "dump/b.jsonl": "broken\n", "dump/c.jsonl": `{"id":"c1"}` + "\n"})
	require.Equal(t, ExitFailure, e.run("db", "import", "dump", "-d", "votes", "--yes"))
	require.Contains(t, e.err.String(), "Already applied before this stop: a.")
	require.Len(t, s.Docs("votes", "a"), 1)
	require.Empty(t, s.Docs("votes", "c"), "it stopped at b")
}

func TestRmFromAFileSendsRevs(t *testing.T) {
	s, e := dbEnv(t)
	write(t, e.dir, map[string]string{"gone.jsonl": `{"id":"b1","rev":1,"choice":"pizza"}` + "\n"})
	require.Equal(t, ExitOK, e.run("db", "rm", "ballots", "--from", "gone.jsonl", "-d", "votes", "--yes"), e.err.String())
	require.Len(t, s.Deletes, 1)
	require.Equal(t, "b1", s.Deletes[0].ID)
	require.Equal(t, int64(1), s.Deletes[0].Rev)
	require.Len(t, s.Docs("votes", "ballots"), 1)
	require.Equal(t, ExitOK, e.run("db", "rm", "ballots", "b2", "-d", "votes", "--yes"), e.err.String())
	require.Empty(t, s.Docs("votes", "ballots"))
}

func TestWipeNeedsYes(t *testing.T) {
	s, e := dbEnv(t)
	require.Equal(t, ExitUsage, e.run("db", "wipe", "rooms", "-d", "votes"))
	require.Len(t, s.Docs("votes", "rooms"), 1)
	require.Equal(t, ExitOK, e.run("db", "wipe", "rooms", "-d", "votes", "--yes"), e.err.String())
	require.Empty(t, s.Docs("votes", "rooms"))
}

func TestDatabaseOffExits6(t *testing.T) {
	s, e := dbEnv(t)
	s.DBOff = true
	require.Equal(t, ExitFeatureOff, e.run("db", "-d", "votes"))
	require.Contains(t, e.err.String(), "does not enable the drop database")
}

// db find --limit past the API's page of 200 reads pages until it has them (design 2026-11-14
// section 7).
func TestDbFindLimitPagesPast200(t *testing.T) {
	s, e := dbEnv(t)
	var docs []clitest.Doc
	for i := range 450 {
		docs = append(docs, clitest.Doc{"id": fmt.Sprintf("d%03d", i), "rev": int64(1)})
	}
	s.SetDocs("votes", "many", docs...)
	before := len(s.URLs)
	require.Equal(t, ExitOK, e.run("db", "find", "many", "--limit", "300", "-d", "votes"), e.err.String())
	require.Equal(t, 300, strings.Count(e.out.String(), "\n"))
	pages := 0
	for _, u := range s.URLs[before:] {
		if strings.Contains(u, "/db/many") {
			pages++
		}
	}
	require.Equal(t, 2, pages)
}

// An empty answer is said on stderr, so it is not mistaken for a failure and stdout stays JSON Lines.
func TestDbFindSaysWhenNothingMatches(t *testing.T) {
	s, e := dbEnv(t)
	s.SetDocs("votes", "ballots", clitest.Doc{"id": "a", "rev": int64(1), "place": "Pho"})
	require.Equal(t, ExitOK, e.run("db", "find", "empty", "-d", "votes"), e.err.String())
	require.Empty(t, e.out.String())
	require.Equal(t, "No documents in empty.\n", e.err.String())
	require.Equal(t, ExitOK, e.run("db", "find", "empty", "--where", "place==Tacos", "-d", "votes"), e.err.String())
	require.Equal(t, "No documents in empty match.\n", e.err.String())
	require.Equal(t, ExitOK, e.run("db", "find", "empty", "-d", "votes", "--json"), e.err.String())
	require.Equal(t, "[]\n", e.out.String())
	require.Empty(t, e.err.String(), "--json answers an empty list and no note")
	require.Equal(t, ExitOK, e.run("db", "find", "ballots", "-d", "votes"), e.err.String())
	require.Empty(t, e.err.String())
}

// The usage names --yes for db rm, which deletes nothing without it.
func TestDbUsageNamesYesForRm(t *testing.T) {
	e := newTEnv(t)
	require.Equal(t, ExitUsage, e.run("db", "bogus"))
	require.Contains(t, e.err.String(), "dropshelf db rm <coll> <id>... | --from FILE [--force] --yes\n")
}

// Ids given together in one argument, as an unsplit shell variable gives them, are taken apart, a
// repeat counts once, and a word that is no id is named before anything is sent.
func TestDbRmTakesIdsGivenTogether(t *testing.T) {
	s, e := dbEnv(t)
	s.SetDocs("votes", "coll", clitest.Doc{"id": "a", "rev": int64(1)}, clitest.Doc{"id": "b", "rev": int64(1)}, clitest.Doc{"id": "c", "rev": int64(1)}, clitest.Doc{"id": "d", "rev": int64(1)})
	require.Equal(t, ExitUsage, e.run("db", "rm", "coll", "a b", "c,a", "-d", "votes"))
	require.Contains(t, e.err.String(), "db rm deletes 3 documents from coll", "a, b and c, each once")
	require.Equal(t, ExitUsage, e.run("db", "rm", "coll", "a b", "no/good", "--yes", "-d", "votes"))
	require.Contains(t, e.err.String(), `"no/good" is not a document id`)
	require.Len(t, s.Docs("votes", "coll"), 4, "nothing was deleted")
	require.Equal(t, ExitOK, e.run("db", "rm", "coll", "a b\nc", "--yes", "-d", "votes"), e.err.String())
	require.Len(t, s.Docs("votes", "coll"), 1)
}

// db rm deletes nothing without --yes, like rm, db wipe and assets rm.
func TestDbRmAsksForYes(t *testing.T) {
	s, e := dbEnv(t)
	s.SetDocs("votes", "coll", clitest.Doc{"id": "a", "rev": int64(1)}, clitest.Doc{"id": "b", "rev": int64(1)}, clitest.Doc{"id": "c", "rev": int64(1)}, clitest.Doc{"id": "d", "rev": int64(1)})
	require.Equal(t, ExitUsage, e.run("db", "rm", "coll", "a", "b", "c", "-d", "votes"))
	require.Contains(t, e.err.String(), "db rm deletes 3 documents from coll; run it again with --yes")
	require.Len(t, s.Docs("votes", "coll"), 4)
	write(t, e.dir, map[string]string{"four.jsonl": "{\"id\":\"a\"}\n{\"id\":\"b\"}\n{\"id\":\"c\"}\n{\"id\":\"d\"}\n"})
	require.Equal(t, ExitUsage, e.run("db", "rm", "coll", "--from", "four.jsonl", "-d", "votes"))
	require.Contains(t, e.err.String(), "db rm deletes 4 documents from coll")
	require.Equal(t, ExitOK, e.run("db", "rm", "coll", "a", "b", "c", "--yes", "-d", "votes"), e.err.String())
	require.Len(t, s.Docs("votes", "coll"), 1)
}

func TestDbGetQuotesTheID(t *testing.T) {
	s, e := dbEnv(t)
	s.SetDocs("votes", "tasks", clitest.Doc{"id": "42", "rev": int64(1), "title": "answer"})
	require.Equal(t, ExitOK, e.run("db", "get", "tasks", "42", "-d", "votes"), e.err.String())
	require.Contains(t, e.out.String(), `"answer"`)
}

func TestDbPutKeepsLargeNumbersExact(t *testing.T) {
	s, e := dbEnv(t)
	e.stdin = `{"n":9007199254740993}`
	require.Equal(t, ExitOK, e.run("db", "put", "ballots", "b9", "-d", "votes"), e.err.String())
	require.Contains(t, s.ImportBodies[len(s.ImportBodies)-1], "9007199254740993")
}

func TestDbFlagsBeforeTheSubcommand(t *testing.T) {
	s, e := dbEnv(t)
	require.Equal(t, ExitOK, e.run("db", "-d", "votes", "find", "ballots"), e.err.String())
	require.Contains(t, e.out.String(), `"pizza"`)
	require.NotEqual(t, ExitOK, e.run("db", "-d", "votes", "rm", "ballots"), "rm with no ids is not a quiet success")
	require.Equal(t, ExitOK, e.run("db", "-d", "votes", "rm", "ballots", "b1", "--yes"), e.err.String())
	require.Len(t, s.Docs("votes", "ballots"), 1)
}

func TestWhereSplitsAtTheFirstOperator(t *testing.T) {
	for in, want := range map[string]string{"k=YWJj==": "k:eq:YWJj==", "hash>abc==": "hash:gt:abc==", "t=a>b": "t:eq:a>b",
		"n>=3": "n:gte:3", "s!=x": "s:ne:x", "a==b": "a:eq:b"} {
		got, err := apiWhere(in)
		require.NoError(t, err, in)
		require.Equal(t, want, got, in)
	}
}

func TestImportJSONPrintsOneValuePerCollection(t *testing.T) {
	_, e := dbEnv(t)
	write(t, e.dir, map[string]string{"new.jsonl": `{"id":"b3","choice":"curry"}` + "\n"})
	require.Equal(t, ExitOK, e.run("db", "import", "ballots", "new.jsonl", "-d", "votes", "--yes", "--json"), e.err.String())
	dec := json.NewDecoder(strings.NewReader(e.out.String()))
	var first map[string]any
	require.NoError(t, dec.Decode(&first))
	require.Equal(t, true, first["applied"])
	require.False(t, dec.More(), "one report, the applied one")
}

func TestRmOverTheLimitIsUsage(t *testing.T) {
	_, e := dbEnv(t)
	var lines strings.Builder
	for i := range 1001 {
		fmt.Fprintf(&lines, `{"id":"d%d","rev":1}`+"\n", i)
	}
	write(t, e.dir, map[string]string{"big.jsonl": lines.String()})
	require.Equal(t, ExitUsage, e.run("db", "rm", "ballots", "--from", "big.jsonl", "-d", "votes"))
	require.Contains(t, e.err.String(), "1000")
}

func TestAFolderImportAsksForEachCollection(t *testing.T) {
	s, e := dbEnv(t)
	write(t, e.dir, map[string]string{"dump/a.jsonl": `{"id":"a1"}` + "\n", "dump/c.jsonl": `{"id":"c1"}` + "\n"})
	e.terminal, e.stdin = true, "y\ny\n"
	require.Equal(t, ExitOK, e.run("db", "import", "dump", "-d", "votes"), e.err.String())
	require.Len(t, s.Docs("votes", "a"), 1)
	require.Len(t, s.Docs("votes", "c"), 1, "the second answer was read too")
}

func TestDbPutSaysWhatItWrote(t *testing.T) {
	_, e := dbEnv(t)
	e.stdin = `{"n":1}`
	require.Equal(t, ExitOK, e.run("db", "put", "ballots", "b9", "-d", "votes"), e.err.String())
	require.Equal(t, "ballots: 1 created, 0 replaced, 0 unchanged, 0 recreated; 0 conflicts, 0 invalid lines.\n", e.out.String())
}
