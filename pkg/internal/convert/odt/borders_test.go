package odt

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
)

// TestParseBorder_WriterBands gives Writer's double, groove, ridge,
// inset and outset borders the bands Writer prints, in twips from the
// box's outer edge, the border's width their sum (see [doubleWidths] and
// [writerShaded]).
func TestParseBorder_WriterBands(t *testing.T) {
	tests := []struct {
		v, widths string
		kind      css.LinesKind
		twips     [3]uint8
	}{
		{"1.5pt double #000000", "0.001cm 0.026cm 0.026cm", css.LinesWriterDouble, [3]uint8{15, 15, 1}},
		{"1.5pt double #000000", "0.1cm 0.02cm 0.03cm", css.LinesWriterDouble, [3]uint8{17, 11, 57}},
		{"1.5pt double #000000", "", css.LinesNone, [3]uint8{}},
		{"3pt groove #99ff66", "", css.LinesWriterGroove, [3]uint8{15, 30, 15}},
		{"1pt ridge #99ff66", "", css.LinesWriterRidge, [3]uint8{5, 10, 5}},
		{"6pt inset #99ff66", "", css.LinesWriterInset, [3]uint8{45, 45, 15}},
		{"2.01pt outset #6666ff", "", css.LinesWriterOutset, [3]uint8{15, 5, 5}},
		{"1pt outset #6666ff", "", css.LinesWriterOutset, [3]uint8{15, 0, 0}},
		{"30pt groove #000000", "", css.LinesNone, [3]uint8{}},
	}
	for _, tt := range tests {
		bd := parseBorder(tt.v)
		if tt.widths != "" {
			bd = doubleWidths(bd, tt.widths)
		}
		if bd.Lines.Kind != tt.kind || bd.Lines.Twips != tt.twips {
			t.Errorf("%q %q: lines %+v, want %d %v", tt.v, tt.widths, bd.Lines, tt.kind, tt.twips)
			continue
		}
		if tt.kind != css.LinesNone && bd.Width != bd.Lines.Width() {
			t.Errorf("%q %q: width %v, bands %v", tt.v, tt.widths, bd.Width, bd.Lines.Width())
		}
	}
}
