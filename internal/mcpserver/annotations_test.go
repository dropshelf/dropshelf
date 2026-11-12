package mcpserver

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/api"
)

// hints is one row of the table: the four annotations a tool must serve, spelled out here rather
// than taken from the shapes in server.go, so changing a shared shape there changes what is served
// and fails here instead of moving the expectation with it.
type hints struct{ readOnly, destructive, idempotent, openWorld bool }

// The table the design fixes. A tool missing from it, or with different hints, fails here, so a
// tool cannot be added without deciding what a client should confirm before calling it.
var wantAnnotations = map[string]hints{
	"list_drops":         {readOnly: true, destructive: false, idempotent: true, openWorld: false},
	"get_drop":           {readOnly: true, destructive: false, idempotent: true, openWorld: false},
	"list_versions":      {readOnly: true, destructive: false, idempotent: true, openWorld: false},
	"list_people":        {readOnly: true, destructive: false, idempotent: true, openWorld: false},
	"get_platform_guide": {readOnly: true, destructive: false, idempotent: true, openWorld: false},
	"deploy_site":        {readOnly: false, destructive: false, idempotent: false, openWorld: false},
	"create_upload":      {readOnly: false, destructive: false, idempotent: false, openWorld: false},
	"publish_version":    {readOnly: false, destructive: false, idempotent: false, openWorld: false},
	"rename_drop":        {readOnly: false, destructive: false, idempotent: false, openWorld: false},
	"set_retention":      {readOnly: false, destructive: false, idempotent: true, openWorld: false},
	"set_visibility":     {readOnly: false, destructive: false, idempotent: true, openWorld: false},
	"describe_drop":      {readOnly: false, destructive: false, idempotent: true, openWorld: false},
	"add_person":         {readOnly: false, destructive: false, idempotent: true, openWorld: false},
	"remove_person":      {readOnly: false, destructive: true, idempotent: true, openWorld: false},
	"delete_drop":        {readOnly: false, destructive: true, idempotent: true, openWorld: false},
	"list_collections":   {readOnly: true, destructive: false, idempotent: true, openWorld: false},
	"list_documents":     {readOnly: true, destructive: false, idempotent: true, openWorld: false},
	"import_collection":  {readOnly: false, destructive: true, idempotent: true, openWorld: false},
	"delete_documents":   {readOnly: false, destructive: true, idempotent: true, openWorld: false},
	"wipe_collection":    {readOnly: false, destructive: true, idempotent: true, openWorld: false},
	"list_comments":      {readOnly: true, destructive: false, idempotent: true, openWorld: false},
	"reply_to_comment":   {readOnly: false, destructive: false, idempotent: false, openWorld: false},
	// Idempotent in each direction: resolving a resolved comment, or reopening an open one, changes nothing.
	"resolve_comment":  {readOnly: false, destructive: false, idempotent: true, openWorld: false},
	"write_drop_files": {readOnly: false, destructive: false, idempotent: false, openWorld: false},
	"list_drop_files":  {readOnly: true, destructive: false, idempotent: true, openWorld: false},
	"read_drop_files":  {readOnly: true, destructive: false, idempotent: true, openWorld: false},
	"get_type_guide":   {readOnly: true, destructive: false, idempotent: true, openWorld: false},
	// The connector tools read through the API; run_query runs a SELECT, uncached, which changes
	// nothing however often it is repeated.
	"list_sources":    {readOnly: true, destructive: false, idempotent: true, openWorld: false},
	"describe_source": {readOnly: true, destructive: false, idempotent: true, openWorld: false},
	"run_query":       {readOnly: true, destructive: false, idempotent: true, openWorld: false},
}

// requireHints fails unless a served tool's annotations are want, with destructiveHint and
// openWorldHint explicit rather than left to their defaults.
func requireHints(t *testing.T, name string, want hints, got *mcp.ToolAnnotations) {
	t.Helper()
	require.NotNil(t, got, name)
	require.Equal(t, want.readOnly, got.ReadOnlyHint, "%s: readOnlyHint", name)
	require.Equal(t, want.idempotent, got.IdempotentHint, "%s: idempotentHint", name)
	require.NotNil(t, got.DestructiveHint, "%s: destructiveHint must be explicit", name)
	require.Equal(t, want.destructive, *got.DestructiveHint, "%s: destructiveHint", name)
	require.NotNil(t, got.OpenWorldHint, "%s: openWorldHint must be explicit", name)
	require.Equal(t, want.openWorld, *got.OpenWorldHint, "%s: openWorldHint", name)
}

