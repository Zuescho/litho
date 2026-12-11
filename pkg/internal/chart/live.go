package chart

import (
	"slices"
	"strings"
	"unicode/utf8"
)

// live returns c with the data of its series read from the cells their
// ranges name, through [Chart.Cells], in place of the file's caches: the
// values, categories, bubble sizes and the custom errors of their error
// bars. A range the cells do not give keeps its cache. A pivot chart
// keeps its caches, its data being the pivot table's. Under
// [Chart.OmitHidden] a series whose values the cells give none of is left
// out. It returns c itself when it reads no cells, so c stays read-only.
//
// A numeric point read where the cache held a string cache, which states
// no number format, is written in the format of the range's first cell
// ([Chart.FormatResolver]), as the cache's text was.
//
// # Corpus evidence
//
//   - libreoffice/xlsx: chart2/hidden_cells.xlsx caches two points of the
//     four rows its ranges name, two rows hidden, under plotVisOnly 0;
//     Excel plots the four rows' values, 1 to 4 and 2 to 5.
//   - libreoffice/xlsx: chart2/barchart_totalsrow.xlsx's first chart
//     caches 9, 1, 3, 4 and 1; Excel draws the cells' 2, 1, 9, 1, 3, 4 and
//     1.
//   - libreoffice/ods: chart2/tdf146463.ods charts fourteen rows, a series
//     a row, thirteen of them filtered out of view: Calc plots and lists
//     the visible row's series alone.
func live(c *Chart) *Chart {
	if c.Cells == nil && c.Resolver == nil {
		return uncachedHidden(c)
	}
	if c.Cells == nil || c.Pivot {
		return c
	}
	cc := *c
	cc.Groups = make([]*Group, len(c.Groups))
	for i, g := range c.Groups {
		gg := *g
		gg.Series = make([]*Series, 0, len(g.Series))
		for _, s := range g.Series {
			ss := *s
			if name, ok := c.nameFromCells(s.NameRef); ok {
				ss.Name, ss.Unnamed = name, false
			}
			ss.Categories = c.fromCells(s.Categories)
			if len(s.Categories.Levels) > 0 {
				ss.Categories = c.levelsFromCells(ss.Categories)
			}
			ss.Values = c.fromCells(s.Values)
			if c.OmitHidden && s.Values.Ref != "" && ss.Values.Cached && len(ss.Values.Values) == 0 {
				continue
			}
			ss.Sizes = c.fromCells(s.Sizes)
			if len(s.ErrorBars) > 0 {
				ss.ErrorBars = make([]ErrorBars, len(s.ErrorBars))
				for k, e := range s.ErrorBars {
					e.PlusData, e.MinusData = c.fromCells(e.PlusData), c.fromCells(e.MinusData)
					ss.ErrorBars[k] = e
				}
			}
			gg.Series = append(gg.Series, &ss)
		}
		cc.Groups[i] = &gg
	}
	return &cc
}

// nameFromCells returns the text of the cells ref names, parted by
// spaces, and whether the cells give one: a series name drawn from its
// book's cells, as Excel draws it when the file caches none. The name
// stops at maxLabelRunes, the most a chart lays out of one text.
//
// # Corpus evidence
//
//   - poi/xlsx: spreadsheet/64450.xlsx names its eight series by
//     c:strRef ranges A1 to H1 with no cache; Excel's legend lists the
//     cells' "uno" to "ocho".
func (c *Chart) nameFromCells(ref string) (string, bool) {
	if ref == "" {
		return "", false
	}
	vals := c.Cells(ref)
	if len(vals) == 0 {
		return "", false
	}
	d := Data{Values: vals[:min(len(vals), MaxPoints)]}
	var b strings.Builder
	n := 0
	for i := 0; i < d.Len() && n < maxLabelRunes; i++ {
		t := d.label(i, c.Locale)
		if t == "" {
			continue
		}
		if b.Len() > 0 {
			b.WriteByte(' ')
			n++
		}
		b.WriteString(t)
		n += utf8.RuneCountInString(t)
	}
	name := b.String()
	if n > maxLabelRunes {
		name = string([]rune(name)[:maxLabelRunes])
	}
	return name, true
}

