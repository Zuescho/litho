package remediation

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/compliance"
	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/graphics"
	"github.com/gotenberg/litho/pkg/internal/graphics/content"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/mutations"
	"github.com/gotenberg/litho/pkg/internal/typography"
	"github.com/gotenberg/litho/pkg/internal/typography/cff"
	"github.com/gotenberg/litho/pkg/internal/typography/fontbuild"
	"github.com/gotenberg/litho/pkg/models"
)

func testCFFIndex(entries [][]byte) []byte {
	if len(entries) == 0 {
		return []byte{0, 0}
	}
	count := len(entries)
	out := []byte{byte(count >> 8), byte(count), 4} //nolint:gosec // G115: test index count fits uint16.
	off := uint32(1)
	out = binary.BigEndian.AppendUint32(out, off)
	for _, e := range entries {
		off += uint32(len(e)) //nolint:gosec // G115: small test entry.
		out = binary.BigEndian.AppendUint32(out, off)
	}
	for _, e := range entries {
		out = append(out, e...)
	}
	return out
}

func testCFFInt(v int) []byte {
	return binary.BigEndian.AppendUint32([]byte{29}, uint32(v)) //nolint:gosec // G115: small test integer.
}

// testCIDKeyedCFF builds a valid CID-keyed CFF version 1 program containing
// GID 0 (.notdef) plus empty glyphs for cids, with explicit CIDCount and
// FD 0 Private DICT defaultWidthX.
func testCIDKeyedCFF(cids []uint16, cidCount, defaultW int) []byte {
	header := []byte{1, 0, 4, 4}
	nameIdx := testCFFIndex([][]byte{[]byte("HiddenHorzOCR")})
	strIdx := testCFFIndex([][]byte{[]byte("Adobe"), []byte("Identity")})
	gsubrIdx := testCFFIndex(nil)

	cs := make([][]byte, len(cids)+1)
	for i := range cs {
		cs[i] = []byte{14} // endchar
	}
	csIdx := testCFFIndex(cs)

	charset := []byte{0}
	for _, c := range cids {
		charset = binary.BigEndian.AppendUint16(charset, c)
	}
	fdSelect := make([]byte, 1+len(cs))
	fdSelect[0] = 0

	var priv []byte
	if defaultW != 0 {
		priv = append(priv, testCFFInt(defaultW)...)
		priv = append(priv, 20) // defaultWidthX
	}

	buildFDArray := func(privOff int) []byte {
		fd := slices.Concat(testCFFInt(len(priv)), testCFFInt(privOff), []byte{18}) // Private
		return testCFFIndex([][]byte{fd})
	}
	buildTop := func(charsetOff, fdSelectOff, csOff, fdArrayOff int) []byte {
		d := slices.Concat(testCFFInt(391), testCFFInt(392), testCFFInt(0), []byte{12, 30}) // ROS
		if cidCount > 0 {
			d = append(d, testCFFInt(cidCount)...)
			d = append(d, 12, 34) // CIDCount
		}
		d = append(d, testCFFInt(charsetOff)...)
		d = append(d, 15) // charset
		d = append(d, testCFFInt(fdSelectOff)...)
		d = append(d, 12, 37) // FDSelect
		d = append(d, testCFFInt(csOff)...)
		d = append(d, 17) // CharStrings
		d = append(d, testCFFInt(fdArrayOff)...)
		d = append(d, 12, 36) // FDArray
		return d
	}

	topLen := len(testCFFIndex([][]byte{buildTop(0, 0, 0, 0)}))
	at := len(header) + len(nameIdx) + topLen + len(strIdx) + len(gsubrIdx)
	charsetOff := at
	at += len(charset)
	fdSelectOff := at
	at += len(fdSelect)
	csOff := at
	at += len(csIdx)
	fdArrayOff := at
	at += len(buildFDArray(0))
	privOff := at

	return slices.Concat(
		header, nameIdx,
		testCFFIndex([][]byte{buildTop(charsetOff, fdSelectOff, csOff, fdArrayOff)}),
		strIdx, gsubrIdx, charset, fdSelect, csIdx, buildFDArray(privOff), priv,
	)
}

func notdefCFFStreamObj(dictExtras string, data []byte) string {
	if dictExtras != "" {
		dictExtras = " " + dictExtras
	}
	return fmt.Sprintf("<< /Length %d%s >>\nstream\n%s\nendstream", len(data), dictExtras, string(data))
}

func testToUnicodeCMap(entries map[uint16]rune) string {
	var b strings.Builder
	b.WriteString("/CIDInit /ProcSet findresource begin\n12 dict begin\nbegincmap\n")
	b.WriteString("/CIDSystemInfo << /Registry (Adobe) /Ordering (UCS) /Supplement 0 >> def\n")
	b.WriteString("/CMapName /TestToUnicode def\n/CMapType 2 def\n")
	b.WriteString("1 begincodespacerange\n<0000> <FFFF>\nendcodespacerange\n")
	keys := slices.Sorted(maps.Keys(entries))
	fmt.Fprintf(&b, "%d beginbfchar\n", len(keys))
	for _, k := range keys {
		fmt.Fprintf(&b, "<%04X> <%04X>\n", k, entries[k])
	}
	b.WriteString("endbfchar\nendcmap\nCMapName currentdict /CMap defineresource pop\nend\nend\n")
	return b.String()
}

func testEmbeddedCIDCMap(mapping map[uint16]uint16) string {
	var b strings.Builder
	b.WriteString("/CIDInit /ProcSet findresource begin\n12 dict begin\nbegincmap\n")
	b.WriteString("/CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> def\n")
	b.WriteString("/CMapName /CustomOCR def\n/CMapType 1 def\n/WMode 0 def\n")
	b.WriteString("1 begincodespacerange\n<0000> <FFFF>\nendcodespacerange\n")
	keys := slices.Sorted(maps.Keys(mapping))
	fmt.Fprintf(&b, "%d begincidchar\n", len(keys))
	for _, k := range keys {
		fmt.Fprintf(&b, "<%04X> %d\n", k, mapping[k])
	}
	b.WriteString("endcidchar\nendcmap\nCMapName currentdict /CMap defineresource pop\nend\nend\n")
	return b.String()
}

// testHiddenOCRPDF builds a single-page PDF with a HiddenHorzOCR-shaped Type0
// CFF font:
//   - 1: Catalog, 2: Pages, 3: Page, 4: Content stream
//   - 5: Type0 font, 6: CIDFontType0, 7: FontDescriptor, 8: FontFile3
//   - 9: ToUnicode CMap (optional)
func testHiddenOCRPDF(contentStream string, cffBytes []byte, extraCIDFont, extraFF3, toUnicode string) []byte {
	type0Extra := ""
	if toUnicode != "" {
		type0Extra = " /ToUnicode 9 0 R"
	}
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 5 0 R >> >> /Contents 4 0 R >>",
		notdefCFFStreamObj("", []byte(contentStream)),
		"<< /Type /Font /Subtype /Type0 /BaseFont /HiddenHorzOCR /Encoding /Identity-H /DescendantFonts [6 0 R]" + type0Extra + " >>",
		"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /HiddenHorzOCR /FontDescriptor 7 0 R /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >>" + extraCIDFont + " >>",
		"<< /Type /FontDescriptor /FontName /HiddenHorzOCR /Flags 4 /FontBBox [0 0 1000 1000] /Ascent 800 /Descent -200 /CapHeight 700 /ItalicAngle 0 /StemV 80 /FontFile3 8 0 R >>",
		notdefCFFStreamObj("/Subtype /CIDFontType0C"+extraFF3, cffBytes),
	}
	if toUnicode != "" {
		objs = append(objs, notdefCFFStreamObj("", []byte(toUnicode)))
	}
	return buildStructPDF(objs...)
}

func notdefCountViolations(vs []compliance.Violation) int {
	n := 0
	for _, v := range vs {
		if matchNotdef(v) {
			n++
		}
	}
	return n
}

func notdefHasCIDSetViolation(vs []compliance.Violation) bool {
	for _, v := range vs {
		if descriptionContains(v, "cidset") || contextContains(v, "cidset") {
			return true
		}
	}
	return false
}

func notdefHasWidthViolation(vs []compliance.Violation) bool {
	for _, v := range vs {
		if clausePrefix(v, "6.2.11.5", "6.2.10.5", "7.21.5", "8.4.5.6") {
			return true
		}
	}
	return false
}

func notdefExtractPageTextWithHidden(t *testing.T, doc *document.Document) string {
	t.Helper()
	ctx := context.Background()
	cat, err := document.ResolveCatalog(ctx, doc)
	if err != nil {
		t.Fatalf("ResolveCatalog: %v", err)
	}
	pages, err := document.ResolvePages(ctx, doc, cat)
	if err != nil || len(pages) == 0 {
		t.Fatalf("ResolvePages: len=%d err=%v", len(pages), err)
	}
	ops, err := content.ParsePageContent(ctx, doc, pages[0].Dict, content.SplitGluedOperators())
	if err != nil {
		t.Fatalf("ParsePageContent: %v", err)
	}
	machine := graphics.NewMachine([4]float64{0, 0, 612, 792})
	text, err := typography.ExtractText(ctx, doc, machine, pages[0], ops, typography.ExtractionConfig{})
	if err != nil {
		t.Fatalf("ExtractText: %v", err)
	}
	return text
}

func notdefRewriteAndReopen(t *testing.T, doc *document.Document, overrides map[int]ast.PdfObject) (*document.Document, []byte) {
	t.Helper()
	ctx := context.Background()
	var buf bytes.Buffer
	if err := mutations.FullRewrite(ctx, &buf, mutations.FullRewriteConfig{Doc: doc, Overrides: overrides}); err != nil {
		t.Fatalf("FullRewrite: %v", err)
	}
	raw := buf.Bytes()
	reread, err := document.NewDocument(ctx, bytes.NewReader(raw), int64(len(raw)), nil)
	if err != nil {
		t.Fatalf("NewDocument(rewritten): %v", err)
	}
	return reread, raw
}

func notdefResolvePage1FontDescriptorAndFF3(t *testing.T, doc *document.Document) (ast.PdfDict, ast.PdfStream) {
	t.Helper()
	ctx := context.Background()
	cat, err := document.ResolveCatalog(ctx, doc)
	if err != nil {
		t.Fatalf("ResolveCatalog: %v", err)
	}
	pages, err := document.ResolvePages(ctx, doc, cat)
	if err != nil || len(pages) == 0 {
		t.Fatalf("ResolvePages: len=%d err=%v", len(pages), err)
	}
	res, err := document.ResolveDict(ctx, doc, pages[0].Dict["Resources"])
	if err != nil || res == nil {
		t.Fatalf("ResolveDict(Resources): %v", err)
	}
	fonts, err := document.ResolveDict(ctx, doc, res["Font"])
	if err != nil || fonts == nil {
		t.Fatalf("ResolveDict(Font): %v", err)
	}
	type0, err := document.ResolveDict(ctx, doc, fonts["F1"])
	if err != nil || type0 == nil {
		t.Fatalf("ResolveDict(F1): %v", err)
	}
	descs, err := document.ResolveArray(ctx, doc, type0["DescendantFonts"])
	if err != nil || len(descs) == 0 {
		t.Fatalf("ResolveArray(DescendantFonts): %v", err)
	}
	cidFont, err := document.ResolveDict(ctx, doc, descs[0])
	if err != nil || cidFont == nil {
		t.Fatalf("ResolveDict(CIDFont): %v", err)
	}
	fd, err := document.ResolveDict(ctx, doc, cidFont["FontDescriptor"])
	if err != nil || fd == nil {
		t.Fatalf("ResolveDict(FontDescriptor): %v", err)
	}
	ff3, err := document.ResolveStream(ctx, doc, fd["FontFile3"])
	if err != nil {
		t.Fatalf("ResolveStream(FontFile3): %v", err)
	}
	return fd, ff3
}

