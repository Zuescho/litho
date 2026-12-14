package sheet

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
)

// traceBook returns a book of two sheets: S holds A1 1, A2 2,
// B1 =A1+A2, C1 =B1*2, D1 =SUM(A1:A2), E1 =1/0 (an error) and
// F1 =Other.A1+E1; Other holds A1 5. S records traces.
func traceBook(traces ...Trace) *Document {
	f := func(c int, formula string, v Value) Cell {
		return Cell{Column: c, Formula: formula, Value: v}
	}
	num := func(n float64) Value { return Value{Kind: Number, Number: n} }
	s := &Sheet{Name: "S", Traces: traces, Rows: []Row{
		{Index: 0, Cells: []Cell{
			numCell(0, 1, nil),
			f(1, "of:=[.A1]+[.A2]", num(3)),
			f(2, "of:=[.B1]*2", num(6)),
			f(3, "of:=SUM([.A1:.A2])", num(3)),
			f(4, "of:=1/0", Value{Kind: Error, Text: errDiv0}),
			f(5, `of:=[$Other.A1]+[.E1]&"[.Z9]"`, Value{Kind: Error, Text: errDiv0}),
		}},
		{Index: 1, Cells: []Cell{numCell(0, 2, nil)}},
	}}
	other := &Sheet{Name: "Other", Rows: []Row{{Index: 0, Cells: []Cell{f(0, "", num(5))}}}}
	doc := newDoc(s)
	doc.Sheets = append(doc.Sheets, other)
	return doc
}

// describe returns the arrows as short strings, sorted.
func describe(arrows []traceArrow) []string {
	name := func(r, c int) string { return fmt.Sprintf("%c%d", 'A'+c, r+1) }
	var out []string
	for _, a := range arrows {
		to := name(a.to[0], a.to[1])
		var s string
		switch a.kind {
		case cellArrow:
			s = name(a.from.FirstRow, a.from.FirstColumn) + ">" + to
		case rangeArrow:
			s = name(a.from.FirstRow, a.from.FirstColumn) + ":" + name(a.from.LastRow, a.from.LastColumn) + ">" + to
		case fromOther:
			s = "sheet>" + to
		case toOther:
			s = name(a.from.FirstRow, a.from.FirstColumn) + ">sheet"
		}
		if a.err {
			s += " red"
		}
		out = append(out, s)
	}
	slices.Sort(out)
	return out
}

// TestTraceArrows locks how the traces a sheet records replay into
// Calc's arrows: a level a trace, a removal taking the last away,
// dependents through a range drawn from the range, references to another
// sheet from its square, and errors followed to their source, red.
func TestTraceArrows(t *testing.T) {
	c1 := func(k TraceKind) Trace { return Trace{Kind: k, Row: 0, Column: 2} }
	for _, tc := range []struct {
		name   string
		traces []Trace
		want   []string
	}{
		{"precedents", []Trace{c1(TracePrecedents)}, []string{"B1>C1"}},
		{"two levels", []Trace{c1(TracePrecedents), c1(TracePrecedents)}, []string{"A1>B1", "A2>B1", "B1>C1"}},
		{"removed", []Trace{c1(TracePrecedents), c1(TracePrecedents), c1(RemovePrecedents)}, []string{"B1>C1"}},
		{"dependents", []Trace{{Kind: TraceDependents}}, []string{"A1:A2>D1", "A1>B1"}},
		{"other sheet", []Trace{{Kind: TracePrecedents, Column: 5}}, []string{"E1>F1 red", "sheet>F1"}},
		{"errors", []Trace{{Kind: TraceErrors, Column: 5}}, []string{"E1>F1 red"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := traceBook(tc.traces...)
			b := newBuilder(context.Background(), doc, nil, office.Options{})
			got := describe(b.traceArrows(newPlainGrid(t.Context(), doc, doc.Sheets[0])))
			if !slices.Equal(got, tc.want) {
				t.Errorf("arrows %q, want %q", got, tc.want)
			}
		})
	}
}

// TestFormulaRefs locks the references a formula holds for its traces:
// its bracketed addresses, ranges whole, another sheet's marked, none read
// inside a string.
func TestFormulaRefs(t *testing.T) {
	doc := traceBook()
	b := newBuilder(context.Background(), doc, nil, office.Options{})
	got := b.formulaRefs(`of:=IF([$Other.A1]>20;"[.Z9]";SUM([.B2:.C3]))`, 0)
	want := []traceRef{{rg: Range{}, sheet: 1, other: true}, {rg: Range{FirstRow: 1, FirstColumn: 1, LastRow: 2, LastColumn: 2}}}
	if !slices.Equal(got, want) {
		t.Errorf("refs %+v, want %+v", got, want)
	}
}

// TestConvert_TraceArrowGeometry locks where Calc draws an arrow: from a
// dot of traceDot points' radius at a point a quarter of the way across
// the start cell and halfway down it to a head whose tip is the end
// cell's point, a column further for B1 to C1.
func TestConvert_TraceArrowGeometry(t *testing.T) {
	doc := traceBook(Trace{Kind: TracePrecedents, Column: 2})
	pg := convert(t, doc, office.Options{}).Pages[0]
	var dot, tip []float64
	for _, p := range filledPaths(pg) {
		switch len(p) {
		case 1:
			dot = []float64{p[0].X - traceDot, p[0].Y}
		case 3:
			tip = []float64{p[0].X, p[0].Y}
		}
	}
	if dot == nil || tip == nil {
		t.Fatalf("no dot or head drawn: %v", filledPaths(pg))
	}
	if !near(tip[0]-dot[0], 64, 0.1) || !near(tip[1], dot[1], 0.01) {
		t.Errorf("dot at %v, head's tip at %v: want the tip 64 points right of the dot", dot, tip)
	}
}
