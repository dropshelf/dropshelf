package api

import (
	"encoding/json"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/config"
)

// The document is hand-written in openapi.go and the answers are Go structs, and the dashboard's types
// are generated from the document. The route-coverage tests hold the document's paths to the route
// table; nothing else held its schemas to what the handlers send, so a struct could gain or lose a
// field and the dashboard would go on compiling against a shape the server no longer has. These tests
// drive the real handlers and validate each answer against the schema the document declares for that
// operation and status.
//
// The check is strict: every object schema that lists properties refuses properties it does not list,
// so a field the server sends and the document leaves out fails here rather than being invisible to
// the dashboard. The document itself stays open, because a client of the API should tolerate a field
// a newer server adds; the strictness is this test's, applied to a copy.

// contractDoc is the document as plain JSON values, which is what the schema library reads.
func contractDoc(t *testing.T) map[string]any {
	t.Helper()
	doc, err := OpenAPI(origin)
	require.NoError(t, err)
	return jsonCopy(t, doc).(map[string]any)
}

// jsonCopy is v as fresh plain JSON values, sharing nothing with v.
func jsonCopy(t *testing.T, v any) any {
	t.Helper()
	b, err := json.Marshal(v)
	require.NoError(t, err)
	var out any
	require.NoError(t, json.Unmarshal(b, &out))
	return out
}

// strictComponents returns the document's component schemas ready for strict validation: an allOf of
// a reference and an inline object is merged into one object, because a branch that refused the other
// branch's properties would refuse every valid instance, and every object schema with properties then
// refuses the ones it does not name.
func strictComponents(t *testing.T, doc map[string]any) map[string]any {
	t.Helper()
	comps := doc["components"].(map[string]any)["schemas"].(map[string]any)
	out := map[string]any{}
	for name, s := range comps {
		sm := s.(map[string]any)
		parts, ok := sm["allOf"].([]any)
		if !ok {
			out[name] = sm
			continue
		}
		props, required := map[string]any{}, []any{}
		for _, p := range parts {
			pm := p.(map[string]any)
			if ref, ok := pm["$ref"].(string); ok {
				pm = comps[strings.TrimPrefix(ref, "#/components/schemas/")].(map[string]any)
			}
			require.Nil(t, pm["allOf"], "%s: a nested allOf is not merged here", name)
			require.Nil(t, pm["additionalProperties"], "%s: an allOf part's additionalProperties would be lost in the merge", name)
			partProps, ok := pm["properties"].(map[string]any)
			require.True(t, ok, "%s: an allOf part without properties is not merged here", name)
			for k, v := range partProps {
				props[k] = v
			}
			if r, ok := pm["required"].([]any); ok {
				required = append(required, r...)
			}
		}
		out[name] = map[string]any{"type": "object", "properties": props, "required": required}
	}
	for _, s := range out {
		closeObjects(s)
	}
	return out
}

// closeObjects sets unevaluatedProperties to false on every object schema below v that lists
// properties and says nothing itself about the others.
func closeObjects(v any) {
	switch x := v.(type) {
	case map[string]any:
		if _, ok := x["properties"]; ok {
			if _, open := x["additionalProperties"]; !open {
				x["unevaluatedProperties"] = false
			}
		}
		for _, c := range x {
			closeObjects(c)
		}
	case []any:
		for _, c := range x {
			closeObjects(c)
		}
	}
}

// answerSchema resolves the schema the document declares for the body of one operation's answer, or
// nil when that answer declares no body. path is the document's template, /api/v1/drops/{slug}.
func answerSchema(t *testing.T, doc map[string]any, method, path string, status int) *jsonschema.Resolved {
	t.Helper()
	// Closing objects writes into the schemas, so it works on a copy and leaves the caller's document open.
	doc = jsonCopy(t, doc).(map[string]any)
	item, ok := doc["paths"].(map[string]any)[path].(map[string]any)
	require.True(t, ok, "the document has no path %s", path)
	op, ok := item[strings.ToLower(method)].(map[string]any)
	require.True(t, ok, "the document has no %s %s", method, path)
	resp, ok := op["responses"].(map[string]any)[strconv.Itoa(status)].(map[string]any)
	require.True(t, ok, "%s %s declares no %d", method, path, status)
	content, _ := resp["content"].(map[string]any)
	if len(content) == 0 {
		return nil
	}
	require.Len(t, content, 1, "%s %s %d declares more than one body", method, path, status)
	var body map[string]any
	for _, c := range content {
		body = c.(map[string]any)["schema"].(map[string]any)
	}
	root := map[string]any{"$schema": "https://json-schema.org/draft/2020-12/schema", "$defs": strictComponents(t, doc)}
	for k, v := range body {
		root[k] = v
	}
	closeObjects(root)
	b, err := json.Marshal(root)
	require.NoError(t, err)
	b = []byte(strings.ReplaceAll(string(b), "#/components/schemas/", "#/$defs/"))
	var s jsonschema.Schema
	require.NoError(t, json.Unmarshal(b, &s))
	resolved, err := s.Resolve(nil)
	require.NoError(t, err, "%s %s %d", method, path, status)
	return resolved
}

