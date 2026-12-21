package annot

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/render/geom"
)

// synthOne collects the single annotation dict on a page, synthesising, and
// returns its appearance and content, failing when it is skipped.
func synthOne(t *testing.T, dict string) (Appearance, string) {
	t.Helper()
	apps, skips := collect(t, onePage("", "[5 0 R]", dict), Options{Synthesize: true})
	if len(apps) != 1 {
		t.Fatalf("got %d appearances, skips %v, want one synthesised", len(apps), skips)
	}
	a := apps[0]
	if !a.Synthesized {
		t.Fatal("appearance not marked synthesised")
	}
	data, err := a.Stream.Bytes(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return a, string(data)
}

// skipped reports the reason dict is left out when synthesising.
func skipped(t *testing.T, dict string) Reason {
	t.Helper()
	apps, skips := collect(t, onePage("", "[5 0 R]", dict), Options{Synthesize: true})
	if len(apps) != 0 || len(skips) != 1 {
		t.Fatalf("got %d appearances and skips %v, want one skip", len(apps), skips)
	}
	return skips[0].Reason
}

func wantIn(t *testing.T, content string, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if !strings.Contains(content, p) {
			t.Errorf("content %q lacks %q", content, p)
		}
	}
}

func TestSynthesizeOnlyWhenAsked(t *testing.T) {
	t.Parallel()
	sq := "<< /Type /Annot /Subtype /Square /Rect [10 10 90 90] /F 4 /C [1 0 0] >>"
	_, skips := collect(t, onePage("", "[5 0 R]", sq), Options{})
	if len(skips) != 1 || skips[0].Reason != ReasonNoAppearance {
		t.Fatalf("skips %v, want no-appearance without Synthesize", skips)
	}
	// An appearance the file holds is drawn as written, never rebuilt.
	apps, _ := collect(t, onePage("", "[5 0 R]",
		"<< /Type /Annot /Subtype /Square /Rect [10 10 90 90] /F 4 /AP << /N 6 0 R >> >>", form("/BBox [0 0 1 1]")),
		Options{Synthesize: true})
	if len(apps) != 1 || apps[0].Synthesized {
		t.Fatalf("apps %v, want the file's stream", apps)
	}
}

func TestSynthesizeUndrawableTypes(t *testing.T) {
	t.Parallel()
	// A FreeText holding text needs its font; a widget with no /MK or a
	// value shows what a font draws.
	for _, dict := range []string{
		"<< /Type /Annot /Subtype /FreeText /Rect [10 10 90 90] /F 4 /C [1 0 0] /Contents (Hi) >>",
		"<< /Type /Annot /Subtype /Widget /FT /Tx /V (Hi) /Rect [10 10 90 90] /F 4 /MK << /BC [1 0 0] >> >>",
		"<< /Type /Annot /Subtype /Widget /FT /Btn /AS /Yes /Rect [10 10 90 90] /F 4 /MK << /BC [1 0 0] >> >>",
		"<< /Type /Annot /Subtype /Widget /FT /Btn /Ff 65536 /Rect [10 10 90 90] /F 4 /MK << /BC [1 0 0] /CA (Go) >> >>",
		"<< /Type /Annot /Subtype /Widget /Rect [10 10 90 90] /F 4 /MK << /BC [1 0 0] >> >>",
	} {
		if r := skipped(t, dict); r != ReasonNoAppearance {
			t.Errorf("%s: reason %v, want no-appearance", dict, r)
		}
	}
	for _, subtype := range []string{"Stamp", "Sound", "Widget", "Caret", "Movie"} {
		dict := fmt.Sprintf("<< /Type /Annot /Subtype /%s /Rect [10 10 90 90] /F 4 /C [1 0 0] >>", subtype)
		if r := skipped(t, dict); r != ReasonNoAppearance {
			t.Errorf("%s: reason %v, want no-appearance", subtype, r)
		}
	}
}