func TestFixInvisibleCFFNotdef_OneGlyphStubAllProfiles(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	cffBytes := testCIDKeyedCFF(nil, 1, 1000)
	toUni := testToUnicodeCMap(map[uint16]rune{
		65:   'A',
		66:   'B',
		9633: 'X',
	})
	pdf := testHiddenOCRPDF(
		"BT /F1 12 Tf 3 Tr 100 700 Td <0041004225A1> Tj ET",
		cffBytes,
		" /DW 1000 /W [65 [600 550]]",
		" /DL 999 /Length1 123",
		toUni,
	)

	origDoc, _ := newTestDoc(t, pdf)
	origText := notdefExtractPageTextWithHidden(t, origDoc)
	if !strings.Contains(origText, "ABX") {
		t.Fatalf("baseline extracted text = %q, want to contain ABX", origText)
	}

	pdfaProfiles := []models.PDFAProfile{
		models.PDFA2b,
		models.PDFA3b,
		models.PDFA3u,
		models.PDFA4,
	}
	for _, profile := range pdfaProfiles {
		t.Run(string(profile), func(t *testing.T) {
			t.Parallel()
			doc, alloc := newTestDoc(t, pdf)
			beforeErrs, err := compliance.ValidatePDFA(ctx, doc, profile)
			if err != nil {
				t.Fatalf("ValidatePDFA(before): %v", err)
			}
			if n := notdefCountViolations(toViolations(beforeErrs)); n == 0 {
				t.Fatalf("expected .notdef violations before remediation for %s", profile)
			}

			if _, err := RemediatePDFA(ctx, doc, alloc, profile, Options{PreserveContent: true}); err != nil {
				t.Fatalf("RemediatePDFA: %v", err)
			}
			reread, _ := notdefRewriteAndReopen(t, doc, alloc.Pending())

			afterErrs, err := compliance.ValidatePDFA(ctx, reread, profile)
			if err != nil {
				t.Fatalf("ValidatePDFA(after): %v", err)
			}
			afterVs := toViolations(afterErrs)
			if n := notdefCountViolations(afterVs); n != 0 {
				t.Errorf("remaining .notdef violations = %d, want 0", n)
			}
			if notdefHasWidthViolation(afterVs) {
				t.Errorf("width violation introduced under %s", profile)
			}
			if notdefHasCIDSetViolation(afterVs) {
				t.Errorf("CIDSet violation introduced under %s", profile)
			}

			// Verify OCR text extraction is unchanged.
			if gotText := notdefExtractPageTextWithHidden(t, reread); gotText != origText {
				t.Errorf("extracted text = %q, want %q", gotText, origText)
			}

			// Verify FontFile3 stream dict, program widths, and absence of /CIDSet.
			fd, ff3 := notdefResolvePage1FontDescriptorAndFF3(t, reread)
			if sub, _ := ff3.Dict["Subtype"].(ast.PdfName); sub != "CIDFontType0C" {
				t.Errorf("/Subtype = %v, want CIDFontType0C", sub)
			}
			for _, stale := range []ast.PdfName{"DL", "Length1"} {
				if _, ok := ff3.Dict[stale]; ok {
					t.Errorf("stale key /%s survived on rewritten FontFile3", stale)
				}
			}
			newCFF, err := reread.DecodeStream(ctx, ff3)
			if err != nil {
				t.Fatalf("DecodeStream(FontFile3): %v", err)
			}
			widths, err := cff.CIDWidths(ctx, newCFF)
			if err != nil {
				t.Fatalf("CIDWidths: %v", err)
			}
			if widths[65] != 600 || widths[66] != 550 || widths[9633] != 1000 {
				t.Errorf("synthesized widths = (65:%v, 66:%v, 9633:%v), want (600, 550, 1000)",
					widths[65], widths[66], widths[9633])
			}
			if _, hasCIDSet := fd["CIDSet"]; hasCIDSet {
				t.Error("unexpected /CIDSet added to FontDescriptor")
			}
		})
	}

	pdfuaProfiles := []models.PDFUAProfile{models.PDFUA1, models.PDFUA2}
	for _, profile := range pdfuaProfiles {
		t.Run(string(profile), func(t *testing.T) {
			t.Parallel()
			doc, alloc := newTestDoc(t, pdf)
			beforeErrs, err := compliance.ValidatePDFUA(ctx, doc, profile)
			if err != nil {
				t.Fatalf("ValidatePDFUA(before): %v", err)
			}
			if n := notdefCountViolations(toViolations(beforeErrs)); n == 0 {
				t.Fatalf("expected .notdef violations before remediation for %s", profile)
			}

			if _, err := RemediatePDFUA(ctx, doc, alloc, profile, Options{PreserveContent: true}); err != nil {
				t.Fatalf("RemediatePDFUA: %v", err)
			}
			reread, _ := notdefRewriteAndReopen(t, doc, alloc.Pending())

			afterErrs, err := compliance.ValidatePDFUA(ctx, reread, profile)
			if err != nil {
				t.Fatalf("ValidatePDFUA(after): %v", err)
			}
			afterVs := toViolations(afterErrs)
			if n := notdefCountViolations(afterVs); n != 0 {
				t.Errorf("remaining .notdef violations = %d, want 0", n)
			}
			if notdefHasWidthViolation(afterVs) {
				t.Errorf("width violation introduced under %s", profile)
			}
			if gotText := notdefExtractPageTextWithHidden(t, reread); gotText != origText {
				t.Errorf("extracted text = %q, want %q", gotText, origText)
			}
		})
	}
	t.Run("defaultWidthX zero stays width-consistent after fixFontIssues rewrites /DW", func(t *testing.T) {
		t.Parallel()
		zeroDefault := testCIDKeyedCFF(nil, 1, 0)
		pdfZero := testHiddenOCRPDF(
			"BT /F1 12 Tf 3 Tr 100 700 Td <0041004225A1> Tj ET",
			zeroDefault,
			" /DW 1000 /W [65 [600 550]]",
			"",
			toUni,
		)
		doc, alloc := newTestDoc(t, pdfZero)
		if _, err := RemediatePDFA(ctx, doc, alloc, models.PDFA2b, Options{PreserveContent: true}); err != nil {
			t.Fatalf("RemediatePDFA: %v", err)
		}
		reread, _ := notdefRewriteAndReopen(t, doc, alloc.Pending())
		afterErrs, err := compliance.ValidatePDFA(ctx, reread, models.PDFA2b)
		if err != nil {
			t.Fatalf("ValidatePDFA: %v", err)
		}
		afterVs := toViolations(afterErrs)
		if n := notdefCountViolations(afterVs); n != 0 {
			t.Errorf("remaining .notdef violations = %d, want 0", n)
		}
		if notdefHasWidthViolation(afterVs) {
			t.Error("remaining width violation when defaultWidthX=0")
		}
	})
}

func TestFixInvisibleCFFNotdef_PDFA1bUntouched(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	cffBytes := testCIDKeyedCFF(nil, 1, 0)
	pdf := testHiddenOCRPDF("BT /F1 12 Tf 3 Tr <0041> Tj ET", cffBytes, "", "", "")
	doc, alloc := newTestDoc(t, pdf)

	if _, err := RemediatePDFA(ctx, doc, alloc, models.PDFA1b, Options{PreserveContent: true}); err != nil {
		t.Fatalf("RemediatePDFA: %v", err)
	}
	if _, touched := alloc.Pending()[8]; touched {
		t.Error("FontFile3 stream (obj 8) was mutated under PDF/A-1b")
	}
}

func TestFixInvisibleCFFNotdef_VisibleAndMixedUntouched(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	cffBytes := testCIDKeyedCFF(nil, 1, 0)

	cases := []struct {
		name string
		pdf  []byte
	}{
		{
			name: "visible mode 0 only",
			pdf:  testHiddenOCRPDF("BT /F1 12 Tf 0 Tr <0041> Tj ET", cffBytes, "", "", ""),
		},
		{
			name: "q 3 Tr Q restores visible mode 0",
			pdf:  testHiddenOCRPDF("BT /F1 12 Tf q 3 Tr <0041> Tj Q <0042> Tj ET", cffBytes, "", "", ""),
		},
		{
			name: "invisible on page 1, visible on page 2",
			pdf: buildStructPDF(
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R 9 0 R] /Count 2 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 5 0 R >> >> /Contents 4 0 R >>",
				notdefCFFStreamObj("", []byte("BT /F1 12 Tf 3 Tr <0041> Tj ET")),
				"<< /Type /Font /Subtype /Type0 /BaseFont /HiddenHorzOCR /Encoding /Identity-H /DescendantFonts [6 0 R] >>",
				"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /HiddenHorzOCR /FontDescriptor 7 0 R /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> >>",
				"<< /Type /FontDescriptor /FontName /HiddenHorzOCR /Flags 4 /FontFile3 8 0 R >>",
				notdefCFFStreamObj("/Subtype /CIDFontType0C", cffBytes),
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 5 0 R >> >> /Contents 10 0 R >>",
				notdefCFFStreamObj("", []byte("BT /F1 12 Tf 0 Tr <0041> Tj ET")),
			),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			doc, alloc := newTestDoc(t, tc.pdf)
			fixes, err := fixInvisibleCFFNotdef(ctx, alloc, doc, Options{PreserveContent: true}, nil, "PDF/A-2b")
			if err != nil {
				t.Fatalf("fixInvisibleCFFNotdef: %v", err)
			}
			if len(fixes) != 0 || len(alloc.Pending()) != 0 {
				t.Errorf("expected no mutation, got fixes=%v pending=%d", fixes, len(alloc.Pending()))
			}
		})
	}
}

func TestFixInvisibleCFFNotdef_SharedFontFile3(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	cffBytes := testCIDKeyedCFF(nil, 1, 0)

	t.Run("two invisible fonts sharing FontFile3 merge missing CIDs", func(t *testing.T) {
		t.Parallel()
		pdf := buildStructPDF(
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 5 0 R /F2 9 0 R >> >> /Contents 4 0 R >>",
			notdefCFFStreamObj("", []byte("BT 3 Tr /F1 12 Tf <000A> Tj /F2 12 Tf <0014> Tj ET")),
			"<< /Type /Font /Subtype /Type0 /BaseFont /HiddenA /Encoding /Identity-H /DescendantFonts [6 0 R] >>",
			"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /HiddenA /FontDescriptor 7 0 R /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> >>",
			"<< /Type /FontDescriptor /FontName /HiddenA /Flags 4 /FontFile3 8 0 R >>",
			notdefCFFStreamObj("/Subtype /CIDFontType0C", cffBytes),
			"<< /Type /Font /Subtype /Type0 /BaseFont /HiddenB /Encoding /Identity-H /DescendantFonts [10 0 R] >>",
			"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /HiddenB /FontDescriptor 7 0 R /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> >>",
		)
		doc, alloc := newTestDoc(t, pdf)
		fixes, err := fixInvisibleCFFNotdef(ctx, alloc, doc, Options{PreserveContent: true}, nil, "PDF/A-2b")
		if err != nil {
			t.Fatalf("fixInvisibleCFFNotdef: %v", err)
		}
		if len(fixes) != 1 {
			t.Fatalf("fixes = %v, want 1", fixes)
		}
		reread, _ := notdefRewriteAndReopen(t, doc, alloc.Pending())
		errs, err := compliance.ValidatePDFA(ctx, reread, models.PDFA2b)
		if err != nil {
			t.Fatalf("ValidatePDFA: %v", err)
		}
		if n := notdefCountViolations(toViolations(errs)); n != 0 {
			t.Errorf("remaining .notdef violations = %d, want 0", n)
		}
	})

	t.Run("shared with one visible font stays untouched", func(t *testing.T) {
		t.Parallel()
		pdf := buildStructPDF(
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 5 0 R /F2 9 0 R >> >> /Contents 4 0 R >>",
			notdefCFFStreamObj("", []byte("BT 3 Tr /F1 12 Tf <000A> Tj 0 Tr /F2 12 Tf <0014> Tj ET")),
			"<< /Type /Font /Subtype /Type0 /BaseFont /HiddenA /Encoding /Identity-H /DescendantFonts [6 0 R] >>",
			"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /HiddenA /FontDescriptor 7 0 R /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> >>",
			"<< /Type /FontDescriptor /FontName /HiddenA /Flags 4 /FontFile3 8 0 R >>",
			notdefCFFStreamObj("/Subtype /CIDFontType0C", cffBytes),
			"<< /Type /Font /Subtype /Type0 /BaseFont /VisibleB /Encoding /Identity-H /DescendantFonts [6 0 R] >>",
		)
		doc, alloc := newTestDoc(t, pdf)
		fixes, err := fixInvisibleCFFNotdef(ctx, alloc, doc, Options{PreserveContent: true}, nil, "PDF/A-2b")
		if err != nil {
			t.Fatalf("fixInvisibleCFFNotdef: %v", err)
		}
		if len(fixes) != 0 || len(alloc.Pending()) != 0 {
			t.Errorf("expected no mutation, got fixes=%v pending=%d", fixes, len(alloc.Pending()))
		}
	})

	t.Run("shared with unwalked orphan Type0 font in xref stays untouched", func(t *testing.T) {
		t.Parallel()
		pdf := buildStructPDF(
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 5 0 R >> >> /Contents 4 0 R >>",
			notdefCFFStreamObj("", []byte("BT 3 Tr /F1 12 Tf <000A> Tj ET")),
			"<< /Type /Font /Subtype /Type0 /BaseFont /HiddenA /Encoding /Identity-H /DescendantFonts [6 0 R] >>",
			"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /HiddenA /FontDescriptor 7 0 R /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> >>",
			"<< /Type /FontDescriptor /FontName /HiddenA /Flags 4 /FontFile3 8 0 R >>",
			notdefCFFStreamObj("/Subtype /CIDFontType0C", cffBytes),
			// Orphan Type0 font sharing CIDFont 6 0 R, never walked on any page.
			"<< /Type /Font /Subtype /Type0 /BaseFont /Orphan /Encoding /Identity-H /DescendantFonts [6 0 R] >>",
		)
		doc, alloc := newTestDoc(t, pdf)
		fixes, err := fixInvisibleCFFNotdef(ctx, alloc, doc, Options{PreserveContent: true}, nil, "PDF/A-2b")
		if err != nil {
			t.Fatalf("fixInvisibleCFFNotdef: %v", err)
		}
		if len(fixes) != 0 || len(alloc.Pending()) != 0 {
			t.Errorf("expected fail-closed skip on orphan sharer, got fixes=%v pending=%d", fixes, len(alloc.Pending()))
		}
	})
}

