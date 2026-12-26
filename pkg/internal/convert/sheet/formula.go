package sheet

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/numfmt"
	"github.com/gotenberg/litho/pkg/internal/warn"
	"github.com/gotenberg/litho/pkg/models"
)

// maxFormulaLen caps the characters of a formula evaluated. Anti-DoS
// guard, not spec-mandated: Excel stops at 8,192 characters.
const maxFormulaLen = 8192

// maxFormulaDepth caps the nesting of a formula's operations and of the
// formulas its references reach. Anti-DoS guard, not spec-mandated: Calc
// stops a recursion of formula cells long before, and a written formula
// nests a few levels.
const maxFormulaDepth = 64

// maxFormulaCells caps the cells the formulas of one conversion read
// through their ranges. Anti-DoS guard, not spec-mandated: ten million
// reads take well under a second.
const maxFormulaCells = 10_000_000

// The error values a formula evaluates to, as Calc shows them.
const (
	errDiv0  = "#DIV/0!"
	errValue = "#VALUE!"
	errRef   = "#REF!"
)

// fval is a value during a formula's evaluation: a Value, a range, or the
// number format a percent literal gives the result.
type fval struct {
	v Value
	// rng is set for a reference to more than one cell.
	rng *frange
	// percent marks a result a percent literal took part in, which Calc
	// shows in a percent format.
	percent bool
	// format is the number format of the first cell a sum or a lone
	// reference read, which Calc's result takes when its cell has none.
	format string
	// row and col are, for the value of a one-cell reference, the cell's
	// row and column plus one, which ROW and COLUMN read; zero for any
	// other value.
	row, col int
}

// frange is a rectangle of cells of a sheet.
type frange struct {
	sheet int
	rg    Range
}

// evalState is where a formula cell stands in its evaluation: a cell met
// again before it is evaluated is a circular reference.
type evalState uint8

// The evaluation states.
const (
	evaluating evalState = iota
	evaluated
)

// formulaCell is a formula cell the evaluator has met.
type formulaCell struct {
	state evalState
	// ok reports a result computed here; without one val is the value the
	// file holds, and missing says that it holds none.
	ok, missing bool
	// order is, until the cell is evaluated, its index in
	// [formulaEval.open].
	order int
	val   fval
}

// formulaVisit is a formula cell being evaluated.
type formulaVisit struct {
	k [3]int
	// low is the lowest order of the cells still open that this one leads
	// to, its own to begin with, and loop reports that it met one.
	low  int
	loop bool
	// refused marks a formula that would be answered in part: it reads
	// past [maxFormulaCells], or a formula without a result. Its cell keeps
	// the value the file holds.
	refused bool
	// rg is the range the formula was reading when its evaluation stopped,
	// nil for none, whose cells are evaluated before it is read again, from
	// the cell col of the row row, indexes in the sheet's lists.
	rg       *frange
	row, col int
}

// formulaEval evaluates the formulas of a document's cells.
type formulaEval struct {
	// ctx is the conversion's context: an evaluator does not outlive the
	// conversion it serves.
	ctx   context.Context
	doc   *Document
	grids []*grid
	// cells holds the formula cells met, by sheet, row and column.
	cells map[[3]int]*formulaCell
	// path lists the cells being evaluated, each read by the one before,
	// and open those not evaluated yet: the cells of path, and the cells
	// that lead back to one of them. The cells that lead to one another
	// are found together, in one walk (Tarjan's strongly connected
	// components).
	path []formulaVisit
	open [][3]int
	// circular counts the cells evaluated that lead back to themselves.
	circular int
	reads    int
	// steps counts the rows and cells the ranges visit, read or not, for
	// the checks of ctx; err is ctx's error once a check met it, after
	// which every range reads empty.
	steps int
	err   error
	// unsupported records the functions met that are not evaluated, and
	// direct those of the formulas evalAt was given, not of the cells
	// they read.
	unsupported, direct map[string]bool
	// whole computes every formula of a book whose cached results are old
	// ([Document.Recalculated]), by Excel's rules.
	whole bool
	// deep is the cell a chain of formulas reached at [maxFormulaDepth]:
	// every formula of path stops where it stands, and settle evaluates
	// that cell, then those of path again, from the last.
	deep *[3]int
	// now is the moment NOW() and TODAY() read under Calc's rules, the
	// conversion's print date; zero leaves them unevaluated.
	now time.Time
	// locale picks the formats of their results.
	locale models.Locale
	// fileName is the name CELL("filename") gives, the conversion's
	// ([office.Options.SourceFileName]); empty leaves it unevaluated.
	fileName string
}

// newFormulaEval returns an evaluator over doc, which the formulas of its
// cells and of its conditional formats read.
func newFormulaEval(ctx context.Context, doc *Document) *formulaEval {
	e := &formulaEval{ctx: ctx, doc: doc, grids: make([]*grid, len(doc.Sheets)), cells: map[[3]int]*formulaCell{}, unsupported: map[string]bool{}, direct: map[string]bool{}}
	for i, sh := range doc.Sheets {
		if sh != nil {
			e.grids[i] = newPlainGrid(ctx, doc, sh)
		}
	}
	return e
}

// cellValue returns the value of the cell (r, c) of sheet s as a formula
// reads it: its formula's result when it has one that evaluates, else the
// value the file holds. While deep is set it returns nothing: what reads the
// cell is evaluated again.
func (e *formulaEval) cellValue(s, r, c, depth int) fval {
	if s < 0 || s >= len(e.grids) || e.grids[s] == nil || r < 0 || c < 0 || r >= maxRows || c >= maxColumns {
		return fval{v: Value{Kind: Error, Text: errRef}}
	}
	if e.deep != nil {
		return fval{}
	}
	g := e.grids[s]
	cell := g.cell(r, c)
	if cell == nil {
		return fval{}
	}
	if cell.Formula == "" || e.doc.computed {
		return e.stored(g, r, c, cell)
	}
	k := [3]int{s, r, c}
	if fc := e.cells[k]; fc != nil {
		return e.read(fc)
	}
	if depth >= maxFormulaDepth {
		e.deep = &k
		return fval{}
	}
	fc := &formulaCell{order: len(e.open)}
	e.cells[k] = fc
	e.open = append(e.open, k)
	e.path = append(e.path, formulaVisit{k: k, low: fc.order})
	if !e.evaluateLast(depth) {
		return fval{}
	}
	return e.read(fc)
}

// read returns the value of the formula cell fc to the formula being
// evaluated, the last of path, and marks there what that value makes of its
// result.
func (e *formulaEval) read(fc *formulaCell) fval {
	if len(e.path) == 0 {
		return fc.val
	}
	by := &e.path[len(e.path)-1]
	if fc.state == evaluating {
		by.low, by.loop = min(by.low, fc.order), true
		return fval{}
	}
	if fc.missing {
		by.refused = true
	}
	return fc.val
}

// refuse marks the formula being evaluated as one that would be answered in
// part.
func (e *formulaEval) refuse() {
	if len(e.path) > 0 {
		e.path[len(e.path)-1].refused = true
	}
}

// evaluateLast evaluates the formula of the last cell of path, at depth, and
// takes the cell off path; false, the cell left there, when the evaluation
// stopped at a cell too deep. A cell that leads back to one still open waits
// for it, and all the cells that lead to one another keep the values the file
// holds: none has a result the others do not change.
func (e *formulaEval) evaluateLast(depth int) bool {
	last := len(e.path) - 1
	k := e.path[last].k
	g := e.grids[k[0]]
	cell := g.cell(k[1], k[2])
	move := e.doc.FormulaOffsets[k]
	res, ok := e.eval(cell.Formula, k[0], k[1], k[2], move[0], move[1], depth+1)
	if e.deep != nil {
		return false
	}
	v := e.path[last]
	e.path = e.path[:last]
	fc := e.cells[k]
	if fc.ok = ok && !v.refused && res.rng == nil; fc.ok {
		if f := g.baseStyle(k[1], k[2], cell).Format; !generalCode(f) {
			// A reference to the cell reads the format the cell shows its
			// result in.
			res.format = f
		}
		if e.whole && res.v.Kind == Empty {
			// A formula that reads an empty cell is 0 in Excel.
			res.v = Value{Kind: Number}
		}
		fc.val = res
	}
	if v.low < fc.order && last > 0 {
		by := &e.path[last-1]
		by.low = min(by.low, v.low)
		return true
	}
	members := e.open[fc.order:]
	e.open = e.open[:fc.order]
	circular := v.loop || len(members) > 1
	if circular {
		e.circular += len(members)
	}
	for _, m := range members {
		mc, g := e.cells[m], e.grids[m[0]]
		if mc.state = evaluated; circular {
			mc.ok = false
		}
		if !mc.ok {
			cell := g.cell(m[1], m[2])
			mc.val, mc.missing = e.stored(g, m[1], m[2], cell), cell.NoResult
		}
	}
	return true
}

