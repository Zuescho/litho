package chart

import (
	"context"
	"math"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// column3D returns a clustered 3-D column chart of three series over four
// categories, seen from rotX 15 and rotY 20 with right-angled axes, as
// litho/pptx chart-3d's first chart.
func column3D() *Chart {
	g := &Group{Kind: Bar, ThreeD: true, GapWidth: 150, GapDepth: 150, XAxis: 0, YAxis: 1, ZAxis: -1}
	for i, col := range []typeset.Color{red, blue, {R: 0.5, G: 0.5, B: 0.5, A: 1}} {
		g.Series = append(g.Series, &Series{Index: i, Values: Data{Values: nums(4, 2, 3, 4), Cached: true}, Fill: &Paint{Color: col}})
	}
	return &Chart{
		Axes:   plainAxes(),
		Groups: []*Group{g},
		View3D: &View3D{RotX: 15, RotY: 20, Depth: 100, Perspective: 30, RightAngle: true},
	}
}

// The plot of litho/pptx chart-3d's clustered column, in pixels of
// PowerPoint's 100 ppi bitmap: the projected box spans 527.5 by 190.5
// pixels; its front plane is 505 wide and 172 high, and its floor 70
// deep, its back wall 23.9 pixels right of and 18.1 above the front.
func TestProjection_MatchesPowerPointColumn(t *testing.T) {
	c := column3D()
	rd := &renderer{ctx: context.Background(), c: c}
	p := rd.threeD(c.Groups[0])
	if p == nil {
		t.Fatal("no projection for a 3-D bar group")
	}
	x := &dim{category: true, n: 4, between: true}
	inner := typeset.Rect{X: 2, Y: 3.5, Width: 527.5, Height: 190.5}
	f := p.layout(rd, c.Groups[0], x, inner)
	for _, tc := range []struct {
		name      string
		got, want float64
	}{
		{"front width", f.Width, 505},
		{"front height", f.Height, 172},
		{"depth", p.depth, 70},
		{"back wall right", p.depth * p.dx, 23.9},
		{"back wall up", p.depth * p.dy, 18.1},
		{"front left", f.X, 2},
		{"front bottom", f.Y + f.Height, 194},
	} {
		if math.Abs(tc.got-tc.want) > 2 {
			t.Errorf("%s = %.2f, want %.2f within 2 pixels", tc.name, tc.got, tc.want)
		}
	}
	// A bar 28 pixels wide is 28 deep, centred in its row: 21 pixels
	// behind the floor's front edge.
	z0, z1 := p.row(0)
	if math.Abs(z1-z0-28) > 1 || math.Abs(z0-21) > 1 {
		t.Errorf("bar depths %.2f to %.2f, want 21 to 49", z0, z1)
	}
}

// TestProjection_RightAngleHeightPercent sizes Office's right-angled box
// by its height percentage: the value axis takes hPercent of the category
// axis's length, columns up the page and bars across it, and the box with
// its depth's rise takes officeRightAngleFill of the plot area where it
// binds, centred on it. The plot area is test.pptx's, placed at 275.0 by
// 187.4 pt.
func TestProjection_RightAngleHeightPercent(t *testing.T) {
	inner := typeset.Rect{X: 201.85, Y: 152.43, Width: 275.04, Height: 187.36}
	for _, tc := range []struct {
		hp         float64
		horizontal bool
		// The value and category axes' lengths PowerPoint prints.
		value, category float64
	}{
		{50, false, 133.2, 265.68},
		{82, false, 180.0, 219.6},
		{150, false, 182.88, 122.4},
		{200, false, 183.6, 92.16},
		{82, true, 150.48, 182.16},
		{150, true, 265.68, 175.68},
	} {
		c := column3D()
		c.Rules = OfficeRules
		c.View3D.Height = tc.hp
		c.Groups[0].GapDepth = 0
		c.Groups[0].Horizontal = tc.horizontal
		rd := &renderer{ctx: context.Background(), c: c}
		p := rd.threeD(c.Groups[0])
		f := p.layout(rd, c.Groups[0], &dim{category: true, n: 4, between: true}, inner)
		value, category := f.Height, f.Width
		if tc.horizontal {
			value, category = f.Width, f.Height
		}
		if math.Abs(value-tc.hp/100*category) > 1e-9 {
			t.Errorf("hPercent %v: value axis %.2f over category axis %.2f, want %v%%", tc.hp, value, category, tc.hp)
		}
		if math.Abs(value-tc.value) > 2.5 || math.Abs(category-tc.category) > 2.5 {
			t.Errorf("hPercent %v, horizontal %v: axes %.2f and %.2f, want PowerPoint's %.2f and %.2f within 2.5 pt", tc.hp, tc.horizontal, value, category, tc.value, tc.category)
		}
		if !(p.solid > 0) || math.Abs(p.solid-p.depth) > 1e-9 {
			t.Errorf("hPercent %v: solids %.2f deep in a box %.2f deep, want one row as deep as the box", tc.hp, p.solid, p.depth)
		}
		b := p.box(f)
		if math.Abs(b.X+b.Width/2-(inner.X+inner.Width/2)) > 1e-9 || math.Abs(b.Y+b.Height/2-(inner.Y+inner.Height/2)) > 1e-9 {
			t.Errorf("hPercent %v: box %+v is not centred on %+v", tc.hp, b, inner)
		}
		if fill := math.Max(b.Width/inner.Width, b.Height/inner.Height); math.Abs(fill-officeRightAngleFill) > 1e-9 {
			t.Errorf("hPercent %v: box takes %.4f of the plot area, want %v", tc.hp, fill, officeRightAngleFill)
		}
	}
	// LibreOffice's rules do not read the height percentage.
	c := column3D()
	c.View3D.Height = 200
	rd := &renderer{ctx: context.Background(), c: c}
	p := rd.threeD(c.Groups[0])
	if f := p.layout(rd, c.Groups[0], &dim{category: true, n: 4, between: true}, inner); f.X != inner.X || f.Height > f.Width {
		t.Errorf("LibreOffice's right-angled box %+v, want the plot area filled", f)
	}
}

// TestProjection_RightAngleKeepsPlotProportions sizes Office's right-angled
// box without a height percentage: its front plane keeps the plot area's
// proportions, and the box with its depth's rise is officeRightAngleMargin
// shorter than the plot area, centred on it. The front planes are
// PowerPoint's, measured on test.pptx's columns in placed plot areas.
func TestProjection_RightAngleKeepsPlotProportions(t *testing.T) {
	for _, tc := range []struct {
		name          string
		width, height float64
		series        int
		depth         float64
		// The front plane PowerPoint prints.
		front, up float64
	}{
		{"three series", 275.04, 191.13, 3, 100, 262.08, 182.88},
		{"short plot", 275.04, 147.03, 3, 100, 259.2, 138.24},
		{"wide plot", 386.83, 187.36, 3, 100, 365.76, 177.12},
		{"one series", 279.49, 187.36, 1, 100, 262.08, 175.68},
		{"deep", 279.49, 187.36, 3, 300, 255.6, 171.36},
	} {
		c := column3D()
		c.Rules = OfficeRules
		c.View3D.Depth = tc.depth
		c.Groups[0].GapDepth = 0
		c.Groups[0].Series = c.Groups[0].Series[:tc.series]
		rd := &renderer{ctx: context.Background(), c: c}
		p := rd.threeD(c.Groups[0])
		inner := typeset.Rect{X: 68.96, Y: 152.43, Width: tc.width, Height: tc.height}
		f := p.layout(rd, c.Groups[0], &dim{category: true, n: 4, between: true}, inner)
		if math.Abs(f.Width-tc.front) > 1 || math.Abs(f.Height-tc.up) > 1 {
			t.Errorf("%s: front plane %.2f by %.2f, want PowerPoint's %.2f by %.2f within 1 pt", tc.name, f.Width, f.Height, tc.front, tc.up)
		}
		if math.Abs(f.Width*inner.Height-f.Height*inner.Width) > 1e-6 {
			t.Errorf("%s: front plane %.2f by %.2f, want the plot area's proportions", tc.name, f.Width, f.Height)
		}
		b := p.box(f)
		if math.Abs(b.X+b.Width/2-(inner.X+inner.Width/2)) > 1e-9 || math.Abs(b.Y+b.Height/2-(inner.Y+inner.Height/2)) > 1e-9 {
			t.Errorf("%s: box %+v is not centred on %+v", tc.name, b, inner)
		}
		if !(p.solid > 0) {
			t.Errorf("%s: solids %.2f deep, want depth", tc.name, p.solid)
		}
	}
	// LibreOffice's box fills the plot area.
	c := column3D()
	rd := &renderer{ctx: context.Background(), c: c}
	p := rd.threeD(c.Groups[0])
	inner := typeset.Rect{X: 68.96, Y: 152.43, Width: 275.04, Height: 191.13}
	if b := p.box(p.layout(rd, c.Groups[0], &dim{category: true, n: 4, between: true}, inner)); math.Abs(b.Width-inner.Width) > 1e-9 || math.Abs(b.Height-inner.Height) > 1e-9 {
		t.Errorf("LibreOffice's right-angled box %+v, want the plot area %+v filled", b, inner)
	}
}

// TestRender_RightAngleHeightPercentKeepsItsLabelRoom lays out a chart
// whose height percentage narrows its box: the value labels move with the
// box, and the box is centred on the plot area those labels leave, the
// one a box as wide as the plot area, at hPercent 50, is centred on. Seen
// from straight in front, the depth rises without moving the back wall
// sideways.
func TestRender_RightAngleHeightPercentKeepsItsLabelRoom(t *testing.T) {
	front := func(hp float64) typeset.Rect {
		c := column3D()
		c.Rules, c.PowerPoint = OfficeRules, true
		c.View3D.Height, c.View3D.RotY = hp, 0
		c.Axes[0].Labels, c.Axes[1].Labels = LabelNextTo, LabelNextTo
		c.Axes[1].Max, c.Axes[1].MajorUnit = 4, 1
		c.BackWall = Frame{Fill: &Paint{Color: green}}
		walls := paths(Render(context.Background(), ahem(t), c, typeset.Rect{Width: 400, Height: 240}), green)
		if len(walls) == 0 {
			t.Fatal("no back wall")
		}
		return bounds(walls[0])
	}
	whole, narrow := front(50), front(200)
	if narrow.Width > whole.Width/2 {
		t.Fatalf("back wall %.2f wide at hPercent 200, want under half of %.2f", narrow.Width, whole.Width)
	}
	if c0, c1 := whole.X+whole.Width/2, narrow.X+narrow.Width/2; math.Abs(c0-c1) > 0.5 {
		t.Errorf("back wall centred at %.2f, want the wide box's %.2f", c1, c0)
	}
}

// TestRender_RightAngleAutomaticPlotCountsOnItsFrontPlane lays out a box
// its height percentage sizes in an automatic plot area: the value axis
// counts its labels on the front plane and the category labels' room,
// without the rise of the box's depth, which would carry the chart 246 pt
// high to ten labels.
func TestRender_RightAngleAutomaticPlotCountsOnItsFrontPlane(t *testing.T) {
	values := func(h float64) int {
		c := column3D()
		c.Rules, c.PowerPoint = OfficeRules, true
		c.View3D.Height = 82
		c.Axes[0].Labels, c.Axes[1].Labels = LabelNextTo, LabelNextTo
		c.Axes[0].Style, c.Axes[1].Style = TextStyle{Size: 18}, TextStyle{Size: 18}
		for _, s := range c.Groups[0].Series {
			s.Values = Data{Values: nums(40, 20, 30, 90), Cached: true}
		}
		n := 0
		for _, s := range texts(Render(context.Background(), ahem(t), c, typeset.Rect{Width: 400, Height: h})) {
			if s != "" && s[0] >= '0' && s[0] <= '9' {
				n++
			}
		}
		// The four categories are numbered too.
		return n - 4
	}
	if n := values(246); n != 6 {
		t.Errorf("%d value labels in a chart 246 pt high, want 0 to 100 by 20", n)
	}
	if n := values(258); n != 10 {
		t.Errorf("%d value labels in a chart 258 pt high, want 0 to 90 by 10", n)
	}
}

// TestRender_PowerPointRightAngleCountsWithItsLabelRoom counts the value
// axis of PowerPoint's right-angled box without a height percentage in a
// plot area the file places on that plot area, with the room of its
// category labels given back (officeLabelRoom), on one line too. Excel and
// Word give back the room past one line, none here.
func TestRender_PowerPointRightAngleCountsWithItsLabelRoom(t *testing.T) {
	values := func(powerPoint bool, plot, h float64) int {
		c := column3D()
		c.Rules, c.PowerPoint = OfficeRules, powerPoint
		c.Groups[0].GapDepth = 0
		c.Axes[0].Labels, c.Axes[1].Labels = LabelNextTo, LabelNextTo
		c.Axes[0].Style, c.Axes[1].Style = TextStyle{Size: 18}, TextStyle{Size: 18}
		for _, s := range c.Groups[0].Series {
			s.Values = Data{Values: nums(40, 20, 30, 90), Cached: true}
		}
		if plot > 0 {
			c.PlotLayout = &ManualLayout{X: 0.15, Y: 0.05, Width: 0.7, Height: plot / h, Inner: true}
		}
		n := 0
		for _, s := range texts(Render(context.Background(), ahem(t), c, typeset.Rect{Width: 400, Height: h})) {
			if s != "" && s[0] >= '0' && s[0] <= '9' {
				n++
			}
		}
		// The four categories are numbered too.
		return n - 4
	}
	for _, tc := range []struct {
		powerPoint bool
		plot, h    float64
		want       int
	}{
		{true, 195, 300, 6},
		{true, 205, 300, 10},
		{false, 170, 300, 6},
		{false, 195, 300, 10},
	} {
		if n := values(tc.powerPoint, tc.plot, tc.h); n != tc.want {
			t.Errorf("PowerPoint %v, plot area %v pt in a chart %v pt high: %d value labels, want %d", tc.powerPoint, tc.plot, tc.h, n, tc.want)
		}
	}
}

// autoBox returns test.pptx's right-angled columns without a height
// percentage over 12, 25, 18 and 30, labels of size points, in an
// automatic plot area under OfficeRules: PowerPoint's, or Excel's, as
// columns or as bars.
func autoBox(powerPoint, bars bool, size float64) *Chart {
	c := column3D()
	c.Rules, c.PowerPoint = OfficeRules, powerPoint
	c.Groups[0].GapDepth = 0
	c.Groups[0].Horizontal = bars
	c.Axes[0].Labels, c.Axes[1].Labels = LabelNextTo, LabelNextTo
	c.Axes[0].Style, c.Axes[1].Style = TextStyle{Size: size}, TextStyle{Size: size}
	for _, s := range c.Groups[0].Series {
		s.Values = Data{Values: nums(12, 25, 18, 30), Cached: true}
	}
	return c
}

// valueLabels returns how many value labels c draws in r: the numbers it
// prints but the four categories'.
func valueLabels(t *testing.T, c *Chart, r typeset.Rect) int {
	t.Helper()
	n := 0
	for _, s := range texts(Render(context.Background(), ahem(t), c, r)) {
		if s != "" && s[0] >= '0' && s[0] <= '9' {
			n++
		}
	}
	return n - 4
}

// TestRender_OfficeAutomaticBoxTakesLabelRoomFromItsFront lays out Office's
// right-angled box without a height percentage in an automatic plot area:
// the value labels take their room over the front plane as over a flat
// plot area, half their line, and the box with its depth's rise stands
// half officeRightAngleMargin under the plot area they leave
// (labelRoomFrom), in PowerPoint and in Excel alike.
func TestRender_OfficeAutomaticBoxTakesLabelRoomFromItsFront(t *testing.T) {
	for _, powerPoint := range []bool{true, false} {
		c := autoBox(powerPoint, false, 18)
		c.BackWall = Frame{Fill: &Paint{Color: green}}
		walls := paths(Render(context.Background(), ahem(t), c, typeset.Rect{Width: 400, Height: 240}), green)
		if len(walls) == 0 {
			t.Fatal("no back wall")
		}
		// The 18 pt Ahem labels' line is 18 pt.
		if top, want := bounds(walls[0]).Y, officeTopPad+18.0/2+officeRightAngleMargin/2; math.Abs(top-want) > 0.01 {
			t.Errorf("PowerPoint %v: box top %.2f pt under the chart's top, want %.2f", powerPoint, top, want)
		}
	}
}

// TestRender_PowerPointAutomaticBoxCountsItsOwnLabels counts the value axis
// of PowerPoint's right-angled box without a height percentage in an
// automatic plot area on its front plane, 136.8 pt high in a chart 196 pt
// high and 140.8 pt at 200 pt, its 18 pt labels counted
// powerPointBoxLabelHeight high: three intervals and six, where the flat
// plot's labels with the category labels' room given back would count six
// at 196 pt.
func TestRender_PowerPointAutomaticBoxCountsItsOwnLabels(t *testing.T) {
	for _, tc := range []struct {
		h    float64
		want int
	}{
		{196, 4},
		{200, 7},
	} {
		if n := valueLabels(t, autoBox(true, false, 18), typeset.Rect{Width: 400, Height: tc.h}); n != tc.want {
			t.Errorf("chart %v pt high: %d value labels, want %d", tc.h, n, tc.want)
		}
	}
}

// TestPowerPointBoxLabelHeight holds the label height of PowerPoint's
// automatic box to the windows its probe counts leave on litho's front
// planes, at the sizes PowerPoint prints.
func TestPowerPointBoxLabelHeight(t *testing.T) {
	for _, tc := range []struct {
		size, lo, hi float64
	}{
		{10, 11.43, 12.06},
		{14, 14.91, 15.62},
		{18, 19.693, 19.696},
	} {
		if h := powerPointBoxLabelHeight(tc.size); !(h > tc.lo && h <= tc.hi) {
			t.Errorf("%v pt: label %.3f pt high, want in (%v, %v]", tc.size, h, tc.lo, tc.hi)
		}
	}
}

// TestRender_OfficeAutomaticBoxCountsAcrossOnItsPlotArea counts the value
// axis of Office's right-angled bars without a height percentage in an
// automatic plot area on the plot area the box fills (officeAcrossBox): in
// a chart 240 pt wide its front plane holds six pitches of 10 pt labels and
// the plot area seven, 0 to 30 by 5, and at 220 pt both hold six, 0 to 30
// by 10.
func TestRender_OfficeAutomaticBoxCountsAcrossOnItsPlotArea(t *testing.T) {
	for _, tc := range []struct {
		w    float64
		want int
	}{
		{220, 4},
		{240, 7},
	} {
		if n := valueLabels(t, autoBox(true, true, 10), typeset.Rect{Width: tc.w, Height: 170}); n != tc.want {
			t.Errorf("chart %v pt wide: %d value labels, want %d", tc.w, n, tc.want)
		}
	}
}

// TestRender_PowerPointPlacedBoxTakesBackLabelRoom lays out PowerPoint's
// right-angled box in a plot area the file places, under value labels 0
// to 90 by 10 whose first layout, before the axis's end went, was 0 to 100:
// the plot area grows left by the width "100" takes more than "90", and the
// front plane keeps the grown plot area's proportions. Excel keeps the
// placed plot area.
func TestRender_PowerPointPlacedBoxTakesBackLabelRoom(t *testing.T) {
	wall := func(powerPoint bool) typeset.Rect {
		c := column3D()
		c.Rules, c.PowerPoint = OfficeRules, powerPoint
		c.Groups[0].GapDepth = 0
		c.Axes[0].Labels, c.Axes[1].Labels = LabelNextTo, LabelNextTo
		c.Axes[0].Style, c.Axes[1].Style = TextStyle{Size: 18}, TextStyle{Size: 18}
		for _, s := range c.Groups[0].Series {
			s.Values = Data{Values: nums(40, 20, 30, 90), Cached: true}
		}
		c.PlotLayout = &ManualLayout{X: 0.15, Y: 0.05, Width: 0.7, Height: 230.0 / 300, Inner: true}
		c.BackWall = Frame{Fill: &Paint{Color: green}}
		frags := Render(context.Background(), ahem(t), c, typeset.Rect{Width: 400, Height: 300})
		top := ""
		for _, s := range texts(frags) {
			if s == "90" || s == "100" {
				top = max(top, s)
			}
		}
		if top != "90" {
			t.Fatalf("PowerPoint %v: value labels end at %q, want 0 to 90", powerPoint, top)
		}
		walls := paths(frags, green)
		if len(walls) == 0 {
			t.Fatal("no back wall")
		}
		return bounds(walls[0])
	}
	// One digit of 18 pt Ahem.
	const grown = 18.0
	for _, tc := range []struct {
		powerPoint bool
		width      float64
	}{
		{true, 280 + grown},
		{false, 280},
	} {
		w := wall(tc.powerPoint)
		if got, want := w.Width/w.Height, tc.width/230; math.Abs(got-want) > 1e-6 {
			t.Errorf("PowerPoint %v: back wall %.2f by %.2f, proportions %.4f, want the plot area's %.4f", tc.powerPoint, w.Width, w.Height, got, want)
		}
	}
}

// TestRender_PowerPointBoxBreaksLabelsShortOfTheSlot breaks a category
// label under PowerPoint's right-angled box without a height percentage
// once it is wider than powerPointBoxWrap of the front plane's distance
// between ticks: at 7.6 pt "AAA BBB" breaks under PowerPoint's box and
// stays whole under Excel's, which breaks at the whole distance.
func TestRender_PowerPointBoxBreaksLabelsShortOfTheSlot(t *testing.T) {
	broken := func(powerPoint bool, size float64) bool {
		c := column3D()
		c.Rules, c.PowerPoint = OfficeRules, powerPoint
		c.Groups[0].GapDepth = 0
		c.Axes[0].Labels, c.Axes[1].Labels = LabelNextTo, LabelNextTo
		c.Axes[0].Style = TextStyle{Size: size}
		for _, s := range c.Groups[0].Series {
			s.Categories = Data{Values: strs("AAA BBB", "CCC DDD", "EEE FFF", "GGG HHH"), Cached: true}
		}
		c.PlotLayout = &ManualLayout{X: 0.15, Y: 0.05, Width: 0.6, Height: 0.6, Inner: true}
		for _, s := range texts(Render(context.Background(), ahem(t), c, typeset.Rect{Width: 400, Height: 300})) {
			if s == "AAA BBB" {
				return false
			}
		}
		return true
	}
	for _, tc := range []struct {
		powerPoint bool
		size       float64
		broken     bool
	}{
		{true, 7.3, false},
		{true, 7.6, true},
		{false, 7.6, false},
	} {
		if got := broken(tc.powerPoint, tc.size); got != tc.broken {
			t.Errorf("PowerPoint %v, %v pt: label broken %v, want %v", tc.powerPoint, tc.size, got, tc.broken)
		}
	}
}

// TestRender_PowerPointPlacedBoxCountsClearOfTheEdge counts the value axis
// of PowerPoint's placed box without a height percentage, over data to 90
// in 18 pt Ahem, in a plot area 225 pt high: with its first labels, "100",
// nearer the chart's edge than powerPointLabelClearance, on the plot area
// with the category labels' room, 0 to 90 by 10; with them clear of it, on
// the plot area alone and against the axis to 100, room for nine intervals
// where 0 to 100 by 10 takes ten, 0 to 100 by 20.
func TestRender_PowerPointPlacedBoxCountsClearOfTheEdge(t *testing.T) {
	values := func(x float64) int {
		c := column3D()
		c.Rules, c.PowerPoint = OfficeRules, true
		c.Groups[0].GapDepth = 0
		c.Axes[0].Labels, c.Axes[1].Labels = LabelNextTo, LabelNextTo
		c.Axes[0].Style, c.Axes[1].Style = TextStyle{Size: 18}, TextStyle{Size: 18}
		for _, s := range c.Groups[0].Series {
			s.Values = Data{Values: nums(40, 20, 30, 90), Cached: true}
		}
		c.PlotLayout = &ManualLayout{X: x, Y: 0.05, Width: 0.6, Height: 0.75, Inner: true}
		n := 0
		for _, s := range texts(Render(context.Background(), ahem(t), c, typeset.Rect{Width: 400, Height: 300})) {
			if s != "" && s[0] >= '0' && s[0] <= '9' {
				n++
			}
		}
		// The four categories are numbered too.
		return n - 4
	}
	if n := values(0.15); n != 10 {
		t.Errorf("labels at the edge: %d value labels, want 0 to 90 by 10", n)
	}
	if n := values(0.3); n != 6 {
		t.Errorf("labels clear of the edge: %d value labels, want 0 to 100 by 20", n)
	}
}

// TestPowerPointLabelClearance holds the clearance of PowerPoint's placed
// box to the window its probe counts leave on litho's first labels, laid
// out at Office's gap: above the inset of every slide that counts with the
// category labels' room, at or under that of every one that counts on the
// plot area alone.
func TestPowerPointLabelClearance(t *testing.T) {
	if lo, hi := 5.585, 5.780; !(powerPointLabelClearance > lo && powerPointLabelClearance <= hi) {
		t.Errorf("clearance %v pt, want in (%v, %v]", powerPointLabelClearance, lo, hi)
	}
}

// TestRender_PowerPointPlacedBoxKeepsLabelsInside lays out PowerPoint's
// right-angled box in a plot area the file places so near the chart's left
// edge that its value labels, 0 to 100 by 20 in 18 pt Ahem, would stand
// left of it: PowerPoint moves the plot area right until they stand
// powerPointLabelInset inside the edge, where Excel leaves them.
func TestRender_PowerPointPlacedBoxKeepsLabelsInside(t *testing.T) {
	left := func(powerPoint bool) float64 {
		c := column3D()
		c.Rules, c.PowerPoint = OfficeRules, powerPoint
		c.Groups[0].GapDepth = 0
		c.Axes[0].Labels, c.Axes[1].Labels = LabelNextTo, LabelNextTo
		c.Axes[0].Style, c.Axes[1].Style = TextStyle{Size: 18}, TextStyle{Size: 18}
		for _, s := range c.Groups[0].Series {
			s.Values = Data{Values: nums(40, 20, 30, 90), Cached: true}
		}
		c.PlotLayout = &ManualLayout{X: 0.02, Y: 0.05, Width: 0.6, Height: 0.5, Inner: true}
		x := math.Inf(1)
		walk(Render(context.Background(), ahem(t), c, typeset.Rect{Width: 400, Height: 300}), 0, func(fr typeset.Fragment, _ int) {
			// The value labels stand left of the numbered categories.
			if tx, ok := fr.(*typeset.Text); ok && len(tx.Glyphs) > 0 && tx.Glyphs[0].Text >= "0" && tx.Glyphs[0].Text <= "9" {
				x = math.Min(x, tx.Origin.X)
			}
		})
		return x
	}
	if got := left(true); math.Abs(got-powerPointLabelInset) > 0.01 {
		t.Errorf("PowerPoint: value labels start %.3f pt from the chart's edge, want %v", got, powerPointLabelInset)
	}
	if got := left(false); got >= 0 {
		t.Errorf("Excel: value labels start %.3f pt from the chart's edge, want left of it", got)
	}
}

// TestRender_PowerPointPlacedBoxLabels lays out the labels of PowerPoint's
// right-angled box in a plot area the file places as under an automatic
// one: the category labels officeUnderLabelGap under the front plane in
// Office's lines, the value labels officeSideGap left of it, where
// Excel keeps LibreOffice's gap and line. 18 pt Ahem labels, whose line is
// 1 em, ascent 0.8 em, glyphs 1 em wide; seen from straight in front, the
// back wall is the front plane.
func TestRender_PowerPointPlacedBoxLabels(t *testing.T) {
	gaps := func(powerPoint bool) (float64, float64) {
		c := column3D()
		c.Rules, c.PowerPoint = OfficeRules, powerPoint
		c.View3D.RotX, c.View3D.RotY = 0, 0
		c.Axes[0].Labels, c.Axes[1].Labels = LabelNextTo, LabelNextTo
		c.Axes[0].Style, c.Axes[1].Style = TextStyle{Size: 18}, TextStyle{Size: 18}
		for _, s := range c.Groups[0].Series {
			s.Categories = Data{Values: strs("A", "B", "C", "D"), Cached: true}
		}
		c.PlotLayout = &ManualLayout{X: 0.2, Y: 0.05, Width: 0.7, Height: 0.6, Inner: true}
		c.BackWall = Frame{Fill: &Paint{Color: green}}
		frags := Render(context.Background(), ahem(t), c, typeset.Rect{Width: 400, Height: 300})
		walls := paths(frags, green)
		if len(walls) == 0 {
			t.Fatal("no back wall")
		}
		w := bounds(walls[0])
		base, right := math.NaN(), math.NaN()
		walk(frags, 0, func(fr typeset.Fragment, _ int) {
			tx, ok := fr.(*typeset.Text)
			if !ok || len(tx.Glyphs) == 0 {
				return
			}
			switch tx.Glyphs[0].Text {
			case "A":
				base = tx.Origin.Y
			case "0":
				if len(tx.Glyphs) == 1 {
					right = tx.Origin.X + 18
				}
			}
		})
		return base - (w.Y + w.Height), w.X - right
	}
	under, beside := gaps(true)
	if want := float64(officeUnderLabelGap*18) + float64(0.8*18); math.Abs(under-want) > 0.01 {
		t.Errorf("PowerPoint: category baseline %.3f pt under the front plane, want %.3f", under, want)
	}
	if want := float64(powerPointSideLabelGap * 18); math.Abs(beside-want) > 0.01 {
		t.Errorf("PowerPoint: value labels end %.3f pt left of the front plane, want %.3f", beside, want)
	}
	under, beside = gaps(false)
	if want := labelSpacing + float64((chartLineHeight-1)*18/2) + float64(0.8*18); math.Abs(under-want) > 0.01 {
		t.Errorf("Excel: category baseline %.3f pt under the front plane, want %.3f", under, want)
	}
	if math.Abs(beside-labelSpacing) > 0.01 {
		t.Errorf("Excel: value labels end %.3f pt left of the front plane, want %.3f", beside, labelSpacing)
	}
}

func TestRender_ThreeDFacesAreShaded(t *testing.T) {
	c := column3D()
	frags := Render(context.Background(), ahem(t), c, chartRect)
	for _, f := range []float64{1, faceUp, faceSide} {
		if n := len(paths(frags, shade(red, f))); n != 4 {
			t.Errorf("%d faces of red shaded %.2f, want 4", n, f)
		}
	}
	// The top of a bar runs back from its front's upper edge: up and to
	// the right.
	front, top := bounds(paths(frags, red)[0]), bounds(paths(frags, shade(red, faceUp))[0])
	if !(top.Y < front.Y && top.X+top.Width > front.X+front.Width && math.Abs(top.Y+top.Height-front.Y) < 1e-6) {
		t.Errorf("top %+v does not stand on front %+v", top, front)
	}
}

func TestRender_ThreeDPaintsBackToFront(t *testing.T) {
	c := column3D()
	c.Groups[0].Rows = true
	frags := Render(context.Background(), ahem(t), c, chartRect)
	// The first series stands in the front row, so it is drawn last.
	last := map[typeset.Color]int{}
	i := 0
	walk(frags, 0, func(f typeset.Fragment, _ int) {
		if p, ok := f.(*typeset.Path); ok && p.Fill != nil {
			last[p.Fill.Color] = i
		}
		i++
	})
	if !(last[red] > last[blue] && last[blue] > last[typeset.Color{R: 0.5, G: 0.5, B: 0.5, A: 1}]) {
		t.Errorf("fronts drawn at %v, want the first series last", last)
	}
}

func TestRender_FlatWithoutView(t *testing.T) {
	c := column3D()
	c.View3D = nil
	frags := Render(context.Background(), ahem(t), c, chartRect)
	if n := len(paths(frags, shade(red, faceUp))); n != 0 {
		t.Errorf("%d shaded faces without a view, want 0", n)
	}
	if n := len(paths(frags, red)); n != 4 {
		t.Errorf("%d red bars, want 4", n)
	}
}

func TestRender_PieTilt(t *testing.T) {
	c := &Chart{
		Groups: []*Group{{Kind: Pie, ThreeD: true, XAxis: -1, YAxis: -1, Series: []*Series{
			{Values: Data{Values: nums(1), Cached: true}, Fill: &Paint{Color: red}},
		}}},
		View3D: &View3D{RotX: 15, Depth: 100, RightAngle: true},
	}
	frags := Render(context.Background(), ahem(t), c, chartRect)
	top := paths(frags, red)
	rim := paths(frags, shade(red, pieRim))
	if len(top) != 1 || len(rim) != 1 {
		t.Fatalf("got %d tops and %d rims, want 1 each", len(top), len(rim))
	}
	// poi/xlsx 45544: a pie at rotX 15 without perspective is 0.258 of
	// its width high, its rim 0.2375 of its radius.
	b, rb := bounds(top[0]), bounds(rim[0])
	if got := b.Height / b.Width; math.Abs(got-0.258) > 0.005 {
		t.Errorf("height over width %.4f, want 0.258", got)
	}
	if got := (rb.Y + rb.Height - (b.Y + b.Height)) / (b.Width / 2); math.Abs(got-0.2375) > 0.01 {
		t.Errorf("rim over radius %.4f, want 0.2375", got)
	}
}

func TestHull(t *testing.T) {
	pts := []typeset.Point{{X: 0, Y: 0}, {X: 2, Y: 0}, {X: 1, Y: 1}, {X: 2, Y: 2}, {X: 0, Y: 2}, {X: 1, Y: 0}}
	h := hull(pts)
	if len(h) != 4 {
		t.Errorf("hull %v, want the 4 corners", h)
	}
}

// TestRender_Office3DValueAxisEnd holds a three-dimensional value axis
// under OfficeRules to the multiple of its major unit the data reach,
// without LibreOffice's interval for data at the end, its unit counted on
// the axis without that interval: data up to 4 run to 4; data up to 5 run
// to 5 by 0.5 where the front plane holds ten 12 pt labels, though the
// axis to 5.5 takes eleven intervals, and by 1 where it holds nine.
func TestRender_Office3DValueAxisEnd(t *testing.T) {
	for _, tc := range []struct {
		top, height   float64
		want, refused []string
	}{
		{4, 300, []string{" 3.5 ", " 4 "}, []string{" 4.5 "}},
		{5, 300, []string{" 4.5 ", " 5 "}, []string{" 5.5 ", " 6 "}},
		{5, 160, []string{" 4 ", " 5 "}, []string{" 0.5 ", " 4.5 ", " 6 "}},
	} {
		c := column3D()
		c.Rules = OfficeRules
		c.Groups[0].Series[0].Values = Data{Values: nums(tc.top, 2, 3, 4), Cached: true}
		c.Axes[0].Labels, c.Axes[1].Labels = LabelNextTo, LabelNextTo
		c.Axes[1].Style = TextStyle{Size: 12}
		frags := Render(context.Background(), ahem(t), c, typeset.Rect{Width: 361.2, Height: tc.height})
		// The category labels come first: the value axis's follow them.
		got := " " + strings.Join(texts(frags)[4:], " ") + " "
		for _, w := range tc.want {
			if !strings.Contains(got, w) {
				t.Errorf("data up to %v, %v pt: labels = %q, want %q among them", tc.top, tc.height, got, w)
			}
		}
		for _, r := range tc.refused {
			if strings.Contains(got, r) {
				t.Errorf("data up to %v, %v pt: labels = %q, want no %q", tc.top, tc.height, got, r)
			}
		}
	}
}

// TestRender_OfficeObliqueTakesOfficeRoom lays an oblique 3-D plot out in
// the room Office gives a flat one: the back wall's top lies where the
// flat chart's plot area starts, lowered by no more than the box's margin
// (officeRightAngleMargin).
func TestRender_OfficeObliqueTakesOfficeRoom(t *testing.T) {
	r := typeset.Rect{Width: 361.2, Height: 300}
	flat, _ := plotBounds(t, officeChart(4, 2, 3, 4), r)
	c := column3D()
	c.Rules = OfficeRules
	c.Axes[0].Labels, c.Axes[1].Labels = LabelNextTo, LabelNextTo
	c.BackWall = Frame{Fill: &Paint{Color: green}}
	walls := paths(Render(context.Background(), ahem(t), c, r), green)
	if len(walls) == 0 {
		t.Fatal("no back wall")
	}
	if top := bounds(walls[0]).Y; top < flat.Y-0.5 || top > flat.Y+officeRightAngleMargin {
		t.Errorf("back wall top = %.2f, want the flat plot area's %.2f lowered by at most %v", top, flat.Y, officeRightAngleMargin)
	}
}

// TestRender_OfficeObliqueCountsItsFrontPlane counts the value axis of an
// Office oblique 3-D plot on its front plane, without the interval the
// border rule adds: 0 to 30 by 10 over 12 to 30 in a short frame, where
// the axis to 40 takes four intervals the front plane has no room for.
func TestRender_OfficeObliqueCountsItsFrontPlane(t *testing.T) {
	c := column3D()
	c.Rules, c.PowerPoint = OfficeRules, true
	c.Groups[0].Series = c.Groups[0].Series[:1]
	c.Groups[0].Series[0].Values = Data{Values: nums(12, 25, 18, 30), Cached: true}
	c.Axes[0].Labels, c.Axes[1].Labels = LabelNextTo, LabelNextTo
	c.Axes[1].Style = TextStyle{Size: 10}
	got := " " + strings.Join(texts(Render(context.Background(), ahem(t), c, typeset.Rect{Width: 216, Height: 100.8})), " ") + " "
	if !strings.Contains(got, " 10 ") || strings.Contains(got, " 40 ") {
		t.Errorf("labels = %q, want 0 to 30 by 10", got)
	}
}

// TestTrimScale_DropsTheIntervalNoValueReaches pins which end interval a
// trimmed scale loses: the one past the first multiple of the major unit
// the data reach, at an automatic end the border rule extends, a maximum
// above zero or a minimum below it.
func TestTrimScale_DropsTheIntervalNoValueReaches(t *testing.T) {
	fixed := &Axis{Min: math.NaN(), Max: 6, MajorUnit: math.NaN(), MinorUnit: math.NaN()}
	for _, tc := range []struct {
		name             string
		sc               scale
		ax               *Axis
		lo, hi           float64
		wantMin, wantMax float64
	}{
		{"data at the multiple below the end", scale{min: 0, max: 6, major: 1}, nil, 1, 5, 0, 5},
		{"data past the multiple below the end", scale{min: 0, max: 6, major: 2}, nil, 1, 4.8, 0, 6},
		{"a rounding short of the multiple", scale{min: 0, max: 0.6, major: 0.1}, nil, 0.1, 0.6 - 0.1, 0, 0.5},
		{"negative data", scale{min: -6, max: 0, major: 1}, nil, -5, -1, -5, 0},
		{"a minimum above zero", scale{min: 0.09, max: 0.14, major: 0.01}, nil, 0.109, 0.13, 0.09, 0.13},
		{"an end the axis fixes", scale{min: 0, max: 6, major: 1}, fixed, 1, 5, 0, 6},
		{"one interval", scale{min: 0, max: 1, major: 1}, nil, 0, 0, 0, 1},
		{"a logarithmic scale", scale{min: 1, max: 1000, major: 1, log: 10}, nil, 1, 10, 1, 1000},
	} {
		got := trimScale(tc.sc, tc.ax, tc.lo, tc.hi)
		if got.min != tc.wantMin || math.Abs(got.max-tc.wantMax) > 1e-12 || got.major != tc.sc.major {
			t.Errorf("%s: from %v to %v by %v, want from %v to %v by %v", tc.name, got.min, got.max, got.major, tc.wantMin, tc.wantMax, tc.sc.major)
		}
		if tc.sc.log > 0 {
			continue
		}
		// The count the automatic scale makes without the dropped
		// intervals agrees with the scale trimScale leaves.
		autoMin, autoMax := tc.ax == nil || math.IsNaN(tc.ax.Min), tc.ax == nil || math.IsNaN(tc.ax.Max)
		dropped := math.Round((tc.sc.max - tc.sc.min - (got.max - got.min)) / tc.sc.major)
		if n := trimmedEnds(tc.sc.min, tc.sc.max, tc.sc.major, tc.lo, tc.hi, autoMin, autoMax); n != dropped {
			t.Errorf("%s: trimmedEnds = %v, want %v", tc.name, n, dropped)
		}
	}
}

// turned3D returns a 3-D column chart of one series over three categories
// in Office's default view, rotX 15, rotY 20 and perspective 30, axes not
// at right angles, as openxmlsdk/xlsx Axis_Title-O12's first chart.
func turned3D() *Chart {
	g := &Group{Kind: Bar, ThreeD: true, Rows: true, GapWidth: 150, GapDepth: 150, XAxis: 0, YAxis: 1, ZAxis: -1}
	g.Series = append(g.Series, &Series{Values: Data{Values: nums(1, 2, 3), Cached: true}, Fill: &Paint{Color: red}})
	return &Chart{
		Rules:  OfficeRules,
		Axes:   plainAxes(),
		Groups: []*Group{g},
		View3D: &View3D{RotX: 15, RotY: 20, Depth: 100, Perspective: 30},
	}
}

// TestProjection_TurnedMatchesExcel holds the turned view to the box
// fitted to Excel's tick marks of openxmlsdk/xlsx Axis_Title-O12's first
// chart: in its plot area, 221.94 by 151.62 pt, the box's eight corners
// stand where Excel's projection puts them.
func TestProjection_TurnedMatchesExcel(t *testing.T) {
	c := turned3D()
	rd := &renderer{ctx: context.Background(), c: c}
	p := rd.threeD(c.Groups[0])
	if p == nil || !p.turned {
		t.Fatalf("projection %+v, want the turned view", p)
	}
	x := &dim{category: true, n: 3, between: true}
	inner := typeset.Rect{X: 203.16, Y: 94.08, Width: 221.94, Height: 151.62}
	f := p.layout(rd, c.Groups[0], x, inner)
	// Excel's corners, front then back, left to right, bottom then top.
	want := map[[3]int]typeset.Point{
		{0, 0, 0}: {X: 210.68, Y: 205.64}, {1, 0, 0}: {X: 404.58, Y: 229.69},
		{1, 0, 1}: {X: 417.70, Y: 207.48}, {0, 0, 1}: {X: 240.50, Y: 187.93},
		{0, 1, 0}: {X: 206.36, Y: 117.50}, {1, 1, 0}: {X: 408.85, Y: 131.02},
		{1, 1, 1}: {X: 422.06, Y: 118.53}, {0, 1, 1}: {X: 237.73, Y: 107.63},
	}
	for k, w := range want {
		x := f.X + float64(k[0])*f.Width
		y := f.Y + f.Height - float64(k[1])*f.Height
		z := float64(k[2]) * p.depth
		got := p.at(x, y, z)
		if math.Hypot(got.X-w.X, got.Y-w.Y) > 2.5 {
			t.Errorf("corner %v at %.2f, %.2f, want %.2f, %.2f within 2.5 pt", k, got.X, got.Y, w.X, w.Y)
		}
	}
}

// TestRender_TurnedSeesTheRightSide draws a turned column chart seen from
// the right and from above: each bar shows its front, its right side and
// its top, and the side faces stand right of their fronts.
func TestRender_TurnedSeesTheRightSide(t *testing.T) {
	c := turned3D()
	frags := Render(context.Background(), ahem(t), c, chartRect)
	fronts, sides, tops := paths(frags, red), paths(frags, shade(red, faceSide)), paths(frags, shade(red, faceUp))
	if len(fronts) != 3 || len(sides) != 3 || len(tops) != 3 {
		t.Fatalf("%d fronts, %d sides, %d tops, want 3 each", len(fronts), len(sides), len(tops))
	}
	for i := range fronts {
		f, s, top := bounds(fronts[i]), bounds(sides[i]), bounds(tops[i])
		if s.X+s.Width <= f.X+f.Width || top.Y >= f.Y {
			t.Errorf("bar %d: front %+v, side %+v, top %+v: the side and top do not stand right of and above the front", i, f, s, top)
		}
	}
}

// TestRender_TurnedHoldsExtremeViews draws the turned view at the ends of
// the schema's ranges: every point it draws is finite and inside the
// chart.
func TestRender_TurnedHoldsExtremeViews(t *testing.T) {
	for _, v := range []View3D{
		{RotX: 90, RotY: 360, Depth: 2000, Perspective: 240, Height: 500},
		{RotX: -90, RotY: 0, Depth: 20, Perspective: 0, Height: 5},
		{RotX: 89, RotY: 179, Depth: 2000, Perspective: 240},
		{RotX: math.NaN(), RotY: math.Inf(1), Depth: math.NaN(), Perspective: math.NaN(), Height: math.NaN()},
	} {
		c := turned3D()
		c.View3D = &v
		frags := Render(context.Background(), ahem(t), c, chartRect)
		walk(frags, 0, func(f typeset.Fragment, _ int) {
			p, ok := f.(*typeset.Path)
			if !ok {
				return
			}
			for _, op := range p.Ops {
				n := 1
				switch op.Kind {
				case typeset.ClosePath:
					n = 0
				case typeset.CurveTo:
					n = 3
				}
				for _, q := range op.P[:n] {
					if !numeric.Finite(q.X) || !numeric.Finite(q.Y) || q.X < chartRect.X-1 || q.Y < chartRect.Y-1 || q.X > chartRect.X+chartRect.Width+1 || q.Y > chartRect.Y+chartRect.Height+1 {
						t.Fatalf("view %+v: point %v outside the chart %+v", v, q, chartRect)
					}
				}
			}
		})
	}
}

// TestLegend_RibbonKeysAsBox keys a three-dimensional line series as a
// box filled and outlined with its line, as Office does, where a flat
// line keys as a line.
func TestLegend_RibbonKeysAsBox(t *testing.T) {
	for _, threeD := range []bool{true, false} {
		c := turned3D()
		g := c.Groups[0]
		g.Kind, g.ThreeD = Line, threeD
		g.Series[0].Fill = nil
		g.Series[0].Border = &Stroke{Color: blue, Width: 2.25}
		g.Series[0].Name = "A"
		c.Legend = &Legend{Position: LegendRight}
		rd := &renderer{ctx: context.Background(), c: c}
		es := rd.legendEntries(TextStyle{Size: 10}, 0)
		if len(es) != 1 {
			t.Fatalf("%d entries, want 1", len(es))
		}
		e := es[0]
		boxed := !e.lineKey && e.fill != nil && e.fill.Color == blue
		if boxed != threeD {
			t.Errorf("3-D %v: entry %+v, want a box key %v", threeD, e, threeD)
		}
	}
}

// TestRender_TurnedSeriesAxisTitle draws the title of the series axis of
// a turned view beside the names of its rows, as Excel does, and takes
// its room from the plot area.
func TestRender_TurnedSeriesAxisTitle(t *testing.T) {
	plot := func(title bool) ([]typeset.Fragment, float64) {
		c := turned3D()
		nan := math.NaN()
		z := &Axis{Kind: SeriesAxis, Labels: LabelNextTo, Min: nan, Max: nan, MajorUnit: nan, MinorUnit: nan, Style: TextStyle{Size: 10}}
		if title {
			z.Title = &Title{Text: "Depth", Style: TextStyle{Size: 10}}
		}
		c.Axes = append(c.Axes, z)
		c.Groups[0].ZAxis = 2
		c.Groups[0].Series[0].Name = "Row"
		frags := Render(context.Background(), ahem(t), c, chartRect)
		right := 0.0
		for _, p := range paths(frags, red) {
			b := bounds(p)
			right = math.Max(right, b.X+b.Width)
		}
		return frags, right
	}
	frags, withTitle := plot(true)
	if !strings.Contains(strings.Join(texts(frags), " "), "Depth") {
		t.Errorf("texts %q lack the series axis title", texts(frags))
	}
	_, without := plot(false)
	if withTitle >= without {
		t.Errorf("bars end at %.2f with the title, %.2f without: the title takes no room", withTitle, without)
	}
}

// TestRender_TurnedSeriesAxisTitleFrame fills the box of the series axis
// title of a turned view with the title's frame, as Excel fills it, the
// title's text inside the box.
func TestRender_TurnedSeriesAxisTitleFrame(t *testing.T) {
	c := turned3D()
	nan := math.NaN()
	c.Axes = append(c.Axes, &Axis{
		Kind: SeriesAxis, Labels: LabelNextTo, Min: nan, Max: nan, MajorUnit: nan, MinorUnit: nan, Style: TextStyle{Size: 10},
		Title: &Title{Text: "Depth", Style: TextStyle{Size: 10}, Frame: Frame{Fill: &Paint{Color: green}}},
	})
	c.Groups[0].ZAxis = 2
	c.Groups[0].Series[0].Name = "Row"
	frags := Render(context.Background(), ahem(t), c, chartRect)
	boxes := paths(frags, green)
	if len(boxes) != 1 {
		t.Fatalf("%d boxes filled with the title's frame, want 1", len(boxes))
	}
	b := bounds(boxes[0])
	found := false
	walk(frags, 0, func(fr typeset.Fragment, _ int) {
		if tx, ok := fr.(*typeset.Text); ok && len(tx.Glyphs) > 0 && tx.Glyphs[0].Text == "D" {
			found = true
			if tx.Origin.X < b.X || tx.Origin.X > b.X+b.Width {
				t.Errorf("title at x %.2f, outside its box %v", tx.Origin.X, b)
			}
		}
	})
	if !found {
		t.Error("no title drawn")
	}
}

// baselines returns the origin of each text of frags, by its text.
func baselines(frags []typeset.Fragment) map[string]typeset.Point {
	out := map[string]typeset.Point{}
	walk(frags, 0, func(f typeset.Fragment, _ int) {
		if tx, ok := f.(*typeset.Text); ok && len(tx.Glyphs) > 0 {
			out[textOf(tx)] = tx.Origin
		}
	})
	return out
}

// TestRender_TurnedTitleCentresOnItsProjectedAxis centres the unturned
// title of a turned view's value axis on the axis as the view projects
// it, its baseline halfway between those of the axis's first and last
// labels, as Excel centres it.
//
// # Corpus evidence
//
//   - openxmlsdk/xlsx: O14ISOStrict/Graphics/Axis_Title-O12-XL-ChartProperties.xlsx,
//     Excel: the value axis titles of charts 1 and 3, turned and across,
//     stand centred on the value labels, 161.6 and 631.3 pt down the page,
//     where the labels' ends stand 118.4 to 206.6 and 587.2 to 675.4 pt
//     down; the title under the category axis is centred on the front
//     plane's projected edge, 307.7 pt across where the edge runs 210.7
//     to 404.6. Centred on the front plane before its projection, they
//     stood 8.4 and 3.3 pt lower and 4.5 pt to the right.
func TestRender_TurnedTitleCentresOnItsProjectedAxis(t *testing.T) {
	c := turned3D()
	c.Axes[1].Labels = LabelNextTo
	c.Axes[1].Style = TextStyle{Size: 10}
	c.Axes[1].Title = &Title{Text: "V", Style: TextStyle{Size: 10}, Upright: true}
	b := baselines(Render(context.Background(), ahem(t), c, chartRect))
	lo, hi, title := b["0"], b["3"], b["V"]
	if lo == (typeset.Point{}) || hi == (typeset.Point{}) || title == (typeset.Point{}) {
		t.Fatalf("texts %v lack the labels 0 and 3 or the title", b)
	}
	if mid := (lo.Y + hi.Y) / 2; math.Abs(title.Y-mid) > 0.5 {
		t.Errorf("title's baseline at %.2f, want %.2f, halfway between the labels' %.2f and %.2f", title.Y, mid, hi.Y, lo.Y)
	}
}

// TestProjection_TurnedClusteredKeepsPlotProportions sizes the turned box
// of a clustered group, whose series share one row, at the plot area's
// proportions, as Excel draws it: in a plot area 323.6 by 145.9 pt its
// value axis projects 103.92 pt long. A group in rows takes the rows'
// height rule (officeAutoHeight), a box of 0.6 of those proportions and
// its depth.
func TestProjection_TurnedClusteredKeepsPlotProportions(t *testing.T) {
	inner := typeset.Rect{X: 72, Y: 80, Width: 323.6, Height: 145.9}
	axis := func(rows bool) (typeset.Rect, float64) {
		c := turned3D()
		c.Groups[0].Rows = rows
		c.Groups[0].Series[0].Values = Data{Values: nums(12, 25, 18, 30), Cached: true}
		rd := &renderer{ctx: context.Background(), c: c}
		p := rd.threeD(c.Groups[0])
		f := p.layout(rd, c.Groups[0], &dim{category: true, n: 4, between: true}, inner)
		return f, p.at(f.X, f.Y+f.Height, 0).Y - p.at(f.X, f.Y, 0).Y
	}
	f, span := axis(false)
	if got, want := f.Height/f.Width, inner.Height/inner.Width; math.Abs(got-want) > 1e-9 {
		t.Errorf("clustered front plane %.2f by %.2f, %.4f high over wide, want the plot area's %.4f", f.Width, f.Height, got, want)
	}
	if math.Abs(span-103.92) > 1 {
		t.Errorf("clustered value axis projects %.2f pt, want Excel's 103.92 within 1 pt", span)
	}
	if f, _ := axis(true); f.Height/f.Width > 0.7*inner.Height/inner.Width {
		t.Errorf("front plane of rows %.2f by %.2f, want the rows' rule, under 0.7 of the plot area's proportions", f.Width, f.Height)
	}
}

// TestProjection_RightAngleRowsTakeTheRowsHeight sizes Office's
// right-angled box of one series in rows of its own, without hPercent, as
// Excel draws BusinessPerformancetest21's cylinders: the front plane 0.6
// of the plot area's proportions, the box with its depth filling the plot
// area's width, centred on its height.
func TestProjection_RightAngleRowsTakeTheRowsHeight(t *testing.T) {
	c := turned3D()
	c.View3D = &View3D{RotX: 23, RotY: 45, Depth: 100, RightAngle: true}
	c.Groups[0].Series[0].Values = Data{Values: nums(2, 1, 3, 4, 2), Cached: true}
	rd := &renderer{ctx: context.Background(), c: c}
	p := rd.threeD(c.Groups[0])
	inner := typeset.Rect{X: 77.52, Y: 108.3, Width: 317.0, Height: 98.4}
	f := p.layout(rd, c.Groups[0], &dim{category: true, n: 5, between: true}, inner)
	if got, want := f.Height/f.Width, 0.6*inner.Height/inner.Width; math.Abs(got-want) > 1e-9 {
		t.Errorf("front plane %.2f by %.2f, %.4f high over wide, want %.4f", f.Width, f.Height, got, want)
	}
	b := p.box(f)
	if math.Abs(b.Width-inner.Width) > 1e-6 || math.Abs(b.Y+b.Height/2-(inner.Y+inner.Height/2)) > 1e-6 {
		t.Errorf("box %+v, want the plot area's width %.2f, centred on its height", b, inner.Width)
	}
	if math.Abs(f.Height-50.69) > 1.5 {
		t.Errorf("front plane %.2f pt high, want Excel's 50.69 within 1.5 pt", f.Height)
	}
}