func TestSynthesizeSquare(t *testing.T) {
	t.Parallel()
	a, c := synthOne(t, "<< /Type /Annot /Subtype /Square /Rect [10 10 90 90] /F 4 /C [1 0 0] /IC [0 0 1] /BS << /W 4 /S /D /D [4 2] >> /NM (x) >>")
	// The stroke is centred half a width inside /Rect (12.5.6.8).
	wantIn(t, c, "1 0 0 RG", "0 0 1 rg", "4 w", "[4 2] 0 d", "12 12 m 88 12 l 88 88 l 12 88 l h B")
	if a.BBox != (geom.Rect{Min: geom.Point{X: 10, Y: 10}, Max: geom.Point{X: 90, Y: 90}}) {
		t.Errorf("BBox %v, want /Rect", a.BBox)
	}
	if a.A != geom.Identity || a.FormMatrix != geom.Identity {
		t.Errorf("A %v, form %v: want identities", a.A, a.FormMatrix)
	}
}

func TestSynthesizeEmptyBorderColourAndWidth(t *testing.T) {
	t.Parallel()
	// An empty /C strokes black, as poppler 26.11.0 and PDF.js draw it.
	for _, dict := range []string{
		"<< /Type /Annot /Subtype /Square /Rect [10 10 90 90] /C [] >>",
		"<< /Type /Annot /Subtype /Circle /Rect [10 10 90 90] /C [] >>",
		"<< /Type /Annot /Subtype /Line /Rect [10 10 90 90] /L [10 10 90 90] /C [] >>",
		"<< /Type /Annot /Subtype /Polygon /Rect [10 10 90 90] /Vertices [10 10 90 10 50 90] /C [] >>",
		"<< /Type /Annot /Subtype /Ink /Rect [10 10 90 90] /InkList [[10 10 90 90]] /C [] >>",
	} {
		_, c := synthOne(t, dict)
		wantIn(t, c, "0 G", "1 w")
	}
	// A Line, PolyLine or Ink of width 0 is a hairline in /C.
	for _, dict := range []string{
		"<< /Type /Annot /Subtype /Line /Rect [10 10 90 90] /L [10 10 90 90] /C [1 0 0] /Border [0 0 0] >>",
		"<< /Type /Annot /Subtype /PolyLine /Rect [10 10 90 90] /Vertices [10 10 90 10 50 90] /C [1 0 0] /BS << /W 0 >> >>",
		"<< /Type /Annot /Subtype /Ink /Rect [10 10 90 90] /InkList [[10 10 90 90]] /C [1 0 0] /Border [0 0 0] >>",
	} {
		_, c := synthOne(t, dict)
		wantIn(t, c, "1 0 0 RG", "0 w", " S\n")
	}
	// A Polygon, Square or Circle of width 0 strokes nothing.
	for _, dict := range []string{
		"<< /Type /Annot /Subtype /Polygon /Rect [10 10 90 90] /Vertices [10 10 90 10 50 90] /C [1 0 0] /Border [0 0 0] /IC [0 0 1] >>",
		"<< /Type /Annot /Subtype /Square /Rect [10 10 90 90] /C [1 0 0] /Border [0 0 0] /IC [0 0 1] >>",
	} {
		_, c := synthOne(t, dict)
		if strings.Contains(c, " S\n") || strings.Contains(c, " B\n") {
			t.Errorf("content %q strokes a border of width 0", c)
		}
	}
}

func TestSynthesizeSquareRD(t *testing.T) {
	t.Parallel()
	// /RD [left top right bottom] insets the square; with a border of
	// width 0 nothing is stroked, so the fill reaches the inset box's edge.
	_, c := synthOne(t, "<< /Type /Annot /Subtype /Square /Rect [10 10 90 90] /F 4 /C [1 0 0] /Border [0 0 0] /IC [0.5] /RD [5 10 15 20] >>")
	wantIn(t, c, "0.5 g", "15 30 m 75 30 l 75 80 l 15 80 l h f")
	if strings.Contains(c, " S\n") || strings.Contains(c, "B\n") {
		t.Errorf("content %q strokes a border of width 0", c)
	}
	// An /RD wider than the rectangle is ignored.
	_, c = synthOne(t, "<< /Type /Annot /Subtype /Square /Rect [10 10 90 90] /F 4 /IC [0 0 0 1] /Border [0 0 0] /RD [50 0 50 0] >>")
	wantIn(t, c, "0 0 0 1 k", "10 10 m 90 10 l")
}

