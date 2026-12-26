package sheet

import (
	"context"
	"math"
	"math/rand/v2"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// formulaDoc returns a document of two sheets: S holds 2, 3, 4 in A1:A3,
// "x" in B1 and a date-formatted 45000 in C1; T holds 10 in A1.
func formulaDoc(formulas ...string) *Document {
	s := &Sheet{Name: "S", Rows: []Row{
		{Index: 0, Cells: []Cell{numCell(0, 2, nil), textCell(1, "x", nil), numCell(2, 45000, &Style{Format: "YYYY-MM-DD"})}},
		{Index: 1, Cells: []Cell{numCell(0, 3, nil)}},
		{Index: 2, Cells: []Cell{numCell(0, 4, nil)}},
	}}
	row := Row{Index: 5}
	for i, f := range formulas {
		row.Cells = append(row.Cells, Cell{Column: i, Formula: f, Value: Value{Kind: Number, Number: -1}})
	}
	s.Rows = append(s.Rows, row)
	t := &Sheet{Name: "T", Rows: []Row{{Index: 0, Cells: []Cell{numCell(0, 10, nil)}}}}
	doc := newDoc(s)
	doc.Sheets = append(doc.Sheets, t)
	return doc
}

func TestApplyFormulas(t *testing.T) {
	num := func(n float64) Value { return Value{Kind: Number, Number: n} }
	tests := []struct {
		formula string
		want    Value
		format  string
	}{
		{"A1+2", num(4), ""},
		{"=SUM(A1:A3)", num(9), ""},
		{"of:=SUM([.A1:.A3];[.A1])", num(11), ""},
		{"AVERAGE(A1:A3)", num(3), ""},
		{"MAX(A1:A3)-MIN(A1:A3)", num(2), ""},
		{"COUNT(A1:B3)", num(3), ""},
		{"A1/0", Value{Kind: Error, Text: "#DIV/0!"}, ""},
		{"A1>1", Value{Kind: Bool, Number: 1}, ""},
		{`"x"&A1`, Value{Kind: Text, Text: "x2"}, ""},
		{"2^3*(1+1)", num(16), ""},
		{"-A1+10%", num(-1.9), percentFormat},
		{"B1+1", Value{Kind: Error, Text: "#VALUE!"}, ""},
		{"A9+1", num(1), ""},
		{"T!A1*2", num(20), ""},
		{"[$T.A1]+[.A1]", num(12), ""},
		{"C1+1", num(45001), "YYYY-MM-DD"},
		{"F6+1", num(3), ""},
		{"VLOOKUP(1,A1:A3,1)", num(-1), ""},
		{"HOUR(0.5208333)+MINUTE(0.5208333)/100", num(12.3), ""},
		{`of:=COM.MICROSOFT.SWITCH([.A1];1;"one";2;"two";"other")`, Value{Kind: Text, Text: "two"}, ""},
		{`COM.MICROSOFT.SWITCH(A1,"2","text two","other")`, Value{Kind: Text, Text: "text two"}, ""},
		// A second address without a sheet is on the first one's, not on
		// the formula's: T holds 10 in A1 and nothing below, S holds 2 and 3.
		{"of:=SUM([$T.A1:.A2])", num(10), ""},
		{"A1+", num(-1), ""},
		// AND and OR read the numbers of a range and pass its text over.
		{"AND(A1:B3)", Value{Kind: Bool, Number: 1}, ""},
		{"AND(A1:A3,0)", Value{Kind: Bool}, ""},
		{"OR(B1:B3)", Value{Kind: Error, Text: "#VALUE!"}, ""},
		// ROW and COLUMN read the position of a one-cell reference.
		{"ROW($T2)*100+COLUMN(C$1)", num(203), ""},
		// Numbers that differ in their last bits compare equal.
		{"0.1+0.2=0.3", Value{Kind: Bool, Number: 1}, ""},
		{"0.1+0.2<>0.3", Value{Kind: Bool}, ""},
	}
	var formulas []string
	for _, tt := range tests {
		formulas = append(formulas, tt.formula)
	}
	// Q6 refers to the "A1+2" of A6.
	formulas[16] = "A6-1"
	tests[16].want = num(3)
	doc := formulaDoc(formulas...)
	b := newBuilder(context.Background(), doc, nil, office.Options{})
	out := b.formulasOf(t, doc)
	row := out.Sheets[0].Rows[3]
	for i, tt := range tests {
		c := row.Cells[i]
		if c.Value != tt.want {
			t.Errorf("%s = %+v, want %+v", formulas[i], c.Value, tt.want)
		}
		format := ""
		if c.Style != nil {
			format = c.Style.Format
		}
		if format != tt.format {
			t.Errorf("%s format %q, want %q", formulas[i], format, tt.format)
		}
	}
	if doc.Sheets[0].Rows[3].Cells[0].Value != num(-1) {
		t.Error("the document changed")
	}
	if len(b.warnings) != 1 || b.warnings[0].Code != warn.ContentUnsupported {
		t.Errorf("warnings %+v", b.warnings)
	}
}

// TestFormula_DateFunctions computes DAY, MONTH, YEAR and WEEKDAY of a
// serial number under Calc's and Excel's rules: 45000 is Wednesday,
// March 15, 2023 under both, 60 is Excel's February 29, 1900 and Calc's
// February 28, and a negative number is #NUM! under Excel's rules alone.
func TestFormula_DateFunctions(t *testing.T) {
	num := func(n float64) Value { return Value{Kind: Number, Number: n} }
	bad := Value{Kind: Error, Text: "#NUM!"}
	tests := []struct {
		formula     string
		calc, excel Value
	}{
		{"DAY(C1)+MONTH(C1)*100+YEAR(C1)*10000", num(20230315), num(20230315)},
		{"WEEKDAY(45000.75)", num(4), num(4)},
		{"WEEKDAY(45000,2)", num(3), num(3)},
		{"WEEKDAY(45000,3)", num(2), num(2)},
		{"WEEKDAY(45000,11)", num(3), num(3)},
		{"WEEKDAY(45000,12)", num(2), num(2)},
		{"WEEKDAY(45000,16)", num(5), num(5)},
		{"WEEKDAY(45000,17)", num(4), num(4)},
		{"WEEKDAY(45000,9)", bad, bad},
		{"MONTH(60)*100+DAY(60)", num(228), num(229)},
		{"DAY(-1)", num(29), bad},
	}
	for _, excel := range []bool{false, true} {
		doc := formulaDoc()
		doc.ExcelRules = excel
		e := newFormulaEval(t.Context(), doc)
		// A date written as text is not computed: its cell keeps the
		// result it stores.
		if v, ok := e.evalAt(`MONTH("2003-01-01")`, 0, 5, 0, 0, 0); ok {
			t.Errorf("excel %v: a date as text computes %+v", excel, v.v)
		}
		for _, tt := range tests {
			want := tt.calc
			if excel {
				want = tt.excel
			}
			if v, ok := e.evalAt(tt.formula, 0, 5, 0, 0, 0); !ok || v.v != want {
				t.Errorf("excel %v: %s = %+v (%v), want %+v", excel, tt.formula, v.v, ok, want)
			}
		}
	}
}

// TestApplyFormulas_BinaryError locks the results whose exact decimal a double
// misses: Calc's functions absorb the error.
//
// # Corpus evidence
//
//   - probe, ods: LibreOffice 26.8.4.1 computes the same results.
func TestApplyFormulas_BinaryError(t *testing.T) {
	tests := []struct {
		formula string
		want    float64
	}{
		{"ROUND(1.005,2)", 1.01},
		{"ROUND(-1.005,2)", -1.01},
		{"ROUND(2.9*5/100,2)", 0.15},
		{"ROUND(253*0.075,2)", 18.98},
		{"ROUND(-2.5,0)", -3},
		{"ROUND(1.005*100,0)", 101},
		{"ROUND(-1.005*100,0)", -101},
		{"ROUND(1234.5,-3)", 1000},
		{"ROUND(2.5,400)", 2.5},
		{"ROUND(2.5,-400)", 0},
		{"ROUND(1234567890123.4565,3)", 1234567890123.457},
		{"INT(19.99*100)", 1999},
		{"INT(-0.3/0.1)", -3},
		{"INT(1234567890123456)", 1234567890123456},
		{"INT(2199023255551.9995)", 2199023255551},
		{"MOD(0.3,0.1)", 0},
		{"MOD(5.5,-1.1)", 0},
		{"MOD(-7,3)", 2},
		{"0.1+0.2-0.3", 0},
		{"-0.1-0.2+0.3", 0},
		{"0.75-0.5", 0.25},
		{"123456789012345-123456789012344", 1},
		{"SUM(0.1,0.2,-0.3)", 0},
		{"SUM(0.1,0.2,-0.3,0)", 0},
		{"SUM(0,0)", 0},
		{"AVERAGE(0.1,0.2,-0.3)", 0},
		{"AVERAGE(0.1,0.2,-0.3,0)", 0},
	}
	formulas := make([]string, len(tests))
	for i, tt := range tests {
		formulas[i] = tt.formula
	}
	doc := formulaDoc(formulas...)
	out := newBuilder(context.Background(), doc, nil, office.Options{}).formulasOf(t, doc)
	for i, c := range out.Sheets[0].Rows[3].Cells {
		if want := (Value{Kind: Number, Number: tests[i].want}); c.Value != want {
			t.Errorf("%s: got %+v, want %+v", tests[i].formula, c.Value, want)
		}
	}
}

// TestApplyFormulas_LongSum checks a column of 10,000 amounts whose total is 0:
// the error of each addition does not add up.
func TestApplyFormulas_LongSum(t *testing.T) {
	doc := formulaDoc("SUM(T!A1:A10001)")
	rows := make([]Row, 10_001)
	for i := range rows {
		rows[i] = Row{Index: i, Cells: []Cell{numCell(0, 0.1, nil)}}
	}
	rows[10_000].Cells[0].Value.Number = -1000
	doc.Sheets[1].Rows = rows
	out := newBuilder(context.Background(), doc, nil, office.Options{}).formulasOf(t, doc)
	if got := out.Sheets[0].Rows[3].Cells[0].Value; got != (Value{Kind: Number}) {
		t.Errorf("got %+v, want 0", got)
	}
}

func TestApproxEqual(t *testing.T) {
	tests := []struct {
		a, b float64
		want bool
	}{
		{0.1 + 0.2, 0.3, true},
		{1, 0.99999999999999989, true},
		{1.1, 1.1000000000000045, true},
		{9.1, 9.100000000000037, false},
		{1, 1.0000000000001, false},
		{0, 1e-300, false},
		{123456789012345, 123456789012344, false},
		{math.Inf(1), 1, false},
		{math.NaN(), math.NaN(), false},
	}
	for _, tt := range tests {
		if got := approxEqual(tt.a, tt.b); got != tt.want {
			t.Errorf("approxEqual(%v, %v) = %v, want %v", tt.a, tt.b, got, tt.want)
		}
	}
}

func TestApplyFormulas_Cycle(t *testing.T) {
	doc := formulaDoc("B6+1", "A6+1")
	out := newBuilder(context.Background(), doc, nil, office.Options{}).formulasOf(t, doc)
	for _, c := range out.Sheets[0].Rows[3].Cells {
		if c.Value.Kind == Number && c.Value.Number > 10 {
			t.Errorf("a cycle computed %+v", c.Value)
		}
	}
}

// TestApplyFormulas_Recalculated locks what a workbook computed again shows:
// results by Excel's rules, in the cells' own formats, and the cached one
// where the evaluator would answer in part.
func TestApplyFormulas_Recalculated(t *testing.T) {
	num := func(n float64) Value { return Value{Kind: Number, Number: n} }
	text := func(s string) Value { return Value{Kind: Text, Text: s} }
	tests := []struct {
		formula string
		want    Value
	}{
		{"A1*A2", num(6)},
		{"C1+1", num(45001)},
		{"A9", num(0)},
		{"ROUND(2.675,2)", num(2.68)},
		{"ROUND(1.005,2)", num(1.01)},
		{"ROUND(-150,-2)", num(-200)},
		{"ROUND(2.5,400)", num(2.5)},
		{"SUM(A1,B1)", num(2)},
		{"SUM(A1:B3)", num(9)},
		{"AND(A1,B1)", Value{Kind: Bool, Number: 1}},
		{`B1&""`, text("x")},
		{`"x"&(0*-1)`, text("x0")},
		// A condition given as a text reads TRUE or FALSE alone.
		{`IF("tRue","y","n")`, text("y")},
		{`NOT("false")`, Value{Kind: Bool, Number: 1}},
		{`IF("1","y","n")`, Value{Kind: Error, Text: errValue}},
		{`AND("1",1)`, Value{Kind: Error, Text: errValue}},
		// An empty cell equals FALSE, and numbers compare on 15 digits.
		{"FALSE=A9", Value{Kind: Bool, Number: 1}},
		{"1.11111111111111=1.1111111111111", Value{Kind: Bool}},
		{"0.1+0.2=0.3", Value{Kind: Bool, Number: 1}},
		{`SWITCH(1,"1","text",1,"number")`, text("number")},
		{"TODAY()", num(46370)},
		// A range that stands for one value asks for an array.
		{"A1:A3*2", num(-1)},
		{"SUM(A1:A3*2)", num(-1)},
		{"VLOOKUP(1,A1:A3,1)", num(-1)},
	}
	for _, tc := range tests {
		doc := formulaDoc(tc.formula)
		doc.ExcelRules, doc.Recalculated = true, true
		b := newBuilder(context.Background(), doc, nil, office.Options{PrintDate: time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)})
		c := b.formulasOf(t, doc).Sheets[0].Rows[3].Cells[0]
		if c.Value != tc.want {
			t.Errorf("%s = %+v, want %+v", tc.formula, c.Value, tc.want)
		}
		if c.Style != nil || c.Formula != "" {
			t.Errorf("%s: style %+v, formula %q, want the cell's own format and its result", tc.formula, c.Style, c.Formula)
		}
	}
}

