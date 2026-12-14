package sheet

import "testing"

// TestGrid_ColumnStylesEnd gives a column's style to the rows before
// Sheet.ColumnStylesEnd alone, and to every row when it is 0.
func TestGrid_ColumnStylesEnd(t *testing.T) {
	col := &Style{Format: "0.00"}
	doc := &Document{}
	for _, tt := range []struct {
		end  int
		row  int
		want *Style
	}{
		{0, 50, col}, {3, 2, col}, {3, 3, &doc.Default}, {3, 50, &doc.Default},
	} {
		sh := &Sheet{Columns: []Column{{First: 0, Last: 0, Style: col}}, ColumnStylesEnd: tt.end}
		g := newPlainGrid(t.Context(), doc, sh)
		if got := g.baseStyle(tt.row, 0, nil); got != tt.want {
			t.Errorf("end %d, row %d: style %p, want %p", tt.end, tt.row, got, tt.want)
		}
	}
}
