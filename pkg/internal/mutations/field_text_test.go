package mutations

import (
	"context"
	"math"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/graphics/content"
)

// drawnRun is one string a generated appearance shows: the font size, the
// origin of the text in the form's space, and the string's bytes.
type drawnRun struct {
	size, x, y float64
	text       string
}

// drawnRuns reads the strings appearance shows, following Tf, Td and Tm.
func drawnRuns(t *testing.T, appearance string) []drawnRun {
	t.Helper()
	ops, err := content.ParseStreamData(context.Background(), []byte(appearance))
	if err != nil {
		t.Fatalf("parsing the appearance %q: %v", appearance, err)
	}
	var (
		runs       []drawnRun
		size, x, y float64
	)
	num := func(o ast.PdfObject) float64 {
		switch v := o.(type) {
		case ast.PdfInt:
			return float64(v)
		case ast.PdfReal:
			return float64(v)
		}
		return 0
	}
	for _, op := range ops {
		switch op.Operator {
		case "BT":
			x, y = 0, 0
		case "Tf":
			if len(op.Operands) == 2 {
				size = num(op.Operands[1])
			}
		case "Td":
			if len(op.Operands) == 2 {
				x += num(op.Operands[0])
				y += num(op.Operands[1])
			}
		case "Tm":
			if len(op.Operands) == 6 {
				x, y = num(op.Operands[4]), num(op.Operands[5])
			}
		case "Tj":
			if len(op.Operands) == 1 {
				s, _ := op.Operands[0].(ast.PdfString)
				runs = append(runs, drawnRun{size: size, x: x, y: y, text: string(s)})
			}
		}
	}
	return runs
}

// generatedFor flattens a document holding widget and returns the one
// appearance the flatten drew for it.
func generatedFor(t *testing.T, widget string) string {
	t.Helper()
	ctx, doc, alloc := flattenDoc(t, widget)
	if err := FlattenForm(ctx, alloc, doc); err != nil {
		t.Fatalf("FlattenForm: %v", err)
	}
	_, drawn := flattenedPage(t, alloc)
	if len(drawn) != 1 {
		t.Fatalf("the flatten drew %d appearances, want 1", len(drawn))
	}
	return drawn[0]
}

// near reports whether got lies within tol of want.
func near(got, want, tol float64) bool { return math.Abs(got-want) <= tol }