// textAsZero returns vals with each text that is not a number read as 0
// where the cache holds a number at its place: Excel reads text in a
// numeric range as 0, and caches it so; Calc does not, and charts under
// LibreOffice's rules keep the text. It returns vals itself when no point
// changes.
//
// # Corpus evidence
//
//   - libreoffice/xlsx: chart2/bubble_chart_simple.xlsx's first series
//     takes its y value from a cell of text, cached as 0: Excel draws its
//     bubble at 0, and its axis from -1.
//   - libreoffice/ods: chart2/ser_labels.ods prints as Calc draws it only
//     with its cells' text kept.
func textAsZero(vals, cache []Value) []Value {
	var out []Value
	for i, v := range vals {
		if i >= len(cache) || cache[i].Kind != Number || v.Kind != Text {
			continue
		}
		if _, ok := (Data{Values: vals}).number(i); ok {
			continue
		}
		if out == nil {
			out = append([]Value(nil), vals...)
		}
		out[i] = Num(0)
	}
	if out == nil {
		return vals
	}
	return out
}

// fromCells returns d with its values read from the cells its range
// names, d itself when it names none or [Chart.Cells] does not read it.
func (c *Chart) fromCells(d Data) Data {
	if d.Ref == "" {
		return d
	}
	vals := c.Cells(d.Ref)
	if vals == nil {
		return d
	}
	if len(vals) > MaxPoints {
		vals = vals[:MaxPoints]
	}
	if c.Rules == OfficeRules {
		vals = textAsZero(vals, d.Values)
	}
	d.Values, d.Cached = vals, true
	if d.Format == "" && c.FormatResolver != nil {
		for _, v := range vals {
			if v.Kind == Number {
				d.Format, _ = c.FormatResolver(d.Ref)
				break
			}
		}
	}
	return d
}

// uncachedHidden returns c without the series whose values range holds no
// cache, under Office's rules in a chart that plots visible cells alone
// and cannot read its cells (a presentation's or a document's): Office
// writes no cache for a range whose cells are all hidden, and leaves such
// a series out of the plot and the legend. It returns c itself when it
// leaves none out.
//
// # Corpus evidence
//
//   - libreoffice/pptx: chart2/stacked-bar-chart-hidden-series.pptx
//     stacks three series under plotVisOnly, the first two on columns
//     its embedded book hides, their c:numRef without c:numCache:
//     PowerPoint draws and keys "Series 3" alone.
func uncachedHidden(c *Chart) *Chart {
	if c.Rules != OfficeRules || !c.VisibleOnly {
		return c
	}
	hidden := func(s *Series) bool { return s.Values.Ref != "" && !s.Values.Cached }
	var cc *Chart
	for i, g := range c.Groups {
		if !slices.ContainsFunc(g.Series, hidden) {
			continue
		}
		if cc == nil {
			cp := *c
			cp.Groups = slices.Clone(c.Groups)
			cc = &cp
		}
		gg := *g
		gg.Series = slices.DeleteFunc(slices.Clone(g.Series), hidden)
		cc.Groups[i] = &gg
	}
	if cc == nil {
		return c
	}
	return cc
}

// levelsFromCells returns the categories of several levels d with their
// levels read from the cells its range names through [Chart.CellGrid], d
// itself when the cells do not give them. The levels run along the
// shorter side of the range: its columns, left to right, outermost first,
// when its rows hold one category each, as many as d's cache holds, else
// its rows. An empty cell of an outer level continues the group above or
// left of it.
func (c *Chart) levelsFromCells(d Data) Data {
	if c.CellGrid == nil || d.Ref == "" {
		return d
	}
	grid := c.CellGrid(d.Ref)
	if len(grid) == 0 || len(grid[0]) == 0 {
		return d
	}
	rows, cols := len(grid), len(grid[0])
	var levels [][]Value
	switch n := len(d.Values); {
	case rows == n && cols > 1:
		levels = make([][]Value, cols)
		for j := range cols {
			levels[j] = make([]Value, rows)
			for i := range rows {
				if j < len(grid[i]) {
					levels[j][i] = grid[i][j]
				}
			}
		}
	case cols == n && rows > 1:
		levels = grid
	default:
		return d
	}
	d.Values, d.Levels, d.Cached = levels[len(levels)-1], levels[:len(levels)-1], true
	return d
}
