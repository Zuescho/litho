package remediation

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/mutations"
	"github.com/gotenberg/litho/pkg/internal/typography/fontbuild"
	"github.com/gotenberg/litho/pkg/models"
)

// emptyShowPDF builds a one-page document that draws "AB" in /F1 (Times-Roman)
// and executes f2Op with /F2 (fontDict) without painting any character bytes.
func emptyShowPDF(f2Op, fontDict string) []byte {
	stream := "BT /F1 12 Tf 72 700 Td (AB) Tj ET\n/Artifact BMC\nBT\n1 0 0 1 72 680 Tm\n/F2 12 Tf\n" + f2Op + "\nET\nEMC"
	return buildStructPDF(
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Resources << /Font << /F1 5 0 R /F2 6 0 R >> >> >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(stream), stream),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Times-Roman /Encoding /WinAnsiEncoding >>",
		fontDict,
	)
}

// TestFixFontEmbed_ZeroByteTextShow embeds an unembedded font whose only text
// operators paint no character bytes (kerning-only TJ arrays such as
// [-1112]TJ, empty TJ arrays, and empty Tj strings). Validation requires the
// font program to be embedded (ISO 19005-1, 6.3.4; ISO 19005-2, 6.2.11.4.1),
// so font-embed must process the font rather than skipping it silently.
func TestFixFontEmbed_ZeroByteTextShow(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	ttSerif := fontbuild.TrueType{
		PostScriptName: "TestSerif", Family: "Test Serif", Subfamily: "Regular", NotdefAdvance: 500,
		Glyphs: []fontbuild.Glyph{
			{Name: "space", Unicode: ' ', Advance: 250, Empty: true},
			{Name: "A", Unicode: 'A', Advance: 722},
			{Name: "B", Unicode: 'B', Advance: 667},
		},
	}.Build()
	ttSans := sansProgram(0, 667, 667)
	cffSans := fontbuild.CFF{
		FontName: "TestSansCFF",
		Glyphs:   []fontbuild.Glyph{{Name: "A", Advance: 667}, {Name: "B", Advance: 667}},
	}.Build()

	for _, tc := range []struct {
		name     string
		op       string
		fontDict string
		program  []byte
		profiles []models.PDFAProfile
	}{
		{
			"kerning-only TJ TrueType",
			"[-1112]TJ",
			"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
			ttSans,
			[]models.PDFAProfile{models.PDFA1b, models.PDFA2b, models.PDFA2u, models.PDFA4},
		},
		{
			"empty Tj TrueType",
			"() Tj",
			"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
			ttSans,
			[]models.PDFAProfile{models.PDFA2b},
		},
		{
			"empty TJ array TrueType",
			"[] TJ",
			"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
			ttSans,
			[]models.PDFAProfile{models.PDFA2b},
		},
		{
			"kerning-only TJ CFF",
			"[-1112]TJ",
			"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
			cffSans,
			[]models.PDFAProfile{models.PDFA1b, models.PDFA2b, models.PDFA2u, models.PDFA4},
		},
		{
			"kerning-only TJ CFF no encoding",
			"[-1112]TJ",
			"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
			cffSans,
			[]models.PDFAProfile{models.PDFA2u},
		},
		{
			"kerning-only TJ symbolic over TrueType",
			"[-1112]TJ",
			"<< /Type /Font /Subtype /Type1 /BaseFont /Symbol >>",
			fontbuild.TrueType{
				PostScriptName: "TestSymbol", Family: "Test Symbol", Subfamily: "Regular", NotdefAdvance: 500,
				Glyphs: []fontbuild.Glyph{{Name: "alpha", Unicode: 0x03B1, Advance: 631}},
			}.Build(),
			[]models.PDFAProfile{models.PDFA2b, models.PDFA2u},
		},
	} {
		for _, profile := range tc.profiles {
			t.Run(tc.name+"/"+string(profile), func(t *testing.T) {
				t.Parallel()
				data := emptyShowPDF(tc.op, tc.fontDict)
				provider := func(_ context.Context, req models.FontRequest) ([]byte, error) {
					switch req.BaseFont {
					case "Times-Roman":
						return ttSerif, nil
					case "Helvetica", "Symbol":
						return tc.program, nil
					}
					return nil, nil
				}

				doc, alloc := newTestDoc(t, data)
				if embed, _, _ := embeddingFindings(t, doc, profile); embed != 2 {
					t.Fatalf("precondition: %d embedding findings, want 2", embed)
				}
				report, err := RemediatePDFA(ctx, doc, alloc, profile, Options{PreserveContent: true, Fonts: oneProgram(provider)})
				if err != nil {
					t.Fatalf("RemediatePDFA: %v", err)
				}
				if len(report.FontRefusals) != 0 {
					t.Fatalf("refusals %v, want none", report.FontRefusals)
				}
				embedded := 0
				for _, f := range report.Fixed {
					if strings.HasPrefix(f, "embedded ") {
						embedded++
					}
				}
				if embedded != 2 {
					t.Errorf("%d fonts embedded, want 2: %v", embedded, report.Fixed)
				}

				var out bytes.Buffer
				if err := mutations.FullRewrite(ctx, &out, mutations.FullRewriteConfig{Doc: doc, Overrides: alloc.Pending()}); err != nil {
					t.Fatalf("FullRewrite: %v", err)
				}
				reread, err := document.NewDocument(ctx, bytes.NewReader(out.Bytes()), int64(out.Len()), nil)
				if err != nil {
					t.Fatalf("reopening output: %v", err)
				}
				if embed, presence, width := embeddingFindings(t, reread, profile); embed+presence+width != 0 {
					t.Errorf("output fails embedding %d, presence %d, width %d times", embed, presence, width)
				}
			})
		}
	}
}

