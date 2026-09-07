package api

import (
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

var refPattern = regexp.MustCompile(`"\$ref":"#/components/schemas/([A-Za-z]+)"`)

func TestOpenAPICoversEveryRouteAndNothingElse(t *testing.T) {
	doc, err := OpenAPI("https://drop.example.com")
	require.NoError(t, err)
	require.Equal(t, "3.1.0", doc["openapi"])
	paths := doc["paths"].(map[string]any)
	routes := (&handlers{}).routes()
	total := 0
	for _, rt := range routes {
		item, ok := paths[rt.path].(map[string]any)
		require.True(t, ok, "no path item for %s", rt.path)
		op, ok := item[strings.ToLower(rt.method)].(map[string]any)
		require.True(t, ok, "no operation for %s %s", rt.method, rt.path)
		require.Equal(t, rt.operationID, op["operationId"])
		require.NotEmpty(t, op["summary"])
		require.NotEmpty(t, op["responses"])
	}
	for _, item := range paths {
		total += len(item.(map[string]any))
	}
	require.Equal(t, len(routes), total, "every operation in the document is a route")

	// Everything referenced exists.
	b, err := json.Marshal(doc)
	require.NoError(t, err)
	schemas := doc["components"].(map[string]any)["schemas"].(map[string]any)
	found := refPattern.FindAllStringSubmatch(string(b), -1)
	require.NotEmpty(t, found, "the document uses $ref, so the check below is not vacuous")
	for _, m := range found {
		require.Contains(t, schemas, m[1], "dangling $ref")
	}
}

func TestOpenAPIJSONAndYAMLAgree(t *testing.T) {
	j, err := OpenAPIJSON("https://drop.example.com")
	require.NoError(t, err)
	require.True(t, json.Valid(j))
	require.True(t, strings.HasSuffix(string(j), "\n"))
	y, err := OpenAPIYAML("https://drop.example.com")
	require.NoError(t, err)
	require.Contains(t, string(y), "url: https://drop.example.com")
	require.Contains(t, string(j), `"url": "https://drop.example.com"`)

	// Both forms are the same document. The YAML is what people read and what a generator consumes,
	// so a description long enough for the emitter to fold, or a value it has to quote, must still
	// parse back to what the JSON says.
	var fromYAML, fromJSON map[string]any
	require.NoError(t, yaml.Unmarshal(y, &fromYAML))
	require.NoError(t, json.Unmarshal(j, &fromJSON))
	a, err := json.Marshal(fromYAML)
	require.NoError(t, err)
	bb, err := json.Marshal(fromJSON)
	require.NoError(t, err)
	require.JSONEq(t, string(bb), string(a))
}

// The checked-in copy is what people read on GitHub and what the CLI in v1 will be generated from,
// so it has to match the code that serves /openapi.json.
func TestCheckedInOpenAPIIsCurrent(t *testing.T) {
	want, err := OpenAPIYAML("https://drop.example.com")
	require.NoError(t, err)
	got, err := os.ReadFile("../../api/openapi.yaml")
	require.NoError(t, err, "api/openapi.yaml is missing; run make openapi")
	require.Equal(t, string(want), string(got), "api/openapi.yaml is stale; run make openapi")
}

// An operation the route table does not mount, or a route with no description, is a document that
// lies about the server. OpenAPI refuses to build one rather than emitting the gap.
func TestOpenAPIRefusesADocumentThatDisagreesWithTheRoutes(t *testing.T) {
	_, err := buildOpenAPI("https://drop.example.com",
		[]route{{"GET", "/api/v1/me", "getMe", nil}, {"GET", "/api/v1/nope", "getNope", nil}},
		map[string]operation{"getMe": {summary: "Current user", responses: object{"200": response("The caller.", nil)}}})
	require.ErrorContains(t, err, "getNope")

	_, err = buildOpenAPI("https://drop.example.com", nil,
		map[string]operation{"getMe": {summary: "Current user"}, "getSite": {summary: "Site"}})
	require.ErrorContains(t, err, "getMe, getSite")
}
