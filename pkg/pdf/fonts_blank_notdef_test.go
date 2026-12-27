package pdf

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/draw"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typography/fontbuild"
	"github.com/gotenberg/litho/pkg/models"
)

// blankStubPDF builds a scan's text layer: two HiddenHorzOCR fonts that share
// one program of .notdef alone, whose charstring is notdef, over a page whose
// content is content. descriptor adds entries to the font descriptor.
func blankStubPDF(content string, notdef []byte, descriptor string) []byte {
	stream := func(entries string, data []byte) string {
		return fmt.Sprintf("<< /Length %d %s >>\nstream\n%s\nendstream", len(data), entries, data)
	}
	toUnicode := `/CIDInit /ProcSet findresource begin
12 dict begin
begincmap
/CIDSystemInfo << /Registry (Adobe) /Ordering (UCS) /Supplement 0 >> def
/CMapName /TestToUnicode def
/CMapType 2 def
1 begincodespacerange
<0000> <FFFF>
endcodespacerange
3 beginbfchar
<0041> <0041>
<0042> <0042>
<25A1> <0058>
endbfchar
endcmap
CMapName currentdict /CMap defineresource pop
end
end
`
	font := "<< /Type /Font /Subtype /Type0 /BaseFont /HiddenHorzOCR /Encoding /Identity-H /DescendantFonts [7 0 R] /ToUnicode 10 0 R >>"
	return buildPDF([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Resources << /Font << /F1 5 0 R /F2 6 0 R >> >> /Contents 4 0 R >>",
		stream("", []byte(content)),
		font,
		font,
		"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /HiddenHorzOCR /FontDescriptor 8 0 R /DW 1000 /W [65 [600 550]] /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> >>",
		"<< /Type /FontDescriptor /FontName /HiddenHorzOCR /Flags 4 /FontBBox [0 0 1000 1000] /Ascent 800 /Descent -200 /CapHeight 700 /ItalicAngle 0 /StemV 80 /FontFile3 9 0 R " + descriptor + " >>",
		stream("/Subtype /CIDFontType0C", fontbuild.CIDStub(notdef)),
		stream("", []byte(toUnicode)),
		// A /CIDSet that lists .notdef alone, as the program does.
		stream("", []byte{0x80}),
	})
}

// notdefClauses state, in each standard but PDF/A-1, that text shows no .notdef
// glyph.
var notdefClauses = map[string]bool{"6.2.11.8": true, "6.2.10.9": true, "7.21.8": true, "8.4.5.9": true}

// countNotdef counts the text showing .notdef, or at PDF/A-1 the visible text
// showing a glyph its font lacks.
func countNotdef(violations []models.Violation) int {
	n := 0
	for _, v := range violations {
		if notdefClauses[v.Clause] && strings.Contains(v.Description+v.Context, ".notdef") || v.Clause == "6.3.5" && v.TestNumber == 1 {
			n++
		}
	}
	return n
}

