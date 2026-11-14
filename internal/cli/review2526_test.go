package cli

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/cli/clitest"
)

// From the review of Tasks 25 and 26.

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