// The registered tool table, the served tool list and the annotations table name the same tools,
// and every served tool spells out all four hints. A row added to tools() without a row here fails,
// and so does a tool registered with no annotations or with one hint left implicit.
func TestEveryToolCarriesTheFourAnnotationsFromTheTable(t *testing.T) {
	registered := map[string]bool{}
	on := &server{cfg: Config{Instance: api.InstanceRepr{Platform: api.PlatformRepr{DB: api.PlatformDBRepr{Enabled: true}, Connectors: api.PlatformConnectorsRepr{Enabled: true}}}}}
	for _, spec := range on.tools() {
		_, ok := wantAnnotations[spec.name]
		require.True(t, ok, "tool %s is registered but not in the annotations table", spec.name)
		registered[spec.name] = true
	}
	require.Len(t, registered, len(wantAnnotations), "every row of the annotations table is a registered tool")

	h := newHarnessOpts(t, harnessOpts{db: true, connectors: true})
	s := h.session(t, "alice")
	res, err := s.ListTools(context.Background(), nil)
	require.NoError(t, err)
	require.Empty(t, res.NextCursor, "every tool fits one page")
	seen := map[string]bool{}
	for _, tool := range res.Tools {
		want, ok := wantAnnotations[tool.Name]
		require.True(t, ok, "tool %s is not in the annotations table", tool.Name)
		require.True(t, registered[tool.Name], "tool %s is served but not in the tool table", tool.Name)
		requireHints(t, tool.Name, want, tool.Annotations)
		require.NotEmpty(t, tool.Description, tool.Name)
		seen[tool.Name] = true
	}
	for name := range wantAnnotations {
		require.True(t, seen[name], "tool %s is in the table but not served", name)
	}
	require.Len(t, res.Tools, 30)
}

// Every tool that answers a drop declares the API's Drop schema with references inlined.
// deploy_site answers a drop when it publishes and a draft otherwise, so its Drop is the oneOf
// branch that is not the draft.
func TestDropToolsDeclareTheDropSchema(t *testing.T) {
	h := newHarness(t)
	s := h.session(t, "alice")
	res, err := s.ListTools(context.Background(), nil)
	require.NoError(t, err)
	checked := map[string]bool{}
	for _, tool := range res.Tools {
		switch tool.Name {
		case "get_drop", "rename_drop", "set_retention", "set_visibility", "describe_drop", "publish_version":
			require.NotNil(t, tool.OutputSchema, tool.Name)
			requireDropSchema(t, tool.Name, tool.OutputSchema.(map[string]any))
		case "deploy_site":
			require.NotNil(t, tool.OutputSchema, tool.Name)
			schema := tool.OutputSchema.(map[string]any)
			require.Equal(t, "object", schema["type"], tool.Name)
			branches := schema["oneOf"].([]any)
			require.Len(t, branches, 2, tool.Name)
			var drop, draft map[string]any
			for _, b := range branches {
				branch := b.(map[string]any)
				if _, isDraft := branch["properties"].(map[string]any)["previewUrl"]; isDraft {
					draft = branch
				} else {
					drop = branch
				}
			}
			require.NotNil(t, drop, "deploy_site: a oneOf branch is the Drop")
			require.NotNil(t, draft, "deploy_site: a oneOf branch is the draft")
			requireDropSchema(t, "deploy_site's published branch", drop)
			requireDropSchema(t, "deploy_site's draft drop", draft["properties"].(map[string]any)["drop"].(map[string]any))
		default:
			continue
		}
		b, err := json.Marshal(tool.OutputSchema)
		require.NoError(t, err)
		require.NotContains(t, string(b), "$ref", "%s: references must be inlined", tool.Name)
		checked[tool.Name] = true
	}
	require.Len(t, checked, 7, "every tool that answers a drop is served: %v", checked)
}

func requireDropSchema(t *testing.T, name string, schema map[string]any) {
	t.Helper()
	require.Equal(t, "object", schema["type"], name)
	props := schema["properties"].(map[string]any)
	require.Contains(t, props, "url", name)
	require.Contains(t, props, "visibility", name)
	owner := props["owner"].(map[string]any)
	_, hasRef := owner["$ref"]
	require.False(t, hasRef, "%s: references must be inlined", name)
	require.Equal(t, "object", owner["type"], name)
}

// The data tools exist only where the drop database does (design section 9).
func TestDataToolsFollowTheSwitch(t *testing.T) {
	for _, spec := range (&server{}).tools() {
		require.NotContains(t, []string{"list_collections", "list_documents", "import_collection", "delete_documents", "wipe_collection"}, spec.name)
	}
	res, err := newHarness(t).session(t, "alice").ListTools(context.Background(), nil)
	require.NoError(t, err)
	require.Len(t, res.Tools, 22)
}
