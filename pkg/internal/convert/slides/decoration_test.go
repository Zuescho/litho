package slides

import (
	"math"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/text"
)

// TestInline_DecorationStyles locks how a run's underline style, heavy
// underline and double strike reach the layout's decoration (ECMA-376
// Part 1, 20.1.10.82 ST_TextUnderlineType, 20.1.10.79 ST_TextStrikeType).
func TestInline_DecorationStyles(t *testing.T) {
	t.Parallel()
	b := &builder{}
	ps := css.Initial()
	for _, tc := range []struct {
		name  string
		rs    RunStyle
		lines css.TextDecoration
		style css.DecorationStyle
		thick css.Dimension
	}{
		{"single", RunStyle{Size: 10, Underline: true}, css.Underline, css.DecorationSolid, css.Initial().TextDecorationThickness},
		{"heavy dotted", RunStyle{Size: 10, Underline: true, UnderlineStyle: css.DecorationDotted, UnderlineHeavy: true}, css.Underline, css.DecorationDotted, css.Pts(1)},
		{"double", RunStyle{Size: 10, Underline: true, UnderlineStyle: css.DecorationDouble}, css.Underline, css.DecorationDouble, css.Pts(0.4)},
		{"double strike", RunStyle{Size: 10, Strike: true, DoubleStrike: true}, css.LineThrough, css.DecorationDouble, css.Initial().TextDecorationThickness},
		{"underline with a line around it", RunStyle{Size: 30, Underline: true, UnderlineWidth: 3}, css.Underline, css.DecorationSolid, css.Pts(5)},
		{"heavy underline with a line around it", RunStyle{Size: 30, Underline: true, UnderlineHeavy: true, UnderlineWidth: 1}, css.Underline, css.DecorationSolid, css.Pts(4)},
		{"double strike under a wavy underline", RunStyle{Size: 10, Underline: true, UnderlineStyle: css.DecorationWavy, Strike: true, DoubleStrike: true}, css.Underline | css.LineThrough, css.DecorationWavy, css.Initial().TextDecorationThickness},
	} {
		st := b.inline(ps, &tc.rs, 1)
		if tc.rs.UnderlineWidth > 0 {
			// The line shows its colour once it covers the fill.
			rs := tc.rs
			fill, line := css.Color{B: 1, A: 1}, css.Color{G: 1, A: 1}
			rs.UnderlineColor, rs.UnderlineLineColor = fill, line
			want := line
			if rs.UnderlineHeavy {
				want = fill
			}
			if got := b.inline(ps, &rs, 1).TextDecorationColor; got != want {
				t.Errorf("%s: decoration colour %+v, want %+v", tc.name, got, want)
			}
		}
		if st.TextDecoration != tc.lines || st.TextDecorationStyle != tc.style || st.TextDecorationThickness != tc.thick {
			t.Errorf("%s: lines %v style %v thickness %+v, want %v %v %+v", tc.name, st.TextDecoration, st.TextDecorationStyle, st.TextDecorationThickness, tc.lines, tc.style, tc.thick)
		}
	}
}