// TestRemediate_BlankNotdef pins that remediation gives the text layer of a
// scan the glyphs its font lacks, whatever the rendering mode, without changing
// the text nor what the page draws, and leaves a .notdef that draws alone.
func TestRemediate_BlankNotdef(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	const (
		invisible = "BT /F1 12 Tf 3 Tr 100 100 Td <0041004225A1> Tj ET"
		both      = invisible + " BT /F2 12 Tf 0 Tr 20 50 Td <00420041> Tj ET"
	)
	endchar := []byte{14}
	// A box: 0 0 rmoveto 500 hlineto 500 vlineto -500 hlineto endchar.
	box := []byte{139, 139, 21, 28, 1, 244, 6, 28, 1, 244, 7, 28, 254, 12, 6, 14}

	for name, tc := range map[string]struct {
		data     []byte
		visible  bool
		residual bool
	}{
		"invisible text":               {data: blankStubPDF(invisible, endchar, "")},
		"a visible use of the program": {data: blankStubPDF(both, endchar, ""), visible: true},
		"a CIDSet":                     {data: blankStubPDF(invisible, endchar, "/CIDSet 11 0 R")},
		"a .notdef that draws":         {data: blankStubPDF(both, box, ""), visible: true, residual: true},
	} {
		profiles := []string{string(models.PDFA2b), string(models.PDFA3u), string(models.PDFA4), string(models.PDFUA1), string(models.PDFUA2)}
		if tc.visible {
			profiles = append(profiles, string(models.PDFA1b))
		}
		for _, profile := range profiles {
			t.Run(name+" "+profile, func(t *testing.T) {
				t.Parallel()
				before, r := inspectBlankNotdef(t, tc.data, profile)
				if before.notdef == 0 {
					t.Fatal("the source shows no .notdef glyph")
				}

				w := NewWriter(r)
				t.Cleanup(func() { _ = w.Close() })
				var report *models.RemediationReport
				var err error
				if strings.HasPrefix(profile, "PDF/UA") {
					report, err = w.RemediatePDFUA(ctx, models.PDFUAProfile(profile))
				} else {
					report, err = w.RemediatePDFA(ctx, models.PDFAProfile(profile))
				}
				if err != nil {
					t.Fatalf("remediating: %v", err)
				}
				if len(report.RolledBack) != 0 {
					t.Errorf("rolled back: %v", report.RolledBack)
				}
				var out bytes.Buffer
				if err := w.WriteTo(ctx, &out); err != nil {
					t.Fatalf("WriteTo: %v", err)
				}

				after, _ := inspectBlankNotdef(t, out.Bytes(), profile)
				if got := after.notdef > 0; got != tc.residual {
					t.Errorf("%d .notdef violations left, want some: %t", after.notdef, tc.residual)
				}
				if after.text != before.text {
					t.Errorf("text = %q, want %q", after.text, before.text)
				}
				if !bytes.Equal(after.pixels, before.pixels) {
					t.Error("the page draws otherwise")
				}
			})
		}
	}
}

// blankNotdefState is what [TestRemediate_BlankNotdef] compares.
type blankNotdefState struct {
	notdef int
	text   string
	pixels []byte
}

func inspectBlankNotdef(t *testing.T, data []byte, profile string) (blankNotdefState, *Reader) {
	t.Helper()
	ctx := context.Background()
	r, err := Open(ctx, bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })

	var s blankNotdefState
	var violations []models.Violation
	if strings.HasPrefix(profile, "PDF/UA") {
		violations, err = r.ValidatePDFUAReport(ctx, models.PDFUAProfile(profile))
	} else {
		violations, err = r.ValidatePDFAReport(ctx, models.PDFAProfile(profile))
	}
	if err != nil {
		t.Fatalf("validating: %v", err)
	}
	s.notdef = countNotdef(violations)
	if s.text, err = r.ExtractText(ctx, 1, WithInvisibleText()); err != nil {
		t.Fatalf("ExtractText: %v", err)
	}
	err = r.RenderPage(ctx, 1, func(img image.Image) error {
		rgba := image.NewRGBA(img.Bounds())
		draw.Draw(rgba, rgba.Bounds(), img, img.Bounds().Min, draw.Src)
		s.pixels = rgba.Pix
		return nil
	})
	if err != nil {
		t.Fatalf("RenderPage: %v", err)
	}
	return s, r
}

