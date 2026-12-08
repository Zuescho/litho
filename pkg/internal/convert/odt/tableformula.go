// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this
// file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This file is derived in part from the LibreOffice project's
// sw/source/core/fields/cellfml.cxx and
// sw/source/core/frmedt/tblsel.cxx, which incorporate work covered by
// the following license notice:
//
// Licensed to the Apache Software Foundation (ASF) under one or more
// contributor license agreements. See the NOTICE file distributed
// with this work for additional information regarding copyright
// ownership. The ASF licenses this file to you under the Apache
// License, Version 2.0 (the "License"); you may not use this file
// except in compliance with the License. You may obtain a copy of
// the License at http://www.apache.org/licenses/LICENSE-2.0 .

package odt

import (
	"math"
	"strconv"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/numfmt"
	"github.com/gotenberg/litho/pkg/internal/odf"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// This file computes the formulas of Writer's text tables
// (table:formula, ODF 1.3 Part 3, 19.643) as Writer computes them again
// when it loads a document: a formula's cell shows what the cells it
// names hold, not the value the file stores. Writer's formulas are its
// own language under the ooow: namespace: cells named <A1>, ranges
// <A1:B3>, cells of another table <Table1.A1>. Writer computes one in two
// steps, kept here: each reference is replaced by the values it names
// ([tableCalc.expand]), then the text is read by its calculator
// ([wcalc]). A formula past what litho reads keeps the value the file
// stores, with a warning.

// maxTableFormulaLen caps the characters of a table formula computed.
// Anti-DoS guard, not spec-mandated: Writer's formula bar edits a line
// of a few dozen characters.
const maxTableFormulaLen = 8192

// maxTableFormulaDepth caps the nesting of a table formula's operations
// and of the formula cells its references reach in turn. Anti-DoS
// guard, not spec-mandated: a written formula nests a few levels, and a
// column of totals refers to the cells above it, which are computed
// first.
const maxTableFormulaDepth = 64

// maxTableFormulaReads caps the cells the table formulas of one document
// read through their references and ranges, every cell a range passes
// counted. Anti-DoS guard, not spec-mandated: a table of 100,000 cells
// each summing the column above it would read five billion; an invoice
// reads a few hundred, and a million reads take a few milliseconds.
const maxTableFormulaReads = 1_000_000

// maxTableFormulas caps the formulas computed in one table. Anti-DoS
// guard, not spec-mandated: a text document's table holds a row or a
// column of totals, tens of formulas; past the cap a formula keeps the
// value the file stores.
const maxTableFormulas = 10_000

// tableBoxCost is what one cell of a table's grid costs the conversion's
// budget while formulas read it: a [wbox] and its slot.
const tableBoxCost = 48

// wbox is a cell of a Writer table as its formulas name it: the cells of
// a row are named A, B, C... in their order, a cell spanning columns
// being one cell, and the place under a cell spanning rows being one
// covered cell (cell nil) that a formula reads nothing from.
type wbox struct {
	cell *odf.Element
	// l and r are the first column of the table's grid the cell takes
	// and the one past its last; top and bot the first row and the one
	// past its last.
	l, r, top, bot int
}

// wgrid is the cells of a table, row by row, header rows first, and the
// formulas of the table computed so far.
type wgrid struct {
	rows     [][]wbox
	formulas int
}

// wstatus is how a formula's computation ended.
type wstatus uint8

// The ends of a computation: a value; Writer's error text, for a
// formula Writer fails on; refused, for a formula past what
// [tableCalc] reads, which keeps its stored value.
const (
	wOK wstatus = iota
	wFaulty
	wRefused
)

// wresult is a formula cell's computed value.
type wresult struct {
	v  float64
	st wstatus
}

// witem is one item of a list: a number, or a blank, the text or empty
// cell a range passes, which sum, average, count and product skip and
// mean, min and max count as 0.
type witem struct {
	n     float64
	blank bool
}

// The states of a formula cell during a computation: a cell met again
// while it is computed is a circular reference.
const (
	calcUnvisited uint8 = iota
	calcRunning
	calcDone
)

// tableCalc computes the table formulas of one document, each formula
// cell once.
type tableCalc struct {
	b *builder
	// byName indexes the tables of the body by table:name, the first of
	// a name; nil until a formula names another table.
	byName map[string]*odf.Element
	grids  map[*odf.Element]*wgrid
	// owner maps a cell of a grid to its table.
	owner map[*odf.Element]*odf.Element
	state map[*odf.Element]uint8
	done  map[*odf.Element]wresult
	// fields holds what the document's fields give a formula's names,
	// nil until a formula names one.
	fields *wfields
	reads  int
}

// tableFormula returns the value Writer shows for the formula of cell c
// of table t, its status wRefused when litho does not compute it.
func (b *builder) tableFormula(t, c *odf.Element) wresult {
	if b.calc == nil {
		b.calc = &tableCalc{b: b, grids: map[*odf.Element]*wgrid{}, owner: map[*odf.Element]*odf.Element{}, state: map[*odf.Element]uint8{}, done: map[*odf.Element]wresult{}}
	}
	r := b.calc.cell(t, c, 0)
	if r.st == wRefused {
		b.warn("table-formula", warn.ContentUnsupported, warn.Approximated, "a table formula litho does not compute shows the value the file stores, where Writer computes it again")
	}
	return r
}

// grid returns the cells of table t as its formulas name them, nil past
// the budget.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.10.3, in a row whose
//     first cell spans two columns, <B1> names the cell after it and
//     <C1> is an error; under a cell spanning two rows, <A2> names the
//     covered place, which reads as nothing, and <B2> the next cell; a
//     cell spanning two rows and two columns leaves one covered cell A2
//     in the second row.
func (tc *tableCalc) grid(t *odf.Element) *wgrid {
	if g, ok := tc.grids[t]; ok {
		return g
	}
	g := &wgrid{}
	tc.grids[t] = g
	// below holds, for each column of the grid, the rows a cell above
	// still spans, the first column of that cell and its width.
	type span struct{ rows, first, width int }
	var below []span
	cells := 0
	var walk func(el *odf.Element, depth int)
	walk = func(el *odf.Element, depth int) {
		if depth > odf.MaxDepth {
			return
		}
		for _, k := range el.Children {
			if k.Name.Space != odf.NSTable || cells > maxTableCells {
				continue
			}
			switch k.Name.Local {
			case "table-header-rows", "table-rows", "table-row-group":
				walk(k, depth+1)
			case "table-row":
				for range repeat(k, "number-rows-repeated") {
					var row []wbox
					// skip counts the covered cells after a cell spanning
					// columns, which take no column of their own.
					col, skip := 0, 0
					for _, c := range k.Children {
						covered := c.Is(odf.NSTable, "covered-table-cell")
						if !covered && !c.Is(odf.NSTable, "table-cell") {
							continue
						}
						for range repeat(c, "number-columns-repeated") {
							if cells++; cells > maxTableCells {
								break
							}
							if covered && skip > 0 {
								skip--
								continue
							}
							if covered {
								if col < len(below) && below[col].rows > 0 && below[col].first == col {
									row = append(row, wbox{l: col, r: col + below[col].width, top: len(g.rows), bot: len(g.rows) + 1})
								}
								col++
								continue
							}
							w := min(max(attrInt(c, "number-columns-spanned"), 1), maxRepeat)
							if col+w > maxTableCells {
								break
							}
							h := min(max(attrInt(c, "number-rows-spanned"), 1), maxRepeat)
							row = append(row, wbox{cell: c, l: col, r: col + w, top: len(g.rows), bot: len(g.rows) + h})
							tc.owner[c] = t
							if h > 1 {
								for len(below) < col+w {
									below = append(below, span{})
								}
								for i := col; i < col+w; i++ {
									below[i] = span{rows: h, first: col, width: w}
								}
							}
							col += w
							skip = w - 1
						}
					}
					for i := range below {
						if below[i].rows > 0 {
							below[i].rows--
						}
					}
					if tc.b.tree != nil {
						tc.b.chargeTree(int64(len(row))*tableBoxCost, "table formula cells")
					}
					g.rows = append(g.rows, row)
				}
			}
		}
	}
	walk(t, 0)
	// A cell spanning past the last row ends with the table.
	for _, row := range g.rows {
		for i := range row {
			row[i].bot = min(row[i].bot, len(g.rows))
		}
	}
	return g
}

// attrInt returns the integer of the table: attribute local of el, 0 when
// it is absent or not an integer.
func attrInt(el *odf.Element, local string) int {
	n, err := strconv.ParseInt(el.A(odf.NSTable, local), 10, 32)
	if err != nil {
		return 0
	}
	return int(n) // fits int: parsed at 32 bits
}

// table returns the table of the body named name, nil for none.
func (tc *tableCalc) table(name string) *odf.Element {
	if tc.byName == nil {
		tc.byName = map[string]*odf.Element{}
		var walk func(el *odf.Element, depth int)
		walk = func(el *odf.Element, depth int) {
			if depth > odf.MaxDepth {
				return
			}
			for _, k := range el.Children {
				if k.Is(odf.NSTable, "table") {
					if n := k.A(odf.NSTable, "name"); n != "" && tc.byName[n] == nil {
						tc.byName[n] = k
					}
				}
				if len(k.Children) > 0 {
					walk(k, depth+1)
				}
			}
		}
		if tc.b.body != nil {
			walk(tc.b.body, 0)
		}
	}
	return tc.byName[name]
}

// cell returns the value of the formula of cell c of table t, computed
// once: a cell met again while it is computed, a circular reference, is
// Writer's error, and so is every cell of the circle.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.10.3, cells B1 <B2> and
//     B2 <B1>+1 both print "** Expression is faulty **", and so does
//     sum <B1:B3> in B3; a formula reading a formula cell below it, in
//     its row or in a later table reads that cell's computed value.
func (tc *tableCalc) cell(t, c *odf.Element, depth int) wresult {
	switch tc.state[c] {
	case calcDone:
		return tc.done[c]
	case calcRunning:
		return wresult{st: wFaulty}
	}
	g := tc.grid(t)
	if g.formulas++; g.formulas > maxTableFormulas {
		tc.b.warn("table-formulas", warn.LimitReached, warn.Approximated, "the formulas of a table past its cap show the values the file stores")
		return wresult{st: wRefused}
	}
	if depth > maxTableFormulaDepth {
		return wresult{st: wRefused}
	}
	tc.state[c] = calcRunning
	r := tc.compute(t, c.A(odf.NSTable, "formula"), depth)
	tc.state[c] = calcDone
	tc.done[c] = r
	return r
}

// compute computes the formula f of a cell of table t.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.10.3, a formula without
//     a namespace prefix is computed as under ooow:; one under of: or
//     oooc: prints "** Expression is faulty **"; an empty formula keeps
//     the stored value.
func (tc *tableCalc) compute(t *odf.Element, f string, depth int) wresult {
	if len(f) > maxTableFormulaLen {
		return wresult{st: wRefused}
	}
	if pre, rest, ok := strings.Cut(f, ":"); ok && isPrefix(pre) {
		if pre != "ooow" {
			return wresult{st: wFaulty}
		}
		f = rest
	}
	if strings.TrimSpace(f) == "" {
		return wresult{st: wRefused}
	}
	parts, st := tc.expand(t, f, depth)
	if st != wOK {
		return wresult{st: st}
	}
	c := &wcalc{src: &wsource{parts: parts}, depth: depth, names: func(name string) (wv, bool, wstatus) {
		return tc.name(t, name)
	}}
	v, st := c.calculate()
	if st != wOK {
		return wresult{st: st}
	}
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return wresult{st: wRefused}
	}
	return wresult{v: v}
}

