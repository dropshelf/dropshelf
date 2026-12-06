// Package picture draws a drop's picture from its address, as the dashboard does
// (web/src/lib/picture.ts, design-system.md, Drop pictures). Nothing is stored or fetched: the address
// seeds a deterministic random that picks one of four variations, a colour mood and its shades, and
// lays out a handful of shapes. This is a port that draws the same random numbers in the same order
// and formats every number as JavaScript does, so a drop looks the same on its drop host as in the
// dashboard. web/src/lib/picture.fixtures.json, written by the dashboard's code, holds both to that.
package picture

import (
	"fmt"
	"html/template"
	"math"
	"strconv"
	"strings"
)

// W and H are the picture's frame, which the page scales to fit.
const (
	W = 320
	H = 200
)

// Picture is one drop's drawing: its variation, the six palette slots for each theme after the soft
// strength, and its shapes.
type Picture struct {
	Variant string
	Light   []string
	Dark    []string
	Shapes  []Shape
}

// Shape is one SVG element. Attrs keep the dashboard's order. Fill paints the shape with palette slot
// Slot, otherwise it is a thin line in that slot. Opacity 0 means none is set. Drift is the hover
// movement (dx, dy, degrees), which the drop host does not animate but draws to keep the random
// numbers in step.
type Shape struct {
	El      string
	Attrs   [][2]string
	Fill    bool
	Slot    int
	Opacity float64
	Drift   [3]float64
}

var (
	teal  = map[int]string{100: "#CCFBF1", 300: "#5EEAD4", 500: "#14B8A6", 600: "#0D9488", 800: "#115E59", 900: "#134E5A"}
	iris  = map[int]string{100: "#ECE5FE", 300: "#C8B0FE", 500: "#A571FC", 600: "#894BE1", 800: "#5C2E9D", 900: "#41206F"}
	slate = map[int]string{100: "#F1F5F9", 200: "#E2E8F0", 400: "#94A3B8", 600: "#475569", 800: "#1E293B"}
)

const (
	cardLight = "#FFFFFF"
	cardDark  = "#162033"
)

// soft is how far each slot is mixed toward the card: the soft strength the design settled on.
var soft = []float64{0.35, 0.4, 0.4, 0.25, 0, 0.45}

// rng is the dashboard's seeded random: FNV-1a over the seed's UTF-16 units, then mulberry32. Unsigned
// 32-bit arithmetic gives the same bits as JavaScript's Math.imul and its int32 conversions.
func rng(seed string) func() float64 {
	h := uint32(2166136261)
	for _, c := range seed {
		u := uint32(c)
		if c >= 0x10000 {
			u = 0xD800 + uint32(c-0x10000)>>10
		}
		h = (h ^ u) * 16777619
	}
	return func() float64 {
		h += 0x6d2b79f5
		t := h
		t = (t ^ t>>15) * (t | 1)
		t ^= t + (t^t>>7)*(t|61)
		return float64(t^t>>14) / 4294967296
	}
}

// jsRound is Math.round: half up.
func jsRound(x float64) float64 { return math.Floor(x + 0.5) }

// mixHex blends a toward b: t = 0 is a, t = 1 is b.
func mixHex(a, b string, t float64) string {
	pa, _ := strconv.ParseUint(a[1:], 16, 32)
	pb, _ := strconv.ParseUint(b[1:], 16, 32)
	ch := func(sh uint) int {
		return int(jsRound(float64((pa>>sh)&255)*(1-t) + float64((pb>>sh)&255)*t))
	}
	return fmt.Sprintf("#%02X%02X%02X", ch(16), ch(8), ch(0))
}

// basePalette is the drop's six slots before softening; see picture.ts for the rule.
func basePalette(slug string, dark bool) []string {
	r := rng(slug + ":shade")
	choice := []float64{r(), r(), r(), r()}
	pick := func(slot int, a, b string) string {
		if choice[slot] < 0.5 {
			return a
		}
		return b
	}
	mood := []string{"teal", "iris", "duo", "teal", "iris", "slate"}[int(math.Floor(rng(slug+":mood")()*6))]
	if !dark {
		switch mood {
		case "teal":
			return []string{pick(0, teal[800], teal[900]), pick(1, teal[500], teal[600]), teal[300], teal[100], cardLight, pick(2, iris[300], iris[500])}
		case "iris":
			return []string{pick(0, iris[800], iris[900]), pick(1, iris[500], iris[600]), iris[300], iris[100], cardLight, pick(2, teal[300], teal[500])}
		case "duo":
			return []string{slate[800], pick(1, teal[500], teal[600]), pick(2, iris[300], iris[500]), pick(3, teal[100], iris[100]), cardLight, teal[300]}
		}
		return []string{slate[800], pick(1, slate[400], slate[600]), teal[500], slate[200], cardLight, iris[500]}
	}
	switch mood {
	case "teal":
		return []string{teal[100], pick(1, teal[500], teal[600]), teal[300], "#164240", cardDark, pick(2, iris[300], iris[500])}
	case "iris":
		return []string{iris[100], pick(1, iris[500], iris[600]), iris[300], "#3A2C57", cardDark, pick(2, teal[300], teal[500])}
	case "duo":
		return []string{slate[100], pick(1, teal[500], teal[600]), pick(2, iris[300], iris[500]), "#263347", cardDark, teal[300]}
	}
	return []string{slate[100], pick(1, slate[400], slate[600]), teal[300], "#26334A", cardDark, iris[300]}
}