// chainRules are the ways a book's formulas are computed: by Calc's rules, by
// Excel's for the cells saved without a result, and by Excel's for all.
var chainRules = map[string]func(*Document){
	"calc":         func(*Document) {},
	"excel":        func(d *Document) { d.ExcelRules = true },
	"recalculated": func(d *Document) { d.ExcelRules, d.Recalculated = true, true },
}

// formulaColumn returns a sheet of n rows whose cells of column A hold the
// formulas formula gives their rows, and the stored result -1.
func formulaColumn(name string, n int, formula func(r int) string) *Sheet {
	sh := &Sheet{Name: name}
	for r := range n {
		sh.Rows = append(sh.Rows, Row{Index: r, Cells: []Cell{{Column: 0, Formula: formula(r), Value: Value{Kind: Number, Number: -1}}}})
	}
	return sh
}

// TestApplyFormulas_LongChains locks the results of formulas that reach one
// another past [maxFormulaDepth], in every order of the sheet and across
// sheets.
func TestApplyFormulas_LongChains(t *testing.T) {
	t.Parallel()
	const n = 20_000
	sum := Cell{Column: 1, Formula: "SUM(A1:A" + strconv.Itoa(n) + ")"}
	down := func(name string) *Sheet {
		return formulaColumn(name, n, func(r int) string {
			if r == 0 {
				return "1"
			}
			return "A" + strconv.Itoa(r) + "+1"
		})
	}
	first := func(sh *Sheet, c Cell) *Sheet {
		sh.Rows[0].Cells = append(sh.Rows[0].Cells, c)
		return sh
	}
	last := Cell{Column: 1, Formula: "A" + strconv.Itoa(n)}
	books := map[string]struct {
		sheets func() []*Sheet
		want   float64
	}{
		"down, its end first": {func() []*Sheet { return []*Sheet{first(down("S"), last)} }, n},
		"down, its sum first": {func() []*Sheet { return []*Sheet{first(down("S"), sum)} }, n * (n + 1) / 2},
		"up": {func() []*Sheet {
			return []*Sheet{first(formulaColumn("S", n, func(r int) string {
				if r == n-1 {
					return "1"
				}
				return "(((A" + strconv.Itoa(r+2) + ")))+1"
			}), sum)}
		}, n * (n + 1) / 2},
		"across sheets": {func() []*Sheet {
			step := func(other string, up int) func(int) string {
				return func(r int) string {
					if r+up == n {
						return "1"
					}
					return other + "!A" + strconv.Itoa(r+1+up) + "+1"
				}
			}
			return []*Sheet{first(formulaColumn("S", n, step("T", 0)), Cell{Column: 1, Formula: "A1"}), formulaColumn("T", n, step("S", 1))}
		}, 2 * n},
		"through ranges": {func() []*Sheet {
			return []*Sheet{first(formulaColumn("S", n, func(r int) string {
				if r == n-1 {
					return "1"
				}
				return "MAX(A" + strconv.Itoa(r+2) + ":A" + strconv.Itoa(min(r+5, n)) + ")+1"
			}), Cell{Column: 1, Formula: "A1"})}
		}, n},
	}
	for name, book := range books {
		for rules, set := range chainRules {
			sheets := book.sheets()
			doc := newDoc(sheets[0])
			doc.Sheets = sheets
			set(doc)
			b := newBuilder(context.Background(), doc, nil, office.Options{})
			if got := b.formulasOf(t, doc).Sheets[0].Rows[0].Cells[1].Value; got.Number != book.want {
				t.Errorf("%s, %s: %+v, want %v", name, rules, got, book.want)
			}
			if len(b.warnings) != 0 {
				t.Errorf("%s, %s: warnings %+v", name, rules, b.warnings)
			}
		}
	}
}

