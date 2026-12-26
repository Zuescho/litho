package remediation

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/compliance"
	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/typography"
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

// TestLiveEncodingFont pins how [liveEncodingFont] resolves pending CMap
// streams and names across /Encoding and /UseCMap chains without mutating
// queued dictionaries or eagerly materializing lazy stream bodies.
func TestLiveEncodingFont(t *testing.T) {
	t.Parallel()

	t.Run("pending UseCMap stream and non-Type0 fast path", func(t *testing.T) {
		t.Parallel()
		ctx := context.Background()
		doc, alloc := newTestDoc(t, minimalCatalogPDF(""))

		baseRef := alloc.Alloc(cmapStream("BaseCMap", 0x0002, 22, nil))
		outerRef := alloc.Alloc(cmapStream("OuterCMap", 0x0001, 11, baseRef))
		font := ast.PdfDict{"Type": ast.PdfName("Font"), "Subtype": ast.PdfName("Type0"), "Encoding": outerRef}

		live := liveEncodingFont(ctx, alloc, doc, font)
		cids := compliance.Type0ShownCIDs(ctx, doc, live, []ast.PdfString{"\x00\x01\x00\x02"})
		if want := map[uint16]bool{11: true, 22: true}; !maps.Equal(cids, want) {
			t.Errorf("CIDs = %v, want %v", cids, want)
		}
		if got := font["Encoding"]; got != outerRef {
			t.Errorf("font[/Encoding] mutated to %T, want %v", got, outerRef)
		}
		if queued := alloc.Pending()[outerRef.ObjectNum].(ast.PdfStream).Dict["UseCMap"]; queued != baseRef {
			t.Errorf("pending stream /UseCMap mutated to %T, want %v", queued, baseRef)
		}

		simple := ast.PdfDict{"Type": ast.PdfName("Font"), "Subtype": ast.PdfName("TrueType"), "Encoding": outerRef}
		if got := liveEncodingFont(ctx, alloc, doc, simple); got["Encoding"] != outerRef {
			t.Errorf("non-Type0 font /Encoding = %T, want %v unchanged", got["Encoding"], outerRef)
		}
	})

	t.Run("direct stream and unmodified doc stream reach multi-hop pending UseCMap", func(t *testing.T) {
		t.Parallel()
		ctx := context.Background()
		doc, alloc := newTestDoc(t, cmapChainPDF())

		deepRef := alloc.Alloc(cmapStream("DeepCMap", 0x0030, 33, nil))
		alloc.AllocAt(7, cmapStream("MidCMap", 0x0020, 22, deepRef))

		// Object 6 lives in doc alone (mapping 0x0000..0x000F to 900+) and
		// references 7 0 R via /UseCMap.
		indirectFont := ast.PdfDict{"Subtype": ast.PdfName("Type0"), "Encoding": ast.PdfIndirectRef{ObjectNum: 6}}
		cids := compliance.Type0ShownCIDs(ctx, doc, liveEncodingFont(ctx, alloc, doc, indirectFont), []ast.PdfString{"\x00\x00\x00\x20\x00\x30"})
		if want := map[uint16]bool{900: true, 22: true, 33: true}; !maps.Equal(cids, want) {
			t.Errorf("unmodified doc stream: CIDs = %v, want %v", cids, want)
		}

		direct := cmapStream("DirectCMap", 0x0001, 11, ast.PdfIndirectRef{ObjectNum: 7})
		directFont := ast.PdfDict{"Subtype": ast.PdfName("Type0"), "Encoding": direct}
		cids = compliance.Type0ShownCIDs(ctx, doc, liveEncodingFont(ctx, alloc, doc, directFont), []ast.PdfString{"\x00\x01\x00\x20\x00\x30"})
		if want := map[uint16]bool{11: true, 22: true, 33: true}; !maps.Equal(cids, want) {
			t.Errorf("direct /Encoding stream: CIDs = %v, want %v", cids, want)
		}
		if got := direct.Dict["UseCMap"]; got != (ast.PdfIndirectRef{ObjectNum: 7}) {
			t.Errorf("direct stream /UseCMap mutated to %T, want 7 0 R", got)
		}
	})

	t.Run("pending indirect CMap names", func(t *testing.T) {
		t.Parallel()
		ctx := context.Background()

		outer := string(singleCharCMap("DocOuter", 0x0001, 11))
		src := buildStructPDF(
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] >>",
			fmt.Sprintf("<< /Type /CMap /CMapName /DocOuter /WMode 0 /UseCMap 5 0 R /Length %d >>\nstream\n%s\nendstream", len(outer), outer),
			"/Identity-H",
		)
		doc, alloc := newTestDoc(t, src)

		// Replace object 5 in alloc with /H while object 4 stays in doc alone.
		alloc.AllocAt(5, ast.PdfName("H"))
		fontUse := ast.PdfDict{"Type": ast.PdfName("Font"), "Subtype": ast.PdfName("Type0"), "Encoding": ast.PdfIndirectRef{ObjectNum: 4}}
		liveUse := liveEncodingFont(ctx, alloc, doc, fontUse)
		cids := compliance.Type0ShownCIDs(ctx, doc, liveUse, []ast.PdfString{"\x00\x01\x24\x22"})
		hCID := uint16(cmap.LoadConformanceCIDMap("H").Decode([]byte{0x24, 0x22})[0].CID) //nolint:gosec // G115: H CIDs fit uint16.
		if want := map[uint16]bool{11: true, hCID: true}; !maps.Equal(cids, want) {
			t.Errorf("UseCMap pending name: CIDs = %v, want %v", cids, want)
		}

		// A pending indirect PdfName on /Encoding itself resolves for both CID
		// decoding and FontRequest.Encoding name lookup.
		nameRef := alloc.Alloc(ast.PdfName("UniJIS-UCS2-H"))
		fontEnc := ast.PdfDict{"Type": ast.PdfName("Font"), "Subtype": ast.PdfName("Type0"), "Encoding": nameRef}
		liveEnc := liveEncodingFont(ctx, alloc, doc, fontEnc)
		if got := nameOf(ctx, doc, liveEnc["Encoding"]); got != "UniJIS-UCS2-H" {
			t.Errorf("Encoding name = %q, want UniJIS-UCS2-H", got)
		}
		uniCID := uint16(cmap.LoadConformanceCIDMap("UniJIS-UCS2-H").Decode([]byte{0x30, 0x42})[0].CID) //nolint:gosec // G115: Japan1 CIDs fit uint16.
		if encCIDs := compliance.Type0ShownCIDs(ctx, doc, liveEnc, []ast.PdfString{"\x30\x42"}); !encCIDs[uniCID] {
			t.Errorf("Encoding pending name: CIDs = %v, want CID %d", encCIDs, uniCID)
		}
	})

	t.Run("multi-hop chain bounded at MaxUseCMapChainDepth", func(t *testing.T) {
		t.Parallel()
		ctx := context.Background()

		// Build a chain of MaxUseCMapChainDepth + 2 streams (depths 0..6):
		// depth 0 and an optional doc-only depth-6 leaf live in doc, while
		// depths 1..5 live in alloc.Pending().
		const total = typography.MaxUseCMapChainDepth + 2
		docOuter := string(singleCharCMap("Hop0", 0x0001, 10))
		docLeaf := string(singleCharCMap("DocHop6", total, 10+total-1))
		src := buildStructPDF(
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] >>",
			fmt.Sprintf("<< /Type /CMap /CMapName /Hop0 /WMode 0 /UseCMap 5 0 R /Length %d >>\nstream\n%s\nendstream", len(docOuter), docOuter),
			"<< >>",
			fmt.Sprintf("<< /Type /CMap /CMapName /DocHop6 /WMode 0 /Length %d >>\nstream\n%s\nendstream", len(docLeaf), docLeaf),
		)

		shown := make([]byte, 0, 2*(total+1))
		want := make(map[uint16]bool, typography.MaxUseCMapChainDepth+1)
		for d := range total {
			shown = append(shown, 0x00, byte(d+1)) //nolint:gosec // G115: d < 7.
			if d <= typography.MaxUseCMapChainDepth {
				want[uint16(10+d)] = true //nolint:gosec // G115: 10+d fits uint16.
			}
		}
		// Include an unmapped code in <0000>..<00FF>: because depth 6 exceeds
		// MaxUseCMapChainDepth, unmapped codes remain unknown rather than CID 0.
		shown = append(shown, 0x00, 0xFE)

		for _, leafInDoc := range []bool{false, true} {
			doc, alloc := newTestDoc(t, src)
			var next ast.PdfObject
			if leafInDoc {
				next = ast.PdfIndirectRef{ObjectNum: 6}
			} else {
				next = alloc.Alloc(cmapStream("PendingHop6", total, 10+total-1, nil))
			}
			for d := total - 2; d >= 1; d-- {
				stream := cmapStream(fmt.Sprintf("Hop%d", d), d+1, 10+d, next)
				if d == 1 {
					alloc.AllocAt(5, stream)
					next = ast.PdfIndirectRef{ObjectNum: 5}
				} else {
					next = alloc.Alloc(stream)
				}
			}

			font := ast.PdfDict{"Type": ast.PdfName("Font"), "Subtype": ast.PdfName("Type0"), "Encoding": ast.PdfIndirectRef{ObjectNum: 4}}
			live := liveEncodingFont(ctx, alloc, doc, font)
			m := typography.ConformanceEncodingCIDMap(ctx, doc, live["Encoding"])
			if m == nil || m.UnmappedNotdef() {
				t.Fatalf("leafInDoc=%v: CIDMap = %v (unmappedNotdef=%v), want non-nil with unknown base", leafInDoc, m, m != nil && m.UnmappedNotdef())
			}
			cids := compliance.Type0ShownCIDs(ctx, doc, live, []ast.PdfString{ast.PdfString(shown)})
			if !maps.Equal(cids, want) {
				t.Errorf("leafInDoc=%v: CIDs = %v, want %v", leafInDoc, cids, want)
			}
		}
	})

	t.Run("pending non-stream objects shadow stale doc objects", func(t *testing.T) {
		t.Parallel()
		ctx := context.Background()

		outer := string(singleCharCMap("DocOuter", 0x0001, 11))
		base := string(singleCharCMap("DocBase", 0x0002, 22))
		src := buildStructPDF(
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] >>",
			fmt.Sprintf("<< /Type /CMap /CMapName /DocOuter /WMode 0 /UseCMap 5 0 R /Length %d >>\nstream\n%s\nendstream", len(outer), outer),
			fmt.Sprintf("<< /Type /CMap /CMapName /DocBase /WMode 0 /Length %d >>\nstream\n%s\nendstream", len(base), base),
		)
		doc, alloc := newTestDoc(t, src)
		font := ast.PdfDict{"Type": ast.PdfName("Font"), "Subtype": ast.PdfName("Type0"), "Encoding": ast.PdfIndirectRef{ObjectNum: 4}}

		// PdfNull in alloc shadows object 5 on /UseCMap so doc's stale DocBase
		// (CID 22) is hidden; unmapped <0002> now falls back to CID 0 instead.
		alloc.AllocAt(5, ast.PdfNull{})
		liveNull := liveEncodingFont(ctx, alloc, doc, font)
		cids := compliance.Type0ShownCIDs(ctx, doc, liveNull, []ast.PdfString{"\x00\x01\x00\x02"})
		if want := map[uint16]bool{0: true, 11: true}; !maps.Equal(cids, want) {
			t.Errorf("pending PdfNull on /UseCMap: CIDs = %v, want %v", cids, want)
		}

		// Any non-stream queued object (e.g. PdfDict) on /Encoding also shadows stale doc bytes.
		alloc.AllocAt(4, ast.PdfDict{})
		liveDict := liveEncodingFont(ctx, alloc, doc, font)
		if _, ok := liveDict["Encoding"].(ast.PdfDict); !ok {
			t.Errorf("pending PdfDict on /Encoding = %T, want ast.PdfDict", liveDict["Encoding"])
		}
		if got := compliance.Type0ShownCIDs(ctx, doc, liveDict, []ast.PdfString{"\x00\x01"}); len(got) != 0 {
			t.Errorf("pending PdfDict on /Encoding: CIDs = %v, want empty", got)
		}
	})

	t.Run("cycle safety across alloc and doc", func(t *testing.T) {
		t.Parallel()
		ctx := context.Background()

		s4 := string(singleCharCMap("DocA", 0x0001, 10))
		s5 := string(singleCharCMap("DocB", 0x0002, 99))
		src := buildStructPDF(
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] >>",
			fmt.Sprintf("<< /Type /CMap /CMapName /DocA /WMode 0 /UseCMap 5 0 R /Length %d >>\nstream\n%s\nendstream", len(s4), s4),
			fmt.Sprintf("<< /Type /CMap /CMapName /DocB /WMode 0 /UseCMap 4 0 R /Length %d >>\nstream\n%s\nendstream", len(s5), s5),
		)
		doc, alloc := newTestDoc(t, src)
		font := ast.PdfDict{"Type": ast.PdfName("Font"), "Subtype": ast.PdfName("Type0"), "Encoding": ast.PdfIndirectRef{ObjectNum: 4}}

		// Pure-doc cycle with unrelated pending writes leaves font unchanged.
		alloc.Alloc(ast.PdfInt(1))
		if untouched := liveEncodingFont(ctx, alloc, doc, font); untouched["Encoding"] != (ast.PdfIndirectRef{ObjectNum: 4}) {
			t.Errorf("doc-only cycle mutated /Encoding to %T, want 4 0 R unchanged", untouched["Encoding"])
		}

		// Rewrite object 5 in alloc, keeping the cycle back to object 4 in doc.
		alloc.AllocAt(5, cmapStream("PendingB", 0x0003, 33, ast.PdfIndirectRef{ObjectNum: 4}))
		live := liveEncodingFont(ctx, alloc, doc, font)
		cm := typography.ConformanceEncodingCIDMap(ctx, doc, live["Encoding"])
		if cm == nil || cm.UnmappedNotdef() {
			t.Fatalf("cross-doc/alloc cycle CIDMap = %v (unmappedNotdef=%v), want non-nil with unknown base", cm, cm != nil && cm.UnmappedNotdef())
		}
		cids := compliance.Type0ShownCIDs(ctx, doc, live, []ast.PdfString{"\x00\x01\x00\x02\x00\x03\x00\xFE"})
		if want := map[uint16]bool{10: true, 33: true}; !maps.Equal(cids, want) {
			t.Errorf("cross-doc/alloc cycle: CIDs = %v, want %v", cids, want)
		}

		// Pure-alloc cycle between two newly allocated objects.
		refA := alloc.Alloc(ast.PdfNull{})
		refB := alloc.Alloc(cmapStream("AllocB", 0x0005, 55, refA))
		alloc.AllocAt(refA.ObjectNum, cmapStream("AllocA", 0x0004, 44, refB))
		livePure := liveEncodingFont(ctx, alloc, doc, ast.PdfDict{"Encoding": refA})
		pm := typography.ConformanceEncodingCIDMap(ctx, doc, livePure["Encoding"])
		if pm == nil || pm.UnmappedNotdef() {
			t.Fatalf("pure-alloc cycle CIDMap = %v (unmappedNotdef=%v), want non-nil with unknown base", pm, pm != nil && pm.UnmappedNotdef())
		}
		cidsPure := compliance.Type0ShownCIDs(ctx, doc, livePure, []ast.PdfString{"\x00\x04\x00\x05\x00\xFE"})
		if want := map[uint16]bool{44: true, 55: true}; !maps.Equal(cidsPure, want) {
			t.Errorf("pure-alloc cycle: CIDs = %v, want %v", cidsPure, want)
		}
	})

	t.Run("lazy streams are not eagerly materialized", func(t *testing.T) {
		t.Parallel()
		ctx := context.Background()
		doc, alloc := newTestDoc(t, minimalCatalogPDF(""))

		var outerReads, baseReads atomic.Int32
		baseData := singleCharCMap("LazyBase", 0x0002, 22)
		outerData := singleCharCMap("LazyOuter", 0x0001, 11)

		baseRef := alloc.Alloc(ast.NewLazyStream(ast.PdfDict{"Type": ast.PdfName("CMap")}, func(context.Context) ([]byte, error) {
			baseReads.Add(1)
			return baseData, nil
		}))
		outerRef := alloc.Alloc(ast.NewLazyStream(ast.PdfDict{"Type": ast.PdfName("CMap"), "UseCMap": baseRef}, func(context.Context) ([]byte, error) {
			outerReads.Add(1)
			return outerData, nil
		}))

		font := ast.PdfDict{"Encoding": outerRef}
		live := liveEncodingFont(ctx, alloc, doc, font)
		if outerReads.Load() != 0 || baseReads.Load() != 0 {
			t.Fatalf("liveEncodingFont materialized lazy streams: outer=%d base=%d, want 0", outerReads.Load(), baseReads.Load())
		}
		cids := compliance.Type0ShownCIDs(ctx, doc, live, []ast.PdfString{"\x00\x01\x00\x02"})
		if want := map[uint16]bool{11: true, 22: true}; !maps.Equal(cids, want) {
			t.Errorf("CIDs = %v, want %v", cids, want)
		}
		if outerReads.Load() != 1 || baseReads.Load() != 1 {
			t.Errorf("stream reads after decode: outer=%d base=%d, want 1 each", outerReads.Load(), baseReads.Load())
		}
	})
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
// embedded after check in judge) read queued /UseCMap chains via
// [liveEncodingFont].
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

			e := &fontEmbedder{alloc: alloc, doc: doc, profile: string(models.PDFA1b)}
			font := resolveFromAllocOrDoc(ctx, alloc, doc, ast.PdfIndirectRef{ObjectNum: 5})
			shown := []ast.PdfString{"\x00\x01\x00\x02"}
			before := compliance.JudgeFontShowing(ctx, doc, liveEncodingFont(ctx, alloc, doc, font), shown, e.profile)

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
		// to valid CID 1. Without liveEncodingFont on the before baseline, judge
		// sees 6.2.11.8 t1 only in after and falsely refuses with ErrFontRejected.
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
