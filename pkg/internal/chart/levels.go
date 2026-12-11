package chart

import (
	"math"

	"github.com/gotenberg/litho/pkg/models"
)

// levelSep is a line LibreOffice draws from a category axis between two
// groups of categories of several levels: at pos along the axis, length
// points long, away from the plot area.
type levelSep struct {
	pos, length float64
}

// levelNames returns the labels of the outer levels of cats, outermost
// first, n each, in the locale loc.
func levelNames(cats Data, n int, loc models.Locale) [][]string {
	out := make([][]string, len(cats.Levels))
	for k, lv := range cats.Levels {
		d := Data{Values: lv}
		out[k] = make([]string, n)
		for i := range min(n, len(lv)) {
			out[k][i] = d.label(i, loc)
		}
	}
	return out
}

// placeLevels lays out the labels of d, a category axis across the page
// whose categories have several levels, as LibreOffice prints them: the
// innermost level's labels under each category, one line each, and under
// them a row for each outer level, outermost last, each label centred
// under its group of categories and broken at the group's width. A group
// starts at a category whose label at that level is not empty, or where
// a group of an outer level starts. When a label of any level is wider
// than its room, the innermost labels stand upright. Between the groups
// of each level a line runs from the axis past the rows of that level
// and the levels inside it ([dim.seps]).
//
// # Corpus evidence
//
//   - libreoffice/ods: chart2/multilevelcat.ods prints "Categoria 1" to
//     "Categoria 6" under their categories and "2011" to "2013" a row
//     lower, each centred under its two categories; 15.53 pt lines
//     between the categories and 26.81 pt lines between the years, from
//     the axis, against tick marks of 4.25 pt and rows of 11.28 pt.
//   - libreoffice/ods: chart2/tdf107097.ods prints "A" and "B" upright
//     under 35.48 pt categories, "Glasgow" and "Liverpool" broken under
//     their single categories, and "DE", "EN" and "FR" centred under
//     theirs; its lines run 4.25, 15.54 and 26.82 pt from the axis, where
//     this rule draws them 10.9, 33.4 and 44.7 pt long.
//   - probe, ods: multilevelcat with its inner labels "A" to "F" prints
//     them unturned; in a chart 9 cm wide, or with labels "Categoria
//     number 1 of the year", upright, the lines between the categories
//     4.25 pt plus the labels' upright height long, those between the
//     years 11.28 pt longer. tdf107097 with "Gla" and "Liv" for its long
//     cities, or 30 cm wide, prints "A" and "B" unturned, its lines 15.54,
//     26.82 and 38.10 pt long.
func (rd *renderer) placeLevels(d *dim, st TextStyle, gap float64) {
	d.labels = d.labels[:0]
	n := min(d.n, len(d.names))
	if n == 0 {
		return
	}
	// edge returns the page position of the boundary before category i.
	edge := func(i int) float64 {
		return d.pixel(math.Max(0, math.Min(1, d.catFrac(float64(i)-0.5))))
	}
	slot := d.slotOn(d.length())
	type group struct {
		a, b int
		b0   *block
	}
	plain := st
	plain.Rotation = 0
	// groups[k] are the groups of level k, outermost first.
	groups := make([][]group, len(d.levels))
	fits := true
	for k, names := range d.levels {
		start := 0
		for i := 1; i <= n; i++ {
			if i < n && names[i] == "" && !outerStarts(d.levels[:k], i) {
				continue
			}
			g := group{a: start, b: i}
			span := math.Abs(edge(i) - edge(start))
			if names[start] != "" {
				if one := rd.measure(names[start], plain, 0); one != nil && one.w > span {
					fits = false
				}
				g.b0 = rd.measure(names[start], plain, span)
			}
			groups[k] = append(groups[k], g)
			start = i
		}
	}
	inner := make([]*block, n)
	for i := range n {
		inner[i] = rd.measure(d.names[i], plain, 0)
		if inner[i] != nil && inner[i].w > slot {
			fits = false
		}
	}
	if !fits && st.Rotation == 0 {
		st.Rotation = 90
	}
	if st.Rotation != 0 {
		for i := range n {
			inner[i] = rd.measure(d.names[i], st, 0)
		}
	}
	// down is the side of the axis the labels go: +1 below it.
	down := -d.outside
	row := 0.0
	for i, b := range inner {
		if b == nil {
			continue
		}
		_, h := b.rotated()
		row = max(row, h)
		p := d.pixel(d.catFrac(float64(i)))
		d.labels = append(d.labels, tickLabel{b: b, pos: p, cx: p, cy: d.lineAt + float64(down*(gap+float64(h/2)))})
	}
	d.seps = d.seps[:0]
	depth := row
	for i := 0; i <= n; i++ {
		d.seps = append(d.seps, levelSep{pos: edge(i), length: tickLength + depth})
	}
	off := gap + row
	for k := len(groups) - 1; k >= 0; k-- {
		h := lineHeight(fontSize(st.Size))
		for _, g := range groups[k] {
			if g.b0 != nil {
				h = max(h, g.b0.h)
			}
		}
		depth += h
		for _, g := range groups[k] {
			if g.b0 != nil {
				p := (edge(g.a) + edge(g.b)) / 2
				d.labels = append(d.labels, tickLabel{b: g.b0, pos: p, cx: p, cy: d.lineAt + float64(down*(off+float64(g.b0.h/2)))})
			}
			d.seps = append(d.seps, levelSep{pos: edge(g.a), length: tickLength + depth})
		}
		if gs := groups[k]; len(gs) > 0 {
			d.seps = append(d.seps, levelSep{pos: edge(gs[len(gs)-1].b), length: tickLength + depth})
		}
		off += h
	}
}

// outerStarts reports whether a group of one of the levels outer starts
// at category i.
func outerStarts(outer [][]string, i int) bool {
	for _, names := range outer {
		if i < len(names) && names[i] != "" {
			return true
		}
	}
	return false
}
