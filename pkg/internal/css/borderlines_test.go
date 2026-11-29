package css

import "testing"

// TestBorderLines_Bands lays a word processor's compound and 3-D borders
// out in the bands Word prints, from the top or the left: the thick line
// of a thin-thick border first, of a thick-thin one last.
func TestBorderLines_Bands(t *testing.T) {
	tests := []struct {
		kind    LinesKind
		eighths uint8
		want    []float64
		shaded  bool
	}{
		{LinesDouble, 12, []float64{1.5, 1.5, 1.5}, false},
		{LinesThinThickSmall, 12, []float64{1.5, 0.75, 0.75}, false},
		{LinesThickThinSmall, 24, []float64{0.75, 0.75, 3}, false},
		{LinesThinThickThinMedium, 12, []float64{0.75, 0.75, 1.5, 0.75, 0.75}, false},
		{LinesThickThinMedium, 2, []float64{0.25, 0.25, 0.25}, false},
		{LinesThinThickLarge, 36, []float64{1.5, 4.5, 0.75}, false},
		{LinesThinThickThinLarge, 12, []float64{0.75, 1.5, 1.5, 1.5, 0.75}, false},
		{LinesEmboss, 12, []float64{0.75, 1.5, 0.75}, true},
		{LinesEngrave, 24, []float64{1.5, 3, 1.5}, true},
	}
	for _, tt := range tests {
		l := BorderLines{Kind: tt.kind, Eighths: tt.eighths}
		b, n, shaded := l.Bands()
		if n != len(tt.want) || shaded != tt.shaded {
			t.Errorf("%d of %d: %d bands, shaded %v; want %d, %v", tt.kind, tt.eighths, n, shaded, len(tt.want), tt.shaded)
			continue
		}
		sum := 0.0
		for i, w := range tt.want {
			if b[i] != w {
				t.Errorf("%d of %d: band %d %v, want %v", tt.kind, tt.eighths, i, b[i], w)
			}
			sum += w
		}
		if l.Width() != sum {
			t.Errorf("%d of %d: width %v, want %v", tt.kind, tt.eighths, l.Width(), sum)
		}
	}
}

// TestBorderLines_WriterBands lays Writer's borders out in the bands they
// state, in twips from the outer edge.
func TestBorderLines_WriterBands(t *testing.T) {
	for _, tt := range []struct {
		kind   LinesKind
		shaded bool
	}{{LinesWriterDouble, false}, {LinesWriterGroove, true}, {LinesWriterInset, true}} {
		l := BorderLines{Kind: tt.kind, Twips: [3]uint8{15, 20, 1}}
		b, n, shaded := l.Bands()
		if n != 3 || b[0] != 0.75 || b[1] != 1 || b[2] != 0.05 || shaded != tt.shaded || !tt.kind.Writer() {
			t.Errorf("%d: bands %v (%d), shaded %v", tt.kind, b, n, shaded)
		}
		if l.Width() != 1.8 {
			t.Errorf("%d: width %v, want 1.8", tt.kind, l.Width())
		}
	}
	if LinesEngrave.Writer() {
		t.Error("threeDEngrave is a Writer kind")
	}
}