// TestGeneratedTextIsLaidOutAsAcrobatLaysItOut pins the layout of a drawn
// text value against appearances Acrobat wrote for the same field and value:
// a baseline centred on the line of the font's bounding box, the value
// aligned by /Q, one character a cell in a comb field, lines wrapped and set
// from the top in a multiline one, and an auto size fitted to the box.
//
// # Corpus evidence
//
//   - pdfjs bug1844576.pdf, issue16473.pdf, widget_hidden_print.pdf and 27
//     other Acrobat-written text fields of 150 × 22 points under /Helv 12 Tf:
//     the value starts at 2 6.548.
//   - pdfjs bug1811510.pdf: "5,25" in a 52.352-point field of /Q 1 starts at
//     x 14.5.
//   - pdfjs annotation-tx3.pdf: a multiline field 733.621 high sets its first
//     line at 717.749 and the next 13.872 below.
//   - pdfjs pr12828.pdf: "Hello World" in a field 37.446 high under 0 Tf is
//     drawn at 26.267 points, its baseline at 8.978.
func TestGeneratedTextIsLaidOutAsAcrobatLaysItOut(t *testing.T) {
	t.Parallel()

	helloWidth := 5.167 // "Hello World" in Helvetica, in ems
	for _, tc := range []struct {
		name   string
		widget string
		want   []drawnRun
		tol    float64
	}{
		{"single line", "<< /Type /Annot /Subtype /Widget /FT /Tx /T (t) /V (Hello World) /DA (/Helv 12 Tf 0 g) /Rect [0 0 150 22] >>",
			[]drawnRun{{12, 2, 6.548, "Hello World"}}, 0.02},
		{"centred", "<< /Type /Annot /Subtype /Widget /FT /Tx /T (t) /V (5,25) /Q 1 /DA (/Helv 12 Tf 0 g) /Rect [0 0 52.352 17.914] >>",
			[]drawnRun{{12, 14.5, 4.505, "5,25"}}, 0.03},
		{"right", "<< /Type /Annot /Subtype /Widget /FT /Tx /T (t) /V (Hello World) /Q 2 /DA (/Helv 12 Tf 0 g) /Rect [0 0 150 22] >>",
			[]drawnRun{{12, 150 - 2 - helloWidth*12, 6.548, "Hello World"}}, 0.02},
		{"comb", "<< /Type /Annot /Subtype /Widget /FT /Tx /T (t) /V (00) /Ff 16777216 /MaxLen 9 /DA (/Helv 12 Tf 0 g) /Rect [0 0 134.051 14] >>",
			[]drawnRun{{12, (134.051/9 - 6.672) / 2, 2.548, "0"}, {12, 134.051/9 + (134.051/9-6.672)/2, 2.548, "0"}}, 0.02},
		{"multiline", "<< /Type /Annot /Subtype /Widget /FT /Tx /T (t) /V (tx annotation\rLine2) /Ff 4096 /DA (/Helv 12 Tf 0 g) /Rect [0 0 299.928 733.621] >>",
			[]drawnRun{{12, 2, 717.749, "tx annotation"}, {12, 2, 703.877, "Line2"}}, 0.02},
		{"auto size", "<< /Type /Annot /Subtype /Widget /FT /Tx /T (t) /V (Hello World) /DA (/Helv 0 Tf 0 g) /Rect [0 0 290.269 37.446] >>",
			[]drawnRun{{26.267, 2, 8.978, "Hello World"}}, 0.05},
		{"auto size fits the width", "<< /Type /Annot /Subtype /Widget /FT /Tx /T (t) /V (Hello World) /DA (/Helv 0 Tf 0 g) /Rect [0 0 64 37.446] >>",
			[]drawnRun{{60 / helloWidth, 2, 18.723 - 0.371*60/helloWidth, "Hello World"}}, 0.05},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runs := drawnRuns(t, generatedFor(t, tc.widget))
			if len(runs) != len(tc.want) {
				t.Fatalf("drew %+v, want %+v", runs, tc.want)
			}
			for i, w := range tc.want {
				g := runs[i]
				if g.text != w.text || !near(g.size, w.size, tc.tol) || !near(g.x, w.x, tc.tol) || !near(g.y, w.y, tc.tol) {
					t.Errorf("run %d is %+v, want %+v within %v", i, g, w, tc.tol)
				}
			}
		})
	}
}

// TestGeneratedMultilineWrapsAndShrinks pins a multiline value: wrapped at
// the box's width less the padding, and, under an auto size, drawn at 12
// points shrunk until every line fits the box.
func TestGeneratedMultilineWrapsAndShrinks(t *testing.T) {
	t.Parallel()

	runs := drawnRuns(t, generatedFor(t,
		"<< /Type /Annot /Subtype /Widget /FT /Tx /T (t) /V (one two three four five six seven eight) /Ff 4096 /DA (/Helv 0 Tf 0 g) /Rect [0 0 80 40] >>"))
	if len(runs) < 2 {
		t.Fatalf("drew %+v, want the value wrapped", runs)
	}
	size := runs[0].size
	if size >= 12 || size < 4 {
		t.Errorf("the auto size is %v, want 12 shrunk to fit", size)
	}
	lineHeight := 1.156 * size
	var joined []string
	for i, r := range runs {
		if r.x != 2 {
			t.Errorf("line %d starts at %v, want 2", i, r.x)
		}
		if width := measureHelvetica(r.text) * size; width > 80-4+0.01 {
			t.Errorf("line %d, %q, is %v wide, past the box", i, r.text, width)
		}
		joined = append(joined, r.text)
	}
	if last := runs[len(runs)-1].y - 0.207*size; last < 2-0.01 {
		t.Errorf("the last line's descent reaches %v, below the box", last)
	}
	if got := runs[0].y; !near(got, 40-2-lineHeight, 0.01) {
		t.Errorf("the first line sits at %v, want %v", got, 40-2-lineHeight)
	}
	if strings.Join(joined, " ") != "one two three four five six seven eight" {
		t.Errorf("the lines read %q", joined)
	}
}

