package pdf

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// pageSetup is the page setup of a test source, in points: margins from the
// top clockwise, and whether its pages have a header and a footer.
type pageSetup struct {
	w, h   float64
	margin [4]float64
	bands  bool
	// attrs is written in the ODF page layout or the XLSX page setup, more
	// after the DOCX page margins.
	attrs, more string
}

// marginDOCX is a document of 60 paragraphs on ps, its header and footer
// 36 points from the edge.
func marginDOCX(t testing.TB, ps pageSetup) []byte {
	t.Helper()
	const ns = `xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"`
	const office = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
	var body strings.Builder
	for i := range 60 {
		fmt.Fprintf(&body, `<w:p><w:pPr><w:spacing w:before="0" w:after="0"/></w:pPr><w:r><w:t>line%d</w:t></w:r></w:p>`, i)
	}
	refs := ""
	if ps.bands {
		refs = `<w:headerReference w:type="default" r:id="h"/><w:footerReference w:type="default" r:id="f"/>`
	}
	twips := func(v float64) int { return int(math.Round(v * 20)) }
	fmt.Fprintf(&body, `<w:sectPr>%s<w:pgSz w:w="%d" w:h="%d"/><w:pgMar w:top="%d" w:right="%d" w:bottom="%d" w:left="%d" w:header="720" w:footer="720" %s/>%s</w:sectPr>`, refs,
		twips(ps.w), twips(ps.h), twips(ps.margin[0]), twips(ps.margin[1]), twips(ps.margin[2]), twips(ps.margin[3]), ps.attrs, ps.more)
	mirror := ""
	if ps.mirrored() {
		mirror = `<w:mirrorMargins/>`
	}
	return zipSource(t, map[string]string{
		"[Content_Types].xml": `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="xml" ContentType="application/xml"/>` +
			`<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>` +
			`<Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>`,
		"_rels/.rels": `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="d" Type="` + office + `/officeDocument" Target="word/document.xml"/></Relationships>`,
		"word/_rels/document.xml.rels": `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="h" Type="` + office + `/header" Target="header1.xml"/>` +
			`<Relationship Id="f" Type="` + office + `/footer" Target="footer1.xml"/><Relationship Id="s" Type="` + office + `/settings" Target="settings.xml"/></Relationships>`,
		"word/header1.xml":  `<w:hdr ` + ns + `><w:p><w:r><w:t>HEAD</w:t></w:r></w:p></w:hdr>`,
		"word/footer1.xml":  `<w:ftr ` + ns + `><w:p><w:r><w:t>FOOT</w:t></w:r></w:p></w:ftr>`,
		"word/settings.xml": `<w:settings ` + ns + `>` + mirror + `</w:settings>`,
		"word/document.xml": `<w:document ` + ns + `><w:body>` + body.String() + `</w:body></w:document>`,
	})
}

// mirrored reports mirrored margins, asked for by an odd page usage.
func (ps pageSetup) mirrored() bool { return strings.Contains(ps.more, "mirrored") }

