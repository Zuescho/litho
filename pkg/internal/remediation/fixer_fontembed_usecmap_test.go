package remediation

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/compliance"
	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/typography/cmap"
	"github.com/gotenberg/litho/pkg/internal/typography/fontbuild"
	"github.com/gotenberg/litho/pkg/models"
)

// singleCharCMap builds a minimal embedded CMap program with codespace
// <0000>..<00FF> mapping one two-byte code to cid.
func singleCharCMap(name string, code, cid int) []byte {
	return []byte("/CIDInit /ProcSet findresource begin\n12 dict begin\nbegincmap\n" +
		"/CIDSystemInfo 3 dict dup begin /Registry (Adobe) def /Ordering (Japan1) def /Supplement 1 def end def\n" +
		"/CMapName /" + name + " def\n/CMapType 1 def\n/WMode 0 def\n" +
		"1 begincodespacerange\n<0000> <00FF>\nendcodespacerange\n" +
		fmt.Sprintf("1 begincidchar\n<%04X> %d\nendcidchar\n", code, cid) +
		"endcmap\nCMapName currentdict /CMap defineresource pop\nend\nend\n")
}

// cmapStream builds an unfiltered CMap stream with an optional /UseCMap value.
func cmapStream(name string, code, cid int, useCMap ast.PdfObject) ast.PdfStream {
	dict := ast.PdfDict{
		"Type":     ast.PdfName("CMap"),
		"CMapName": ast.PdfName(name),
		"WMode":    ast.PdfInt(0),
		"CIDSystemInfo": ast.PdfDict{
			"Registry":   ast.PdfString("Adobe"),
			"Ordering":   ast.PdfString("Japan1"),
			"Supplement": ast.PdfInt(1),
		},
	}
	if useCMap != nil {
		dict["UseCMap"] = useCMap
	}
	return ast.NewStream(dict, singleCharCMap(name, code, cid))
}

// outerOverHProgram builds an embedded CMap whose own codespace <0001>..<0002>
// maps <0001> to CID 1 while /UseCMap /H supplies <2121>..<7E7E>.
func outerOverHProgram() string {
	return "/CIDInit /ProcSet findresource begin\n12 dict begin\nbegincmap\n" +
		"/CIDSystemInfo 3 dict dup begin /Registry (Adobe) def /Ordering (Japan1) def /Supplement 1 def end def\n" +
		"/CMapName /OuterCMap def\n/CMapType 1 def\n/WMode 0 def\n" +
		"1 begincodespacerange\n<0001> <0002>\nendcodespacerange\n" +
		"1 begincidchar\n<0001> 1\nendcidchar\n" +
		"endcmap\nCMapName currentdict /CMap defineresource pop\nend\nend\n"
}

// useCMapUnembeddedFontPDF builds a page showing hexShown through an unembedded
// Adobe-Japan1 Type 0 font whose embedded CMap maps <0001> to CID 1 in
// <0001>..<0002> and inherits <2121>..<7E7E> from /UseCMap /H.
func useCMapUnembeddedFontPDF(hexShown string) []byte {
	outer := outerOverHProgram()
	content := "BT /F1 12 Tf <" + hexShown + "> Tj ET"
	return buildStructPDF(
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(content), content),
		"<< /Type /Font /Subtype /Type0 /BaseFont /KozMinPro-Regular /Encoding 6 0 R /DescendantFonts [7 0 R] >>",
		fmt.Sprintf("<< /Type /CMap /CMapName /OuterCMap /WMode 0 /UseCMap /H "+
			"/CIDSystemInfo << /Registry (Adobe) /Ordering (Japan1) /Supplement 1 >> /Length %d >>\nstream\n%s\nendstream", len(outer), outer),
		"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /KozMinPro-Regular "+
			"/CIDSystemInfo << /Registry (Adobe) /Ordering (Japan1) /Supplement 1 >> /DW 1000 /W [1 [500]] /FontDescriptor 8 0 R >>",
		"<< /Type /FontDescriptor /FontName /KozMinPro-Regular /Flags 4 /FontBBox [0 -120 1000 880] "+
			"/ItalicAngle 0 /Ascent 880 /Descent -120 /CapHeight 740 /StemV 80 >>",
	)
}

