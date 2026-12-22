package pdf

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

func e2eCFFIndex(entries [][]byte) []byte {
	if len(entries) == 0 {
		return []byte{0, 0}
	}
	count := len(entries)
	out := []byte{byte(count >> 8), byte(count), 4} //nolint:gosec // G115: small test index count fits uint16.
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

func e2eCFFInt(v int) []byte {
	return binary.BigEndian.AppendUint32([]byte{29}, uint32(v)) //nolint:gosec // G115: small test integer.
}

// buildInvisibleOCRStubCFF builds a valid one-glyph (.notdef-only) CID-keyed
// CFF 1.0 program matching the HiddenHorzOCR stub shape.
func buildInvisibleOCRStubCFF() []byte {
	header := []byte{1, 0, 4, 4}
	nameIdx := e2eCFFIndex([][]byte{[]byte("HiddenHorzOCR")})
	strIdx := e2eCFFIndex([][]byte{[]byte("Adobe"), []byte("Identity")})
	gsubrIdx := e2eCFFIndex(nil)
	csIdx := e2eCFFIndex([][]byte{{14}})
	charset := []byte{0}
	fdSelect := []byte{0, 0}
	priv := append(e2eCFFInt(1000), 20) // defaultWidthX = 1000

	buildFDArray := func(privOff int) []byte {
		fd := slices.Concat(e2eCFFInt(len(priv)), e2eCFFInt(privOff), []byte{18})
		return e2eCFFIndex([][]byte{fd})
	}
	buildTop := func(charsetOff, fdSelectOff, csOff, fdArrayOff int) []byte {
		return slices.Concat(
			e2eCFFInt(391), e2eCFFInt(392), e2eCFFInt(0), []byte{12, 30}, // ROS
			e2eCFFInt(1), []byte{12, 34}, // CIDCount = 1
			e2eCFFInt(charsetOff), []byte{15}, // charset
			e2eCFFInt(fdSelectOff), []byte{12, 37}, // FDSelect
			e2eCFFInt(csOff), []byte{17}, // CharStrings
			e2eCFFInt(fdArrayOff), []byte{12, 36}, // FDArray
		)
	}
	topLen := len(e2eCFFIndex([][]byte{buildTop(0, 0, 0, 0)}))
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
		e2eCFFIndex([][]byte{buildTop(charsetOff, fdSelectOff, csOff, fdArrayOff)}),
		strIdx, gsubrIdx, charset, fdSelect, csIdx, buildFDArray(privOff), priv,
	)
}

func e2eStreamObj(dictExtras string, data []byte) string {
	if dictExtras != "" {
		dictExtras = " " + dictExtras
	}
	return fmt.Sprintf("<< /Length %d%s >>\nstream\n%s\nendstream", len(data), dictExtras, string(data))
}

func buildInvisibleOCRTestPDF(toUnicode map[uint16]rune) []byte {
	var tu strings.Builder
	tu.WriteString("/CIDInit /ProcSet findresource begin\n12 dict begin\nbegincmap\n")
	tu.WriteString("/CIDSystemInfo << /Registry (Adobe) /Ordering (UCS) /Supplement 0 >> def\n")
	tu.WriteString("/CMapName /TestToUnicode def\n/CMapType 2 def\n")
	tu.WriteString("1 begincodespacerange\n<0000> <FFFF>\nendcodespacerange\n")
	keys := slices.Sorted(maps.Keys(toUnicode))
	fmt.Fprintf(&tu, "%d beginbfchar\n", len(keys))
	for _, k := range keys {
		fmt.Fprintf(&tu, "<%04X> <%04X>\n", k, toUnicode[k])
	}
	tu.WriteString("endbfchar\nendcmap\nCMapName currentdict /CMap defineresource pop\nend\nend\n")

	cffBytes := buildInvisibleOCRStubCFF()
	pageStream := "BT /F1 12 Tf 3 Tr 100 700 Td <0041004225A1> Tj ET"
	return buildPDF([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 5 0 R >> >> /Contents 4 0 R >>",
		e2eStreamObj("", []byte(pageStream)),
		"<< /Type /Font /Subtype /Type0 /BaseFont /HiddenHorzOCR /Encoding /Identity-H /DescendantFonts [6 0 R] /ToUnicode 9 0 R >>",
		"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /HiddenHorzOCR /FontDescriptor 7 0 R /DW 1000 /W [65 [600 550]] /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> >>",
		"<< /Type /FontDescriptor /FontName /HiddenHorzOCR /Flags 4 /FontBBox [0 0 1000 1000] /Ascent 800 /Descent -200 /CapHeight 700 /ItalicAngle 0 /StemV 80 /FontFile3 8 0 R >>",
		e2eStreamObj("/Subtype /CIDFontType0C", cffBytes),
		e2eStreamObj("", []byte(tu.String())),
	})
}