// zipSource returns a zip archive of files, in the order of their names.
func zipSource(t testing.TB, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, name := range slices.Sorted(maps.Keys(files)) {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, files[name]); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// odfPages returns the page layout pm1 of ps and the header and footer of
// its master page.
func odfPages(ps pageSetup) (layout, bands string) {
	style := ""
	if ps.bands {
		bands = `<style:header><text:p>HEAD</text:p></style:header><style:footer><text:p>FOOT</text:p></style:footer>`
		style = `<style:header-style><style:header-footer-properties fo:min-height="14pt" fo:margin-bottom="6pt"/></style:header-style>` +
			`<style:footer-style><style:header-footer-properties fo:min-height="14pt" fo:margin-top="6pt"/></style:footer-style>`
	}
	usage := ""
	if ps.mirrored() {
		usage = ` style:page-usage="mirrored"`
	}
	return fmt.Sprintf(`<style:page-layout style:name="pm1"%s><style:page-layout-properties fo:page-width="%vpt" fo:page-height="%vpt" `+
		`fo:margin-top="%vpt" fo:margin-right="%vpt" fo:margin-bottom="%vpt" fo:margin-left="%vpt" %s/>%s</style:page-layout>`,
		usage, ps.w, ps.h, ps.margin[0], ps.margin[1], ps.margin[2], ps.margin[3], ps.attrs, style), bands
}

// marginODT is [marginDOCX] as a flat ODT.
func marginODT(ps pageSetup) string {
	layout, bands := odfPages(ps)
	var body strings.Builder
	for i := range 60 {
		fmt.Fprintf(&body, `<text:p>line%d</text:p>`, i)
	}
	return flatODF("text", layout, `<style:master-page style:name="Standard" style:page-layout-name="pm1">`+bands+`</style:master-page>`,
		`<office:text>`+body.String()+`</office:text>`)
}

// marginODS is a sheet of 60 rows by 12 columns of 72 points on ps, printing
// its ranges, "" for all of it.
func marginODS(ps pageSetup, ranges string) string {
	layout, bands := odfPages(ps)
	var rows strings.Builder
	for r := range 60 {
		rows.WriteString(`<table:table-row table:style-name="r">`)
		for c := range 12 {
			fmt.Fprintf(&rows, `<table:table-cell office:value-type="string"><text:p>r%dc%d</text:p></table:table-cell>`, r, c)
		}
		rows.WriteString(`</table:table-row>`)
	}
	if ranges != "" {
		ranges = ` table:print-ranges="` + ranges + `"`
	}
	return flatODF("spreadsheet", layout+
		`<style:style style:name="ta1" style:family="table" style:master-page-name="M1"/>`+
		`<style:style style:name="c" style:family="table-column"><style:table-column-properties style:column-width="72pt"/></style:style>`+
		`<style:style style:name="r" style:family="table-row"><style:table-row-properties style:row-height="14pt" style:use-optimal-row-height="false"/></style:style>`,
		`<style:master-page style:name="M1" style:page-layout-name="pm1">`+bands+`</style:master-page>`,
		`<office:spreadsheet><table:table table:name="S" table:style-name="ta1"`+ranges+`><table:table-column table:style-name="c" table:number-columns-repeated="12"/>`+
			rows.String()+`</table:table></office:spreadsheet>`)
}

// marginXLSX is [marginODS] as a workbook, its header and footer 36 points
// from the edge, printing the range area, "" for all of it.
func marginXLSX(t testing.TB, ps pageSetup, area string) []byte {
	t.Helper()
	const ns = `xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"`
	const office = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
	var rows strings.Builder
	for r := range 60 {
		fmt.Fprintf(&rows, `<row r="%d" ht="14" customHeight="1">`, r+1)
		for c := range 12 {
			rows.WriteString(inlineCell(fmt.Sprintf("%c%d", 'A'+c, r+1), fmt.Sprintf("r%dc%d", r, c)))
		}
		rows.WriteString(`</row>`)
	}
	bands, names := "", ""
	if ps.bands {
		bands = `<headerFooter><oddHeader>&amp;LHEAD</oddHeader><oddFooter>&amp;LFOOT</oddFooter></headerFooter>`
	}
	if area != "" {
		names = `<definedNames><definedName name="_xlnm.Print_Area" localSheetId="0">` + area + `</definedName></definedNames>`
	}
	return zipSource(t, map[string]string{
		"[Content_Types].xml": `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="xml" ContentType="application/xml"/>` +
			`<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>` +
			`<Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/></Types>`,
		"_rels/.rels":                `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="d" Type="` + office + `/officeDocument" Target="xl/workbook.xml"/></Relationships>`,
		"xl/_rels/workbook.xml.rels": `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="s" Type="` + office + `/worksheet" Target="worksheets/sheet1.xml"/></Relationships>`,
		"xl/workbook.xml":            `<workbook ` + ns + `><sheets><sheet name="S" sheetId="1" r:id="s"/></sheets>` + names + `</workbook>`,
		"xl/worksheets/sheet1.xml": `<worksheet ` + ns + `><cols><col min="1" max="12" width="12" customWidth="1"/></cols><sheetData>` + rows.String() + `</sheetData>` +
			fmt.Sprintf(`<pageMargins top="%v" right="%v" bottom="%v" left="%v" header="0.5" footer="0.5"/>`, ps.margin[0]/72, ps.margin[1]/72, ps.margin[2]/72, ps.margin[3]/72) +
			`<pageSetup paperSize="1" ` + ps.attrs + `/>` + bands + ps.more + `</worksheet>`,
	})
}

// word is a run of glyphs without a space: its text, the left end of its
// baseline in points from the page's left and top edges, and its font size.
type word struct {
	text       string
	x, y, size float64
}

// placedWords converts c and returns the words of each page, top to bottom.
func placedWords(t *testing.T, c *Conversion) [][]word {
	t.Helper()
	ctx := context.Background()
	var out bytes.Buffer
	if _, err := c.WriteTo(ctx, &out); err != nil {
		t.Fatalf("WriteTo: %v", err)
	}
	r, err := Open(ctx, bytes.NewReader(out.Bytes()), int64(out.Len()))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer r.Close()
	n, err := r.PageCount(ctx)
	if err != nil {
		t.Fatal(err)
	}
	pages := make([][]word, n)
	for i := range pages {
		size, err := r.Page(ctx, i+1)
		if err != nil {
			t.Fatal(err)
		}
		els, err := r.ExtractTextElements(ctx, i+1)
		if err != nil {
			t.Fatal(err)
		}
		end := math.Inf(1)
		for _, e := range els {
			y := size.Height - e.Y
			if ws := pages[i]; len(ws) > 0 && math.Abs(ws[len(ws)-1].y-y) < 0.01 && math.Abs(e.X-end) < 0.5 {
				ws[len(ws)-1].text += e.Text
			} else {
				pages[i] = append(pages[i], word{text: e.Text, x: e.X, y: y, size: e.FontSize})
			}
			end = e.X + e.Width
		}
		slices.SortStableFunc(pages[i], func(a, b word) int { return int(math.Copysign(1, a.y-b.y)) })
	}
	return pages
}

// sameWords fails the test unless the pages hold the same words at the same
// places, to a tenth of a point.
func sameWords(t *testing.T, got, want [][]word) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%d pages, want %d", len(got), len(want))
	}
	for p := range want {
		if len(got[p]) != len(want[p]) {
			t.Fatalf("page %d: %d words, want %d", p+1, len(got[p]), len(want[p]))
		}
		for i, w := range want[p] {
			if g := got[p][i]; g.text != w.text || math.Abs(g.x-w.x) > 0.1 || math.Abs(g.y-w.y) > 0.1 || math.Abs(g.size-w.size) > 0.01 {
				t.Fatalf("page %d: word %+v, want %+v", p+1, g, w)
			}
		}
	}
}

