package chart

import (
	"context"
	"math"
	"reflect"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// levelChart returns a column chart of four categories in two groups,
// its category axis labelled and drawn, its outer level outer.
func levelChart(inner []string, outer ...string) *Chart {
	c := barChart(1, 2, 3, 4)
	c.Axes[0].Labels = LabelNextTo
	c.Axes[0].Line = &Stroke{Color: blue}
	c.Axes[0].MajorTicks = TickOut
	lv := make([]Value, len(outer))
	for i, s := range outer {
		if s != "" {
			lv[i] = Str(s)
		}
	}
	c.Groups[0].Series[0].Categories = Data{Values: strs(inner...), Cached: true, Levels: [][]Value{lv}}
	return c
}

// labelAt returns the box of the label of frags written text, false when
// none is.
func labelAt(frags []typeset.Fragment, text string) (typeset.Point, bool) {
	var at typeset.Point
	found := false
	walk(frags, 0, func(fr typeset.Fragment, _ int) {
		if t, ok := fr.(*typeset.Text); ok && !found {
			s := ""
			for gi := range t.Glyphs {
				s += t.GlyphText(gi)
			}
			if s == text {
				at, found = t.Origin, true
			}
		}
	})
	return at, found
}

// TestRender_CategoryLevels locks the labels and lines of categories of
// two levels under LibreOffice's rules: each outer label centred under
// its group a row below the inner labels, and the lines from the axis
// between the categories and between the groups.
func TestRender_CategoryLevels(t *testing.T) {
	c := levelChart([]string{"a", "b", "c", "d"}, "X", "", "Y", "")
	frags := Render(context.Background(), ahem(t), c, chartRect)
	x, okX := labelAt(frags, "X")
	a, okA := labelAt(frags, "a")
	b, okB := labelAt(frags, "b")
	if !okX || !okA || !okB {
		t.Fatalf("labels %v %v %v: %q", okX, okA, okB, texts(frags))
	}
	// Ahem's glyphs are an em wide: X's middle stands between a's and b's.
	if mid := (a.X + b.X) / 2; math.Abs(x.X-mid) > 0.01 {
		t.Errorf("X at %.2f, want centred between a and b at %.2f", x.X, mid)
	}
	if want := a.Y + lineHeight(10); math.Abs(x.Y-want) > 0.01 {
		t.Errorf("X's baseline at %.2f, want a row under a's, %.2f", x.Y, want)
	}
	var lengths []float64
	walk(frags, 0, func(fr typeset.Fragment, _ int) {
		if p, ok := fr.(*typeset.Path); ok && p.Stroke != nil && near(p.Stroke.Color, blue) {
			if bb := bounds(p); bb.Width == 0 && bb.Height > tickLength+0.01 {
				lengths = append(lengths, bb.Height)
			}
		}
	})
	inner, outer := 0, 0
	for _, l := range lengths {
		switch {
		case math.Abs(l-(tickLength+lineHeight(10))) < 0.01:
			inner++
		case math.Abs(l-(tickLength+2*lineHeight(10))) < 0.01:
			outer++
		}
	}
	if inner != 5 || outer != 3 {
		t.Errorf("lines %v: %d between categories, %d between groups, want 5 and 3", lengths, inner, outer)
	}
}

// TestRender_CategoryLevelsUpright turns the inner labels upright when an
// outer label is wider than its group, and leaves them unturned when
// every label fits.
func TestRender_CategoryLevelsUpright(t *testing.T) {
	turned := func(c *Chart) bool {
		frags := Render(context.Background(), ahem(t), c, chartRect)
		found := false
		walk(frags, 0, func(fr typeset.Fragment, _ int) {
			if g, ok := fr.(*typeset.Group); ok && g.Transform != (typeset.Matrix{}) {
				found = true
			}
		})
		return found
	}
	if turned(levelChart([]string{"a", "b", "c", "d"}, "X", "", "Y", "")) {
		t.Error("labels that fit turned")
	}
	if !turned(levelChart([]string{"a", "b", "c", "d"}, "XXXXXXXXXXXXXXXXXXXXXXXXX", "", "Y", "")) {
		t.Error("an outer label wider than its group left the inner labels unturned")
	}
}

// TestLevelsFromCells reads categories of several levels from the cells
// their range names, the levels down the columns of a range of a category
// a row, across the rows of one of a category a column, and keeps the
// cache when the cells do not match it.
func TestLevelsFromCells(t *testing.T) {
	grids := map[string][][]Value{
		"down":   {{Str("2011"), Str("a")}, {{}, Str("b")}, {Str("2012"), Num(3)}},
		"across": {{Str("2011"), {}, Str("2012")}, {Str("a"), Str("b"), Num(3)}},
		"short":  {{Str("2011"), Str("a")}},
	}
	c := &Chart{CellGrid: func(ref string) [][]Value { return grids[ref] }}
	for _, ref := range []string{"down", "across"} {
		d := c.levelsFromCells(Data{Ref: ref, Values: strs("x", "y", "z"), Levels: [][]Value{make([]Value, 3)}})
		if want := []Value{Str("a"), Str("b"), Num(3)}; !reflect.DeepEqual(d.Values, want) {
			t.Errorf("%s: inner = %+v", ref, d.Values)
		}
		if want := [][]Value{{Str("2011"), {}, Str("2012")}}; !reflect.DeepEqual(d.Levels, want) {
			t.Errorf("%s: levels = %+v", ref, d.Levels)
		}
	}
	if d := c.levelsFromCells(Data{Ref: "short", Values: strs("x", "y", "z")}); d.Values[0] != Str("x") {
		t.Errorf("a grid of another size replaced the cache: %+v", d)
	}
}