func TestSynthesizeCircleOpacity(t *testing.T) {
	t.Parallel()
	a, c := synthOne(t, "<< /Type /Annot /Subtype /Circle /Rect [0 0 40 20] /F 4 /CA 0.5 /C [0 1 0] >>")
	if c != "/GS0 gs /Fm0 Do" {
		t.Fatalf("content %q, want the group painted through GS0", c)
	}
	gs, _ := a.Resources["ExtGState"].(ast.PdfDict)
	g0, _ := gs["GS0"].(ast.PdfDict)
	if g0["CA"] != ast.PdfReal(0.5) || g0["BM"] != ast.PdfName("Normal") {
		t.Errorf("GS0 %v, want CA 0.5 and the Normal blend mode", g0)
	}
	xo, _ := a.Resources["XObject"].(ast.PdfDict)
	inner, ok := xo["Fm0"].(ast.PdfStream)
	if !ok || inner.Dict["Group"] == nil {
		t.Fatalf("Fm0 %v, want a transparency group", xo["Fm0"])
	}
	data, _ := inner.Bytes(context.Background())
	// The ellipse is inscribed half a width inside, radii 19.5 and 9.5.
	wantIn(t, string(data), "0 1 0 RG", "39.5 10 m", "S\n")
}

func TestSynthesizeLine(t *testing.T) {
	t.Parallel()
	a, c := synthOne(t, "<< /Type /Annot /Subtype /Line /Rect [0 0 1 1] /F 4 /L [10 50 90 50] /BS << /W 2 >> "+
		"/LE [/ClosedArrow /None] /IC [1 0 0] /LL 10 /LLE 5 /LLO 3 >>")
	// A closed arrow 12 units long (6 widths) pulls the start back by 12;
	// the line moves up by /LL; leader lines run from /LLO to /LL + /LLE.
	wantIn(t, c, "0 G", "1 0 0 rg", "2 w", "22 60 m 90 60 l S", "10 53 m 10 65 l S", "90 53 m 90 65 l S", "h B")
	// The box grows past the stale /Rect to hold the drawing.
	if a.BBox.Max.X < 90 || a.BBox.Max.Y < 65 {
		t.Errorf("BBox %v does not hold the line", a.BBox)
	}
}

func TestSynthesizePolys(t *testing.T) {
	t.Parallel()
	_, c := synthOne(t, "<< /Type /Annot /Subtype /Polygon /Rect [0 0 100 100] /F 4 /Vertices [10 10 90 10 50 90] /IC [0 0 1] >>")
	wantIn(t, c, "10 10 m 90 10 l 50 90 l h B")
	_, c = synthOne(t, "<< /Type /Annot /Subtype /PolyLine /Rect [0 0 100 100] /F 4 /Vertices [10 10 50 10 50 90] /LE [/None /Square] >>")
	// The square ending, 6 units, pulls the last segment back.
	wantIn(t, c, "10 10 m 50 10 l 50 84 l S")
	if r := skipped(t, "<< /Type /Annot /Subtype /Polygon /Rect [0 0 100 100] /F 4 /Vertices [10 10 (x) 10] >>"); r != ReasonNoAppearance {
		t.Errorf("malformed /Vertices: reason %v", r)
	}
}

func TestSynthesizeInk(t *testing.T) {
	t.Parallel()
	_, c := synthOne(t, "<< /Type /Annot /Subtype /Ink /Rect [0 0 100 100] /F 4 /C [0 0 1] /InkList [[10 10 20 30 30 10] [5 5 6 6]] >>")
	wantIn(t, c, "0 0 1 RG", "10 10 m 20 30 l 30 10 l S", "5 5 m 6 6 l S")

	// A list past maxSynthPoints is not drawn.
	var b strings.Builder
	b.WriteString("[[")
	for range maxSynthPoints + 1 {
		b.WriteString("1 2 ")
	}
	b.WriteString("]]")
	if r := skipped(t, "<< /Type /Annot /Subtype /Ink /Rect [0 0 100 100] /F 4 /InkList "+b.String()+" >>"); r != ReasonNoAppearance {
		t.Errorf("oversized /InkList: reason %v", r)
	}
}