// wordAt returns the word text of page, failing the test without it.
func wordAt(t *testing.T, page []word, text string) word {
	t.Helper()
	i := slices.IndexFunc(page, func(w word) bool { return w.text == text })
	if i < 0 {
		t.Fatalf("no word %q on the page", text)
	}
	return page[i]
}

// marginSource is a source of [pageSetup] pages the margin options reach.
type marginSource struct {
	name string
	conv func(t *testing.T, ps pageSetup, opts ...MarginOption) *Conversion
}

// marginSources are the sources with pages of their own that take margins.
var marginSources = []marginSource{
	{"docx", func(t *testing.T, ps pageSetup, opts ...MarginOption) *Conversion {
		o := []WordProcessingOption{WithConvertFontDirs(convertFontDir(t))}
		for _, m := range opts {
			o = append(o, m)
		}
		return FromDOCX(bytes.NewReader(marginDOCX(t, ps)), o...)
	}},
	{"odt", func(t *testing.T, ps pageSetup, opts ...MarginOption) *Conversion {
		o := []WordProcessingOption{WithConvertFontDirs(convertFontDir(t))}
		for _, m := range opts {
			o = append(o, m)
		}
		return FromODT(strings.NewReader(marginODT(ps)), o...)
	}},
	{"xlsx", func(t *testing.T, ps pageSetup, opts ...MarginOption) *Conversion {
		return FromXLSX(bytes.NewReader(marginXLSX(t, ps, "")), sheetOptions(t, opts)...)
	}},
	{"ods", func(t *testing.T, ps pageSetup, opts ...MarginOption) *Conversion {
		return FromODS(strings.NewReader(marginODS(ps, "")), sheetOptions(t, opts)...)
	}},
}

// sheetOptions are opts and the test face.
func sheetOptions(t *testing.T, opts []MarginOption) []SpreadsheetOption {
	o := []SpreadsheetOption{WithConvertFontDirs(convertFontDir(t))}
	for _, m := range opts {
		o = append(o, m)
	}
	return o
}

// letterSetup is a Letter page of an inch of margin.
func letterSetup() pageSetup {
	return pageSetup{w: letterW, h: letterH, margin: [4]float64{72, 72, 72, 72}}
}