func TestFixInvisibleCFFNotdef_FormXObjects(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	cffBytes := testCIDKeyedCFF(nil, 1, 0)

	t.Run("form drawn exclusively under 3 Tr is fixed", func(t *testing.T) {
		t.Parallel()
		pdf := buildStructPDF(
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /XObject << /Fm1 9 0 R >> >> /Contents 4 0 R >>",
			notdefCFFStreamObj("", []byte("q 3 Tr /Fm1 Do Q")),
			"<< /Type /Font /Subtype /Type0 /BaseFont /HiddenForm /Encoding /Identity-H /DescendantFonts [6 0 R] >>",
			"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /HiddenForm /FontDescriptor 7 0 R /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> >>",
			"<< /Type /FontDescriptor /FontName /HiddenForm /Flags 4 /FontFile3 8 0 R >>",
			notdefCFFStreamObj("/Subtype /CIDFontType0C", cffBytes),
			notdefCFFStreamObj("/Type /XObject /Subtype /Form /BBox [0 0 100 100] /Resources << /Font << /F1 5 0 R >> >>", []byte("BT /F1 12 Tf <0041> Tj ET")),
		)
		doc, alloc := newTestDoc(t, pdf)
		fixes, err := fixInvisibleCFFNotdef(ctx, alloc, doc, Options{PreserveContent: true}, nil, "PDF/A-2b")
		if err != nil {
			t.Fatalf("fixInvisibleCFFNotdef: %v", err)
		}
		if len(fixes) != 1 {
			t.Fatalf("fixes = %v, want 1", fixes)
		}
		reread, _ := notdefRewriteAndReopen(t, doc, alloc.Pending())
		errs, err := compliance.ValidatePDFA(ctx, reread, models.PDFA2b)
		if err != nil {
			t.Fatalf("ValidatePDFA: %v", err)
		}
		if n := notdefCountViolations(toViolations(errs)); n != 0 {
			t.Errorf("remaining .notdef violations = %d, want 0", n)
		}
	})

	t.Run("same form drawn under 3 Tr and 0 Tr stays untouched", func(t *testing.T) {
		t.Parallel()
		pdf := buildStructPDF(
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /XObject << /Fm1 9 0 R >> >> /Contents 4 0 R >>",
			notdefCFFStreamObj("", []byte("q 3 Tr /Fm1 Do Q q 0 Tr /Fm1 Do Q")),
			"<< /Type /Font /Subtype /Type0 /BaseFont /HiddenForm /Encoding /Identity-H /DescendantFonts [6 0 R] >>",
			"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /HiddenForm /FontDescriptor 7 0 R /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> >>",
			"<< /Type /FontDescriptor /FontName /HiddenForm /Flags 4 /FontFile3 8 0 R >>",
			notdefCFFStreamObj("/Subtype /CIDFontType0C", cffBytes),
			notdefCFFStreamObj("/Type /XObject /Subtype /Form /BBox [0 0 100 100] /Resources << /Font << /F1 5 0 R >> >>", []byte("BT /F1 12 Tf <0041> Tj ET")),
		)
		doc, alloc := newTestDoc(t, pdf)
		fixes, err := fixInvisibleCFFNotdef(ctx, alloc, doc, Options{PreserveContent: true}, nil, "PDF/A-2b")
		if err != nil {
			t.Fatalf("fixInvisibleCFFNotdef: %v", err)
		}
		if len(fixes) != 0 || len(alloc.Pending()) != 0 {
			t.Errorf("expected no mutation when form is also drawn visibly, got fixes=%v pending=%d", fixes, len(alloc.Pending()))
		}
	})

	t.Run("depth-capped Form XObject fails closed", func(t *testing.T) {
		t.Parallel()
		// Page shows F1 invisibly and invokes a chain of DefaultMaxFormDepth+1
		// nested forms; the deepest form holds F1 in its /Resources /Font and
		// exceeds MaxFormDepth, so F1 must be treated as unsafe.
		depth := limits.DefaultMaxFormDepth + 1
		objs := []string{
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 5 0 R >> /XObject << /Fm0 9 0 R >> >> /Contents 4 0 R >>",
			notdefCFFStreamObj("", []byte("BT /F1 12 Tf 3 Tr <0041> Tj ET /Fm0 Do")),
			"<< /Type /Font /Subtype /Type0 /BaseFont /HiddenDeep /Encoding /Identity-H /DescendantFonts [6 0 R] >>",
			"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /HiddenDeep /FontDescriptor 7 0 R /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> >>",
			"<< /Type /FontDescriptor /FontName /HiddenDeep /Flags 4 /FontFile3 8 0 R >>",
			notdefCFFStreamObj("/Subtype /CIDFontType0C", cffBytes),
		}
		for i := range depth {
			nextObj := 9 + i + 1
			if i < depth-1 {
				objs = append(objs, notdefCFFStreamObj(
					fmt.Sprintf("/Type /XObject /Subtype /Form /BBox [0 0 100 100] /Resources << /XObject << /Fm%d %d 0 R >> >>", i+1, nextObj),
					[]byte(fmt.Sprintf("/Fm%d Do", i+1)),
				))
			} else {
				objs = append(objs, notdefCFFStreamObj(
					"/Type /XObject /Subtype /Form /BBox [0 0 100 100] /Resources << /Font << /F1 5 0 R >> >>",
					[]byte("BT /F1 12 Tf 0 Tr <0041> Tj ET"),
				))
			}
		}
		pdf := buildStructPDF(objs...)
		doc, alloc := newTestDoc(t, pdf)
		fixes, err := fixInvisibleCFFNotdef(ctx, alloc, doc, Options{PreserveContent: true}, nil, "PDF/A-2b")
		if err != nil {
			t.Fatalf("fixInvisibleCFFNotdef: %v", err)
		}
		if len(fixes) != 0 || len(alloc.Pending()) != 0 {
			t.Errorf("expected fail-closed skip on depth-capped form, got fixes=%v pending=%d", fixes, len(alloc.Pending()))
		}
	})
}

func TestFixInvisibleCFFNotdef_FailClosedSurface(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	cffBytes := testCIDKeyedCFF(nil, 1, 0)

	cases := []struct {
		name string
		pdf  []byte
	}{
		{
			name: "visible in tiling pattern cell",
			pdf: buildStructPDF(
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 5 0 R >> /Pattern << /P1 9 0 R >> >> /Contents 4 0 R >>",
				notdefCFFStreamObj("", []byte("BT /F1 12 Tf 3 Tr <0041> Tj ET /Pattern cs /P1 scn 0 0 50 50 re f")),
				"<< /Type /Font /Subtype /Type0 /BaseFont /HiddenPat /Encoding /Identity-H /DescendantFonts [6 0 R] >>",
				"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /HiddenPat /FontDescriptor 7 0 R /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> >>",
				"<< /Type /FontDescriptor /FontName /HiddenPat /Flags 4 /FontFile3 8 0 R >>",
				notdefCFFStreamObj("/Subtype /CIDFontType0C", cffBytes),
				notdefCFFStreamObj("/Type /Pattern /PatternType 1 /PaintType 1 /TilingType 1 /BBox [0 0 20 20] /XStep 20 /YStep 20 /Resources << /Font << /F1 5 0 R >> >>", []byte("BT /F1 10 Tf <0041> Tj ET")),
			),
		},
		{
			name: "visible in Type 3 CharProcs",
			pdf: buildStructPDF(
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 5 0 R /T3 9 0 R >> >> /Contents 4 0 R >>",
				notdefCFFStreamObj("", []byte("BT /F1 12 Tf 3 Tr <0041> Tj 0 Tr /T3 12 Tf (a) Tj ET")),
				"<< /Type /Font /Subtype /Type0 /BaseFont /HiddenT3 /Encoding /Identity-H /DescendantFonts [6 0 R] >>",
				"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /HiddenT3 /FontDescriptor 7 0 R /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> >>",
				"<< /Type /FontDescriptor /FontName /HiddenT3 /Flags 4 /FontFile3 8 0 R >>",
				notdefCFFStreamObj("/Subtype /CIDFontType0C", cffBytes),
				"<< /Type /Font /Subtype /Type3 /FontBBox [0 0 1000 1000] /FontMatrix [0.001 0 0 0.001 0 0] /CharProcs << /a 10 0 R >> /Encoding << /Type /Encoding /Differences [97 /a] >> /FirstChar 97 /LastChar 97 /Widths [500] /Resources << /Font << /F1 5 0 R >> >> >>",
				notdefCFFStreamObj("", []byte("500 0 d0 BT /F1 12 Tf <0041> Tj ET")),
			),
		},
		{
			name: "visible in annotation AP stream",
			pdf: buildStructPDF(
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 5 0 R >> >> /Contents 4 0 R /Annots [9 0 R] >>",
				notdefCFFStreamObj("", []byte("BT /F1 12 Tf 3 Tr <0041> Tj ET")),
				"<< /Type /Font /Subtype /Type0 /BaseFont /HiddenAP /Encoding /Identity-H /DescendantFonts [6 0 R] >>",
				"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /HiddenAP /FontDescriptor 7 0 R /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> >>",
				"<< /Type /FontDescriptor /FontName /HiddenAP /Flags 4 /FontFile3 8 0 R >>",
				notdefCFFStreamObj("/Subtype /CIDFontType0C", cffBytes),
				"<< /Type /Annot /Subtype /Stamp /Rect [0 0 50 50] /AP << /N 10 0 R >> >>",
				notdefCFFStreamObj("/Type /XObject /Subtype /Form /BBox [0 0 50 50] /Resources << /Font << /F1 5 0 R >> >>", []byte("BT /F1 10 Tf <0041> Tj ET")),
			),
		},
		{
			name: "listed in AcroForm DR Font",
			pdf: buildStructPDF(
				"<< /Type /Catalog /Pages 2 0 R /AcroForm << /DR << /Font << /F1 5 0 R >> >> /Fields [] >> >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 5 0 R >> >> /Contents 4 0 R >>",
				notdefCFFStreamObj("", []byte("BT /F1 12 Tf 3 Tr <0041> Tj ET")),
				"<< /Type /Font /Subtype /Type0 /BaseFont /HiddenDR /Encoding /Identity-H /DescendantFonts [6 0 R] >>",
				"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /HiddenDR /FontDescriptor 7 0 R /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> >>",
				"<< /Type /FontDescriptor /FontName /HiddenDR /Flags 4 /FontFile3 8 0 R >>",
				notdefCFFStreamObj("/Subtype /CIDFontType0C", cffBytes),
			),
		},
		{
			name: "page 2 content stream is unparseable",
			pdf: buildStructPDF(
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R 9 0 R] /Count 2 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 5 0 R >> >> /Contents 4 0 R >>",
				notdefCFFStreamObj("", []byte("BT /F1 12 Tf 3 Tr <0041> Tj ET")),
				"<< /Type /Font /Subtype /Type0 /BaseFont /HiddenBad /Encoding /Identity-H /DescendantFonts [6 0 R] >>",
				"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /HiddenBad /FontDescriptor 7 0 R /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> >>",
				"<< /Type /FontDescriptor /FontName /HiddenBad /Flags 4 /FontFile3 8 0 R >>",
				notdefCFFStreamObj("/Subtype /CIDFontType0C", cffBytes),
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 5 0 R >> >> /Contents 10 0 R >>",
				notdefCFFStreamObj("/Filter /FlateDecode", []byte("not-valid-zlib-data")),
			),
		},
		{
			name: "page 2 Contents array has a broken second stream",
			pdf: buildStructPDF(
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R 9 0 R] /Count 2 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 5 0 R >> >> /Contents 4 0 R >>",
				notdefCFFStreamObj("", []byte("BT /F1 12 Tf 3 Tr <0041> Tj ET")),
				"<< /Type /Font /Subtype /Type0 /BaseFont /HiddenArr /Encoding /Identity-H /DescendantFonts [6 0 R] >>",
				"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /HiddenArr /FontDescriptor 7 0 R /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> >>",
				"<< /Type /FontDescriptor /FontName /HiddenArr /Flags 4 /FontFile3 8 0 R >>",
				notdefCFFStreamObj("/Subtype /CIDFontType0C", cffBytes),
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 5 0 R >> >> /Contents [10 0 R 11 0 R] >>",
				notdefCFFStreamObj("", []byte("q Q")),
				notdefCFFStreamObj("/Filter /FlateDecode", []byte("corrupt-second-chunk")),
			),
		},
		{
			name: "ExtGState Font via gs fails closed",
			pdf: buildStructPDF(
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 5 0 R >> /ExtGState << /GS1 9 0 R >> >> /Contents 4 0 R >>",
				notdefCFFStreamObj("", []byte("BT /F1 12 Tf 3 Tr <0041> Tj ET /GS1 gs")),
				"<< /Type /Font /Subtype /Type0 /BaseFont /HiddenGS /Encoding /Identity-H /DescendantFonts [6 0 R] >>",
				"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /HiddenGS /FontDescriptor 7 0 R /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> >>",
				"<< /Type /FontDescriptor /FontName /HiddenGS /Flags 4 /FontFile3 8 0 R >>",
				notdefCFFStreamObj("/Subtype /CIDFontType0C", cffBytes),
				"<< /Type /ExtGState /Font [5 0 R 12] >>",
			),
		},
		{
			name: "ExtGState SMask group Form XObject paints visibly",
			pdf: buildStructPDF(
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 5 0 R >> /ExtGState << /GS1 9 0 R >> >> /Contents 4 0 R >>",
				notdefCFFStreamObj("", []byte("BT /F1 12 Tf 3 Tr <0041> Tj ET /GS1 gs")),
				"<< /Type /Font /Subtype /Type0 /BaseFont /HiddenMask /Encoding /Identity-H /DescendantFonts [6 0 R] >>",
				"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /HiddenMask /FontDescriptor 7 0 R /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> >>",
				"<< /Type /FontDescriptor /FontName /HiddenMask /Flags 4 /FontFile3 8 0 R >>",
				notdefCFFStreamObj("/Subtype /CIDFontType0C", cffBytes),
				"<< /Type /ExtGState /SMask << /Type /Mask /S /Alpha /G 10 0 R >> >>",
				notdefCFFStreamObj("/Type /XObject /Subtype /Form /BBox [0 0 50 50] /Resources << /Font << /F1 5 0 R >> >>", []byte("BT /F1 12 Tf <0041> Tj ET")),
			),
		},
		{
			name: "AcroForm Fields Kids field-level DR fails closed",
			pdf: buildStructPDF(
				"<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [9 0 R] >> >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 5 0 R >> >> /Contents 4 0 R >>",
				notdefCFFStreamObj("", []byte("BT /F1 12 Tf 3 Tr <0041> Tj ET")),
				"<< /Type /Font /Subtype /Type0 /BaseFont /HiddenFieldDR /Encoding /Identity-H /DescendantFonts [6 0 R] >>",
				"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /HiddenFieldDR /FontDescriptor 7 0 R /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> >>",
				"<< /Type /FontDescriptor /FontName /HiddenFieldDR /Flags 4 /FontFile3 8 0 R >>",
				notdefCFFStreamObj("/Subtype /CIDFontType0C", cffBytes),
				"<< /T (Group) /Kids [10 0 R] >>",
				"<< /T (Child) /FT /Tx /DR << /Font << /F1 5 0 R >> >> >>",
			),
		},
		{
			name: "AcroForm Fields detached widget AP shows visibly",
			pdf: buildStructPDF(
				"<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [9 0 R] >> >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 5 0 R >> >> /Contents 4 0 R >>",
				notdefCFFStreamObj("", []byte("BT /F1 12 Tf 3 Tr <0041> Tj ET")),
				"<< /Type /Font /Subtype /Type0 /BaseFont /HiddenDetachedAP /Encoding /Identity-H /DescendantFonts [6 0 R] >>",
				"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /HiddenDetachedAP /FontDescriptor 7 0 R /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> >>",
				"<< /Type /FontDescriptor /FontName /HiddenDetachedAP /Flags 4 /FontFile3 8 0 R >>",
				notdefCFFStreamObj("/Subtype /CIDFontType0C", cffBytes),
				"<< /Subtype /Widget /FT /Tx /T (W) /AP << /N 10 0 R >> >>",
				notdefCFFStreamObj("/Type /XObject /Subtype /Form /BBox [0 0 50 50] /Resources << /Font << /F1 5 0 R >> >>", []byte("BT /F1 10 Tf <0041> Tj ET")),
			),
		},
		{
			name: "annotation-level DR without AP fails closed",
			pdf: buildStructPDF(
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 5 0 R >> >> /Contents 4 0 R /Annots [9 0 R] >>",
				notdefCFFStreamObj("", []byte("BT /F1 12 Tf 3 Tr <0041> Tj ET")),
				"<< /Type /Font /Subtype /Type0 /BaseFont /HiddenAnnotDR /Encoding /Identity-H /DescendantFonts [6 0 R] >>",
				"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /HiddenAnnotDR /FontDescriptor 7 0 R /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> >>",
				"<< /Type /FontDescriptor /FontName /HiddenAnnotDR /Flags 4 /FontFile3 8 0 R >>",
				notdefCFFStreamObj("/Subtype /CIDFontType0C", cffBytes),
				"<< /Type /Annot /Subtype /Widget /Rect [0 0 50 50] /DR << /Font << /F1 5 0 R >> >> >>",
			),
		},
		{
			name: "cyclic Form XObjects fail closed",
			pdf: buildStructPDF(
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 5 0 R >> /XObject << /Fm1 9 0 R >> >> /Contents 4 0 R >>",
				notdefCFFStreamObj("", []byte("BT /F1 12 Tf 3 Tr <0041> Tj ET /Fm1 Do")),
				"<< /Type /Font /Subtype /Type0 /BaseFont /HiddenCycle /Encoding /Identity-H /DescendantFonts [6 0 R] >>",
				"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /HiddenCycle /FontDescriptor 7 0 R /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> >>",
				"<< /Type /FontDescriptor /FontName /HiddenCycle /Flags 4 /FontFile3 8 0 R >>",
				notdefCFFStreamObj("/Subtype /CIDFontType0C", cffBytes),
				notdefCFFStreamObj("/Type /XObject /Subtype /Form /BBox [0 0 50 50] /Resources << /XObject << /Fm2 10 0 R >> >>", []byte("/Fm2 Do")),
				notdefCFFStreamObj("/Type /XObject /Subtype /Form /BBox [0 0 50 50] /Resources << /XObject << /Fm1 9 0 R >> >>", []byte("/Fm1 Do")),
			),
		},
		{
			name: "partial Form Resources inheriting parent Font visibly fails closed",
			pdf: buildStructPDF(
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 5 0 R >> /XObject << /Fm1 9 0 R >> >> /Contents 4 0 R >>",
				notdefCFFStreamObj("", []byte("BT /F1 12 Tf 3 Tr <0041> Tj ET q 0 Tr /Fm1 Do Q")),
				"<< /Type /Font /Subtype /Type0 /BaseFont /HiddenPartialRes /Encoding /Identity-H /DescendantFonts [6 0 R] >>",
				"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /HiddenPartialRes /FontDescriptor 7 0 R /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> >>",
				"<< /Type /FontDescriptor /FontName /HiddenPartialRes /Flags 4 /FontFile3 8 0 R >>",
				notdefCFFStreamObj("/Subtype /CIDFontType0C", cffBytes),
				notdefCFFStreamObj("/Type /XObject /Subtype /Form /BBox [0 0 50 50] /Resources << /ProcSet [/PDF /Text] >>", []byte("BT /F1 12 Tf <0041> Tj ET")),
			),
		},
		{
			name: "inherited Tf across Form XObject shows visibly",
			pdf: buildStructPDF(
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 5 0 R >> /XObject << /Fm1 9 0 R >> >> /Contents 4 0 R >>",
				notdefCFFStreamObj("", []byte("BT /F1 12 Tf 3 Tr <0041> Tj 0 Tr ET /Fm1 Do")),
				"<< /Type /Font /Subtype /Type0 /BaseFont /HiddenInhTf /Encoding /Identity-H /DescendantFonts [6 0 R] >>",
				"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /HiddenInhTf /FontDescriptor 7 0 R /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> >>",
				"<< /Type /FontDescriptor /FontName /HiddenInhTf /Flags 4 /FontFile3 8 0 R >>",
				notdefCFFStreamObj("/Subtype /CIDFontType0C", cffBytes),
				notdefCFFStreamObj("/Type /XObject /Subtype /Form /BBox [0 0 50 50]", []byte("BT <0042> Tj ET")),
			),
		},
		{
			name: "Q followed immediately by comment delimiter restores visible mode",
			pdf:  testHiddenOCRPDF("q 3 Tr BT /F1 12 Tf <0041> Tj ET Q%restore\nBT /F1 12 Tf <0042> Tj ET", cffBytes, "", "", ""),
		},
		{
			name: "real operand 0.0 Tr restores visible mode",
			pdf:  testHiddenOCRPDF("BT /F1 12 Tf 3 Tr <0041> Tj 0.0 Tr <0042> Tj ET", cffBytes, "", "", ""),
		},
		{
			name: "glued operator QBT fails closed",
			pdf:  testHiddenOCRPDF("q 3 Tr BT /F1 12 Tf <0041> Tj ET QBT /F1 12 Tf <0042> Tj ET", cffBytes, "", "", ""),
		},
		{
			name: "digit-prefixed glued operator 0Tr fails closed",
			pdf:  testHiddenOCRPDF("BT /F1 12 Tf 3 Tr <0041> Tj 0Tr <0042> Tj ET", cffBytes, "", "", ""),
		},
		{
			name: "embedded-digit glued operator BT0Tr fails closed",
			pdf:  testHiddenOCRPDF("BT /F1 12 Tf 3 Tr <0041> Tj ET BT0Tr /F1 12 Tf <0042> Tj ET", cffBytes, "", "", ""),
		},
		{
			name: "ExtGState /Font selecting resourceless Type 3 font inheriting page resources fails closed",
			pdf: buildStructPDF(
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 5 0 R >> /ExtGState << /GS1 9 0 R >> >> /Contents 4 0 R >>",
				notdefCFFStreamObj("", []byte("BT /F1 12 Tf 3 Tr <0041> Tj /GS1 gs (a) Tj ET")),
				"<< /Type /Font /Subtype /Type0 /BaseFont /HiddenGST3 /Encoding /Identity-H /DescendantFonts [6 0 R] >>",
				"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /HiddenGST3 /FontDescriptor 7 0 R /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> >>",
				"<< /Type /FontDescriptor /FontName /HiddenGST3 /Flags 4 /FontFile3 8 0 R >>",
				notdefCFFStreamObj("/Subtype /CIDFontType0C", cffBytes),
				"<< /Type /ExtGState /Font [10 0 R 12] >>",
				"<< /Type /Font /Subtype /Type3 /FontBBox [0 0 1000 1000] /FontMatrix [0.001 0 0 0.001 0 0] /CharProcs << /a 11 0 R >> /Encoding << /Type /Encoding /Differences [97 /a] >> /FirstChar 97 /LastChar 97 /Widths [500] >>",
				notdefCFFStreamObj("", []byte("500 0 d0 BT /F1 12 Tf 0 Tr <0042> Tj ET")),
			),
		},
		{
			name: "unwalked inline Type0 in stream dict sharing FontFile3 fails closed",
			pdf: buildStructPDF(
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 5 0 R >> >> /Contents 4 0 R >>",
				notdefCFFStreamObj("", []byte("BT /F1 12 Tf 3 Tr <0041> Tj ET")),
				"<< /Type /Font /Subtype /Type0 /BaseFont /HiddenA /Encoding /Identity-H /DescendantFonts [6 0 R] >>",
				"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /HiddenA /FontDescriptor 7 0 R /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> >>",
				"<< /Type /FontDescriptor /FontName /HiddenA /Flags 4 /FontFile3 8 0 R >>",
				notdefCFFStreamObj("/Subtype /CIDFontType0C", cffBytes),
				// Unwalked Form XObject stream holding an inline Type0 sharing CIDFont 6 0 R.
				notdefCFFStreamObj("/Type /XObject /Subtype /Form /BBox [0 0 50 50] /Resources << /Font << /F2 << /Type /Font /Subtype /Type0 /BaseFont /Sneaky /Encoding /Identity-H /DescendantFonts [6 0 R] >> >> >>", []byte("")),
			),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			doc, alloc := newTestDoc(t, tc.pdf)
			fixes, err := fixInvisibleCFFNotdef(ctx, alloc, doc, Options{PreserveContent: true}, nil, "PDF/A-2b")
			if err != nil {
				t.Fatalf("fixInvisibleCFFNotdef: %v", err)
			}
			if len(fixes) != 0 || len(alloc.Pending()) != 0 {
				t.Errorf("expected fail-closed skip, got fixes=%v pending=%d", fixes, len(alloc.Pending()))
			}
		})
	}
}