func TestSynthesizeMarkup(t *testing.T) {
	t.Parallel()
	quad := "/QuadPoints [10 20 90 20 10 10 90 10]"
	a, c := synthOne(t, "<< /Type /Annot /Subtype /Highlight /Rect [10 10 90 20] /F 4 "+quad+" >>")
	// No /C: Acrobat's yellow, painted in Multiply.
	gs, _ := a.Resources["ExtGState"].(ast.PdfDict)
	if g0, _ := gs["GS0"].(ast.PdfDict); g0["BM"] != ast.PdfName("Multiply") {
		t.Errorf("GS0 %v, want Multiply", g0)
	}
	xo, _ := a.Resources["XObject"].(ast.PdfDict)
	inner, _ := xo["Fm0"].(ast.PdfStream)
	data, _ := inner.Bytes(context.Background())
	wantIn(t, string(data), "1 1 0 rg", "10 10 m 7.5 12.5 7.5 17.5 10 20 c 90 20 l 92.5 17.5 92.5 12.5 90 10 c h f")
	if c != "/GS0 gs /Fm0 Do" {
		t.Errorf("content %q", c)
	}

	_, c = synthOne(t, "<< /Type /Annot /Subtype /Underline /Rect [10 10 90 20] /F 4 /BS << /W 5 >> "+quad+" >>")
	// Table 179 has no /BS: one unit wide whatever it says.
	wantIn(t, c, "0 G", "1 w", "10 10 m 90 10 l S")
	_, c = synthOne(t, "<< /Type /Annot /Subtype /StrikeOut /Rect [10 10 90 20] /F 4 /C [1 0 0] "+quad+" >>")
	wantIn(t, c, "10 15 m 90 15 l S")
	_, c = synthOne(t, "<< /Type /Annot /Subtype /Squiggly /Rect [10 10 90 20] /F 4 /C [1 0 0] "+quad+" >>")
	wantIn(t, c, "10 11.6667 m 12 10 l 14 11.6667 l")

	if r := skipped(t, "<< /Type /Annot /Subtype /Highlight /Rect [10 10 90 20] /F 4 /QuadPoints [1 2 3] >>"); r != ReasonNoAppearance {
		t.Errorf("short /QuadPoints: reason %v", r)
	}
}

func TestSynthesizeSquiggleBounded(t *testing.T) {
	t.Parallel()
	a, _ := synthOne(t, "<< /Type /Annot /Subtype /Squiggly /Rect [0 0 1 1] /F 4 /QuadPoints [0 10 1000000000 10 0 0 1000000000 0] >>")
	data, _ := a.Stream.Bytes(context.Background())
	if n := strings.Count(string(data), " l "); n > maxSquiggleSteps+1 {
		t.Errorf("%d zig-zag segments, want at most %d", n, maxSquiggleSteps+1)
	}
}

func TestSynthesizeLink(t *testing.T) {
	t.Parallel()
	// No /Border and no /BS: a solid black border one unit wide (Table 164).
	_, c := synthOne(t, "<< /Type /Annot /Subtype /Link /Rect [10 10 90 30] >>")
	wantIn(t, c, "0 G", "1 w", "10 10 m 90 10 l 90 30 l 10 30 l h S")
	_, c = synthOne(t, "<< /Type /Annot /Subtype /Link /Rect [10 10 90 30] /C [0.5] /Border [0 0 2 [3 1]] >>")
	wantIn(t, c, "0.5 G", "2 w", "[3 1] 0 d")
	_, c = synthOne(t, "<< /Type /Annot /Subtype /Link /Rect [10 10 90 30] /Border [0 0 1] /BS << /W 3 /S /U >> >>")
	wantIn(t, c, "3 w", "10 10 m 90 10 l S")
	for _, dict := range []string{
		"<< /Type /Annot /Subtype /Link /Rect [10 10 90 30] /Border [0 0 0] >>",
		"<< /Type /Annot /Subtype /Link /Rect [10 10 90 30] /C [] >>",
		"<< /Type /Annot /Subtype /Link /Rect [10 10 90 30] /Border [0 0 (w)] >>",
	} {
		if r := skipped(t, dict); r != ReasonNoAppearance {
			t.Errorf("%s: reason %v, want nothing drawn", dict, r)
		}
	}
}

