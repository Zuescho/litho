package docx

import (
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// cell returns a TD spanning cs columns and rs rows, named by its Alt.
func cell(name string, cs, rs int) *typeset.StructElem {
	return &typeset.StructElem{Role: "TD", Alt: name, ColSpan: cs, RowSpan: rs}
}

// rowNames lists the cells of row r, "_" for an empty one and its span
// past one after a colon.
func rowNames(r *typeset.StructElem) string {
	var out []string
	for _, c := range r.Kids {
		n := c.Alt
		if n == "" {
			n = "_"
		}
		if c.ColSpan > 1 {
			n += ":" + strings.Repeat("|", c.ColSpan)
		}
		out = append(out, n)
	}
	return strings.Join(out, " ")
}

// TestPadTableRows locks that a row leaving grid columns without a cell
// gets an empty cell where they start, the row spans above taken into
// account, so every row counts the table's columns (ISO 14289-1, 7.2).
func TestPadTableRows(t *testing.T) {
	t.Parallel()
	tr := func(cells ...*typeset.StructElem) *typeset.StructElem {
		return &typeset.StructElem{Role: "TR", Kids: cells}
	}
	// Rows of a table whose first rows skip a grid column (gridBefore),
	// whose merges run down, and whose last row spans every column.
	rows := []*typeset.StructElem{
		tr(cell("a", 0, 3), cell("b", 7, 0), cell("c", 0, 3), cell("d", 0, 3)),
		tr(cell("e", 0, 0), cell("f", 0, 0), cell("g", 0, 0), cell("h", 0, 0), cell("i", 0, 0), cell("j", 0, 0), cell("k", 0, 0)),
		tr(cell("l", 7, 0)),
		tr(cell("m", 11, 0)),
	}
	// A row whose free column lies before a cell a row above carries.
	gapped := []*typeset.StructElem{
		tr(cell("n", 0, 0), cell("o", 0, 0), cell("p", 0, 2)),
		tr(cell("q", 0, 0)),
	}
	root := &typeset.StructElem{Role: "Document", Kids: []*typeset.StructElem{
		{Role: "Table", Kids: []*typeset.StructElem{{Role: "TBody", Kids: rows}}},
		{Role: "Table", Kids: gapped},
	}}
	padTableRows(root)
	want := []string{"a b:||||||| c d _", "e f g h i j k _", "l:||||||| _", "m:|||||||||||"}
	for i, r := range rows {
		if got := rowNames(r); got != want[i] {
			t.Errorf("row %d = %q, want %q", i, got, want[i])
		}
	}
	if got := rowNames(gapped[1]); got != "q _" {
		t.Errorf("gapped row = %q, want an empty cell after q", got)
	}
	if got := rowNames(gapped[0]); got != "n o p" {
		t.Errorf("full row = %q, want it unchanged", got)
	}
}

// TestTable_LastRowKeptWithNext holds a table whose last row's cell starts
// with a paragraph kept with the next on the page of the paragraph after
// it ([keptWithNext]): the table fits the foot of the first page, the
// paragraph does not, and both start the second; without the keep, or
// with it on the cell's second paragraph alone, the table stays.
func TestTable_LastRowKeptWithNext(t *testing.T) {
	for _, tc := range []struct {
		first, second string
		keep          bool
	}{
		{``, ``, false},
		{`<w:keepNext/>`, ``, true},
		{``, `<w:keepNext/>`, false},
	} {
		keep := tc.keep
		body := `<w:p><w:pPr><w:spacing w:line="2400" w:lineRule="exact"/></w:pPr><w:r><w:t>top</w:t></w:r></w:p>` +
			`<w:tbl><w:tblPr><w:tblW w:w="0" w:type="auto"/></w:tblPr><w:tblGrid><w:gridCol w:w="3000"/></w:tblGrid>` +
			`<w:tr><w:tc><w:tcPr><w:tcW w:w="3000" w:type="dxa"/></w:tcPr><w:p><w:pPr>` + tc.first + `</w:pPr><w:r><w:t>cell</w:t></w:r></w:p>` +
			`<w:p><w:pPr>` + tc.second + `</w:pPr><w:r><w:t>more</w:t></w:r></w:p></w:tc></w:tr></w:tbl>` +
			`<w:p><w:pPr><w:spacing w:line="1200" w:lineRule="exact"/></w:pPr><w:r><w:t>after</w:t></w:r></w:p>` +
			`<w:sectPr><w:pgSz w:w="5000" w:h="5000"/><w:pgMar w:top="720" w:right="720" w:bottom="720" w:left="720" w:header="0" w:footer="0"/></w:sectPr>`
		doc := convertBytes(t, docx(t, body, nil), office.Options{})
		if len(doc.Pages) != 2 {
			t.Fatalf("keep %v: %d pages, want 2", keep, len(doc.Pages))
		}
		first, second := pageText(doc.Pages[0]), pageText(doc.Pages[1])
		onSecond := strings.Contains(second, "cell") && !strings.Contains(first, "cell")
		if onSecond != keep || !strings.Contains(second, "after") {
			t.Errorf("keep %v: page 1 %q, page 2 %q", keep, first, second)
		}
	}
}

// TestRowLeastHeight_BeyondMargins locks that a row's least height leaves
// its cells' top and bottom margins out: one-line rows of trHeight 282
// twips (14.1 points), with or without rule atLeast, and margins of 39
// twips step 14.1 + 3.9 = 18.0 points; an exact row keeps its height.
func TestRowLeastHeight_BeyondMargins(t *testing.T) {
	t.Parallel()
	const mar = `<w:tcMar><w:top w:w="39" w:type="dxa"/><w:bottom w:w="39" w:type="dxa"/></w:tcMar>`
	for _, tc := range []struct {
		name, rule string
		pitch      float64
	}{
		{"no rule", "", 18.0},
		{"at least", ` w:hRule="atLeast"`, 18.0},
		{"exact", ` w:hRule="exact"`, 14.1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			row := func(text string) string {
				return `<w:tr><w:trPr><w:trHeight w:val="282"` + tc.rule + `/></w:trPr><w:tc><w:tcPr><w:tcW w:w="4000" w:type="dxa"/>` + mar +
					`</w:tcPr><w:p><w:pPr><w:spacing w:after="0" w:line="240" w:lineRule="auto"/></w:pPr><w:r><w:rPr><w:sz w:val="20"/></w:rPr><w:t>` + text + `</w:t></w:r></w:p></w:tc></w:tr>`
			}
			body := `<w:tbl><w:tblPr><w:tblW w:w="4000" w:type="dxa"/></w:tblPr><w:tblGrid><w:gridCol w:w="4000"/></w:tblGrid>` + row("one") + row("two") + `</w:tbl><w:p/>`
			doc := convertBytes(t, docx(t, body, nil), office.Options{})
			var ys []float64
			var walk func([]typeset.Fragment)
			walk = func(frags []typeset.Fragment) {
				for _, f := range frags {
					switch v := f.(type) {
					case *typeset.Text:
						if len(ys) == 0 || v.Origin.Y != ys[len(ys)-1] {
							ys = append(ys, v.Origin.Y)
						}
					case *typeset.Group:
						walk(v.Content)
					}
				}
			}
			walk(doc.Pages[0].Content)
			if len(ys) < 2 {
				t.Fatalf("%d baselines, want 2", len(ys))
			}
			if got := ys[1] - ys[0]; got < tc.pitch-0.06 || got > tc.pitch+0.06 {
				t.Errorf("rows %.3f points apart, want %.2f", got, tc.pitch)
			}
		})
	}
}
