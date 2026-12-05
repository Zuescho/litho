package odt

import (
	"math"
	"strconv"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/numfmt"
	"github.com/gotenberg/litho/pkg/internal/odf"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// This file computes the formulas of Writer's text tables
// (table:formula, ODF 1.3 Part 3, 19.643) as Writer computes them again
// when it loads a document: a formula's cell shows what the cells it
// names hold, not the value the file stores. Writer's formulas are its
// own language under the ooow: namespace: cells named <A1>, ranges
// <A1:B3>, cells of another table <Table1.A1>, the operators + - * / ^,
// the words mul, div, add, sub, pow, the comparisons, and the list
// functions sum, mean, average, min, max, product and count over items
// separated by |. A formula past what [tableCalc] reads keeps the value
// the file stores, with a warning.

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
	// and the one past its last.
	l, r int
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

// wval is a value during a formula's computation: a number, or a list of
// items (a range, or items joined by |) whose value as a number is their
// sum. cmp marks the result of a comparison.
type wval struct {
	n      float64
	list   []witem
	isList bool
	cmp    bool
}

// num returns v as a number: a list's sum.
func (v wval) num() float64 {
	if !v.isList {
		return v.n
	}
	s := 0.0
	for _, it := range v.list {
		s += it.n
	}
	return s
}

// items returns v as the items of a list function's argument.
func (v wval) items() []witem {
	if v.isList {
		return v.list
	}
	return []witem{{n: v.n}}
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
	// user holds the values of the document's user fields, nil until a
	// formula names one.
	user  map[string]float64
	reads int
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
									row = append(row, wbox{l: col, r: col + below[col].width})
								}
								col++
								continue
							}
							w := min(max(attrInt(c, "number-columns-spanned"), 1), maxRepeat)
							if col+w > maxTableCells {
								break
							}
							row = append(row, wbox{cell: c, l: col, r: col + w})
							tc.owner[c] = t
							if h := min(attrInt(c, "number-rows-spanned"), maxRepeat); h > 1 {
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

// userField returns the value of the user field name (ODF 1.3 Part 3,
// 7.4.7 text:user-field-decl) and whether the document declares one of
// that name with a numeric value.
func (tc *tableCalc) userField(name string) (float64, bool) {
	if tc.user == nil {
		tc.user = map[string]float64{}
		if tc.b.body != nil {
			for _, d := range tc.b.body.Child(odf.NSText, "user-field-decls").All(odf.NSText, "user-field-decl") {
				switch d.A(odf.NSOffice, "value-type") {
				case "float", "percentage", "currency":
					if v, err := strconv.ParseFloat(strings.TrimSpace(d.A(odf.NSOffice, "value")), 64); err == nil && !math.IsNaN(v) && !math.IsInf(v, 0) {
						tc.user[d.A(odf.NSText, "name")] = v
					}
				}
			}
		}
	}
	v, ok := tc.user[name]
	return v, ok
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
	p := &wparser{tc: tc, table: t, src: f, depth: depth}
	p.space()
	if p.pos == len(p.src) {
		return wresult{st: wRefused}
	}
	v := p.formula()
	if p.st != wOK {
		return wresult{st: p.st}
	}
	n := v.num()
	if math.IsNaN(n) || math.IsInf(n, 0) {
		return wresult{st: wRefused}
	}
	return wresult{v: n}
}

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

// wparser reads and computes one formula as it goes.
type wparser struct {
	tc    *tableCalc
	table *odf.Element
	src   string
	pos   int
	depth int
	st    wstatus
}

// fail ends the computation with st; a refusal outranks Writer's error,
// since what litho does not read may hold what Writer computes.
func (p *wparser) fail(st wstatus) wval {
	if p.st == wOK || st == wRefused {
		p.st = st
	}
	return wval{}
}

// space skips white space.
func (p *wparser) space() {
	for p.pos < len(p.src) && (p.src[p.pos] == ' ' || p.src[p.pos] == '\t' || p.src[p.pos] == '\n' || p.src[p.pos] == '\r') {
		p.pos++
	}
}

// peek returns the next byte past white space, 0 at the end.
func (p *wparser) peek() byte {
	p.space()
	if p.pos >= len(p.src) {
		return 0
	}
	return p.src[p.pos]
}

// word returns the identifier at the position, lower-cased, without
// consuming it.
func (p *wparser) word() string {
	p.space()
	i := p.pos
	for i < len(p.src) && (isLetter(p.src[i]) || (i > p.pos && (p.src[i] == '_' || (p.src[i] >= '0' && p.src[i] <= '9')))) {
		i++
	}
	return strings.ToLower(p.src[p.pos:i])
}

// isLetter reports an ASCII letter.
func isLetter(c byte) bool { return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') }

// group reports a primary that starts with a reference or a parenthesis,
// which Writer reads after a whole formula as the formula's value.
func (p *wparser) group() bool {
	c := p.peek()
	return c == '(' || (c == '<' && !strings.HasPrefix(p.src[p.pos:], "<="))
}

// formula reads a whole formula: a list, then any groups, the last of
// which is the value. Anything else after the list is past what litho
// reads.
//
// # Corpus evidence
//
//   - libreoffice/odt: odfimport/incorrectsum.odt sums with
//     sum(<D1>|<C2>)<D1:C2>, which LibreOffice prints as the sum of the
//     range D1:C2.
//   - probe, odt: through gotenberg/gotenberg:9.10.3,
//     sum(<A1>|<C2>)<A1:C1> prints the sum of A1:C1, (1)(2) prints 2,
//     <A1> <B1:C1> the sum of B1:C1, while <A1> <B1> + 1 is an error and
//     <A1> 4 prints A1.
func (p *wparser) formula() wval {
	v := p.list()
	for p.st == wOK {
		if p.peek() == 0 {
			return v
		}
		if !p.group() {
			return p.fail(wRefused)
		}
		v = p.prim()
	}
	return v
}

// list reads expressions joined by |, a list whose value as a number is
// its items' sum.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.10.3, 5|7 prints 12,
//     (<A1>|<C2>) the sum of A1 and C2.
func (p *wparser) list() wval {
	v := p.expr()
	if p.st != wOK || p.peek() != '|' {
		return v
	}
	out := wval{isList: true, list: v.items()}
	for p.st == wOK && p.peek() == '|' {
		p.pos++
		out.list = append(out.list, p.expr().items()...)
	}
	return out
}

// expr reads terms joined by + and - (add, sub).
func (p *wparser) expr() wval {
	v := p.term()
	for p.st == wOK {
		var op byte
		switch c := p.peek(); {
		case c == '+' || c == '-':
			op = c
			p.pos++
		case p.word() == "add":
			op = '+'
			p.pos += 3
		case p.word() == "sub":
			op = '-'
			p.pos += 3
		default:
			return v
		}
		r := p.term()
		if v.cmp && v.n != 0 || r.cmp && r.n != 0 {
			return p.fail(wRefused)
		}
		if op == '+' {
			v = wval{n: v.num() + r.num()}
		} else {
			v = wval{n: v.num() - r.num()}
		}
	}
	return v
}

// termWords are Writer's binary operators of one level with * and /,
// read left to right: the comparisons and the logical operators bind as
// tightly as a product.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.10.3, 3 EQ 1+2 prints 2,
//     2+3 G 4 prints 2, 1+2 and 0 prints 1, 5-3 mul 2 prints -1, 2 round
//     1 + 1 prints 3.
var termWords = map[string]bool{"mul": true, "div": true, "and": true, "or": true, "xor": true, "eq": true, "neq": true, "leq": true, "geq": true, "l": true, "g": true, "round": true}

// term reads primaries joined by the operators of [termWords] and *, /,
// ==, !=, <= and >=.
func (p *wparser) term() wval {
	v := p.prim()
	for p.st == wOK {
		op := ""
		switch c := p.peek(); c {
		case '*', '/':
			op = string(c)
			p.pos++
		case '=', '!', '<', '>':
			if p.pos+1 < len(p.src) && p.src[p.pos+1] == '=' {
				op = p.src[p.pos : p.pos+2]
				p.pos += 2
			} else if c != '<' {
				// A lone > or = is no operator of Writer's.
				return p.fail(wFaulty)
			}
		default:
			if w := p.word(); termWords[w] {
				op = w
				p.pos += len(w)
			}
		}
		if op == "" {
			return v
		}
		r := p.prim()
		if p.st != wOK {
			return v
		}
		v = p.binary(op, v, r)
	}
	return v
}

// binary applies the term operator op.
func (p *wparser) binary(op string, a, b wval) wval {
	x, y := a.num(), b.num()
	switch op {
	case "*", "mul":
		return wval{n: x * y}
	case "/", "div":
		if y == 0 {
			return p.fail(wFaulty)
		}
		return wval{n: x / y}
	case "and":
		return wval{n: truth(x != 0 && y != 0)}
	case "or":
		return wval{n: truth(x != 0 || y != 0)}
	case "xor":
		return wval{n: truth((x != 0) != (y != 0))}
	case "round":
		if y != math.Trunc(y) || math.Abs(y) > 15 {
			return p.fail(wRefused)
		}
		return wval{n: roundDecimal(x, int(y))} // fits int: at most 15, checked above
	}
	// A comparison of a comparison's result reads Writer's truth as -1.
	if a.cmp || b.cmp {
		return p.fail(wRefused)
	}
	var t bool
	switch op {
	case "==", "eq":
		t = x == y
	case "!=", "neq":
		t = x != y
	case "<=", "leq":
		t = x <= y
	case ">=", "geq":
		t = x >= y
	case "l":
		t = x < y
	case "g":
		t = x > y
	}
	return wval{n: truth(t), cmp: true}
}

// truth returns 1 for true, 0 for false.
func truth(t bool) float64 {
	if t {
		return 1
	}
	return 0
}

// listFuncs are Writer's functions of a list of items.
var listFuncs = map[string]bool{"sum": true, "mean": true, "average": true, "min": true, "max": true, "product": true, "count": true}

// prim reads a primary: a number, a reference, a range, a group in
// parentheses, a function and its operand, a constant, a user field, or
// one of them negated, each raised by ^ or pow, which binds tightest and
// from the right.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.10.3, 2^3^2 prints 512,
//     -2^2 prints -4, sqrt 16 + 1 prints 5, abs 0-3 prints -3, 50% and 50
//     phd print 0.5, +5 is an error.
func (p *wparser) prim() wval {
	if p.depth++; p.depth > maxTableFormulaDepth {
		return p.fail(wRefused)
	}
	defer func() { p.depth-- }()
	v := p.atom()
	for p.st == wOK {
		switch {
		case p.peek() == '^':
			p.pos++
		case p.word() == "pow":
			p.pos += 3
		default:
			return v
		}
		e := p.prim()
		if p.st != wOK {
			return v
		}
		v = wval{n: detmath.Pow(v.num(), e.num())}
	}
	return v
}

// atom reads a primary without its power.
func (p *wparser) atom() wval {
	c := p.peek()
	switch {
	case c == 0:
		return p.fail(wRefused)
	case c == '-':
		p.pos++
		v := p.prim()
		return wval{n: -v.num()}
	case c == '+':
		return p.fail(wFaulty)
	case c == '(':
		p.pos++
		v := p.list()
		if p.st != wOK {
			return v
		}
		if p.peek() != ')' {
			return p.fail(wFaulty)
		}
		p.pos++
		return v
	case c == '<':
		return p.reference()
	case c >= '0' && c <= '9' || c == '.':
		return p.number()
	case isLetter(c):
		return p.name()
	}
	return p.fail(wRefused)
}

// number reads a number literal, with a decimal point and an exponent,
// and a % or phd after it, which divides it by 100.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.10.3, 1e3+<A1> adds 1000
//     and 3,5+1 is an error in the en-US locale; <A1>*10% multiplies by
//     0.1, while <A1> phd + 1 is an error.
func (p *wparser) number() wval {
	i := p.pos
	for i < len(p.src) && (p.src[i] >= '0' && p.src[i] <= '9' || p.src[i] == '.') {
		i++
	}
	if i < len(p.src) && (p.src[i] == 'e' || p.src[i] == 'E') {
		j := i + 1
		if j < len(p.src) && (p.src[j] == '+' || p.src[j] == '-') {
			j++
		}
		if j < len(p.src) && p.src[j] >= '0' && p.src[j] <= '9' {
			for j < len(p.src) && p.src[j] >= '0' && p.src[j] <= '9' {
				j++
			}
			i = j
		}
	}
	n, err := strconv.ParseFloat(p.src[p.pos:i], 64)
	if err != nil {
		return p.fail(wRefused)
	}
	p.pos = i
	if p.peek() == '%' {
		p.pos++
		n /= 100
	} else if p.word() == "phd" {
		p.pos += 3
		n /= 100
	}
	if c := p.peek(); c == ',' || c >= '0' && c <= '9' {
		// A decimal comma, or two numbers in a row: Writer's reading of
		// them is not litho's.
		return p.fail(wRefused)
	}
	return wval{n: n}
}

// name reads a function, a constant or a user field.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.10.3, SUM, Sum and sum
//     are one function; mean(<A1:C1>)+1 and average <A1:C3>+1 count the
//     1 among the items, where sum, min, max, product and count followed
//     by an operator apply it to their result; pi prints 3.14, true 1.
func (p *wparser) name() wval {
	w := p.word()
	p.pos += len(w)
	switch {
	case listFuncs[w]:
		v := p.listArg()
		if p.st != wOK {
			return v
		}
		if (w == "mean" || w == "average") && !p.closesMean() {
			return p.fail(wRefused)
		}
		return listFunc(w, v)
	case w == "abs" || w == "sign" || w == "sqrt" || w == "int" || w == "not":
		x := p.prim().num()
		if p.st != wOK {
			return wval{}
		}
		switch w {
		case "abs":
			return wval{n: math.Abs(x)}
		case "sign":
			return wval{n: sign(x)}
		case "int":
			return wval{n: math.Trunc(x)}
		case "not":
			return wval{n: truth(x == 0)}
		}
		if x < 0 {
			return p.fail(wFaulty)
		}
		return wval{n: math.Sqrt(x)}
	case w == "pi":
		return wval{n: math.Pi}
	case w == "e":
		return wval{n: math.E}
	case w == "true":
		return wval{n: 1}
	case w == "false":
		return wval{}
	}
	if v, ok := p.tc.userField(p.src[p.pos-len(w) : p.pos]); ok {
		return wval{n: v}
	}
	return p.fail(wRefused)
}

// closesMean reports what may follow the list of mean or average: the
// end, a closing parenthesis, a group, or a product or quotient, which
// applies to the result. A sum, a difference or a comparison would
// change the count Writer divides by.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.10.3, mean <A1:C1>*2,
//     mean <A1:C1> mul 2 and mean <A1:B1>/2 apply to the mean, while
//     mean(<A1:C1>)+1 prints 2.75 for a mean of 3.33 and mean <A1:C1> G
//     3 prints 0.33.
func (p *wparser) closesMean() bool {
	switch c := p.peek(); c {
	case 0, ')', '*', '/':
		return true
	}
	if w := p.word(); w == "mul" || w == "div" {
		return true
	}
	return p.group()
}

// sign returns -1, 0 or 1 by the sign of x.
func sign(x float64) float64 {
	switch {
	case x > 0:
		return 1
	case x < 0:
		return -1
	}
	return 0
}

// listArg reads the operand of a list function: primaries joined by |.
func (p *wparser) listArg() wval {
	out := wval{isList: true, list: p.prim().items()}
	for p.st == wOK && p.peek() == '|' {
		p.pos++
		out.list = append(out.list, p.prim().items()...)
	}
	return out
}

// listFunc applies the list function fn to the items of v.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.10.3, over a range of
//     seven numbers, a text cell and an empty one, mean prints the sum
//     over nine, average over seven, min 0, count 7, product the
//     product of the seven; count <A1>|<B3>|<C3> of a number, a text
//     cell and an empty one prints 3 and product <A1>|<B3> 0.
func listFunc(fn string, v wval) wval {
	sum, nums, all := 0.0, 0, 0
	lo, hi, prod := math.Inf(1), math.Inf(-1), 1.0
	for _, it := range v.list {
		all++
		if !it.blank {
			nums++
			sum += it.n
			prod *= it.n
		}
		lo, hi = math.Min(lo, it.n), math.Max(hi, it.n)
	}
	switch fn {
	case "sum":
		return wval{n: sum}
	case "mean":
		if all == 0 {
			return wval{}
		}
		return wval{n: sum / float64(all)}
	case "average":
		if nums == 0 {
			return wval{}
		}
		return wval{n: sum / float64(nums)}
	case "count":
		return wval{n: float64(nums)}
	case "product":
		if nums == 0 {
			return wval{}
		}
		return wval{n: prod}
	case "min":
		if all == 0 {
			return wval{}
		}
		return wval{n: lo}
	}
	if all == 0 {
		return wval{}
	}
	return wval{n: hi}
}

// reference reads a reference, <A1>, or a range, <A1:C3>, of the
// formula's table or of the table a name before a dot names.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.10.3, <T1.A1>+<T2.C1>
//     adds cells of two other tables, sum <T1.A1:C1> sums a range of
//     another, and <Nope.A1>, naming no table, reads A1 of the formula's
//     own; <A01> is A1, while <a1> names the 27th column and < A1 > is
//     an error.
func (p *wparser) reference() wval {
	end := strings.IndexByte(p.src[p.pos:], '>')
	if end < 0 {
		return p.fail(wFaulty)
	}
	ref := p.src[p.pos+1 : p.pos+end]
	p.pos += end + 1
	if strings.ContainsAny(ref, "< \t") {
		return p.fail(wFaulty)
	}
	t := p.table
	if i := strings.LastIndexByte(ref, '.'); i >= 0 {
		if named := p.tc.table(ref[:i]); named != nil {
			t = named
		}
		ref = ref[i+1:]
	}
	g := p.tc.grid(t)
	if p.tc.b.err != nil {
		return p.fail(wRefused)
	}
	from, to, isRange := strings.Cut(ref, ":")
	r0, c0, ok0 := cellName(from)
	if !ok0 {
		return p.fail(wRefused)
	}
	if !isRange {
		if !p.read() {
			return wval{}
		}
		bx, ok := g.box(r0, c0)
		if !ok {
			return p.fail(wFaulty)
		}
		if bx.cell == nil {
			return p.fail(wRefused)
		}
		it, st := p.tc.value(t, bx.cell, p.depth)
		if st != wOK {
			return p.fail(st)
		}
		return wval{n: it.n}
	}
	r1, c1, ok1 := cellName(to)
	if !ok1 {
		return p.fail(wRefused)
	}
	b0, okb0 := g.box(r0, c0)
	b1, okb1 := g.box(r1, c1)
	if !okb0 || !okb1 {
		return p.fail(wFaulty)
	}
	return p.span(t, g, min(r0, r1), max(r0, r1), min(b0.l, b1.l), max(b0.r, b1.r))
}

// span reads the cells of rows top to bottom of table t that lie within
// the columns [l, r) of its grid, the covered cells left out. A cell
// that crosses the edge of the columns is past what litho reads.
//
// # Corpus evidence
//
//   - libreoffice/odt: odfimport/incorrectsum.odt sums <D5:C9> down the
//     last column of rows whose second cell spans two columns.
//   - probe, odt: through gotenberg/gotenberg:9.10.3, in a table whose
//     first row is a cell spanning two columns and one more, and whose
//     other rows hold three cells, <A1:A2> and <A1:B2> take the spanning
//     cell and the first two cells below it, <B1:C2> the last column,
//     <A2:B1> every cell of the two rows; under a cell spanning two rows
//     the covered cell is no item: count over the two rows of three
//     columns counts five.
func (p *wparser) span(t *odf.Element, g *wgrid, top, bottom, l, r int) wval {
	out := wval{isList: true}
	for row := top; row <= bottom && p.st == wOK; row++ {
		for _, bx := range g.rows[row] {
			if !p.read() {
				return wval{}
			}
			if bx.r <= l || bx.l >= r {
				continue
			}
			if bx.l < l || bx.r > r {
				return p.fail(wRefused)
			}
			if bx.cell == nil {
				continue
			}
			it, st := p.tc.value(t, bx.cell, p.depth)
			if st != wOK {
				return p.fail(st)
			}
			out.list = append(out.list, it)
		}
	}
	return out
}

// read counts one cell read against [maxTableFormulaReads], checking the
// conversion's context every 4,096, and reports whether the formula may
// read it; past the cap the formula is refused.
func (p *wparser) read() bool {
	if p.tc.reads >= maxTableFormulaReads {
		p.tc.b.warn("table-formula-reads", warn.LimitReached, warn.Approximated, "table formulas past the cap on the cells they read show the values the file stores")
		p.fail(wRefused)
		return false
	}
	if p.tc.reads++; p.tc.reads%4096 == 0 && p.tc.b.ctx.Err() != nil {
		p.fail(wRefused)
		return false
	}
	return true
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