// requireAnswerMatches validates a recorded answer against the document: its status has to be the one
// the step expects, and its body the schema the operation declares for that status. Expecting the
// status is what keeps a step on the answer it was written for: without it, a route that started
// refusing would be validated as the refusal it declares and the step would go on passing.
func requireAnswerMatches(t *testing.T, doc map[string]any, method, path string, want int, rr *httptest.ResponseRecorder) {
	t.Helper()
	require.Equal(t, want, rr.Code, "%s %s: %s", method, path, rr.Body.String())
	s := answerSchema(t, doc, method, path, rr.Code)
	if s == nil {
		require.Zero(t, rr.Body.Len(), "%s %s %d declares no body and sent one: %s", method, path, rr.Code, rr.Body.String())
		return
	}
	var body any
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &body), "%s %s %d: %s", method, path, rr.Code, rr.Body.String())
	require.NoError(t, s.Validate(body), "%s %s %d answered %s", method, path, rr.Code, rr.Body.String())
}

// TestAnswersMatchTheDocument drives the routes the dashboard reads, with every optional part of an
// answer present where the fixture can produce it (files and the database on, a person who has signed
// in and one who has not, a comment, a token, a stored member limit), and holds each answer to the document.
// Each step is a subtest, so one drifted operation does not hide the ones after it.
func TestAnswersMatchTheDocument(t *testing.T) {
	// The instance the production constructor builds, with both platform APIs on, rather than the
	// fixture's hand-made one: what is held to the document has to be what a server sends.
	f := newFixture(t)
	c := config.Default()
	c.Platform.DB.Enabled, c.Platform.Assets.Enabled = true, true
	f.deps.Instance = InstanceFromConfig(c, "test")
	f.h = New(f.deps)
	doc := contractDoc(t)

	// The uploads' own answers, and two versions, so the history has a superseded row beside the live one.
	site := zipOf(t, map[string]string{"index.html": "<h1>lunch</h1>"})
	rr, out := f.do(t, call{method: "POST", path: "/api/v1/drops?type=site&slug=lunch&retention=30d", user: "alice", body: site, contentType: "application/zip"})
	requireAnswerMatches(t, doc, "POST", "/api/v1/drops", 202, rr)
	first := out["deploy"].(map[string]any)["id"].(string)
	f.svc.Wait()
	rr, _ = f.do(t, call{method: "POST", path: "/api/v1/drops/lunch/deploys", user: "alice", body: site, contentType: "application/zip"})
	requireAnswerMatches(t, doc, "POST", "/api/v1/drops/{slug}/deploys", 202, rr)
	f.svc.Wait()
	f.seedDocs(t, "lunch", "votes", 2)
	f.seedAsset(t, "lunch", "FILE1", "ALICE", 10, f.now)

	steps := []struct {
		method, template, path, user, body string
		want                               int
	}{
		{"GET", "/api/v1/me", "/api/v1/me", "alice", "", 200},
		{"GET", "/api/v1/instance", "/api/v1/instance", "alice", "", 200},
		{"GET", "/api/v1/drops", "/api/v1/drops", "alice", "", 200},
		{"GET", "/api/v1/drops/{slug}", "/api/v1/drops/lunch", "alice", "", 200},
		{"PATCH", "/api/v1/drops/{slug}", "/api/v1/drops/lunch", "alice", `{"retention":"60d"}`, 200},
		{"GET", "/api/v1/drops/{slug}/deploys", "/api/v1/drops/lunch/deploys", "alice", "", 200},
		{"GET", "/api/v1/deploys/{id}", "/api/v1/deploys/" + first, "alice", "", 200},
		{"POST", "/api/v1/drops/{slug}/people", "/api/v1/drops/lunch/people", "alice", `{"email":"bob@example.com","role":"editor"}`, 201},
		{"POST", "/api/v1/drops/{slug}/people", "/api/v1/drops/lunch/people", "alice", `{"email":"carol@example.com","role":"viewer"}`, 201},
		{"GET", "/api/v1/drops/{slug}/people", "/api/v1/drops/lunch/people", "alice", "", 200},
		{"POST", "/api/v1/drops/{slug}/comments", "/api/v1/drops/lunch/comments", "bob", `{"body":"nice","changeRequest":true}`, 201},
		{"GET", "/api/v1/drops/{slug}/comments", "/api/v1/drops/lunch/comments", "alice", "", 200},
		{"PUT", "/api/v1/drops/{slug}/like", "/api/v1/drops/lunch/like", "bob", "", 204},
		{"PUT", "/api/v1/drops/{slug}/bookmark", "/api/v1/drops/lunch/bookmark", "bob", "", 204},
		{"GET", "/api/v1/me/bookmarks", "/api/v1/me/bookmarks", "bob", "", 200},
		{"GET", "/api/v1/me/notifications", "/api/v1/me/notifications", "alice", "", 200},
		{"POST", "/api/v1/me/notifications/read", "/api/v1/me/notifications/read", "alice", `{"all":true}`, 204},
		{"GET", "/api/v1/slugs/{slug}", "/api/v1/slugs/lunch", "alice", "", 200},
		{"GET", "/api/v1/slugs/{slug}", "/api/v1/slugs/dinner", "alice", "", 200},
		{"POST", "/api/v1/tokens", "/api/v1/tokens", "alice", `{"name":"ci"}`, 201},
		{"GET", "/api/v1/tokens", "/api/v1/tokens", "alice", "", 200},
		{"GET", "/api/v1/drops/{slug}/db", "/api/v1/drops/lunch/db", "alice", "", 200},
		{"GET", "/api/v1/drops/{slug}/assets", "/api/v1/drops/lunch/assets", "alice", "", 200},
		{"GET", "/api/v1/admin/drops", "/api/v1/admin/drops", "admin", "", 200},
		{"GET", "/api/v1/admin/users", "/api/v1/admin/users", "admin", "", 200},
		{"GET", "/api/v1/users/{id}", "/api/v1/users/ALICE", "bob", "", 200},
		{"GET", "/api/v1/users/{id}/drops", "/api/v1/users/ALICE/drops", "bob", "", 200},
		// A refusal is a document too: the problem body the dashboard reads its message from.
		{"GET", "/api/v1/drops/{slug}", "/api/v1/drops/nothing-here", "alice", "", 404},
	}
	for _, s := range steps {
		t.Run(s.method+" "+s.path, func(t *testing.T) {
			c := call{method: s.method, path: s.path, user: s.user, body: s.body}
			// A write declares JSON whether or not it carries a body, as the dashboard's client does,
			// because the CSRF rule refuses a session's write that does not (internal/auth/middleware.go).
			if s.method != "GET" {
				c.contentType = "application/json"
			}
			rr, _ := f.do(t, c)
			requireAnswerMatches(t, doc, s.method, s.template, s.want, rr)
		})
	}

	// Resolving and reopening name a comment id, which only an answer above carries.
	t.Run("PUT and DELETE /api/v1/drops/lunch/comments/{id}/resolved", func(t *testing.T) {
		_, out := f.do(t, call{method: "GET", path: "/api/v1/drops/lunch/comments", user: "alice"})
		id := out["items"].([]any)[0].(map[string]any)["id"].(string)
		rr, _ := f.do(t, call{method: "PUT", path: "/api/v1/drops/lunch/comments/" + id + "/resolved", user: "alice", contentType: "application/json"})
		requireAnswerMatches(t, doc, "PUT", "/api/v1/drops/{slug}/comments/{id}/resolved", 200, rr)
		rr, _ = f.do(t, call{method: "GET", path: "/api/v1/drops/lunch/comments", user: "alice"})
		requireAnswerMatches(t, doc, "GET", "/api/v1/drops/{slug}/comments", 200, rr)
		rr, _ = f.do(t, call{method: "DELETE", path: "/api/v1/drops/lunch/comments/" + id + "/resolved", user: "alice"})
		requireAnswerMatches(t, doc, "DELETE", "/api/v1/drops/{slug}/comments/{id}/resolved", 200, rr)
	})

	// Reacting names a comment id too, and the listing after it carries the reaction.
	t.Run("PUT and DELETE /api/v1/drops/lunch/comments/{id}/reactions/{emoji}", func(t *testing.T) {
		_, out := f.do(t, call{method: "GET", path: "/api/v1/drops/lunch/comments", user: "alice"})
		id := out["items"].([]any)[0].(map[string]any)["id"].(string)
		rr, _ := f.do(t, call{method: "PUT", path: "/api/v1/drops/lunch/comments/" + id + "/reactions/heart", user: "alice", contentType: "application/json"})
		requireAnswerMatches(t, doc, "PUT", "/api/v1/drops/{slug}/comments/{id}/reactions/{emoji}", 204, rr)
		rr, _ = f.do(t, call{method: "GET", path: "/api/v1/drops/lunch/comments", user: "alice"})
		requireAnswerMatches(t, doc, "GET", "/api/v1/drops/{slug}/comments", 200, rr)
		rr, _ = f.do(t, call{method: "PUT", path: "/api/v1/drops/lunch/comments/" + id + "/reactions/smile", user: "alice", contentType: "application/json"})
		requireAnswerMatches(t, doc, "PUT", "/api/v1/drops/{slug}/comments/{id}/reactions/{emoji}", 400, rr)
		rr, _ = f.do(t, call{method: "DELETE", path: "/api/v1/drops/lunch/comments/" + id + "/reactions/heart", user: "alice"})
		requireAnswerMatches(t, doc, "DELETE", "/api/v1/drops/{slug}/comments/{id}/reactions/{emoji}", 204, rr)
	})

	// An instance with both platform APIs off reports them as off, with no limits, and that answer is
	// held to the document too.
	t.Run("GET /api/v1/instance with the platform off", func(t *testing.T) {
		c.Platform.DB.Enabled, c.Platform.Assets.Enabled = false, false
		f.deps.Instance = InstanceFromConfig(c, "test")
		f.h = New(f.deps)
		rr, out := f.do(t, call{method: "GET", path: "/api/v1/instance", user: "alice"})
		requireAnswerMatches(t, doc, "GET", "/api/v1/instance", 200, rr)
		require.NotContains(t, out["platform"].(map[string]any)["db"], "limits")
	})
}