func TestSynthesizeTextIcon(t *testing.T) {
	t.Parallel()
	// The icon hangs 24 units square from the upper-left corner of /Rect
	// (12.5.6.4, Table 165), whatever /Rect's size, and keeps upright and
	// unzoomed (12.5.6.4).
	a, c := synthOne(t, "<< /Type /Annot /Subtype /Text /Rect [10 50 15 60] /C [1 1 0] >>")
	want := geom.Rect{Min: geom.Point{X: 10, Y: 36}, Max: geom.Point{X: 34, Y: 60}}
	if a.BBox != want || a.Rect.Max.Y != 60 {
		t.Errorf("BBox %v, want the icon square %v", a.BBox, want)
	}
	if !a.NoRotate || !a.NoZoom {
		t.Errorf("NoRotate %v, NoZoom %v: a Text icon keeps both", a.NoRotate, a.NoZoom)
	}
	// /C fills the background; a light one takes a black symbol.
	wantIn(t, c, "0 G", "1 1 0 rg", "1.5 w", " B\n")

	// Every name of Table 172 draws its own symbol; an unknown name and no
	// name draw the Note.
	symbols := map[string]string{}
	for _, name := range []string{"Comment", "Key", "Note", "Help", "NewParagraph", "Paragraph", "Insert"} {
		_, c := synthOne(t, "<< /Type /Annot /Subtype /Text /Rect [0 0 24 24] /Name /"+name+" >>")
		for other, oc := range symbols {
			if oc == c {
				t.Errorf("%s draws as %s", name, other)
			}
		}
		symbols[name] = c
	}
	for _, dict := range []string{
		"<< /Type /Annot /Subtype /Text /Rect [0 0 24 24] /Name /Bogus >>",
		"<< /Type /Annot /Subtype /Text /Rect [0 0 24 24] >>",
		"<< /Type /Annot /Subtype /Text /Rect [0 0 24 24] /Name (Key) >>",
	} {
		if _, c := synthOne(t, dict); c != symbols["Note"] {
			t.Errorf("%s: content %q, want the Note icon", dict, c)
		}
	}
	// No /C paints no background: nothing fills but the symbol's dot.
	if strings.Contains(symbols["Note"], " B\n") || strings.Contains(symbols["Note"], " rg") {
		t.Errorf("Note with no /C: content %q paints a background", symbols["Note"])
	}

	// A dark background takes a white symbol, the dot of Help included.
	_, c = synthOne(t, "<< /Type /Annot /Subtype /Text /Rect [0 0 24 24] /Name /Help /C [0 0 0.5] >>")
	wantIn(t, c, "1 G", "0 0 0.5 rg", "1 g ")

	// /CA paints the icon through a group.
	_, c = synthOne(t, "<< /Type /Annot /Subtype /Text /Rect [0 0 24 24] /CA 0.25 >>")
	if c != "/GS0 gs /Fm0 Do" {
		t.Errorf("content %q, want the group painted through GS0", c)
	}
}

func TestSynthesizeFileAttachmentIcon(t *testing.T) {
	t.Parallel()
	// The icon fills /Rect: its square stretches over it (12.5.5).
	a, c := synthOne(t, "<< /Type /Annot /Subtype /FileAttachment /Rect [10 10 58 34] >>")
	want := geom.Rect{Min: geom.Point{X: 10, Y: 10}, Max: geom.Point{X: 58, Y: 34}}
	if a.BBox != want {
		t.Errorf("BBox %v, want /Rect %v", a.BBox, want)
	}
	// The stroke scales with the smaller side; no /C paints no background.
	wantIn(t, c, "0 G", "1.5 w")
	if strings.Contains(c, " rg") {
		t.Errorf("content %q paints a background with no /C", c)
	}

	// Each name of Table 187 draws its own symbol; an unknown name and no
	// name draw the PushPin.
	symbols := map[string]string{}
	for _, name := range []string{"PushPin", "Paperclip", "Graph", "Tag"} {
		_, c := synthOne(t, "<< /Type /Annot /Subtype /FileAttachment /Rect [0 0 24 24] /Name /"+name+" >>")
		for other, oc := range symbols {
			if oc == c {
				t.Errorf("%s draws as %s", name, other)
			}
		}
		symbols[name] = c
	}
	if _, c := synthOne(t, "<< /Type /Annot /Subtype /FileAttachment /Rect [0 0 24 24] /Name /Bogus >>"); c != symbols["PushPin"] {
		t.Errorf("an unknown name: content %q, want the PushPin icon", c)
	}

	// A dark /C takes a white symbol.
	_, c = synthOne(t, "<< /Type /Annot /Subtype /FileAttachment /Rect [0 0 24 24] /Name /Paperclip /C [1 0 0] >>")
	wantIn(t, c, "1 G", "1 0 0 rg")
}