// TestApplyFormulas_ChainsInARange locks the cost of a range each cell of
// which begins a chain past [maxFormulaDepth]: its cells are read a few times,
// not once for each chain.
func TestApplyFormulas_ChainsInARange(t *testing.T) {
	t.Parallel()
	const rows, columns = 2_000, 100
	sh := &Sheet{Name: "S", Rows: []Row{{Index: 0, Cells: []Cell{{Column: 0, Formula: "SUM(A2:A" + strconv.Itoa(rows+1) + ")"}}}}}
	for r := 1; r <= rows; r++ {
		row := Row{Index: r}
		for c := range columns {
			f := "1"
			if c < columns-1 {
				f = columnName(c+1) + strconv.Itoa(r+1) + "+1"
			}
			row.Cells = append(row.Cells, Cell{Column: c, Formula: f})
		}
		sh.Rows = append(sh.Rows, row)
	}
	e := newFormulaEval(t.Context(), newDoc(sh))
	if v, ok := e.compute([3]int{0, 0, 0}); !ok || v.v.Number != rows*columns {
		t.Errorf("the sum is %+v (%v), want %d", v.v, ok, rows*columns)
	}
	if e.reads > 5*rows {
		t.Errorf("the sum read %d cells of its %d", e.reads, rows)
	}
}