func TestFixInvisibleCFFNotdef_InlineType0Font(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	cffBytes := testCIDKeyedCFF(nil, 1, 0)

	t.Run("invisible inline Type0 is fixed", func(t *testing.T) {
		t.Parallel()
		pdf := buildStructPDF(
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 << /Type /Font /Subtype /Type0 /BaseFont /InlineOCR /Encoding /Identity-H /DescendantFonts [5 0 R] >> >> >> /Contents 4 0 R >>",
			notdefCFFStreamObj("", []byte("BT /F1 12 Tf 3 Tr <0041> Tj ET")),
			"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /InlineOCR /FontDescriptor 6 0 R /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> >>",
			"<< /Type /FontDescriptor /FontName /InlineOCR /Flags 4 /FontFile3 7 0 R >>",
			notdefCFFStreamObj("/Subtype /CIDFontType0C", cffBytes),
		)
		doc, alloc := newTestDoc(t, pdf)
		fixes, err := fixInvisibleCFFNotdef(ctx, alloc, doc, Options{PreserveContent: true}, nil, "PDF/A-2b")
		if err != nil {
			t.Fatalf("fixInvisibleCFFNotdef: %v", err)
		}
		if len(fixes) != 1 {
			t.Fatalf("fixes = %v, want 1", fixes)
		}
		reread, _ := notdefRewriteAndReopen(t, doc, alloc.Pending())
		errs, err := compliance.ValidatePDFA(ctx, reread, models.PDFA2b)
		if err != nil {
			t.Fatalf("ValidatePDFA: %v", err)
		}
		if n := notdefCountViolations(toViolations(errs)); n != 0 {
			t.Errorf("remaining .notdef violations = %d, want 0", n)
		}
	})

	t.Run("visible inline Type0 stays untouched", func(t *testing.T) {
		t.Parallel()
		pdf := buildStructPDF(
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 << /Type /Font /Subtype /Type0 /BaseFont /InlineOCR /Encoding /Identity-H /DescendantFonts [5 0 R] >> >> >> /Contents 4 0 R >>",
			notdefCFFStreamObj("", []byte("BT /F1 12 Tf 0 Tr <0041> Tj ET")),
			"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /InlineOCR /FontDescriptor 6 0 R /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> >>",
			"<< /Type /FontDescriptor /FontName /InlineOCR /Flags 4 /FontFile3 7 0 R >>",
			notdefCFFStreamObj("/Subtype /CIDFontType0C", cffBytes),
		)
		doc, alloc := newTestDoc(t, pdf)
		fixes, err := fixInvisibleCFFNotdef(ctx, alloc, doc, Options{PreserveContent: true}, nil, "PDF/A-2b")
		if err != nil {
			t.Fatalf("fixInvisibleCFFNotdef: %v", err)
		}
		if len(fixes) != 0 || len(alloc.Pending()) != 0 {
			t.Errorf("expected no mutation, got fixes=%v pending=%d", fixes, len(alloc.Pending()))
		}
	})
}

func TestFixInvisibleCFFNotdef_PartialSubsetAndCIDSet(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	// Partial subset already holding CID 1; content shows CID 1, CID 2, CID 3.
	cffBytes := testCIDKeyedCFF([]uint16{1}, 2, 1000)

	t.Run("existing indirect FontDescriptor /CIDSet is updated atomically", func(t *testing.T) {
		t.Parallel()
		// Original /CIDSet covers CID 0 and CID 1 (bits 7 and 6 -> 0xC0).
		cidSet := []byte{0xC0}
		pdf := buildStructPDF(
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 5 0 R >> >> /Contents 4 0 R >>",
			notdefCFFStreamObj("", []byte("BT /F1 12 Tf 3 Tr <000100020003> Tj ET")),
			"<< /Type /Font /Subtype /Type0 /BaseFont /ABCDEF+SubsetOCR /Encoding /Identity-H /DescendantFonts [6 0 R] >>",
			"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /ABCDEF+SubsetOCR /FontDescriptor 7 0 R /DW 1000 /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> >>",
			"<< /Type /FontDescriptor /FontName /ABCDEF+SubsetOCR /Flags 4 /FontFile3 8 0 R /CIDSet 9 0 R >>",
			notdefCFFStreamObj("/Subtype /CIDFontType0C", cffBytes),
			notdefCFFStreamObj("", cidSet),
		)
		doc, alloc := newTestDoc(t, pdf)
		fixes, err := fixInvisibleCFFNotdef(ctx, alloc, doc, Options{PreserveContent: true}, nil, "PDF/A-2b")
		if err != nil {
			t.Fatalf("fixInvisibleCFFNotdef: %v", err)
		}
		if len(fixes) != 1 || !strings.Contains(fixes[0], "/CIDSet") {
			t.Fatalf("fixes = %v, want 1 fix mentioning /CIDSet", fixes)
		}
		reread, _ := notdefRewriteAndReopen(t, doc, alloc.Pending())
		errs, err := compliance.ValidatePDFA(ctx, reread, models.PDFA2b)
		if err != nil {
			t.Fatalf("ValidatePDFA: %v", err)
		}
		vs := toViolations(errs)
		if n := notdefCountViolations(vs); n != 0 {
			t.Errorf("remaining .notdef violations = %d, want 0", n)
		}
		if notdefHasCIDSetViolation(vs) {
			t.Error("remaining /CIDSet violation after atomic update")
		}
	})

	t.Run("direct FontDescriptor with /CIDSet is skipped cleanly", func(t *testing.T) {
		t.Parallel()
		cidSet := []byte{0xC0}
		pdf := buildStructPDF(
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 5 0 R >> >> /Contents 4 0 R >>",
			notdefCFFStreamObj("", []byte("BT /F1 12 Tf 3 Tr <00010002> Tj ET")),
			"<< /Type /Font /Subtype /Type0 /BaseFont /ABCDEF+DirectFD /Encoding /Identity-H /DescendantFonts [6 0 R] >>",
			"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /ABCDEF+DirectFD /FontDescriptor << /Type /FontDescriptor /FontName /ABCDEF+DirectFD /Flags 4 /FontFile3 7 0 R /CIDSet 8 0 R >> /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> >>",
			notdefCFFStreamObj("/Subtype /CIDFontType0C", cffBytes),
			notdefCFFStreamObj("", cidSet),
		)
		doc, alloc := newTestDoc(t, pdf)
		fixes, err := fixInvisibleCFFNotdef(ctx, alloc, doc, Options{PreserveContent: true}, nil, "PDF/A-2b")
		if err != nil {
			t.Fatalf("fixInvisibleCFFNotdef: %v", err)
		}
		if len(fixes) != 0 || len(alloc.Pending()) != 0 {
			t.Errorf("expected skip on direct FontDescriptor /CIDSet, got fixes=%v pending=%d", fixes, len(alloc.Pending()))
		}
	})
}