// isLetter reports an ASCII letter.
func isLetter(c byte) bool { return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') }

// isPrefix reports a namespace prefix: letters alone, as ooow, of, oooc.
func isPrefix(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') {
			return false
		}
	}
	return true
}

// expand returns formula f of a cell of table t as Writer hands it to
// its calculator: each reference replaced by the values it names
// (LibreOffice sw/source/core/fields/cellfml.cxx, SwTableFormula::ScanString
// and MakeFormula_). A < followed by a space or = is no reference; one
// that no > closes leaves the rest of the formula as text. A cell's
// value is written as its 15 significant digits.
//
// A text or empty cell reads as 0, but where AVERAGE, COUNT or PRODUCT
// stands before a range in the formula, in any case, the range leaves
// it out, and where AVERAGE or COUNT stands before a single cell, the
// cell writes an empty group. A covered cell under a cell spanning rows
// writes nothing.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.10.3, a cell holding
//     0.1+0.2 read by <A1> EQ 0.3 prints 1, one holding 1/3 read by
//     <A1>*3 EQ 1 prints 0; under a cell spanning two rows <A2> prints 0,
//     <A2>+1 is an error and 1+<A2> prints 1; average <D1>|<D2> over two
//     text cells is an error, count <D1> prints 0, mean <D1> 0,
//     product <A1:D1> over three numbers and a text 30.
func (tc *tableCalc) expand(t *odf.Element, f string, depth int) ([]wpart, wstatus) {
	var parts []wpart
	// skipAverage holds once AVERAGE or COUNT stands in the text read,
	// skipProduct once PRODUCT does.
	skipAverage, skipProduct := false, false
	pos := 0
	for {
		st := -1
		for from := pos; ; {
			i := strings.IndexByte(f[from:], '<')
			if i < 0 || from+i+1 >= len(f) {
				break
			}
			if i += from; f[i+1] != ' ' && f[i+1] != '=' {
				st = i
				break
			}
			from = i + 1
		}
		end := -1
		if st >= 0 {
			end = strings.IndexByte(f[st:], '>')
		}
		if st < 0 || end < 0 {
			return append(parts, wpart{text: f[pos:]}), wOK
		}
		end += st
		text := f[pos:st]
		up := strings.ToUpper(text)
		skipAverage = skipAverage || strings.Contains(up, "AVERAGE") || strings.Contains(up, "COUNT")
		skipProduct = skipProduct || strings.Contains(up, "PRODUCT")
		p := wpart{text: text, group: true}
		vals, group, rs := tc.reference(t, f[st+1:end], depth, skipAverage, skipAverage || skipProduct)
		if rs != wOK {
			return nil, rs
		}
		p.vals, p.group = vals, group
		parts = append(parts, p)
		pos = end + 1
	}
}