// compute evaluates the formula of the cell k, however long the chain of
// formulas it reads, and returns its value and whether it is a result
// computed here.
func (e *formulaEval) compute(k [3]int) (fval, bool) {
	e.cellValue(k[0], k[1], k[2], 0)
	e.settle()
	fc := e.cells[k]
	if fc == nil || fc.state != evaluated {
		return fval{}, false
	}
	return fc.val, fc.ok
}

// settle evaluates the cells of path that stopped at a cell too deep: that
// cell, with the rest of its chain, then those of path from the last, each
// reading results. A chain so takes the memory of a list, not of the stack,
// and evaluates each formula twice, once more for each other chain it reads.
func (e *formulaEval) settle() {
	for e.err == nil {
		if d := e.deep; d != nil {
			e.deep = nil
			if e.cells[*d] == nil {
				e.cellValue(d[0], d[1], d[2], 0)
				continue
			}
		}
		if len(e.path) == 0 {
			return
		}
		if k, ok := e.nextUnread(); ok {
			e.cellValue(k[0], k[1], k[2], 0)
			continue
		}
		e.evaluateLast(0)
	}
}

// nextUnread returns the next formula cell not met yet of the range the last
// cell of path was reading, false when none is left. Each cell passed counts
// as a read.
func (e *formulaEval) nextUnread() ([3]int, bool) {
	v := &e.path[len(e.path)-1]
	if v.rg == nil {
		return [3]int{}, false
	}
	rg := v.rg.rg
	g := e.grids[v.rg.sheet]
	for ; v.row < len(g.rowOrder) && g.rowOrder[v.row] <= rg.LastRow; v.row, v.col = v.row+1, 0 {
		r := g.rowOrder[v.row]
		cells := g.rows[r].Cells
		for v.col < len(cells) {
			c := &cells[v.col]
			v.col++
			if e.reads > maxFormulaCells || !e.live() {
				v.rg = nil
				return [3]int{}, false
			}
			if c.Column < rg.FirstColumn || c.Column > rg.LastColumn {
				continue
			}
			e.reads++
			if k := [3]int{v.rg.sheet, r, c.Column}; c.Formula != "" && e.cells[k] == nil {
				return k, true
			}
		}
	}
	v.rg = nil
	return [3]int{}, false
}

// stored returns the value the file holds for a cell.
func (e *formulaEval) stored(g *grid, r, c int, cell *Cell) fval {
	v := cell.Value
	if v.Kind == Text && v.Text == "" && len(cell.Runs) > 0 {
		var sb strings.Builder
		for _, run := range cell.Runs {
			sb.WriteString(run.Text)
		}
		v.Text = sb.String()
	}
	if e.whole && cell.EmptyText {
		v = Value{Kind: Text}
	}
	return fval{v: v, format: g.baseStyle(r, c, cell).Format}
}

// evalAt evaluates the formula f as the cell (r, c) of sheet s reads it,
// its relative references moved dr rows and dc columns. Each call is
// charged to the reads [maxFormulaCells] bounds, one and a read per
// [formulaCharsPerRead] characters, since a conditional format evaluates
// its formula once a cell of a range the file sizes; past the bound it
// computes nothing.
func (e *formulaEval) evalAt(f string, s, r, c, dr, dc int) (fval, bool) {
	if e.reads += 1 + len(f)/formulaCharsPerRead; e.reads > maxFormulaCells {
		return fval{}, false
	}
	for {
		v, ok := e.eval(f, s, r, c, dr, dc, 0)
		if e.deep == nil {
			return v, ok && !e.exhausted()
		}
		if e.settle(); e.err != nil {
			return fval{}, false
		}
	}
}

// formulaCharsPerRead is how many characters of a formula evalAt is given
// cost one read of [maxFormulaCells]: a cell read and the parse of a few
// dozen characters take about as long.
const formulaCharsPerRead = 32

// exhausted reports an evaluator that has read [maxFormulaCells] cells,
// past which its ranges read empty and evalAt computes nothing.
func (e *formulaEval) exhausted() bool {
	return e.reads > maxFormulaCells
}

// eval evaluates the formula f of the cell (r, c) of sheet s, its
// relative references moved dr rows and dc columns, false when it holds
// what the evaluator does not compute: a function it does not know, a
// reference it cannot resolve, a syntax it does not read.
func (e *formulaEval) eval(f string, s, r, c, dr, dc, depth int) (fval, bool) {
	if len(f) > maxFormulaLen {
		return fval{}, false
	}
	f = strings.TrimSpace(f)
	for _, p := range []string{"of:", "msoxl:", "oooc:"} {
		f = strings.TrimPrefix(f, p)
	}
	f = strings.TrimPrefix(f, "=")
	p := &fparser{e: e, src: f, sheet: s, row: r, col: c, dr: dr, dc: dc, depth: depth, start: depth, given: depth == 0}
	v, ok := p.comparison()
	p.space()
	if !ok || p.pos != len(p.src) {
		return fval{}, false
	}
	return v, true
}

// fparser reads and evaluates one formula as it goes.
type fparser struct {
	e        *formulaEval
	src      string
	pos      int
	sheet    int
	row, col int
	dr, dc   int
	depth    int
	// start is the depth the formula is read at, 1 for the formula of a
	// cell nothing else is waiting for.
	start int
	// given marks the formula evalAt was given, not one of the cells it
	// reads.
	given bool
	// placing gives a reference the place of its cells alone, unread
	// ([fparser.refSheet]).
	placing bool
}

// space skips white space.
func (p *fparser) space() {
	for p.pos < len(p.src) && (p.src[p.pos] == ' ' || p.src[p.pos] == '\n' || p.src[p.pos] == '\r' || p.src[p.pos] == '\t') {
		p.pos++
	}
}

// eat consumes s when the input continues with it.
func (p *fparser) eat(s string) bool {
	p.space()
	if strings.HasPrefix(p.src[p.pos:], s) {
		p.pos += len(s)
		return true
	}
	return false
}

// comparison reads a = <> < > <= >= comparison, the loosest binding
// operators.
func (p *fparser) comparison() (fval, bool) {
	a, ok := p.concat()
	if !ok {
		return a, false
	}
	for _, op := range []string{"<>", "<=", ">=", "=", "<", ">"} {
		if p.eat(op) {
			b, ok := p.concat()
			if !ok || a.rng != nil || b.rng != nil {
				// A range compared reads as an array, which the
				// evaluator does not compute.
				return b, false
			}
			return p.e.compare(op, scalar(a), scalar(b)), true
		}
	}
	return a, true
}

// concat reads & concatenations.
func (p *fparser) concat() (fval, bool) {
	a, ok := p.additive()
	if !ok {
		return a, false
	}
	for p.eat("&") {
		b, ok := p.additive()
		if !ok || a.rng != nil || b.rng != nil {
			return b, false
		}
		x, y := scalar(a), scalar(b)
		if x.Kind == Error {
			a = fval{v: x}
			continue
		}
		if y.Kind == Error {
			a = fval{v: y}
			continue
		}
		tx, ty := textOfValue(x), textOfValue(y)
		if len(tx)+len(ty) > maxCellText {
			// A text past what a cell holds is an error, as Excel
			// answers it: a chain of cells each joining the one before
			// to itself would otherwise double its text a cell.
			a = fval{v: Value{Kind: Error, Text: errValue}}
			continue
		}
		a = fval{v: Value{Kind: Text, Text: tx + ty}}
	}
	return a, true
}

