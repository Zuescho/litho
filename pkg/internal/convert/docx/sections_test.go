package docx

import (
	"math"
	"strconv"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

func TestSections_PageBoxes(t *testing.T) {
	t.Parallel()
	sect := func(extra string) string {
		return `<w:p><w:pPr><w:sectPr>` + extra + `</w:sectPr></w:pPr><w:r><w:t>s</w:t></w:r></w:p>`
	}
	body := sect(`<w:pgSz w:w="11906" w:h="16838"/><w:pgMar w:top="1440" w:right="720" w:bottom="1440" w:left="720" w:header="360" w:footer="360" w:gutter="360"/>`) +
		sect(`<w:type w:val="continuous"/><w:pgSz w:w="11906" w:h="16838"/><w:pgMar w:top="2880" w:right="1440" w:bottom="1440" w:left="1440" w:header="360" w:footer="360"/><w:cols w:num="2" w:space="360" w:sep="1"/>`) +
		sect(`<w:type w:val="continuous"/><w:pgSz w:w="16838" w:h="11906" w:orient="landscape"/>`) +
		sect(`<w:type w:val="oddPage"/><w:pgBorders w:offsetFrom="page"><w:top w:val="single" w:sz="8" w:space="24"/><w:left w:val="single" w:sz="8" w:space="24"/><w:bottom w:val="single" w:sz="8" w:space="24"/><w:right w:val="single" w:sz="8" w:space="24"/></w:pgBorders>`) +
		`<w:sectPr/>`
	b := build(t, body, nil)
	if len(b.secs) != 5 {
		t.Fatalf("%d sections", len(b.secs))
	}
	if b.secs[1].name != b.secs[0].name || b.secs[2].name == b.secs[1].name {
		t.Errorf("page names %q %q %q: a continuous break keeps the page only with the same size", b.secs[0].name, b.secs[1].name, b.secs[2].name)
	}
	pg := b.d.newPages(b.secs)
	box := pg.box(layout.PageInfo{Name: b.secs[0].name})
	if math.Abs(box.Width-595.3) > 0.1 || box.Margin != [4]float64{72, 36, 72, 54} {
		t.Errorf("first box %+v", box)
	}
	// The separator is two inches of a 505.3-point text area.
	if r := box.FootnoteRule; r == nil || math.Abs(r.Width-144/505.3) > 1e-3 || r.Thickness != 0.75 || r.Line != css.Solid || r.Align != css.AlignLeft || r.Color.A != 1 || r.SpaceAbove != 8.1 || r.SpaceBelow != 4.95 {
		t.Errorf("footnote rule %+v", box.FootnoteRule)
	}
	if land := pg.box(layout.PageInfo{Name: b.secs[2].name}); land.Width < land.Height {
		t.Errorf("landscape box %v x %v", land.Width, land.Height)
	}
	if f := pg.box(layout.PageInfo{Name: b.secs[3].name}).Frame; f == nil || f.Inset != [4]float64{24, 24, 24, 24} || f.Style.Border[css.Top].Width != 1 {
		t.Errorf("page frame %+v", f)
	}
	cols := b.root.Children[1].Style
	if cols.Columns.Count != 2 || cols.ColumnGap != css.Pts(18) || cols.Columns.RuleStyle != css.Solid || cols.Columns.RuleWidth != 0.75 {
		t.Errorf("columns %+v gap %v", cols.Columns, cols.ColumnGap)
	}
	if b.root.Children[3].Style.BreakBefore != css.RightPage {
		t.Errorf("odd page section breaks %v", b.root.Children[3].Style.BreakBefore)
	}
}

// TestSections_ArtPageBorders checks that an art page border (17.18.2)
// is not drawn, as Word prints it, beside a line border that is, and that
// leaving it out warns.
func TestSections_ArtPageBorders(t *testing.T) {
	t.Parallel()
	body := `<w:p><w:r><w:t>s</w:t></w:r></w:p><w:sectPr><w:pgBorders w:offsetFrom="page">` +
		`<w:top w:val="apples" w:sz="20" w:space="24"/><w:bottom w:val="single" w:sz="8" w:space="24"/></w:pgBorders></w:sectPr>`
	b := build(t, body, nil)
	f := b.d.newPages(b.secs).box(layout.PageInfo{Name: b.secs[0].name}).Frame
	if f == nil || f.Style.Border[css.Top].Style != css.BorderNone || f.Style.Border[css.Bottom].Width != 1 {
		t.Fatalf("page frame %+v", f)
	}
	art := 0
	for _, w := range b.d.warnings {
		if strings.Contains(w.Message, "art page border") {
			art++
		}
	}
	if art != 1 {
		t.Errorf("%d art border warnings, want 1", art)
	}
	only := build(t, `<w:p/><w:sectPr><w:pgBorders><w:left w:val="holly" w:sz="16" w:space="24"/></w:pgBorders></w:sectPr>`, nil)
	if f := only.d.newPages(only.secs).box(layout.PageInfo{Name: only.secs[0].name}).Frame; f != nil {
		t.Errorf("art border alone framed the page: %+v", f)
	}
}

// TestSections_PageBorderShadow casts the page frame's shadow when its
// right or bottom border asks for one (17.3.4 shadow), offset by those
// borders' widths, and none otherwise.
func TestSections_PageBorderShadow(t *testing.T) {
	t.Parallel()
	frame := func(attr string) *layout.PageFrame {
		body := `<w:p/><w:sectPr><w:pgBorders w:offsetFrom="page"><w:top w:val="single" w:sz="4" w:space="24"` + attr + `/>` +
			`<w:right w:val="dashed" w:sz="8" w:space="24"` + attr + `/><w:bottom w:val="single" w:sz="4" w:space="24"` + attr + `/></w:pgBorders></w:sectPr>`
		b := build(t, body, nil)
		return b.d.newPages(b.secs).box(layout.PageInfo{Name: b.secs[0].name}).Frame
	}
	f := frame(` w:shadow="1"`)
	if f == nil || len(f.Style.BoxShadow) != 1 {
		t.Fatalf("page frame %+v, want a shadow", f)
	}
	if sh := f.Style.BoxShadow[0]; sh.X != 1 || sh.Y != 0.5 || sh.Color != (css.Color{A: 1}) || sh.Blur != 0 {
		t.Errorf("shadow %+v, want black, 1 right and 0.5 down", sh)
	}
	if f := frame(``); f == nil || len(f.Style.BoxShadow) != 0 {
		t.Errorf("a frame without shadow casts %+v", f)
	}
}

func TestSections_EmptySectionParagraphDropped(t *testing.T) {
	t.Parallel()
	const brk = `<w:p><w:pPr><w:sectPr/></w:pPr></w:p>`
	const a, b = `<w:p><w:r><w:t>a</w:t></w:r></w:p>`, `<w:p><w:r><w:t>b</w:t></w:r></w:p>`
	tests := []struct {
		name  string
		body  string
		paras int
	}{
		{"after text", a + brk + b, 2},
		// A break paragraph holding a field's begin and code alone prints
		// no line either; the field's result follows it.
		{"field codes", a + `<w:p><w:pPr><w:sectPr/></w:pPr><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText> INDEX </w:instrText></w:r>` +
			`<w:r><w:fldChar w:fldCharType="separate"/></w:r></w:p>` + b + `<w:p><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>`, 3},
		// One where a field ends keeps its line.
		{"field end", a + `<w:p><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText> TOC </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r></w:p>` + b +
			`<w:p><w:pPr><w:sectPr/></w:pPr><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>` + b, 5},
		// LibreOffice gives the section that starts the document a page
		// of its own, empty.
		{"first", brk + a + b, 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			bt := build(t, tt.body+`<w:sectPr/>`, nil)
			if n := len(role(bt.root, "P")); n != tt.paras {
				t.Errorf("%d paragraphs, want %d", n, tt.paras)
			}
		})
	}
}

