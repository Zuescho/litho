package sheet

import (
	"math"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
)

// TestFont_ExcelUnderline checks where a cell's single underline draws
// under Excel's rules: the line below the baseline and its thickness of a
// face Office was measured on, on Excel's printer grid, the face's own
// metrics for another face and under Calc's rules.
func TestFont_ExcelUnderline(t *testing.T) {
	near := func(a, b float64) bool { return math.Abs(a-b) < 1e-9 }
	for _, tc := range []struct {
		family      string
		size        float64
		bold, excel bool
		gap, thick  float64
	}{
		{"Calibri", 11, false, true, 1.20, 0.72},
		{"Calibri", 12, false, true, 1.32, 0.84},
		{"Calibri", 10, true, true, 1.08, 0.60},
		{"Arial", 11, false, true, 1.20, 0.84},
		{"Arial", 10, true, true, 1.08, 1.08},
		{"Calibri", 8, false, true, 0.96, 0.48},
		{"Times New Roman", 10, false, true, 1.08, 0.48},
		{"Verdana", 10, false, true, 0.84, 0.60},
		{"Constantia", 11, false, true, 0, 0},
		{"Calibri", 11, false, false, 0, 0},
	} {
		f := font{families: []string{tc.family}, size: tc.size, bold: tc.bold, under: Single, excel: tc.excel}
		var st css.Style
		f.apply(&st)
		if st.TextDecoration&css.Underline == 0 {
			t.Errorf("%+v: no underline", tc)
		}
		if tc.gap == 0 {
			if st.TextUnderlineOffset.IsLength() || st.TextDecorationThickness.Kind != css.Auto {
				t.Errorf("%+v: offset %+v thickness %+v, want the face's", tc, st.TextUnderlineOffset, st.TextDecorationThickness)
			}
			continue
		}
		if !near(st.TextUnderlineOffset.Value, tc.gap) || !near(st.TextDecorationThickness.Value, tc.thick) {
			t.Errorf("%+v: offset %+v thickness %+v, want %v and %v", tc, st.TextUnderlineOffset, st.TextDecorationThickness, tc.gap, tc.thick)
		}
	}
}