// TestRemediatePDFA1_UseCMapFontEmbed pins PDF/A-1b font embedding when
// cmap-flatten embeds a predefined /UseCMap into alloc.Pending() in the same
// pass before font-embed plans, subsets and judges the composite font.
func TestRemediatePDFA1_UseCMapFontEmbed(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	rawHCID := cmap.LoadConformanceCIDMap("H").Decode([]byte{0x24, 0x22})[0].CID
	hCID := uint32(rawHCID) //nolint:gosec // G115: H CIDs are non-negative uint16 values.
	toUni := cmap.AdobeCIDToUnicode("Japan1")
	fullProgram := fontbuild.TrueType{
		PostScriptName: "TestMincho", Family: "Test Mincho", Subfamily: "Regular",
		NotdefAdvance: 1000,
		Glyphs: []fontbuild.Glyph{
			{Name: "cid1", Unicode: toUni[1], Advance: 500, Empty: true},
			{Name: "cidH", Unicode: toUni[rawHCID], Advance: 1000},
			{Name: "unused", Unicode: 'Z', Advance: 1000},
		},
	}.Build()
	directOnlyProgram := fontbuild.TrueType{
		PostScriptName: "TestMinchoPartial", Family: "Test Mincho", Subfamily: "Regular",
		NotdefAdvance: 1000,
		Glyphs: []fontbuild.Glyph{
			{Name: "cid1", Unicode: toUni[1], Advance: 500, Empty: true},
		},
	}.Build()

	for _, tc := range []struct {
		name       string
		data       []byte
		wantCodes  []uint32
		wantSubset string
	}{
		{"inherited codes alone", useCMapUnembeddedFontPDF("2422"), []uint32{hCID}, "subset of 2 glyphs"},
		{"direct and inherited codes", useCMapUnembeddedFontPDF("00012422"), []uint32{1, hCID}, "subset of 3 glyphs"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var gotReq models.FontRequest
			provider := oneProgram(func(_ context.Context, req models.FontRequest) ([]byte, error) {
				gotReq = req
				return fullProgram, nil
			})

			doc, alloc := newTestDoc(t, tc.data)
			report, err := RemediatePDFA(ctx, doc, alloc, models.PDFA1b, Options{PreserveContent: true, Fonts: provider})
			if err != nil {
				t.Fatalf("RemediatePDFA: %v", err)
			}
			if len(report.FontRefusals) != 0 || len(report.FontsEmbedded) != 1 {
				t.Fatalf("refusals = %v, embedded = %v, want 1 embedded and 0 refusals", report.FontRefusals, report.FontsEmbedded)
			}
			gotCodes := make([]uint32, 0, len(gotReq.Codes))
			for _, c := range gotReq.Codes {
				gotCodes = append(gotCodes, c.Code)
			}
			if !slices.Equal(gotCodes, tc.wantCodes) {
				t.Errorf("requested CIDs = %v, want %v", gotCodes, tc.wantCodes)
			}
			if !slices.ContainsFunc(report.Fixed, func(s string) bool { return strings.Contains(s, tc.wantSubset) }) {
				t.Errorf("Fixed = %v, want %q", report.Fixed, tc.wantSubset)
			}

			reread := rewriteAndReopen(t, doc, alloc)
			if findings := fontFindings(t, reread, string(models.PDFA1b)); len(findings) != 0 {
				t.Errorf("output fails font rules: %v", findings)
			}
		})
	}

	t.Run("missing inherited glyph refused with ErrFontCoverage", func(t *testing.T) {
		t.Parallel()
		doc, alloc := newTestDoc(t, useCMapUnembeddedFontPDF("00012422"))
		report, err := RemediatePDFA(ctx, doc, alloc, models.PDFA1b, Options{
			PreserveContent: true,
			Fonts:           oneProgram(func(context.Context, models.FontRequest) ([]byte, error) { return directOnlyProgram, nil }),
		})
		if err != nil {
			t.Fatalf("RemediatePDFA: %v", err)
		}
		if len(report.FontRefusals) != 1 || !errors.Is(report.FontRefusals[0].Err, ErrFontCoverage) {
			t.Errorf("refusals = %v, want one ErrFontCoverage for the missing /UseCMap glyph", report.FontRefusals)
		}
	})
}