// TestApplyFormulas_Graphs compares the results of books of random formulas
// with those of a definition by sets: a cell that leads back to itself keeps
// the value its file stores, and every other one adds the values of the cells
// it names.
func TestApplyFormulas_Graphs(t *testing.T) {
	t.Parallel()
	rnd := rand.New(rand.NewPCG(1, 2))
	for round := range 200 {
		n := 2 + rnd.IntN(200)
		refs := make([][]int, n)
		sh := formulaColumn("S", n, func(r int) string {
			var f strings.Builder
			f.WriteString("1")
			for range rnd.IntN(3) {
				to := rnd.IntN(n)
				if round%2 == 0 {
					// A chain of close cells, with few ways back.
					if to = min(r+1+rnd.IntN(3), n-1); rnd.IntN(n) == 0 {
						to = rnd.IntN(n)
					}
				}
				refs[r] = append(refs[r], to)
				f.WriteString("+A" + strconv.Itoa(to+1))
			}
			return f.String()
		})
		reach := make([][]bool, n)
		for r := range n {
			reach[r] = make([]bool, n)
			for todo := append([]int(nil), refs[r]...); len(todo) > 0; {
				to := todo[len(todo)-1]
				if todo = todo[:len(todo)-1]; !reach[r][to] {
					reach[r][to] = true
					todo = append(todo, refs[to]...)
				}
			}
		}
		memo := map[int]float64{}
		var value func(int) float64
		value = func(r int) float64 {
			if reach[r][r] {
				return -1
			}
			v, ok := memo[r]
			if !ok {
				v = 1
				for _, to := range refs[r] {
					v += value(to)
				}
				memo[r] = v
			}
			return v
		}
		for rules, set := range chainRules {
			doc := newDoc(sh)
			set(doc)
			out := newBuilder(context.Background(), doc, nil, office.Options{}).formulasOf(t, doc)
			for r := range n {
				if got := out.Sheets[0].Rows[r].Cells[0].Value.Number; !near(got, value(r), math.Abs(value(r))*1e-12) {
					t.Fatalf("round %d, %s, cell %d of %d: %v, want %v", round, rules, r, n, got, value(r))
				}
			}
		}
	}
}