// reference returns the values reference ref of a formula of table t
// names, and whether it writes them as a group. A text or empty cell
// alone writes an empty group under skipOne, one in a range is left out
// under skipRange.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.10.3, <T1.A1>+<T2.C1>
//     adds cells of two other tables, sum <T1.A1:C1> sums a range of
//     another, and <Nope.A1>, naming no table, reads A1 of the formula's
//     own; <A01> is A1, while <a1> names the 27th column and <A1 > is an
//     error.
func (tc *tableCalc) reference(t *odf.Element, ref string, depth int, skipOne, skipRange bool) ([]float64, bool, wstatus) {
	if strings.ContainsAny(ref, "< \t") {
		return nil, false, wFaulty
	}
	// A table's name stands before the reference's first point when the
	// reference holds an odd number of them; an even number names the
	// parts of a split cell, which litho does not read.
	if dots := strings.Count(ref, "."); dots%2 == 1 {
		name, rest, _ := strings.Cut(ref, ".")
		if named := tc.table(name); named != nil {
			t = named
		}
		ref = rest
	} else if dots > 0 {
		return nil, false, wRefused
	}
	g := tc.grid(t)
	if tc.b.err != nil {
		return nil, false, wRefused
	}
	from, to, isRange := strings.Cut(ref, ":")
	r0, c0, ok0 := cellName(from)
	if !ok0 {
		return nil, false, wRefused
	}
	if !isRange {
		if st := tc.read(); st != wOK {
			return nil, false, st
		}
		bx, ok := g.box(r0, c0)
		if !ok {
			return nil, false, wFaulty
		}
		if bx.cell == nil {
			return nil, false, wOK
		}
		it, st := tc.value(t, bx.cell, depth)
		if st != wOK {
			return nil, false, st
		}
		if it.blank && skipOne {
			return nil, true, wOK
		}
		return []float64{writerDigits(it.n)}, true, wOK
	}
	r1, c1, ok1 := cellName(to)
	if !ok1 {
		return nil, false, wRefused
	}
	b0, okb0 := g.box(r0, c0)
	b1, okb1 := g.box(r1, c1)
	if !okb0 || !okb1 {
		return nil, false, wFaulty
	}
	sel, st := tc.selection(g, b0, b1)
	if st != wOK {
		return nil, false, st
	}
	vals := make([]float64, 0, len(sel))
	for _, bx := range sel {
		it, st := tc.value(t, bx.cell, depth)
		if st != wOK {
			return nil, false, st
		}
		if it.blank && skipRange {
			continue
		}
		vals = append(vals, writerDigits(it.n))
	}
	return vals, true, wOK
}

