package picture

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// fixture is one drop's picture as the dashboard draws it, written by web/src/lib/picture.test.ts.
type fixture struct {
	Slug    string   `json:"slug"`
	Variant string   `json:"variant"`
	Light   []string `json:"light"`
	Dark    []string `json:"dark"`
	Shapes  []struct {
		El      string         `json:"el"`
		Attrs   [][2]string    `json:"attrs"`
		Paint   map[string]int `json:"paint"`
		Opacity *float64       `json:"opacity"`
		Drift   [3]string      `json:"drift"`
	} `json:"shapes"`
}

// The drop host and the dashboard draw one picture for one address, down to the attribute strings.
func TestDrawMatchesTheDashboard(t *testing.T) {
	raw, err := os.ReadFile("../../web/src/lib/picture.fixtures.json")
	require.NoError(t, err)
	var want []fixture
	require.NoError(t, json.Unmarshal(raw, &want))
	require.NotEmpty(t, want)
	for _, w := range want {
		got := Draw(w.Slug)
		require.Equal(t, w.Variant, got.Variant, w.Slug)
		require.Equal(t, w.Light, got.Light, w.Slug)
		require.Equal(t, w.Dark, got.Dark, w.Slug)
		require.Len(t, got.Shapes, len(w.Shapes), w.Slug)
		for i, ws := range w.Shapes {
			gs := got.Shapes[i]
			require.Equal(t, ws.El, gs.El, w.Slug)
			require.Equal(t, ws.Attrs, gs.Attrs, w.Slug)
			slot, fill := ws.Paint["fill"]
			if !fill {
				slot = ws.Paint["stroke"]
			}
			require.Equal(t, fill, gs.Fill, w.Slug)
			require.Equal(t, slot, gs.Slot, w.Slug)
			if ws.Opacity == nil {
				require.Zero(t, gs.Opacity, w.Slug)
			} else {
				require.Equal(t, *ws.Opacity, gs.Opacity, w.Slug)
			}
			require.Equal(t, ws.Drift, [3]string{toFixed1(gs.Drift[0]), toFixed1(gs.Drift[1]), toFixed1(gs.Drift[2])}, w.Slug)
		}
	}
}

func TestJSNumber(t *testing.T) {
	tenth, fifth := 0.1, 0.2 // variables, so the sum is a float64 sum and not an exact constant
	require.Equal(t, "0.30000000000000004", jsNumber(tenth+fifth))
	for in, want := range map[float64]string{90: "90", 12.5: "12.5", 1e-7: "1e-7", -3: "-3", 0: "0"} {
		require.Equal(t, want, jsNumber(in), in)
	}
	for in, want := range map[float64]string{12.25: "12.3", -12.25: "-12.3", 1.04: "1.0", 0: "0.0", 99.96: "100.0"} {
		require.Equal(t, want, toFixed1(in), in)
	}
}

func TestSVG(t *testing.T) {
	s := string(SVG("ask-me"))
	p := Draw("ask-me")
	require.True(t, strings.HasPrefix(s, `<div class="pic" aria-hidden="true" data-variant="`+p.Variant+`" style="--gl0:`+p.Light[0]))
	require.Contains(t, s, `--gd5:`+p.Dark[5])
	require.Contains(t, s, `<svg viewBox="0 0 320 200" preserveAspectRatio="xMidYMid slice" focusable="false">`)
	require.Contains(t, s, `style="fill:var(--gp`)
	require.Contains(t, s, `vector-effect="non-scaling-stroke"`)
	require.NotContains(t, s, "<script")
	require.Equal(t, strings.Count(s, "<g>"), len(p.Shapes))
}