// TestApplyFormulas_KeepsStoredResults locks what a formula that is not
// computed shows and says: the result its file stores, or nothing, never the
// part of a result, and so for the formulas that read one without a result.
func TestApplyFormulas_KeepsStoredResults(t *testing.T) {
	t.Parallel()
	const long = 6_000
	tests := []struct {
		name    string
		formula func(r int) string
		n       int
		// from is the first row that keeps its stored value.
		from int
		msg  string
		none string
	}{
		{
			name: "a circle", n: 200, formula: func(r int) string { return "A" + strconv.Itoa((r+1)%200+1) + "+1" },
			msg:  "200 formulas are not computed and print their stored results (circular references)",
			none: "200 formulas are not computed and print nothing, as the file stores no result for them (circular references)",
		},
		{
			name: "a function not computed", n: 100,
			formula: func(r int) string {
				if r == 50 {
					return "VLOOKUP(1,B1:B2,1)"
				}
				return strconv.Itoa(r)
			},
			from: 50,
			msg:  "1 formulas are not computed and print their stored results (VLOOKUP)",
			none: "1 formulas are not computed and print nothing, as the file stores no result for them (VLOOKUP)",
		},
		{
			// Running sums, which read 18 million cells.
			name: "past the reads", n: long, from: 4_471,
			formula: func(r int) string { return "SUM(B$1:B" + strconv.Itoa(r+1) + ")" },
			msg:     "1529 formulas are not computed and print their stored results (more than 10000000 cells read)",
			none:    "1529 formulas are not computed and print nothing, as the file stores no result for them (more than 10000000 cells read)",
		},
	}
	for _, tc := range tests {
		for _, none := range []bool{false, true} {
			for rules, set := range chainRules {
				if tc.n == long && rules != "calc" {
					// Ten million reads take a while under the race
					// detector.
					continue
				}
				sh := formulaColumn("S", tc.n, tc.formula)
				for r := range sh.Rows {
					if none {
						sh.Rows[r].Cells[0].Value, sh.Rows[r].Cells[0].NoResult = Value{}, true
					}
					sh.Rows[r].Cells = append(sh.Rows[r].Cells, Cell{Column: 1, Value: Value{Kind: Number, Number: 1}})
				}
				stored := sh.Rows[0].Cells[0].Value
				doc := newDoc(sh)
				set(doc)
				b := newBuilder(context.Background(), doc, nil, office.Options{})
				out := b.formulasOf(t, doc)
				kept := 0
				for r, row := range out.Sheets[0].Rows {
					if v := row.Cells[0].Value; v == stored {
						kept++
						if r < tc.from {
							t.Errorf("%s, %s: row %d keeps %+v", tc.name, rules, r+1, v)
						}
					}
				}
				want := tc.msg
				if none {
					want = tc.none
				}
				if len(b.warnings) != 1 || b.warnings[0].Message != want || !strings.HasPrefix(want, strconv.Itoa(kept)+" ") {
					t.Errorf("%s, %s: %d cells keep their value, warnings %+v, want %q", tc.name, rules, kept, b.warnings, want)
				}
			}
		}
	}

	// A formula that reads one without a result has none either, and one
	// that reads a stored result has.
	doc := formulaDoc("VLOOKUP(1,A1:A3,1)", "A6+1", "VLOOKUP(1,A1:A3,1)", "C6+1")
	for i := range 2 {
		c := &doc.Sheets[0].Rows[3].Cells[i]
		c.Value, c.NoResult = Value{}, true
	}
	b := newBuilder(context.Background(), doc, nil, office.Options{})
	row := b.formulasOf(t, doc).Sheets[0].Rows[3].Cells
	if row[0].Value.Kind != Empty || row[1].Value.Kind != Empty || row[2].Value.Number != -1 || row[3].Value.Number != 0 {
		t.Errorf("cells %+v", row[:4])
	}
	if want := "3 formulas are not computed: 1 print their stored results, and 2 print nothing, as the file stores no result for them (VLOOKUP)"; len(b.warnings) != 1 || b.warnings[0].Message != want {
		t.Errorf("warnings %+v, want %q", b.warnings, want)
	}
}

