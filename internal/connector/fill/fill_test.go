package fill

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/connector"
)

var pStatus = connector.Param{Name: "status", Type: connector.ParamEnum, Values: []string{"open", "done"}}

// A list value fills a whole-value placeholder as a JSON array: what a visitor parameter that is a
// list of strings becomes.
func TestFillListValue(t *testing.T) {
	out, err := Fill(json.RawMessage(`{"teams":"{{viewer_crews}}","n":1}`), nil, map[string]any{"viewer_crews": []string{"a", "b"}}, "body")
	require.NoError(t, err)
	require.JSONEq(t, `{"teams":["a","b"],"n":1}`, string(out))

	out, err = Fill(json.RawMessage(`{"teams":"{{viewer_crews}}"}`), nil, map[string]any{"viewer_crews": []string{}}, "body")
	require.NoError(t, err)
	require.JSONEq(t, `{"teams":[]}`, string(out))
}

// Errors name the mapping they are about, in its own number.
func TestScanNamesTheMapping(t *testing.T) {
	_, err := Scan(json.RawMessage(`[1]`), nil, "body")
	require.EqualError(t, err, "body must be an object")
	_, err = Scan(json.RawMessage(`[1]`), nil, "args")
	require.EqualError(t, err, "args must be an object")

	_, err = Scan(json.RawMessage(`{"a":`), nil, "query")
	require.ErrorContains(t, err, "query is not valid JSON")
	_, err = Scan(json.RawMessage(`{"a":`), nil, "args")
	require.ErrorContains(t, err, "args are not valid JSON")

	big := json.RawMessage(`{"a":"` + strings.Repeat("x", MaxBytes) + `"}`)
	_, err = Scan(big, nil, "body")
	require.ErrorContains(t, err, "body is ")
	require.ErrorContains(t, err, "it may be at most 64 KiB")
	_, err = Scan(big, nil, "args")
	require.ErrorContains(t, err, "they may be at most 64 KiB")
}

func TestScanAndFillAMapping(t *testing.T) {
	u, err := Scan(json.RawMessage(`{"jql":"status = {{status}}","who":"{{viewer_email}}"}`), []connector.Param{pStatus}, "body")
	require.NoError(t, err)
	require.Equal(t, []string{"status"}, u.InText)
	require.Equal(t, []string{"viewer_email"}, u.Viewer)

	out, err := Fill(json.RawMessage(`{"jql":"status = {{status}}"}`), []connector.Param{pStatus}, map[string]any{"status": "open"}, "body")
	require.NoError(t, err)
	require.JSONEq(t, `{"jql":"status = open"}`, string(out))
	require.True(t, InText(connector.ParamEnum))
	require.False(t, InText(connector.ParamString))
}