// additive reads + and - operations.
func (p *fparser) additive() (fval, bool) {
	a, ok := p.multiplicative()
	if !ok {
		return a, false
	}
	for {
		var op byte
		switch {
		case p.eat("+"):
			op = '+'
		case p.eat("-"):
			op = '-'
		default:
			return a, true
		}
		b, ok := p.multiplicative()
		if !ok || a.rng != nil || b.rng != nil {
			return b, false
		}
		a = p.e.arith(op, a, b)
	}
}

// multiplicative reads * and / operations.
func (p *fparser) multiplicative() (fval, bool) {
	a, ok := p.power()
	if !ok {
		return a, false
	}
	for {
		var op byte
		switch {
		case p.eat("*"):
			op = '*'
		case p.eat("/"):
			op = '/'
		default:
			return a, true
		}
		b, ok := p.power()
		if !ok || a.rng != nil || b.rng != nil {
			return b, false
		}
		a = p.e.arith(op, a, b)
	}
}

// power reads ^ operations, left to right as Calc evaluates them.
func (p *fparser) power() (fval, bool) {
	a, ok := p.unary()
	if !ok {
		return a, false
	}
	for p.eat("^") {
		b, ok := p.unary()
		if !ok || a.rng != nil || b.rng != nil {
			return b, false
		}
		a = p.e.arith('^', a, b)
	}
	return a, true
}

// unary reads a sign, then a postfix percent.
func (p *fparser) unary() (fval, bool) {
	switch {
	case p.eat("-"):
		v, ok := p.unary()
		if !ok || v.rng != nil {
			return v, false
		}
		return p.e.arith('-', fval{v: Value{Kind: Number}}, v), true
	case p.eat("+"):
		return p.unary()
	}
	v, ok := p.primary()
	if !ok {
		return v, false
	}
	for p.eat("%") {
		if v.rng != nil {
			return v, false
		}
		v = p.e.arith('/', v, fval{v: Value{Kind: Number, Number: 100}})
		v.percent = true
	}
	return v, true
}

// primary reads a number, a string, a parenthesised expression, a
// function call, a boolean or a reference.
func (p *fparser) primary() (fval, bool) {
	p.depth++
	defer func() { p.depth-- }()
	if p.depth > maxFormulaDepth {
		if p.start > 1 && p.e.deep == nil {
			p.e.deep = &[3]int{p.sheet, p.row, p.col}
		}
		return fval{}, false
	}
	p.space()
	if p.pos >= len(p.src) {
		return fval{}, false
	}
	c := p.src[p.pos]
	switch {
	case c == '(':
		p.pos++
		v, ok := p.comparison()
		if !ok || !p.eat(")") {
			return v, false
		}
		return v, true
	case c == '"':
		return p.str()
	case c >= '0' && c <= '9' || c == '.' && p.pos+1 < len(p.src) && p.src[p.pos+1] >= '0' && p.src[p.pos+1] <= '9':
		return p.number()
	case c == '[':
		return p.odfRef()
	case c == '#':
		for _, code := range []string{"#DIV/0!", "#VALUE!", "#REF!", "#NAME?", "#NUM!", "#N/A", "#NULL!"} {
			if strings.HasPrefix(p.src[p.pos:], code) {
				p.pos += len(code)
				return fval{v: Value{Kind: Error, Text: code}}, true
			}
		}
		return fval{}, false
	}
	return p.name()
}

// str reads a string literal, a doubled quote standing for one.
func (p *fparser) str() (fval, bool) {
	var sb strings.Builder
	p.pos++
	for p.pos < len(p.src) {
		if p.src[p.pos] == '"' {
			if p.pos+1 < len(p.src) && p.src[p.pos+1] == '"' {
				sb.WriteByte('"')
				p.pos += 2
				continue
			}
			p.pos++
			return fval{v: Value{Kind: Text, Text: sb.String()}}, true
		}
		sb.WriteByte(p.src[p.pos])
		p.pos++
	}
	return fval{}, false
}

// number reads a number literal.
func (p *fparser) number() (fval, bool) {
	start := p.pos
	for p.pos < len(p.src) && (p.src[p.pos] >= '0' && p.src[p.pos] <= '9' || p.src[p.pos] == '.') {
		p.pos++
	}
	if p.pos < len(p.src) && (p.src[p.pos] == 'E' || p.src[p.pos] == 'e') {
		q := p.pos + 1
		if q < len(p.src) && (p.src[q] == '+' || p.src[q] == '-') {
			q++
		}
		if q < len(p.src) && p.src[q] >= '0' && p.src[q] <= '9' {
			for q < len(p.src) && p.src[q] >= '0' && p.src[q] <= '9' {
				q++
			}
			p.pos = q
		}
	}
	n, err := strconv.ParseFloat(p.src[start:p.pos], 64)
	if err != nil {
		return fval{}, false
	}
	return fval{v: Value{Kind: Number, Number: n}}, true
}

// name reads a function call, TRUE or FALSE, or an A1 reference with its
// optional sheet ("Sheet2!A1", "'My sheet'!$A$1:B3").
func (p *fparser) name() (fval, bool) {
	start := p.pos
	sheet := p.sheet
	if p.src[p.pos] == '\'' {
		end := strings.Index(p.src[p.pos+1:], "'!")
		for end >= 0 && strings.HasPrefix(p.src[p.pos+1+end:], "''") {
			next := strings.Index(p.src[p.pos+1+end+2:], "'!")
			if next < 0 {
				end = -1
				break
			}
			end += 2 + next
		}
		if end < 0 {
			return fval{}, false
		}
		name := strings.ReplaceAll(p.src[p.pos+1:p.pos+1+end], "''", "'")
		p.pos += end + 3
		if external(name) {
			return fval{}, false
		}
		if sheet = p.e.sheetIndex(name); sheet < 0 {
			return fval{v: Value{Kind: Error, Text: errRef}}, true
		}
	}
	idStart := p.pos
	for p.pos < len(p.src) {
		r, size := utf8.DecodeRuneInString(p.src[p.pos:])
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' && r != '.' && r != '$' {
			break
		}
		p.pos += size
	}
	word := p.src[idStart:p.pos]
	if word == "" {
		return fval{}, false
	}
	if p.pos < len(p.src) && p.src[p.pos] == '!' && sheet == p.sheet && start == idStart {
		if sheet = p.e.sheetIndex(word); sheet < 0 {
			return fval{v: Value{Kind: Error, Text: errRef}}, true
		}
		p.pos++
		return p.a1Ref(sheet)
	}
	if p.eat("(") {
		// OpenFormula names Excel's later functions in a namespace
		// (ODF 1.3 Part 4, 4.15: COM.MICROSOFT.SWITCH).
		return p.call(strings.TrimPrefix(strings.ToUpper(word), "COM.MICROSOFT."))
	}
	switch strings.ToUpper(word) {
	case "TRUE":
		return fval{v: Value{Kind: Bool, Number: 1}}, true
	case "FALSE":
		return fval{v: Value{Kind: Bool}}, true
	}
	p.pos = idStart
	return p.a1Ref(sheet)
}