// measureHelvetica returns the width of s in Helvetica, in ems.
func measureHelvetica(s string) float64 {
	widths := map[rune]float64{' ': 278, 'e': 556, 'f': 278, 'g': 556, 'h': 556, 'i': 222, 'n': 556, 'o': 556, 'r': 333, 's': 500, 't': 278, 'u': 556, 'v': 500, 'w': 722}
	total := 0.0
	for _, r := range s {
		total += widths[r]
	}
	return total / 1000
}

// TestGeneratedTextTakesTheDAColour pins that the value is drawn in the
// colour /DA sets.
func TestGeneratedTextTakesTheDAColour(t *testing.T) {
	t.Parallel()

	drawn := generatedFor(t, "<< /Type /Annot /Subtype /Widget /FT /Tx /T (t) /V (red) /DA (/Helv 9 Tf 1 0 0 rg) /Rect [0 0 150 22] >>")
	if i, j := strings.Index(drawn, "1 0 0 rg"), strings.Index(drawn, "(red) Tj"); i < 0 || j < i {
		t.Errorf("the value is not drawn in the /DA colour: %q", drawn)
	}
}

// TestGeneratedCheckMarkIsTheCaptionGlyph pins a checked box drawn as Acrobat
// draws it: the /MK /CA character, a check when it states none, in
// ZapfDingbats at the /DA colour, sized to the box inside its border and
// centred in it.
//
// # Corpus evidence
//
//   - pdfjs resetform.pdf, evaljs.pdf, bug1724918.pdf, issue14705.pdf: an
//     18-point check box with a black border draws "4" in ZapfDingbats at
//     14.532 points from 2.853 4.081.
//   - pdfjs issue13003.pdf: a 22.757 × 21.567 box draws it at 18.225 from
//     3.669 4.615.
func TestGeneratedCheckMarkIsTheCaptionGlyph(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name, widget, colour string
		want                 drawnRun
	}{
		{"check", "<< /Type /Annot /Subtype /Widget /FT /Btn /T (c) /V /Yes /AS /Yes /DA (/ZaDb 0 Tf 0 g) /MK << /BC [0] /BG [1] >> /Rect [0 0 18 18] >>",
			"0 g", drawnRun{14.532, 2.853, 4.081, "4"}},
		{"larger", "<< /Type /Annot /Subtype /Widget /FT /Btn /T (c) /V /Yes /AS /Yes /DA (/ZaDb 0 Tf 0 g) /MK << /BC [0] >> /Rect [0 0 22.7565 21.5674] >>",
			"0 g", drawnRun{18.2251, 3.6691, 4.6146, "4"}},
		{"caption and colour", "<< /Type /Annot /Subtype /Widget /FT /Btn /T (c) /V /Yes /AS /Yes /DA (/ZaDb 0 Tf 1 0 0 rg) /MK << /BC [0] /CA (8) >> /Rect [0 0 18 18] >>",
			"1 0 0 rg", drawnRun{14.532, (18 - 0.677*14.532) / 2, 4.081, "8"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			drawn := generatedFor(t, tc.widget)
			runs := drawnRuns(t, drawn)
			if len(runs) != 1 {
				t.Fatalf("drew %+v, want one character", runs)
			}
			g := runs[0]
			if g.text != tc.want.text || !near(g.size, tc.want.size, 0.1) || !near(g.x, tc.want.x, 0.1) || !near(g.y, tc.want.y, 0.1) {
				t.Errorf("drew %+v, want %+v", g, tc.want)
			}
			if i, j := strings.Index(drawn, tc.colour), strings.Index(drawn, "Tj"); i < 0 || j < i {
				t.Errorf("the mark is not drawn in %q: %q", tc.colour, drawn)
			}
		})
	}
}