// TestConditions_ReadResults checks that a rule reads the results of the
// formulas, those of a long chain among them, without computing them again.
func TestConditions_ReadResults(t *testing.T) {
	t.Parallel()
	const n = 1_000
	sh := formulaColumn("S", n, func(r int) string {
		if r == n-1 {
			return "1"
		}
		return "A" + strconv.Itoa(r+2) + "+1"
	})
	fill := css.Color{G: 1, A: 1}
	sh.Conditional = []Conditional{{Ranges: []Range{{LastRow: n - 1}}, Rules: []Rule{{Kind: RuleExpression, Formula: "A1>" + strconv.Itoa(n-10), Style: &Style{Fill: Fill{Color: fill}}}}}}
	for rules, set := range chainRules {
		doc := newDoc(sh)
		set(doc)
		b := newBuilder(context.Background(), doc, nil, office.Options{})
		out := b.formulasOf(t, doc)
		g := newGrid(t.Context(), out, out.Sheets[0])
		for r := range n {
			if got := g.style(r, 0, g.cell(r, 0)).Fill.Color == fill; got != (r < 10) {
				t.Fatalf("%s: row %d filled %v", rules, r+1, got)
			}
		}
		if len(g.cond.eval.cells) != 0 {
			t.Errorf("%s: the rule computed %d formulas again", rules, len(g.cond.eval.cells))
		}
	}
}