// cellInfo computes CELL("filename") and CELL("filename";reference), its
// name read: the name of the file and that of the sheet of the reference, of
// the formula without one, as each application writes them (ECMA-376 Part 1,
// 18.17.7 CELL; ODF 1.3 Part 4, 6.13.3). Both put the folder first, which
// the conversion does not know. It reads no cell: the reference may be the
// formula's own cell. It is false for other information, without a file name,
// and for a reference it does not read.
//
// # Corpus evidence
//
//   - probe, ods: LibreOffice 26.8.3.1 prints =CELL("filename") of the sheet
//     Budget of "Report v2.fods" as 'Report v2.fods'#$Budget.
func (p *fparser) cellInfo() (fval, bool) {
	p.space()
	if p.e.fileName == "" || p.pos >= len(p.src) || p.src[p.pos] != '"' {
		return fval{}, false
	}
	info, ok := p.str()
	if !ok || !strings.EqualFold(info.v.Text, "filename") {
		return fval{}, false
	}
	s := p.sheet
	if p.eat(",") || p.eat(";") {
		if s, ok = p.refSheet(); !ok {
			return fval{}, false
		}
	}
	if !p.eat(")") || s < 0 || s >= len(p.e.doc.Sheets) || p.e.doc.Sheets[s] == nil {
		return fval{}, false
	}
	name := p.e.doc.Sheets[s].Name
	if p.e.doc.ExcelRules {
		return fval{v: Value{Kind: Text, Text: "[" + p.e.fileName + "]" + name}}, true
	}
	return fval{v: Value{Kind: Text, Text: "'" + p.e.fileName + "'#$" + name}}, true
}

// refSheet reads a reference and returns the index of its sheet, not the
// value of its cells.
func (p *fparser) refSheet() (int, bool) {
	p.placing = true
	v, ok := p.primary()
	p.placing = false
	if !ok || v.rng == nil {
		return 0, false
	}
	return v.rng.sheet, true
}

// external reports a quoted sheet name that names another workbook's
// sheet ("[1]Sheet1", "C:\dir\[book.xlsx]Sheet1"): the formula grammar
// brackets the workbook of an external reference (ECMA-376 Part 1,
// 18.17.2, book-prefix). Such a formula keeps its stored result: a
// computation reads nothing outside the file.
func external(name string) bool {
	return strings.ContainsAny(name, "[]")
}

// sheetIndex returns the index of the sheet named name, -1 for none.
func (e *formulaEval) sheetIndex(name string) int {
	for i, sh := range e.doc.Sheets {
		if sh != nil && strings.EqualFold(sh.Name, name) {
			return i
		}
	}
	return -1
}

// a1Ref reads an A1 cell or range reference on sheet s.
func (p *fparser) a1Ref(s int) (fval, bool) {
	r0, c0, ok := p.cellRef()
	if !ok {
		return fval{}, false
	}
	r1, c1 := r0, c0
	if p.pos < len(p.src) && p.src[p.pos] == ':' {
		p.pos++
		if r1, c1, ok = p.cellRef(); !ok {
			return fval{}, false
		}
	}
	return p.reference(s, r0, c0, r1, c1), true
}

// cellRef reads one A1 cell reference, its relative parts moved by the
// parser's offset.
func (p *fparser) cellRef() (row, col int, ok bool) {
	absC := p.pos < len(p.src) && p.src[p.pos] == '$'
	if absC {
		p.pos++
	}
	col = 0
	n := 0
	for p.pos < len(p.src) && n < 4 {
		ch := p.src[p.pos] | 0x20
		if ch < 'a' || ch > 'z' {
			break
		}
		col = col*26 + int(ch-'a') + 1
		p.pos++
		n++
	}
	if n == 0 {
		return 0, 0, false
	}
	absR := p.pos < len(p.src) && p.src[p.pos] == '$'
	if absR {
		p.pos++
	}
	row, n = 0, 0
	for p.pos < len(p.src) && p.src[p.pos] >= '0' && p.src[p.pos] <= '9' && n < 8 {
		row = row*10 + int(p.src[p.pos]-'0')
		p.pos++
		n++
	}
	if n == 0 || row == 0 {
		return 0, 0, false
	}
	row, col = row-1, col-1
	if !absR {
		row += p.dr
	}
	if !absC {
		col += p.dc
	}
	return row, col, true
}

// odfRef reads an OpenFormula reference ("[.A1]", "[.A1:.B2]",
// "[$Sheet2.A1]", "['My sheet'.A1]"; ODF 1.3 Part 4, 5.8).
func (p *fparser) odfRef() (fval, bool) {
	end := strings.IndexByte(p.src[p.pos:], ']')
	if end < 0 {
		return fval{}, false
	}
	body := p.src[p.pos+1 : p.pos+end]
	p.pos += end + 1
	s0, r0, c0, r1, c1, ok := odfAddress(body, p.sheet, p.dr, p.dc, p.e.sheetIndex)
	if !ok {
		return fval{}, false
	}
	if s0 < 0 {
		return fval{v: Value{Kind: Error, Text: errRef}}, true
	}
	return p.reference(s0, r0, c0, r1, c1), true
}

// odfAddress reads the address between an OpenFormula reference's
// brackets (ODF 1.3 Part 4, 5.8) written in a cell of sheet s, its
// relative parts moved dr rows and dc columns: the sheet, -1 for a sheet
// sheetIndex does not know, and the corners. It is false for an address
// it does not read or one of another document.
func odfAddress(body string, s, dr, dc int, sheetIndex func(string) int) (s0, r0, c0, r1, c1 int, ok bool) {
	first, second, two := strings.Cut(body, ":")
	part := func(a string, sheet int) (_, row, col int, ok bool) {
		dot := strings.LastIndexByte(a, '.')
		if dot < 0 {
			return 0, 0, 0, false
		}
		if strings.Contains(a[:dot], "'#") {
			// Another document's sheet (ODF 1.3 Part 4, 5.8: an IRI in
			// quotes, '#', then the sheet), which the formula keeps
			// its stored result for.
			return 0, 0, 0, false
		}
		if name := strings.TrimPrefix(a[:dot], "$"); name != "" {
			name = strings.Trim(name, "'")
			if sheet = sheetIndex(name); sheet < 0 {
				return -1, 0, 0, true
			}
		}
		q := &fparser{src: a[dot+1:], dr: dr, dc: dc}
		row, col, ok = q.cellRef()
		return sheet, row, col, ok && q.pos == len(q.src)
	}
	s0, r0, c0, ok = part(first, s)
	if !ok || s0 < 0 {
		return s0, 0, 0, 0, 0, ok
	}
	r1, c1 = r0, c0
	if two {
		// A second address that names no sheet is on the first one's (ODF
		// 1.3 Part 4, 5.8).
		s1, rr, cc, ok := part(second, s0)
		if !ok || s1 != s0 {
			return 0, 0, 0, 0, 0, false
		}
		r1, c1 = rr, cc
	}
	return s0, r0, c0, r1, c1, true
}

// reference returns the value of a reference as [formulaEval.reference]
// does, its place alone when placing is set.
func (p *fparser) reference(s, r0, c0, r1, c1 int) fval {
	if p.placing && r0 >= 0 && c0 >= 0 && r1 >= 0 && c1 >= 0 {
		return fval{rng: &frange{sheet: s}}
	}
	return p.e.reference(s, r0, c0, r1, c1, p.depth)
}

// reference returns the value of a reference: the cell's for one cell,
// else the range.
func (e *formulaEval) reference(s, r0, c0, r1, c1, depth int) fval {
	if r0 < 0 || c0 < 0 || r1 < 0 || c1 < 0 {
		return fval{v: Value{Kind: Error, Text: errRef}}
	}
	if r0 == r1 && c0 == c1 {
		v := e.cellValue(s, r0, c0, depth)
		v.row, v.col = r0+1, c0+1
		return v
	}
	return fval{rng: &frange{sheet: s, rg: Range{FirstRow: min(r0, r1), FirstColumn: min(c0, c1), LastRow: max(r0, r1), LastColumn: max(c0, c1)}}}
}