// TestFontEmbedJudge_PendingUseCMap pins that both [compliance.JudgeFontShowing]
// call sites in [fontEmbedder] (the unembedded before baseline in embed and the
// embedded after check in judge) read queued /UseCMap chains.
func TestFontEmbedJudge_PendingUseCMap(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	toUni := cmap.AdobeCIDToUnicode("Japan1")
	cid1Only := fontbuild.TrueType{
		PostScriptName: "TestJudge1", Family: "Test Judge", Subfamily: "Regular",
		NotdefAdvance: 1000,
		Glyphs: []fontbuild.Glyph{
			{Name: "cid1", Unicode: toUni[1], Advance: 500, Empty: true},
		},
	}.Build()
	cid2BadWidth := fontbuild.TrueType{
		PostScriptName: "TestJudge2", Family: "Test Judge", Subfamily: "Regular",
		NotdefAdvance: 1000,
		Glyphs: []fontbuild.Glyph{
			{Name: "cid1", Unicode: toUni[1], Advance: 500, Empty: true},
			{Name: "cid2", Unicode: toUni[2], Advance: 600},
		},
	}.Build()

	pendingUseCMapPDF := func(hexShown string, docBaseCode int) []byte {
		outer := string(singleCharCMap("OuterCMap", 0x0001, 1))
		// Object 9 in doc maps docBaseCode to valid CID 1 (matching /W [1 [500]]),
		// so reading stale doc alone sees neither a missing/mismatched CID nor .notdef.
		docBase := string(singleCharCMap("H", docBaseCode, 1))
		content := "BT /F1 12 Tf <" + hexShown + "> Tj ET"
		return buildStructPDF(
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
			fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(content), content),
			"<< /Type /Font /Subtype /Type0 /BaseFont /KozMinPro-Regular /Encoding 6 0 R /DescendantFonts [7 0 R] >>",
			fmt.Sprintf("<< /Type /CMap /CMapName /OuterCMap /WMode 0 /UseCMap 9 0 R "+
				"/CIDSystemInfo << /Registry (Adobe) /Ordering (Japan1) /Supplement 1 >> /Length %d >>\nstream\n%s\nendstream", len(outer), outer),
			"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /KozMinPro-Regular "+
				"/CIDSystemInfo << /Registry (Adobe) /Ordering (Japan1) /Supplement 1 >> /DW 1000 /W [1 [500]] /FontDescriptor 8 0 R >>",
			"<< /Type /FontDescriptor /FontName /KozMinPro-Regular /Flags 4 /FontBBox [0 -120 1000 880] "+
				"/ItalicAngle 0 /Ascent 880 /Descent -120 /CapHeight 740 /StemV 80 >>",
			fmt.Sprintf("<< /Type /CMap /CMapName /H /WMode 0 "+
				"/CIDSystemInfo << /Registry (Adobe) /Ordering (Japan1) /Supplement 1 >> /Length %d >>\nstream\n%s\nendstream", len(docBase), docBase),
		)
	}

	t.Run("judge catches missing glyph and width mismatch through pending UseCMap", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name string
			cid  int
			data []byte
			want error
		}{
			{"missing glyph", 65000, cid1Only, ErrFontCoverage},
			{"width mismatch", 2, cid2BadWidth, ErrFontWidths},
		} {
			doc, alloc := newTestDoc(t, pendingUseCMapPDF("00010002", 0x0002))
			alloc.AllocAt(9, cmapStream("H", 0x0002, tc.cid, nil))

			e := &fontEmbedder{alloc: alloc, doc: doc, live: doc.ForkStaged(alloc.Pending()), profile: string(models.PDFA1b)}
			font := resolveFromAllocOrDoc(ctx, alloc, doc, ast.PdfIndirectRef{ObjectNum: 5})
			shown := []ast.PdfString{"\x00\x01\x00\x02"}
			before := compliance.JudgeFontShowing(ctx, e.live, font, shown, e.profile)

			// Plan using only <0001> so buildComposite accepts both programs; judge
			// must then catch the CID defect visible only via pending 9 0 R.
			c, _, err := e.prepareComposite(ctx, font, []ast.PdfString{"\x00\x01"})
			if err != nil {
				t.Fatalf("%s: prepareComposite: %v", tc.name, err)
			}
			prog, err := readSuppliedProgram(ctx, tc.data, int64(len(tc.data)))
			if err != nil {
				t.Fatalf("%s: readSuppliedProgram: %v", tc.name, err)
			}
			plan, err := e.buildComposite(c, prog)
			if err != nil {
				t.Fatalf("%s: buildComposite: %v", tc.name, err)
			}
			if err := e.judge(ctx, plan, before, shown); !errors.Is(err, tc.want) {
				t.Errorf("%s: judge = %v, want %v", tc.name, err, tc.want)
			}
		}
	})

	t.Run("before baseline sees pre-existing notdef through pending UseCMap", func(t *testing.T) {
		t.Parallel()
		doc, alloc := newTestDoc(t, pendingUseCMapPDF("00010000", 0x0000))
		// Map <0000> to CID 0 (.notdef) in alloc.Pending() alone while doc maps it
		// to valid CID 1. Were the before baseline read from doc alone, judge
		// would see 6.2.11.8 t1 only in after and refuse with ErrFontRejected.
		alloc.AllocAt(9, cmapStream("H", 0x0000, 0, nil))

		fixes, err := fixFontEmbed(ctx, alloc, doc, Options{
			Fonts: oneProgram(func(context.Context, models.FontRequest) ([]byte, error) { return cid1Only, nil }),
		}, nil, string(models.PDFA2b))
		if err != nil {
			t.Fatalf("fixFontEmbed: %v", err)
		}
		if len(fixes) != 1 || !strings.Contains(fixes[0], "embedded") {
			t.Errorf("fixes = %v, want 1 embedded font (pre-existing .notdef must not cause refusal)", fixes)
		}
	})
}