// writerDigits returns v as Writer writes a cell's value into a formula:
// its 15 significant digits.
func writerDigits(v float64) float64 {
	r, err := strconv.ParseFloat(strconv.FormatFloat(v, 'g', 15, 64), 64)
	if err != nil {
		return v
	}
	return r
}

// The geometry of a table's grid in which a range is selected: a column
// and a row are wcol units, and a cell is selected past a range's edge
// by less than wslack, LibreOffice's 20 twips.
const (
	wcol   = 64
	wslack = 20
)

// wrect is a rectangle of the grid, its right and bottom edges inside it
// as LibreOffice's SwRect counts them.
type wrect struct{ l, t, r, b int }

// rect returns the rectangle box bx takes.
func (bx wbox) rect() wrect {
	return wrect{l: bx.l * wcol, t: bx.top * wcol, r: bx.r*wcol - 1, b: bx.bot*wcol - 1}
}

// holds reports whether the selection u takes cell c (LibreOffice
// sw/source/core/frmedt/tblsel.cxx, IsFrameInTableSel): c lies within
// u's rows, and u starts at most wslack past c's left edge and ends
// past it, or lies inside c.
func (u wrect) holds(c wrect) bool {
	return u.t <= c.t && u.b >= c.b &&
		(u.l <= c.l+wslack && u.r > c.l || u.l >= c.l && u.r < c.r)
}