func FuzzFormula(f *testing.F) {
	for _, s := range []string{"A1+2*3", "of:=SUM([.A1:.B3];1)", `"a"&"b"=TRUE`, "'S'!$A$1:B2", "-(1+2)%^2", "#N/A", "MAX(T!A1,[$T.A1])", `B1&B1&B1&"x"`} {
		f.Add(s)
	}
	doc := formulaDoc()
	f.Fuzz(func(t *testing.T, s string) {
		e := newFormulaEval(t.Context(), doc)
		e.evalAt(s, 0, 5, 1, 0, 0)
		whole := formulaDoc(s, "A6&B6")
		whole.ExcelRules, whole.Recalculated = true, true
		e = newFormulaEval(t.Context(), whole)
		e.whole = true
		e.compute([3]int{0, 5, 1})
		if len(e.path) > 0 || len(e.open) > 0 {
			t.Errorf("%d cells stay open", len(e.open))
		}
	})
}

// TestFormulaRanges_StartAtTheirRow locks the cost of a formula's range: it
// visits the rows it covers, not the sheet's rows above it, so a column of
// short sums visits a number of rows and cells linear in its length. A
// walk from the sheet's first row for each range took 0.22 s at 20,000
// rows and grows with their square.
func TestFormulaRanges_StartAtTheirRow(t *testing.T) {
	t.Parallel()
	const n = 20_000
	doc := columnOfSums(n)
	e := newFormulaEval(t.Context(), doc)
	for r := range n {
		if v := e.cellValue(0, r, 1, 0); v.v.Kind != Number {
			t.Fatalf("row %d sums to %+v", r+1, v.v)
		}
	}
	if e.steps > 10*n {
		t.Errorf("the sums visited %d rows and cells, want at most %d", e.steps, 10*n)
	}
}

// TestApplyFormulas_Volatile locks NOW() and TODAY() under Calc's rules:
// the print date's moment and day, in the locale's date and time and date
// formats, and a reference to NOW() taking its format; under Excel's
// rules, and without a print date, they keep their stored results.
//
// # Corpus evidence
//
//   - libreoffice/ods: sc/tdf126116.fods prints the year of its =TODAY()
//     as the year it was printed; sc/cachedValue.ods prints =NOW() and
//     =[.A1] as MM/DD/YY HH:MM AM/PM at the moment of printing.
func TestApplyFormulas_Volatile(t *testing.T) {
	at := time.Date(2026, 11, 12, 9, 37, 30, 0, time.UTC)
	doc := formulaDoc("NOW()", "TODAY()", "A6", "NOW(1)")
	out := newBuilder(context.Background(), doc, nil, office.Options{PrintDate: at}).formulasOf(t, doc)
	row := out.Sheets[0].Rows[3]
	want := []struct {
		n      float64
		format string
	}{
		{46338 + (9*3600+37*60+30)/86400.0, "MM/DD/YY HH:MM AM/PM"},
		{46338, "MM/DD/YY"},
		{46338 + (9*3600+37*60+30)/86400.0, "MM/DD/YY HH:MM AM/PM"},
		{-1, ""},
	}
	for i, w := range want {
		c := row.Cells[i]
		format := ""
		if c.Style != nil {
			format = c.Style.Format
		}
		if c.Value.Kind != Number || !near(c.Value.Number, w.n, 1e-9) || format != w.format {
			t.Errorf("cell %d = %+v format %q, want %v %q", i, c.Value, format, w.n, w.format)
		}
	}
	// A reference to NOW() in a date-formatted cell takes the cell's
	// format (sc/dependencyTree.ods prints =[.A5] of a dated =NOW() as
	// 11/12/26).
	dated := formulaDoc("NOW()", "A6")
	dated.Sheets[0].Rows[3].Cells[0].Style = &Style{Format: "MM/DD/YY"}
	out = newBuilder(context.Background(), dated, nil, office.Options{PrintDate: at}).formulasOf(t, dated)
	if c := out.Sheets[0].Rows[3].Cells[1]; c.Style == nil || c.Style.Format != "MM/DD/YY" {
		t.Errorf("a reference to a dated NOW() = %+v, want MM/DD/YY", c.Style)
	}
	for _, o := range []office.Options{{}, {PrintDate: at}} {
		doc := formulaDoc("NOW()")
		doc.ExcelRules = !o.PrintDate.IsZero()
		out := newBuilder(context.Background(), doc, nil, o).formulasOf(t, doc)
		if v := out.Sheets[0].Rows[3].Cells[0].Value; v.Number != -1 {
			t.Errorf("excel %v: NOW() = %+v, want the stored -1", doc.ExcelRules, v)
		}
	}
}

