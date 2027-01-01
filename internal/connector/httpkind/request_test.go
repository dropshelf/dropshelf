package httpkind

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/connector"
)

var (
	pID     = connector.Param{Name: "id", Type: connector.ParamInt}
	pName   = connector.Param{Name: "name", Type: connector.ParamString}
	pStatus = connector.Param{Name: "status", Type: connector.ParamEnum, Values: []string{"open", "done"}}
)

func def(path string) connector.HTTPDef { return connector.HTTPDef{Method: "GET", Path: path} }

func TestScanPath(t *testing.T) {
	d := def("/p/{{name}}/issues")
	u, err := Scan(d, []connector.Param{pName})
	require.NoError(t, err, "a free string may fill a whole path segment")
	require.Equal(t, []string{"name"}, u.Whole)

	_, err = Scan(def("/p/{{nope}}"), []connector.Param{pName})
	require.ErrorContains(t, err, "{{nope}}")

	u, err = Scan(def("/p/{{viewer_id}}"), nil)
	require.NoError(t, err)
	require.Equal(t, []string{"viewer_id"}, u.Viewer)

	_, err = Scan(def("/p/{{viewer_nothing}}"), nil)
	require.Error(t, err, "a visitor parameter nobody fills")
}

func TestScanAllParts(t *testing.T) {
	d := connector.HTTPDef{Method: "POST", Path: "/p/{{id}}/search",
		Query: json.RawMessage(`{"state":"{{status}}"}`), Body: json.RawMessage(`{"jql":"status = {{status}}","who":"{{viewer_email}}"}`)}
	u, err := Scan(d, []connector.Param{pID, pStatus, pName})
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"id", "status"}, u.Whole)
	require.Equal(t, []string{"status"}, u.InText)
	require.Equal(t, []string{"viewer_email"}, u.Viewer)
	require.Equal(t, []string{"name"}, u.Unused, "declared and used nowhere")

	d.Body = json.RawMessage(`{"jql":"name = '{{name}}'"}`)
	_, err = Scan(d, []connector.Param{pID, pStatus, pName})
	require.ErrorContains(t, err, "free string", "a free string inside text is refused in a body as in a tool call")
	d.Body, d.Query = nil, json.RawMessage(`{"q":"name:{{name}}"}`)
	_, err = Scan(d, []connector.Param{pID, pStatus, pName})
	require.ErrorContains(t, err, "free string", "and in a query value")
}

func TestScanRefusesAListInThePath(t *testing.T) {
	connector.RegisterViewerParam(connector.ViewerParam{Name: "viewer_crews", List: true, Value: func(connector.Viewer) any { return []string{"a", "b"} }})
	_, err := Scan(def("/teams/{{viewer_crews}}"), nil)
	require.ErrorContains(t, err, "a list")
	_, err = Scan(connector.HTTPDef{Method: "GET", Path: "/teams", Query: json.RawMessage(`{"team":"{{viewer_crews}}"}`)}, nil)
	require.NoError(t, err, "a list fills a query value")
}