// TestFixFontEmbed_ZeroByteTextShowRefusalAndInline verifies that an unsupplied
// font used only in a kerning-only TJ array is reported in FontRefusals rather
// than omitted silently, and that an inline font dictionary is promoted and
// embedded.
func TestFixFontEmbed_ZeroByteTextShowRefusalAndInline(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("missing font reports refusal", func(t *testing.T) {
		t.Parallel()
		data := emptyShowPDF("[-1112]TJ", trueTypeFont("MissingFont", 667, 667))
		provider := func(_ context.Context, req models.FontRequest) ([]byte, error) {
			if req.BaseFont == "Times-Roman" {
				return fontbuild.TrueType{
					PostScriptName: "TestSerif", Family: "Test Serif", Subfamily: "Regular", NotdefAdvance: 500,
					Glyphs: []fontbuild.Glyph{{Name: "A", Unicode: 'A', Advance: 722}, {Name: "B", Unicode: 'B', Advance: 667}},
				}.Build(), nil
			}
			return nil, nil
		}
		doc, alloc := newTestDoc(t, data)
		report, err := RemediatePDFA(ctx, doc, alloc, models.PDFA2b, Options{PreserveContent: true, Fonts: oneProgram(provider)})
		if err != nil {
			t.Fatalf("RemediatePDFA: %v", err)
		}
		if len(report.FontRefusals) != 1 || report.FontRefusals[0].BaseFont != "MissingFont" || !errors.Is(report.FontRefusals[0].Err, ErrFontNotSupplied) {
			t.Errorf("refusals %v, want MissingFont not supplied", report.FontRefusals)
		}
	})

	t.Run("inline font embeds", func(t *testing.T) {
		t.Parallel()
		stream := "BT /F2 12 Tf [-1112]TJ ET"
		data := buildStructPDF(
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Resources << /Font << /F2 << /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >> >> >> >>",
			fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(stream), stream),
		)
		doc, alloc := newTestDoc(t, data)
		report, err := RemediatePDFA(ctx, doc, alloc, models.PDFA2b, Options{PreserveContent: true, Fonts: oneProgram(func(context.Context, models.FontRequest) ([]byte, error) {
			return sansProgram(0, 667, 667), nil
		})})
		if err != nil {
			t.Fatalf("RemediatePDFA: %v", err)
		}
		if len(report.FontRefusals) != 0 || len(report.FontsEmbedded) != 1 {
			t.Fatalf("refusals %v, embedded %v, want 1 embedded", report.FontRefusals, report.FontsEmbedded)
		}
		var out bytes.Buffer
		if err := mutations.FullRewrite(ctx, &out, mutations.FullRewriteConfig{Doc: doc, Overrides: alloc.Pending()}); err != nil {
			t.Fatalf("FullRewrite: %v", err)
		}
		reread, err := document.NewDocument(ctx, bytes.NewReader(out.Bytes()), int64(out.Len()), nil)
		if err != nil {
			t.Fatalf("reopening output: %v", err)
		}
		if embed, _, _ := embeddingFindings(t, reread, models.PDFA2b); embed != 0 {
			t.Errorf("output still has %d embedding findings", embed)
		}
		if _, ok := pageFontEntry(t, reread, "F2").(ast.PdfIndirectRef); !ok {
			t.Errorf("/F2 was not promoted to an indirect object")
		}
	})
}