func soften(c []string) []string {
	out := make([]string, len(c))
	for i, x := range c {
		out[i] = mixHex(x, c[4], soft[i])
	}
	return out
}

// jsNumber formats n as JavaScript's String(n) does: the shortest digits that read back as n, in
// decimal from 1e-6 up to 1e21 and in exponent form outside it.
func jsNumber(n float64) string {
	if n == 0 {
		return "0"
	}
	if a := math.Abs(n); a >= 1e-6 && a < 1e21 {
		return strconv.FormatFloat(n, 'f', -1, 64)
	}
	s := strconv.FormatFloat(n, 'e', -1, 64)
	mant, exp, _ := strings.Cut(s, "e")
	sign := exp[:1]
	digits := strings.TrimLeft(exp[1:], "0")
	return mant + "e" + sign + digits
}

// toFixed1 is JavaScript's n.toFixed(1): rounding the exact value of n, with a tie going away from
// zero, where Go's formatting would round it to even.
func toFixed1(n float64) string {
	neg := n < 0
	exact := strconv.FormatFloat(math.Abs(n), 'f', 80, 64)
	whole, frac, _ := strings.Cut(exact, ".")
	tenths, _ := strconv.ParseInt(whole+frac[:1], 10, 64)
	if frac[1] >= '5' {
		tenths++
	}
	s := strconv.FormatInt(tenths/10, 10) + "." + strconv.FormatInt(tenths%10, 10)
	if neg {
		return "-" + s
	}
	return s
}

type rand = func() float64

// shape attaches the hover drift, drawn after the shape's own numbers.
func shape(r rand, s Shape, cx, cy float64) Shape {
	ax := cx - W/2
	ay := cy - H/2
	d := math.Hypot(ax, ay)
	if d == 0 {
		d = 1
	}
	k := 3 + r()*4
	rot := (r() - 0.5) * 5
	s.Drift = [3]float64{(ax / d) * k, (ay / d) * k, rot}
	return s
}

func attrs(kv ...string) [][2]string {
	out := make([][2]string, 0, len(kv)/2)
	for i := 0; i < len(kv); i += 2 {
		out = append(out, [2]string{kv[i], kv[i+1]})
	}
	return out
}

// bau draws one of five geometric shapes: circle, square, half circle, triangle, quarter circle.
func bau(r rand, k int, x, y, z float64, fill bool, slot int) Shape {
	turn := jsRound(r()*4) * 90
	n := jsNumber
	s := Shape{Fill: fill, Slot: slot}
	rotate := func(deg float64) string { return "rotate(" + n(deg) + " " + n(x) + " " + n(y) + ")" }
	switch k {
	case 0:
		s.El, s.Attrs = "circle", attrs("cx", n(x), "cy", n(y), "r", n(z/2))
	case 1:
		s.El, s.Attrs = "rect", attrs("x", n(x-z/2), "y", n(y-z/2), "width", n(z), "height", n(z), "transform", rotate(jsRound(r()*30)))
	case 2:
		s.El, s.Attrs = "path", attrs("d", "M"+n(x-z/2)+" "+n(y)+" A"+n(z/2)+" "+n(z/2)+" 0 0 1 "+n(x+z/2)+" "+n(y)+" Z", "transform", rotate(turn))
	case 3:
		s.El, s.Attrs = "polygon", attrs("points", n(x)+","+n(y-z/2)+" "+n(x+z/2)+","+n(y+z/2)+" "+n(x-z/2)+","+n(y+z/2))
	default:
		s.El, s.Attrs = "path", attrs("d", "M"+n(x)+" "+n(y)+" L"+n(x+z)+" "+n(y)+" A"+n(z)+" "+n(z)+" 0 0 1 "+n(x)+" "+n(y+z)+" Z", "transform", rotate(turn))
	}
	return s
}

// blob draws a soft closed shape through n points around a centre, smoothed with quadratic curves.
// With radii given it draws no random numbers.
func blob(r rand, cx, cy, rad, jitter float64, n int, radii []float64) string {
	rs := radii
	if rs == nil {
		rs = make([]float64, n)
		for i := range rs {
			rs[i] = 0.72 + r()*jitter
		}
	}
	pts := make([][2]float64, n)
	for i, k := range rs {
		a := float64(i) / float64(n) * math.Pi * 2
		pts[i] = [2]float64{cx + math.Cos(a)*rad*k, cy + math.Sin(a)*rad*k}
	}
	f := toFixed1
	var b strings.Builder
	b.WriteString("M" + f((pts[0][0]+pts[n-1][0])/2) + " " + f((pts[0][1]+pts[n-1][1])/2))
	for i := 0; i < n; i++ {
		a, c := pts[i], pts[(i+1)%n]
		b.WriteString(" Q" + f(a[0]) + " " + f(a[1]) + " " + f((a[0]+c[0])/2) + " " + f((a[1]+c[1])/2))
	}
	return b.String() + "Z"
}