func TestHeadersFooters_Fields(t *testing.T) {
	t.Parallel()
	fld := func(instr string) string {
		return `<w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText xml:space="preserve"> ` + instr + ` </w:instrText></w:r>` +
			`<w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>99</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r>`
	}
	hdr := func(tag, inner string) string {
		return `<w:` + tag + ` ` + nsDecl + `><w:p>` + inner + `</w:p></w:` + tag + `>`
	}
	extra := map[string]string{
		"word/header1.xml": hdr("hdr", `<w:r><w:t>Head</w:t></w:r>`),
		"word/header2.xml": hdr("hdr", `<w:r><w:t>First</w:t></w:r>`),
		"word/footer1.xml": hdr("ftr", `<w:r><w:t xml:space="preserve">P </w:t></w:r>`+fld("PAGE")+`<w:r><w:t xml:space="preserve"> of </w:t></w:r>`+fld("NUMPAGES")+
			`<w:r><w:t xml:space="preserve"> s</w:t></w:r>`+fld("SECTIONPAGES")+`<w:fldSimple w:instr="PAGE \* ROMAN"><w:r><w:t>X</w:t></w:r></w:fldSimple>`),
	}
	page := `<w:p><w:r><w:t>body</w:t></w:r><w:r><w:br w:type="page"/></w:r><w:r><w:t>more</w:t></w:r></w:p>`
	body := page + `<w:p><w:pPr><w:sectPr><w:headerReference w:type="default" r:id="rIdheader1"/><w:footerReference w:type="default" r:id="rIdfooter1"/></w:sectPr></w:pPr></w:p>` +
		page + `<w:sectPr><w:headerReference w:type="first" r:id="rIdheader2"/><w:pgNumType w:start="1" w:fmt="lowerRoman"/><w:titlePg/></w:sectPr>`
	doc := convertBytes(t, docx(t, body, extra), office.Options{})
	if len(doc.Pages) != 4 {
		t.Fatalf("%d pages: %q", len(doc.Pages), docText(doc))
	}
	// PAGE and NUMPAGES take the section's format, SECTIONPAGES counts
	// the section's pages in Arabic numerals, the title page of the
	// second section takes its first header and no footer: no section
	// defines a first one.
	want := [][]string{
		{"Head", "body", "P1of4s2I"},
		{"Head", "more", "P2of4s2II"},
		{"First", "body"},
		{"Head", "more", "Piiofivs2II"},
	}
	if got := pageText(doc.Pages[2]); strings.Contains(got, "of") {
		t.Errorf("title page %q shows the default footer", got)
	}
	squash := strings.NewReplacer(" ", "", "\n", "")
	for i, pg := range doc.Pages {
		got := squash.Replace(pageText(pg))
		for _, w := range want[i] {
			if !strings.Contains(got, w) {
				t.Errorf("page %d = %q, want %q in it", i+1, got, w)
			}
		}
		for _, f := range pg.Content {
			if tx, ok := f.(*typeset.Text); ok && strings.HasPrefix(glyphText(tx), "Head") && tx.Parent != nil {
				t.Errorf("header text is not an artifact")
			}
		}
	}
}

// glyphText returns the text of a run.
func glyphText(tx *typeset.Text) string {
	var b strings.Builder
	for gi := range tx.Glyphs {
		b.WriteString(tx.GlyphText(gi))
	}
	return b.String()
}

// TestHeaders_OddIsDefault prints a header reference of type odd, which
// ST_HdrFtr does not name, as the default header, and a default one over
// it when the section names both.
func TestHeaders_OddIsDefault(t *testing.T) {
	t.Parallel()
	hdr := func(text string) string {
		return `<w:hdr ` + nsDecl + `><w:p><w:r><w:t>` + text + `</w:t></w:r></w:p></w:hdr>`
	}
	extra := map[string]string{"word/header1.xml": hdr("Odd"), "word/header2.xml": hdr("Plain")}
	for _, tt := range []struct{ refs, want string }{
		{`<w:headerReference w:type="odd" r:id="rIdheader1"/>`, "Odd"},
		{`<w:headerReference w:type="odd" r:id="rIdheader1"/><w:headerReference w:type="default" r:id="rIdheader2"/>`, "Plain"},
	} {
		doc := convertBytes(t, docx(t, `<w:p><w:r><w:t>body</w:t></w:r></w:p><w:sectPr>`+tt.refs+`</w:sectPr>`, extra), office.Options{})
		if got := pageText(doc.Pages[0]); !strings.Contains(got, tt.want) {
			t.Errorf("page %q, want the header %q", got, tt.want)
		}
	}
}

func TestHeaders_GrowTheMargin(t *testing.T) {
	t.Parallel()
	var lines strings.Builder
	for range 6 {
		lines.WriteString(`<w:p><w:r><w:t>header line</w:t></w:r></w:p>`)
	}
	extra := map[string]string{"word/header1.xml": `<w:hdr ` + nsDecl + `>` + lines.String() + `</w:hdr>`}
	body := `<w:p><w:r><w:t>x</w:t></w:r></w:p><w:sectPr><w:headerReference w:type="default" r:id="rIdheader1"/><w:pgMar w:top="720" w:bottom="720" w:left="720" w:right="720" w:header="360" w:footer="360"/></w:sectPr>`
	b := build(t, body, extra)
	pg := b.d.newPages(b.secs)
	box := pg.box(layout.PageInfo{Name: b.secs[0].name})
	if box.Margin[css.Top] <= 36 {
		t.Errorf("top margin %v not grown for a six-line header", box.Margin[css.Top])
	}
	// A title page prints its first header, none here, and keeps its
	// margin; the pages after it print the default one and grow.
	b = build(t, strings.Replace(body, `</w:sectPr>`, `<w:titlePg/></w:sectPr>`, 1), extra)
	pg = b.d.newPages(b.secs)
	if first := pg.box(layout.PageInfo{Name: b.secs[0].name}); first.Margin[css.Top] != 36 {
		t.Errorf("title page top margin %v, want 36: it prints no header", first.Margin[css.Top])
	}
	if next := pg.box(layout.PageInfo{Name: b.secs[0].name, Index: 1}); next.Margin[css.Top] <= 36 {
		t.Errorf("second page top margin %v not grown for its six-line header", next.Margin[css.Top])
	}
}

// TestHeaders_FloatingTableArea places a footer's floating table of
// vertAnchor page at its offsets from the page, out of the footer's flow:
// the footer does not grow the bottom margin, and the table's area, grown
// by its distances from the text, is an area the body keeps clear of on
// every page; one of vertAnchor text stays in the footer's flow.
func TestHeaders_FloatingTableArea(t *testing.T) {
	t.Parallel()
	footer := func(anchor string) map[string]string {
		return map[string]string{"word/footer1.xml": `<w:ftr ` + nsDecl + `><w:tbl><w:tblPr><w:tblpPr w:leftFromText="180" w:rightFromText="180" w:bottomFromText="100" ` + anchor + ` w:horzAnchor="margin" w:tblpY="14000"/></w:tblPr>` +
			`<w:tblGrid><w:gridCol w:w="2880"/></w:tblGrid><w:tr><w:trPr><w:trHeight w:hRule="exact" w:val="720"/></w:trPr><w:tc><w:tcPr><w:tcW w:w="2880" w:type="dxa"/></w:tcPr><w:p><w:r><w:t>cell</w:t></w:r></w:p></w:tc></w:tr></w:tbl><w:p/></w:ftr>`}
	}
	body := `<w:p><w:r><w:t>x</w:t></w:r></w:p><w:sectPr><w:footerReference w:type="default" r:id="rIdfooter1"/><w:pgSz w:w="12240" w:h="15840"/><w:pgMar w:top="1440" w:bottom="1440" w:left="1440" w:right="1440" w:header="720" w:footer="720"/></w:sectPr>`
	b := build(t, body, styled(footer(`w:vertAnchor="page"`)))
	pg := b.d.newPages(b.secs)
	for i := range 2 {
		box := pg.box(layout.PageInfo{Name: b.secs[0].name, Index: i})
		if box.Margin[css.Bottom] != 72 {
			t.Errorf("page %d: bottom margin %v, want 72: the table does not grow the footer", i, box.Margin[css.Bottom])
		}
		// The table's edge sits the 5.4-point cell margin left of the
		// margin, and the text keeps 9 points from its sides, 5 below it.
		want := layout.PageExclusion{X: 57.6, Y: 700, Width: 162, Height: 41, Wrap: css.FrameWrapBoth}
		if box.Exclusions == nil || len(*box.Exclusions) != 1 {
			t.Fatalf("page %d: exclusions %v, want one", i, box.Exclusions)
		}
		if got := (*box.Exclusions)[0]; math.Abs(got.X-want.X) > 0.01 || got.Y != want.Y || math.Abs(got.Width-want.Width) > 0.01 || got.Height != want.Height || got.Wrap != want.Wrap {
			t.Errorf("page %d: exclusion %+v, want %+v", i, got, want)
		}
	}
	b = build(t, body, styled(footer("")))
	pg = b.d.newPages(b.secs)
	if box := pg.box(layout.PageInfo{Name: b.secs[0].name}); box.Exclusions != nil {
		t.Errorf("exclusions %+v for a table of vertAnchor text, want none", box.Exclusions)
	}
}