// TestFixFontEmbed_ZeroByteInvisibleExempt verifies that a font used only with
// a zero-byte text operator in rendering mode 3 (invisible, ISO 32000-1, 9.3.6)
// is neither embedded nor refused.
func TestFixFontEmbed_ZeroByteInvisibleExempt(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	stream := "BT /F1 12 Tf 72 700 Td (AB) Tj /F2 12 Tf 3 Tr [-1112]TJ ET"
	data := buildStructPDF(
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Resources << /Font << /F1 5 0 R /F2 6 0 R >> >> >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(stream), stream),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
		trueTypeFont("InvisibleOnly", 667, 667),
	)
	doc, alloc := newTestDoc(t, data)
	if embed, _, _ := embeddingFindings(t, doc, models.PDFA2b); embed != 1 {
		t.Fatalf("precondition: %d embedding findings, want 1 (F1 only)", embed)
	}
	report, err := RemediatePDFA(ctx, doc, alloc, models.PDFA2b, Options{PreserveContent: true, Fonts: oneProgram(func(_ context.Context, req models.FontRequest) ([]byte, error) {
		if req.BaseFont == "Helvetica" {
			return sansProgram(0, 667, 667), nil
		}
		return nil, nil
	})})
	if err != nil {
		t.Fatalf("RemediatePDFA: %v", err)
	}
	if len(report.FontRefusals) != 0 {
		t.Errorf("refusals %v, want none (invisible F2 is exempt)", report.FontRefusals)
	}
	if len(report.FontsEmbedded) != 1 || report.FontsEmbedded[0].BaseFont != "Helvetica" {
		t.Errorf("embedded %v, want Helvetica alone", report.FontsEmbedded)
	}
}

// TestFixFontEmbed_ZeroByteComposite verifies composite Type0 fonts selected
// only by a kerning-only TJ array: a known Adobe ordering embeds and an
// Identity ordering reports ErrFontKind in FontRefusals.
func TestFixFontEmbed_ZeroByteComposite(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	program := fontbuild.TrueType{
		PostScriptName: "TestMincho", Family: "Test Mincho", Subfamily: "Regular",
		Glyphs: []fontbuild.Glyph{{Name: "uni3042", Unicode: 0x3042, Advance: 1000}}, NotdefAdvance: 1000,
	}.Build()
	provider := oneProgram(func(context.Context, models.FontRequest) ([]byte, error) { return program, nil })

	build := func(encoding, ordering string) []byte {
		stream := "BT /F1 12 Tf [-1112]TJ ET"
		return buildStructPDF(
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
			fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(stream), stream),
			"<< /Type /Font /Subtype /Type0 /BaseFont /KozMinPro-Regular /Encoding /"+encoding+" /DescendantFonts [6 0 R] >>",
			"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /KozMinPro-Regular /CIDSystemInfo << /Registry (Adobe) /Ordering ("+ordering+
				") /Supplement 2 >> /DW 1000 /W [842 [500]] /FontDescriptor 7 0 R >>",
			"<< /Type /FontDescriptor /FontName /KozMinPro-Regular /Flags 4 /FontBBox [0 -120 1000 880] /ItalicAngle 0"+
				" /Ascent 880 /Descent -120 /CapHeight 740 /StemV 80 >>",
		)
	}

	doc, alloc := newTestDoc(t, build("UniJIS-UCS2-H", "Japan1"))
	report, err := RemediatePDFA(ctx, doc, alloc, models.PDFA2b, Options{PreserveContent: true, Fonts: provider})
	if err != nil {
		t.Fatalf("RemediatePDFA: %v", err)
	}
	if len(report.FontRefusals) != 0 || len(report.FontsEmbedded) != 1 {
		t.Fatalf("Japan1: refusals %v, embedded %v", report.FontRefusals, report.FontsEmbedded)
	}
	var out bytes.Buffer
	if err := mutations.FullRewrite(ctx, &out, mutations.FullRewriteConfig{Doc: doc, Overrides: alloc.Pending()}); err != nil {
		t.Fatalf("FullRewrite: %v", err)
	}
	reread, err := document.NewDocument(ctx, bytes.NewReader(out.Bytes()), int64(out.Len()), nil)
	if err != nil {
		t.Fatalf("reopening output: %v", err)
	}
	if embed, presence, width := embeddingFindings(t, reread, models.PDFA2b); embed+presence+width != 0 {
		t.Errorf("Japan1 output fails embedding %d, presence %d, width %d times", embed, presence, width)
	}

	doc, alloc = newTestDoc(t, build("Identity-H", "Identity"))
	report, err = RemediatePDFA(ctx, doc, alloc, models.PDFA2b, Options{PreserveContent: true, Fonts: provider})
	if err != nil {
		t.Fatalf("RemediatePDFA: %v", err)
	}
	if len(report.FontRefusals) != 1 || !errors.Is(report.FontRefusals[0].Err, ErrFontKind) {
		t.Errorf("Identity: refusals %v, want one ErrFontKind", report.FontRefusals)
	}
}