func scatter(r rand) []Shape {
	var out []Shape
	n := 4
	if r() < 0.5 {
		n = 5
	}
	for i := 0; i < n; i++ {
		x := 30 + r()*(W-60)
		y := 25 + r()*(H-50)
		z := 40 + r()*70
		k := int(math.Floor(r() * 5))
		c := []int{1, 2, 0}[i%3]
		fill, slot := i%2 == 0, c
		if i == 0 {
			slot = 3
		}
		out = append(out, shape(r, bau(r, k, x, y, z, fill, slot), x, y))
	}
	return out
}

func overlap(r rand) []Shape {
	var out []Shape
	for i := 0; i < 3; i++ {
		x := 60 + r()*200
		y := 40 + r()*120
		z := 120 + r()*60
		k := int(math.Floor(r() * 5))
		fill, slot := i == 0, []int{1, 0, 2}[i]
		if fill {
			slot = 3
		}
		out = append(out, shape(r, bau(r, k, x, y, z, fill, slot), x, y))
	}
	return out
}

func loops(r rand) []Shape {
	var out []Shape
	for i := 0; i < 4; i++ {
		cx := 50 + r()*220
		cy := 40 + r()*120
		rad := 50 + r()*45
		d := blob(r, cx, cy, rad, 0.42, 8, nil)
		s := Shape{El: "path", Attrs: attrs("d", d)}
		if i < 2 {
			s.Fill, s.Slot, s.Opacity = true, []int{3, 2}[i], 0.75
		} else {
			s.Slot = []int{1, 0}[i-2]
		}
		out = append(out, shape(r, s, cx, cy))
	}
	return out
}

func single(r rand) []Shape {
	cx := 130 + r()*60
	cy := 95 + r()*10
	radii := make([]float64, 8)
	for i := range radii {
		radii[i] = 0.72 + r()*0.42
	}
	var out []Shape
	out = append(out, shape(r, Shape{El: "path", Attrs: attrs("d", blob(r, cx, cy, 78, 0, 8, radii)), Fill: true, Slot: 3}, cx, cy))
	out = append(out, shape(r, Shape{El: "path", Attrs: attrs("d", blob(r, cx+12, cy-8, 78, 0, 8, radii)), Slot: 1}, cx, cy))
	sx := cx + 96 + r()*20
	sy := cy - 40 + r()*70
	out = append(out, shape(r, Shape{El: "path", Attrs: attrs("d", blob(r, sx, sy, 14, 0.42, 8, nil)), Fill: true, Slot: 2}, sx, sy))
	return out
}

var variants = []struct {
	name string
	draw func(rand) []Shape
}{{"scatter", scatter}, {"overlap", overlap}, {"loops", loops}, {"single", single}}

// Draw draws a drop's picture from its address, the same every time.
func Draw(slug string) Picture {
	v := variants[int(math.Floor(rng(slug+":variant")()*4))]
	return Picture{
		Variant: v.name,
		Light:   soften(basePalette(slug, false)),
		Dark:    soften(basePalette(slug, true)),
		Shapes:  v.draw(rng(slug + ":shapes")),
	}
}

// SVG is the picture as the page draws it: DropPicture's markup without the hover drift. Both themes'
// colours ride on CSS variables (--gl and --gd); the page maps --gp to one set or the other.
func SVG(slug string) template.HTML {
	p := Draw(slug)
	var b strings.Builder
	b.WriteString(`<div class="pic" aria-hidden="true" data-variant="` + p.Variant + `" style="`)
	for i, c := range p.Light {
		fmt.Fprintf(&b, "--gl%d:%s;", i, c)
	}
	for i, c := range p.Dark {
		fmt.Fprintf(&b, "--gd%d:%s;", i, c)
	}
	b.WriteString(`"><svg viewBox="0 0 320 200" preserveAspectRatio="xMidYMid slice" focusable="false">`)
	for _, s := range p.Shapes {
		b.WriteString("<g><" + s.El)
		for _, kv := range s.Attrs {
			b.WriteString(" " + kv[0] + `="` + template.HTMLEscapeString(kv[1]) + `"`)
		}
		if s.Fill {
			fmt.Fprintf(&b, ` style="fill:var(--gp%d)"`, s.Slot)
		} else {
			fmt.Fprintf(&b, ` fill="none" style="stroke:var(--gp%d)" stroke-width="1.25" vector-effect="non-scaling-stroke" stroke-linejoin="round" stroke-linecap="round"`, s.Slot)
		}
		if s.Opacity != 0 {
			b.WriteString(` opacity="` + jsNumber(s.Opacity) + `"`)
		}
		b.WriteString("></" + s.El + "></g>")
	}
	b.WriteString("</svg></div>")
	return template.HTML(b.String()) //nolint:gosec // numbers and colours drawn here, every value escaped
}