func TestFillRequestPath(t *testing.T) {
	fill := func(v any) (Request, error) {
		return FillRequest(def("/p/{{name}}/issues"), []connector.Param{pName}, map[string]any{"name": v})
	}
	r, err := fill("12")
	require.NoError(t, err)
	require.Equal(t, "GET", r.Method)
	require.Equal(t, "/p/12/issues", r.Path)
	r, err = fill("a b")
	require.NoError(t, err)
	require.Equal(t, "/p/a%20b/issues", r.Path)
	r, err = fill("ü%?#")
	require.NoError(t, err)
	require.Equal(t, "/p/%C3%BC%25%3F%23/issues", r.Path, "every character that could end the segment is escaped")

	for _, bad := range []string{"", ".", "..", "a/b", `a\b`, "/", `\`} {
		_, err := fill(bad)
		var pe *connector.ParamError
		require.True(t, errors.As(err, &pe), "%q is refused as a parameter error: %v", bad, err)
		require.Equal(t, "name", pe.Name)
	}

	r, err = FillRequest(def("/p/{{id}}"), []connector.Param{pID}, map[string]any{"id": int64(42)})
	require.NoError(t, err)
	require.Equal(t, "/p/42", r.Path)
	_, err = FillRequest(def("/p/{{id}}"), []connector.Param{pID}, map[string]any{})
	require.Error(t, err, "no value")
}

func TestFillRequestQueryAndBody(t *testing.T) {
	d := connector.HTTPDef{Method: "POST", Path: "/search",
		Query: json.RawMessage(`{"labels":["bug","{{status}}"],"per_page":100,"state":"{{status}}","strict":true,"team":"{{viewer_crews}}"}`),
		Body:  json.RawMessage(`{"max":"{{id}}","jql":"status = {{status}}","teams":"{{viewer_crews}}"}`)}
	r, err := FillRequest(d, []connector.Param{pID, pStatus}, map[string]any{"id": int64(5), "status": "open", "viewer_crews": []string{"a", "b"}})
	require.NoError(t, err)
	require.Equal(t, []string{"bug", "open"}, r.Query["labels"], "a list is one parameter per item, in order")
	require.Equal(t, []string{"100"}, r.Query["per_page"])
	require.Equal(t, []string{"open"}, r.Query["state"])
	require.Equal(t, []string{"true"}, r.Query["strict"])
	require.Equal(t, []string{"a", "b"}, r.Query["team"], "a list-valued visitor parameter is repeated")
	require.Equal(t, "labels=bug&labels=open&per_page=100&state=open&strict=true&team=a&team=b", r.Query.Encode())
	require.JSONEq(t, `{"max":5,"jql":"status = open","teams":["a","b"]}`, string(r.Body), "a whole value keeps its type")

	r, err = FillRequest(def("/items"), nil, nil)
	require.NoError(t, err)
	require.Empty(t, r.Query)
	require.Nil(t, r.Body)
}

func TestHash(t *testing.T) {
	base := connector.HTTPDef{Method: "GET", Path: "/p/{{id}}", Query: json.RawMessage(`{"a":1,"b":"{{status}}"}`), Pick: "items", Fields: []string{"title"}}
	ps := []connector.Param{pID, pStatus}
	h := Hash("S1", base, ps)
	same := base
	same.Query = json.RawMessage(`{ "b":"{{status}}", "a":1 }`)
	require.Equal(t, h, Hash("S1", same, ps), "key order and spacing do not change a call")
	require.Equal(t, h, Hash("S1", base, []connector.Param{pStatus, pID}), "nor the order parameters are declared in")

	change := func(f func(d *connector.HTTPDef)) string { d := base; f(&d); return Hash("S1", d, ps) }
	wider := pStatus
	wider.Values = []string{"open", "done", "all"}
	seen := map[string]string{"the call": h}
	for name, other := range map[string]string{
		"another source":   Hash("S2", base, ps),
		"another method":   change(func(d *connector.HTTPDef) { d.Method = "POST" }),
		"another path":     change(func(d *connector.HTTPDef) { d.Path = "/q/{{id}}" }),
		"another query":    change(func(d *connector.HTTPDef) { d.Query = json.RawMessage(`{"a":2,"b":"{{status}}"}`) }),
		"a body":           change(func(d *connector.HTTPDef) { d.Body = json.RawMessage(`{"a":1}`) }),
		"another pick":     change(func(d *connector.HTTPDef) { d.Pick = "data" }),
		"other fields":     change(func(d *connector.HTTPDef) { d.Fields = []string{"title", "body"} }),
		"a wider enum":     Hash("S1", base, []connector.Param{pID, wider}),
		"a moved boundary": Hash("S1/p", connector.HTTPDef{Method: "GET", Path: "/{{id}}", Query: base.Query, Pick: "items", Fields: []string{"title"}}, ps),
	} {
		for was, x := range seen {
			require.NotEqual(t, x, other, "%s hashes as %s", name, was)
		}
		seen[name] = other
	}
}

// A visitor's value for a path segment is held to what a written segment is held to: it may not
// be read as a dot segment by a system that decodes again, drops ;parameters or trims.
func TestFillRequestRefusesValuesThatCouldBeReadTwoWays(t *testing.T) {
	for _, bad := range []string{"%2e%2e", "%2E%2e", "%252e%252e", "..;", "..;x", ".;", ".. ", " ..", " ", "..\x00", "a\x00b", "a\r\nb", "a\tb", "\x7f", "%2f", "%5C", "%c0%ae%c0%ae",
		"\uff0e\uff0e", "\u2025", "a\uff0fb", "%00"} {
		_, err := FillRequest(def("/p/{{name}}/issues"), []connector.Param{pName}, map[string]any{"name": bad})
		var pe *connector.ParamError
		require.True(t, errors.As(err, &pe), "%q is refused as a parameter error: %v", bad, err)
	}
	for _, ok := range []string{"50%", "a;b", "a.b", "..b", "café", "group-1", "a b", "100%25"} {
		_, err := FillRequest(def("/p/{{name}}/issues"), []connector.Param{pName}, map[string]any{"name": ok})
		require.NoError(t, err, ok)
	}
}

// What is sent is what was checked: the path goes on the wire byte for byte.
func TestFilledPathIsSentAsItIs(t *testing.T) {
	for _, v := range []string{"12", "a b", "ü", "a;b", "50%", "x?y#z", "a+b", "a:b@c", "~a.b-c_d"} {
		r, err := FillRequest(def("/p/{{name}}/issues"), []connector.Param{pName}, map[string]any{"name": v})
		require.NoError(t, err, v)
		u, err := url.Parse("https://api.example.com/base" + r.Path)
		require.NoError(t, err, v)
		require.Equal(t, "/base"+r.Path, u.EscapedPath(), v)
		req, err := http.NewRequest("GET", u.String(), nil)
		require.NoError(t, err)
		require.Equal(t, "/base"+r.Path, req.URL.RequestURI(), v)
		require.Empty(t, req.URL.RawQuery, "a value never starts a query: %s", v)
		require.Empty(t, req.URL.Fragment)
	}
}

func TestFillRequestHoldsPathValuesToTheirParameters(t *testing.T) {
	_, err := FillRequest(def("/p/{{nope}}"), nil, map[string]any{"nope": "x"})
	require.Error(t, err, "a name nobody declared fills nothing")
	_, err = FillRequest(def("/p/{{id}}"), []connector.Param{pID}, map[string]any{"id": nil})
	require.Error(t, err)
	_, err = FillRequest(def("/p/{{id}}"), []connector.Param{pID}, map[string]any{"id": "12"})
	require.Error(t, err, "a value of another type than its parameter's")
	_, err = FillRequest(def("/p/{{id}}"), []connector.Param{pID}, map[string]any{"id": []any{"a"}})
	require.Error(t, err)
}

// A visitor in no crew is not sent with the filter left off: that would answer with everyone's.
func TestFillRequestRefusesAnEmptyListInAQuery(t *testing.T) {
	d := connector.HTTPDef{Method: "GET", Path: "/teams", Query: json.RawMessage(`{"team":"{{viewer_crews}}"}`)}
	for _, none := range []any{[]string{}, []string(nil)} {
		_, err := FillRequest(d, nil, map[string]any{"viewer_crews": none})
		var pe *connector.ParamError
		require.True(t, errors.As(err, &pe), "an empty list is refused: %v", err)
		require.Equal(t, "viewer_crews", pe.Name)
	}
	body := connector.HTTPDef{Method: "POST", Path: "/teams", Body: json.RawMessage(`{"teams":"{{viewer_crews}}"}`)}
	r, err := FillRequest(body, nil, map[string]any{"viewer_crews": []string{}})
	require.NoError(t, err, "a body says an empty list as an empty list")
	require.JSONEq(t, `{"teams":[]}`, string(r.Body))
}

func TestScanRefusesAListInsideAQueryList(t *testing.T) {
	_, err := Scan(connector.HTTPDef{Method: "GET", Path: "/teams", Query: json.RawMessage(`{"team":["{{viewer_crews}}"]}`)}, nil)
	require.ErrorContains(t, err, "a list")
	_, err = Scan(connector.HTTPDef{Method: "POST", Path: "/teams", Body: json.RawMessage(`{"team":["{{viewer_crews}}"]}`)}, nil)
	require.NoError(t, err, "a body nests as JSON does")
}

func TestQueryValuesCannotAddParameters(t *testing.T) {
	d := connector.HTTPDef{Method: "GET", Path: "/items", Query: json.RawMessage(`{"q":"{{name}}"}`)}
	r, err := FillRequest(d, []connector.Param{pName}, map[string]any{"name": "a&b=c#d?e"})
	require.NoError(t, err)
	require.Equal(t, "q=a%26b%3Dc%23d%3Fe", r.Query.Encode())
}

func TestHashChangesWithAParametersTypeAndNotWithEmptyFields(t *testing.T) {
	d := connector.HTTPDef{Method: "GET", Path: "/p/{{id}}"}
	asString := pID
	asString.Type = connector.ParamString
	require.NotEqual(t, Hash("S1", d, []connector.Param{pID}), Hash("S1", d, []connector.Param{asString}))
	withEmpty := d
	withEmpty.Fields = []string{}
	require.Equal(t, Hash("S1", d, nil), Hash("S1", withEmpty, nil), "no fields and an empty list of them are one call")
}

func TestScanErrorsInAFixedOrder(t *testing.T) {
	d := connector.HTTPDef{Method: "POST", Path: "/p", Query: json.RawMessage(`{"a":"{{nope1}}"}`), Body: json.RawMessage(`{"a":"{{nope2}}"}`)}
	first := ""
	for range 20 {
		_, err := Scan(d, nil)
		require.Error(t, err)
		if first == "" {
			first = err.Error()
		}
		require.Equal(t, first, err.Error(), "the same file gives the same refusal every time")
	}
	require.Contains(t, first, "query")
}

// The address a call is sent to has a size of its own: a placeholder used many times in a path, or
// a long name sent once for each item of a list, cannot grow it past what a server takes.
func TestFillRequestHoldsTheAddressToASize(t *testing.T) {
	long := strings.Repeat("v", 900)
	path := "/a" + strings.Repeat("/{{id}}", 40)
	_, err := FillRequest(connector.HTTPDef{Method: "GET", Path: path}, []connector.Param{{Name: "id", Type: connector.ParamString}}, map[string]any{"id": long})
	var pe *connector.ParamError
	require.ErrorAs(t, err, &pe)
	require.Contains(t, pe.Error(), "longer than")

	list := make([]any, 400)
	for i := range list {
		list[i] = "x"
	}
	raw, _ := json.Marshal(map[string]any{strings.Repeat("k", 200): list})
	_, err = FillRequest(connector.HTTPDef{Method: "GET", Path: "/a", Query: raw}, nil, nil)
	require.ErrorAs(t, err, &pe)
	require.Contains(t, pe.Error(), "longer than")

	// An ordinary call is nowhere near it.
	_, err = FillRequest(connector.HTTPDef{Method: "GET", Path: "/a/{{id}}", Query: json.RawMessage(`{"state":"open","label":["a","b"]}`)}, []connector.Param{{Name: "id", Type: connector.ParamString}}, map[string]any{"id": "42"})
	require.NoError(t, err)
}

// The size holds for a path that is long as it was written, with no placeholder and no query.
func TestFillRequestHoldsAWrittenPathToASize(t *testing.T) {
	long := "/a/" + strings.Repeat("x", MaxAddressBytes)
	_, err := FillRequest(connector.HTTPDef{Method: "GET", Path: long}, nil, nil)
	require.ErrorContains(t, err, "longer than 16 KiB")
	_, err = FillRequest(connector.HTTPDef{Method: "GET", Path: "/{{id}}" + long}, []connector.Param{{Name: "id", Type: connector.ParamString}}, map[string]any{"id": "7"})
	require.ErrorContains(t, err, "longer than 16 KiB")
}