func TestFixInvisibleCFFNotdef_CIDZeroAndDecodeNotdef(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	cffBytes := testCIDKeyedCFF(nil, 1, 0)

	t.Run("CID 0 alone is a no-op", func(t *testing.T) {
		t.Parallel()
		pdf := testHiddenOCRPDF("BT /F1 12 Tf 3 Tr <0000> Tj ET", cffBytes, "", "", "")
		doc, alloc := newTestDoc(t, pdf)
		fixes, err := fixInvisibleCFFNotdef(ctx, alloc, doc, Options{PreserveContent: true}, nil, "PDF/A-2b")
		if err != nil {
			t.Fatalf("fixInvisibleCFFNotdef: %v", err)
		}
		if len(fixes) != 0 || len(alloc.Pending()) != 0 {
			t.Errorf("expected no-op for CID 0 alone, got fixes=%v pending=%d", fixes, len(alloc.Pending()))
		}
	})

	t.Run("CID 0 plus non-zero CID fixes non-zero and leaves CID 0 residual", func(t *testing.T) {
		t.Parallel()
		pdf := testHiddenOCRPDF("BT /F1 12 Tf 3 Tr <00000041> Tj ET", cffBytes, "", "", "")
		doc, alloc := newTestDoc(t, pdf)
		fixes, err := fixInvisibleCFFNotdef(ctx, alloc, doc, Options{PreserveContent: true}, nil, "PDF/A-2b")
		if err != nil {
			t.Fatalf("fixInvisibleCFFNotdef: %v", err)
		}
		if len(fixes) != 1 {
			t.Fatalf("fixes = %v, want 1", fixes)
		}
		reread, _ := notdefRewriteAndReopen(t, doc, alloc.Pending())
		errs, err := compliance.ValidatePDFA(ctx, reread, models.PDFA2b)
		if err != nil {
			t.Fatalf("ValidatePDFA: %v", err)
		}
		// Exactly 1 residual .notdef violation for CID 0; CID 65 is resolved.
		if n := notdefCountViolations(toViolations(errs)); n != 1 {
			t.Errorf("remaining .notdef violations = %d, want 1 (for CID 0)", n)
		}
	})

	t.Run("odd-length Identity-H tail is left untouched", func(t *testing.T) {
		t.Parallel()
		pdf := testHiddenOCRPDF("BT /F1 12 Tf 3 Tr <0041FF> Tj ET", cffBytes, "", "", "")
		doc, alloc := newTestDoc(t, pdf)
		fixes, err := fixInvisibleCFFNotdef(ctx, alloc, doc, Options{PreserveContent: true}, nil, "PDF/A-2b")
		if err != nil {
			t.Fatalf("fixInvisibleCFFNotdef: %v", err)
		}
		if len(fixes) != 0 || len(alloc.Pending()) != 0 {
			t.Errorf("expected no-op on odd-length Identity tail, got fixes=%v pending=%d", fixes, len(alloc.Pending()))
		}
	})
}

func TestFixInvisibleCFFNotdef_SkipsNonBareCIDCFF(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("OpenType OTTO FontFile3 is skipped", func(t *testing.T) {
		t.Parallel()
		otto := []byte("OTTO\x00\x01\x00\x00\x00\x00\x00\x00")
		pdf := buildStructPDF(
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 5 0 R >> >> /Contents 4 0 R >>",
			notdefCFFStreamObj("", []byte("BT /F1 12 Tf 3 Tr <0041> Tj ET")),
			"<< /Type /Font /Subtype /Type0 /BaseFont /OTFont /Encoding /Identity-H /DescendantFonts [6 0 R] >>",
			"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /OTFont /FontDescriptor 7 0 R /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> >>",
			"<< /Type /FontDescriptor /FontName /OTFont /Flags 4 /FontFile3 8 0 R >>",
			notdefCFFStreamObj("/Subtype /OpenType", otto),
		)
		doc, alloc := newTestDoc(t, pdf)
		fixes, err := fixInvisibleCFFNotdef(ctx, alloc, doc, Options{PreserveContent: true}, nil, "PDF/A-2b")
		if err != nil {
			t.Fatalf("fixInvisibleCFFNotdef: %v", err)
		}
		if len(fixes) != 0 || len(alloc.Pending()) != 0 {
			t.Errorf("expected skip on /OpenType, got fixes=%v pending=%d", fixes, len(alloc.Pending()))
		}
	})

	t.Run("name-keyed CFF under CIDFontType0C is skipped", func(t *testing.T) {
		t.Parallel()
		named := fontbuild.CFF{
			FontName: "NameKeyed",
			Glyphs:   []fontbuild.Glyph{{Name: "A", Advance: 600}},
		}.Build()
		pdf := testHiddenOCRPDF("BT /F1 12 Tf 3 Tr <0041> Tj ET", named, "", "", "")
		doc, alloc := newTestDoc(t, pdf)
		fixes, err := fixInvisibleCFFNotdef(ctx, alloc, doc, Options{PreserveContent: true}, nil, "PDF/A-2b")
		if err != nil {
			t.Fatalf("fixInvisibleCFFNotdef: %v", err)
		}
		if len(fixes) != 0 || len(alloc.Pending()) != 0 {
			t.Errorf("expected skip on name-keyed CFF, got fixes=%v pending=%d", fixes, len(alloc.Pending()))
		}
	})
}

func TestFixInvisibleCFFNotdef_EmbeddedEncodingCMap(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	cffBytes := testCIDKeyedCFF(nil, 1, 1000)
	encCMap := testEmbeddedCIDCMap(map[uint16]uint16{
		0x0001: 42,
		0x0002: 100,
	})
	pdf := buildStructPDF(
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 5 0 R >> >> /Contents 4 0 R >>",
		notdefCFFStreamObj("", []byte("BT /F1 12 Tf 3 Tr <00010002> Tj ET")),
		"<< /Type /Font /Subtype /Type0 /BaseFont /CustomEncOCR /Encoding 9 0 R /DescendantFonts [6 0 R] >>",
		"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /CustomEncOCR /FontDescriptor 7 0 R /DW 1000 /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> >>",
		"<< /Type /FontDescriptor /FontName /CustomEncOCR /Flags 4 /FontFile3 8 0 R >>",
		notdefCFFStreamObj("/Subtype /CIDFontType0C", cffBytes),
		notdefCFFStreamObj("/Type /CMap /CMapName /CustomOCR /WMode 0 /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >>", []byte(encCMap)),
	)
	doc, alloc := newTestDoc(t, pdf)
	fixes, err := fixInvisibleCFFNotdef(ctx, alloc, doc, Options{PreserveContent: true}, nil, "PDF/A-2b")
	if err != nil {
		t.Fatalf("fixInvisibleCFFNotdef: %v", err)
	}
	if len(fixes) != 1 {
		t.Fatalf("fixes = %v, want 1", fixes)
	}
	reread, _ := notdefRewriteAndReopen(t, doc, alloc.Pending())
	errs, err := compliance.ValidatePDFA(ctx, reread, models.PDFA2b)
	if err != nil {
		t.Fatalf("ValidatePDFA: %v", err)
	}
	if n := notdefCountViolations(toViolations(errs)); n != 0 {
		t.Errorf("remaining .notdef violations = %d, want 0", n)
	}
}

func TestFixInvisibleCFFNotdef_DeterminismAndIdempotency(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	cffBytes := testCIDKeyedCFF(nil, 1, 0)
	pdf := testHiddenOCRPDF("BT /F1 12 Tf 3 Tr <25A100410042> Tj ET", cffBytes, " /DW 1000", "", "")

	doc1, alloc1 := newTestDoc(t, pdf)
	fixes1, err := fixInvisibleCFFNotdef(ctx, alloc1, doc1, Options{PreserveContent: true}, nil, "PDF/A-2b")
	if err != nil || len(fixes1) != 1 {
		t.Fatalf("run 1: fixes=%v err=%v", fixes1, err)
	}
	doc2, alloc2 := newTestDoc(t, pdf)
	fixes2, err := fixInvisibleCFFNotdef(ctx, alloc2, doc2, Options{PreserveContent: true}, nil, "PDF/A-2b")
	if err != nil || len(fixes2) != 1 {
		t.Fatalf("run 2: fixes=%v err=%v", fixes2, err)
	}

	s1, ok1 := alloc1.Pending()[8].(ast.PdfStream)
	s2, ok2 := alloc2.Pending()[8].(ast.PdfStream)
	if !ok1 || !ok2 {
		t.Fatalf("expected rewritten FontFile3 streams, got ok=(%v,%v)", ok1, ok2)
	}
	b1, err := s1.Bytes(ctx)
	if err != nil {
		t.Fatalf("s1.Bytes: %v", err)
	}
	b2, err := s2.Bytes(ctx)
	if err != nil {
		t.Fatalf("s2.Bytes: %v", err)
	}
	if !bytes.Equal(b1, b2) {
		t.Error("non-deterministic FontFile3 stream bytes across runs")
	}

	// Second pass on the rewritten PDF must be a complete no-op.
	_, raw := notdefRewriteAndReopen(t, doc1, alloc1.Pending())
	doc3, alloc3 := newTestDoc(t, raw)
	fixes3, err := fixInvisibleCFFNotdef(ctx, alloc3, doc3, Options{PreserveContent: true}, nil, "PDF/A-2b")
	if err != nil {
		t.Fatalf("second pass: %v", err)
	}
	if len(fixes3) != 0 || len(alloc3.Pending()) != 0 {
		t.Errorf("second pass not idempotent: fixes=%v pending=%d", fixes3, len(alloc3.Pending()))
	}
}

func TestFixInvisibleCFFNotdef_DefaultModePreserveContentFalse(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	cffBytes := testCIDKeyedCFF(nil, 1, 1000)
	toUni := testToUnicodeCMap(map[uint16]rune{65: 'A', 66: 'B'})
	pdf := testHiddenOCRPDF("BT /F1 12 Tf 3 Tr 100 700 Td <00410042> Tj ET", cffBytes, " /DW 1000", "", toUni)

	doc, alloc := newTestDoc(t, pdf)
	if _, err := RemediatePDFA(ctx, doc, alloc, models.PDFA2b, Options{PreserveContent: false}); err != nil {
		t.Fatalf("RemediatePDFA(PreserveContent=false): %v", err)
	}
	reread, _ := notdefRewriteAndReopen(t, doc, alloc.Pending())
	errs, err := compliance.ValidatePDFA(ctx, reread, models.PDFA2b)
	if err != nil {
		t.Fatalf("ValidatePDFA: %v", err)
	}
	if n := notdefCountViolations(toViolations(errs)); n != 0 {
		t.Errorf("remaining .notdef violations = %d, want 0", n)
	}
	if got := notdefExtractPageTextWithHidden(t, reread); !strings.Contains(got, "AB") {
		t.Errorf("extracted text = %q, want to contain AB", got)
	}
}

func TestFixInvisibleCFFNotdef_InheritedResourcesAndResourcelessDAG(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	cffBytes := testCIDKeyedCFF(nil, 1, 1000)

	t.Run("page inherits Resources from Pages node", func(t *testing.T) {
		t.Parallel()
		pdf := buildStructPDF(
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 /Resources << /Font << /F1 5 0 R >> >> >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R >>",
			notdefCFFStreamObj("", []byte("BT /F1 12 Tf 3 Tr <0041> Tj ET")),
			"<< /Type /Font /Subtype /Type0 /BaseFont /InhPageRes /Encoding /Identity-H /DescendantFonts [6 0 R] >>",
			"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /InhPageRes /FontDescriptor 7 0 R /DW 1000 /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> >>",
			"<< /Type /FontDescriptor /FontName /InhPageRes /Flags 4 /FontFile3 8 0 R >>",
			notdefCFFStreamObj("/Subtype /CIDFontType0C", cffBytes),
		)
		doc, alloc := newTestDoc(t, pdf)
		fixes, err := fixInvisibleCFFNotdef(ctx, alloc, doc, Options{PreserveContent: true}, nil, "PDF/A-2b")
		if err != nil || len(fixes) != 1 {
			t.Fatalf("fixInvisibleCFFNotdef: fixes=%v err=%v", fixes, err)
		}
		reread, _ := notdefRewriteAndReopen(t, doc, alloc.Pending())
		errs, err := compliance.ValidatePDFA(ctx, reread, models.PDFA2b)
		if err != nil {
			t.Fatalf("ValidatePDFA: %v", err)
		}
		if n := notdefCountViolations(toViolations(errs)); n != 0 {
			t.Errorf("remaining .notdef violations = %d, want 0", n)
		}
	})

	t.Run("partial Form Resources inherits invisible Font from parent", func(t *testing.T) {
		t.Parallel()
		pdf := buildStructPDF(
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 5 0 R >> /XObject << /Fm1 9 0 R >> >> /Contents 4 0 R >>",
			notdefCFFStreamObj("", []byte("q 3 Tr /Fm1 Do Q")),
			"<< /Type /Font /Subtype /Type0 /BaseFont /PartialResInvis /Encoding /Identity-H /DescendantFonts [6 0 R] >>",
			"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /PartialResInvis /FontDescriptor 7 0 R /DW 1000 /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> >>",
			"<< /Type /FontDescriptor /FontName /PartialResInvis /Flags 4 /FontFile3 8 0 R >>",
			notdefCFFStreamObj("/Subtype /CIDFontType0C", cffBytes),
			notdefCFFStreamObj("/Type /XObject /Subtype /Form /BBox [0 0 50 50] /Resources << /ProcSet [/PDF /Text] >>", []byte("BT /F1 12 Tf <0041> Tj ET")),
		)
		doc, alloc := newTestDoc(t, pdf)
		fixes, err := fixInvisibleCFFNotdef(ctx, alloc, doc, Options{PreserveContent: true}, nil, "PDF/A-2b")
		if err != nil || len(fixes) != 1 {
			t.Fatalf("fixInvisibleCFFNotdef: fixes=%v err=%v", fixes, err)
		}
		reread, _ := notdefRewriteAndReopen(t, doc, alloc.Pending())
		errs, err := compliance.ValidatePDFA(ctx, reread, models.PDFA2b)
		if err != nil {
			t.Fatalf("ValidatePDFA: %v", err)
		}
		if n := notdefCountViolations(toViolations(errs)); n != 0 {
			t.Errorf("remaining .notdef violations = %d, want 0", n)
		}
	})

	t.Run("resourceless Form XObject DAG collapses via resKey memoization", func(t *testing.T) {
		t.Parallel()
		// 6-level binary DAG of resourceless Form XObjects inheriting Page
		// Resources: without resKey memoization this walks 2^6 times; with
		// memoization it walks each form once.
		objs := []string{
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 5 0 R >> /XObject << /Fm0 9 0 R /Fm1 10 0 R /Fm2 11 0 R /Fm3 12 0 R /Fm4 13 0 R /Fm5 14 0 R >> >> /Contents 4 0 R >>",
			notdefCFFStreamObj("", []byte("q 3 Tr /Fm0 Do Q")),
			"<< /Type /Font /Subtype /Type0 /BaseFont /DAGOCR /Encoding /Identity-H /DescendantFonts [6 0 R] >>",
			"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /DAGOCR /FontDescriptor 7 0 R /DW 1000 /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> >>",
			"<< /Type /FontDescriptor /FontName /DAGOCR /Flags 4 /FontFile3 8 0 R >>",
			notdefCFFStreamObj("/Subtype /CIDFontType0C", cffBytes),
			notdefCFFStreamObj("/Type /XObject /Subtype /Form /BBox [0 0 50 50]", []byte("/Fm1 Do /Fm1 Do")),
			notdefCFFStreamObj("/Type /XObject /Subtype /Form /BBox [0 0 50 50]", []byte("/Fm2 Do /Fm2 Do")),
			notdefCFFStreamObj("/Type /XObject /Subtype /Form /BBox [0 0 50 50]", []byte("/Fm3 Do /Fm3 Do")),
			notdefCFFStreamObj("/Type /XObject /Subtype /Form /BBox [0 0 50 50]", []byte("/Fm4 Do /Fm4 Do")),
			notdefCFFStreamObj("/Type /XObject /Subtype /Form /BBox [0 0 50 50]", []byte("/Fm5 Do /Fm5 Do")),
			notdefCFFStreamObj("/Type /XObject /Subtype /Form /BBox [0 0 50 50]", []byte("BT /F1 12 Tf <0041> Tj ET")),
		}
		pdf := buildStructPDF(objs...)
		doc, alloc := newTestDoc(t, pdf)
		fixes, err := fixInvisibleCFFNotdef(ctx, alloc, doc, Options{PreserveContent: true}, nil, "PDF/A-2b")
		if err != nil || len(fixes) != 1 {
			t.Fatalf("fixInvisibleCFFNotdef DAG: fixes=%v err=%v", fixes, err)
		}
		reread, _ := notdefRewriteAndReopen(t, doc, alloc.Pending())
		errs, err := compliance.ValidatePDFA(ctx, reread, models.PDFA2b)
		if err != nil {
			t.Fatalf("ValidatePDFA: %v", err)
		}
		if n := notdefCountViolations(toViolations(errs)); n != 0 {
			t.Errorf("remaining .notdef violations = %d, want 0", n)
		}
	})
}