// TestInline_PowerPointUnderline locks that a plain single underline of a
// face Office was measured on lies at the face's metrics on PowerPoint's
// 0.72-point grid under PowerPoint's rules: Calibri 24 2.88 points below
// the baseline, 1.44 thick. A heavy underline is one and a half single
// thicknesses thick, rounded up for a solid line and down for a dashed or
// dotted one, a single thickness above the single's top. wavyHeavy,
// double and stroked underlines keep their own thickness, and Impress the
// face's own metrics.
func TestInline_PowerPointUnderline(t *testing.T) {
	t.Parallel()
	ps := css.Initial()
	powerPoint := &builder{doc: &Document{}}
	impress := &builder{doc: &Document{Fallback: text.FallbackLibreOffice}}
	for _, tc := range []struct {
		name       string
		b          *builder
		rs         RunStyle
		top, thick css.Dimension
	}{
		{"Calibri 24", powerPoint, RunStyle{Families: []string{"Calibri"}, Size: 24, Underline: true}, css.Pts(2.88), css.Pts(1.44)},
		{"Verdana bold 24", powerPoint, RunStyle{Families: []string{"Verdana"}, Size: 24, Bold: true, Underline: true}, css.Pts(1.44), css.Pts(2.16)},
		{"heavy Calibri 24", powerPoint, RunStyle{Families: []string{"Calibri"}, Size: 24, Underline: true, UnderlineHeavy: true}, css.Pts(1.44), css.Pts(2.16)},
		{"heavy Calibri 28", powerPoint, RunStyle{Families: []string{"Calibri"}, Size: 28, Underline: true, UnderlineHeavy: true}, css.Pts(0.72), css.Pts(3.6)},
		{"dashHeavy Calibri 28", powerPoint, RunStyle{Families: []string{"Calibri"}, Size: 28, Underline: true, UnderlineStyle: css.DecorationDashed, UnderlineHeavy: true, UnderlineOffice: css.PowerPointDash}, css.Pts(0.72), css.Pts(2.88)},
		{"heavy Calibri 14", powerPoint, RunStyle{Families: []string{"Calibri"}, Size: 14, Underline: true, UnderlineHeavy: true}, css.Pts(0.72), css.Pts(1.44)},
		{"dottedHeavy Calibri 14", powerPoint, RunStyle{Families: []string{"Calibri"}, Size: 14, Underline: true, UnderlineStyle: css.DecorationDotted, UnderlineHeavy: true, UnderlineOffice: css.PowerPointDotted}, css.Pts(0.72), css.Pts(0.72)},
		{"heavy, unmeasured face", powerPoint, RunStyle{Families: []string{"Carlito"}, Size: 24, Underline: true, UnderlineHeavy: true}, css.Initial().TextUnderlineOffset, css.Pts(2.4)},
		{"wavyHeavy", powerPoint, RunStyle{Families: []string{"Calibri"}, Size: 24, Underline: true, UnderlineStyle: css.DecorationWavy, UnderlineHeavy: true}, css.Initial().TextUnderlineOffset, css.Pts(2.4)},
		{"heavy, Impress", impress, RunStyle{Families: []string{"Calibri"}, Size: 24, Underline: true, UnderlineHeavy: true}, css.Initial().TextUnderlineOffset, css.Pts(2.4)},
		{"double", powerPoint, RunStyle{Families: []string{"Calibri"}, Size: 25, Underline: true, UnderlineStyle: css.DecorationDouble}, css.Initial().TextUnderlineOffset, css.Pts(1)},
		{"unmeasured face", powerPoint, RunStyle{Families: []string{"Carlito"}, Size: 24, Underline: true}, css.Initial().TextUnderlineOffset, css.Initial().TextDecorationThickness},
		{"Impress", impress, RunStyle{Families: []string{"Calibri"}, Size: 24, Underline: true}, css.Initial().TextUnderlineOffset, css.Initial().TextDecorationThickness},
	} {
		st := tc.b.inline(ps, &tc.rs, 1)
		if !sameDim(st.TextUnderlineOffset, tc.top) || !sameDim(st.TextDecorationThickness, tc.thick) {
			t.Errorf("%s: offset %+v thickness %+v, want %+v and %+v", tc.name, st.TextUnderlineOffset, st.TextDecorationThickness, tc.top, tc.thick)
		}
	}
}

// sameDim reports whether two dimensions are of one kind and within a
// millionth of a point.
func sameDim(a, b css.Dimension) bool {
	return a.Kind == b.Kind && math.Abs(a.Value-b.Value) < 1e-6
}