// TestGeneratedListBoxMarksItsSelection pins a list box drawn as Acrobat
// draws it: its items a row each from /TI, the selected rows filled under
// their text.
//
// # Corpus evidence
//
//   - pdfjs evaljs.pdf, List Box7: 100 × 72 under /Helv 12 Tf, the rows a, b,
//     c, d at 59.612, 45.74, 31.868, 17.996, the selected d filled at
//     1 15.5117 98 13.8721 re.
func TestGeneratedListBoxMarksItsSelection(t *testing.T) {
	t.Parallel()

	const opt = "/Opt [(a) (b) (c) [(dx) (d)]]"
	for _, tc := range []struct {
		name, entries string
		rows          []drawnRun
		fills         []string
	}{
		{"one", "/V (dx)", []drawnRun{{12, 2, 59.612, "a"}, {12, 2, 45.74, "b"}, {12, 2, 31.868, "c"}, {12, 2, 17.996, "d"}},
			[]string{"1 15.512 98 13.872 re"}},
		{"top index", "/V (b) /TI 1", []drawnRun{{12, 2, 59.612, "b"}, {12, 2, 45.74, "c"}, {12, 2, 31.868, "d"}},
			[]string{"1 57.128 98 13.872 re"}},
		{"several", "/Ff 2097152 /V [(a) (c)]", []drawnRun{{12, 2, 59.612, "a"}, {12, 2, 45.74, "b"}, {12, 2, 31.868, "c"}, {12, 2, 17.996, "d"}},
			[]string{"1 57.128 98 13.872 re", "1 29.384 98 13.872 re"}},
		{"none", "", []drawnRun{{12, 2, 59.612, "a"}, {12, 2, 45.74, "b"}, {12, 2, 31.868, "c"}, {12, 2, 17.996, "d"}}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			drawn := generatedFor(t, "<< /Type /Annot /Subtype /Widget /FT /Ch /T (l) "+opt+" "+tc.entries+" /DA (/Helv 12 Tf 0 g) /Rect [0 0 100 72] >>")
			runs := drawnRuns(t, drawn)
			if len(runs) != len(tc.rows) {
				t.Fatalf("drew %+v, want %+v", runs, tc.rows)
			}
			for i, w := range tc.rows {
				if g := runs[i]; g.text != w.text || !near(g.x, w.x, 0.01) || !near(g.y, w.y, 0.01) || g.size != w.size {
					t.Errorf("row %d is %+v, want %+v", i, g, w)
				}
			}
			if got := strings.Count(drawn, " re\nf\n"); got != len(tc.fills) {
				t.Errorf("filled %d rows, want %d: %q", got, len(tc.fills), drawn)
			}
			for _, f := range tc.fills {
				if !strings.Contains(drawn, f) {
					t.Errorf("no %q in %q", f, drawn)
				}
			}
		})
	}
}

// TestFilledListBoxFlattensItsNewSelection pins that a list box set to a new
// value and then flattened shows the new selection, not the one its stored
// appearance drew.
func TestFilledListBoxFlattensItsNewSelection(t *testing.T) {
	t.Parallel()

	ctx, doc, alloc := flattenDoc(t,
		"<< /Type /Annot /Subtype /Widget /FT /Ch /T (l) /Opt [(a) (b)] /V (a) /DA (/Helv 12 Tf 0 g) /Rect [0 0 100 72] /AP << /N 6 0 R >> >>",
		"<< /Type /XObject /Subtype /Form /BBox [0 0 100 72] /Length 33 >>\nstream\n0 0 1 rg 1 57.128 98 13.872 re f\nendstream")
	if err := SetFormField(ctx, alloc, doc, "l", "b", FieldOptions{}); err != nil {
		t.Fatalf("SetFormField: %v", err)
	}
	if err := FlattenForm(ctx, alloc, doc); err != nil {
		t.Fatalf("FlattenForm: %v", err)
	}
	_, drawn := flattenedPage(t, alloc)
	if len(drawn) != 1 || !strings.Contains(drawn[0], "1 43.256 98 13.872 re") || strings.Contains(drawn[0], "57.128") {
		t.Errorf("the flattened list box does not show b selected: %q", drawn)
	}
}