func TestFixInvisibleCFFNotdef_PendingWidthsEncodingNullCIDSetAndPerString(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	cffBytes := testCIDKeyedCFF(nil, 1, 1000)

	t.Run("liveWidthCIDFont reads pending indirect W and DW from alloc", func(t *testing.T) {
		t.Parallel()
		pdf := buildStructPDF(
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 5 0 R >> >> /Contents 4 0 R >>",
			notdefCFFStreamObj("", []byte("BT /F1 12 Tf 3 Tr <00410042> Tj ET")),
			"<< /Type /Font /Subtype /Type0 /BaseFont /PendingWidth /Encoding /Identity-H /DescendantFonts [6 0 R] >>",
			"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /PendingWidth /FontDescriptor 7 0 R /W 9 0 R /DW 10 0 R /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> >>",
			"<< /Type /FontDescriptor /FontName /PendingWidth /Flags 4 /FontFile3 8 0 R >>",
			notdefCFFStreamObj("/Subtype /CIDFontType0C", cffBytes),
			"[65 [100]]",
			"200",
		)
		doc, alloc := newTestDoc(t, pdf)
		alloc.AllocAt(9, ast.PdfArray{ast.PdfInt(65), ast.PdfArray{ast.PdfInt(777)}})
		alloc.AllocAt(10, ast.PdfInt(888))

		fixes, err := fixInvisibleCFFNotdef(ctx, alloc, doc, Options{PreserveContent: true}, nil, "PDF/A-2b")
		if err != nil || len(fixes) != 1 {
			t.Fatalf("fixInvisibleCFFNotdef: fixes=%v err=%v", fixes, err)
		}
		stream, ok := alloc.Pending()[8].(ast.PdfStream)
		if !ok {
			t.Fatal("expected rewritten FontFile3 stream in alloc.Pending()[8]")
		}
		newCFF, err := doc.DecodeStream(ctx, stream)
		if err != nil {
			t.Fatalf("DecodeStream: %v", err)
		}
		widths, err := cff.CIDWidths(ctx, newCFF)
		if err != nil {
			t.Fatalf("CIDWidths: %v", err)
		}
		if widths[65] != 777 || widths[66] != 888 {
			t.Errorf("synthesized widths = (65:%v, 66:%v), want (777, 888)", widths[65], widths[66])
		}
	})

	t.Run("liveEncodingFont reads pending UseCMap stream from alloc", func(t *testing.T) {
		t.Parallel()
		childCMap := "/CIDInit /ProcSet findresource begin\n12 dict begin\nbegincmap\n/CMapName /Child def\n/CMapType 1 def\n1 begincodespacerange\n<0000> <FFFF>\nendcodespacerange\nendcmap\nend\nend\n"
		emptyBase := "/CIDInit /ProcSet findresource begin\n12 dict begin\nbegincmap\n/CMapName /Base def\n/CMapType 1 def\n1 begincodespacerange\n<0000> <FFFF>\nendcodespacerange\nendcmap\nend\nend\n"
		pendingBase := testEmbeddedCIDCMap(map[uint16]uint16{0x0001: 77})
		pdf := buildStructPDF(
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 5 0 R >> >> /Contents 4 0 R >>",
			notdefCFFStreamObj("", []byte("BT /F1 12 Tf 3 Tr <0001> Tj ET")),
			"<< /Type /Font /Subtype /Type0 /BaseFont /PendingUseCMap /Encoding 9 0 R /DescendantFonts [6 0 R] >>",
			"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /PendingUseCMap /FontDescriptor 7 0 R /DW 1000 /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> >>",
			"<< /Type /FontDescriptor /FontName /PendingUseCMap /Flags 4 /FontFile3 8 0 R >>",
			notdefCFFStreamObj("/Subtype /CIDFontType0C", cffBytes),
			notdefCFFStreamObj("/Type /CMap /CMapName /Child /WMode 0 /UseCMap 10 0 R /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >>", []byte(childCMap)),
			notdefCFFStreamObj("/Type /CMap /CMapName /Base /WMode 0 /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >>", []byte(emptyBase)),
		)
		doc, alloc := newTestDoc(t, pdf)
		alloc.AllocAt(10, ast.NewStream(ast.PdfDict{
			"Type":     ast.PdfName("CMap"),
			"CMapName": ast.PdfName("Base"),
			"WMode":    ast.PdfInt(0),
		}, []byte(pendingBase)))

		fixes, err := fixInvisibleCFFNotdef(ctx, alloc, doc, Options{PreserveContent: true}, nil, "PDF/A-2b")
		if err != nil || len(fixes) != 1 {
			t.Fatalf("fixInvisibleCFFNotdef pending UseCMap: fixes=%v err=%v", fixes, err)
		}
		stream, ok := alloc.Pending()[8].(ast.PdfStream)
		if !ok {
			t.Fatal("expected rewritten FontFile3 stream")
		}
		newCFF, err := doc.DecodeStream(ctx, stream)
		if err != nil {
			t.Fatalf("DecodeStream: %v", err)
		}
		valid, err := cff.ValidCIDs(newCFF)
		if err != nil || !valid[77] {
			t.Errorf("ValidCIDs[77] = %v (err=%v), want true", valid[77], err)
		}
	})

	t.Run("CIDSet null is treated as absent", func(t *testing.T) {
		t.Parallel()
		pdf := buildStructPDF(
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 5 0 R >> >> /Contents 4 0 R >>",
			notdefCFFStreamObj("", []byte("BT /F1 12 Tf 3 Tr <0041> Tj ET")),
			"<< /Type /Font /Subtype /Type0 /BaseFont /NullCIDSet /Encoding /Identity-H /DescendantFonts [6 0 R] >>",
			"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /NullCIDSet /FontDescriptor 7 0 R /DW 1000 /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> >>",
			"<< /Type /FontDescriptor /FontName /NullCIDSet /Flags 4 /FontFile3 8 0 R /CIDSet null >>",
			notdefCFFStreamObj("/Subtype /CIDFontType0C", cffBytes),
		)
		doc, alloc := newTestDoc(t, pdf)
		fixes, err := fixInvisibleCFFNotdef(ctx, alloc, doc, Options{PreserveContent: true}, nil, "PDF/A-4")
		if err != nil || len(fixes) != 1 {
			t.Fatalf("fixInvisibleCFFNotdef: fixes=%v err=%v", fixes, err)
		}
		if strings.Contains(fixes[0], "/CIDSet") {
			t.Errorf("unexpected /CIDSet update for /CIDSet null: %q", fixes[0])
		}
		if _, touchedFD := alloc.Pending()[7]; touchedFD {
			t.Error("FontDescriptor was modified despite /CIDSet null")
		}
	})

	t.Run("resolveLiveObject chases chained pending indirect refs and rejects cycles", func(t *testing.T) {
		t.Parallel()
		pdf := buildStructPDF(
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 5 0 R >> >> /Contents 4 0 R >>",
			notdefCFFStreamObj("", []byte("BT /F1 12 Tf 3 Tr <0041> Tj ET")),
			"<< /Type /Font /Subtype /Type0 /BaseFont /ChainedCIDSet /Encoding /Identity-H /DescendantFonts [6 0 R] >>",
			"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /ChainedCIDSet /FontDescriptor 7 0 R /DW 1000 /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> >>",
			"<< /Type /FontDescriptor /FontName /ChainedCIDSet /Flags 4 /FontFile3 8 0 R /CIDSet 9 0 R >>",
			notdefCFFStreamObj("/Subtype /CIDFontType0C", cffBytes),
			"null",
			"null",
			"null",
		)
		doc, alloc := newTestDoc(t, pdf)
		// Chain 9 -> 10 -> null through alloc.Pending(): hasLiveCIDSet must treat as absent.
		if !alloc.AllocAt(9, ast.PdfIndirectRef{ObjectNum: 10}) || !alloc.AllocAt(10, ast.PdfNull{}) {
			t.Fatal("AllocAt failed for chained indirect test objects")
		}
		got, err := resolveLiveObject(ctx, alloc, doc, ast.PdfIndirectRef{ObjectNum: 9})
		if err != nil {
			t.Fatalf("resolveLiveObject(chain): %v", err)
		}
		if _, isNull := got.(ast.PdfNull); !isNull {
			t.Fatalf("resolveLiveObject(chain) = %T, want PdfNull", got)
		}
		has, err := hasLiveCIDSet(ctx, alloc, doc, ast.PdfDict{"CIDSet": ast.PdfIndirectRef{ObjectNum: 9}})
		if err != nil || has {
			t.Fatalf("hasLiveCIDSet(chained null) = (%v, %v), want (false, nil)", has, err)
		}
		// Self-referential pending cycle must return an error instead of looping.
		if !alloc.AllocAt(11, ast.PdfIndirectRef{ObjectNum: 11}) {
			t.Fatal("AllocAt failed for cycle test object")
		}
		if _, err := resolveLiveObject(ctx, alloc, doc, ast.PdfIndirectRef{ObjectNum: 11}); err == nil {
			t.Error("resolveLiveObject(cycle) = nil, want error")
		}
	})

	t.Run("per-string decode synthesizes valid CIDs despite malformed string on another page", func(t *testing.T) {
		t.Parallel()
		// Put the odd-length 3-byte Identity-H string on Page 1 (where
		// ValidatePDFA evaluates decode-level .notdef once per font object)
		// and valid CID 65 on Page 2.
		pdf := buildStructPDF(
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R 9 0 R] /Count 2 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 5 0 R >> >> /Contents 4 0 R >>",
			notdefCFFStreamObj("", []byte("BT /F1 12 Tf 3 Tr <0042FF> Tj ET")),
			"<< /Type /Font /Subtype /Type0 /BaseFont /PerString /Encoding /Identity-H /DescendantFonts [6 0 R] >>",
			"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /PerString /FontDescriptor 7 0 R /DW 1000 /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> >>",
			"<< /Type /FontDescriptor /FontName /PerString /Flags 4 /FontFile3 8 0 R >>",
			notdefCFFStreamObj("/Subtype /CIDFontType0C", cffBytes),
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 5 0 R >> >> /Contents 10 0 R >>",
			notdefCFFStreamObj("", []byte("BT /F1 12 Tf 3 Tr <0041> Tj ET")),
		)
		doc, alloc := newTestDoc(t, pdf)
		beforeErrs, err := compliance.ValidatePDFA(ctx, doc, models.PDFA2b)
		if err != nil {
			t.Fatalf("ValidatePDFA(before): %v", err)
		}
		if n := notdefCountViolations(toViolations(beforeErrs)); n != 2 {
			t.Fatalf("precondition: .notdef violations = %d, want 2", n)
		}
		fixes, err := fixInvisibleCFFNotdef(ctx, alloc, doc, Options{PreserveContent: true}, nil, "PDF/A-2b")
		if err != nil || len(fixes) != 1 {
			t.Fatalf("fixInvisibleCFFNotdef: fixes=%v err=%v", fixes, err)
		}
		reread, _ := notdefRewriteAndReopen(t, doc, alloc.Pending())
		_, ff3 := notdefResolvePage1FontDescriptorAndFF3(t, reread)
		newCFF, err := reread.DecodeStream(ctx, ff3)
		if err != nil {
			t.Fatalf("DecodeStream(FontFile3): %v", err)
		}
		valid, err := cff.ValidCIDs(newCFF)
		if err != nil || !valid[65] {
			t.Errorf("ValidCIDs[65] = %v (err=%v), want true", valid[65], err)
		}
		errs, err := compliance.ValidatePDFA(ctx, reread, models.PDFA2b)
		if err != nil {
			t.Fatalf("ValidatePDFA(after): %v", err)
		}
		// Page 2's CID 65 is now resolved; only Page 1's odd-length tail remains.
		if n := notdefCountViolations(toViolations(errs)); n != 1 {
			t.Errorf("remaining .notdef violations = %d, want 1", n)
		}
	})

	t.Run("partial ToUnicode at PDF/A-2u converges cleanly", func(t *testing.T) {
		t.Parallel()
		partialToUni := testToUnicodeCMap(map[uint16]rune{65: 'A'})
		pdf := testHiddenOCRPDF("BT /F1 12 Tf 3 Tr 100 700 Td <00410042> Tj ET", cffBytes, " /DW 1000", "", partialToUni)
		doc, alloc := newTestDoc(t, pdf)
		if _, err := RemediatePDFA(ctx, doc, alloc, models.PDFA2u, Options{PreserveContent: true}); err != nil {
			t.Fatalf("RemediatePDFA(PDFA2u): %v", err)
		}
		reread, raw := notdefRewriteAndReopen(t, doc, alloc.Pending())
		errs, err := compliance.ValidatePDFA(ctx, reread, models.PDFA2u)
		if err != nil {
			t.Fatalf("ValidatePDFA: %v", err)
		}
		if n := notdefCountViolations(toViolations(errs)); n != 0 {
			t.Errorf("remaining .notdef violations = %d, want 0", n)
		}
		// Second pass must be a no-op for invisible-cff-notdef.
		doc2, alloc2 := newTestDoc(t, raw)
		fixes2, err := fixInvisibleCFFNotdef(ctx, alloc2, doc2, Options{PreserveContent: true}, nil, string(models.PDFA2u))
		if err != nil || len(fixes2) != 0 {
			t.Errorf("second pass not converged: fixes=%v err=%v", fixes2, err)
		}
	})
}