// selection returns the cells of grid g, in document order, that a
// range from cell a to cell b takes, as Writer selects them on its
// layout (tblsel.cxx, MakeSelUnions and GetTableSel): the upper of the
// two ends starts the rectangle, which spans from the left edge of one
// to the right edge of the other, from the top of the first to the
// bottom of the second; the first and the last cells it holds then
// bound it again, and it takes the cells it holds. The covered places
// under cells spanning rows are cells of their own, which give no
// value.
//
// Writer selects on a table split across pages one rectangle a page,
// which litho does not follow: a range whose columns cut a merged cell
// may take other cells there.
//
// # Corpus evidence
//
//   - libreoffice/odt: odfimport/incorrectsum.odt sums <D5:C9> down the
//     last column of rows whose second cell spans two columns.
//   - probe, odt: through gotenberg/gotenberg:9.10.3, over a first row
//     of a cell spanning two columns holding 1 and one holding 2, then
//     rows 4 8 16 and 32 64 128: <B1:B2> prints 18 (2 and 16), count
//     <B1:B2> 2, <B1:B3> 146, <A1:A2> 13, <A2:B1> 31, <B2:B3> 72; under a
//     cell spanning two rows holding 1 beside 2 4, rows 8 16 and 32 64
//     128: <A1:C1> prints 6, <A2:B2> 8, <B1:A2> 11, <A3:A1> 33; under a
//     cell spanning two rows and two columns beside 2, with 16 under the
//     2: <A1:A3> prints 97, <B2:B3> 144, <A2:B3> 96, <B1:B3> 146.
func (tc *tableCalc) selection(g *wgrid, a, b wbox) ([]wbox, wstatus) {
	if a.top > b.top || a.top == b.top && a.l > b.l {
		a, b = b, a
	}
	st1, ed1 := a.l*wcol, b.l*wcol
	if st1 <= ed1 {
		ed1 += (b.r-b.l)*wcol - 1
	} else {
		st1 += (a.r-a.l)*wcol - 1
	}
	// The top edge of the upper end and the bottom edge of the other,
	// past its last row.
	st2, ed2 := a.top*wcol, b.bot*wcol
	st1, ed1 = min(st1, ed1), max(st1, ed1)
	st2, ed2 = min(st2, ed2), max(st2, ed2)
	u := wrect{l: st1, t: st2, r: max(st1, ed1-1), b: max(st2, ed2-1)}
	// The rows a rectangle reaches: a cell starting below them lies
	// below its bottom edge.
	first, last := u.t/wcol, min(u.b/wcol, len(g.rows)-1)
	var firstBox, lastBox *wbox
	for row := first; row <= last && firstBox == nil; row++ {
		for i := range g.rows[row] {
			if st := tc.read(); st != wOK {
				return nil, st
			}
			if u.holds(g.rows[row][i].rect()) {
				firstBox = &g.rows[row][i]
				break
			}
		}
	}
	for row := last; row >= first && lastBox == nil; row-- {
		for i := len(g.rows[row]) - 1; i >= 0; i-- {
			if st := tc.read(); st != wOK {
				return nil, st
			}
			if u.holds(g.rows[row][i].rect()) {
				lastBox = &g.rows[row][i]
				break
			}
		}
	}
	if firstBox == nil || lastBox == nil {
		return nil, wOK
	}
	f, l := firstBox.rect(), lastBox.rect()
	u = wrect{l: min(f.l, l.l), t: min(f.t, l.t), r: max(f.r, l.r), b: max(f.b, l.b)}
	var sel []wbox
	for row := u.t / wcol; row <= min(u.b/wcol, len(g.rows)-1); row++ {
		for _, bx := range g.rows[row] {
			if st := tc.read(); st != wOK {
				return nil, st
			}
			if bx.cell != nil && u.holds(bx.rect()) {
				sel = append(sel, bx)
			}
		}
	}
	return sel, wOK
}

