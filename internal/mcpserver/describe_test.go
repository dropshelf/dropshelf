package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"sort"
	"testing"
)

func describeForTest(t *testing.T) *Description {
	t.Helper()
	d, err := Describe(context.Background(), DescribeConfig())
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestDescribeListsEveryTool(t *testing.T) {
	d := describeForTest(t)
	s := &server{cfg: DescribeConfig()}
	if got, want := len(d.Tools), len(s.tools()); got != want {
		t.Fatalf("tools = %d, want %d", got, want)
	}
}

func TestToolRequiresCoversEveryTool(t *testing.T) {
	d := describeForTest(t)
	for _, tl := range d.Tools {
		if _, ok := toolRequires[tl.Name]; !ok {
			t.Errorf("toolRequires has no entry for %s", tl.Name)
		}
	}
	for name := range toolRequires {
		found := false
		for _, tl := range d.Tools {
			found = found || tl.Name == name
		}
		if !found {
			t.Errorf("toolRequires names %s, which is not a tool", name)
		}
	}
}

func TestDescribeRequires(t *testing.T) {
	d := describeForTest(t)
	want := map[string]string{"run_query": "connectors", "list_collections": "platform.db", "get_drop": "", "get_browser_link": "auth.browserLinks"}
	seen := map[string]bool{}
	for _, tl := range d.Tools {
		if w, ok := want[tl.Name]; ok {
			seen[tl.Name] = true
			if tl.Requires != w {
				t.Errorf("%s requires %q, want %q", tl.Name, tl.Requires, w)
			}
		}
	}
	for name := range want {
		if !seen[name] {
			t.Errorf("%s is not described: the documentation is generated with every feature on", name)
		}
	}
}

func TestDescribeIsDeterministic(t *testing.T) {
	a, _ := json.Marshal(describeForTest(t))
	b, _ := json.Marshal(describeForTest(t))
	if !bytes.Equal(a, b) {
		t.Fatal("two descriptions differ")
	}
}

func TestDescribeGetDropHasQueries(t *testing.T) {
	d := describeForTest(t)
	for _, tl := range d.Tools {
		if tl.Name != "get_drop" {
			continue
		}
		b, _ := json.Marshal(tl.OutputSchema)
		var s struct {
			Properties map[string]any `json:"properties"`
		}
		_ = json.Unmarshal(b, &s)
		if _, ok := s.Properties["queries"]; !ok {
			t.Fatal("get_drop's output schema has no queries property")
		}
		return
	}
	t.Fatal("no get_drop tool")
}

func TestDescribeSorted(t *testing.T) {
	d := describeForTest(t)
	if !sort.SliceIsSorted(d.Tools, func(i, j int) bool { return d.Tools[i].Name < d.Tools[j].Name }) {
		t.Error("tools are not sorted by name")
	}
	if !sort.SliceIsSorted(d.Resources, func(i, j int) bool { return d.Resources[i].URI < d.Resources[j].URI }) {
		t.Error("resources are not sorted by uri")
	}
	if len(d.Resources) == 0 || len(d.ResourceTemplates) == 0 {
		t.Errorf("resources = %d, templates = %d, want some of each", len(d.Resources), len(d.ResourceTemplates))
	}
}