// TestConvert_MarginsReplaceTheFiles checks that a margin option prints a
// file as the same file stating that margin: all sides, one side alone,
// zero, and the last of several options of a side.
func TestConvert_MarginsReplaceTheFiles(t *testing.T) {
	t.Parallel()
	for _, src := range marginSources {
		for _, tc := range []struct {
			name string
			opts []MarginOption
			want [4]float64
		}{
			{"every side", []MarginOption{WithMargins(144, 90, 108, 36)}, [4]float64{144, 90, 108, 36}},
			{"none", []MarginOption{WithMargins(0, 0, 0, 0)}, [4]float64{}},
			{"top", []MarginOption{WithMarginTop(144)}, [4]float64{144, 72, 72, 72}},
			{"right", []MarginOption{WithMarginRight(180)}, [4]float64{72, 180, 72, 72}},
			{"bottom", []MarginOption{WithMarginBottom(0)}, [4]float64{72, 72, 0, 72}},
			{"left", []MarginOption{WithMarginLeft(0)}, [4]float64{72, 72, 72, 0}},
			{"last wins", []MarginOption{WithMargins(10, 10, 10, 10), WithMarginTop(20), WithMarginTop(36)}, [4]float64{36, 10, 10, 10}},
		} {
			t.Run(src.name+" "+tc.name, func(t *testing.T) {
				t.Parallel()
				stated := letterSetup()
				stated.margin = tc.want
				got := placedWords(t, src.conv(t, letterSetup(), tc.opts...))
				sameWords(t, got, placedWords(t, src.conv(t, stated)))
			})
		}
	}
}

// TestConvert_MarginsOfTheHeader checks where a header and a footer go
// under a margin option: a margin with room for them leaves them where the
// file puts them, and a small one moves them to the edge at most and starts
// the content past them, on every page.
func TestConvert_MarginsOfTheHeader(t *testing.T) {
	t.Parallel()
	for _, src := range marginSources {
		t.Run(src.name, func(t *testing.T) {
			t.Parallel()
			ps := letterSetup()
			ps.bands = true
			if src.name == "odt" || src.name == "ods" {
				// The margin of an OpenDocument page ends at its header.
				ps.margin = [4]float64{36, 72, 36, 72}
			}
			own := placedWords(t, src.conv(t, ps))
			ownHead, ownFoot := wordAt(t, own[0], "HEAD"), wordAt(t, own[0], "FOOT")
			body := func(page []word) (first, last word) {
				ws := slices.DeleteFunc(slices.Clone(page), func(w word) bool { return w.text == "HEAD" || w.text == "FOOT" })
				return ws[0], ws[len(ws)-1]
			}
			bare := letterSetup()
			bare.margin = [4]float64{144, 72, 144, 72}
			wide := placedWords(t, src.conv(t, ps, WithMarginTop(144), WithMarginBottom(144)))
			at, _ := body(placedWords(t, src.conv(t, bare))[0])
			for i, page := range wide {
				head, foot := wordAt(t, page, "HEAD"), wordAt(t, page, "FOOT")
				if math.Abs(head.y-ownHead.y) > 0.1 || math.Abs(foot.y-ownFoot.y) > 0.1 {
					t.Errorf("page %d of a wide margin: header at %v, footer at %v, want the file's %v and %v", i+1, head.y, foot.y, ownHead.y, ownFoot.y)
				}
				if first, _ := body(page); math.Abs(first.y-at.y) > 0.1 {
					t.Errorf("page %d of a wide margin: the content starts at %v, want %v, as without a header", i+1, first.y, at.y)
				}
			}
			for i, page := range placedWords(t, src.conv(t, ps, WithMarginTop(0), WithMarginBottom(0))) {
				head, foot := wordAt(t, page, "HEAD"), wordAt(t, page, "FOOT")
				first, last := body(page)
				if head.y <= 0 || head.y >= ownHead.y || foot.y >= ps.h || foot.y <= ownFoot.y {
					t.Errorf("page %d without margins: header at %v, footer at %v, want them moved toward the edge from %v and %v, on the page", i+1, head.y, foot.y, ownHead.y, ownFoot.y)
				}
				// The test face's lines are a full em high.
				if first.y < head.y+first.size*0.95 || last.y > foot.y-foot.size*0.95 {
					t.Errorf("page %d without margins: content from %v to %v over the header at %v or the footer at %v", i+1, first.y, last.y, head.y, foot.y)
				}
			}
		})
	}
}

