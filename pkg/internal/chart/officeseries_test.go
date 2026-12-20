package chart

import (
	"cmp"
	"context"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestDims_OfficeDeletedAxisSharesTheFirstScale holds a group whose value
// axis is deleted to the first group's value axis under OfficeRules, and
// to a scale of its own under LibreOffice's.
func TestDims_OfficeDeletedAxisSharesTheFirstScale(t *testing.T) {
	for _, tc := range []struct {
		rules Rules
		want  int
	}{{OfficeRules, 1}, {LibreOfficeRules, 2}} {
		c := barChart(1, 2)
		c.Rules = tc.rules
		sec := &Axis{Kind: ValueAxis, Position: AxisLeft, Deleted: true, Min: math.NaN(), Max: math.NaN(), MajorUnit: math.NaN(), MinorUnit: math.NaN()}
		c.Axes = append(c.Axes, sec)
		c.Groups = append(c.Groups, &Group{Kind: Line, XAxis: 0, YAxis: 2, Series: []*Series{{Values: Data{Values: nums(4, 3), Cached: true}}}})
		rd := &renderer{ctx: context.Background(), fonts: ahem(t), c: c, page: chartRect}
		_, ys, yOf := rd.dims(c.Groups[0])
		if len(ys) != tc.want {
			t.Fatalf("rules %v: %d value dimensions, want %d", tc.rules, len(ys), tc.want)
		}
		if tc.want == 1 && (yOf[c.Groups[1]] != ys[0] || ys[0].hi != 4) {
			t.Errorf("rules %v: the line is not drawn on the first axis, its range %v to %v", tc.rules, ys[0].lo, ys[0].hi)
		}
	}
}

// bubbleChart returns a bubble chart of one red series with the given
// sizes at x 1, 2, ... and y 1, 2, ..., its axes unlabelled.
func bubbleChart(rules Rules, sizes ...float64) *Chart {
	var xs, ys []float64
	for i := range sizes {
		xs, ys = append(xs, float64(i+1)), append(ys, float64(i+1))
	}
	ax := plainAxes()
	ax[0].Kind = ValueAxis
	ax[0].Position = AxisBottom
	return &Chart{
		Rules: rules,
		Axes:  ax,
		Groups: []*Group{{Kind: Bubble, BubbleScale: 100, XAxis: 0, YAxis: 1, Series: []*Series{{
			Categories: Data{Values: nums(xs...), Cached: true},
			Values:     Data{Values: nums(ys...), Cached: true},
			Sizes:      Data{Values: nums(sizes...), Cached: true},
			Fill:       &Paint{Color: red},
		}}}},
	}
}

// TestRender_OfficeBubbleSizes holds the largest bubble of an untitled
// Office chart without a legend to 0.2307 of the chart's smaller side less
// 2.4 pt across, whatever its plot area, the others by the square root of
// their sizes, or by their sizes under sizeRepresents w; LibreOffice's
// largest is half the plot area's smaller side.
func TestRender_OfficeBubbleSizes(t *testing.T) {
	widths := func(c *Chart) []float64 {
		var out []float64
		for _, p := range paths(Render(context.Background(), ahem(t), c, chartRect), red) {
			out = append(out, bounds(p).Width)
		}
		slices.Sort(out)
		return out
	}
	office := widths(bubbleChart(OfficeRules, 1, 4))
	lo := widths(bubbleChart(LibreOfficeRules, 1, 4))
	if len(office) != 2 || len(lo) != 2 {
		t.Fatalf("got %d and %d bubbles, want 2 each", len(office), len(lo))
	}
	if want := 0.2307*math.Min(float64(chartRect.Width), float64(chartRect.Height)) - 2.4; math.Abs(office[1]-want) > 0.01 {
		t.Errorf("Office's largest bubble is %.2f pt across, want %.2f", office[1], want)
	}
	if r := office[0] / office[1]; math.Abs(r-0.5) > 0.01 {
		t.Errorf("a bubble of a quarter the size is %.3f as wide, want 0.5", r)
	}
	c := bubbleChart(OfficeRules, 1, 4)
	c.Groups[0].BubbleWidth = true
	if w := widths(c); len(w) != 2 || math.Abs(w[0]/w[1]-0.25) > 0.01 {
		t.Errorf("sized by width: %v, want the small one a quarter as wide", w)
	}
}

// TestRender_OfficeBubbleScale holds Office's largest bubble at a bubble
// scale to the probe's share of its size at 100: 0.5655 at 50, 2.053 at
// 300; LibreOffice's grows in proportion to the scale.
//
// # Corpus evidence
//
//   - probe, xlsx: the size-4 bubble 17.62 and 63.97 pt across at scales
//     50 and 300 against 31.16 at 100.
func TestRender_OfficeBubbleScale(t *testing.T) {
	largest := func(rules Rules, scale float64) float64 {
		c := bubbleChart(rules, 1, 4)
		c.Groups[0].BubbleScale = scale
		w := 0.0
		for _, p := range paths(Render(context.Background(), ahem(t), c, chartRect), red) {
			w = math.Max(w, bounds(p).Width)
		}
		return w
	}
	full := largest(OfficeRules, 100)
	for _, tt := range []struct{ scale, want float64 }{{50, 17.62 / 31.16}, {300, 63.97 / 31.16}} {
		if r := largest(OfficeRules, tt.scale) / full; math.Abs(r-tt.want) > 0.003 {
			t.Errorf("Office at %v: %.4f of the size at 100, want %.4f", tt.scale, r, tt.want)
		}
	}
	if r := largest(LibreOfficeRules, 50) / largest(LibreOfficeRules, 100); math.Abs(r-0.5) > 1e-6 {
		t.Errorf("LibreOffice at 50: %.4f of the size at 100, want 0.5", r)
	}
}

// TestRender_NegativeBubbles leaves a bubble of negative size out, or,
// when the group shows negative bubbles, draws it as large as its size
// without the sign, filled with the series' Invert.
func TestRender_NegativeBubbles(t *testing.T) {
	c := bubbleChart(OfficeRules, 4, -4)
	if ps := paths(Render(context.Background(), ahem(t), c, chartRect), red); len(ps) != 1 {
		t.Fatalf("%d red bubbles without showNegBubbles, want 1", len(ps))
	}
	c.Groups[0].NegativeBubbles = true
	c.Groups[0].Series[0].Invert = &Paint{Color: blue}
	frags := Render(context.Background(), ahem(t), c, chartRect)
	pos, neg := paths(frags, red), paths(frags, blue)
	if len(pos) != 1 || len(neg) != 1 {
		t.Fatalf("%d red and %d blue bubbles, want one each", len(pos), len(neg))
	}
	if a, b := bounds(pos[0]).Width, bounds(neg[0]).Width; math.Abs(a-b) > 1e-6 {
		t.Errorf("bubbles of 4 and -4 are %.2f and %.2f pt across, want equal", a, b)
	}
}

// TestRender_OfficeBubbleSizeLabels holds a bubble's size label to the
// right of the bubble under OfficeRules, when the file states no
// position.
func TestRender_OfficeBubbleSizeLabels(t *testing.T) {
	c := bubbleChart(OfficeRules, 7)
	c.Groups[0].Series[0].Labels = Labels{ShowSize: true}
	frags := Render(context.Background(), ahem(t), c, chartRect)
	if got := texts(frags); !slices.Contains(got, "7") {
		t.Fatalf("texts %q, want the size 7", got)
	}
	bubble := bounds(paths(frags, red)[0])
	var label *typeset.Text
	walk(frags, 0, func(f typeset.Fragment, _ int) {
		if tx, ok := f.(*typeset.Text); ok && len(tx.Glyphs) == 1 && tx.GlyphText(0) == "7" {
			label = tx
		}
	})
	if label == nil {
		t.Fatal("no label")
	}
	if x := label.Origin.X; x < bubble.X+bubble.Width+officeBubbleLabelGap-0.5 {
		t.Errorf("label at x %.2f, want right of the bubble's edge %.2f", x, bubble.X+bubble.Width)
	}
}

// TestValueText_OfficeGeneralElevenCharacters holds a General data label
// value to eleven characters under OfficeRules.
func TestValueText_OfficeGeneralElevenCharacters(t *testing.T) {
	office := &renderer{c: &Chart{Rules: OfficeRules}}
	lo := &renderer{c: &Chart{}}
	for _, tc := range []struct {
		v          float64
		code, want string
	}{
		{1189.6790093003899, "", "1189.679009"},
		{573.65446810428102, "General", "573.6544681"},
		{1594.36831022005, "", "1594.36831"},
		{-246.235253149996, "", "-246.235253"},
		{1000, "", "1000"},
		{1189.6790093003899, "0.0", "1189.7"},
	} {
		if got := office.valueText(tc.code, tc.v); got != tc.want {
			t.Errorf("Office %v in %q: %q, want %q", tc.v, tc.code, got, tc.want)
		}
	}
	if got := lo.valueText("", 1189.6790093003899); got != "1189.67900930039" {
		t.Errorf("LibreOffice: %q, want every digit", got)
	}
}

// TestRender_InvertedNegativeBars fills a negative bar of a series that
// inverts them with the inverted fill, outlined in black when the series
// has no outline, and leaves its positive bars alone.
func TestRender_InvertedNegativeBars(t *testing.T) {
	c := barChart(2, -1)
	white := typeset.Color{R: 1, G: 1, B: 1, A: 1}
	c.Groups[0].Series[0].Invert = &Paint{Color: white}
	frags := Render(context.Background(), ahem(t), c, chartRect)
	if got := len(paths(frags, red)); got != 1 {
		t.Errorf("%d red bars, want the positive one", got)
	}
	inv := paths(frags, white)
	if len(inv) != 1 || inv[0].Stroke == nil || inv[0].Stroke.Color != typeset.Black {
		t.Fatalf("inverted bars %+v, want one outlined in black", inv)
	}
}

// TestRender_OfficeSpanCap labels a tall Office value axis over -4 to 5 by
// 1 from -5 to 6, eleven intervals, and refuses the unit 0.5 whose span
// with its ends takes 19.8; and one over 1 to 5 from 0 to 6 by 1, refusing
// the unit 0.5 whose extent with its end takes 10.5.
func TestRender_OfficeSpanCap(t *testing.T) {
	c := barChart(-4, 2, 3, 4, 5)
	c.Rules = OfficeRules
	c.Axes[1].Labels = LabelNextTo
	frags := Render(context.Background(), ahem(t), c, typeset.Rect{Width: 300, Height: 400})
	got := texts(frags)
	for _, w := range []string{"-5", "0", "6"} {
		if !slices.Contains(got, w) {
			t.Errorf("labels %q, want %q", got, w)
		}
	}
	for _, r := range []string{"0.5", "7", "-6"} {
		if slices.Contains(got, r) {
			t.Errorf("labels %q, want no %q", got, r)
		}
	}
	c = barChart(1, 2, 3, 4, 5)
	c.Rules = OfficeRules
	c.Axes[1].Labels = LabelNextTo
	got = texts(Render(context.Background(), ahem(t), c, typeset.Rect{Width: 300, Height: 400}))
	if !slices.Contains(got, "6") || slices.Contains(got, "0.5") {
		t.Errorf("labels %q, want 0 to 6 by 1", got)
	}
}

// TestRender_OfficePieLayout holds a flat, unlabelled Office pie to the
// square officePie leaves it, and a labelled one to officeLabelledShare of
// that square or LibreOffice's layout by its labels' placement.
func TestRender_OfficePieLayout(t *testing.T) {
	pie := func(labels bool, explosion float64) *Chart {
		s := &Series{Values: Data{Values: nums(1, 1, 1, 1), Cached: true}, Fill: &Paint{Color: red}}
		if explosion > 0 {
			s.Points = []Point{{Index: 0, Explosion: explosion, HasExplosion: true}}
		}
		if labels {
			s.Labels = Labels{ShowValue: true}
		}
		return &Chart{Rules: OfficeRules, Groups: []*Group{{Kind: Pie, XAxis: -1, YAxis: -1, Series: []*Series{s}}}}
	}
	r := typeset.Rect{Width: 300, Height: 200}
	box := func(c *Chart) typeset.Rect {
		var b typeset.Rect
		for i, p := range paths(Render(context.Background(), ahem(t), c, r), red) {
			if i == 0 {
				b = bounds(p)
			} else {
				b = union(b, bounds(p))
			}
		}
		return b
	}
	// The room is 6.5 pt in from the sides and bottom and officeTopPad
	// under the top; the pie is officeMinLabelRoom/2 under the room's top
	// and officePieInset from its bottom, its radius not shrunk for the
	// exploded sectors that reach past it.
	d := 200 - officeTopPad - officePad - officeMinLabelRoom/2 - officePieInset
	got := box(pie(false, 0))
	if math.Abs(got.Height-d) > 0.05 {
		t.Errorf("pie %.2f high, want %.2f", got.Height, d)
	}
	if cy := got.Y + got.Height/2; math.Abs(cy-(officeTopPad+officeMinLabelRoom/2+d/2)) > 0.05 {
		t.Errorf("centre at %.2f, want %.2f", cy, officeTopPad+officeMinLabelRoom/2+d/2)
	}
	if ex := box(pie(false, 20)); ex.Height <= d+1 {
		t.Errorf("pie with an exploded point %.2f high, want that point past the %.2f pt square", ex.Height, d)
	}
	c := pie(false, 0)
	c.Groups[0].Series[0].Explosion = 20
	if ex := box(c); ex.Height > d+0.05 {
		t.Errorf("pie with its series exploded %.2f high, want it within the %.2f pt square", ex.Height, d)
	}
	// In a workbook or a document, labels at the default, at best fit or
	// outside their end leave the pie officeLabelledShare of officePie's
	// square, centred on it (officeLabelledPie); centred ones keep
	// LibreOffice's layout.
	for _, at := range []LabelPlacement{LabelAuto, LabelBestFit, LabelOutsideEnd} {
		c := pie(true, 0)
		c.Groups[0].Series[0].Labels.Placement = at
		lo := box(c)
		if math.Abs(lo.Height-officeLabelledShare*d) > 0.05 {
			t.Errorf("placement %v: labelled pie %.2f high, want %.2f", at, lo.Height, officeLabelledShare*d)
		}
		if cy := lo.Y + lo.Height/2; math.Abs(cy-(officeTopPad+officeMinLabelRoom/2+d/2)) > 0.05 {
			t.Errorf("placement %v: labelled pie's centre at %.2f, want %.2f", at, cy, officeTopPad+officeMinLabelRoom/2+d/2)
		}
	}
	// Labels that stand inside, centred or at the inside end, leave it
	// officePie's square (officeInsidePie).
	for _, at := range []LabelPlacement{LabelCenter, LabelInsideEnd} {
		in := pie(true, 0)
		in.Groups[0].Series[0].Labels.Placement = at
		if lo := box(in); math.Abs(lo.Height-got.Height) > 0.05 {
			t.Errorf("placement %v: pie %.2f high, want the unlabelled %.2f", at, lo.Height, got.Height)
		}
	}
	// In a presentation, labels outside its end shrink the pie in Office's
	// plot rectangle (powerPointPie), best-fit ones leave it
	// officeLabelledShare of officePie's square, centred ones that
	// square.
	labelled := func(at LabelPlacement) *Chart {
		c := pie(true, 0)
		c.PowerPoint = true
		c.Groups[0].Series[0].Labels.Placement = at
		return c
	}
	best, out := box(labelled(LabelBestFit)), box(labelled(LabelOutsideEnd))
	if math.Abs(best.Height-officeLabelledShare*d) > 0.05 {
		t.Errorf("best-fit pie %.2f high, want %.2f", best.Height, officeLabelledShare*d)
	}
	if out.Height >= d-1 {
		t.Errorf("outside-end pie %.2f high, want it under %.2f", out.Height, d)
	}
	if ctr := box(labelled(LabelCenter)); math.Abs(ctr.Height-d) > 0.05 {
		t.Errorf("centre-labelled pie %.2f high, want %.2f", ctr.Height, d)
	}
	// Best-fit labels the file places by hand take no room.
	placed := labelled(LabelBestFit)
	placed.Groups[0].Series[0].Labels.Layout = &LabelLayout{X: 0.1, Y: 0.1}
	if p := box(placed); math.Abs(p.Height-d) > 0.05 {
		t.Errorf("pie with placed best-fit labels %.2f high, want %.2f", p.Height, d)
	}
}

// TestRender_Office3DPieLayout holds an unlabelled three-dimensional
// Office pie to the room officePieRoom leaves it: seen without
// perspective, officeBoxFill of the room's width in a wide frame, its top
// and rim centred in the room's height (pie3D.fit).
func TestRender_Office3DPieLayout(t *testing.T) {
	c := &Chart{Rules: OfficeRules, View3D: &View3D{RotX: 30, Depth: 100, RightAngle: true}, Groups: []*Group{{Kind: Pie, ThreeD: true, XAxis: -1, YAxis: -1, Series: []*Series{
		{Values: Data{Values: nums(1), Cached: true}, Fill: &Paint{Color: red}},
	}}}}
	r := typeset.Rect{Width: 300, Height: 200}
	frags := Render(context.Background(), ahem(t), c, r)
	top, rim := paths(frags, red), shadedPaths(frags)
	if len(top) != 1 || len(rim) != 1 {
		t.Fatalf("got %d tops and %d rims, want 1 each", len(top), len(rim))
	}
	b := union(drawnBounds(top[0]), drawnBounds(rim[0]))
	room := officePieRoom(typeset.Rect{X: officePad, Y: officeTopPad, Width: 300 - 2*officePad, Height: 200 - officeTopPad - officePad})
	room = scaleRect(room, officeBoxFill)
	if math.Abs(b.Width-room.Width) > 0.05 {
		t.Errorf("pie %.2f wide, want %.2f", b.Width, room.Width)
	}
	if cy, want := b.Y+b.Height/2, room.Y+room.Height/2; math.Abs(cy-want) > 0.05 {
		t.Errorf("pie's middle at %.2f, want the room's %.2f", cy, want)
	}
	// A workbook's or a document's pie labelled at the default takes
	// officeLabelledShare of that room about its middle (officeLabelledPie).
	for _, word := range []bool{false, true} {
		c.Word = word
		c.Groups[0].Series[0].Labels = Labels{ShowPercent: true, Style: TextStyle{Size: 10, Color: typeset.Black}}
		frags = Render(context.Background(), ahem(t), c, r)
		top, rim = paths(frags, red), shadedPaths(frags)
		if len(top) != 1 || len(rim) != 1 {
			t.Fatalf("word %v: got %d tops and %d rims, want 1 each", word, len(top), len(rim))
		}
		lb := union(drawnBounds(top[0]), drawnBounds(rim[0]))
		shared := math.Abs(lb.Width-officeLabelledShare*room.Width) < 0.05 && math.Abs(lb.Y+lb.Height/2-(room.Y+room.Height/2)) < 0.05
		if !shared {
			t.Errorf("word %v: labelled pie %.2f wide, middle at %.2f; the share gives %.2f at %.2f", word, lb.Width, lb.Y+lb.Height/2, officeLabelledShare*room.Width, room.Y+room.Height/2)
		}
	}
	// A presentation's pie with best-fit labels takes the same share,
	// whatever the labels' size.
	c.Word, c.PowerPoint = false, true
	for _, size := range []float64{10, 18} {
		c.Groups[0].Series[0].Labels = Labels{ShowPercent: true, Placement: LabelBestFit, Style: TextStyle{Size: size, Color: typeset.Black}}
		frags = Render(context.Background(), ahem(t), c, r)
		top, rim = paths(frags, red), shadedPaths(frags)
		if len(top) != 1 || len(rim) != 1 {
			t.Fatalf("presentation, %v pt: got %d tops and %d rims, want 1 each", size, len(top), len(rim))
		}
		lb := union(drawnBounds(top[0]), drawnBounds(rim[0]))
		if math.Abs(lb.Width-officeLabelledShare*room.Width) > 0.05 || math.Abs(lb.Y+lb.Height/2-(room.Y+room.Height/2)) > 0.05 {
			t.Errorf("presentation, %v pt: labelled pie %.2f wide, middle at %.2f; want %.2f at %.2f", size, lb.Width, lb.Y+lb.Height/2, officeLabelledShare*room.Width, room.Y+room.Height/2)
		}
	}
}

// TestRender_Office3DPieRightAngle holds an Office pie to ignoring
// right-angled axes: it is drawn with its perspective all the same.
func TestRender_Office3DPieRightAngle(t *testing.T) {
	var got [2]typeset.Rect
	for i, ra := range []bool{false, true} {
		s := &Series{Values: Data{Values: nums(3, 1), Cached: true}, Fill: &Paint{Color: red}}
		c := &Chart{Rules: OfficeRules, View3D: &View3D{RotX: 30, Depth: 100, Perspective: 120, RightAngle: ra}, Groups: []*Group{{Kind: Pie, ThreeD: true, XAxis: -1, YAxis: -1, Series: []*Series{s}}}}
		frags := Render(context.Background(), ahem(t), c, typeset.Rect{Width: 300, Height: 200})
		for j, p := range paths(frags, red) {
			if j == 0 {
				got[i] = drawnBounds(p)
			} else {
				got[i] = union(got[i], drawnBounds(p))
			}
		}
	}
	a, b := got[0], got[1]
	if math.Abs(a.X-b.X) > 0.01 || math.Abs(a.Y-b.Y) > 0.01 || math.Abs(a.Width-b.Width) > 0.01 || math.Abs(a.Height-b.Height) > 0.01 {
		t.Errorf("right-angled pie's top %+v, want the perspective pie's %+v", b, a)
	}
}

// TestPie3DFitExploded holds pie3D.fit to sizing an exploded pie for the
// whole ring moved out over the slab as it stands. In a room its height
// binds, at rotX 30, a pie whose slices move out by their radius is
// (2 sin + slab cos) / (4 sin + slab cos) of the unexploded one: 0.547,
// where the unexploded pie divided by two is 0.5 and the four quarters
// as they stand 0.631.
func TestPie3DFitExploded(t *testing.T) {
	sin, cos := math.Sincos(30 * math.Pi / 180)
	face := func(ex float64) float64 {
		p := &pie3D{cam: projection{turned: true, cosY: 1, sinX: sin, cosX: cos}, slab: pieSlab}
		if !p.fit(typeset.Rect{Width: 300, Height: 100}, ex) {
			t.Fatalf("pie of explosion %v did not fit", ex)
		}
		return p.face.Width
	}
	got := face(1) / face(0)
	if want := (float64(2*sin) + float64(pieSlab*cos)) / (float64(4*sin) + float64(pieSlab*cos)); math.Abs(got-want) > 0.005 {
		t.Errorf("exploded pie %.4f of the unexploded, want %.4f", got, want)
	}
}

// TestRender_Office3DPieSideLight holds the side wall of an Office pie to
// officeLight: lit to 0.82 of its fill or more at its left edge, the
// ambient 0.404 from a third of the way right of its front on, and lit
// the same with the pie turned by rotY, the light turning with the camera.
func TestRender_Office3DPieSideLight(t *testing.T) {
	for _, rotY := range []float64{0, 90} {
		s := &Series{Values: Data{Values: nums(1), Cached: true}, Fill: &Paint{Color: red}}
		c := &Chart{Rules: OfficeRules, View3D: &View3D{RotX: 30, RotY: rotY, Depth: 100, Perspective: 30}, Groups: []*Group{{Kind: Pie, ThreeD: true, XAxis: -1, YAxis: -1, Series: []*Series{s}}}}
		walls := shadedPaths(Render(context.Background(), ahem(t), c, typeset.Rect{Width: 300, Height: 200}))
		if len(walls) != 1 {
			t.Fatalf("rotY %g: %d shaded walls, want 1", rotY, len(walls))
		}
		st := walls[0].Fill.Shading.Stops
		left, right := st[0].Color.R, st[len(st)-1].Color.R
		if left < 0.82 || left > 0.87 || math.Abs(right-officeAmbient) > 0.005 {
			t.Errorf("rotY %g: wall %.3f of its fill at the left, %.3f at the right; want 0.82 to 0.87 and %.3f", rotY, left, right, officeAmbient)
		}
	}
}

// TestRender_Office3DPieCutFaceLight holds the cut faces of an Office pie
// to officeLight's normal into the slice: two halves moved apart, the
// right half's face that looks left is dark, the left half's that looks
// right is lit.
func TestRender_Office3DPieCutFaceLight(t *testing.T) {
	s := &Series{Values: Data{Values: nums(1, 1), Cached: true}, Fill: &Paint{Color: red}, Explosion: 20}
	c := &Chart{Rules: OfficeRules, View3D: &View3D{RotX: 30, Depth: 100, Perspective: 30}, Groups: []*Group{{Kind: Pie, ThreeD: true, XAxis: -1, YAxis: -1, Series: []*Series{s}}}}
	frags := Render(context.Background(), ahem(t), c, typeset.Rect{Width: 300, Height: 200})
	var faces []*typeset.Path
	walk(frags, 0, func(fr typeset.Fragment, _ int) {
		if p, ok := fr.(*typeset.Path); ok && p.Fill != nil && p.Fill.Shading == nil && p.Fill.Color.R < 0.9 && p.Fill.Color.R > 0.3 {
			faces = append(faces, p)
		}
	})
	if len(faces) != 4 {
		t.Fatalf("%d cut faces, want 4", len(faces))
	}
	slices.SortFunc(faces, func(a, b *typeset.Path) int { return cmp.Compare(bounds(a).X, bounds(b).X) })
	for i, f := range faces {
		if right := i >= 2; right && math.Abs(f.Fill.Color.R-officeAmbient) > 0.005 || !right && f.Fill.Color.R < 0.8 {
			t.Errorf("face %d from the left %.3f of its fill; want %.3f on the right half, over 0.8 on the left", i, f.Fill.Color.R, officeAmbient)
		}
	}
}

// TestRender_WordCameraPieLabels holds a document's three-dimensional
// pie, seen without perspective, to wordPieLabel: centred labels
// officeCentreReach of the radius out along their sector's middle in the
// pie's plane; at best fit, the label of a large sector inside its top
// face and that of a sector too small for it outside the pie (wordFit).
func TestRender_WordCameraPieLabels(t *testing.T) {
	const size = 10
	view := &View3D{RotX: 30, Depth: 100, Perspective: 0}
	for _, pl := range []LabelPlacement{LabelCenter, LabelBestFit} {
		a, b := 3.0, 1.0
		if pl == LabelBestFit {
			a = 99
		}
		s := &Series{Values: Data{Values: nums(a, b), Cached: true}, Fill: &Paint{Color: red},
			Labels: Labels{ShowValue: true, Placement: pl, Style: TextStyle{Size: size, Color: typeset.Black}}}
		c := &Chart{Rules: OfficeRules, Word: true, View3D: view, Groups: []*Group{{Kind: Pie, ThreeD: true, XAxis: -1, YAxis: -1, Series: []*Series{s}}}}
		frags := Render(context.Background(), ahem(t), c, typeset.Rect{Width: 300, Height: 200})
		_, _, _, labels := officePieGeometry(frags, size)
		var face typeset.Rect
		for i, p := range paths(frags, red) {
			if i == 0 {
				face = drawnBounds(p)
			} else {
				face = union(face, drawnBounds(p))
			}
		}
		cx, cy, r, tilt := face.X+face.Width/2, face.Y+face.Height/2, face.Width/2, face.Height/face.Width
		// The first sector turns clockwise from twelve o'clock; its middle
		// and the second's, as angles from three o'clock, y up.
		big, small := math.Pi/2-math.Pi*a/(a+b), math.Pi/2-math.Pi*(2*a+b)/(a+b)
		in := func(p [2]float64) float64 {
			dx, dy := (p[0]-cx)/r, (p[1]-cy)/(r*tilt)
			return math.Hypot(dx, dy)
		}
		switch pl {
		case LabelCenter:
			for _, k := range []struct {
				text string
				a    float64
			}{{"3", big}, {"1", small}} {
				got, ok := labels[k.text]
				wx, wy := cx+officeCentreReach*r*math.Cos(k.a), cy-officeCentreReach*r*math.Sin(k.a)*tilt
				if !ok || math.Hypot(got[0]-wx, got[1]-wy) > 0.5 {
					t.Errorf("centred label %q at %v, want (%.2f, %.2f)", k.text, got, wx, wy)
				}
			}
		default:
			if got, ok := labels["99"]; !ok || in(got) > 1 {
				t.Errorf("best-fit label of 99 per cent at %v, %.2f of the radius out; want it inside", got, in(got))
			}
			if got, ok := labels["1"]; !ok || in(got) < 1 {
				t.Errorf("best-fit label of 1 per cent at %v, %.2f of the radius out; want it outside", got, in(got))
			}
		}
	}
}

// TestRender_OfficePieLabelNearRim holds a workbook's best-fit pie label to
// officeRimReach: the right sector's label, at three o'clock, ends
// officeRimInset inside the rim, where a presentation's ends 0.6 of the
// radius out plus half its width.
func TestRender_OfficePieLabelNearRim(t *testing.T) {
	for _, pp := range []bool{false, true} {
		s := &Series{Values: Data{Values: nums(1, 1), Cached: true}, Fill: &Paint{Color: red},
			Labels: Labels{ShowValue: true, Placement: LabelBestFit, Style: TextStyle{Size: 10, Color: typeset.Black}}}
		c := &Chart{Rules: OfficeRules, PowerPoint: pp, Groups: []*Group{{Kind: Pie, XAxis: -1, YAxis: -1, Series: []*Series{s}}}}
		frags := Render(context.Background(), ahem(t), c, typeset.Rect{Width: 300, Height: 200})
		var pie typeset.Rect
		for i, p := range paths(frags, red) {
			if i == 0 {
				pie = bounds(p)
			} else {
				pie = union(pie, bounds(p))
			}
		}
		r, cx := pie.Width/2, pie.X+pie.Width/2
		right := math.Inf(-1)
		walk(frags, 0, func(fr typeset.Fragment, _ int) {
			if tx, ok := fr.(*typeset.Text); ok && len(tx.Glyphs) == 1 && tx.GlyphText(0) == "1" {
				right = math.Max(right, tx.Origin.X+10)
			}
		})
		want := r - officeRimInset
		if pp {
			want = 0.6*r + 5
		}
		if math.Abs(right-cx-want) > 0.5 {
			t.Errorf("presentation %v: label ends %.2f right of the centre, want %.2f (radius %.2f)", pp, right-cx, want, r)
		}
	}
}

// officePieGeometry returns the centre and radius of the red sectors of
// frags and the centre of each label text run by its text, for Ahem
// labels of size points.
func officePieGeometry(frags []typeset.Fragment, size float64) (cx, cy, r float64, labels map[string][2]float64) {
	var pie typeset.Rect
	for i, p := range paths(frags, red) {
		if i == 0 {
			pie = bounds(p)
		} else {
			pie = union(pie, bounds(p))
		}
	}
	labels = map[string][2]float64{}
	walk(frags, 0, func(fr typeset.Fragment, _ int) {
		if tx, ok := fr.(*typeset.Text); ok {
			s := ""
			for gi := range tx.Glyphs {
				s += tx.GlyphText(gi)
			}
			w := float64(len(tx.Glyphs)) * size
			labels[s] = [2]float64{tx.Origin.X + w/2, tx.Origin.Y - 0.3*size}
		}
	})
	return pie.X + pie.Width/2, pie.Y + pie.Height/2, pie.Width / 2, labels
}

// TestRender_OfficePieLabelOutside holds a workbook's best-fit pie labels
// to officeOutside: the label of a 2 per cent sector, too wide for it,
// and of a zero point stand outside the pie; the label of a 20 per cent
// sector inside; a presentation keeps its zero point unlabelled.
func TestRender_OfficePieLabelOutside(t *testing.T) {
	render := func(pp bool, vs ...float64) (float64, float64, float64, map[string][2]float64) {
		s := &Series{Values: Data{Values: nums(vs...), Cached: true}, Fill: &Paint{Color: red},
			Labels: Labels{ShowPercent: true, Placement: LabelBestFit, Style: TextStyle{Size: 10, Color: typeset.Black}}}
		c := &Chart{Rules: OfficeRules, PowerPoint: pp, Groups: []*Group{{Kind: Pie, XAxis: -1, YAxis: -1, Series: []*Series{s}}}}
		return officePieGeometry(Render(context.Background(), ahem(t), c, typeset.Rect{Width: 300, Height: 200}), 10)
	}
	for _, tc := range []struct {
		vs      []float64
		label   string
		outside bool
	}{
		{[]float64{2, 98}, "2%", true},
		{[]float64{20, 80}, "20%", false},
		{[]float64{3, 2, 5, 0, 2}, "0%", true},
	} {
		cx, cy, r, labels := render(false, tc.vs...)
		at, ok := labels[tc.label]
		if !ok {
			t.Errorf("%v: no label %q in %v", tc.vs, tc.label, labels)
			continue
		}
		if d := math.Hypot(at[0]-cx, at[1]-cy); (d > r) != tc.outside {
			t.Errorf("%v: label %q centred %.2f from the centre of a pie of %.2f, want outside %v", tc.vs, tc.label, d, r, tc.outside)
		}
	}
	if _, _, _, labels := render(true, 3, 2, 5, 0, 2); labels["0%"] != [2]float64{} {
		t.Errorf("presentation: labels %v, want none for the zero point", labels)
	}
}

// TestRender_OfficePlacedLabelOutside holds a workbook's best-fit pie label
// that Excel sets outside (officeOutside) and the file places at an edge of
// the chart to that place: the place the file gives wins over the outside
// one.
func TestRender_OfficePlacedLabelOutside(t *testing.T) {
	s := &Series{Values: Data{Values: nums(2, 98), Cached: true}, Fill: &Paint{Color: red},
		Labels: Labels{ShowPercent: true, Placement: LabelBestFit, Style: TextStyle{Size: 10, Color: typeset.Black}}}
	s.Points = []Point{{Index: 0, HasLabels: true, Labels: Labels{ShowPercent: true, Placement: LabelBestFit, Style: TextStyle{Size: 10, Color: typeset.Black},
		Layout: &LabelLayout{X: 0.1, Y: 0.8, EdgeX: true, EdgeY: true}}}}
	c := &Chart{Rules: OfficeRules, Groups: []*Group{{Kind: Pie, XAxis: -1, YAxis: -1, Series: []*Series{s}}}}
	_, _, _, labels := officePieGeometry(Render(context.Background(), ahem(t), c, typeset.Rect{Width: 300, Height: 200}), 10)
	at, ok := labels["2%"]
	if !ok {
		t.Fatalf("no label 2%% in %v", labels)
	}
	// The box's left edge at a tenth of the width, its top at eight tenths
	// of the height, the text inset by officeLabelInsetX and Y.
	if want := 30 + officeLabelInsetX + 10; math.Abs(at[0]-want) > 0.5 {
		t.Errorf("label centred at x %.2f, want %.2f", at[0], want)
	}
	if at[1] < 160 {
		t.Errorf("label centred at y %.2f, want it below 160", at[1])
	}
}

// office3DPie renders a workbook's three-dimensional pie (rotX 30, depth
// 100) of the values vs with best-fit percent labels in a 400 by 300 pt
// frame, and returns the box of its top, the foot of its side and the
// centre of each label by its text.
func office3DPie(t *testing.T, vs ...float64) (top typeset.Rect, foot float64, labels map[string][2]float64) {
	t.Helper()
	return office3DPieSeen(t, &View3D{RotX: 30, Depth: 100, RightAngle: true}, vs...)
}

// office3DPieSeen is office3DPie seen by v.
func office3DPieSeen(t *testing.T, v *View3D, vs ...float64) (top typeset.Rect, foot float64, labels map[string][2]float64) {
	t.Helper()
	s := &Series{Values: Data{Values: nums(vs...), Cached: true}, Fill: &Paint{Color: red},
		Labels: Labels{ShowPercent: true, Placement: LabelBestFit, Style: TextStyle{Size: 10, Color: typeset.Black}}}
	c := &Chart{Rules: OfficeRules, View3D: v, Groups: []*Group{{Kind: Pie, ThreeD: true, XAxis: -1, YAxis: -1, Series: []*Series{s}}}}
	frags := Render(context.Background(), ahem(t), c, typeset.Rect{Width: 400, Height: 300})
	for i, p := range paths(frags, red) {
		if i == 0 {
			top = bounds(p)
		} else {
			top = union(top, bounds(p))
		}
	}
	foot = math.Inf(-1)
	for _, p := range shadedPaths(frags) {
		b := bounds(p)
		foot = math.Max(foot, b.Y+b.Height)
	}
	_, _, _, labels = officePieGeometry(frags, 10)
	return top, foot, labels
}

// TestRender_Office3DPieLabels holds a workbook's best-fit labels of a
// three-dimensional pie to Excel's flat rules taken in the pie's plane: a
// label that fits its sector stands near the rim (officeRimReach), and a
// point of zero is labelled (officeZeroLabel). A pie drawn with
// perspective keeps its labels at 0.6 of the radius, its zero unlabelled.
func TestRender_Office3DPieLabels(t *testing.T) {
	// Two halves: the left half's label near the rim, where LibreOffice's
	// 0.6 of the radius would set it.
	top, _, labels := office3DPie(t, 1, 1)
	cx, rx := top.X+top.Width/2, top.Width/2
	if at := labels["50%"]; (cx-at[0])/rx < 0.7 || at[0]-15 < cx-rx {
		t.Errorf("label of the left half centred %.3f of the radius out, want it near the rim, inside", (cx-at[0])/rx)
	}
	if _, _, labels := office3DPie(t, 3, 2, 5, 0, 2); labels["0%"] == [2]float64{} {
		t.Errorf("labels %v, want one for the zero point", labels)
	}
	seen := &View3D{RotX: 30, Depth: 100, Perspective: 30}
	top, _, labels = office3DPieSeen(t, seen, 1, 1)
	cx, rx = top.X+top.Width/2, top.Width/2
	if at := labels["50%"]; math.Abs((cx-at[0])/rx-0.6) > 0.01 {
		t.Errorf("perspective 30: label of the left half centred %.3f of the radius out, want 0.6", (cx-at[0])/rx)
	}
	if _, _, labels := office3DPieSeen(t, seen, 3, 2, 5, 0, 2); labels["0%"] != [2]float64{} {
		t.Errorf("perspective 30: labels %v, want none for the zero point", labels)
	}
}

// TestRender_Office3DPieLabelOutside holds a workbook's best-fit label
// that does not fit its sector of a three-dimensional pie to
// officeTiltedOutside: a 1 per cent sector at six o'clock has its label
// officeOutsideGap under the foot of the pie's side.
func TestRender_Office3DPieLabelOutside(t *testing.T) {
	top, foot, labels := office3DPie(t, 49.5, 1, 49.5)
	at, ok := labels["1%"]
	if !ok {
		t.Fatalf("no label 1%% in %v", labels)
	}
	if want := foot + officeOutsideGap(top.Width/2, 10) + 5; math.Abs(at[1]-want) > 0.5 {
		t.Errorf("label of the small front sector centred %.2f down, want %.2f, officeOutsideGap under the foot at %.2f", at[1], want, foot)
	}
}

// TestRender_OfficeCentredLabel holds a workbook's centred pie label to
// officeCentreReach of the radius, a presentation's to 0.6.
func TestRender_OfficeCentredLabel(t *testing.T) {
	for _, pp := range []bool{false, true} {
		s := &Series{Values: Data{Values: nums(1, 1), Cached: true}, Fill: &Paint{Color: red},
			Labels: Labels{ShowValue: true, Placement: LabelCenter, Style: TextStyle{Size: 10, Color: typeset.Black}}}
		c := &Chart{Rules: OfficeRules, PowerPoint: pp, Groups: []*Group{{Kind: Pie, XAxis: -1, YAxis: -1, Series: []*Series{s}}}}
		frags := Render(context.Background(), ahem(t), c, typeset.Rect{Width: 300, Height: 200})
		cx, _, r, _ := officePieGeometry(frags, 10)
		right := math.Inf(-1)
		walk(frags, 0, func(fr typeset.Fragment, _ int) {
			if tx, ok := fr.(*typeset.Text); ok {
				right = math.Max(right, tx.Origin.X+5)
			}
		})
		want := officeCentreReach
		if pp {
			want = 0.6
		}
		if got := (right - cx) / r; math.Abs(got-want) > 0.005 {
			t.Errorf("presentation %v: label centred %.3f of the radius out, want %.3f", pp, got, want)
		}
	}
}

// TestRender_OfficeOutsideEndGap holds a workbook's label outside the end
// of its sector officeOutsideGap past the rim, a presentation's
// labelSpacing.
func TestRender_OfficeOutsideEndGap(t *testing.T) {
	for _, pp := range []bool{false, true} {
		s := &Series{Values: Data{Values: nums(1, 1), Cached: true}, Fill: &Paint{Color: red},
			Labels: Labels{ShowValue: true, Placement: LabelOutsideEnd, Style: TextStyle{Size: 10, Color: typeset.Black}}}
		c := &Chart{Rules: OfficeRules, PowerPoint: pp, Groups: []*Group{{Kind: Pie, XAxis: -1, YAxis: -1, Series: []*Series{s}}}}
		cx, _, r, _ := officePieGeometry(Render(context.Background(), ahem(t), c, typeset.Rect{Width: 300, Height: 200}), 10)
		left := math.Inf(1)
		walk(Render(context.Background(), ahem(t), c, typeset.Rect{Width: 300, Height: 200}), 0, func(fr typeset.Fragment, _ int) {
			if tx, ok := fr.(*typeset.Text); ok && tx.Origin.X > cx {
				left = math.Min(left, tx.Origin.X)
			}
		})
		want := officeOutsideGap(r, 10)
		if pp {
			want = labelSpacing
		}
		if math.Abs(left-cx-r-want) > 0.05 {
			t.Errorf("presentation %v: label %.2f past the rim, want %.2f", pp, left-cx-r, want)
		}
	}
}

// TestOfficeRimReach holds officeRimReach to its box's far corner on the
// circle officeRimInset inside the rim, and to the centre for a box wider
// than the pie.
func TestOfficeRimReach(t *testing.T) {
	c, s := math.Cos(0.7), math.Sin(0.7)
	d := officeRimReach(50, 20, 12, c, s)
	if got := math.Hypot(d*c+10, d*s+6); math.Abs(got-(50-officeRimInset)) > 1e-9 {
		t.Errorf("far corner %.4f from the centre, want %.4f", got, 50-officeRimInset)
	}
	if d := officeRimReach(10, 40, 40, c, s); d != 0 {
		t.Errorf("box wider than the pie at %.2f, want 0", d)
	}
}

// TestRender_OfficePieSeriesFill holds a varied Office pie's point without
// a fill of its own to its series' fill, where LibreOffice's rule varies
// it.
func TestRender_OfficePieSeriesFill(t *testing.T) {
	blue := typeset.Color{B: 1, A: 1}
	for _, rules := range []Rules{OfficeRules, LibreOfficeRules} {
		s := &Series{Values: Data{Values: nums(1, 1, 1), Cached: true}, Fill: &Paint{Color: red},
			Points: []Point{{Index: 1, Fill: &Paint{Color: blue}}}}
		c := &Chart{Rules: rules, Groups: []*Group{{Kind: Pie, VaryColors: true, XAxis: -1, YAxis: -1, Series: []*Series{s}}}}
		frags := Render(context.Background(), ahem(t), c, typeset.Rect{Width: 300, Height: 200})
		want := 2
		if rules != OfficeRules {
			want = 0
		}
		if n := len(paths(frags, red)); n != want {
			t.Errorf("rules %v: %d sectors in the series' fill, want %d", rules, n, want)
		}
		if n := len(paths(frags, blue)); n != 1 {
			t.Errorf("rules %v: %d sectors in the point's fill, want 1", rules, n)
		}
	}
}

// TestRender_OfficeLabelLayout holds an Office pie's data label to its
// manual layout: in the edge mode its text starts officeLabelInsetX right
// of the chart's fraction and its leader line runs from the sector to a
// level stub beside it; in the factor mode the label moves by the
// fraction of the chart from its automatic place.
func TestRender_OfficeLabelLayout(t *testing.T) {
	r := typeset.Rect{Width: 300, Height: 200}
	label := func(lay *LabelLayout) (*typeset.Text, []typeset.Fragment) {
		s := &Series{Values: Data{Values: nums(1, 3), Cached: true}, Fill: &Paint{Color: red},
			Labels: Labels{ShowValue: true, Leaders: true, Style: TextStyle{Size: 10, Color: typeset.Black}}}
		s.Points = []Point{{Index: 0, Labels: Labels{ShowValue: true, Leaders: true, Layout: lay, Style: TextStyle{Size: 10, Color: typeset.Black}}, HasLabels: true}}
		c := &Chart{Rules: OfficeRules, Groups: []*Group{{Kind: Pie, XAxis: -1, YAxis: -1, Series: []*Series{s}}}}
		frags := Render(context.Background(), ahem(t), c, r)
		var got *typeset.Text
		walk(frags, 0, func(fr typeset.Fragment, _ int) {
			if tx, ok := fr.(*typeset.Text); ok && got == nil && len(tx.Glyphs) > 0 && tx.GlyphText(0) == "1" {
				got = tx
			}
		})
		if got == nil {
			t.Fatalf("layout %+v: no label", lay)
		}
		return got, frags
	}
	auto, _ := label(nil)
	edge, frags := label(&LabelLayout{X: 0.05, Y: 0.1, EdgeX: true, EdgeY: true})
	if x := 0.05*r.Width + officeLabelInsetX; math.Abs(edge.Origin.X-x) > 0.01 {
		t.Errorf("edge label at x %.2f, want %.2f", edge.Origin.X, x)
	}
	// The line's half leading lies over the ascent.
	if top := edge.Origin.Y - 8; math.Abs(top-(0.1*r.Height+officeLabelInsetY)) > 1 {
		t.Errorf("edge label's top at %.2f, want %.2f", top, 0.1*r.Height+officeLabelInsetY)
	}
	leaders := 0
	walk(frags, 0, func(fr typeset.Fragment, _ int) {
		if p, ok := fr.(*typeset.Path); ok && p.Stroke != nil && p.Fill == nil && len(p.Ops) == 3 {
			b := bounds(p)
			if math.Abs(b.X-(edge.Origin.X+10+officeLeaderGap)) < 0.01 && p.Stroke.Width == officeLeaderWidth {
				leaders++
			}
		}
	})
	if leaders != 1 {
		t.Errorf("%d leader lines from the label's right, want 1", leaders)
	}
	moved, _ := label(&LabelLayout{X: 0.1, Y: -0.05})
	if dx, dy := moved.Origin.X-auto.Origin.X, moved.Origin.Y-auto.Origin.Y; math.Abs(dx-30) > 0.01 || math.Abs(dy+10) > 0.01 {
		t.Errorf("factor label moved by (%.2f, %.2f), want (30, -10)", dx, dy)
	}
}

// TestRender_OfficePieLabelWrap holds an Office pie's data label to a
// fifth of the chart's width, its insets left out, where LibreOffice's
// rule keeps it on one line.
func TestRender_OfficePieLabelWrap(t *testing.T) {
	for _, rules := range []Rules{OfficeRules, LibreOfficeRules} {
		s := &Series{Values: Data{Values: nums(1, 3), Cached: true}, Categories: Data{Values: strs("AAAA BBBB CCCC DDDD", "E"), Cached: true},
			Labels: Labels{ShowCategory: true, Style: TextStyle{Size: 10, Color: typeset.Black}}}
		c := &Chart{Rules: rules, Groups: []*Group{{Kind: Pie, XAxis: -1, YAxis: -1, Series: []*Series{s}}}}
		got := texts(Render(context.Background(), ahem(t), c, typeset.Rect{Width: 500, Height: 300}))
		// 94 points hold two words of Ahem 10 and their space, 90 points.
		want := []string{"AAAA BBBB ", "CCCC DDDD"}
		if rules != OfficeRules {
			want = []string{"AAAA BBBB CCCC DDDD"}
		}
		if !slices.Contains(got, want[0]) || !slices.Contains(got, want[len(want)-1]) {
			t.Errorf("rules %v: lines %q, want %q", rules, got, want)
		}
	}
	// A label that states its box 0.4 of the chart wide wraps in it
	// instead: 194 points hold the four words, 190.
	s := &Series{Values: Data{Values: nums(1, 3), Cached: true}, Categories: Data{Values: strs("AAAA BBBB CCCC DDDD", "E"), Cached: true},
		Labels: Labels{ShowCategory: true, Width: 0.4, Style: TextStyle{Size: 10, Color: typeset.Black}}}
	c := &Chart{Rules: OfficeRules, Groups: []*Group{{Kind: Pie, XAxis: -1, YAxis: -1, Series: []*Series{s}}}}
	if got := texts(Render(context.Background(), ahem(t), c, typeset.Rect{Width: 500, Height: 300})); !slices.Contains(got, "AAAA BBBB CCCC DDDD") {
		t.Errorf("stated width: lines %q, want one line", got)
	}
}

// TestRender_OfficeLineLabels holds an Office line chart's data label
// that states no position right of its point, where LibreOffice's rule
// sets it above; a manual layout moves it by fractions of the chart, and
// its c15 leader line runs from the point in the line it states, an arrow
// head on the point.
func TestRender_OfficeLineLabels(t *testing.T) {
	blue := typeset.Color{B: 1, A: 1}
	label := func(rules Rules, lb Labels) (*typeset.Text, typeset.Point, []typeset.Fragment) {
		s := &Series{Name: "S", Values: Data{Values: nums(1, 3), Cached: true}, Border: &Stroke{Color: red, Width: 1}}
		lb.ShowValue, lb.Style = true, TextStyle{Size: 10, Color: typeset.Black}
		s.Points = []Point{{Index: 0, Labels: lb, HasLabels: true}}
		c := &Chart{Rules: rules, Axes: plainAxes(), Groups: []*Group{{Kind: Line, XAxis: 0, YAxis: 1, Series: []*Series{s}}}}
		frags := Render(context.Background(), ahem(t), c, chartRect)
		var got *typeset.Text
		walk(frags, 0, func(fr typeset.Fragment, _ int) {
			if tx, ok := fr.(*typeset.Text); ok && got == nil && len(tx.Glyphs) == 1 && tx.GlyphText(0) == "1" {
				got = tx
			}
		})
		if got == nil {
			t.Fatalf("rules %v: no label", rules)
		}
		var first typeset.Point
		walk(frags, 0, func(fr typeset.Fragment, _ int) {
			if p, ok := fr.(*typeset.Path); ok && p.Stroke != nil && p.Stroke.Color == red && len(p.Ops) > 1 {
				first = p.Ops[0].P[0]
			}
		})
		return got, first, frags
	}
	office, pt, _ := label(OfficeRules, Labels{})
	if office.Origin.X <= pt.X || math.Abs(office.Origin.Y-pt.Y) > 10 {
		t.Errorf("Office label at (%.2f, %.2f) beside a point at (%.2f, %.2f), want right of it on its height", office.Origin.X, office.Origin.Y, pt.X, pt.Y)
	}
	calc, pt, _ := label(LibreOfficeRules, Labels{})
	if calc.Origin.Y >= pt.Y-5 {
		t.Errorf("LibreOffice label at y %.2f over a point at y %.2f, want above it", calc.Origin.Y, pt.Y)
	}
	lead := Labels{Layout: &LabelLayout{X: 0.1, Y: 0.1}, PointLeaders: true, LeaderLine: &Stroke{Color: blue, Width: 1.5}, LeaderArrow: true}
	moved, _, frags := label(OfficeRules, lead)
	if dx, dy := moved.Origin.X-office.Origin.X, moved.Origin.Y-office.Origin.Y; math.Abs(dx-0.1*chartRect.Width) > 0.01 || math.Abs(dy-0.1*chartRect.Height) > 0.01 {
		t.Errorf("label moved by (%.2f, %.2f), want (%.2f, %.2f)", dx, dy, 0.1*chartRect.Width, 0.1*chartRect.Height)
	}
	lines, heads := 0, 0
	walk(frags, 0, func(fr typeset.Fragment, _ int) {
		if p, ok := fr.(*typeset.Path); ok {
			if p.Stroke != nil && p.Stroke.Color == blue && p.Stroke.Width == 1.5 {
				lines++
			}
			if p.Fill != nil && p.Fill.Color == blue {
				heads++
			}
		}
	})
	if lines != 1 || heads != 1 {
		t.Errorf("%d leader lines and %d arrow heads in the leader's line, want 1 and 1", lines, heads)
	}
}

// TestRender_OfficeBubbleAxesFromZero holds both axes of an Office bubble
// chart to start at zero with the bubbles' room at their ends
// (officeBubbleRoom): bubbles at 9 run to 12 by 2 on each axis.
func TestRender_OfficeBubbleAxesFromZero(t *testing.T) {
	c := bubbleChart(OfficeRules, 1)
	c.Groups[0].Series[0].Categories = Data{Values: nums(9), Cached: true}
	c.Groups[0].Series[0].Values = Data{Values: nums(9), Cached: true}
	c.Axes[0].Labels, c.Axes[1].Labels = LabelNextTo, LabelNextTo
	r := typeset.Rect{Width: 412.8, Height: 203.28}
	got := strings.Join(texts(Render(context.Background(), ahem(t), c, r)), " ")
	if got != "0 2 4 6 8 10 12 0 2 4 6 8 10 12" {
		t.Errorf("labels %q, want both axes from 0 to 12 by 2", got)
	}
}

// TestLegend_OfficeBubbleKeysAsDisc keys an Office bubble series as a disc
// of its fill, where LibreOffice's keys as a box.
func TestLegend_OfficeBubbleKeysAsDisc(t *testing.T) {
	for _, rules := range []Rules{OfficeRules, LibreOfficeRules} {
		c := bubbleChart(rules, 1)
		c.Groups[0].Series[0].Name = "A"
		c.Legend = &Legend{Position: LegendBottom}
		rd := &renderer{ctx: context.Background(), c: c}
		es := rd.legendEntries(TextStyle{Size: 10}, 0)
		if len(es) != 1 {
			t.Fatalf("%d entries, want 1", len(es))
		}
		if disc := es[0].circleKey && es[0].fill != nil && es[0].fill.Color == red; disc != (rules == OfficeRules) {
			t.Errorf("rules %v: entry %+v, want a disc key %v", rules, es[0], rules == OfficeRules)
		}
	}
}

// TestRender_PowerPointBestFitOutside sets the best-fit labels of
// PowerPoint's small sectors outside the pie, apart from one another,
// and keeps a large sector's label inside.
func TestRender_PowerPointBestFitOutside(t *testing.T) {
	s := &Series{
		Values:     Data{Values: nums(96, 2, 2), Cached: true},
		Fill:       &Paint{Color: red},
		Labels:     Labels{ShowCategory: true, Placement: LabelBestFit, Style: TextStyle{Size: 10, Color: typeset.Black}},
		Categories: Data{Values: strs("Big", "Small", "Tiny"), Cached: true},
	}
	c := &Chart{Rules: OfficeRules, PowerPoint: true, Groups: []*Group{{Kind: Pie, XAxis: -1, YAxis: -1, Series: []*Series{s}}}}
	frags := Render(context.Background(), ahem(t), c, typeset.Rect{Width: 400, Height: 300})
	var pie typeset.Rect
	for i, p := range paths(frags, red) {
		if i == 0 {
			pie = bounds(p)
		} else {
			pie = union(pie, bounds(p))
		}
	}
	cx, cy, r := pie.X+pie.Width/2, pie.Y+pie.Height/2, pie.Width/2
	at := map[string]typeset.Rect{}
	walk(frags, 0, func(f typeset.Fragment, _ int) {
		if tx, ok := f.(*typeset.Text); ok {
			n := ""
			for gi := range tx.Glyphs {
				n += tx.GlyphText(gi)
			}
			at[n] = typeset.Rect{X: tx.Origin.X, Y: tx.Origin.Y}
		}
	})
	dist := func(n string) float64 { return math.Hypot(at[n].X-cx, at[n].Y-cy) }
	if d := dist("Big"); d > r {
		t.Errorf("the large sector's label %.1f pt from the centre, want inside the %.1f pt pie", d, r)
	}
	for _, n := range []string{"Small", "Tiny"} {
		if d := dist(n); d <= r {
			t.Errorf("label %s %.1f pt from the centre, want outside the %.1f pt pie", n, d, r)
		}
	}
	if math.Abs(at["Small"].Y-at["Tiny"].Y) < 10 {
		t.Errorf("small labels at %.1f and %.1f, want them a line apart", at["Small"].Y, at["Tiny"].Y)
	}
}

// TestRender_PieOfAHugeFirstSliceAngleEnds draws a 3-D pie whose first
// slice angle is far past a turn, or not finite, as the pie of that angle
// reduced, where the rim's loop over turns never ended.
func TestRender_PieOfAHugeFirstSliceAngleEnds(t *testing.T) {
	pie := func(first float64) []typeset.Fragment {
		c := &Chart{Rules: OfficeRules, View3D: &View3D{RotX: 30, Depth: 100, RightAngle: true}, Groups: []*Group{{Kind: Pie, ThreeD: true, FirstSliceAngle: first, XAxis: -1, YAxis: -1, Series: []*Series{
			{Values: Data{Values: nums(1, 2, 3), Cached: true}, Fill: &Paint{Color: red}},
		}}}}
		done := make(chan []typeset.Fragment, 1)
		fonts := ahem(t)
		go func() { done <- Render(context.Background(), fonts, c, typeset.Rect{Width: 300, Height: 200}) }()
		select {
		case frags := <-done:
			return frags
		case <-time.After(20 * time.Second):
			t.Fatalf("first slice angle %g: the pie did not end in 20 s", first)
			return nil
		}
	}
	want := len(shadedPaths(pie(40)))
	for _, first := range []float64{1e20, -1e300, 360*1e15 + 40, math.Inf(1), math.NaN()} {
		if got := len(shadedPaths(pie(first))); got == 0 || got > want+2 {
			t.Errorf("first slice angle %g: %d rims, want about %d", first, got, want)
		}
	}
}

// TestRender_OfficeScatterXFromZero holds the x axis of a scatter chart
// over x 1 to 4 to start at zero under Office's rules (officeXZero), and
// at the border rule's tick under LibreOffice's.
func TestRender_OfficeScatterXFromZero(t *testing.T) {
	for _, tc := range []struct {
		rules Rules
		want  string
	}{
		{OfficeRules, "0"},
		{LibreOfficeRules, "0.5"},
	} {
		ax := plainAxes()
		ax[0].Kind = ValueAxis
		ax[0].Position = AxisBottom
		ax[0].Labels = LabelNextTo
		c := &Chart{Rules: tc.rules, Axes: ax, Groups: []*Group{{Kind: Scatter, XAxis: 0, YAxis: 1, Series: []*Series{{
			Categories: Data{Values: nums(1, 2, 3, 4), Cached: true},
			Values:     Data{Values: nums(2, 3, 4, 5), Cached: true},
			Fill:       &Paint{Color: red},
		}}}}}
		got := texts(Render(context.Background(), ahem(t), c, typeset.Rect{Width: 412.8, Height: 203.28}))
		if len(got) == 0 || got[0] != tc.want {
			t.Errorf("rules %v: x labels %q, want the first %q", tc.rules, got, tc.want)
		}
	}
}

// TestRender_OfficePiePercents holds an Office pie's whole percentages to
// the largest remainder method ([officeShares]), summing to 100, where a
// label of decimals and LibreOffice's rules round each share alone.
func TestRender_OfficePiePercents(t *testing.T) {
	for _, tc := range []struct {
		rules  Rules
		format string
		want   []string
	}{
		{OfficeRules, "", []string{"25%", "17%", "41%", "17%"}},
		{OfficeRules, "0.0%", []string{"25.0%", "16.7%", "41.7%", "16.7%"}},
		{LibreOfficeRules, "", []string{"25%", "17%", "42%", "17%"}},
	} {
		s := &Series{Values: Data{Values: nums(3, 2, 5, 0, 2), Cached: true}, Fill: &Paint{Color: red},
			Labels: Labels{ShowPercent: true, PercentFormat: tc.format, Placement: LabelCenter, Style: TextStyle{Size: 10, Color: typeset.Black}}}
		c := &Chart{Rules: tc.rules, Groups: []*Group{{Kind: Pie, XAxis: -1, YAxis: -1, Series: []*Series{s}}}}
		got := texts(Render(context.Background(), ahem(t), c, typeset.Rect{Width: 300, Height: 200}))
		if !slices.Equal(got, tc.want) {
			t.Errorf("rules %v, format %q: labels %q, want %q", tc.rules, tc.format, got, tc.want)
		}
	}
}

func TestWholePercent(t *testing.T) {
	for code, want := range map[string]bool{"0%": true, "General": true, "#,##0%": true, "0.0%": false, "0.##%": false, `"a.b" 0%`: true} {
		if got := wholePercent(code); got != want {
			t.Errorf("wholePercent(%q) = %v, want %v", code, got, want)
		}
	}
}

// TestOfficeRadarIntervals counts a radar's value axis on its radius as
// Office does: n intervals when the radius holds n less half a label.
func TestOfficeRadarIntervals(t *testing.T) {
	for _, tc := range []struct {
		r, h float64
		want int
	}{
		{24.9, 12, 2},
		{39.4, 12, 3},
		{54, 12, 5},
		{112, 12, 9},
		{141, 12, 10},
		{72.8, 9.75, 7},
		{59.9, 17.25, 3},
	} {
		if got := officeRadarIntervals(tc.r, tc.h); got != tc.want {
			t.Errorf("officeRadarIntervals(%v, %v) = %d, want %d", tc.r, tc.h, got, tc.want)
		}
	}
}

// TestRender_OfficeRadarEndsAtTheData holds an Office radar's value axis
// to end at the first multiple of its unit the values reach, without the
// interval LibreOffice's border rule adds for values to 5.
func TestRender_OfficeRadarEndsAtTheData(t *testing.T) {
	for _, tc := range []struct {
		rules Rules
		want  string
	}{
		{OfficeRules, "5"},
		{LibreOfficeRules, "6"},
	} {
		ax := plainAxes()
		ax[1].Labels = LabelNextTo
		c := &Chart{Rules: tc.rules, Axes: ax, Groups: []*Group{{Kind: Radar, XAxis: 0, YAxis: 1, Series: []*Series{{
			Categories: Data{Values: []Value{Str("A"), Str("B"), Str("C"), Str("D"), Str("E")}, Cached: true},
			Values:     Data{Values: nums(1, 2, 3, 4, 5), Cached: true},
			Border:     &Stroke{Color: red, Width: 1},
		}}}}}
		got := texts(Render(context.Background(), ahem(t), c, typeset.Rect{Width: 300, Height: 300}))
		if len(got) == 0 || got[len(got)-1] != tc.want {
			t.Errorf("rules %v: value labels %q, want the last %q", tc.rules, got, tc.want)
		}
	}
}

// TestOfficeRightAxisRoom gives back the room the labels of a value axis at
// the right of the plot area take past its edge, which Office counts a
// scatter's x axis with, and nothing for an axis at the left.
func TestOfficeRightAxisRoom(t *testing.T) {
	inner := typeset.Rect{X: 50, Y: 10, Width: 200, Height: 100}
	label := func(cx float64) tickLabel { return tickLabel{b: &block{w: 6, h: 10}, cx: cx, cy: 50} }
	right := &dim{vertical: true, ax: &Axis{Position: AxisRight}, labels: []tickLabel{label(260), label(262)}}
	left := &dim{vertical: true, ax: &Axis{Position: AxisLeft}, labels: []tickLabel{label(40)}}
	if got := officeRightAxisRoom([]*dim{left, right}, inner); math.Abs(got-15) > 1e-9 {
		t.Errorf("room %v, want 15", got)
	}
	if got := officeRightAxisRoom([]*dim{left}, inner); got != 0 {
		t.Errorf("room %v without a right axis, want 0", got)
	}
}

// TestRender_OfficeRadarValueGap ends a radar's value labels
// officeRadarValueGap ems left of the spoke they label under Office's
// rules, labelSpacing points under LibreOffice's.
func TestRender_OfficeRadarValueGap(t *testing.T) {
	for _, tc := range []struct {
		rules Rules
		want  float64
	}{
		{OfficeRules, officeRadarValueGap * 10},
		{LibreOfficeRules, labelSpacing},
	} {
		ax := plainAxes()
		ax[1].Labels = LabelNextTo
		ax[0].Style, ax[1].Style = TextStyle{Size: 10}, TextStyle{Size: 10}
		c := &Chart{Rules: tc.rules, Axes: ax, Groups: []*Group{{Kind: Radar, XAxis: 0, YAxis: 1, Series: []*Series{{
			Categories: Data{Values: []Value{Str("A"), Str("B"), Str("C"), Str("D"), Str("E")}, Cached: true},
			Values:     Data{Values: nums(1, 2, 3, 4, 5), Cached: true},
			Border:     &Stroke{Color: red, Width: 1},
		}}}}}
		frags := Render(context.Background(), ahem(t), c, typeset.Rect{Width: 300, Height: 300})
		top, zero := math.NaN(), math.NaN()
		walk(frags, 0, func(f typeset.Fragment, _ int) {
			if tx, ok := f.(*typeset.Text); ok {
				switch textOf(tx) {
				case "A":
					top = tx.Origin.X + 5
				case "0":
					zero = tx.Origin.X + 10
				}
			}
		})
		if got := top - zero; math.Abs(got-tc.want) > 1e-6 {
			t.Errorf("rules %v: the 0 ends %.3f left of the spoke, want %.3f", tc.rules, got, tc.want)
		}
	}
}

// TestOfficeRadarName anchors a radar's category labels 1.04 radii out:
// the top label's box bottom on the point, the bottom label's top, a
// slanted spoke's label beside the point, centred on its height.
func TestOfficeRadarName(t *testing.T) {
	const cx, cy, r, w, h = 100.0, 100.0, 50.0, 20.0, 12.0
	for _, tc := range []struct {
		name   string
		a      float64
		wx, wy float64
	}{
		{"top", math.Pi / 2, 100, 100 - 52 - 6},
		{"bottom", -math.Pi / 2, 100, 100 + 52 + 6},
		{"right", 0, 100 + 52 + 10, 100},
		{"lower left", -3 * math.Pi / 4, 100 - 52*math.Sqrt2/2 - 10, 100 + 52*math.Sqrt2/2},
	} {
		x, y := officeRadarName(tc.a, cx, cy, r, w, h)
		if math.Abs(x-tc.wx) > 1e-6 || math.Abs(y-tc.wy) > 1e-6 {
			t.Errorf("%s: box centre (%.3f, %.3f), want (%.3f, %.3f)", tc.name, x, y, tc.wx, tc.wy)
		}
	}
}

// TestRender_OfficePieLabelInFrame holds a workbook's best-fit pie label
// that Excel sets outside to officeFrameInset inside the chart's frame:
// the 24 pt label of a 2 per cent sector at twelve o'clock, whose place
// past the rim would cross the frame's top, stops officeFrameInset under
// it.
func TestRender_OfficePieLabelInFrame(t *testing.T) {
	s := &Series{Values: Data{Values: nums(2, 98), Cached: true}, Fill: &Paint{Color: red},
		Labels: Labels{ShowPercent: true, Placement: LabelBestFit, Style: TextStyle{Size: 24, Color: typeset.Black}}}
	c := &Chart{Rules: OfficeRules, Groups: []*Group{{Kind: Pie, XAxis: -1, YAxis: -1, Series: []*Series{s}}}}
	frame := typeset.Rect{X: 20, Y: 30, Width: 300, Height: 200}
	top := math.Inf(1)
	walk(Render(context.Background(), ahem(t), c, frame), 0, func(fr typeset.Fragment, _ int) {
		if tx, ok := fr.(*typeset.Text); ok && len(tx.Glyphs) == 2 {
			top = math.Min(top, tx.Origin.Y-0.8*tx.Size)
		}
	})
	if want := frame.Y + officeFrameInset; math.Abs(top-want) > 0.5 {
		t.Errorf("label's top at %.2f, want %.2f, officeFrameInset under the frame's top", top, want)
	}
}
