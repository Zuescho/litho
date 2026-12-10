package chart

import (
	"strings"
	"testing"
)

// TestLive_ReadsCellsOverTheCache locks that a chart with [Chart.Cells]
// draws the cells' values in place of its cache, keeps the cache of a
// range the cells do not give and of a pivot chart, and leaves the chart
// it is given unchanged.
func TestLive_ReadsCellsOverTheCache(t *testing.T) {
	cells := func(ref string) []Value {
		if ref == "S!$A$1:$A$2" {
			return []Value{Num(2), Num(1)}
		}
		return nil
	}
	cached := Data{Ref: "S!$A$1:$A$2", Cached: true, Values: []Value{Num(9)}}
	other := Data{Ref: "X!$A$1", Cached: true, Values: []Value{Num(7)}}
	s := &Series{Values: cached, Categories: other}
	c := &Chart{Cells: cells, Groups: []*Group{{Kind: Bar, Series: []*Series{s}}}}
	got := live(c).Groups[0].Series[0]
	if v := got.Values.Values; len(v) != 2 || v[0].Number != 2 || v[1].Number != 1 {
		t.Errorf("values %v, want the cells' 2 and 1", v)
	}
	if v := got.Categories.Values; len(v) != 1 || v[0].Number != 7 {
		t.Errorf("categories %v, want the cache kept", v)
	}
	if len(s.Values.Values) != 1 {
		t.Errorf("the chart's own series was changed: %v", s.Values.Values)
	}
	c.Pivot = true
	if v := live(c).Groups[0].Series[0].Values.Values; len(v) != 1 || v[0].Number != 9 {
		t.Errorf("pivot chart values %v, want the cache", v)
	}
}

// TestLive_ReadsTextAsZeroInANumericRange locks that a cell of text read
// where the cache holds a number is 0 under Office's rules, as Excel reads
// it, and that text over a text cache, a number spelled as text, and any
// text under LibreOffice's rules stay as they are.
func TestLive_ReadsTextAsZeroInANumericRange(t *testing.T) {
	cells := func(string) []Value { return []Value{Str("col1"), Str("2.5"), Str("name")} }
	s := &Series{Values: Data{Ref: "S!$F$6:$F$8", Cached: true, Values: []Value{Num(0), Num(2.5), Str("name")}}}
	c := &Chart{Rules: OfficeRules, Cells: cells, Groups: []*Group{{Kind: Bubble, Series: []*Series{s}}}}
	got := live(c).Groups[0].Series[0].Values
	if v, ok := got.number(0); !ok || v != 0 {
		t.Errorf("text over a cached number = %v, %v, want 0", v, ok)
	}
	if v, ok := got.number(1); !ok || v != 2.5 {
		t.Errorf("number spelled as text = %v, %v, want 2.5", v, ok)
	}
	if v := got.Values[2]; v.Kind != Text || v.Text != "name" {
		t.Errorf("text over a cached text = %+v, want it kept", v)
	}
	c.Rules = LibreOfficeRules
	if v := live(c).Groups[0].Series[0].Values.Values[0]; v.Kind != Text {
		t.Errorf("under LibreOffice's rules text over a cached number = %+v, want it kept", v)
	}
}

// TestLive_NamesSeriesFromCells names a series from the cells its name's
// range gives, and keeps its name when the cells give none.
func TestLive_NamesSeriesFromCells(t *testing.T) {
	cells := func(ref string) []Value {
		if ref == "S!$A$1" {
			return []Value{Str("uno")}
		}
		return nil
	}
	named := &Series{Name: "Series1", Unnamed: true, NameRef: "S!$A$1"}
	kept := &Series{Name: "B", NameRef: "S!$B$1"}
	c := &Chart{Cells: cells, Groups: []*Group{{Kind: Line, Series: []*Series{named, kept}}}}
	got := live(c).Groups[0].Series
	if got[0].Name != "uno" || got[0].Unnamed || got[1].Name != "B" {
		t.Errorf("names %q (unnamed %v) and %q, want uno and B", got[0].Name, got[0].Unnamed, got[1].Name)
	}
	// A range of many long cells gives a name cut at maxLabelRunes.
	long := make([]Value, MaxPoints)
	for i := range long {
		long[i] = Str(strings.Repeat("w", 1000))
	}
	c.Cells = func(string) []Value { return long }
	if n := len([]rune(live(c).Groups[0].Series[0].Name)); n != maxLabelRunes {
		t.Errorf("name of %d runes, want %d", n, maxLabelRunes)
	}
}