func TestFixInvisibleCFFNotdef_SharedFontWidths(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	cffBytes := testCIDKeyedCFF(nil, 1, 1000)

	t.Run("conflicting W on CID 65 skips CID 65 and synthesizes agreeing CID 66", func(t *testing.T) {
		t.Parallel()
		pdf := buildStructPDF(
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 5 0 R /F2 9 0 R >> >> /Contents 4 0 R >>",
			notdefCFFStreamObj("", []byte("BT /F1 12 Tf 3 Tr <00410042> Tj /F2 12 Tf <00410042> Tj ET")),
			"<< /Type /Font /Subtype /Type0 /BaseFont /SharedA /Encoding /Identity-H /DescendantFonts [6 0 R] >>",
			"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /SharedA /FontDescriptor 7 0 R /DW 600 /W [65 [600 550]] /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> >>",
			"<< /Type /FontDescriptor /FontName /SharedA /Flags 4 /FontFile3 8 0 R >>",
			notdefCFFStreamObj("/Subtype /CIDFontType0C", cffBytes),
			"<< /Type /Font /Subtype /Type0 /BaseFont /SharedB /Encoding /Identity-H /DescendantFonts [10 0 R] >>",
			"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /SharedB /FontDescriptor 11 0 R /DW 800 /W [65 [800 550]] /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> >>",
			"<< /Type /FontDescriptor /FontName /SharedB /Flags 4 /FontFile3 8 0 R >>",
		)
		doc, alloc := newTestDoc(t, pdf)
		fixes, err := fixInvisibleCFFNotdef(ctx, alloc, doc, Options{PreserveContent: true}, nil, "PDF/A-2b")
		if err != nil {
			t.Fatalf("fixInvisibleCFFNotdef: %v", err)
		}
		if len(fixes) != 1 || !strings.Contains(fixes[0], "1 empty glyph") {
			t.Fatalf("fixes = %v, want 1 synthesized glyph (CID 66 only)", fixes)
		}
		reread, _ := notdefRewriteAndReopen(t, doc, alloc.Pending())
		_, ff3 := notdefResolvePage1FontDescriptorAndFF3(t, reread)
		newCFF, err := reread.DecodeStream(ctx, ff3)
		if err != nil {
			t.Fatalf("DecodeStream(FontFile3): %v", err)
		}
		valid, err := cff.ValidCIDs(newCFF)
		if err != nil {
			t.Fatalf("ValidCIDs: %v", err)
		}
		if valid[65] || !valid[66] {
			t.Errorf("ValidCIDs = (65:%v, 66:%v), want (false, true)", valid[65], valid[66])
		}
		widths, err := cff.CIDWidths(ctx, newCFF)
		if err != nil {
			t.Fatalf("CIDWidths: %v", err)
		}
		if widths[66] != 550 {
			t.Errorf("CID 66 width = %v, want 550", widths[66])
		}
		errs, err := compliance.ValidatePDFA(ctx, reread, models.PDFA2b)
		if err != nil {
			t.Fatalf("ValidatePDFA: %v", err)
		}
		if notdefHasWidthViolation(toViolations(errs)) {
			t.Errorf("unexpected width mismatch violation after shared-font repair: %v", errs)
		}
	})

	t.Run("three sharing members cannot re-add conflicting CID", func(t *testing.T) {
		t.Parallel()
		pdf := buildStructPDF(
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 5 0 R /F2 9 0 R /F3 12 0 R >> >> /Contents 4 0 R >>",
			notdefCFFStreamObj("", []byte("BT /F1 12 Tf 3 Tr <0041> Tj /F2 12 Tf <0041> Tj /F3 12 Tf <0041> Tj ET")),
			"<< /Type /Font /Subtype /Type0 /BaseFont /Shared1 /Encoding /Identity-H /DescendantFonts [6 0 R] >>",
			"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /Shared1 /FontDescriptor 7 0 R /DW 600 /W [65 [600]] /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> >>",
			"<< /Type /FontDescriptor /FontName /Shared1 /Flags 4 /FontFile3 8 0 R >>",
			notdefCFFStreamObj("/Subtype /CIDFontType0C", cffBytes),
			"<< /Type /Font /Subtype /Type0 /BaseFont /Shared2 /Encoding /Identity-H /DescendantFonts [10 0 R] >>",
			"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /Shared2 /FontDescriptor 11 0 R /DW 800 /W [65 [800]] /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> >>",
			"<< /Type /FontDescriptor /FontName /Shared2 /Flags 4 /FontFile3 8 0 R >>",
			"<< /Type /Font /Subtype /Type0 /BaseFont /Shared3 /Encoding /Identity-H /DescendantFonts [13 0 R] >>",
			"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /Shared3 /FontDescriptor 14 0 R /DW 600 /W [65 [600]] /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> >>",
			"<< /Type /FontDescriptor /FontName /Shared3 /Flags 4 /FontFile3 8 0 R >>",
		)
		doc, alloc := newTestDoc(t, pdf)
		fixes, err := fixInvisibleCFFNotdef(ctx, alloc, doc, Options{PreserveContent: true}, nil, "PDF/A-2b")
		if err != nil {
			t.Fatalf("fixInvisibleCFFNotdef: %v", err)
		}
		if len(fixes) != 0 || len(alloc.Pending()) != 0 {
			t.Errorf("expected no-op on 3-member conflict, got fixes=%v pending=%d", fixes, len(alloc.Pending()))
		}
	})

	t.Run("two sharing members within 1.0 unit synthesize at midpoint", func(t *testing.T) {
		t.Parallel()
		pdf := buildStructPDF(
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 5 0 R /F2 9 0 R >> >> /Contents 4 0 R >>",
			notdefCFFStreamObj("", []byte("BT /F1 12 Tf 3 Tr <0041> Tj /F2 12 Tf <0041> Tj ET")),
			"<< /Type /Font /Subtype /Type0 /BaseFont /NearA /Encoding /Identity-H /DescendantFonts [6 0 R] >>",
			"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /NearA /FontDescriptor 7 0 R /DW 600 /W [65 [600]] /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> >>",
			"<< /Type /FontDescriptor /FontName /NearA /Flags 4 /FontFile3 8 0 R >>",
			notdefCFFStreamObj("/Subtype /CIDFontType0C", cffBytes),
			"<< /Type /Font /Subtype /Type0 /BaseFont /NearB /Encoding /Identity-H /DescendantFonts [10 0 R] >>",
			"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /NearB /FontDescriptor 11 0 R /DW 600.8 /W [65 [600.8]] /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> >>",
			"<< /Type /FontDescriptor /FontName /NearB /Flags 4 /FontFile3 8 0 R >>",
		)
		doc, alloc := newTestDoc(t, pdf)
		fixes, err := fixInvisibleCFFNotdef(ctx, alloc, doc, Options{PreserveContent: true}, nil, "PDF/A-2b")
		if err != nil || len(fixes) != 1 {
			t.Fatalf("fixInvisibleCFFNotdef: fixes=%v err=%v", fixes, err)
		}
		reread, _ := notdefRewriteAndReopen(t, doc, alloc.Pending())
		_, ff3 := notdefResolvePage1FontDescriptorAndFF3(t, reread)
		newCFF, err := reread.DecodeStream(ctx, ff3)
		if err != nil {
			t.Fatalf("DecodeStream(FontFile3): %v", err)
		}
		widths, err := cff.CIDWidths(ctx, newCFF)
		if err != nil {
			t.Fatalf("CIDWidths: %v", err)
		}
		if math.Abs(widths[65]-600.4) > 1e-2 {
			t.Errorf("synthesized midpoint width = %v, want ~600.4", widths[65])
		}
		errs, err := compliance.ValidatePDFA(ctx, reread, models.PDFA2b)
		if err != nil {
			t.Fatalf("ValidatePDFA: %v", err)
		}
		vs := toViolations(errs)
		if n := notdefCountViolations(vs); n != 0 {
			t.Errorf("remaining .notdef violations = %d, want 0", n)
		}
		if notdefHasWidthViolation(vs) {
			t.Errorf("unexpected width mismatch violation: %v", errs)
		}
	})

	t.Run("negative-clamp conflict on shared CID skips synthesis", func(t *testing.T) {
		t.Parallel()
		pdf := buildStructPDF(
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 5 0 R /F2 9 0 R >> >> /Contents 4 0 R >>",
			notdefCFFStreamObj("", []byte("BT /F1 12 Tf 3 Tr <0041> Tj /F2 12 Tf <0041> Tj ET")),
			"<< /Type /Font /Subtype /Type0 /BaseFont /NegA /Encoding /Identity-H /DescendantFonts [6 0 R] >>",
			"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /NegA /FontDescriptor 7 0 R /DW 1000 /W [65 [-1.5]] /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> >>",
			"<< /Type /FontDescriptor /FontName /NegA /Flags 4 /FontFile3 8 0 R >>",
			notdefCFFStreamObj("/Subtype /CIDFontType0C", cffBytes),
			"<< /Type /Font /Subtype /Type0 /BaseFont /NegB /Encoding /Identity-H /DescendantFonts [10 0 R] >>",
			"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /NegB /FontDescriptor 11 0 R /DW 1000 /W [65 [-0.6]] /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> >>",
			"<< /Type /FontDescriptor /FontName /NegB /Flags 4 /FontFile3 8 0 R >>",
		)
		doc, alloc := newTestDoc(t, pdf)
		fixes, err := fixInvisibleCFFNotdef(ctx, alloc, doc, Options{PreserveContent: true}, nil, "PDF/A-2b")
		if err != nil {
			t.Fatalf("fixInvisibleCFFNotdef: %v", err)
		}
		if len(fixes) != 0 || len(alloc.Pending()) != 0 {
			t.Errorf("expected skip on negative-clamp conflict, got fixes=%v pending=%d", fixes, len(alloc.Pending()))
		}
	})

	t.Run("shared member with undecodable Encoding fails closed for group", func(t *testing.T) {
		t.Parallel()
		pdf := buildStructPDF(
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 5 0 R /F2 9 0 R >> >> /Contents 4 0 R >>",
			notdefCFFStreamObj("", []byte("BT /F1 12 Tf 3 Tr <0041> Tj /F2 12 Tf <0041> Tj ET")),
			"<< /Type /Font /Subtype /Type0 /BaseFont /GoodEnc /Encoding /Identity-H /DescendantFonts [6 0 R] >>",
			"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /GoodEnc /FontDescriptor 7 0 R /DW 600 /W [65 [600]] /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> >>",
			"<< /Type /FontDescriptor /FontName /GoodEnc /Flags 4 /FontFile3 8 0 R >>",
			notdefCFFStreamObj("/Subtype /CIDFontType0C", cffBytes),
			"<< /Type /Font /Subtype /Type0 /BaseFont /BadEnc /Encoding 12 0 R /DescendantFonts [10 0 R] >>",
			"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /BadEnc /FontDescriptor 11 0 R /DW 800 /W [65 [800]] /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> >>",
			"<< /Type /FontDescriptor /FontName /BadEnc /Flags 4 /FontFile3 8 0 R >>",
			notdefCFFStreamObj("", []byte("not a valid cmap")),
		)
		doc, alloc := newTestDoc(t, pdf)
		fixes, err := fixInvisibleCFFNotdef(ctx, alloc, doc, Options{PreserveContent: true}, nil, "PDF/A-2b")
		if err != nil {
			t.Fatalf("fixInvisibleCFFNotdef: %v", err)
		}
		if len(fixes) != 0 || len(alloc.Pending()) != 0 {
			t.Errorf("expected fail-closed skip on undecodable member /Encoding, got fixes=%v pending=%d", fixes, len(alloc.Pending()))
		}
	})

	t.Run("sharing member with decode-level notdef constrains conflicting CID 65 and allows agreeing CID 66", func(t *testing.T) {
		t.Parallel()
		pdf := buildStructPDF(
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 5 0 R /F2 9 0 R >> >> /Contents 4 0 R >>",
			notdefCFFStreamObj("", []byte("BT /F1 12 Tf 3 Tr <0041FF> Tj /F2 12 Tf <00410042> Tj ET")),
			"<< /Type /Font /Subtype /Type0 /BaseFont /MalformedA /Encoding /Identity-H /DescendantFonts [6 0 R] >>",
			"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /MalformedA /FontDescriptor 7 0 R /DW 1000 /W [65 [1000] 66 [600]] /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> >>",
			"<< /Type /FontDescriptor /FontName /MalformedA /Flags 4 /FontFile3 8 0 R >>",
			notdefCFFStreamObj("/Subtype /CIDFontType0C", cffBytes),
			"<< /Type /Font /Subtype /Type0 /BaseFont /CleanB /Encoding /Identity-H /DescendantFonts [10 0 R] >>",
			"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /CleanB /FontDescriptor 11 0 R /DW 600 /W [65 [600] 66 [600]] /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> >>",
			"<< /Type /FontDescriptor /FontName /CleanB /Flags 4 /FontFile3 8 0 R >>",
		)
		doc, alloc := newTestDoc(t, pdf)
		fixes, err := fixInvisibleCFFNotdef(ctx, alloc, doc, Options{PreserveContent: true}, nil, "PDF/A-2b")
		if err != nil {
			t.Fatalf("fixInvisibleCFFNotdef: %v", err)
		}
		if len(fixes) != 1 || !strings.Contains(fixes[0], "1 empty glyph") {
			t.Fatalf("fixes = %v, want 1 synthesized glyph (CID 66 only)", fixes)
		}
		reread, _ := notdefRewriteAndReopen(t, doc, alloc.Pending())
		_, ff3 := notdefResolvePage1FontDescriptorAndFF3(t, reread)
		newCFF, err := reread.DecodeStream(ctx, ff3)
		if err != nil {
			t.Fatalf("DecodeStream(FontFile3): %v", err)
		}
		valid, err := cff.ValidCIDs(newCFF)
		if err != nil {
			t.Fatalf("ValidCIDs: %v", err)
		}
		if valid[65] || !valid[66] {
			t.Errorf("ValidCIDs = (65:%v, 66:%v), want (false, true)", valid[65], valid[66])
		}
		widths, err := cff.CIDWidths(ctx, newCFF)
		if err != nil {
			t.Fatalf("CIDWidths: %v", err)
		}
		if widths[66] != 600 {
			t.Errorf("CID 66 width = %v, want 600", widths[66])
		}
		errs, err := compliance.ValidatePDFA(ctx, reread, models.PDFA2b)
		if err != nil {
			t.Fatalf("ValidatePDFA: %v", err)
		}
		if notdefHasWidthViolation(toViolations(errs)) {
			t.Errorf("unexpected width mismatch violation after sweep-constrained repair: %v", errs)
		}
	})

	t.Run("sharing member with decode-level notdef and only conflicting CID 65 is a clean no-op", func(t *testing.T) {
		t.Parallel()
		pdf := buildStructPDF(
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 5 0 R /F2 9 0 R >> >> /Contents 4 0 R >>",
			notdefCFFStreamObj("", []byte("BT /F1 12 Tf 3 Tr <0041FF> Tj /F2 12 Tf <0041> Tj ET")),
			"<< /Type /Font /Subtype /Type0 /BaseFont /MalformedOnly /Encoding /Identity-H /DescendantFonts [6 0 R] >>",
			"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /MalformedOnly /FontDescriptor 7 0 R /DW 1000 /W [65 [1000]] /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> >>",
			"<< /Type /FontDescriptor /FontName /MalformedOnly /Flags 4 /FontFile3 8 0 R >>",
			notdefCFFStreamObj("/Subtype /CIDFontType0C", cffBytes),
			"<< /Type /Font /Subtype /Type0 /BaseFont /CleanOnly /Encoding /Identity-H /DescendantFonts [10 0 R] >>",
			"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /CleanOnly /FontDescriptor 11 0 R /DW 600 /W [65 [600]] /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> >>",
			"<< /Type /FontDescriptor /FontName /CleanOnly /Flags 4 /FontFile3 8 0 R >>",
		)
		doc, alloc := newTestDoc(t, pdf)
		fixes, err := fixInvisibleCFFNotdef(ctx, alloc, doc, Options{PreserveContent: true}, nil, "PDF/A-2b")
		if err != nil {
			t.Fatalf("fixInvisibleCFFNotdef: %v", err)
		}
		if len(fixes) != 0 || len(alloc.Pending()) != 0 {
			t.Errorf("expected no-op on decode-notdef sweep width conflict, got fixes=%v pending=%d", fixes, len(alloc.Pending()))
		}
		errs, err := compliance.ValidatePDFA(ctx, doc, models.PDFA2b)
		if err != nil {
			t.Fatalf("ValidatePDFA: %v", err)
		}
		if notdefHasWidthViolation(toViolations(errs)) {
			t.Errorf("unexpected width mismatch violation: %v", errs)
		}
	})
}