// TestConvert_MarginsOfMirroredPages checks that the left margin is the
// inside one of a document of mirrored margins, on the right of its even
// pages, and that it takes the place of a gutter.
func TestConvert_MarginsOfMirroredPages(t *testing.T) {
	t.Parallel()
	for _, src := range marginSources[:2] {
		ps := letterSetup()
		ps.more = `<!--mirrored-->`
		if src.name == "docx" {
			ps.attrs = `w:gutter="720"`
		}
		pages := placedWords(t, src.conv(t, ps, WithMarginLeft(144), WithMarginRight(20)))
		if odd, even := pages[0][0].x, pages[1][0].x; math.Abs(odd-144) > 0.1 || math.Abs(even-20) > 0.1 {
			t.Errorf("%s: the text of pages 1 and 2 starts at %v and %v, want 144 and 20", src.name, odd, even)
		}
	}
}

// TestConvert_MarginsAfterThePaper checks that the margins apply to the
// paper and the orientation the options name.
func TestConvert_MarginsAfterThePaper(t *testing.T) {
	t.Parallel()
	turned := letterSetup()
	turned.w, turned.h = letterH, letterW
	turned.margin = [4]float64{30, 40, 50, 60}
	got := placedWords(t, FromODT(strings.NewReader(marginODT(letterSetup())), WithConvertFontDirs(convertFontDir(t)),
		WithMargins(30, 40, 50, 60), WithPaper(models.PaperLetter), WithOrientation(models.OrientationLandscape)))
	sameWords(t, got, placedWords(t, FromODT(strings.NewReader(marginODT(turned)), WithConvertFontDirs(convertFontDir(t)))))
}

// TestConvert_MarginsWithoutPages checks the one-sided margins of the
// sources without pages of their own: the other sides keep 2 cm, and an
// @page margin wins on its side. A CSV file takes them as a sheet.
func TestConvert_MarginsWithoutPages(t *testing.T) {
	t.Parallel()
	fonts := WithConvertFontDirs(convertFontDir(t))
	const d = 56.693
	text, html := "A\n\fB", `<style>body, p { margin: 0 }</style><p>A</p><p style="break-before: page">B`
	for _, tc := range []struct {
		name      string
		got, want *Conversion
	}{
		{"text top", FromText(strings.NewReader(text), fonts, WithMarginTop(20)), FromText(strings.NewReader(text), fonts, WithMargins(20, d, d, d))},
		{"text left", FromText(strings.NewReader(text), fonts, WithMarginLeft(0)), FromText(strings.NewReader(text), fonts, WithMargins(d, d, d, 0))},
		{"html left", FromHTML(strings.NewReader(html), fonts, WithMarginLeft(20)), FromHTML(strings.NewReader(html), fonts, WithMargins(d, d, d, 20))},
		{"markdown top", FromMarkdown(strings.NewReader("A"), fonts, WithMarginTop(0)), FromMarkdown(strings.NewReader("A"), fonts, WithMargins(0, d, d, d))},
		{
			"@page wins", FromHTML(strings.NewReader(`<style>@page { margin-top: 100pt }</style>`+html), fonts, WithMarginTop(5), WithMarginLeft(5)),
			FromHTML(strings.NewReader(html), fonts, WithMargins(100, d, d, 5)),
		},
	} {
		t.Run(tc.name, func(t *testing.T) { sameWords(t, placedWords(t, tc.got), placedWords(t, tc.want)) })
	}
	at := func(opts ...CSVOption) word {
		return wordAt(t, placedWords(t, FromCSV(strings.NewReader("a,b\n1,2\n"), append(opts, fonts)...))[0], "a")
	}
	own, moved := at(), at(WithMarginTop(100), WithMarginLeft(10))
	if math.Abs(moved.x-own.x-(10-d)) > 0.1 || math.Abs(moved.y-own.y-(100-d)) > 0.1 {
		t.Errorf("csv: the first cell moved from %+v to %+v, want it %v left and %v down", own, moved, d-10, 100-d)
	}
}