// TestHeaders_WrappingDrawingArea places a header's drawings that wrap the
// text at their offsets out of the header's flow, which they do not grow:
// from the page, from their paragraph (above it too), and, keeping off
// the drawings before them, below one they would overlap. Each is an area
// the body's text keeps clear of, its extent grown by its distances.
func TestHeaders_WrappingDrawingArea(t *testing.T) {
	t.Parallel()
	drawing := func(overlap, posH, posV string, cx, cy int) string {
		return `<w:r><w:drawing><wp:anchor behindDoc="1" distT="0" distB="0" distL="114300" distR="114300" allowOverlap="` + overlap + `">` + posH + posV +
			`<wp:extent cx="` + strconv.Itoa(cx) + `" cy="` + strconv.Itoa(cy) + `"/><wp:wrapSquare wrapText="bothSides"/><wp:docPr id="2" name="s"/><a:graphic><a:graphicData uri="http://schemas.microsoft.com/office/word/2010/wordprocessingShape">` +
			`<wps:wsp><wps:spPr><a:prstGeom prst="rect"/><a:solidFill><a:srgbClr val="00FF00"/></a:solidFill></wps:spPr><wps:bodyPr/></wps:wsp></a:graphicData></a:graphic></wp:anchor></w:drawing></w:r>`
	}
	fromPage := func(x, y int) (string, string) {
		return `<wp:positionH relativeFrom="page"><wp:posOffset>` + strconv.Itoa(x) + `</wp:posOffset></wp:positionH>`,
			`<wp:positionV relativeFrom="page"><wp:posOffset>` + strconv.Itoa(y) + `</wp:posOffset></wp:positionV>`
	}
	h1, v1 := fromPage(914400, 1270000)
	h2, v2 := fromPage(914400, 1143000)
	cases := []struct {
		name, header string
		want         []layout.PageExclusion
	}{
		{
			// A text box's insets are part of its box.
			name:   "from the page",
			header: `<w:p>` + drawing("1", h1, v1, 2540000, 635000) + `</w:p>`,
			want:   []layout.PageExclusion{{X: 72 - 9, Y: 100, Width: 200 + 18, Height: 50, Wrap: css.FrameWrapBoth}},
		},
		{
			// The paragraph is the header's first, 36 points down.
			name:   "from its paragraph, above it",
			header: `<w:p>` + drawing("1", `<wp:positionH relativeFrom="column"><wp:posOffset>0</wp:posOffset></wp:positionH>`, `<wp:positionV relativeFrom="paragraph"><wp:posOffset>-228600</wp:posOffset></wp:positionV>`, 2540000, 635000) + `</w:p>`,
			want:   []layout.PageExclusion{{X: 72 - 9, Y: 18, Width: 200 + 18, Height: 50, Wrap: css.FrameWrapBoth}},
		},
		{
			// The second, 10 points higher than the first and as wide as
			// the page leaves no room right of it, goes below it.
			name:   "keeping off another",
			header: `<w:p>` + drawing("0", h1, v1, 5080000, 635000) + drawing("0", h2, v2, 5080000, 254000) + `</w:p>`,
			want: []layout.PageExclusion{
				{X: 72 - 9, Y: 100, Width: 400 + 18, Height: 50, Wrap: css.FrameWrapBoth},
				{X: 72 - 9, Y: 150, Width: 400 + 18, Height: 20, Wrap: css.FrameWrapBoth},
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			header := map[string]string{"word/header1.xml": `<w:hdr ` + nsDecl + `>` + c.header + `</w:hdr>`}
			body := `<w:p><w:r><w:t>x</w:t></w:r></w:p><w:sectPr><w:headerReference w:type="default" r:id="rIdheader1"/><w:pgSz w:w="12240" w:h="15840"/><w:pgMar w:top="1440" w:bottom="1440" w:left="1440" w:right="1440" w:header="720" w:footer="720"/></w:sectPr>`
			b := build(t, body, header)
			pg := b.d.newPages(b.secs)
			box := pg.box(layout.PageInfo{Name: b.secs[0].name})
			if box.Margin[css.Top] != 72 {
				t.Errorf("top margin %v, want 72: the drawings do not grow the header", box.Margin[css.Top])
			}
			if box.Exclusions == nil || len(*box.Exclusions) != len(c.want) {
				t.Fatalf("exclusions %v, want %d", box.Exclusions, len(c.want))
			}
			for i, want := range c.want {
				if got := (*box.Exclusions)[i]; math.Abs(got.X-want.X) > 0.01 || math.Abs(got.Y-want.Y) > 0.01 || math.Abs(got.Width-want.Width) > 0.01 || math.Abs(got.Height-want.Height) > 0.01 || got.Wrap != want.Wrap {
					t.Errorf("exclusion %d %+v, want %+v", i, got, want)
				}
			}
		})
	}
}

// TestHeaders_TextFrame places a header's text frame positioned from the
// margins at its offsets out of the header's flow, an area the body's text
// keeps clear of, its paragraphs turned by their text direction (see
// bandFrame).
func TestHeaders_TextFrame(t *testing.T) {
	t.Parallel()
	frame := `<w:p><w:pPr><w:framePr w:w="851" w:h="1701" w:hRule="exact" w:wrap="around" w:hAnchor="margin" w:x="7939" w:y="3403"/><w:textDirection w:val="btLr"/></w:pPr><w:r><w:t>Frame</w:t></w:r></w:p>`
	header := map[string]string{"word/header1.xml": `<w:hdr ` + nsDecl + `>` + frame + `<w:p><w:r><w:t>Title</w:t></w:r></w:p></w:hdr>`}
	body := `<w:p><w:r><w:t>x</w:t></w:r></w:p><w:sectPr><w:headerReference w:type="default" r:id="rIdheader1"/><w:pgSz w:w="12240" w:h="15840"/><w:pgMar w:top="1440" w:bottom="1440" w:left="1440" w:right="1440" w:header="720" w:footer="720"/></w:sectPr>`
	b := build(t, body, header)
	pg := b.d.newPages(b.secs)
	box := pg.box(layout.PageInfo{Name: b.secs[0].name})
	if box.Margin[css.Top] != 72 {
		t.Errorf("top margin %v, want 72: the frame does not grow the header", box.Margin[css.Top])
	}
	want := layout.PageExclusion{X: 72 + 396.95, Y: 72 + 170.15, Width: 42.55, Height: 85.05, Wrap: css.FrameWrapBoth}
	if box.Exclusions == nil || len(*box.Exclusions) != 1 {
		t.Fatalf("exclusions %v, want one", box.Exclusions)
	}
	if got := (*box.Exclusions)[0]; math.Abs(got.X-want.X) > 0.01 || math.Abs(got.Y-want.Y) > 0.01 || math.Abs(got.Width-want.Width) > 0.01 || math.Abs(got.Height-want.Height) > 0.01 || got.Wrap != want.Wrap {
		t.Errorf("exclusion %+v, want %+v", got, want)
	}
	n, _ := pg.content(b.secs[0], b.secs[0].headers["default"], &fieldValues{})
	turned := find(n, func(k *layout.Node) bool {
		return k.Style != nil && k.Style.Position == css.Absolute && k.Style.WritingMode == css.SidewaysLR
	})
	if len(turned) != 1 || textOf(turned[0]) != "Frame" {
		t.Errorf("%d turned frames positioned out of the flow, want the one holding Frame", len(turned))
	}
}

// TestHeadersFooters_DrawingPastThePage prints a footer's drawing placed
// above its paragraph that reaches past the page's bottom edge, a colour
// band, on the page, cut by its edge, not pushed off it.
func TestHeadersFooters_DrawingPastThePage(t *testing.T) {
	t.Parallel()
	footer := map[string]string{"word/footer1.xml": `<w:ftr ` + nsDecl + `><w:p><w:r><w:drawing><wp:anchor behindDoc="0" distT="0" distB="0" distL="0" distR="0">` +
		`<wp:positionH relativeFrom="column"><wp:posOffset>-914400</wp:posOffset></wp:positionH><wp:positionV relativeFrom="paragraph"><wp:posOffset>-635000</wp:posOffset></wp:positionV>` +
		`<wp:extent cx="7772400" cy="1524000"/><wp:wrapNone/><wp:docPr id="2" name="s"/><a:graphic><a:graphicData uri="http://schemas.microsoft.com/office/word/2010/wordprocessingShape">` +
		`<wps:wsp><wps:spPr><a:prstGeom prst="rect"/><a:solidFill><a:srgbClr val="00FF00"/></a:solidFill></wps:spPr><wps:bodyPr/></wps:wsp></a:graphicData></a:graphic></wp:anchor></w:drawing></w:r></w:p></w:ftr>`}
	body := `<w:p><w:r><w:t>x</w:t></w:r></w:p><w:sectPr><w:footerReference w:type="default" r:id="rIdfooter1"/><w:pgSz w:w="12240" w:h="15840"/><w:pgMar w:top="1440" w:bottom="1440" w:left="1440" w:right="1440" w:header="720" w:footer="720"/></w:sectPr>`
	doc := convertBytes(t, docx(t, body, footer), office.Options{})
	var band *typeset.Path
	var walk func([]typeset.Fragment)
	walk = func(frags []typeset.Fragment) {
		for _, f := range frags {
			switch v := f.(type) {
			case *typeset.Path:
				if v.Fill != nil && v.Fill.Color == (typeset.Color{G: 1, A: 1}) {
					band = v
				}
			case *typeset.Group:
				walk(v.Content)
			}
		}
	}
	walk(doc.Pages[0].Content)
	if band == nil {
		t.Fatal("the footer's band is not on the page")
	}
	// The footer's paragraph starts 36 points above the bottom, less its
	// line: the band 50 points higher, 120 tall, past the page's 792.
	top := math.Inf(1)
	for _, op := range band.Ops {
		if op.Kind == typeset.MoveTo || op.Kind == typeset.LineTo {
			top = min(top, op.P[0].Y)
		}
	}
	if top < 650 || top > 700 {
		t.Errorf("band top %v, want about 690 less the footer's line", top)
	}
}