// read counts one cell read against [maxTableFormulaReads], checking the
// conversion's context every 4,096; past the cap the formula is
// refused.
func (tc *tableCalc) read() wstatus {
	if tc.reads >= maxTableFormulaReads {
		tc.b.warn("table-formula-reads", warn.LimitReached, warn.Approximated, "table formulas past the cap on the cells they read show the values the file stores")
		return wRefused
	}
	if tc.reads++; tc.reads%4096 == 0 && tc.b.ctx.Err() != nil {
		return wRefused
	}
	return wOK
}

// box returns the cell of row r and column c of the formulas' naming.
func (g *wgrid) box(r, c int) (wbox, bool) {
	if r < 0 || r >= len(g.rows) || c < 0 || c >= len(g.rows[r]) {
		return wbox{}, false
	}
	return g.rows[r][c], true
}

// cellName parses a cell name, letters then a row number from 1: A to Z
// name the first 26 columns, a to z the next 26, then AA, AB... as
// Writer counts in 52 letters. ok is false for anything else.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.10.3, in a row of 30
//     cells <a1> is the 27th, <Z1>+<b1> adds the 26th and the 28th, and
//     <AA1> is an error.
func cellName(s string) (row, col int, ok bool) {
	i := 0
	col = 0
	for i < len(s) && isLetter(s[i]) {
		if i >= 4 {
			return 0, 0, false
		}
		d := int(s[i] - 'A')
		if s[i] >= 'a' {
			d = int(s[i]-'a') + 26
		}
		col = col*52 + d + 1
		i++
	}
	if i == 0 || i == len(s) {
		return 0, 0, false
	}
	n, err := strconv.ParseInt(s[i:], 10, 32)
	if err != nil || n < 1 || s[i] == '+' || s[i] == '-' {
		return 0, 0, false
	}
	return int(n) - 1, col - 1, true // fits int: parsed at 32 bits
}