// call reads the arguments of the function fn, separated by commas or
// OpenFormula's semicolons, and computes it: SUM, AVERAGE, MIN, MAX and
// COUNT over numbers, ranges and booleans, as Calc does, text in a range
// skipped, an error the result.
func (p *fparser) call(fn string) (fval, bool) {
	if fn == "CELL" {
		start := p.pos
		if v, ok := p.cellInfo(); ok {
			return v, true
		}
		p.pos = start
	}
	var args []fval
	if !p.eat(")") {
		for {
			v, ok := p.comparison()
			if !ok {
				return v, false
			}
			args = append(args, v)
			if p.eat(")") {
				break
			}
			if !p.eat(",") && !p.eat(";") {
				return fval{}, false
			}
		}
	}
	switch fn {
	case "SUM", "AVERAGE", "MIN", "MAX", "COUNT":
	case "AND", "OR":
		return p.logical(fn, args)
	default:
		if v, ok := p.scalarFunction(fn, args); ok {
			return v, true
		}
		p.e.unsupported[fn] = true
		if p.given {
			p.e.direct[fn] = true
		}
		return fval{}, false
	}
	var nums []float64
	format := ""
	for _, a := range args {
		if a.rng != nil {
			var errV *Value
			p.e.eachCell(a.rng, p.depth, func(v fval) bool {
				if p.e.whole && v.v.Kind == Bool {
					// Excel passes over the logical values of a reference
					// (ECMA-376 Part 1, 18.17.7, SUM).
					return true
				}
				switch v.v.Kind {
				case Number, Bool:
					nums = append(nums, v.v.Number)
					if format == "" {
						format = v.format
					}
				case Error:
					if fn != "COUNT" {
						e := v.v
						errV = &e
						return false
					}
				case Text, Empty:
				}
				return true
			})
			if errV != nil {
				return fval{v: *errV}, true
			}
			continue
		}
		v := a.v
		if p.e.whole && a.row > 0 && (v.Kind == Text || v.Kind == Bool) {
			// So it does the text and the logical value of a reference to
			// one cell.
			continue
		}
		switch v.Kind {
		case Number, Bool:
			nums = append(nums, v.Number)
			if format == "" {
				format = a.format
			}
		case Error:
			if fn != "COUNT" {
				return fval{v: v}, true
			}
		case Text:
			if fn == "COUNT" {
				continue
			}
			n, err := strconv.ParseFloat(strings.TrimSpace(v.Text), 64)
			if err != nil {
				return fval{v: Value{Kind: Error, Text: errValue}}, true
			}
			nums = append(nums, n)
		case Empty:
		}
	}
	out := fval{v: Value{Kind: Number}, format: format}
	switch fn {
	case "SUM":
		out.v.Number = p.e.sum(nums)
	case "AVERAGE":
		if len(nums) == 0 {
			return fval{v: Value{Kind: Error, Text: errDiv0}}, true
		}
		out.v.Number = p.e.sum(nums) / float64(len(nums))
	case "MIN", "MAX":
		for i, n := range nums {
			if i == 0 || (fn == "MIN") == (n < out.v.Number) {
				out.v.Number = n
			}
		}
	case "COUNT":
		out.v.Number, out.format = float64(len(nums)), ""
	}
	return out, true
}

// logical computes AND or OR of args (ECMA-376 Part 1, 18.17.7, AND and
// OR; ODF 1.3 Part 4, 6.15, AND and OR): a number or a logical value of a
// reference counts, its text and empty cells do not; another value counts
// as a number, text that holds none failing with #VALUE!. The first error
// met is the result, and so is #VALUE! when nothing counts.
//
// # Corpus evidence
//
//   - libreoffice/xlsx: sc/tdf153767.xlsx fills, by the rule AND(A2:H2)
//     over A2:H19, the cells of columns G and H in the rows whose G holds
//     1 and H TRUE: the range moves with each cell, its text is passed
//     over, and F's 0 makes the cells left of G false.
func (p *fparser) logical(fn string, args []fval) (fval, bool) {
	if len(args) == 0 {
		return fval{}, false
	}
	and := fn == "AND"
	out, counted := and, false
	take := func(n float64) {
		counted = true
		if and {
			out = out && n != 0
		} else {
			out = out || n != 0
		}
	}
	for _, a := range args {
		if a.rng != nil {
			var errV *Value
			p.e.eachCell(a.rng, p.depth, func(v fval) bool {
				switch v.v.Kind {
				case Number, Bool:
					take(v.v.Number)
				case Error:
					e := v.v
					errV = &e
					return false
				case Text, Empty:
				}
				return true
			})
			if errV != nil {
				return fval{v: *errV}, true
			}
			continue
		}
		if p.e.whole && a.row > 0 && a.v.Kind == Text {
			// A reference to one cell counts as one to many.
			continue
		}
		switch a.v.Kind {
		case Error:
			return fval{v: a.v}, true
		case Empty:
			continue
		case Number, Text, Bool:
		}
		n, errV := p.e.condition(a.v)
		if errV != nil {
			return fval{v: *errV}, true
		}
		take(n)
	}
	if !counted {
		return fval{v: Value{Kind: Error, Text: errValue}}, true
	}
	if out {
		return fval{v: Value{Kind: Bool, Number: 1}}, true
	}
	return fval{v: Value{Kind: Bool}}, true
}

// eachCell calls fn with the value of each cell of rg holding something,
// row by row, until fn returns false or the read cap is reached. It
// starts at the range's first row: a walk from the sheet's first row for
// each range is quadratic in a column of formulas over short ranges. Once
// ctx is done it reads nothing and records ctx's error in e.err.
func (e *formulaEval) eachCell(rg *frange, depth int, fn func(fval) bool) {
	if rg.sheet < 0 || rg.sheet >= len(e.grids) || e.grids[rg.sheet] == nil {
		fn(fval{v: Value{Kind: Error, Text: errRef}})
		return
	}
	g := e.grids[rg.sheet]
	by := len(e.path) - 1
	for i := sort.SearchInts(g.rowOrder, rg.rg.FirstRow); i < len(g.rowOrder) && g.rowOrder[i] <= rg.rg.LastRow; i++ {
		r := g.rowOrder[i]
		for ci := range g.rows[r].Cells {
			c := &g.rows[r].Cells[ci]
			if !e.live() {
				return
			}
			if c.Column < rg.rg.FirstColumn || c.Column > rg.rg.LastColumn {
				continue
			}
			if e.reads++; e.reads > maxFormulaCells {
				e.refuse()
				return
			}
			v := e.cellValue(rg.sheet, r, c.Column, depth)
			if e.deep != nil {
				if by >= 0 {
					e.path[by].rg, e.path[by].row, e.path[by].col = rg, i, ci
				}
				return
			}
			if !fn(v) {
				return
			}
		}
	}
}

// formulaStepsPerCheck is how many rows and cells the ranges of the
// formulas visit between two checks of the context.
const formulaStepsPerCheck = 4096

// live counts one step of a range's walk and reports whether the
// evaluation goes on: false once a check of ctx found it done.
func (e *formulaEval) live() bool {
	if e.err != nil {
		return false
	}
	if e.steps++; e.steps%formulaStepsPerCheck == 0 {
		e.err = e.ctx.Err()
	}
	return e.err == nil
}

// scalar returns the value of v, a range's first cell standing for it as
// Calc's implicit intersection would not: an error.
func scalar(v fval) Value {
	if v.rng != nil {
		return Value{Kind: Error, Text: errValue}
	}
	return v.v
}

// number converts a value for arithmetic: a number or a boolean as is, the
// empty value as 0, a text holding a number as that number, any other text
// as #VALUE!.
func number(v Value) (float64, *Value) {
	switch v.Kind {
	case Number, Bool:
		return v.Number, nil
	case Empty:
		return 0, nil
	case Text:
		if n, err := strconv.ParseFloat(strings.TrimSpace(v.Text), 64); err == nil {
			return n, nil
		}
		return 0, &Value{Kind: Error, Text: errValue}
	case Error:
	}
	return 0, &v
}

// condition converts a value to the truth of a condition, false for 0. By
// Excel's rules a text counts only when it reads TRUE or FALSE, in any case,
// and a number written as a text is #VALUE!; Calc takes it as the number.
//
// # Corpus evidence
//
//   - poi/xlsx: spreadsheet/FormulaEvalTestData_Copy.xlsx, saved by Excel,
//     caches A for IF("tRue", "A", "B") and #VALUE! for AND("1",1).
func (e *formulaEval) condition(v Value) (float64, *Value) {
	if e.whole && v.Kind == Text {
		switch {
		case strings.EqualFold(v.Text, "TRUE"):
			return 1, nil
		case strings.EqualFold(v.Text, "FALSE"):
			return 0, nil
		}
		return 0, &Value{Kind: Error, Text: errValue}
	}
	return number(v)
}