// TestGeneratedBoxFollowsTheBorderStyle pins that a generated appearance
// paints the /MK box by the renderer's rule: a beveled or inset border
// strokes /BC and paints a band inside it, and the value starts past both.
//
// # Corpus evidence
//
//   - pdfjs bug1724918.pdf, evaljs.pdf, issue13003.pdf: Acrobat-written
//     widgets with /BS /S /I paint the band in 0.501953 above and 0.75293
//     below.
func TestGeneratedBoxFollowsTheBorderStyle(t *testing.T) {
	t.Parallel()

	drawn := generatedFor(t, "<< /Type /Annot /Subtype /Widget /FT /Tx /T (t) /V (Hi) /DA (/Helv 12 Tf 0 g) /BS << /W 1 /S /I >> /MK << /BC [0] /BG [1] >> /Rect [0 0 150 22] >>")
	for _, want := range []string{"0.5 0.5 m 149.5 0.5 l 149.5 21.5 l 0.5 21.5 l h S", "0.502 g 1 1 m 1 21 l 149 21 l 148 20 l 2 20 l 2 2 l h f", "0.7529 g"} {
		if !strings.Contains(drawn, want) {
			t.Errorf("the box %q does not paint %q", drawn, want)
		}
	}
	runs := drawnRuns(t, drawn)
	if len(runs) != 1 || runs[0].x != 3 {
		t.Errorf("drew %+v, want the value from x 3, past the border and its band", runs)
	}
}

// TestGeneratedCircleMarkIsADisc pins a radio button, or a check box whose
// /MK /CA names the circle, drawn as Acrobat draws it: a round box, the
// background a disc as wide as the box and the border a circle inside it,
// and the mark a disc in the /DA colour whose radius is half of what the box
// leaves inside its border, in place of the ZapfDingbats glyph.
//
// # Corpus evidence
//
//   - pdfjs bug1724918.pdf, issue14023.pdf: an 18-point radio button with an
//     inset black border fills a disc of radius 9, strokes one of 8.5 and
//     draws its dot at radius 3.5.
func TestGeneratedCircleMarkIsADisc(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name, widget string
		want         []string
	}{
		{"radio, inset", "<< /Type /Annot /Subtype /Widget /FT /Btn /Ff 49152 /T (r) /V /A /AS /A /DA (/ZaDb 0 Tf 0 g) /BS << /W 1 /S /I >> /MK << /BC [0] /BG [1] >> /Rect [0 0 18 18] >>",
			[]string{"18 9 m", "17.5 9 m", "0 g\n12.5 9 m"}},
		{"check box naming the circle, solid", "<< /Type /Annot /Subtype /Widget /FT /Btn /T (c) /V /Yes /AS /Yes /DA (/ZaDb 0 Tf 1 0 0 rg) /MK << /BC [0] /CA (l) >> /Rect [0 0 30 18] >>",
			[]string{"23.5 9 m", "1 0 0 rg\n19 9 m"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			drawn := generatedFor(t, tc.widget)
			if strings.Contains(drawn, "Tj") || strings.Contains(drawn, " re\n") {
				t.Errorf("drew a glyph or a square, want circles: %q", drawn)
			}
			for _, w := range tc.want {
				if !strings.Contains(drawn, w) {
					t.Errorf("no %q in %q", w, drawn)
				}
			}
		})
	}
}