func countNotdefViolations(errs []error) int {
	n := 0
	for _, v := range toViolations(errs) {
		switch v.Clause {
		case "6.2.11.8", "6.2.10.9", "7.21.8", "8.4.5.9":
			if strings.Contains(strings.ToLower(v.Description+" "+v.Context), ".notdef") {
				n++
			}
		}
	}
	return n
}

// TestRemediateInvisibleCFFNotdef exercises the full public Writer.RemediatePDFA
// and Writer.RemediatePDFUA pipeline on an invisible-only HiddenHorzOCR stub,
// proving multi-round fixpoint convergence, zero rollbacks under the integrity
// probe, zero .notdef residuals, and identical invisible OCR text extraction.
func TestRemediateInvisibleCFFNotdef(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	data := buildInvisibleOCRTestPDF(map[uint16]rune{
		65:   'A',
		66:   'B',
		9633: 'X',
	})

	origReader, err := Open(ctx, bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("Open(baseline): %v", err)
	}
	t.Cleanup(func() { _ = origReader.Close() })
	origText, err := origReader.ExtractText(ctx, 1, WithInvisibleText())
	if err != nil {
		t.Fatalf("ExtractText(baseline): %v", err)
	}
	if !strings.Contains(origText, "ABX") {
		t.Fatalf("baseline invisible text = %q, want to contain ABX", origText)
	}

	for _, profile := range []models.PDFAProfile{
		models.PDFA2b,
		models.PDFA3b,
		models.PDFA3u,
		models.PDFA4,
	} {
		t.Run(string(profile), func(t *testing.T) {
			t.Parallel()
			r, err := Open(ctx, bytes.NewReader(data), int64(len(data)))
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			t.Cleanup(func() { _ = r.Close() })

			before, err := r.ValidatePDFA(ctx, profile)
			if err != nil {
				t.Fatalf("ValidatePDFA(before): %v", err)
			}
			if countNotdefViolations(before) == 0 {
				t.Fatalf("precondition: expected .notdef violation before remediation at %s", profile)
			}

			w := NewWriter(r)
			t.Cleanup(func() { _ = w.Close() })
			report, err := w.RemediatePDFA(ctx, profile)
			if err != nil {
				t.Fatalf("RemediatePDFA(%s): %v", profile, err)
			}
			if len(report.RolledBack) != 0 {
				t.Errorf("RolledBack = %v, want none", report.RolledBack)
			}
			if len(report.Residual) != 0 {
				t.Errorf("Residual = %v, want none", report.Residual)
			}

			var out bytes.Buffer
			if err := w.WriteTo(ctx, &out); err != nil {
				t.Fatalf("WriteTo: %v", err)
			}
			r2, err := Open(ctx, bytes.NewReader(out.Bytes()), int64(out.Len()))
			if err != nil {
				t.Fatalf("Open(output): %v", err)
			}
			t.Cleanup(func() { _ = r2.Close() })

			after, err := r2.ValidatePDFA(ctx, profile)
			if err != nil {
				t.Fatalf("ValidatePDFA(after): %v", err)
			}
			if len(after) != 0 {
				t.Errorf("output violations at %s = %v, want none", profile, after)
			}

			gotText, err := r2.ExtractText(ctx, 1, WithInvisibleText())
			if err != nil {
				t.Fatalf("ExtractText(output): %v", err)
			}
			if gotText != origText {
				t.Errorf("invisible OCR text = %q, want %q", gotText, origText)
			}
		})
	}

	for _, profile := range []models.PDFUAProfile{models.PDFUA1, models.PDFUA2} {
		t.Run(string(profile), func(t *testing.T) {
			t.Parallel()
			r, err := Open(ctx, bytes.NewReader(data), int64(len(data)))
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			t.Cleanup(func() { _ = r.Close() })

			before, err := r.ValidatePDFUA(ctx, profile)
			if err != nil {
				t.Fatalf("ValidatePDFUA(before): %v", err)
			}
			if countNotdefViolations(before) == 0 {
				t.Fatalf("precondition: expected .notdef violation before remediation at %s", profile)
			}

			w := NewWriter(r)
			t.Cleanup(func() { _ = w.Close() })
			report, err := w.RemediatePDFUA(ctx, profile)
			if err != nil {
				t.Fatalf("RemediatePDFUA(%s): %v", profile, err)
			}
			if len(report.RolledBack) != 0 {
				t.Errorf("RolledBack = %v, want none", report.RolledBack)
			}

			var out bytes.Buffer
			if err := w.WriteTo(ctx, &out); err != nil {
				t.Fatalf("WriteTo: %v", err)
			}
			r2, err := Open(ctx, bytes.NewReader(out.Bytes()), int64(out.Len()))
			if err != nil {
				t.Fatalf("Open(output): %v", err)
			}
			t.Cleanup(func() { _ = r2.Close() })

			after, err := r2.ValidatePDFUA(ctx, profile)
			if err != nil {
				t.Fatalf("ValidatePDFUA(after): %v", err)
			}
			if n := countNotdefViolations(after); n != 0 {
				t.Errorf("remaining .notdef violations at %s = %d, want 0", profile, n)
			}

			gotText, err := r2.ExtractText(ctx, 1, WithInvisibleText())
			if err != nil {
				t.Fatalf("ExtractText(output): %v", err)
			}
			if gotText != origText {
				t.Errorf("invisible OCR text = %q, want %q", gotText, origText)
			}
		})
	}

	t.Run("partial ToUnicode at PDF/A-2u converges without rollback", func(t *testing.T) {
		t.Parallel()
		// Unmapped CIDs 66 and 9633 stay honest 6.2.11.7.2 residuals because
		// PreserveContent never fabricates Unicode mappings.
		partial := buildInvisibleOCRTestPDF(map[uint16]rune{65: 'A'})
		r, err := Open(ctx, bytes.NewReader(partial), int64(len(partial)))
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		t.Cleanup(func() { _ = r.Close() })

		w := NewWriter(r)
		t.Cleanup(func() { _ = w.Close() })
		report, err := w.RemediatePDFA(ctx, models.PDFA2u)
		if err != nil {
			t.Fatalf("RemediatePDFA(PDFA2u): %v", err)
		}
		if len(report.RolledBack) != 0 {
			t.Errorf("RolledBack = %v, want none", report.RolledBack)
		}
		var out bytes.Buffer
		if err := w.WriteTo(ctx, &out); err != nil {
			t.Fatalf("WriteTo: %v", err)
		}
		r2, err := Open(ctx, bytes.NewReader(out.Bytes()), int64(out.Len()))
		if err != nil {
			t.Fatalf("Open(output): %v", err)
		}
		t.Cleanup(func() { _ = r2.Close() })
		after, err := r2.ValidatePDFA(ctx, models.PDFA2u)
		if err != nil {
			t.Fatalf("ValidatePDFA(after): %v", err)
		}
		if n := countNotdefViolations(after); n != 0 {
			t.Errorf("remaining .notdef violations = %d, want 0", n)
		}
	})
}