// TestConvert_MarginsWithoutRoom checks that margins that leave no room
// fail with the error of an invalid option and write nothing, where the
// options tell and where only the file's page, its other margins or its
// header do.
func TestConvert_MarginsWithoutRoom(t *testing.T) {
	t.Parallel()
	for _, src := range marginSources {
		for _, tc := range []struct {
			name string
			opts []MarginOption
		}{
			{"across", []MarginOption{WithMargins(0, 306, 0, 306)}},
			{"down", []MarginOption{WithMargins(396, 0, 396, 0)}},
			{"the file's right margin", []MarginOption{WithMarginLeft(letterW - 72)}},
			{"the file's bottom margin", []MarginOption{WithMarginTop(letterH - 36)}},
			{"past the page", []MarginOption{WithMarginBottom(1e300)}},
			{"the footer", []MarginOption{WithMargins(letterH-10, 0, 0, 0)}},
		} {
			t.Run(src.name+" "+tc.name, func(t *testing.T) {
				t.Parallel()
				ps := letterSetup()
				ps.bands = true
				var out bytes.Buffer
				_, err := src.conv(t, ps, tc.opts...).WriteTo(context.Background(), &out)
				if !errors.Is(err, ErrConvertMarginsTooLarge) || !errors.Is(err, ErrInvalidConvertOptions) || out.Len() != 0 {
					t.Errorf("error %v with %d bytes, want ErrConvertMarginsTooLarge, an ErrInvalidConvertOptions, and none", err, out.Len())
				}
			})
		}
	}
	// A margin option on the other axis keeps a file whose own margins
	// leave no room converting.
	ps := letterSetup()
	ps.margin = [4]float64{500, 72, 500, 72}
	for _, src := range marginSources {
		placedWords(t, src.conv(t, ps, WithMarginLeft(10)))
	}
}

// TestConvert_MarginsKeepThePageLimit checks that pages of almost no room
// stop at the page limit.
func TestConvert_MarginsKeepThePageLimit(t *testing.T) {
	t.Parallel()
	limits := WithConvertLimits(models.Limits{MaxConvertPages: 10})
	fonts := WithConvertFontDirs(convertFontDir(t))
	margins := WithMargins(380, 72, 390, 72)
	for name, c := range map[string]*Conversion{
		"docx": FromDOCX(bytes.NewReader(marginDOCX(t, letterSetup())), fonts, limits, margins),
		"odt":  FromODT(strings.NewReader(marginODT(letterSetup())), fonts, limits, margins),
		"xlsx": FromXLSX(bytes.NewReader(marginXLSX(t, letterSetup(), "")), fonts, limits, margins),
		"ods":  FromODS(strings.NewReader(marginODS(letterSetup(), "")), fonts, limits, margins),
	} {
		if _, err := c.WriteTo(context.Background(), io.Discard); !errors.Is(err, ErrConvertTooManyPages) {
			t.Errorf("%s: error %v, want ErrConvertTooManyPages", name, err)
		}
	}
}

// TestConvert_OnePagePerSheetGrowsByMargins checks that the margins the
// options set go around a sheet on one page of its own, that the file's
// count for nothing, and that a margin as long as the largest page fails.
func TestConvert_OnePagePerSheetGrowsByMargins(t *testing.T) {
	t.Parallel()
	for name, from := range map[string]func(...SpreadsheetOption) *Conversion{
		"xlsx": func(opts ...SpreadsheetOption) *Conversion {
			return FromXLSX(bytes.NewReader(marginXLSX(t, letterSetup(), "")), opts...)
		},
		"ods": func(opts ...SpreadsheetOption) *Conversion {
			return FromODS(strings.NewReader(marginODS(letterSetup(), "")), opts...)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			conv := func(opts ...SpreadsheetOption) *Conversion {
				return from(append(opts, WithConvertFontDirs(convertFontDir(t)), WithOnePagePerSheet(true))...)
			}
			box := func(c *Conversion) (w, h float64) {
				t.Helper()
				var out bytes.Buffer
				if _, err := c.WriteTo(context.Background(), &out); err != nil {
					t.Fatal(err)
				}
				r, err := Open(context.Background(), bytes.NewReader(out.Bytes()), int64(out.Len()))
				if err != nil {
					t.Fatal(err)
				}
				defer r.Close()
				size, err := r.Page(context.Background(), 1)
				if err != nil {
					t.Fatal(err)
				}
				return size.Width, size.Height
			}
			w, h := box(conv())
			gotW, gotH := box(conv(WithMargins(10, 20, 30, 40)))
			if math.Abs(gotW-w-60) > 0.01 || math.Abs(gotH-h-40) > 0.01 {
				t.Errorf("a page of %v by %v, want %v by %v", gotW, gotH, w+60, h+40)
			}
			plain, moved := placedWords(t, conv()), placedWords(t, conv(WithMargins(10, 20, 30, 40)))
			if len(plain) != 1 || len(moved) != 1 || len(plain[0]) != len(moved[0]) {
				t.Fatalf("%d and %d pages, want one of the same words", len(plain), len(moved))
			}
			for i, was := range plain[0] {
				if is := moved[0][i]; math.Abs(is.x-was.x-40) > 0.01 || math.Abs(is.y-was.y-10) > 0.01 {
					t.Fatalf("%q moves from %v, %v to %v, %v, want 40 right and 10 down", was.text, was.x, was.y, is.x, is.y)
				}
			}
			var out bytes.Buffer
			for _, opt := range []MarginOption{WithMarginLeft(14400), WithMarginTop(1e300)} {
				if _, err := conv(opt).WriteTo(context.Background(), &out); !errors.Is(err, ErrConvertMarginsTooLarge) || out.Len() != 0 {
					t.Errorf("error %v with %d bytes, want ErrConvertMarginsTooLarge and none", err, out.Len())
				}
			}
		})
	}
}