// arith applies the arithmetic operator op to a and b. The result keeps
// a percent literal's mark and, for a sum or a difference, the first
// operand's number format, and is 0, by Calc's rules, where the operands
// cancel ([approxSum]).
func (e *formulaEval) arith(op byte, a, b fval) fval {
	x, errA := number(scalar(a))
	if errA != nil {
		return fval{v: *errA}
	}
	y, errB := number(scalar(b))
	if errB != nil {
		return fval{v: *errB}
	}
	out := fval{percent: a.percent || b.percent}
	if op == '+' || op == '-' {
		out.format = a.format
		if out.format == "" {
			out.format = b.format
		}
	}
	var r float64
	switch op {
	case '+', '-':
		if op == '-' {
			y = -y
		}
		if r = x + y; !e.whole {
			r = approxSum(x, y)
		}
	case '*':
		r = x * y
	case '/':
		if y == 0 {
			return fval{v: Value{Kind: Error, Text: errDiv0}}
		}
		r = x / y
	case '^':
		r = detmath.Pow(x, y)
	}
	if !numeric.Finite(r) {
		return fval{v: Value{Kind: Error, Text: "#NUM!"}}
	}
	out.v = Value{Kind: Number, Number: r}
	return out
}

// compareValues compares a and b by op as Calc does: numbers by value,
// in the order the function numbers gives them ([cmpFloat] in Calc), texts
// case-insensitively, a number before a text before a boolean, the empty
// value as 0 or "".
//
// # Corpus evidence
//
//   - openxmlsdk/xlsx: v2FxTestFiles/spreadsheet/O12_templates/VendorRatingCriteriaWorkbook_TP10192758.xltx
//     shades none of its subtotals under the rule D40 <> 1, D40 caching
//     the sum 0.99999999999999989.
func compareValues(op string, a, b Value, numbers func(x, y float64) int) fval {
	if a.Kind == Error {
		return fval{v: a}
	}
	if b.Kind == Error {
		return fval{v: b}
	}
	rank := func(v Value) int {
		switch v.Kind {
		case Text:
			return 1
		case Bool:
			return 2
		case Number, Empty, Error:
		}
		return 0
	}
	if a.Kind == Empty && b.Kind == Text {
		a = Value{Kind: Text}
	}
	if b.Kind == Empty && a.Kind == Text {
		b = Value{Kind: Text}
	}
	order := rank(a) - rank(b)
	if order == 0 {
		if rank(a) == 1 {
			order = strings.Compare(strings.ToLower(a.Text), strings.ToLower(b.Text))
		} else {
			order = numbers(a.Number, b.Number)
		}
	}
	var r bool
	switch op {
	case "=":
		r = order == 0
	case "<>":
		r = order != 0
	case "<":
		r = order < 0
	case ">":
		r = order > 0
	case "<=":
		r = order <= 0
	case ">=":
		r = order >= 0
	}
	n := 0.0
	if r {
		n = 1
	}
	return fval{v: Value{Kind: Bool, Number: n}}
}

// compare compares a and b by op, by Calc's rules ([compareValues]) or by
// Excel's: there an empty cell equals FALSE, and two numbers are equal when
// their 15 significant digits are.
//
// # Corpus evidence
//
//   - poi/xlsx: spreadsheet/FormulaEvalTestData_Copy.xlsx, saved by Excel,
//     caches TRUE for FALSE=D7, D7 empty, and FALSE for
//     1.11111111111111=1.1111111111111.
func (e *formulaEval) compare(op string, a, b Value) fval {
	if !e.whole {
		return compareValues(op, a, b, cmpFloat)
	}
	if a.Kind == Empty && b.Kind == Bool {
		a = Value{Kind: Bool}
	}
	if b.Kind == Empty && a.Kind == Bool {
		b = Value{Kind: Bool}
	}
	return compareValues(op, a, b, func(x, y float64) int { return cmp.Compare(excelDigits(x), excelDigits(y)) })
}

// excelDigits returns x to the 15 significant digits Excel holds a number in.
func excelDigits(x float64) float64 {
	if d, err := strconv.ParseFloat(strconv.FormatFloat(x, 'g', 15, 64), 64); err == nil {
		return d
	}
	return x
}

// excelRound rounds x to a multiple of 1/f, a half away from zero, as Excel's
// ROUND does: x counts in the 15 significant digits Excel holds a number in
// (ECMA-376 Part 1, 18.17.7, ROUND), so that 2.675, whose nearest double is
// lower, rounds to 2.68. x is its own result where the product passes what a
// number holds.
//
// # Corpus evidence
//
//   - poi/xlsx: spreadsheet/56315.xlsx, saved by Excel, caches 0.1 for
//     ROUND(A1,1), A1 caching 4.9999999999999975E-2.
func excelRound(x, f float64) float64 {
	n := float64(x * f)
	if !numeric.Finite(n) || f == 0 {
		return x
	}
	return math.Round(excelDigits(n)) / f
}

// calcRound rounds x to places decimals, a half away from zero, as Calc's ROUND
// does (rtl::math::round): the scaled number loses its binary error before it
// is cut, so that 1.005, whose nearest double is lower, rounds to 1.01. A
// number of 2^52 or more has no decimals to round.
//
// # Corpus evidence
//
//   - probe, ods: LibreOffice 26.8.4.1 computes 1.01 for =ROUND(1.005;2),
//     -1.01 for =ROUND(-1.005;2) and 0 for =ROUND(2.5;-400).
//   - probe, ods: LibreOffice 26.8.3.1 computes 101 for =ROUND(1.005*100;0), a
//     product just under 100.5.
func calcRound(x, places float64) float64 {
	if places >= 0 && x == math.Trunc(x) {
		return x
	}
	p := detmath.Pow(10, math.Abs(places))
	n := float64(math.Abs(x) * p)
	if places < 0 {
		n = math.Abs(x) / p
	}
	if !numeric.Finite(n) {
		return x
	}
	r := n
	if n < 1<<52 {
		r = approxFloor(n + 0.5)
	}
	switch {
	case r == 0:
		return 0
	case places < 0:
		r = float64(r * p)
	default:
		r /= p
	}
	return math.Copysign(r, x)
}

// approxFloor returns the floor of x rounded to 15 significant digits, and of x
// itself where its fraction takes 11 bits or fewer, as every one does past 2^41
// (rtl::math::approxFloor).
//
// # Corpus evidence
//
//   - probe, ods: LibreOffice 26.8.4.1 computes 1999 for =INT(19.99*100), a
//     product just under it, and 0 for =MOD(0.3;0.1).
//   - probe, ods: LibreOffice 26.8.3.1 computes 2199023255551 for
//     =INT(2199023255551.9995).
func approxFloor(x float64) float64 {
	if n := float64(x * (1 << 11)); n == math.Trunc(n) {
		return math.Floor(x)
	}
	return math.Floor(excelDigits(x))
}

// approxSum returns x + y, and 0 where the two cancel but for their last few
// bits (rtl::math::approxAdd, approxSub).
//
// # Corpus evidence
//
//   - probe, ods: LibreOffice 26.8.4.1 computes 0 for =0.1+0.2-0.3, and 1 for
//     =123456789012345-123456789012344.
func approxSum(x, y float64) float64 {
	if approxEqual(x, -y) {
		return 0
	}
	return x + y
}