// TestInline_PowerPointUnderlineKind locks that a run's PowerPoint
// underline kind reaches the layout under PowerPoint's rules with the unit
// its pattern is measured in, the single underline's thickness on the
// 0.72-point grid, heavy or not, and that a kind that is not heavy lies at
// the single underline's place, its line joining those of the runs beside
// it of its face at their mean unit and place, heavy or not, a wave or a
// face not measured those of one place and thickness; Impress keeps the
// decoration style's pattern and each run's own line.
func TestInline_PowerPointUnderlineKind(t *testing.T) {
	t.Parallel()
	ps := css.Initial()
	powerPoint := &builder{doc: &Document{}}
	impress := &builder{doc: &Document{Fallback: text.FallbackLibreOffice}}
	for _, tc := range []struct {
		name string
		b    *builder
		rs   RunStyle
		kind css.OfficeUnderline
		unit float32
		top  css.Dimension
	}{
		{"dotted Calibri 18", powerPoint, RunStyle{Families: []string{"Calibri"}, Size: 18, Underline: true, UnderlineStyle: css.DecorationDotted, UnderlineOffice: css.PowerPointDotted}, css.PowerPointDotted, 1.44, css.Pts(2.16)},
		{"heavy dotted Calibri 18", powerPoint, RunStyle{Families: []string{"Calibri"}, Size: 18, Underline: true, UnderlineStyle: css.DecorationDotted, UnderlineHeavy: true, UnderlineOffice: css.PowerPointDotted}, css.PowerPointDotted, 1.44, css.Pts(0.72)},
		{"dotted, unmeasured face", powerPoint, RunStyle{Families: []string{"Carlito"}, Size: 30, Underline: true, UnderlineStyle: css.DecorationDotted, UnderlineOffice: css.PowerPointDotted}, css.PowerPointDotted, 2.16, css.Initial().TextUnderlineOffset},
		{"wavyDbl Calibri 18", powerPoint, RunStyle{Families: []string{"Calibri"}, Size: 18, Underline: true, UnderlineStyle: css.DecorationWavy, UnderlineOffice: css.PowerPointWavyDouble}, css.PowerPointWavyDouble, 1.44, css.Pts(2.16)},
		{"wavyHeavy Calibri 18", powerPoint, RunStyle{Families: []string{"Calibri"}, Size: 18, Underline: true, UnderlineStyle: css.DecorationWavy, UnderlineHeavy: true, UnderlineOffice: css.PowerPointWavyHeavy}, css.PowerPointWavyHeavy, 1.44, css.Pts(2.16)},
		{"Impress", impress, RunStyle{Families: []string{"Calibri"}, Size: 18, Underline: true, UnderlineStyle: css.DecorationDotted, UnderlineOffice: css.PowerPointDotted}, css.OfficeUnderlineNone, 0, css.Initial().TextUnderlineOffset},
	} {
		st := tc.b.inline(ps, &tc.rs, 1)
		if st.OfficeUnderline != tc.kind || math.Abs(float64(st.OfficeUnderlineUnit-tc.unit)) > 1e-5 || !sameDim(st.TextUnderlineOffset, tc.top) {
			t.Errorf("%s: kind %v unit %v offset %+v, want %v %v %+v", tc.name, st.OfficeUnderline, st.OfficeUnderlineUnit, st.TextUnderlineOffset, tc.kind, tc.unit, tc.top)
		}
		want := css.OfficeLineNone
		switch {
		case tc.b == impress:
		case tc.rs.UnderlineStyle == css.DecorationWavy || tc.rs.Families[0] != "Calibri":
			want = css.OfficeLineJoined
		case tc.rs.UnderlineHeavy:
			want = css.OfficeLinePowerPointHeavy
		default:
			want = css.OfficeLinePowerPoint
		}
		if st.OfficeUnderlineLine != want {
			t.Errorf("%s: underline line %v, want %v", tc.name, st.OfficeUnderlineLine, want)
		}
	}
}

// TestInline_TranslucentBoldUnsynthesised checks that a bold run of a
// translucent colour in a presentation PowerPoint draws forbids a
// synthetic bold, and that an opaque one, and Impress's, allow it.
func TestInline_TranslucentBoldUnsynthesised(t *testing.T) {
	t.Parallel()
	ps := css.Initial()
	powerPoint := &builder{doc: &Document{}}
	impress := &builder{doc: &Document{Fallback: text.FallbackLibreOffice}}
	translucent := css.Color{R: 0.5, A: 0.2}
	for _, tc := range []struct {
		name string
		b    *builder
		c    css.Color
		want bool
	}{
		{"translucent", powerPoint, translucent, true},
		{"opaque", powerPoint, css.Color{R: 0.5, A: 1}, false},
		{"Impress", impress, translucent, false},
	} {
		rs := RunStyle{Families: []string{"Arial Black"}, Size: 36, Bold: true, Color: tc.c}
		if got := tc.b.inline(ps, &rs, 1).NoSynthesizeWeight; got != tc.want {
			t.Errorf("%s: no synthetic bold %v, want %v", tc.name, got, tc.want)
		}
	}
}
