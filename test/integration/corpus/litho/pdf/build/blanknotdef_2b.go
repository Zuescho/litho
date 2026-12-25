package build

import "github.com/gotenberg/litho/test/integration/fixture/pdfgen"

func init() { register("blanknotdef_2b", blanknotdef2b) }

// blanknotdef2b builds blanknotdef_2b.pdf: the text layer of a scan, set in a
// CID-keyed CFF program that holds .notdef alone, as Acrobat writes it with
// HiddenHorzOCR.
//
// Every CID such a font shows references .notdef, which ISO 19005-2, 6.2.11.8
// forbids in any text rendering mode. Where .notdef draws nothing, a blank
// glyph for each CID repairs the font without changing the page. Each font
// shows CIDs 65 and 66, of declared widths 600 and 550, and maps them to A and
// B:
//
//	S1  the program whose .notdef is a bare endchar, in mode 3.
//	S2  S1's program again, in mode 0.
//	SB  a program whose .notdef draws a box, in mode 0: the control. A blank
//	    glyph would erase the boxes the page shows, so its references stay.
//
// See ../FIXTURES.md for the authoritative expected firing set.
func blanknotdef2b() ([]byte, error) {
	pdf := pdfgen.New()

	program := func(notdef []byte) obj {
		stream := pdf.Stream(cffBuildCIDNotdef(notdef, nil))
		stream.Set("Subtype", n("CIDFontType0C"))
		return pdf.MakeIndirect(stream)
	}
	toUnicode := pdf.MakeIndirect(pdf.Stream([]byte("/CIDInit /ProcSet findresource begin\n12 dict begin\nbegincmap\n" +
		"/CIDSystemInfo << /Registry (Adobe) /Ordering (UCS) /Supplement 0 >> def\n" +
		"/CMapName /Adobe-Identity-UCS def\n/CMapType 2 def\n" +
		"1 begincodespacerange\n<0000> <FFFF>\nendcodespacerange\n" +
		"2 beginbfchar\n<0041> <0041>\n<0042> <0042>\nendbfchar\n" +
		"endcmap\nCMapName currentdict /CMap defineresource pop\nend\nend\n")))
	font := func(file obj) *pdfgen.Dict {
		descriptor := pdf.Indirect(d(
			"Type", n("FontDescriptor"),
			"FontName", n("HiddenHorzOCR"),
			"Flags", 4,
			"FontBBox", a(0, 0, 1000, 1000),
			"ItalicAngle", 0,
			"Ascent", 800,
			"Descent", -200,
			"CapHeight", 700,
			"StemV", 80,
			"FontFile3", file,
		))
		descendant := pdf.Indirect(d(
			"Type", n("Font"),
			"Subtype", n("CIDFontType0"),
			"BaseFont", n("HiddenHorzOCR"),
			"CIDSystemInfo", d("Registry", text("Adobe"), "Ordering", text("Identity"), "Supplement", 0),
			"DW", 1000,
			"W", a(65, a(600, 550)),
			"FontDescriptor", descriptor,
		))
		return pdf.Indirect(d(
			"Type", n("Font"),
			"Subtype", n("Type0"),
			"BaseFont", n("HiddenHorzOCR"),
			"Encoding", n("Identity-H"),
			"DescendantFonts", a(descendant),
			"ToUnicode", toUnicode,
		))
	}

	endchar := []byte{0x0e}
	blank := program(endchar)
	resources := d(
		"S1", font(blank),
		"S2", font(blank),
		"SB", font(program(cffRectCharstring(500))),
	)
	body := []byte("BT /S1 24 Tf 3 Tr 72 700 Td <00410042> Tj ET\n" +
		"BT /S2 24 Tf 0 Tr 72 660 Td <00410042> Tj ET\n" +
		"BT /SB 24 Tf 0 Tr 72 620 Td <00410042> Tj ET\n")
	page := pdf.Indirect(d(
		"Type", n("Page"),
		"MediaBox", a(0, 0, 612, 792),
		"Resources", d("Font", resources),
		"Contents", pdf.MakeIndirect(pdf.Stream(body)),
	))
	pdf.AddPage(page)

	// Deliberately no /OutputIntents and no /Metadata.
	return save(pdf, "1.7")
}