// TestConvert_FitToPages checks the pages a fitted sheet of 60 rows by 12
// columns prints on, two across and two down at 100%, and that the fit
// takes the place of the file's scale and fit, only ever shrinks, and fits
// what the margins leave.
func TestConvert_FitToPages(t *testing.T) {
	t.Parallel()
	const breaks = `<rowBreaks count="1" manualBreakCount="1"><brk id="10" max="16383" man="1"/></rowBreaks>`
	xlsx := func(attrs, more string, opts ...SheetOption) [][]word {
		ps := letterSetup()
		ps.attrs, ps.more = attrs, more
		o := []SpreadsheetOption{WithConvertFontDirs(convertFontDir(t))}
		for _, s := range opts {
			o = append(o, s)
		}
		return placedWords(t, FromXLSX(bytes.NewReader(marginXLSX(t, ps, "")), o...))
	}
	ods := func(attrs string, opts ...SheetOption) [][]word {
		ps := letterSetup()
		ps.attrs = attrs
		o := []SpreadsheetOption{WithConvertFontDirs(convertFontDir(t))}
		for _, s := range opts {
			o = append(o, s)
		}
		return placedWords(t, FromODS(strings.NewReader(marginODS(ps, "")), o...))
	}
	csv := func(opts ...SheetOption) [][]word {
		o := []CSVOption{WithConvertFontDirs(convertFontDir(t))}
		for _, s := range opts {
			o = append(o, s)
		}
		return placedWords(t, FromCSV(strings.NewReader(strings.Repeat(strings.Repeat("cell,", 24)+"cell\n", 80)), o...))
	}
	for _, tc := range []struct {
		name  string
		got   [][]word
		pages int
		// smaller tells text under the size of the sheet at 100%.
		smaller bool
	}{
		{"xlsx own", xlsx("", ""), 4, false},
		{"xlsx one across", xlsx("", "", WithFitToPages(1, 0)), 1, true},
		{"xlsx one down", xlsx("", "", WithFitToPages(0, 1)), 2, true},
		{"xlsx one page", xlsx("", "", WithFitToPages(1, 1)), 1, true},
		{"xlsx enough pages", xlsx("", "", WithFitToPages(9, 9)), 4, false},
		{"xlsx over its scale", xlsx(`scale="40"`, "", WithFitToPages(9, 9)), 4, false},
		{"xlsx break kept across", xlsx("", breaks, WithFitToPages(1, 0)), 2, true},
		{"xlsx break set aside down", xlsx("", breaks, WithFitToPages(1, 1)), 1, true},
		{"xlsx in small margins", xlsx("", "", WithFitToPages(2, 1), WithMargins(0, 0, 0, 0)), 2, true},
		{"ods own", ods(""), 4, false},
		{"ods one across", ods("", WithFitToPages(1, 0)), 1, true},
		{"ods one down", ods("", WithFitToPages(0, 1)), 2, true},
		{"ods over its fit", ods(`style:scale-to-X="1" style:scale-to-Y="1"`, WithFitToPages(2, 0)), 4, false},
		{"ods over its scale", ods(`style:scale-to="200%"`, WithFitToPages(9, 0)), 4, false},
		{"csv own", csv(), 4, false},
		{"csv one across", csv(WithFitToPages(1, 0)), 1, true},
		{"csv one page", csv(WithFitToPages(1, 1)), 1, true},
	} {
		if len(tc.got) != tc.pages {
			t.Errorf("%s: %d pages, want %d", tc.name, len(tc.got), tc.pages)
		}
		want := 10.0
		if strings.HasPrefix(tc.name, "xlsx") {
			want = 11
		}
		if size := tc.got[0][0].size; tc.smaller != (size < want-0.2) || size > want+0.2 {
			t.Errorf("%s: %v point text, want smaller than %v %v", tc.name, size, want, tc.smaller)
		}
	}
	// Margins and a fit combine: the sheet fits what the margins leave.
	narrow := ods("", WithFitToPages(1, 0), WithMargins(200, 200, 72, 200))
	if first := narrow[0][0]; math.Abs(first.x-200) > 2 || first.size >= ods("", WithFitToPages(1, 0))[0][0].size {
		t.Errorf("fitted in margins of 200 points: first word %+v, want it at 200 and smaller than in 72", first)
	}
	for _, page := range narrow {
		for _, w := range page {
			if w.x < 200 || w.x > letterW-200 || w.y < 200 {
				t.Fatalf("word %+v lies in the margins", w)
			}
		}
	}
}