func TestSynthesizeEmptyFreeText(t *testing.T) {
	t.Parallel()
	// The frame is stroked in /DA's colour inside /Rect and filled with /C;
	// /IC is not read.
	_, c := synthOne(t, "<< /Type /Annot /Subtype /FreeText /Rect [10 10 90 50] /DA (/Helv 12 Tf 0.5 g 1 0 0 rg) /C [0 0 1] /IC [0 1 0] /BS << /W 2 >> >>")
	wantIn(t, c, "1 0 0 RG", "0 0 1 rg", "2 w", "11 11 m 89 11 l 89 49 l 11 49 l h B")
	if strings.Contains(c, "0 1 0") {
		t.Errorf("content %q reads /IC", c)
	}
	// No /DA strokes black.
	_, c = synthOne(t, "<< /Type /Annot /Subtype /FreeText /Rect [10 10 90 50] /Contents () >>")
	wantIn(t, c, "0 G", "1 w", " S")
	// No border and no /C draws nothing.
	if r := skipped(t, "<< /Type /Annot /Subtype /FreeText /Rect [10 10 90 50] /Border [0 0 0] >>"); r != ReasonNoAppearance {
		t.Errorf("reason %v, want nothing drawn", r)
	}
}

func TestSynthesizeEmptyFieldBox(t *testing.T) {
	t.Parallel()
	// /BG fills /Rect; /BC strokes inside it at the /BS width.
	_, c := synthOne(t, "<< /Type /Annot /Subtype /Widget /FT /Tx /Rect [10 10 90 30] /BS << /W 2 >> /MK << /BC [1 0 0] /BG [0.9] >> >>")
	wantIn(t, c, "0.9 g", "1 0 0 RG", "2 w", "11 11 m 89 11 l 89 29 l 11 29 l h S")
	// With neither /BS nor /Border the border is solid and 1 wide (Tables 164
	// and 166), as Acrobat draws it.
	_, c = synthOne(t, "<< /Type /Annot /Subtype /Widget /FT /Tx /Rect [10 10 90 30] /MK << /BC [1 0 0] /BG [0.9] >> >>")
	wantIn(t, c, "1 0 0 RG 1 w", "10.5 10.5 m 89.5 10.5 l 89.5 29.5 l 10.5 29.5 l h S")
	// A beveled border strokes /BC, then a band inside it, white on the top
	// and left and /BG darkened on the bottom and right; an inset one paints
	// the band in Acrobat's greys.
	_, c = synthOne(t, "<< /Type /Annot /Subtype /Widget /FT /Tx /Rect [10 10 90 30] /BS << /W 2 /S /B >> /MK << /BC [1 0 0] /BG [0 0 1] >> >>")
	wantIn(t, c, "11 11 m 89 11 l 89 29 l 11 29 l h S", "1 g 12 12 m 12 28 l 88 28 l", "0 0 0.5 rg 12 12 m 88 12 l")
	_, c = synthOne(t, "<< /Type /Annot /Subtype /Widget /FT /Tx /Rect [10 10 90 30] /BS << /W 2 /S /I >> /MK << /BC [1 0 0] >> >>")
	wantIn(t, c, "11 11 m 89 11 l 89 29 l 11 29 l h S", "0.502 g 12 12 m 12 28 l", "0.7529 g 12 12 m 88 12 l")
	// A dashed border dashes the frame; an underline strokes the bottom edge
	// inside the box.
	_, c = synthOne(t, "<< /Type /Annot /Subtype /Widget /FT /Tx /Rect [10 10 90 30] /BS << /S /D >> /MK << /BC [0] >> >>")
	wantIn(t, c, "[3] 0 d", "10.5 10.5 m 89.5 10.5 l")
	_, c = synthOne(t, "<< /Type /Annot /Subtype /Widget /FT /Tx /Rect [10 10 90 30] /BS << /S /U /W 2 >> /MK << /BC [0] >> >>")
	wantIn(t, c, "10 11 m 90 11 l S")
	// An inherited /FT, an off check box, a bare push button and a
	// signature field draw their box.
	for _, dict := range []string{
		"<< /Type /Annot /Subtype /Widget /Parent << /FT /Ch >> /Rect [10 10 90 30] /BS << >> /MK << /BC [0] >> >>",
		"<< /Type /Annot /Subtype /Widget /FT /Btn /AS /Off /Rect [10 10 30 30] /MK << /BG [1 1 0] >> >>",
		"<< /Type /Annot /Subtype /Widget /FT /Btn /Ff 65536 /Rect [10 10 90 30] /MK << /BG [0.8] >> >>",
		"<< /Type /Annot /Subtype /Widget /FT /Sig /Rect [10 10 90 30] /MK << /BG [0.8] >> >>",
	} {
		synthOne(t, dict)
	}
}

