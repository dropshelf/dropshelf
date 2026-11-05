package serve

import (
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestDropHostLimitsWhoMayFrameIt pins the framing rule: every answer a drop host gives says
// that only the drop itself and the dashboard may frame it. All drops share one site with each other
// and with the dashboard, so the visitor cookie reaches a frame from any of them; without this, any
// member's drop could frame a restricted drop with the reader's access and lay a page over it.
// The dashboard's host is allowed on any port, so a development dashboard served on another port of
// the same host frames drops too; whoever runs another port on that host runs the dashboard.
func TestDropHostLimitsWhoMayFrameIt(t *testing.T) {
	f := newFixture(t, nil, 5<<20)
	f.publish(t, "drop", map[string]string{"index.html": "<h1>hi</h1>"})
	want := "frame-ancestors 'self' https://drop.example.com:*"

	for name, rr := range map[string]*httptest.ResponseRecorder{
		"a served page":       f.get("GET", "drop", "/", nil),
		"the not-found page":  f.get("GET", "nope", "/", nil),
		"a missing path":      f.get("GET", "drop", "/missing", nil),
		"a refused method":    f.get("POST", "drop", "/", nil),
		"a version's preview": f.onVersion("GET", "drop", 1, "/", nil),
	} {
		require.Equal(t, []string{want}, rr.Header()["Content-Security-Policy"], name)
	}
}

func TestFrameAncestorsWithoutADashboard(t *testing.T) {
	require.Equal(t, "frame-ancestors 'self'", frameAncestors(""))
	require.Equal(t, "frame-ancestors 'self' http://drop.localhost:*", frameAncestors("http://drop.localhost:8090"))
}