// TestConvert_FitToPagesPrintRanges checks that Calc's fit scales each
// print range alone, and Excel's the whole sheet at the smallest scale.
func TestConvert_FitToPagesPrintRanges(t *testing.T) {
	t.Parallel()
	fonts, fit := WithConvertFontDirs(convertFontDir(t)), WithFitToPages(1, 0)
	ods := placedWords(t, FromODS(strings.NewReader(marginODS(letterSetup(), "S.A1:S.L5 S.A11:S.B20")), fonts, fit))
	if len(ods) != 2 || ods[0][0].size > 7 || math.Abs(ods[1][0].size-10) > 0.01 || ods[1][0].text != "r10c0" {
		t.Errorf("ods: %d pages of %+v and %+v, want a small first range and a second at 10 points", len(ods), ods[0][0], ods[len(ods)-1][0])
	}
	if n := len(ods[0]); n != 60 {
		t.Errorf("ods: %d words on the first range's page, want its 60", n)
	}
	xlsx := placedWords(t, FromXLSX(bytes.NewReader(marginXLSX(t, letterSetup(), "S!$A$1:$L$5,S!$A$11:$B$20")), fonts, fit))
	if len(xlsx) != 2 || xlsx[0][0].size > 8 || xlsx[1][0].size != xlsx[0][0].size {
		t.Errorf("xlsx: %d pages of %+v and %+v, want one small scale", len(xlsx), xlsx[0][0], xlsx[len(xlsx)-1][0])
	}
}

// TestConvert_OnePagePerSheetTall pins that a sheet taller than 14,400 points
// stays whole on its page, and that a PDF 1.4 file, whose numbers stop at
// 32,767, leaves out the rows past it with a warning.
func TestConvert_OnePagePerSheetTall(t *testing.T) {
	var csv strings.Builder
	for i := range 3000 {
		fmt.Fprintf(&csv, "row%d\n", i+1)
	}
	for _, tc := range []struct {
		version string
		height  float64
		last    int
		warns   bool
	}{
		{"1.7", 38500, 3000, false},
		{"1.4", 32767, 2559, true},
	} {
		t.Run(tc.version, func(t *testing.T) {
			var out bytes.Buffer
			c := FromCSV(strings.NewReader(csv.String()), WithConvertFontDirs(convertFontDir(t)), WithOnePagePerSheet(true), WithMargins(50, 0, 50, 0), WithConvertVersion(tc.version))
			rep, err := c.WriteTo(t.Context(), &out)
			if err != nil {
				t.Fatal(err)
			}
			if got := slices.ContainsFunc(rep.Warnings, func(w models.ConvertWarning) bool { return strings.Contains(w.Message, "the tallest single page") }); got != tc.warns {
				t.Errorf("a warning of rows left out: %v, want %v (%v)", got, tc.warns, rep.Warnings)
			}
			r, err := Open(t.Context(), bytes.NewReader(out.Bytes()), int64(out.Len()))
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			pg, err := r.Page(t.Context(), 1)
			if err != nil {
				t.Fatal(err)
			}
			if math.Abs(pg.Height-tc.height) > 1 {
				t.Errorf("a page %v high, want %v", pg.Height, tc.height)
			}
			text, err := r.ExtractText(t.Context(), 1)
			if err != nil {
				t.Fatal(err)
			}
			if last, past := fmt.Sprintf("row%d", tc.last), fmt.Sprintf("row%d", tc.last+1); !strings.Contains(text, last) || strings.Contains(text, past) {
				t.Errorf("the last row is not %s", last)
			}
		})
	}
}