// sum returns the sum of nums. By Calc's rules it carries what each addition
// loses, and the last number but the zeros may cancel the others ([approxSum]):
// a column that balances sums to 0 (KahanSum).
//
// # Corpus evidence
//
//   - probe, ods: LibreOffice 26.8.3.1 computes 0 for =SUM(0.1;0.2;-0.3;0).
func (e *formulaEval) sum(nums []float64) float64 {
	total, lost, last := 0.0, 0.0, 0.0
	for _, n := range nums {
		if e.whole {
			total += n
			continue
		}
		if n == 0 {
			continue
		}
		t := total + last
		if math.Abs(total) >= math.Abs(last) {
			lost += (total - t) + last
		} else {
			lost += (last - t) + total
		}
		total, last = t, n
	}
	if numeric.Finite(lost) {
		total += lost
	}
	return approxSum(total, last)
}

// textOfValue returns the text a value concatenates as: a number in
// Calc's standard format, a boolean as TRUE or FALSE.
func textOfValue(v Value) string {
	switch v.Kind {
	case Number:
		// Adding 0 drops the sign of a negative zero.
		return strconv.FormatFloat(v.Number+0, 'g', 15, 64)
	case Bool:
		if v.Number != 0 {
			return "TRUE"
		}
		return "FALSE"
	case Text, Error, Empty:
	}
	return v.Text
}

// percentFormat is the format Calc gives a formula's result that a percent
// literal took part in.
//
// # Corpus evidence
//
//   - probe, xlsx: in LibreOffice 26.8.2.2, a workbook cell =-A1+10%
//     without a result, A1 holding 2, prints -190.00%.
const percentFormat = "0.00%"

// applyFormulas returns doc with the cells whose formula Calc computes as
// it loads the file holding the results computed here: the cells the
// evaluator does not compute keep their stored value, with a warning
// naming the functions it left out. A result in a General cell takes the
// format a percent literal or its first reference gives it. doc is not
// changed. ctx's error, checked every [formulaStepsPerCheck] formula
// cells and range steps, stops it.
//
// # Corpus evidence
//
//   - probe, xlsx: in LibreOffice 26.8.2.2, a workbook's uncached =A1+2,
//     =SUM(A1:A3), =AVERAGE(A1:A3), =MAX(A1:A3)-MIN(A1:A3), =COUNT(A1:A3),
//     =A1/0, =A1>1, ="x"&A1 print 4, 9, 3, 2, 3, #DIV/0!, TRUE and x2
//     over 2, 3, 4, and a cached =A1+2 saved as 5 prints 5.
//   - probe, ods: in LibreOffice 26.8.2.2, a cell =[.A1]+2 saved as 5
//     prints 4, whatever program wrote the file.
func (b *builder) applyFormulas(doc *Document) (*Document, error) {
	any := doc.KeptFormulas > 0
	for _, sh := range doc.Sheets {
		if sh == nil {
			continue
		}
		for _, r := range sh.Rows {
			for _, c := range r.Cells {
				any = any || c.Formula != ""
			}
		}
	}
	if !any {
		return doc, nil
	}
	e := newFormulaEval(b.ctx, doc)
	e.whole, e.fileName = doc.Recalculated, b.opts.SourceFileName
	if !doc.ExcelRules || e.whole {
		e.now, e.locale = b.opts.PrintDate, b.opts.Locale
	}
	out := *doc
	out.Sheets = append([]*Sheet(nil), doc.Sheets...)
	// What reads the cells next finds their results.
	out.computed = true
	if e.whole {
		out.Recalculated, out.FormulaOffsets, out.KeptFormulas = false, nil, 0
	}
	left, missing := doc.KeptFormulas, 0
	for s, sh := range doc.Sheets {
		if sh == nil {
			continue
		}
		var rows []Row
		for ri, row := range sh.Rows {
			changed := false
			for ci := range row.Cells {
				c := &row.Cells[ci]
				if c.Formula == "" {
					continue
				}
				if !e.live() {
					return nil, e.err
				}
				res, ok := e.compute([3]int{s, row.Index, c.Column})
				if e.err != nil {
					return nil, e.err
				}
				if !ok {
					if left++; c.NoResult {
						missing++
					}
					if !e.whole {
						continue
					}
				}
				if !changed {
					if rows == nil {
						rows = append([]Row(nil), sh.Rows...)
					}
					rows[ri].Cells = append([]Cell(nil), row.Cells...)
					changed = true
				}
				nc := &rows[ri].Cells[ci]
				if e.whole {
					// The format of a cell stays as Excel keeps it.
					if nc.Formula = ""; ok {
						nc.Value, nc.Runs, nc.EmptyText = res.v, nil, false
						if res.v.Kind == Text && res.v.Text == "" {
							nc.Value, nc.EmptyText = Value{}, true
						}
					}
					continue
				}
				nc.Value, nc.Runs = res.v, nil
				st := e.grids[s].baseStyle(row.Index, c.Column, c)
				if code := strings.TrimSpace(st.Format); res.v.Kind == Number && (code == "" || strings.EqualFold(code, "General")) {
					format := res.format
					if res.percent {
						format = percentFormat
					}
					if format != "" && !strings.EqualFold(format, "General") {
						ns := *st
						ns.Format = format
						nc.Style = &ns
					}
				}
			}
		}
		if rows != nil {
			ns := *sh
			ns.Rows = rows
			out.Sheets[s] = &ns
		}
	}
	if left > 0 {
		b.warn(warn.ContentUnsupported, warn.Approximated, e.leftMessage(left, missing))
	}
	return &out, nil
}

// leftMessage says that left formulas are not computed, missing of them
// without a result in the file, and why.
func (e *formulaEval) leftMessage(left, missing int) string {
	var msg string
	switch missing {
	case 0:
		msg = fmt.Sprintf("%d formulas are not computed and print their stored results", left)
	case left:
		msg = fmt.Sprintf("%d formulas are not computed and print nothing, as the file stores no result for them", left)
	default:
		msg = fmt.Sprintf("%d formulas are not computed: %d print their stored results, and %d print nothing, as the file stores no result for them", left, left-missing, missing)
	}
	why := make([]string, 0, len(e.unsupported))
	for n := range e.unsupported {
		why = append(why, n)
	}
	sort.Strings(why)
	if e.circular > 0 {
		why = append(why, "circular references")
	}
	if e.exhausted() {
		why = append(why, fmt.Sprintf("more than %d cells read", maxFormulaCells))
	}
	if len(why) > 0 {
		msg += " (" + strings.Join(why, ", ") + ")"
	}
	return msg
}

// volatile returns what Calc's NOW() and TODAY() give as it loads a file,
// which it computes again whatever result the file holds: the moment the
// document prints, a serial number of days since 1899-12-30 with the
// time of day as its fraction, NOW() in the locale's date and time
// format and TODAY() in its date format when the cell sets none; false
// with arguments or without a print date.
//
// # Corpus evidence
//
//   - libreoffice/ods: sc/tdf126116.fods prints the year of its =TODAY(),
//     saved in 2021, as the year its reference was printed;
//     sc/cachedValue.ods prints its =NOW() and a reference to it as
//     MM/DD/YY HH:MM AM/PM at the moment of printing.
func (e *formulaEval) volatile(fn string, args int) (fval, bool) {
	if args != 0 || e.now.IsZero() {
		return fval{}, false
	}
	loc := e.locale
	if numfmt.IsDefault(loc) {
		loc = models.LocaleEnUS
	}
	y, m, d := e.now.Date()
	days := float64(time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Sub(nullDate) / (24 * time.Hour))
	if fn == "TODAY" {
		return fval{v: Value{Kind: Number, Number: days}, format: numfmt.Code(loc, numfmt.CodeDateDDMMYY)}, true
	}
	h, mi, sec := e.now.Clock()
	return fval{v: Value{Kind: Number, Number: days + float64(h*3600+mi*60+sec)/86400}, format: numfmt.Code(loc, numfmt.CodeDateTime)}, true
}