func TestFixInvisibleCFFNotdef_UnencodableWidthSkipped(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	cffBytes := testCIDKeyedCFF(nil, 1, 1000)

	t.Run("mixed unencodable 40000 and valid 550 skips 65 and synthesizes 66", func(t *testing.T) {
		t.Parallel()
		pdf := testHiddenOCRPDF(
			"BT /F1 12 Tf 3 Tr <00410042> Tj ET",
			cffBytes,
			" /DW 40000 /W [65 [40000] 66 [550]]",
			"",
			"",
		)
		doc, alloc := newTestDoc(t, pdf)
		fixes, err := fixInvisibleCFFNotdef(ctx, alloc, doc, Options{PreserveContent: true}, nil, "PDF/A-2b")
		if err != nil {
			t.Fatalf("fixInvisibleCFFNotdef: %v", err)
		}
		if len(fixes) != 1 || !strings.Contains(fixes[0], "1 empty glyph") {
			t.Fatalf("fixes = %v, want 1 synthesized glyph (CID 66 only)", fixes)
		}
		reread, _ := notdefRewriteAndReopen(t, doc, alloc.Pending())
		_, ff3 := notdefResolvePage1FontDescriptorAndFF3(t, reread)
		newCFF, err := reread.DecodeStream(ctx, ff3)
		if err != nil {
			t.Fatalf("DecodeStream(FontFile3): %v", err)
		}
		valid, err := cff.ValidCIDs(newCFF)
		if err != nil {
			t.Fatalf("ValidCIDs: %v", err)
		}
		if valid[65] || !valid[66] {
			t.Errorf("ValidCIDs = (65:%v, 66:%v), want (false, true)", valid[65], valid[66])
		}
		widths, err := cff.CIDWidths(ctx, newCFF)
		if err != nil {
			t.Fatalf("CIDWidths: %v", err)
		}
		if widths[66] != 550 {
			t.Errorf("CID 66 width = %v, want 550", widths[66])
		}
		errs, err := compliance.ValidatePDFA(ctx, reread, models.PDFA2b)
		if err != nil {
			t.Fatalf("ValidatePDFA: %v", err)
		}
		if notdefHasWidthViolation(toViolations(errs)) {
			t.Errorf("unexpected width mismatch violation after filtering unencodable CID: %v", errs)
		}
	})

	t.Run("only unencodable 40000 is a clean no-op", func(t *testing.T) {
		t.Parallel()
		pdf := testHiddenOCRPDF(
			"BT /F1 12 Tf 3 Tr <0041> Tj ET",
			cffBytes,
			" /DW 40000 /W [65 [40000]]",
			"",
			"",
		)
		doc, alloc := newTestDoc(t, pdf)
		fixes, err := fixInvisibleCFFNotdef(ctx, alloc, doc, Options{PreserveContent: true}, nil, "PDF/A-2b")
		if err != nil {
			t.Fatalf("fixInvisibleCFFNotdef: %v", err)
		}
		if len(fixes) != 0 || len(alloc.Pending()) != 0 {
			t.Errorf("expected no-op on unencodable width, got fixes=%v pending=%d", fixes, len(alloc.Pending()))
		}
		errs, err := compliance.ValidatePDFA(ctx, doc, models.PDFA2b)
		if err != nil {
			t.Fatalf("ValidatePDFA: %v", err)
		}
		if notdefHasWidthViolation(toViolations(errs)) {
			t.Errorf("unexpected width mismatch violation: %v", errs)
		}
	})

	t.Run("single font with negative declared width skips cleanly", func(t *testing.T) {
		t.Parallel()
		pdf := testHiddenOCRPDF(
			"BT /F1 12 Tf 3 Tr <0041> Tj ET",
			cffBytes,
			" /DW -500 /W [65 [-500]]",
			"",
			"",
		)
		doc, alloc := newTestDoc(t, pdf)
		fixes, err := fixInvisibleCFFNotdef(ctx, alloc, doc, Options{PreserveContent: true}, nil, "PDF/A-2b")
		if err != nil {
			t.Fatalf("fixInvisibleCFFNotdef: %v", err)
		}
		if len(fixes) != 0 || len(alloc.Pending()) != 0 {
			t.Errorf("expected no-op on negative declared width, got fixes=%v pending=%d", fixes, len(alloc.Pending()))
		}
		errs, err := compliance.ValidatePDFA(ctx, doc, models.PDFA2b)
		if err != nil {
			t.Fatalf("ValidatePDFA: %v", err)
		}
		if notdefHasWidthViolation(toViolations(errs)) {
			t.Errorf("unexpected width mismatch violation: %v", errs)
		}
	})
}

// testCIDKeyedCFFWithMatrices builds a one-glyph (.notdef) CID-keyed CFF
// version 1.0 program carrying optional Top DICT and FD 0 FontMatrix operators.
func testCIDKeyedCFFWithMatrices(topMat, fd0Mat []byte, defaultW int) []byte {
	header := []byte{1, 0, 4, 4}
	nameIdx := testCFFIndex([][]byte{[]byte("MatrixOCR")})
	strIdx := testCFFIndex([][]byte{[]byte("Adobe"), []byte("Identity")})
	gsubrIdx := testCFFIndex(nil)
	csIdx := testCFFIndex([][]byte{{14}})
	charset := []byte{0}
	fdSelect := []byte{0, 0}

	var priv []byte
	if defaultW != 0 {
		priv = append(priv, testCFFInt(defaultW)...)
		priv = append(priv, 20)
	}

	buildFDArray := func(privOff int) []byte {
		var fd []byte
		fd = append(fd, fd0Mat...)
		fd = append(fd, slices.Concat(testCFFInt(len(priv)), testCFFInt(privOff), []byte{18})...)
		return testCFFIndex([][]byte{fd})
	}
	buildTop := func(charsetOff, fdSelectOff, csOff, fdArrayOff int) []byte {
		d := slices.Concat(testCFFInt(391), testCFFInt(392), testCFFInt(0), []byte{12, 30})
		d = append(d, topMat...)
		d = append(d, testCFFInt(1)...)
		d = append(d, 12, 34)
		d = append(d, testCFFInt(charsetOff)...)
		d = append(d, 15)
		d = append(d, testCFFInt(fdSelectOff)...)
		d = append(d, 12, 37)
		d = append(d, testCFFInt(csOff)...)
		d = append(d, 17)
		d = append(d, testCFFInt(fdArrayOff)...)
		d = append(d, 12, 36)
		return d
	}

	topLen := len(testCFFIndex([][]byte{buildTop(0, 0, 0, 0)}))
	at := len(header) + len(nameIdx) + topLen + len(strIdx) + len(gsubrIdx)
	charsetOff := at
	at += len(charset)
	fdSelectOff := at
	at += len(fdSelect)
	csOff := at
	at += len(csIdx)
	fdArrayOff := at
	at += len(buildFDArray(0))
	privOff := at

	return slices.Concat(
		header, nameIdx,
		testCFFIndex([][]byte{buildTop(charsetOff, fdSelectOff, csOff, fdArrayOff)}),
		strIdx, gsubrIdx, charset, fdSelect, csIdx, buildFDArray(privOff), priv,
	)
}

func TestFixInvisibleCFFNotdef_ComposedFD0MatrixFailsClosed(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	matIdentity := []byte{140, 139, 139, 140, 139, 139, 12, 7}
	mat0005 := []byte{
		30, 0xA0, 0x00, 0x5F,
		139, 139,
		30, 0xA0, 0x00, 0x5F,
		139, 139,
		12, 7,
	}

	t.Run("Top identity and FD 0 0.0005 disagreeing with ReadUnitsPerEm fails closed", func(t *testing.T) {
		t.Parallel()
		composedCFF := testCIDKeyedCFFWithMatrices(matIdentity, mat0005, 1000)
		pdf := testHiddenOCRPDF("BT /F1 12 Tf 3 Tr <0041> Tj ET", composedCFF, " /DW 1000 /W [65 [600]]", "", "")
		doc, alloc := newTestDoc(t, pdf)
		fixes, err := fixInvisibleCFFNotdef(ctx, alloc, doc, Options{PreserveContent: true}, nil, "PDF/A-2b")
		if err != nil {
			t.Fatalf("fixInvisibleCFFNotdef: %v", err)
		}
		if len(fixes) != 0 || len(alloc.Pending()) != 0 {
			t.Errorf("expected fail-closed skip on composed Top/FD0 FontMatrix, got fixes=%v pending=%d", fixes, len(alloc.Pending()))
		}
	})

	t.Run("FD0-only 0.0005 agreeing with ReadUnitsPerEm synthesizes scaled 2000-UPM width", func(t *testing.T) {
		t.Parallel()
		fd0OnlyCFF := testCIDKeyedCFFWithMatrices(nil, mat0005, 2000)
		pdf := testHiddenOCRPDF("BT /F1 12 Tf 3 Tr <0041> Tj ET", fd0OnlyCFF, " /DW 1000 /W [65 [600]]", "", "")
		doc, alloc := newTestDoc(t, pdf)
		fixes, err := fixInvisibleCFFNotdef(ctx, alloc, doc, Options{PreserveContent: true}, nil, "PDF/A-2b")
		if err != nil || len(fixes) != 1 {
			t.Fatalf("fixInvisibleCFFNotdef(fd0-only): fixes=%v err=%v", fixes, err)
		}
		reread, _ := notdefRewriteAndReopen(t, doc, alloc.Pending())
		_, ff3 := notdefResolvePage1FontDescriptorAndFF3(t, reread)
		newCFF, err := reread.DecodeStream(ctx, ff3)
		if err != nil {
			t.Fatalf("DecodeStream(FontFile3): %v", err)
		}
		widths, err := cff.CIDWidths(ctx, newCFF)
		if err != nil {
			t.Fatalf("CIDWidths: %v", err)
		}
		if widths[65] != 1200 {
			t.Errorf("CID 65 design width = %v, want 1200 (600 * 2000 / 1000)", widths[65])
		}
		errs, err := compliance.ValidatePDFA(ctx, reread, models.PDFA2b)
		if err != nil {
			t.Fatalf("ValidatePDFA: %v", err)
		}
		vs := toViolations(errs)
		if n := notdefCountViolations(vs); n != 0 {
			t.Errorf("remaining .notdef violations = %d, want 0", n)
		}
		if notdefHasWidthViolation(vs) {
			t.Errorf("unexpected width mismatch violation: %v", errs)
		}
	})
}
