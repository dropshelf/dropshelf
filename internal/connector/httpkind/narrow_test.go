package httpkind

import (
	"encoding/json"
	"fmt"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"
)

func value(t *testing.T, s string) any {
	t.Helper()
	var v any
	require.NoError(t, json.Unmarshal([]byte(s), &v))
	return v
}

func TestPick(t *testing.T) {
	doc := value(t, `{"a":{"b":[1,2,{"c":"x"}]},"0":"zero","list":[{"k":1}]}`)
	for path, want := range map[string]string{"": `{"a":{"b":[1,2,{"c":"x"}]},"0":"zero","list":[{"k":1}]}`, "a": `{"b":[1,2,{"c":"x"}]}`, "a.b": `[1,2,{"c":"x"}]`,
		"a.b.1": `2`, "a.b.2.c": `"x"`, "0": `"zero"`, "list.0.k": `1`} {
		got, err := Pick(doc, path)
		require.NoError(t, err, path)
		b, _ := json.Marshal(got)
		require.JSONEq(t, want, string(b), path)
	}
	for _, bad := range []string{"nope", "a.nope", "a.b.9", "a.b.x", "a.b.-1", "a.b.1.c"} {
		_, err := Pick(doc, bad)
		require.Error(t, err, bad)
		require.Contains(t, err.Error(), "pick", bad)
	}
}

func TestCheckPick(t *testing.T) {
	for _, ok := range []string{"", "issues", "data.items", "a.0.b"} {
		require.NoError(t, CheckPick(ok), ok)
	}
	for _, bad := range []string{".", "a..b", ".a", "a.", "a. b", "{{x}}"} {
		require.Error(t, CheckPick(bad), bad)
	}
}

func TestKeep(t *testing.T) {
	js := func(v any) string { b, _ := json.Marshal(v); return string(b) }
	require.JSONEq(t, `{"title":"t","url":"u"}`, js(Keep(value(t, `{"title":"t","url":"u","body":"long"}`), []string{"title", "url", "missing"})))
	require.JSONEq(t, `[{"title":"a"},{"title":"b"},3]`, js(Keep(value(t, `[{"title":"a","x":1},{"title":"b","x":2},3]`), []string{"title"})), "of each object in a list; what is not an object stays")
	require.JSONEq(t, `"s"`, js(Keep(value(t, `"s"`), []string{"title"})))
	require.JSONEq(t, `{"a":1}`, js(Keep(value(t, `{"a":1}`), nil)), "no fields keeps everything")
}

// Keeping a few keys of many small objects costs what is kept, not the length of the list of keys
// times the number of objects.
func TestKeepAllocatesByWhatItKeeps(t *testing.T) {
	fields := make([]string, 4000)
	for i := range fields {
		fields[i] = fmt.Sprintf("field_%d", i)
	}
	items := make([]any, 20000)
	for i := range items {
		items[i] = map[string]any{"id": i}
	}
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	out := Keep(items, append(fields, "id")).([]any)
	runtime.ReadMemStats(&after)
	require.Len(t, out, 20000)
	require.Equal(t, map[string]any{"id": 7}, out[7])
	require.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(64<<20), "20,000 one-key objects are kept in a few megabytes")
}