// scalarFunction computes the functions of scalar arguments the
// evaluator knows besides the aggregates: ROW and COLUMN of the cell or of
// a reference, ABS, INT, MOD, ROUND, ISEVEN, ISODD, IF, NOT,
// HOUR, MINUTE, SECOND and SWITCH, as Calc defines them; false for
// another function or a wrong count of arguments.
//
// ROW and COLUMN of a reference read its first cell's position, a
// one-cell reference's included (ECMA-376 Part 1, 18.17.7, ROW and
// COLUMN).
//
// # Corpus evidence
//
//   - libreoffice/ods: sc/tdf130583.ods, SWITCH matches the number 1
//     with the text "1".
//   - poi/xlsx: NewStyleConditionalFormattings.xlsx fills the cells of the
//     odd rows of T2:T17 in purple by the rule MOD(ROW($T2),2)=1.
func (p *fparser) scalarFunction(fn string, args []fval) (fval, bool) {
	for _, a := range args {
		if a.rng != nil && fn != "ROW" && fn != "COLUMN" {
			// A range as a scalar argument reads as an array.
			return fval{}, false
		}
	}
	num := func(i int) (float64, *Value) {
		if i >= len(args) {
			return 0, nil
		}
		return number(scalar(args[i]))
	}
	val := func(x float64) (fval, bool) {
		if !numeric.Finite(x) {
			return fval{v: Value{Kind: Error, Text: "#NUM!"}}, true
		}
		return fval{v: Value{Kind: Number, Number: x}}, true
	}
	boolean := func(b bool) (fval, bool) {
		if b {
			return fval{v: Value{Kind: Bool, Number: 1}}, true
		}
		return fval{v: Value{Kind: Bool}}, true
	}
	switch fn {
	case "NOW", "TODAY":
		return p.e.volatile(fn, len(args))
	case "ROW", "COLUMN":
		if len(args) > 1 {
			return fval{}, false
		}
		r, c := p.row, p.col
		if len(args) == 1 {
			switch a := args[0]; {
			case a.rng != nil:
				r, c = a.rng.rg.FirstRow, a.rng.rg.FirstColumn
			case a.row > 0 && a.col > 0:
				r, c = a.row-1, a.col-1
			default:
				// No reference: no position to read.
				return fval{}, false
			}
		}
		if r < 0 || c < 0 {
			return fval{}, false
		}
		if fn == "ROW" {
			return val(float64(r + 1))
		}
		return val(float64(c + 1))
	case "ABS", "INT", "ISEVEN", "ISODD":
		if len(args) != 1 {
			return fval{}, false
		}
		x, err := num(0)
		if err != nil {
			return fval{v: *err}, true
		}
		switch fn {
		case "ABS":
			return val(math.Abs(x))
		case "INT":
			if !p.e.whole {
				return val(approxFloor(x))
			}
			return val(math.Floor(x))
		case "ISEVEN":
			return boolean(math.Mod(math.Trunc(x), 2) == 0)
		}
		return boolean(math.Mod(math.Trunc(x), 2) != 0)
	case "MOD", "ROUND":
		if len(args) != 2 {
			return fval{}, false
		}
		x, err := num(0)
		if err != nil {
			return fval{v: *err}, true
		}
		y, err := num(1)
		if err != nil {
			return fval{v: *err}, true
		}
		if fn == "MOD" {
			if y == 0 {
				return fval{v: Value{Kind: Error, Text: errDiv0}}, true
			}
			if !p.e.whole {
				return val(approxSum(x, -float64(y*approxFloor(x/y))))
			}
			return val(x - float64(y*math.Floor(x/y)))
		}
		if !p.e.whole {
			return val(calcRound(x, math.Trunc(y)))
		}
		return val(excelRound(x, detmath.Pow(10, math.Trunc(y))))
	case "HOUR", "MINUTE", "SECOND":
		// The time of day, rounded to the second first, as Calc's
		// time functions read a serial (ScInterpreter::ScGetHour).
		if len(args) != 1 {
			return fval{}, false
		}
		x, err := num(0)
		if err != nil {
			return fval{v: *err}, true
		}
		secs := math.Round((x - math.Floor(x)) * 86400)
		switch fn {
		case "HOUR":
			return val(math.Mod(math.Floor(secs/3600), 24))
		case "MINUTE":
			return val(math.Mod(math.Floor(secs/60), 60))
		}
		return val(math.Mod(secs, 60))
	case "DAY", "MONTH", "YEAR", "WEEKDAY":
		return p.dateFunction(fn, args)
	case "SWITCH":
		// SWITCH(expression; value1; result1; ...; default): the result
		// of the first value equal to the expression, else the default,
		// else #N/A.
		if len(args) < 3 {
			return fval{}, false
		}
		e := scalar(args[0])
		for i := 1; i+1 < len(args); i += 2 {
			x := scalar(args[i])
			// A number and a text compare as texts, as Calc's SWITCH
			// matches 1 with "1"; Excel's does not.
			if !p.e.whole && (e.Kind == Text) != (x.Kind == Text) && e.Kind != Error && x.Kind != Error {
				if strings.EqualFold(textOfValue(e), textOfValue(x)) {
					return args[i+1], true
				}
				continue
			}
			if c := p.e.compare("=", e, x); c.v.Kind == Bool && c.v.Number != 0 {
				return args[i+1], true
			}
		}
		if len(args)%2 == 0 {
			return args[len(args)-1], true
		}
		return fval{v: Value{Kind: Error, Text: "#N/A"}}, true
	case "NOT":
		if len(args) != 1 {
			return fval{}, false
		}
		x, err := p.e.condition(scalar(args[0]))
		if err != nil {
			return fval{v: *err}, true
		}
		return boolean(x == 0)
	case "IF":
		if len(args) < 1 || len(args) > 3 {
			return fval{}, false
		}
		x, err := p.e.condition(scalar(args[0]))
		if err != nil {
			return fval{v: *err}, true
		}
		switch {
		case x != 0 && len(args) >= 2:
			return args[1], true
		case x != 0:
			return boolean(true)
		case len(args) == 3:
			return args[2], true
		}
		return boolean(false)
	}
	return fval{}, false
}

// dateFunction computes DAY, MONTH, YEAR and WEEKDAY of a serial number
// (ECMA-376 Part 1, 18.17.7, DAY, MONTH, WEEKDAY and YEAR; OpenFormula's
// functions of the same names): its date, the time of day left out,
// counted from Calc's null date or under Excel's rules from January 0,
// 1900. WEEKDAY's second argument numbers the days from Sunday (1, the
// default, and 17), from Monday (2 and 11, 3 from 0) or from Tuesday to
// Saturday (12 to 16). Under Excel's rules a negative serial number, or
// one past [maxSerialDay], is #NUM!, as is a type of weekday that names
// none. A date given as text is not computed.
func (p *fparser) dateFunction(fn string, args []fval) (fval, bool) {
	if len(args) < 1 || len(args) > 2 || (len(args) == 2 && fn != "WEEKDAY") {
		return fval{}, false
	}
	if scalar(args[0]).Kind == Text {
		// A date written as text reads in the locale's date formats,
		// which the evaluator does not parse: the cell keeps its result.
		return fval{}, false
	}
	x, err := number(scalar(args[0]))
	if err != nil {
		return fval{v: *err}, true
	}
	excel := p.e.doc.ExcelRules
	bad := fval{v: Value{Kind: Error, Text: "#NUM!"}}
	if excel && (x < 0 || x >= maxSerialDay+1) {
		return bad, true
	}
	y, m, d, wd, ok := numfmt.CalendarDay(x, excel)
	if !ok {
		return bad, true
	}
	var n int
	switch fn {
	case "DAY":
		n = d
	case "MONTH":
		n = int(m)
	case "YEAR":
		n = y
	default:
		kind := 1.0
		if len(args) == 2 {
			k, err := number(scalar(args[1]))
			if err != nil {
				return fval{v: *err}, true
			}
			kind = math.Trunc(k)
		}
		first, from := time.Sunday, 1
		switch kind {
		case 1, 17:
		case 2, 11:
			first = time.Monday
		case 3:
			first, from = time.Monday, 0
		case 12, 13, 14, 15, 16:
			first = time.Weekday(kind - 10) // fits int: 2 to 6
		default:
			return bad, true
		}
		n = (int(wd)-int(first)+7)%7 + from
	}
	return fval{v: Value{Kind: Number, Number: float64(n)}}, true
}
