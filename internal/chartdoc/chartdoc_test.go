package chartdoc

import (
	"testing"

	"github.com/stretchr/testify/require"
)

const values = `# A file header, not a description.

image:
  # A note for maintainers, not published.
  # -- The image tag. Empty means the
  # chart's appVersion.
  tag: ""
# -- How many pods run.
replicaCount: 2
# -- (object) Annotations, free-form.
annotations:
  example.com/a: "1"
# -- (integer or string) A count or a percentage.
minAvailable: 1
`

func TestParseDocumentsEveryKey(t *testing.T) {
	doc, schema, err := Parse([]byte(values))
	require.NoError(t, err)

	require.Equal(t, []Section{{Key: "image"}}, doc.Sections)
	require.Equal(t, []Value{
		{Key: "image.tag", Type: "string", Default: "", Description: "The image tag. Empty means the chart's appVersion."},
		{Key: "replicaCount", Type: "integer", Default: 2, Description: "How many pods run."},
		{Key: "annotations", Type: "object", Default: map[string]any{"example.com/a": "1"}, Description: "Annotations, free-form."},
		{Key: "minAvailable", Type: "integer or string", Default: 1, Description: "A count or a percentage."},
	}, doc.Values)

	props := schema["properties"].(map[string]any)
	require.Equal(t, false, schema["additionalProperties"])
	require.Equal(t, false, props["image"].(map[string]any)["additionalProperties"])
	require.Equal(t, "integer", props["replicaCount"].(map[string]any)["type"])
	// An open map is an object with no rule on its keys.
	require.NotContains(t, props["annotations"].(map[string]any), "additionalProperties")
	require.Equal(t, []string{"integer", "string"}, props["minAvailable"].(map[string]any)["type"])
	// A parent chart's global, and the removed persistence block the chart's own guard answers.
	require.Contains(t, props, "global")
	require.Contains(t, props, "persistence")
}

func TestParseNamesEveryUndocumentedKey(t *testing.T) {
	_, _, err := Parse([]byte("a: 1\nb:\n  # just a note\n  c: x\n"))
	require.ErrorContains(t, err, `a (line 1) has no "# --" description`)
	require.ErrorContains(t, err, `b.c (line 4) has no "# --" description`)
}

func TestParseNeedsATypeForANullDefault(t *testing.T) {
	_, _, err := Parse([]byte("# -- Something.\na: null\n"))
	require.ErrorContains(t, err, "must open with its type")

	_, _, err = Parse([]byte("# -- (text) Something.\na: x\n"))
	require.ErrorContains(t, err, `unknown type "text"`)
}

func TestParseExample(t *testing.T) {
	ex, err := ParseExample("gke.yaml", []byte("# GKE with Workload Identity.\n# The pods reach the bucket\n# as a service account.\nconfig: {}\n"))
	require.NoError(t, err)
	require.Equal(t, "GKE with Workload Identity", ex.Title)
	require.Equal(t, "The pods reach the bucket as a service account.", ex.Description)

	_, err = ParseExample("bare.yaml", []byte("config: {}\n"))
	require.ErrorContains(t, err, "open with a comment")
}