// TestLive_OmitsHiddenSeries leaves out, under [Chart.OmitHidden], a
// series whose range the cells give no visible value of, and keeps it
// otherwise.
func TestLive_OmitsHiddenSeries(t *testing.T) {
	cells := func(ref string) []Value {
		if ref == "hidden" {
			return []Value{}
		}
		return []Value{Num(1)}
	}
	shown := &Series{Values: Data{Ref: "shown", Cached: true, Values: []Value{Num(5)}}}
	hidden := &Series{Values: Data{Ref: "hidden", Cached: true, Values: []Value{Num(6)}}}
	c := &Chart{Cells: cells, OmitHidden: true, Groups: []*Group{{Kind: Line, Series: []*Series{hidden, shown}}}}
	if got := live(c).Groups[0].Series; len(got) != 1 || got[0].Values.Ref != "shown" {
		t.Errorf("series %+v, want the shown one alone", got)
	}
	c.OmitHidden = false
	if got := live(c).Groups[0].Series; len(got) != 2 {
		t.Errorf("%d series without OmitHidden, want 2", len(got))
	}
}

// TestLive_OmitsUncachedSeries leaves out, under Office's rules, a
// series whose values range holds no cache in a chart that plots visible
// cells alone and reads no cells (uncachedHidden), and keeps it
// otherwise.
func TestLive_OmitsUncachedSeries(t *testing.T) {
	chartOf := func() *Chart {
		uncached := &Series{Name: "hidden", Values: Data{Ref: "Sheet1!$B$2:$B$5"}}
		cached := &Series{Name: "shown", Values: Data{Ref: "Sheet1!$D$2:$D$5", Cached: true, Values: nums(2, 3)}}
		return &Chart{Rules: OfficeRules, VisibleOnly: true, Groups: []*Group{{Kind: Bar, Series: []*Series{uncached, cached}}}}
	}
	c := chartOf()
	if got := live(c).Groups[0].Series; len(got) != 1 || got[0].Name != "shown" {
		t.Errorf("series %+v, want the cached one alone", got)
	}
	if len(c.Groups[0].Series) != 2 {
		t.Error("live changed the chart it was given")
	}
	for name, edit := range map[string]func(*Chart){
		"hidden cells plotted": func(c *Chart) { c.VisibleOnly = false },
		"LibreOffice's rules":  func(c *Chart) { c.Rules = LibreOfficeRules },
		"a resolver":           func(c *Chart) { c.Resolver = func(string) []Value { return nil } },
	} {
		c := chartOf()
		edit(c)
		if got := live(c).Groups[0].Series; len(got) != 2 {
			t.Errorf("%s: %d series, want 2", name, len(got))
		}
	}
}

// TestLabelsAt_SeriesDeletesGroupLabels locks that a series that deletes
// its labels shows none of its group's, and one that sets none shows
// them.
func TestLabelsAt_SeriesDeletesGroupLabels(t *testing.T) {
	off, plain := &Series{Labels: Labels{Deleted: true}}, &Series{}
	g := &Group{Kind: Bar, Labels: Labels{ShowValue: true}, Series: []*Series{off, plain}}
	rd := &renderer{c: &Chart{Groups: []*Group{g}}}
	if rd.labelsAt(g, off, 0).Any() {
		t.Error("a series that deletes its labels shows its group's")
	}
	if !rd.labelsAt(g, plain, 0).Any() {
		t.Error("a series without labels of its own does not show its group's")
	}
}