// TestTheContractCheckRefuses keeps the check above honest: a body with a field the document does not
// name, one missing a required field, one with a null where the document allows none, one with a value
// of the wrong type and one with a value outside an enum all fail.
func TestTheContractCheckRefuses(t *testing.T) {
	doc := contractDoc(t)
	s := answerSchema(t, doc, "GET", "/api/v1/drops/{slug}/db", 200)
	limits := map[string]any{"maxCollectionsPerDrop": 1, "maxDocsPerDrop": 1, "maxDocsPerMemberPerDrop": 1, "maxDocBytes": 1,
		"maxBytesPerDrop": 1, "maxImportBytes": 1, "writesPerMinutePerMember": 1, "maxSubscribersPerDrop": 1, "maxSubscribersPerMember": 1}
	good := func() map[string]any {
		l := map[string]any{}
		for k, v := range limits {
			l[k] = v
		}
		return map[string]any{"docs": 0, "bytes": 0, "collections": []any{}, "limits": l}
	}
	require.NoError(t, s.Validate(good()))

	extra := good()
	extra["surprise"] = true
	require.Error(t, s.Validate(extra), "a field the document does not name")
	nested := good()
	nested["limits"].(map[string]any)["surprise"] = 1
	require.Error(t, s.Validate(nested), "the same, one object down, through a reference")
	missing := good()
	delete(missing, "limits")
	require.Error(t, s.Validate(missing), "a required field left out")
	null := good()
	null["limits"] = nil
	require.Error(t, s.Validate(null), "a null the document does not allow")
	wrongType := good()
	wrongType["docs"] = "many"
	require.Error(t, s.Validate(wrongType), "a string where the document says integer")

	// The merged allOf: a Version is a Deploy and its own fields, and either half alone is refused.
	versions := answerSchema(t, doc, "GET", "/api/v1/drops/{slug}/deploys", 200)
	owner := map[string]any{"id": "A", "email": "a@example.com", "name": "A"}
	version := map[string]any{"id": "D", "version": 1, "status": "live", "fileCount": 1, "totalBytes": 1, "source": "web",
		"createdAt": "2026-10-06T00:00:00Z", "createdBy": owner, "purged": false, "live": true}
	require.NoError(t, versions.Validate(map[string]any{"items": []any{version}}))
	version["status"] = "archived"
	require.Error(t, versions.Validate(map[string]any{"items": []any{version}}), "a status outside the enum")
	version["status"] = "live"
	delete(version, "createdBy")
	require.Error(t, versions.Validate(map[string]any{"items": []any{version}}), "a Version without its own fields")
}