// value returns what a formula reads from cell c of table t: its
// formula's value, else its value of a numeric, date or boolean type,
// else its first paragraph's text read as a number. Text that is no
// number, and an empty cell, is a blank. A cell holding a table is
// Writer's error.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.10.3, a formula reads
//     2 from a cell of value 2 whose paragraph says 5, 12.5 from a
//     currency cell, 0.25 from a percentage, the serial number of a
//     date, 1 from a true boolean, 42 from the text "42" of a string
//     cell or of a cell of no type, 1234.5 from "1,234.5", 150 from
//     "1.5e2", 0.5 from "50%", 0 from "abc", the first paragraph of two;
//     <B1>+1 for a B1 holding a table is an error.
func (tc *tableCalc) value(t, c *odf.Element, depth int) (witem, wstatus) {
	if c.Child(odf.NSTable, "table") != nil {
		return witem{}, wFaulty
	}
	if f := c.A(odf.NSTable, "formula"); strings.TrimSpace(strings.TrimPrefix(f, "ooow:")) != "" {
		r := tc.cell(t, c, depth+1)
		return witem{n: r.v}, r.st
	}
	switch c.A(odf.NSOffice, "value-type") {
	case "float", "percentage", "currency":
		n, err := strconv.ParseFloat(strings.TrimSpace(c.A(odf.NSOffice, "value")), 64)
		if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
			return witem{}, wRefused
		}
		return witem{n: n}, wOK
	case "date":
		n, ok := dateSerial(c.A(odf.NSOffice, "date-value"))
		if !ok {
			return witem{}, wRefused
		}
		return witem{n: n}, wOK
	case "boolean":
		return witem{n: truth(c.A(odf.NSOffice, "boolean-value") == "true")}, wOK
	case "time":
		return witem{}, wRefused
	}
	var para *odf.Element
	for _, k := range c.Children {
		if k.Is(odf.NSText, "p") || k.Is(odf.NSText, "h") {
			para = k
			break
		}
	}
	if para == nil {
		return witem{blank: true}, wOK
	}
	dec, grp := numfmt.Separators(office.FieldLocale(tc.b.locale, ""))
	return cellNumber(flatText(para, 0), dec, grp)
}

// cellNumber reads s, a cell's text, as Writer's number recognition does
// for the plain numbers of the locale of decimal separator dec and group
// separator grp: a sign, digits with group separators, a fraction, an
// exponent and a percent sign. Text without a digit is a blank, but for
// the words of a boolean; other text holding digits (a date, an amount with its currency, a number
// with its unit) is past what litho reads.
func cellNumber(s, dec, grp string) (witem, wstatus) {
	s = strings.TrimSpace(strings.ReplaceAll(s, " ", " "))
	if !strings.ContainsAny(s, "0123456789") {
		if strings.EqualFold(s, "true") || strings.EqualFold(s, "false") {
			// Writer reads its boolean words as 1 and 0, in the
			// locale's words.
			return witem{}, wRefused
		}
		return witem{blank: true}, wOK
	}
	pct := strings.HasSuffix(s, "%")
	if pct {
		s = strings.TrimSpace(strings.TrimSuffix(s, "%"))
	}
	var b strings.Builder
	i := 0
	if i < len(s) && (s[i] == '-' || s[i] == '+') {
		b.WriteByte(s[i])
		i++
	}
	digits, inFraction := false, false
	for i < len(s) {
		switch {
		case s[i] >= '0' && s[i] <= '9':
			b.WriteByte(s[i])
			digits = true
			i++
		case !inFraction && digits && grp != "" && strings.HasPrefix(s[i:], grp) && i+len(grp) < len(s) && s[i+len(grp)] >= '0' && s[i+len(grp)] <= '9':
			i += len(grp)
		case !inFraction && strings.HasPrefix(s[i:], dec):
			b.WriteByte('.')
			inFraction = true
			i += len(dec)
		case digits && (s[i] == 'e' || s[i] == 'E'):
			b.WriteString(s[i:])
			i = len(s)
		default:
			return witem{}, wRefused
		}
	}
	n, err := strconv.ParseFloat(b.String(), 64)
	if err != nil || !digits || math.IsNaN(n) || math.IsInf(n, 0) {
		return witem{}, wRefused
	}
	if pct {
		n /= 100
	}
	return witem{n: n}, wOK
}