func TestSections_ColumnBreaks(t *testing.T) {
	t.Parallel()
	body := func(cols string) string {
		return `<w:p><w:r><w:t>one</w:t></w:r><w:r><w:br w:type="column"/></w:r><w:r><w:t>two</w:t></w:r></w:p>` +
			`<w:p><w:r><w:t>three</w:t></w:r><w:r><w:br w:type="column"/></w:r></w:p><w:p><w:r><w:t>four</w:t></w:r></w:p>` +
			`<w:sectPr>` + cols + `</w:sectPr>`
	}
	for _, tc := range []struct {
		name string
		cols string
		want css.Break
	}{
		{"one column", ``, css.Page},
		{"two columns", `<w:cols w:num="2"/>`, css.Column},
	} {
		b := build(t, body(tc.cols), nil)
		for _, text := range []string{"two", "four"} {
			for _, p := range role(b.root, "P") {
				if textOf(p) == text && p.Style.BreakBefore != tc.want {
					t.Errorf("%s: %q breaks %v, want %v", tc.name, text, p.Style.BreakBefore, tc.want)
				}
			}
		}
		if n := len(role(b.root, "P")); n != 4 {
			t.Errorf("%s: %d paragraphs, want 4", tc.name, n)
		}
	}
}

func TestSections_StrayBreaksAndEmptyFrames(t *testing.T) {
	t.Parallel()
	body := `<w:p><w:r><w:t>one</w:t></w:r></w:p><w:br w:type="page"/><w:p><w:r><w:t>two</w:t></w:r></w:p>` +
		`<w:p><w:pPr><w:framePr/></w:pPr><w:r><w:t>three</w:t></w:r></w:p>` +
		`<w:p><w:r><w:br w:type="page"/></w:r></w:p><w:p><w:r><w:br w:type="page"/></w:r></w:p><w:p><w:r><w:t>four</w:t></w:r></w:p>`
	b := build(t, body, nil)
	var got []string
	var breaks []css.Break
	for _, p := range role(b.root, "P") {
		got = append(got, textOf(p))
		breaks = append(breaks, p.Style.BreakBefore)
		if textOf(p) == "three" && p.Style.Float != css.FloatNone {
			t.Error("a frame without properties floats")
		}
	}
	want := []string{"one", "two", "three", "", "", "four"}
	wantBreaks := []css.Break{css.BreakAuto, css.Page, css.BreakAuto, css.BreakAuto, css.Page, css.Page}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("paragraphs %q, want %q", got, want)
	}
	for i := range wantBreaks {
		if breaks[i] != wantBreaks[i] {
			t.Errorf("paragraph %d %q breaks %v, want %v", i, got[i], breaks[i], wantBreaks[i])
		}
	}
}

func TestSections_UnequalColumns(t *testing.T) {
	t.Parallel()
	b := build(t, `<w:p><w:r><w:t>x</w:t></w:r></w:p><w:sectPr><w:cols w:num="2" w:equalWidth="0"><w:col w:w="2880" w:space="720"/><w:col w:w="5760"/><w:col w:w="1440"/></w:cols></w:sectPr>`, nil)
	s := b.secs[0]
	want := []columnTrack{{144, 36}, {288, 0}, {72, 0}}
	if s.cols != 3 || len(s.colTracks) != len(want) {
		t.Fatalf("%d columns, tracks %v", s.cols, s.colTracks)
	}
	for i := range want {
		if s.colTracks[i] != want[i] {
			t.Errorf("track %d = %v, want %v", i, s.colTracks[i], want[i])
		}
	}
	cols := find(b.root, func(n *layout.Node) bool { return n.Style != nil && len(n.Style.Columns.Tracks) > 0 })
	if len(cols) != 1 {
		t.Fatalf("%d blocks carry column tracks, want the section's", len(cols))
	}
	if got := cols[0].Style.Columns.Tracks; len(got) != 3 || got[0] != (css.ColumnTrack{Width: 144, Gap: 36}) || got[1] != (css.ColumnTrack{Width: 288}) || got[2] != (css.ColumnTrack{Width: 72}) {
		t.Errorf("engine tracks %+v, want the section's widths and spaces", got)
	}
}