// TestSynthesizeRoundButtonBox pins the box of an off radio button, or of a
// check box whose /MK /CA names the circle, drawn round as Acrobat draws it:
// /BG a disc as wide as the shorter side, /BC a circle half the border's
// width inside it, and the bands of an inset border half rings one width
// further in, the light one on the top left. A check box with another mark,
// or with an underline border, keeps the square box.
//
// # Corpus evidence
//
//   - pdfjs bug1724918.pdf, issue14023.pdf: Acrobat's off radio buttons, 18
//     points square with an inset black border.
func TestSynthesizeRoundButtonBox(t *testing.T) {
	t.Parallel()
	_, c := synthOne(t, "<< /Type /Annot /Subtype /Widget /FT /Btn /Ff 49152 /AS /Off /Rect [10 10 40 28] /BS << /S /I >> /MK << /BC [0] /BG [1] >> >>")
	wantIn(t, c, "1 g 34 19 m", "0 G", "33.5 19 m", "S", "0.502 g 30.6569 24.6569 m", "0.7529 g 19.3431 13.3431 m")
	if strings.Contains(c, " l h S") {
		t.Errorf("content %q strokes a square frame", c)
	}
	_, c = synthOne(t, "<< /Type /Annot /Subtype /Widget /Parent << /FT /Btn >> /AS /Off /Rect [10 10 28 28] /MK << /BC [0] /CA (l) >> >>")
	wantIn(t, c, "27.5 19 m")
	for _, dict := range []string{
		"<< /Type /Annot /Subtype /Widget /FT /Btn /AS /Off /Rect [10 10 28 28] /MK << /BC [0] >> >>",
		"<< /Type /Annot /Subtype /Widget /FT /Btn /Ff 49152 /AS /Off /Rect [10 10 28 28] /BS << /S /U >> /MK << /BC [0] >> >>",
	} {
		_, c = synthOne(t, dict)
		if !strings.Contains(c, " l ") {
			t.Errorf("content %q is not the square box", c)
		}
	}
}

func TestSynthesizeKeepsFlags(t *testing.T) {
	t.Parallel()
	if r := skipped(t, "<< /Type /Annot /Subtype /Square /Rect [10 10 90 90] /F 2 /C [1 0 0] >>"); r != ReasonHidden {
		t.Errorf("hidden square: reason %v", r)
	}
	a, _ := synthOne(t, "<< /Type /Annot /Subtype /Square /Rect [10 10 90 90] /F 20 /OC 6 0 R /C [1 0 0] >>")
	if !a.NoRotate || a.OC == nil || a.Subtype != "Square" || a.Ref.ObjectNum != 5 {
		t.Errorf("appearance %+v lost the annotation's flags, /OC or reference", a)
	}
}

// TestSynthesizeReadsABoxlessAppearanceAsAbsent pins that an appearance
// stream with no usable /BBox is not drawn, and that a widget holding one is
// drawn as one with no appearance: its /MK box. Without synthesis it is
// skipped as a bad form.
func TestSynthesizeReadsABoxlessAppearanceAsAbsent(t *testing.T) {
	t.Parallel()

	widget := annot("Widget", 4, "<< /N << /Off 6 0 R >> >>", "/FT /Btn /AS /Off /MK << /BC [0] /BG [0.9] >>")
	apps, skips := collect(t, onePage("", "[5 0 R]", widget, streamObj("", redForm)), Options{Synthesize: true})
	if len(apps) != 1 || !apps[0].Synthesized {
		t.Fatalf("apps %+v skips %v, want the /MK box synthesised", apps, skips)
	}
	data, err := apps[0].Stream.Bytes(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	wantIn(t, string(data), "0.9 g", "0 G 1 w")
	_, skips = collect(t, onePage("", "[5 0 R]", widget, streamObj("", redForm)), Options{})
	if len(skips) != 1 || skips[0].Reason != ReasonBadForm {
		t.Errorf("skips %v without synthesis, want one bad form", skips)
	}
}