// TestRemediate_BlankNotdefUseCMapPart1 pins that PDF/A-1b remediation adds
// blank glyphs for both the CIDs an embedded CMap maps directly and those it
// inherits through a named /UseCMap that cmap-flatten embeds in the same
// round. Synthesizing only the direct CIDs in round 1 leaves the program with
// more than one charstring, so round 2 refuses to add the inherited ones.
func TestRemediate_BlankNotdefUseCMapPart1(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	stream := func(entries string, data []byte) string {
		return fmt.Sprintf("<< /Length %d %s >>\nstream\n%s\nendstream", len(data), entries, data)
	}
	const content = "BT /F1 12 Tf 3 Tr 100 100 Td <00012422> Tj ET BT /F1 12 Tf 0 Tr 20 50 Td <00012422> Tj ET"
	const outerCMap = `/CIDInit /ProcSet findresource begin
12 dict begin
begincmap
/CIDSystemInfo 3 dict dup begin /Registry (Adobe) def /Ordering (Japan1) def /Supplement 1 def end def
/CMapName /OuterCMap def
/CMapType 1 def
/WMode 0 def
1 begincodespacerange
<0001> <0002>
endcodespacerange
1 begincidchar
<0001> 1
endcidchar
endcmap
CMapName currentdict /CMap defineresource pop
end
end
`
	const toUnicode = `/CIDInit /ProcSet findresource begin
12 dict begin
begincmap
/CIDSystemInfo << /Registry (Adobe) /Ordering (UCS) /Supplement 0 >> def
/CMapName /TestToUnicode def
/CMapType 2 def
1 begincodespacerange
<0000> <FFFF>
endcodespacerange
2 beginbfchar
<0001> <0041>
<2422> <3042>
endbfchar
endcmap
CMapName currentdict /CMap defineresource pop
end
end
`
	data := buildPDF([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Resources << /Font << /F1 5 0 R >> >> /Contents 4 0 R >>",
		stream("", []byte(content)),
		"<< /Type /Font /Subtype /Type0 /BaseFont /HiddenHorzOCR /Encoding 6 0 R /DescendantFonts [7 0 R] /ToUnicode 10 0 R >>",
		stream("/Type /CMap /CMapName /OuterCMap /WMode 0 /UseCMap /H /CIDSystemInfo << /Registry (Adobe) /Ordering (Japan1) /Supplement 1 >>", []byte(outerCMap)),
		"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /HiddenHorzOCR /FontDescriptor 8 0 R /DW 1000 /W [1 [500]] /CIDSystemInfo << /Registry (Adobe) /Ordering (Japan1) /Supplement 1 >> >>",
		"<< /Type /FontDescriptor /FontName /HiddenHorzOCR /Flags 4 /FontBBox [0 0 1000 1000] /Ascent 800 /Descent -200 /CapHeight 700 /ItalicAngle 0 /StemV 80 /FontFile3 9 0 R >>",
		stream("/Subtype /CIDFontType0C", fontbuild.CIDStub([]byte{14})),
		stream("", []byte(toUnicode)),
	})

	before, r := inspectBlankNotdef(t, data, string(models.PDFA1b))
	if before.notdef != 2 {
		t.Fatalf("precondition: %d missing-glyph violations, want 2", before.notdef)
	}

	w := NewWriter(r)
	t.Cleanup(func() { _ = w.Close() })
	report, err := w.RemediatePDFA(ctx, models.PDFA1b)
	if err != nil {
		t.Fatalf("RemediatePDFA: %v", err)
	}
	if len(report.RolledBack) != 0 {
		t.Errorf("rolled back: %v", report.RolledBack)
	}
	if residuals := report.ResidualViolations(); len(residuals) != 0 {
		t.Errorf("residual violations: %v", residuals)
	}
	var out bytes.Buffer
	if err := w.WriteTo(ctx, &out); err != nil {
		t.Fatalf("WriteTo: %v", err)
	}

	after, _ := inspectBlankNotdef(t, out.Bytes(), string(models.PDFA1b))
	if after.notdef != 0 {
		t.Errorf("%d missing-glyph violations left, want 0", after.notdef)
	}
	if after.text != before.text {
		t.Errorf("text = %q, want %q", after.text, before.text)
	}
	if !bytes.Equal(after.pixels, before.pixels) {
		t.Error("the page draws otherwise")
	}
}