// TestTextDirections locks the mapping of ECMA-376 Part 1, 17.18.93
// ST_TextDirection and its transitional names (Part 4, 14.11.7): tbV and
// lrTbV keep horizontal lines, lrV and tbLrV flow their vertical lines
// left to right, and 20.1.10.83 mongolianVert does as tbLrV.
//
// # Corpus evidence
//
//   - litho/docx: tables-text-direction-valign prints in Word its lrTbV
//     cell horizontal and its tbLrV cell top to bottom at the cell's left
//     edge.
func TestTextDirections(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ in, want string }{
		{"btLr", "btLr"}, {"lr", "btLr"}, {"tbRl", "tbRl"}, {"rl", "tbRl"}, {"tbRlV", "tbRl"}, {"rlV", "tbRl"},
		{"lrV", "tbLrV"}, {"tbLrV", "tbLrV"}, {"tbV", ""}, {"lrTbV", ""}, {"tb", ""}, {"lrTb", ""}, {"", ""},
	} {
		if got := textDirection(tc.in); got != tc.want {
			t.Errorf("textDirection(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	for _, tc := range []struct{ in, want string }{{"", ""}, {"horz", ""}, {"vert270", "btLr"}, {"vert", "vert"}, {"eaVert", "tbRl"}, {"mongolianVert", "tbLrV"}, {"wordArtVert", "tbLrV"}, {"wordArtVertRtl", "tbRl"}} {
		if got := bodyVert(tc.in); got != tc.want {
			t.Errorf("bodyVert(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	for _, tc := range []struct{ in, want string }{{"tbRl", "vert"}, {"rl", "vert"}, {"tbRlV", "tbRl"}, {"rlV", "tbRl"}, {"btLr", "btLr"}, {"tbLrV", "tbLrV"}, {"lrTb", ""}} {
		if got := cellTextDirection(tc.in); got != tc.want {
			t.Errorf("cellTextDirection(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// TestHeadersFooters_UndefinedFirst checks which header and footer a
// title page shows when the section defines no first one, as Word prints
// it: none, wherever the default reference stands.
func TestHeadersFooters_UndefinedFirst(t *testing.T) {
	t.Parallel()
	part := func(tag, text string) string {
		return `<w:` + tag + ` ` + nsDecl + `><w:p><w:r><w:t>` + text + `</w:t></w:r></w:p></w:` + tag + `>`
	}
	extra := map[string]string{
		"word/header1.xml": part("hdr", "DefaultHead"),
		"word/header2.xml": part("hdr", "FirstHead"),
		"word/footer1.xml": part("ftr", "DefaultFoot"),
	}
	const (
		dh = `<w:headerReference w:type="default" r:id="rIdheader1"/>`
		fh = `<w:headerReference w:type="first" r:id="rIdheader2"/>`
		df = `<w:footerReference w:type="default" r:id="rIdfooter1"/>`
	)
	for _, tc := range []struct {
		name, refs string
		want, not  []string
	}{
		{"no first references", dh + df, nil, []string{"DefaultHead", "DefaultFoot"}},
		{"first header, then the default footer", fh + df, []string{"FirstHead"}, []string{"DefaultFoot"}},
		{"default footer, then the first header", df + fh, []string{"FirstHead"}, []string{"DefaultFoot"}},
	} {
		body := `<w:p><w:r><w:t>one</w:t></w:r></w:p><w:sectPr>` + tc.refs + `<w:titlePg/></w:sectPr>`
		doc := convertBytes(t, docx(t, body, extra), office.Options{})
		got := pageText(doc.Pages[0])
		for _, w := range tc.want {
			if !strings.Contains(got, w) {
				t.Errorf("%s: page %q lacks %q", tc.name, got, w)
			}
		}
		for _, w := range tc.not {
			if strings.Contains(got, w) {
				t.Errorf("%s: page %q shows %q", tc.name, got, w)
			}
		}
	}
}

func TestSections_DocGridSpacesLines(t *testing.T) {
	t.Parallel()
	sect := `<w:sectPr><w:pgSz w:w="11906" w:h="16838"/><w:pgMar w:top="1440" w:right="1440" w:bottom="1440" w:left="1440"/><w:docGrid w:type="lines" w:linePitch="360"/></w:sectPr>`
	for _, tc := range []struct {
		name, ppr string
		rule      css.LineRule
		h         float64
	}{
		{"one pitch", `<w:spacing w:line="240" w:lineRule="auto"/>`, css.LineRuleCentred, 18},
		{"unstated spacing, 1.15 pitches", ``, css.LineRuleCentred, 20.7},
		{"two pitches", `<w:spacing w:line="480" w:lineRule="auto"/>`, css.LineRuleCentred, 36},
		{"pitches counted, not rounded", `<w:spacing w:line="600" w:lineRule="auto"/>`, css.LineRuleCentred, 45},
		{"below one pitch", `<w:spacing w:line="180" w:lineRule="auto"/>`, css.LineRuleCentred, 18},
		{"off the grid", `<w:snapToGrid w:val="0"/><w:spacing w:line="240" w:lineRule="auto"/>`, css.LineRuleCSS, 0},
		{"exact spacing kept", `<w:spacing w:line="300" w:lineRule="exact"/>`, css.LineRuleExact, 15},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			body := `<w:p><w:pPr>` + tc.ppr + `</w:pPr><w:r><w:t>Text</w:t></w:r></w:p>` + sect
			ps := role(build(t, body, nil).root, "P")
			if len(ps) != 1 {
				t.Fatalf("%d paragraphs", len(ps))
			}
			st := ps[0].Style
			if st.LineRule != tc.rule || tc.h > 0 && math.Abs(st.LineHeight.Value-tc.h) > 0.01 {
				t.Errorf("rule %v height %+v, want %v %.0f", st.LineRule, st.LineHeight, tc.rule, tc.h)
			}
		})
	}
}

func TestSections_DocGridTypesSpaceLines(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		grid  string
		pitch float64
	}{
		{`<w:docGrid w:type="lines" w:linePitch="360"/>`, 18},
		{`<w:docGrid w:type="linesAndChars" w:linePitch="400" w:charSpace="4096"/>`, 20},
		{`<w:docGrid w:type="snapToChars" w:linePitch="360" w:charSpace="-1024"/>`, 18},
		{`<w:docGrid w:linePitch="360"/>`, 0},
		{`<w:docGrid w:type="default" w:linePitch="360"/>`, 0},
	} {
		body := `<w:p><w:pPr><w:spacing w:line="240" w:lineRule="auto"/></w:pPr><w:r><w:t>Text</w:t></w:r></w:p><w:sectPr>` + tc.grid + `</w:sectPr>`
		ps := role(build(t, body, nil).root, "P")
		if len(ps) != 1 {
			t.Fatalf("%s: %d paragraphs", tc.grid, len(ps))
		}
		if got := ps[0].Style.GridPitch; got != tc.pitch {
			t.Errorf("%s: grid pitch %v, want %v", tc.grid, got, tc.pitch)
		}
	}
}

func TestSections_GutterPlacement(t *testing.T) {
	t.Parallel()
	body := `<w:p><w:r><w:t>s</w:t></w:r></w:p><w:sectPr><w:pgMar w:top="1440" w:right="720" w:bottom="1440" w:left="1440" w:gutter="720"/>%s</w:sectPr>`
	settings := func(x string) map[string]string {
		return map[string]string{"word/settings.xml": `<w:settings ` + nsDecl + `>` + x + `</w:settings>`}
	}
	for _, tc := range []struct {
		name, sect, settings string
		want, even           [4]float64
	}{
		{"left", ``, ``, [4]float64{72, 36, 72, 108}, [4]float64{72, 36, 72, 108}},
		{"top", ``, `<w:gutterAtTop/>`, [4]float64{108, 36, 72, 72}, [4]float64{108, 36, 72, 72}},
		{"right to left", `<w:rtlGutter/>`, ``, [4]float64{72, 72, 72, 72}, [4]float64{72, 72, 72, 72}},
		{"mirrored", ``, `<w:mirrorMargins/>`, [4]float64{72, 36, 72, 108}, [4]float64{72, 108, 72, 36}},
	} {
		b := build(t, strings.Replace(body, "%s", tc.sect, 1), settings(tc.settings))
		pg := b.d.newPages(b.secs)
		if got := pg.box(layout.PageInfo{Name: b.secs[0].name}).Margin; got != tc.want {
			t.Errorf("%s: first page margins %v, want %v", tc.name, got, tc.want)
		}
		if got := pg.box(layout.PageInfo{Name: b.secs[0].name, Index: 1}).Margin; got != tc.even {
			t.Errorf("%s: second page margins %v, want %v", tc.name, got, tc.even)
		}
	}
}

func TestSections_ColumnFillAndDirection(t *testing.T) {
	t.Parallel()
	body := `<w:p><w:pPr><w:sectPr><w:cols w:num="2"/></w:sectPr></w:pPr><w:r><w:t>a</w:t></w:r></w:p>` +
		`<w:p><w:pPr><w:sectPr><w:type w:val="continuous"/><w:cols w:num="2"/></w:sectPr></w:pPr><w:r><w:t>b</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>c</w:t></w:r></w:p><w:sectPr><w:cols w:num="2"/><w:bidi/></w:sectPr>`
	b := build(t, body, nil)
	if len(b.root.Children) != 3 {
		t.Fatalf("%d sections", len(b.root.Children))
	}
	for i, want := range []css.ColumnFill{css.FillBalance, css.FillAuto, css.FillAuto} {
		if got := b.root.Children[i].Style.Columns.Fill; got != want {
			t.Errorf("section %d fills %v, want %v", i, got, want)
		}
	}
	if b.root.Children[2].Style.Direction != css.RTL || b.root.Children[1].Style.Direction != css.LTR {
		t.Errorf("directions %v %v", b.root.Children[1].Style.Direction, b.root.Children[2].Style.Direction)
	}
	last := b.d.sectionNode(b.secs[2], []*layout.Node{{Kind: layout.Element, Style: b.d.blockStyle()}})
	if last.Style.Columns.Fill != css.FillBalance {
		t.Errorf("the last section before the endnotes fills %v", last.Style.Columns.Fill)
	}
}

// TestHeaders_PageAnchoredDrawing checks that a drawing of a header
// positioned from the page lands where the page offsets put it, not where
// its paragraph is.
func TestHeaders_PageAnchoredDrawing(t *testing.T) {
	t.Parallel()
	box := `<w:r><w:drawing><wp:anchor behindDoc="1"><wp:positionH relativeFrom="page"><wp:posOffset>1270000</wp:posOffset></wp:positionH>` +
		`<wp:positionV relativeFrom="page"><wp:posOffset>6350000</wp:posOffset></wp:positionV><wp:extent cx="1270000" cy="635000"/><wp:wrapNone/><wp:docPr id="1" name="w"/>` +
		`<a:graphic><a:graphicData uri="http://schemas.microsoft.com/office/word/2010/wordprocessingShape"><wps:wsp><wps:spPr><a:prstGeom prst="rect"/></wps:spPr>` +
		`<wps:txbx><w:txbxContent><w:p><w:r><w:t>WM</w:t></w:r></w:p></w:txbxContent></wps:txbx><wps:bodyPr lIns="0" tIns="0"/></wps:wsp></a:graphicData></a:graphic></wp:anchor></w:drawing></w:r>`
	extra := map[string]string{"word/header1.xml": `<w:hdr ` + nsDecl + `><w:p>` + box + `<w:r><w:t>Head</w:t></w:r></w:p></w:hdr>`}
	body := `<w:p><w:r><w:t>body</w:t></w:r></w:p><w:sectPr><w:headerReference w:type="default" r:id="rIdheader1"/></w:sectPr>`
	doc := convertBytes(t, docx(t, body, extra), office.Options{})
	var found bool
	var walk func([]typeset.Fragment, float64, float64)
	walk = func(frags []typeset.Fragment, dx, dy float64) {
		for _, f := range frags {
			switch v := f.(type) {
			case *typeset.Text:
				if glyphText(v) == "WM" {
					found = true
					if x, y := v.Origin.X+dx, v.Origin.Y+dy; math.Abs(x-100) > 1 || y < 500 || y > 530 {
						t.Errorf("the header's drawing draws at %.1f, %.1f, want near 100, 500 to 530", x, y)
					}
				}
			case *typeset.Group:
				walk(v.Content, dx+v.Transform.E, dy+v.Transform.F)
			}
		}
	}
	walk(doc.Pages[0].Content, 0, 0)
	if !found {
		t.Fatalf("no WM run in %q", pageText(doc.Pages[0]))
	}
}

// TestSections_VerticalAlign maps a section's vAlign onto the fraction of
// its pages' room their text moves down by: none for top, a half for
// center, all of it for bottom; both spreads the room between the
// paragraphs.
func TestSections_VerticalAlign(t *testing.T) {
	t.Parallel()
	for v, want := range map[string]float64{"top": 0, "center": 0.5, "bottom": 1, "both": 0} {
		b := build(t, `<w:p><w:r><w:t>x</w:t></w:r></w:p><w:sectPr><w:vAlign w:val="`+v+`"/></w:sectPr>`, nil)
		if got := b.secs[0].align; got != want {
			t.Errorf("vAlign %s: %v, want %v", v, got, want)
		}
		if got := b.secs[0].spread; got != (v == "both") {
			t.Errorf("vAlign %s: spread %v", v, got)
		}
		if len(b.d.warnings) > 0 {
			t.Errorf("vAlign %s: warnings %v", v, b.d.warnings)
		}
	}
}

// TestSections_ContinuousSideMargins lays a continuous section's text out
// between its own side margins on the page it shares with the section
// before, at most as wide as its single column states (ECMA-376 Part 1,
// 17.6.22, 17.6.11, 17.6.3), where the page keeps the earlier section's
// setup.
func TestSections_ContinuousSideMargins(t *testing.T) {
	t.Parallel()
	first := `<w:p><w:pPr><w:sectPr><w:pgMar w:left="1440" w:right="1440" w:top="1440" w:bottom="1440"/></w:sectPr></w:pPr></w:p>`
	last := `<w:p><w:r><w:t>second</w:t></w:r></w:p><w:sectPr><w:type w:val="continuous"/>` +
		`<w:pgMar w:left="2440" w:right="1940" w:top="1440" w:bottom="1440"/><w:cols w:equalWidth="0"><w:col w:w="2000"/></w:cols></w:sectPr>`
	b := build(t, first+last, nil)
	if len(b.secs) != 2 || b.secs[1].name != b.secs[0].name {
		t.Fatalf("sections %d, want the second on the first's pages", len(b.secs))
	}
	if got := b.secs[1].inset; got != [2]float64{50, 25} {
		t.Errorf("inset %v, want 50 and 25 points", got)
	}
	st := b.d.sectionNode(b.secs[1], nil).Style
	if st.Margin[css.Left] != css.Pts(50) || st.Margin[css.Right] != css.Pts(25) || st.MaxWidth != css.Pts(100) {
		t.Errorf("section block margins %v %v, max width %v, want 50, 25 and 100 points", st.Margin[css.Left], st.Margin[css.Right], st.MaxWidth)
	}
	if b.secs[0].inset != [2]float64{} {
		t.Errorf("first section inset %v", b.secs[0].inset)
	}
}

// TestSections_NextColumn locks a nextColumn section: in the columns of
// the section before it, it goes on from the next column; after a section
// of other columns, or of one column, it starts a new section.
func TestSections_NextColumn(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, first, second string
		sections            int
	}{
		{"same columns", `<w:cols w:num="4" w:space="288"/>`, `<w:type w:val="nextColumn"/><w:cols w:num="4" w:space="288"/>`, 1},
		{"other columns", `<w:cols w:num="4" w:space="288"/>`, `<w:type w:val="nextColumn"/><w:cols w:num="3" w:space="288"/>`, 2},
		{"one column", ``, `<w:type w:val="nextColumn"/>`, 2},
	} {
		body := `<w:p><w:pPr><w:sectPr>` + tc.first + `</w:sectPr></w:pPr><w:r><w:t>a</w:t></w:r></w:p>` +
			`<w:p><w:r><w:t>b</w:t></w:r></w:p><w:p><w:r><w:t>c</w:t></w:r></w:p><w:sectPr>` + tc.second + `</w:sectPr>`
		b := build(t, body, nil)
		if len(b.root.Children) != tc.sections {
			t.Fatalf("%s: %d sections, want %d", tc.name, len(b.root.Children), tc.sections)
		}
		if tc.sections != 1 {
			continue
		}
		ps := role(b.root.Children[0], "P")
		if len(ps) != 3 || ps[1].Style.BreakBefore != css.Column || ps[2].Style.BreakBefore == css.Column {
			t.Errorf("%s: paragraphs %d, breaks %v", tc.name, len(ps), ps[1].Style.BreakBefore)
		}
	}
}

// TestSections_VerticalTextDirection checks that a document whose first
// section's text direction is tbRl (17.6.20 textDirection) is laid out in
// vertical lines on its pages: the paragraph a column read top to bottom
// from the page's right, the characters Unicode stands upright (§, ×)
// upright and the Latin ones sideways; a later section of another
// direction is laid out in its own on its own page, horizontally, and a
// single page lays it out in the first one's, with a warning.
//
// # Corpus evidence
//
//   - litho/docx: intl-vertical-text prints in Word its tbRl section in
//     columns from the right of its landscape page, Japanese upright and
//     Latin sideways, and its lrTb section after it horizontally.
func TestSections_VerticalTextDirection(t *testing.T) {
	t.Parallel()
	body := `<w:p><w:r><w:t>§A×</w:t></w:r></w:p><w:p><w:pPr><w:sectPr><w:textDirection w:val="tbRl"/></w:sectPr></w:pPr></w:p>` +
		`<w:p><w:r><w:t>flat</w:t></w:r></w:p><w:sectPr><w:textDirection w:val="lrTb"/></w:sectPr>`
	doc := convertBytes(t, docx(t, body, nil), office.Options{})
	type glyph struct {
		x, y    float64
		upright bool
	}
	glyphs := func(pg *typeset.Page) map[string]glyph {
		at := map[string]glyph{}
		var walk func(frags []typeset.Fragment, m typeset.Matrix)
		walk = func(frags []typeset.Fragment, m typeset.Matrix) {
			for _, f := range frags {
				switch v := f.(type) {
				case *typeset.Text:
					for gi, g := range v.Glyphs {
						x, y := v.Origin.X+g.X, v.Origin.Y+v.GlyphY(gi)
						at[v.GlyphText(gi)] = glyph{m.A*x + m.C*y + m.E, m.B*x + m.D*y + m.F, v.Upright}
					}
				case *typeset.Group:
					tm := v.Transform
					walk(v.Content, typeset.Matrix{
						A: m.A*tm.A + m.C*tm.B, B: m.B*tm.A + m.D*tm.B,
						C: m.A*tm.C + m.C*tm.D, D: m.B*tm.C + m.D*tm.D,
						E: m.A*tm.E + m.C*tm.F + m.E, F: m.B*tm.E + m.D*tm.F + m.F,
					})
				}
			}
		}
		walk(pg.Content, typeset.Identity)
		return at
	}
	if len(doc.Pages) != 2 {
		t.Fatalf("%d pages, want the vertical section's and the horizontal one's", len(doc.Pages))
	}
	at := glyphs(doc.Pages[0])
	s, a, x := at["§"], at["A"], at["×"]
	if !s.upright || a.upright || !x.upright {
		t.Errorf("upright §, A, ×: %v %v %v, want true false true", s.upright, a.upright, x.upright)
	}
	if s.x < doc.Pages[0].Width/2 || !(s.y < a.y && a.y < x.y) {
		t.Errorf("§ at (%.1f, %.1f), A at (%.1f, %.1f), × at (%.1f, %.1f): want one column on the right, top to bottom", s.x, s.y, a.x, a.y, x.x, x.y)
	}
	flat := glyphs(doc.Pages[1])
	f, l := flat["f"], flat["l"]
	if f.upright || f.y != l.y || !(f.x < l.x) || f.y > doc.Pages[1].Height/2 {
		t.Errorf("f at (%.1f, %.1f), l at (%.1f, %.1f): want one horizontal line at the top of the second page", f.x, f.y, l.x, l.y)
	}
	warned := func(doc *typeset.Document) bool {
		for _, w := range doc.Warnings {
			if strings.Contains(w.Message, "text direction") {
				return true
			}
		}
		return false
	}
	if warned(doc) {
		t.Errorf("warnings %v, want none of the horizontal section", doc.Warnings)
	}
	if single := convertBytes(t, docx(t, body, nil), office.Options{SinglePage: true}); !warned(single) {
		t.Errorf("single page warnings %v, want the horizontal section reported", single.Warnings)
	}
}

// TestSectionWritingMode locks the writing mode each section text
// direction lays its section out in ([sectionWritingMode]).
func TestSectionWritingMode(t *testing.T) {
	t.Parallel()
	for v, want := range map[string]css.WritingMode{
		"tbRl": css.VerticalRL, "tbRlV": css.VerticalRL, "rl": css.VerticalRL, "rlV": css.VerticalRL,
		"btLr": css.SidewaysRL, "lr": css.SidewaysRL, "tbLrV": css.VerticalLR, "lrV": css.VerticalLR,
		"lrTb": css.HorizontalTB, "lrTbV": css.HorizontalTB, "tbV": css.HorizontalTB, "": css.HorizontalTB,
	} {
		if got := sectionWritingMode(v); got != want {
			t.Errorf("sectionWritingMode(%q) = %v, want %v", v, got, want)
		}
	}
}

// TestSections_SidewaysTextDirection checks that a section of text
// direction btLr lays its text out as Word does on a section: top to
// bottom from the page's right, every character on its side, the
// ideographs included ([sectionWritingMode]).
func TestSections_SidewaysTextDirection(t *testing.T) {
	t.Parallel()
	body := `<w:p><w:r><w:t>A日</w:t></w:r></w:p><w:sectPr><w:pgSz w:w="15840" w:h="12240" w:orient="landscape"/><w:textDirection w:val="btLr"/></w:sectPr>`
	doc := convertBytes(t, docx(t, body, nil), office.Options{})
	type glyph struct {
		x, y    float64
		upright bool
	}
	at := map[string]glyph{}
	var walk func(frags []typeset.Fragment, m typeset.Matrix)
	walk = func(frags []typeset.Fragment, m typeset.Matrix) {
		for _, f := range frags {
			switch v := f.(type) {
			case *typeset.Text:
				for gi, g := range v.Glyphs {
					x, y := v.Origin.X+g.X, v.Origin.Y+v.GlyphY(gi)
					at[v.GlyphText(gi)] = glyph{m.A*x + m.C*y + m.E, m.B*x + m.D*y + m.F, v.Upright}
				}
			case *typeset.Group:
				tm := v.Transform
				walk(v.Content, typeset.Matrix{
					A: m.A*tm.A + m.C*tm.B, B: m.B*tm.A + m.D*tm.B,
					C: m.A*tm.C + m.C*tm.D, D: m.B*tm.C + m.D*tm.D,
					E: m.A*tm.E + m.C*tm.F + m.E, F: m.B*tm.E + m.D*tm.F + m.F,
				})
			}
		}
	}
	pg := doc.Pages[0]
	walk(pg.Content, typeset.Identity)
	a, ideo := at["A"], at["日"]
	if a.upright || ideo.upright {
		t.Errorf("upright A, 日: %v %v, want both on their side", a.upright, ideo.upright)
	}
	if pg.Width < pg.Height || a.x < pg.Width/2 || !(a.y < ideo.y) {
		t.Errorf("page %v by %v, A at (%.1f, %.1f), 日 at (%.1f, %.1f): want a line down the right of a landscape page", pg.Width, pg.Height, a.x, a.y, ideo.x, ideo.y)
	}
}

// TestSections_BlankSeparator locks that a footnote separator note of no
// separator mark and no text draws no rule above the notes and keeps the
// rule's room, and that one holding the mark draws the rule.
func TestSections_BlankSeparator(t *testing.T) {
	t.Parallel()
	notes := func(sep string) map[string]string {
		return map[string]string{"word/footnotes.xml": `<w:footnotes ` + nsDecl + `><w:footnote w:type="separator" w:id="-1"><w:p>` + sep + `</w:p></w:footnote>` +
			`<w:footnote w:id="1"><w:p><w:r><w:t>note</w:t></w:r></w:p></w:footnote></w:footnotes>`}
	}
	body := `<w:p><w:r><w:t>a</w:t></w:r><w:r><w:footnoteReference w:id="1"/></w:r></w:p><w:sectPr/>`
	for _, c := range []struct {
		name string
		sep  string
		want css.BorderStyle
	}{
		{"blank", ``, css.BorderNone},
		{"mark", `<w:r><w:separator/></w:r>`, css.Solid},
	} {
		b := build(t, body, notes(c.sep))
		box := b.d.newPages(b.secs).box(layout.PageInfo{Name: b.secs[0].name})
		if r := box.FootnoteRule; r == nil || r.Line != c.want || r.SpaceAbove != 8.1 || r.SpaceBelow != 4.95 {
			t.Errorf("%s separator: rule %+v, want line %v and the rule's room", c.name, box.FootnoteRule, c.want)
		}
	}
}

func TestSections_CharGrid(t *testing.T) {
	t.Parallel()
	// Letter paper and inch margins leave 468-point lines; the document's
	// default run size is 11 points.
	styles := map[string]string{"word/styles.xml": `<w:styles ` + nsDecl + `><w:docDefaults><w:rPrDefault><w:rPr><w:sz w:val="22"/></w:rPr></w:rPrDefault></w:docDefaults></w:styles>`}
	sect := func(grid string) string {
		return `<w:sectPr><w:pgSz w:w="12240" w:h="15840"/><w:pgMar w:top="1440" w:right="1440" w:bottom="1440" w:left="1440"/>` + grid + `</w:sectPr>`
	}
	for _, tc := range []struct {
		name, grid, ppr, rpr string
		space, cell          float64
	}{
		{"lines and characters", `<w:docGrid w:type="linesAndChars" w:linePitch="400" w:charSpace="4096"/>`, ``, ``, 1, 0},
		{"charSpace alone, not the line shared out", `<w:docGrid w:type="linesAndChars" w:linePitch="400" w:charSpace="2048"/>`, ``, ``, 0.5, 0},
		{"narrower pitch", `<w:docGrid w:type="linesAndChars" w:linePitch="400" w:charSpace="-1024"/>`, ``, ``, -0.25, 0},
		{"paragraph off the line grid", `<w:docGrid w:type="linesAndChars" w:linePitch="400" w:charSpace="4096"/>`, `<w:snapToGrid w:val="0"/>`, ``, 1, 0},
		{"run off the grid", `<w:docGrid w:type="linesAndChars" w:linePitch="400" w:charSpace="4096"/>`, ``, `<w:snapToGrid w:val="0"/>`, 0, 0},
		{"characters snapped", `<w:docGrid w:type="snapToChars" w:linePitch="360" w:charSpace="-1024"/>`, ``, ``, 0, 468.0 / 43},
		{"run off the snapping grid", `<w:docGrid w:type="snapToChars" w:linePitch="360" w:charSpace="-1024"/>`, ``, `<w:snapToGrid w:val="0"/>`, 0, 0},
		{"lines alone", `<w:docGrid w:type="lines" w:linePitch="360" w:charSpace="4096"/>`, ``, ``, 0, 0},
		{"pitch below a point", `<w:docGrid w:type="linesAndChars" w:linePitch="360" w:charSpace="-45056"/>`, ``, ``, 0, 0},
	} {
		body := `<w:p><w:pPr>` + tc.ppr + `</w:pPr><w:r><w:rPr>` + tc.rpr + `</w:rPr><w:t>漢字 text</w:t></w:r></w:p>` + sect(tc.grid)
		st := runWith(t, build(t, body, styles).root, "漢字").Style
		if math.Abs(float64(st.GridSpace)-tc.space) > 1e-5 || math.Abs(float64(st.GridCell)-tc.cell) > 1e-5 {
			t.Errorf("%s: grid space %v cell %v, want %v and %v", tc.name, st.GridSpace, st.GridCell, tc.space, tc.cell)
		}
	}
}

func TestSections_CharGridIndents(t *testing.T) {
	t.Parallel()
	// The document's default run size is 11 points; a style indents by
	// characters and a paragraph by twips.
	styles := map[string]string{"word/styles.xml": `<w:styles ` + nsDecl + `><w:docDefaults><w:rPrDefault><w:rPr><w:sz w:val="22"/></w:rPr></w:rPrDefault></w:docDefaults>` +
		`<w:style w:type="paragraph" w:styleId="Chars"><w:pPr><w:ind w:leftChars="200" w:left="440" w:firstLineChars="100" w:firstLine="220"/></w:pPr></w:style></w:styles>`}
	sect := func(grid string) string {
		return `<w:sectPr><w:pgSz w:w="12240" w:h="15840"/><w:pgMar w:top="1440" w:right="1440" w:bottom="1440" w:left="1440"/>` + grid + `</w:sectPr>`
	}
	for _, tc := range []struct {
		name, grid, ind string
		left, first     float64
	}{
		{"no character grid", `<w:docGrid w:type="lines" w:linePitch="360"/>`, ``, 22, 11},
		{"lines and characters", `<w:docGrid w:type="linesAndChars" w:linePitch="360" w:charSpace="2048"/>`, ``, 23, 11.5},
		{"characters snapped", `<w:docGrid w:type="snapToChars" w:linePitch="360" w:charSpace="-1024"/>`, ``, 21.5, 10.75},
		{"twips over the style's characters", `<w:docGrid w:type="linesAndChars" w:linePitch="360" w:charSpace="2048"/>`, `<w:ind w:left="300"/>`, 15, 11.5},
	} {
		body := `<w:p><w:pPr><w:pStyle w:val="Chars"/>` + tc.ind + `</w:pPr><w:r><w:t>漢字</w:t></w:r></w:p>` + sect(tc.grid)
		ps := role(build(t, body, styles).root, "P")
		if len(ps) != 1 {
			t.Fatalf("%s: %d paragraphs", tc.name, len(ps))
		}
		st := ps[0].Style
		if math.Abs(st.Margin[css.Left].Value-tc.left) > 1e-9 || math.Abs(st.TextIndent.Value-tc.first) > 1e-9 {
			t.Errorf("%s: indent %v first line %v, want %v and %v", tc.name, st.Margin[css.Left], st.TextIndent, tc.left, tc.first)
		}
	}
}

func TestSections_SnapToCharsUnjustified(t *testing.T) {
	t.Parallel()
	sect := func(grid string) string {
		return `<w:sectPr><w:pgSz w:w="12240" w:h="15840"/><w:pgMar w:top="1440" w:right="1440" w:bottom="1440" w:left="1440"/>` + grid + `</w:sectPr>`
	}
	for _, tc := range []struct {
		name, grid string
		want       css.TextAlign
	}{
		{"characters snapped", `<w:docGrid w:type="snapToChars" w:linePitch="360" w:charSpace="-1024"/>`, css.AlignStart},
		{"lines and characters", `<w:docGrid w:type="linesAndChars" w:linePitch="360" w:charSpace="2048"/>`, css.AlignJustify},
		{"no grid", ``, css.AlignJustify},
	} {
		body := `<w:p><w:pPr><w:jc w:val="both"/></w:pPr><w:r><w:t>漢字</w:t></w:r></w:p>` + sect(tc.grid)
		ps := role(build(t, body, nil).root, "P")
		if len(ps) != 1 || ps[0].Style.TextAlign != tc.want {
			t.Errorf("%s: %d paragraphs, alignment %v, want %v", tc.name, len(ps), ps[0].Style.TextAlign, tc.want)
		}
	}
}

// TestSections_SpacingInLinesCountsTheGrid locks the line w:beforeLines
// and w:afterLines count hundredths of: the line pitch of a section of a
// lines grid, 12 points without one or under the default grid, whatever
// its linePitch, and that they win over the twips they sit beside.
func TestSections_SpacingInLinesCountsTheGrid(t *testing.T) {
	for _, c := range []struct {
		grid          string
		before, after float64
	}{
		{``, 6, 12},
		{`<w:docGrid w:linePitch="480"/>`, 6, 12},
		{`<w:docGrid w:type="lines" w:linePitch="360"/>`, 9, 18},
		{`<w:docGrid w:type="linesAndChars" w:linePitch="480" w:charSpace="0"/>`, 12, 24},
	} {
		body := `<w:p><w:r><w:t>plain</w:t></w:r></w:p>` +
			`<w:p><w:pPr><w:snapToGrid w:val="0"/><w:spacing w:before="480" w:beforeLines="50" w:afterLines="100"/></w:pPr><w:r><w:t>spaced</w:t></w:r></w:p>` +
			`<w:sectPr><w:pgSz w:w="12240" w:h="15840"/><w:pgMar w:top="1440" w:right="1440" w:bottom="1440" w:left="1440"/>` + c.grid + `</w:sectPr>`
		var found bool
		for _, p := range role(build(t, body, nil).root, "P") {
			if textOf(p) != "spaced" {
				continue
			}
			found = true
			if m := p.Style.Margin; m[css.Top].Value != c.before || m[css.Bottom].Value != c.after {
				t.Errorf("%s: before %v, after %v, want %v and %v", c.grid, m[css.Top].Value, m[css.Bottom].Value, c.before, c.after)
			}
		}
		if !found {
			t.Fatalf("%s: no paragraph reads spaced", c.grid)
		}
	}
}

// TestSections_CellsOffGrid lays the paragraphs of table cells of every
// text direction off the section's line grid, and the body's on it
// ([document.onGrid]), unless adjustLineHeightInTable puts the cells on
// it too.
func TestSections_CellsOffGrid(t *testing.T) {
	t.Parallel()
	cell := func(dir, text string) string {
		return `<w:tbl><w:tblGrid><w:gridCol w:w="2000"/></w:tblGrid><w:tr><w:tc><w:tcPr><w:tcW w:w="2000" w:type="dxa"/>` + dir + `</w:tcPr><w:p><w:r><w:t>` + text + `</w:t></w:r></w:p></w:tc></w:tr></w:tbl>`
	}
	body := `<w:p><w:r><w:t>body</w:t></w:r></w:p>` + cell(`<w:textDirection w:val="tbRl"/>`, "tbRl") + cell(`<w:textDirection w:val="btLr"/>`, "btLr") + cell(``, "horizontal") +
		`<w:p><w:r><w:t>after</w:t></w:r></w:p><w:sectPr><w:docGrid w:type="lines" w:linePitch="360"/></w:sectPr>`
	for _, tc := range []struct {
		name  string
		files map[string]string
		cells float64
	}{
		{"default", nil, 0},
		{"adjustLineHeightInTable", map[string]string{"word/settings.xml": `<w:settings ` + nsDecl + `><w:compat><w:adjustLineHeightInTable/></w:compat></w:settings>`}, 18},
	} {
		want := map[string]float64{"body": 18, "tbRl": tc.cells, "btLr": tc.cells, "horizontal": tc.cells, "after": 18}
		for _, p := range role(build(t, body, tc.files).root, "P") {
			text := textOf(p)
			if w, ok := want[text]; ok {
				if p.Style.GridPitch != w {
					t.Errorf("%s: %s: grid pitch %v, want %v", tc.name, text, p.Style.GridPitch, w)
				}
				delete(want, text)
			}
		}
		if len(want) > 0 {
			t.Errorf("%s: paragraphs not found: %v", tc.name, want)
		}
	}
}

// TestBody_EveryBodyRead prints the paragraphs of every w:body of a main
// part in order on the pages of one section, the last sectPr a body holds,
// as Word reads a document of several bodies.
func TestBody_EveryBodyRead(t *testing.T) {
	t.Parallel()
	small := `<w:sectPr><w:pgSz w:w="8000" w:h="8000"/></w:sectPr>`
	wide := `<w:sectPr><w:pgSz w:w="15840" w:h="12240" w:orient="landscape"/></w:sectPr>`
	body := `<w:p><w:r><w:t>BODY 1</w:t></w:r></w:p>` + small + `</w:body><w:body><w:p><w:r><w:t>BODY 2</w:t></w:r></w:p>` +
		wide + `</w:body><w:body><w:p><w:r><w:t>BODY 3</w:t></w:r></w:p>`
	d := convertBytes(t, docx(t, body, nil), office.Options{})
	if len(d.Pages) != 1 {
		t.Fatalf("%d pages, want 1", len(d.Pages))
	}
	if got, want := pageText(d.Pages[0]), "BODY 1\nBODY 2\nBODY 3"; got != want {
		t.Errorf("page text %q, want %q", got, want)
	}
	if pg := d.Pages[0]; pg.Width != 792 || pg.Height != 612 {
		t.Errorf("page %v x %v, want 792 x 612", pg.Width, pg.Height)
	}
}

// TestSections_CallerMargins checks the margins a caller gives
// ([office.Options.Margins]): a left one replaces the gutter with the
// margin, a top one the exact distance of a negative margin, so a tall
// header grows it again, and columns of stated widths keep their shares.
func TestSections_CallerMargins(t *testing.T) {
	t.Parallel()
	extra := map[string]string{"word/header1.xml": `<w:hdr ` + nsDecl + `>` + strings.Repeat(`<w:p><w:r><w:t>header line</w:t></w:r></w:p>`, 6) + `</w:hdr>`}
	body := `<w:p><w:r><w:t>x</w:t></w:r></w:p><w:sectPr><w:headerReference w:type="default" r:id="rIdheader1"/><w:pgSz w:w="12240" w:h="15840"/>` +
		`<w:pgMar w:top="-1440" w:right="1440" w:bottom="1440" w:left="1440" w:header="360" w:footer="360" w:gutter="720"/>` +
		`<w:cols w:num="2" w:equalWidth="0"><w:col w:w="2880" w:space="720"/><w:col w:w="5040"/></w:cols></w:sectPr>`
	margins := func(m office.PageMargins) (*section, [4]float64) {
		b := buildWith(t, body, extra, office.Options{Margins: m})
		s := b.secs[0]
		return s, b.d.newPages(b.secs).box(layout.PageInfo{Name: s.name}).Margin
	}
	_, own := margins(office.PageMargins{})
	if own != [4]float64{72, 72, 72, 108} {
		t.Fatalf("the file's margins are %v, want its negative top one kept", own)
	}
	s, got := margins(office.PageMargins{Points: [4]float64{css.Top: 30, css.Left: 180}, Set: [4]bool{css.Top: true, css.Left: true}})
	if got[css.Left] != 180 || got[css.Right] != 72 || got[css.Bottom] != 72 {
		t.Errorf("margins %v, want 180 left without the gutter and the file's right and bottom", got)
	}
	if h := s.headerH["default"]; h < 60 || math.Abs(got[css.Top]-h) > 1e-9 || s.headerAt(h) != 0 {
		t.Errorf("the text starts %v down under a header of %v at %v, want it below one at the edge", got[css.Top], h, s.headerAt(h))
	}
	// 612 less the margins and the 36 points between the columns: 324.
	if w := s.colTracks; math.Abs(w[0].w-324*144/396.0) > 1e-6 || math.Abs(w[1].w-324*252/396.0) > 1e-6 || w[0].space != 36 {
		t.Errorf("column tracks %v, want the shares of 324 points", w)
	}
	if _, got = margins(office.PageMargins{Set: [4]bool{css.Left: true}}); got != [4]float64{72, 72, 72, 0} {
		t.Errorf("margins %v, want the left one alone at zero", got)
	}
}