// TestFormula_ConcatenationPastACell evaluates a column of 20 cells, each
// joining the one above to itself: past what a cell holds the text is
// #VALUE!, where the doubling asks for twice the bytes a cell, 2^64 by
// the 64th.
func TestFormula_ConcatenationPastACell(t *testing.T) {
	s := &Sheet{Name: "S", Rows: []Row{{Index: 0, Cells: []Cell{{Column: 0, Formula: `"ab"`, Value: Value{Kind: Text, Text: "ab"}}}}}}
	for i := 1; i < 20; i++ {
		s.Rows = append(s.Rows, Row{Index: i, Cells: []Cell{{Column: 0, Formula: "A" + strconv.Itoa(i) + "&A" + strconv.Itoa(i), Value: Value{Kind: Text, Text: "x"}}}})
	}
	doc := newDoc(s)
	b := newBuilder(context.Background(), doc, nil, office.Options{})
	out := b.formulasOf(t, doc)
	rows := out.Sheets[0].Rows
	if got := rows[13].Cells[0].Value; got.Kind != Text || len(got.Text) != 2<<13 {
		t.Errorf("row 14: %v bytes of %v, want %d", len(got.Text), got.Kind, 2<<13)
	}
	if got := rows[14].Cells[0].Value; got.Kind != Error || got.Text != "#VALUE!" {
		t.Errorf("row 15: %v %.20q, want #VALUE!", got.Kind, got.Text)
	}
	if got := rows[19].Cells[0].Value; got.Kind != Error {
		t.Errorf("row 20: %v, want an error", got.Kind)
	}
}

// TestFormula_CellFilename checks what CELL("filename") gives under each
// application's rules, that its reference picks the sheet without being
// read, and that it keeps its result without a file name.
func TestFormula_CellFilename(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		formula, calc, excel string
	}{
		{`CELL("filename")`, "'budget.ods'#$S", "[budget.ods]S"},
		{`of:=CELL("FILENAME";[$T.A1])`, "'budget.ods'#$T", "[budget.ods]T"},
		{`CELL("filename",T!A1:A3)`, "'budget.ods'#$T", "[budget.ods]T"},
		// The formula's own cell.
		{`CELL("filename",D6)`, "'budget.ods'#$S", "[budget.ods]S"},
		{`CELL("filename")&"!"`, "'budget.ods'#$S!", "[budget.ods]S!"},
		{`CELL("filename",1+1)`, "", ""},
		{`CELL("filename"`, "", ""},
		{`CELL("address",A1)`, "", ""},
	} {
		for _, excel := range []bool{false, true} {
			for _, name := range []string{"budget.ods", ""} {
				doc := formulaDoc("1", "1", "1", tc.formula)
				doc.ExcelRules, doc.Recalculated = excel, excel
				b := newBuilder(context.Background(), doc, nil, office.Options{SourceFileName: name})
				got := b.formulasOf(t, doc).Sheets[0].Rows[3].Cells[3].Value
				want := Value{Kind: Text, Text: tc.calc}
				if excel {
					want.Text = tc.excel
				}
				if name == "" || want.Text == "" {
					want = Value{Kind: Number, Number: -1}
				}
				if got != want {
					t.Errorf("%s of %q, Excel %v: %+v, want %+v", tc.formula, name, excel, got, want)
				}
			}
		}
	}
}
