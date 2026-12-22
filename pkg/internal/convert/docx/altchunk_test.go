package docx

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"maps"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/testlimit"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// TestAltChunk locks ECMA-376 Part 1, 17.17.2.1 altChunk: an HTML chunk
// flows in place in the body, its heading in the document's heading
// style, its paragraphs, list items and table cells as Word imports
// them; a chunk of another kind is left out with a warning naming it.
func TestAltChunk(t *testing.T) {
	t.Parallel()
	html := `<html><head><style>p{color:red}</style><title>T</title></head><body><h2>Chunk title</h2>` +
		`<p>An <b>HTML</b> fragment with a <a href="x">link</a>.</p><ul><li>first</li><li>second</li></ul>` +
		`<table><tr><td>a</td><td>b</td></tr></table></body></html>`
	body := `<w:p><w:r><w:t>Before.</w:t></w:r></w:p><w:altChunk r:id="rIdH"/><w:altChunk r:id="rIdR"/><w:p><w:r><w:t>After.</w:t></w:r></w:p>`
	styles := `<w:styles ` + nsDecl + `><w:style w:type="paragraph" w:styleId="Heading2"><w:name w:val="heading 2"/><w:rPr><w:b/></w:rPr></w:style></w:styles>`
	files := pkgFiles(body, map[string]string{"word/styles.xml": styles, "word/chunk.htm": html, "word/chunk.rtf": `{\rtf1 x}`})
	files["word/_rels/document.xml.rels"] = strings.Replace(files["word/_rels/document.xml.rels"], `</Relationships>`,
		`<Relationship Id="rIdH" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/aFChunk" Target="chunk.htm"/>`+
			`<Relationship Id="rIdR" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/aFChunk" Target="chunk.rtf"/></Relationships>`, 1)
	pkg, err := ooxml.Open(t.Context(), zipFiles(t, files))
	if err != nil {
		t.Fatal(err)
	}
	d, err := load(context.Background(), pkg, testFonts(t), office.Options{})
	if err != nil {
		t.Fatal(err)
	}
	root := &layout.Node{Kind: layout.Element, Style: d.blockStyle()}
	for _, s := range d.body(d.root) {
		root.Children = append(root.Children, d.sectionNode(s, nil))
	}
	got := textOf(root)
	for _, want := range []string{"Before.", "Chunk title", "An HTML fragment with a link.", "first", "second", "a", "b", "After."} {
		if !strings.Contains(got, want) {
			t.Errorf("text %q lacks %q", got, want)
		}
	}
	if strings.Contains(got, "color:red") || strings.Contains(got, "T"+"Chunk") {
		t.Errorf("head content drawn: %q", got)
	}
	if strings.Index(got, "Before.") > strings.Index(got, "Chunk title") || strings.Index(got, "second") > strings.Index(got, "After.") {
		t.Errorf("chunk out of place: %q", got)
	}
	if len(role(root, "Table")) != 1 {
		t.Errorf("%d tables, want the chunk's", len(role(root, "Table")))
	}
	links := find(root, func(n *layout.Node) bool { return n.Href != "" })
	if len(links) != 1 || links[0].Href != "x" || textOf(links[0]) != "link" {
		var got []string
		for _, l := range links {
			got = append(got, l.Href+" "+textOf(l))
		}
		t.Errorf("links %q, want the chunk's a element linking \"link\" to x", got)
	}
	rtf := false
	for _, w := range d.warnings {
		rtf = rtf || strings.Contains(w.Message, "of RTF is left out")
	}
	if !rtf {
		t.Errorf("warnings %+v lack the RTF chunk's", d.warnings)
	}
}

// TestAltChunk_ReadsItsBytesAsAnHTMLDocument checks that an HTML chunk is
// decoded as a page is (HTML Standard, 13.2.3.2): a byte order mark is no
// text of the chunk, so no character of the output maps to U+FEFF, which
// PDF/A-2 forbids in a ToUnicode CMap (ISO 19005-2, 6.2.11.7.2), and a
// chunk in a legacy encoding its meta element names reads in it.
func TestAltChunk_ReadsItsBytesAsAnHTMLDocument(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ chunk, want string }{
		"utf-8 with a byte order mark": {"\xef\xbb\xbf<html><body><p>caf\xc3\xa9</p></body></html>", "café"},
		"windows-1252 by its meta":     {`<html><head><meta charset="windows-1252"></head><body><p>caf` + "\xe9" + `</p></body></html>`, "café"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			files := pkgFiles(`<w:altChunk r:id="rIdH"/>`, map[string]string{"word/chunk.htm": tc.chunk})
			files["word/_rels/document.xml.rels"] = strings.Replace(files["word/_rels/document.xml.rels"], `</Relationships>`,
				`<Relationship Id="rIdH" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/aFChunk" Target="chunk.htm"/></Relationships>`, 1)
			pkg, err := ooxml.Open(t.Context(), zipFiles(t, files))
			if err != nil {
				t.Fatal(err)
			}
			d, err := load(context.Background(), pkg, testFonts(t), office.Options{})
			if err != nil {
				t.Fatal(err)
			}
			root := &layout.Node{Kind: layout.Element, Style: d.blockStyle()}
			for _, s := range d.body(d.root) {
				root.Children = append(root.Children, d.sectionNode(s, nil))
			}
			got := textOf(root)
			if !strings.Contains(got, tc.want) {
				t.Errorf("text %q lacks %q", got, tc.want)
			}
			if strings.ContainsRune(got, '\uFEFF') {
				t.Errorf("text %q holds the byte order mark", got)
			}
		})
	}
}

// TestAltChunk_WordprocessingML imports a chunk that is a
// WordprocessingML document in place: its paragraphs and table flow
// between the paragraphs around it, and the document's package is its
// own again after it (see wordChunk).
func TestAltChunk_WordprocessingML(t *testing.T) {
	t.Parallel()
	inner := pkgFiles(`<w:p><w:r><w:t>Chunk text</w:t></w:r></w:p><w:tbl><w:tblGrid><w:gridCol w:w="2000"/></w:tblGrid><w:tr><w:tc><w:p><w:r><w:t>cell</w:t></w:r></w:p></w:tc></w:tr></w:tbl>`, nil)
	body := `<w:p><w:r><w:t>Before.</w:t></w:r></w:p><w:altChunk r:id="rIdD"/><w:p><w:r><w:t>After.</w:t></w:r></w:p>`
	files := pkgFiles(body, map[string]string{"word/chunk.docx": string(zipFiles(t, inner))})
	files["word/_rels/document.xml.rels"] = strings.Replace(files["word/_rels/document.xml.rels"], `</Relationships>`,
		`<Relationship Id="rIdD" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/aFChunk" Target="chunk.docx"/></Relationships>`, 1)
	pkg, err := ooxml.Open(t.Context(), zipFiles(t, files))
	if err != nil {
		t.Fatal(err)
	}
	d, err := load(context.Background(), pkg, testFonts(t), office.Options{})
	if err != nil {
		t.Fatal(err)
	}
	root := &layout.Node{Kind: layout.Element, Style: d.blockStyle()}
	for _, s := range d.body(d.root) {
		root.Children = append(root.Children, d.sectionNode(s, nil))
	}
	got := textOf(root)
	if i, j, k := strings.Index(got, "Before."), strings.Index(got, "Chunk text"), strings.Index(got, "After."); i < 0 || j < i || k < j || !strings.Contains(got, "cell") {
		t.Errorf("text %q, want the chunk's text and cell between Before. and After.", got)
	}
	if len(role(root, "Table")) != 1 {
		t.Errorf("%d tables, want the chunk's", len(role(root, "Table")))
	}
	if d.pkg != pkg {
		t.Errorf("the document's package is not restored after the chunk")
	}
	for _, w := range d.warnings {
		if strings.Contains(w.Message, "altChunk") {
			t.Errorf("warning %q", w.Message)
		}
	}
}

// TestAltChunk_ResolvesInItsOwnPackage checks that what a WordprocessingML
// chunk's blocks name resolves against the chunk's package, where the
// document's uses the same ids for other things: its picture, its link
// and its numbered list (see wordChunk).
func TestAltChunk_ResolvesInItsOwnPackage(t *testing.T) {
	t.Parallel()
	numbering := func(format, text string) string {
		return `<w:numbering ` + nsDecl + `><w:abstractNum w:abstractNumId="0"><w:lvl w:ilvl="0"><w:start w:val="1"/><w:numFmt w:val="` + format + `"/><w:lvlText w:val="` + text + `"/>` +
			`<w:pPr><w:ind w:left="720" w:hanging="360"/></w:pPr></w:lvl></w:abstractNum><w:num w:numId="1"><w:abstractNumId w:val="0"/></w:num></w:numbering>`
	}
	blocks := func(word string) string {
		return `<w:p><w:r><w:drawing><wp:inline><wp:extent cx="127000" cy="127000"/><wp:docPr id="1" name="p"/>` + graphic("") + `</wp:inline></w:drawing></w:r></w:p>` +
			`<w:p><w:hyperlink r:id="rIdlink"><w:r><w:t>` + word + `</w:t></w:r></w:hyperlink></w:p>` +
			`<w:p><w:pPr><w:numPr><w:ilvl w:val="0"/><w:numId w:val="1"/></w:numPr></w:pPr><w:r><w:t>` + word + ` item</w:t></w:r></w:p>`
	}
	inner := pkgFiles(blocks("inner"), map[string]string{"word/media/a.png": pngData(t, 4, 8), "word/numbering.xml": numbering("upperLetter", "%1)")})
	inner["word/_rels/document.xml.rels"] = strings.Replace(inner["word/_rels/document.xml.rels"], "https://example.com/", "https://chunk.example/", 1)
	files := pkgFiles(blocks("outer")+`<w:altChunk r:id="rIdD"/>`, map[string]string{
		"word/chunk.docx": string(zipFiles(t, inner)), "word/media/a.png": pngData(t, 40, 20), "word/numbering.xml": numbering("decimal", "%1."),
	})
	files["word/_rels/document.xml.rels"] = strings.Replace(files["word/_rels/document.xml.rels"], `</Relationships>`,
		`<Relationship Id="rIdD" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/aFChunk" Target="chunk.docx"/></Relationships>`, 1)
	pkg, err := ooxml.Open(t.Context(), zipFiles(t, files))
	if err != nil {
		t.Fatal(err)
	}
	d, err := load(context.Background(), pkg, testFonts(t), office.Options{})
	if err != nil {
		t.Fatal(err)
	}
	root := &layout.Node{Kind: layout.Element, Style: d.blockStyle()}
	for _, s := range d.body(d.root) {
		root.Children = append(root.Children, d.sectionNode(s, nil))
	}
	pics := find(root, func(n *layout.Node) bool { return n.Kind == layout.Replaced && n.Picture != nil })
	if len(pics) != 2 {
		t.Fatalf("%d pictures, want the document's and the chunk's", len(pics))
	}
	if o, c := pics[0].Picture, pics[1].Picture; o.Width <= o.Height || c.Width >= c.Height {
		t.Errorf("pictures %v by %v and %v by %v, want the document's wide and the chunk's tall", o.Width, o.Height, c.Width, c.Height)
	}
	var hrefs []string
	for _, n := range find(root, func(n *layout.Node) bool { return strings.HasPrefix(n.Href, "https://") }) {
		hrefs = append(hrefs, n.Href)
	}
	if got, want := strings.Join(hrefs, " "), "https://example.com/ https://chunk.example/"; got != want {
		t.Errorf("links %q, want %q", got, want)
	}
	var labels []string
	for _, n := range role(root, "LI") {
		labels = append(labels, strings.TrimSpace(textOf(n.Marker)))
	}
	if got, want := strings.Join(labels, " "), "1. A)"; got != want {
		t.Errorf("labels %q, want %q", got, want)
	}
}

// TestAltChunk_Capped imports at most maxWordChunks WordprocessingML
// chunks, those a chunk nests included, and warns of the rest.
func TestAltChunk_Capped(t *testing.T) {
	t.Parallel()
	nested := zipFiles(t, pkgFiles(`<w:p><w:r><w:t>deep</w:t></w:r></w:p>`, nil))
	innerFiles := pkgFiles(`<w:p><w:r><w:t>chunk</w:t></w:r></w:p><w:altChunk r:id="rIdN"/>`, map[string]string{"word/nested.docx": string(nested)})
	innerFiles["word/_rels/document.xml.rels"] = strings.Replace(innerFiles["word/_rels/document.xml.rels"], `</Relationships>`,
		`<Relationship Id="rIdN" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/aFChunk" Target="nested.docx"/></Relationships>`, 1)
	body := strings.Repeat(`<w:altChunk r:id="rIdD"/>`, maxWordChunks)
	files := pkgFiles(body, map[string]string{"word/chunk.docx": string(zipFiles(t, innerFiles))})
	files["word/_rels/document.xml.rels"] = strings.Replace(files["word/_rels/document.xml.rels"], `</Relationships>`,
		`<Relationship Id="rIdD" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/aFChunk" Target="chunk.docx"/></Relationships>`, 1)
	pkg, err := ooxml.Open(t.Context(), zipFiles(t, files))
	if err != nil {
		t.Fatal(err)
	}
	d, err := load(context.Background(), pkg, testFonts(t), office.Options{})
	if err != nil {
		t.Fatal(err)
	}
	root := &layout.Node{Kind: layout.Element, Style: d.blockStyle()}
	for _, s := range d.body(d.root) {
		root.Children = append(root.Children, d.sectionNode(s, nil))
	}
	got := textOf(root)
	// Each chunk and the one it nests count: half the chunks named fit.
	if n, m := strings.Count(got, "chunk"), strings.Count(got, "deep"); n != maxWordChunks/2 || m != maxWordChunks/2 {
		t.Errorf("%d chunks and %d nested ones imported, want %d of each", n, m, maxWordChunks/2)
	}
	warned := false
	for _, w := range d.warnings {
		warned = warned || strings.Contains(w.Message, "chunks past")
	}
	if !warned {
		t.Errorf("no warning of the chunks left out")
	}
}

// TestChunkKind locks the kinds a chunk is named by: its content type,
// else its extension.
func TestChunkKind(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ ct, name, want string }{
		{"text/html", "a.bin", "HTML"},
		{"", "/word/afchunk.htm", "HTML"},
		{"application/rtf", "x", "RTF"},
		{"message/rfc822", "x", "MHTML"},
		{"application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml", "x", "WordprocessingML"},
		{"", "a.docx", "WordprocessingML"},
		{"application/x-foo", "a", "type application/x-foo"},
	} {
		if got := chunkKind(tc.ct, tc.name); got != tc.want {
			t.Errorf("chunkKind(%q, %q) = %q, want %q", tc.ct, tc.name, got, tc.want)
		}
	}
}

// TestAltChunk_OwnStyles imports a WordprocessingML chunk's styles that
// the document does not define, and leaves the document's definition of
// a style both define (see chunkStyles).
func TestAltChunk_OwnStyles(t *testing.T) {
	t.Parallel()
	heading := func(size string) string {
		return `<w:style w:type="paragraph" w:styleId="Heading1"><w:name w:val="heading 1"/><w:rPr><w:sz w:val="` + size + `"/></w:rPr></w:style>`
	}
	para := func(style, text string) string {
		return `<w:p><w:pPr><w:pStyle w:val="` + style + `"/></w:pPr><w:r><w:t>` + text + `</w:t></w:r></w:p>`
	}
	inner := pkgFiles(para("Heading1", "Shared")+para("ChunkOnly", "Own"), map[string]string{
		"word/styles.xml": stylesPart(heading("40") + `<w:style w:type="paragraph" w:styleId="ChunkOnly"><w:name w:val="Chunk only"/><w:rPr><w:i/><w:sz w:val="32"/></w:rPr></w:style>`),
	})
	files := pkgFiles(`<w:altChunk r:id="rIdD"/>`, map[string]string{"word/styles.xml": stylesPart(heading("28")), "word/chunk.docx": string(zipFiles(t, inner))})
	files["word/_rels/document.xml.rels"] = strings.Replace(files["word/_rels/document.xml.rels"], `</Relationships>`,
		`<Relationship Id="rIdD" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/aFChunk" Target="chunk.docx"/></Relationships>`, 1)
	pkg, err := ooxml.Open(t.Context(), zipFiles(t, files))
	if err != nil {
		t.Fatal(err)
	}
	d, err := load(context.Background(), pkg, testFonts(t), office.Options{})
	if err != nil {
		t.Fatal(err)
	}
	root := &layout.Node{Kind: layout.Element, Style: d.blockStyle()}
	for _, s := range d.body(d.root) {
		root.Children = append(root.Children, d.sectionNode(s, nil))
	}
	if st := runWith(t, root, "Shared").Style; st.FontSize != 14 {
		t.Errorf("shared style at %v points, want the document's 14", st.FontSize)
	}
	if st := runWith(t, root, "Own").Style; st.FontSize != 16 || st.FontStyle != css.FontItalic {
		t.Errorf("chunk's own style at %v points, style %v; want 16, italic", st.FontSize, st.FontStyle)
	}
}

// TestAltChunk_HeadingStylesFoundOnce finds the styles an HTML chunk's
// headings take, the least id named "heading n" of the paragraph type,
// in one pass over a document's styles however many headings ask.
func TestAltChunk_HeadingStylesFoundOnce(t *testing.T) {
	t.Parallel()
	s := &styleSheet{byID: map[string]*style{
		"H2b":  {id: "H2b", typ: "paragraph", name: "Heading 2"},
		"H2a":  {id: "H2a", typ: "paragraph", name: "heading 2"},
		"C2":   {id: "C2", typ: "character", name: "heading 2"},
		"H7":   {id: "H7", typ: "paragraph", name: "heading 7"},
		"H10":  {id: "H10", typ: "paragraph", name: "heading 10"},
		"Head": {id: "Head", typ: "paragraph", name: "headings 1"},
	}}
	for i := range 500_000 {
		id := "S" + strconv.Itoa(i)
		s.byID[id] = &style{id: id, typ: "paragraph", name: id}
	}
	start := time.Now()
	for range 20_000 {
		if got := s.headingStyle(2); got != "H2a" {
			t.Fatalf("heading 2 takes %q, want H2a", got)
		}
	}
	if d := time.Since(start); d > testlimit.Duration(3*time.Second) {
		t.Errorf("20,000 headings found their style in %v", d)
	}
	for _, n := range []int{0, 1, 7, 10} {
		if got := s.headingStyle(n); got != "" {
			t.Errorf("heading %d takes %q, want none", n, got)
		}
	}
}

// htmlChunk builds a document whose body is the paragraph "Before.",
// the HTML chunk html and the paragraph "After.", with the parts extra.
func htmlChunk(t testing.TB, html string, extra map[string]string) *built {
	t.Helper()
	files := map[string]string{"word/chunk.htm": html}
	maps.Copy(files, extra)
	body := `<w:p><w:r><w:t>Before.</w:t></w:r></w:p><w:altChunk r:id="rIdH"/><w:p><w:r><w:t>After.</w:t></w:r></w:p>`
	all := pkgFiles(body, files)
	all["word/_rels/document.xml.rels"] = strings.Replace(all["word/_rels/document.xml.rels"], `</Relationships>`,
		`<Relationship Id="rIdH" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/aFChunk" Target="chunk.htm"/></Relationships>`, 1)
	pkg, err := ooxml.Open(t.Context(), zipFiles(t, all))
	if err != nil {
		t.Fatal(err)
	}
	d, err := load(context.Background(), pkg, testFonts(t), office.Options{})
	if err != nil {
		t.Fatal(err)
	}
	b := &built{d: d, secs: d.body(d.root)}
	b.root = &layout.Node{Kind: layout.Element, Style: d.blockStyle()}
	for _, s := range b.secs {
		b.root.Children = append(b.root.Children, d.sectionNode(s, nil))
	}
	return b
}

// TestAltChunk_KeepsNoBreakSpaces checks that an HTML chunk collapses
// ASCII white space alone (HTML Standard, 2.3.4.2): its no-break spaces
// are text, and a paragraph of them prints.
func TestAltChunk_KeepsNoBreakSpaces(t *testing.T) {
	t.Parallel()
	b := htmlChunk(t, "<p>a&nbsp;&nbsp;b</p><p>&nbsp;</p><p>c</p>", nil)
	got := textOf(b.root)
	if !strings.Contains(got, "a  b") {
		t.Errorf("text %q lacks the no-break spaces between a and b", got)
	}
	if !strings.Contains(got, "b c") {
		t.Errorf("text %q lacks the paragraph of a no-break space", got)
	}
}

// TestAltChunk_DropsEmptyBlocks checks that an element of an HTML chunk
// that holds no text makes no paragraph: an empty p, and the one an HTML
// parser makes of a stray end tag.
func TestAltChunk_DropsEmptyBlocks(t *testing.T) {
	t.Parallel()
	b := htmlChunk(t, "<h2>A</h2><p></p><p> </p></p><h2>B</h2>", nil)
	var got []string
	for _, p := range find(b.root, func(n *layout.Node) bool { return n.Role == "P" || n.Role == "H1" || n.Role == "H2" }) {
		got = append(got, textOf(p))
	}
	if want := "Before.|A|B|After."; strings.Join(got, "|") != want {
		t.Errorf("paragraphs %q, want %q: the empty ones dropped", got, want)
	}
}

// TestAltChunk_StyleSheets checks that the style elements and style
// attributes of an HTML chunk style its text as Word imports it: the
// family, size, weight, style and colour text inherits, a span's
// background as shading, a link's own colour; text the author does not
// style keeps Word's import (Times New Roman 12 for a p).
func TestAltChunk_StyleSheets(t *testing.T) {
	t.Parallel()
	html := `<html><head><style>body{font-family:sans-serif,Arial;font-size:9pt;color:#333}` +
		`.ed{font-family:georgia,serif;font-size:11pt} h1{font-family:Arial;font-size:15pt} h5{font-weight:normal;font-size:13pt}` +
		`.mark{background-color:rgb(211,211,211)} a{color:#0782C1}</style></head>` +
		`<body class="ed"><h1>Head</h1><p>para <span class="mark">grey</span> <a href="u">link</a></p>` +
		`<h5><em>small</em></h5><p style="font-style:italic">slanted</p></body></html>`
	b := htmlChunk(t, html, nil)
	grey := css.Color{R: 0x33 / 255.0, G: 0x33 / 255.0, B: 0x33 / 255.0, A: 1}
	for _, tc := range []struct {
		text   string
		family string
		size   float64
		bold   bool
		italic bool
		color  css.Color
	}{
		{"Head", "Arial", 15, true, false, grey},
		{"para", "georgia", 11, false, false, grey},
		{"link", "georgia", 11, false, false, css.Color{R: 0x07 / 255.0, G: 0x82 / 255.0, B: 0xC1 / 255.0, A: 1}},
		{"small", "georgia", 13, false, true, grey},
		{"slanted", "georgia", 11, false, true, grey},
	} {
		st := runWith(t, b.root, tc.text).Style
		if len(st.FontFamilies) == 0 || !strings.EqualFold(st.FontFamilies[0], tc.family) || st.FontSize != tc.size ||
			(st.FontWeight >= 600) != tc.bold || (st.FontStyle != css.FontNormal) != tc.italic || st.Color != tc.color {
			t.Errorf("%s: %v %v weight %d style %d colour %v, want %s %v bold %v italic %v %v", tc.text, st.FontFamilies, st.FontSize, st.FontWeight, st.FontStyle, st.Color, tc.family, tc.size, tc.bold, tc.italic, tc.color)
		}
	}
	if st := runWith(t, b.root, "grey").Style; st.BackgroundColor != (css.Color{R: 211 / 255.0, G: 211 / 255.0, B: 211 / 255.0, A: 1}) {
		t.Errorf("grey: background %v, want the span's rgb(211, 211, 211)", st.BackgroundColor)
	}
	if st := runWith(t, b.root, "Before.").Style; st.FontSize == 11 || st.Color == grey {
		t.Errorf("the document's own paragraph takes the chunk's styling: %v %v", st.FontSize, st.Color)
	}
}

// TestWordFamily locks the face Word sets for a CSS family list.
func TestWordFamily(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"georgia,serif":             "georgia",
		"sans-serif,Arial,Verdana":  "Arial",
		"serif":                     "Times New Roman",
		"sans-serif":                "Arial",
		"monospace,serif":           "Courier New",
		"cursive":                   "",
		`"Trebuchet MS",sans-serif`: "Trebuchet MS",
	} {
		if got := wordFamily(strings.Split(in, ",")); got != want {
			t.Errorf("wordFamily(%s) = %q, want %q", in, got, want)
		}
	}
}

// TestAltChunk_Margins checks that the margins of an HTML chunk's blocks
// space and indent its paragraphs as Word imports them: adjoining
// margins collapse (CSS 2.1, 8.3.1), a container's top margin with its
// first paragraph's, and the side margins of the body indent every
// paragraph; a p without margins of the author's keeps Word's 14 points.
// The layout collapses a paragraph's space before with the space after
// the one before it, so each keeps its own.
func TestAltChunk_Margins(t *testing.T) {
	t.Parallel()
	html := `<html><head><style>body{margin:20px} p{margin:8px 0} h1{margin:10px 0}</style></head>` +
		`<body><h1>H</h1><p>one</p><p>two</p><p></p><div style="margin-top:30px"><p>three</p></div></body></html>`
	b := htmlChunk(t, html, nil)
	want := map[string][4]float64{ // before, after, left, right
		"H":     {15, 7.5, 15, 15},
		"one":   {6, 6, 15, 15},
		"two":   {6, 6, 15, 15},
		"three": {22.5, 15, 15, 15}, // the body's bottom margin collapses into it
	}
	for _, p := range append(role(b.root, "H1"), role(b.root, "P")...) {
		w, ok := want[textOf(p)]
		if !ok {
			continue
		}
		delete(want, textOf(p))
		m := p.Style.Margin
		if got := [4]float64{m[css.Top].Value, m[css.Bottom].Value, m[css.Left].Value, m[css.Right].Value}; got != w {
			t.Errorf("%s: before, after, left, right %v, want %v", textOf(p), got, w)
		}
	}
	if len(want) > 0 {
		t.Errorf("paragraphs %v missing", want)
	}
	b = htmlChunk(t, "<p>one</p><p>two</p>", nil)
	for _, p := range role(b.root, "P") {
		if textOf(p) == "two" && p.Style.Margin[css.Top].Value != 14 {
			t.Errorf("two: before %v, want 14, collapsed by the layout with the 14 after one", p.Style.Margin[css.Top].Value)
		}
		if textOf(p) == "one" && (p.Style.Margin[css.Top].Value != 14 || p.Style.Margin[css.Bottom].Value != 14) {
			t.Errorf("one: before %v after %v, want Word's 14 and 14", p.Style.Margin[css.Top].Value, p.Style.Margin[css.Bottom].Value)
		}
	}
	b = htmlChunk(t, `<html><head><style>h2{margin:4px 0} p{margin:8px 0}</style></head><body><h2>h</h2><p>below</p></body></html>`, nil)
	for _, p := range role(b.root, "P") {
		if textOf(p) == "below" && p.Style.Margin[css.Top].Value != 6 {
			t.Errorf("below: before %v, want 6, the larger of the h2's 3 after and its own 6", p.Style.Margin[css.Top].Value)
		}
	}
}

// TestAltChunk_InheritedParagraphProperties checks that the line
// height, alignment and first-line indent of an HTML chunk's elements set
// its paragraphs: a length a least line height, as Word imports it.
func TestAltChunk_InheritedParagraphProperties(t *testing.T) {
	t.Parallel()
	html := `<html><head><style>h1{line-height:16pt} .r{text-align:right} .j{text-align:justify;text-indent:12pt} div{line-height:2}</style></head>` +
		`<body><h1>H</h1><p class="r">right</p><p class="j">just</p><div>loose</div><p>plain</p></body></html>`
	b := htmlChunk(t, html, nil)
	var plain *layout.Node
	for _, p := range role(b.root, "P") {
		switch textOf(p) {
		case "H":
			if p.Style.MinLineHeight != 16 {
				t.Errorf("H: least line height %v, want 16 points", p.Style.MinLineHeight)
			}
		case "right":
			if p.Style.TextAlign != css.AlignEnd && p.Style.TextAlign != css.AlignRight {
				t.Errorf("right: alignment %v", p.Style.TextAlign)
			}
		case "just":
			if p.Style.TextAlign != css.AlignJustify || p.Style.TextIndent.Value != 12 {
				t.Errorf("just: alignment %v indent %v, want justified, 12", p.Style.TextAlign, p.Style.TextIndent)
			}
		case "loose":
			if p.Style.LineHeight != (css.Dimension{Kind: css.Number, Value: 2}) {
				t.Errorf("loose: line height %v, want double", p.Style.LineHeight)
			}
		case "plain":
			plain = p
		}
	}
	if plain == nil || plain.Style.TextAlign == css.AlignJustify || plain.Style.TextIndent.Value != 0 {
		t.Errorf("plain takes another paragraph's properties")
	}
}

// chunkXML returns the WordprocessingML Word's import makes of the HTML
// chunk html, serialized with its namespace prefixes dropped.
func chunkXML(t testing.TB, html string) string {
	t.Helper()
	b := htmlChunk(t, "<p>x</p>", nil)
	body := b.d.htmlChunk([]byte(html))
	if body == nil {
		t.Fatal("no body")
	}
	var sb strings.Builder
	var write func(e *ooxml.Element)
	write = func(e *ooxml.Element) {
		sb.WriteString("<" + e.Local)
		for _, a := range e.Attrs {
			sb.WriteString(" " + a.Name.Local + `="` + a.Value + `"`)
		}
		sb.WriteString(">")
		sb.WriteString(e.Text)
		for _, k := range e.Children {
			write(k)
		}
		sb.WriteString("</" + e.Local + ">")
	}
	write(body)
	return sb.String()
}

// TestAltChunk_Tables checks that an HTML chunk's table takes its width,
// borders, cell spacing, cell widths, heights, padding, spans and
// vertical alignment from its styling and attributes as Word imports it.
func TestAltChunk_Tables(t *testing.T) {
	t.Parallel()
	got := chunkXML(t, `<table border="1" cellpadding="0" cellspacing="0" style="width:647px"><tr><td style="height:73px;width:95px">a</td><td colspan="2">b</td></tr></table>`+
		`<style>td.s{border:1px solid #888;padding:4px}</style><table><tr><td class="s">c</td></tr></table>`)
	for _, want := range []string{
		`<tblW w="9705" type="dxa">`,
		`<tblBorders><top val="outset" sz="6" space="0" color="auto">`,
		`<trPr><trHeight val="1095" hRule="atLeast">`,
		`<tcPr><tcW w="1425" type="dxa"></tcW><tcBorders><top val="inset" sz="6" space="0" color="auto">`,
		`<tcMar><top w="0" type="dxa"></top><left w="0" type="dxa"></left><bottom w="0" type="dxa"></bottom><right w="0" type="dxa"></right></tcMar><vAlign val="center">`,
		`<gridSpan val="2">`,
		`<tblCellSpacing w="15" type="dxa">`,
		`<tcBorders><top val="single" sz="6" space="0" color="888888">`,
		`<tcMar><top w="60" type="dxa">`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("chunk %s lacks %s", got, want)
		}
	}
	if !strings.Contains(got, `<tblCellSpacing w="1" type="dxa">`) {
		t.Errorf("chunk %s: want the table of cellspacing 0 to keep its cells apart by a twip", got)
	}
	if got := chunkXML(t, `<table style="border-collapse:collapse" border="1"><tr><td>a</td></tr></table>`); strings.Contains(got, "<tblCellSpacing") {
		t.Errorf("chunk %s: a table of collapsed borders spaces its cells", got)
	}
}

// TestAltChunk_LinkKeepsWordsBlue checks that a link the author does not
// colour keeps Word's blue, not the user agent's.
func TestAltChunk_LinkKeepsWordsBlue(t *testing.T) {
	t.Parallel()
	b := htmlChunk(t, `<p>a <a href="u">link</a></p>`, nil)
	if c := runWith(t, b.root, "link").Style.Color; c != (css.Color{B: 1, A: 1}) {
		t.Errorf("link colour %v, want Word's 0000FF", c)
	}
}

// TestAltChunk_EndsTableWithParagraph checks that a chunk ending with a
// table leaves an empty paragraph after it, and one ending with a
// paragraph none.
func TestAltChunk_EndsTableWithParagraph(t *testing.T) {
	t.Parallel()
	count := func(html string) int {
		b := htmlChunk(t, html, nil)
		return len(role(b.root, "P"))
	}
	if got, base := count(`<table><tr><td>a</td></tr></table>`), count(`<table><tr><td>a</td></tr></table><p>b</p>`); got != base {
		t.Errorf("chunk ending with a table: %d paragraphs, want %d (an empty one in place of b)", got, base)
	}
	if got := count(`<p>b</p>`); got != 3 {
		t.Errorf("chunk ending with a paragraph: %d paragraphs, want 3", got)
	}
}

// TestAltChunk_ListSpacing checks that a list's items are single spaced
// and not spaced apart, the list 14 points from the blocks around it,
// below a list nested in its last item too.
func TestAltChunk_ListSpacing(t *testing.T) {
	t.Parallel()
	b := htmlChunk(t, `<ul><li>one</li><li>two</li><li>three</li></ul>`, nil)
	want := map[string][2]float64{"one": {14, 0}, "two": {0, 0}, "three": {0, 14}}
	for _, p := range role(b.root, "P") {
		text := strings.TrimSpace(strings.TrimLeft(textOf(p), "•\t "))
		w, ok := want[text]
		if !ok {
			continue
		}
		delete(want, text)
		if got := [2]float64{p.Style.Margin[css.Top].Value, p.Style.Margin[css.Bottom].Value}; got != w {
			t.Errorf("%s: before, after %v, want %v", text, got, w)
		}
		if p.Style.LineHeight != (css.Dimension{Kind: css.Number, Value: 1}) && p.Style.LineHeight.Kind != css.Normal {
			t.Errorf("%s: line height %v, want single", text, p.Style.LineHeight)
		}
	}
	if len(want) > 0 {
		t.Errorf("items %v missing", want)
	}
	// The last item's 14 points go after the list nested in it.
	b = htmlChunk(t, `<ul><li>item<ul><li>inner</li></ul></li></ul>`, nil)
	want = map[string][2]float64{"item": {14, 0}, "inner": {0, 14}}
	for _, p := range role(b.root, "P") {
		text := strings.TrimSpace(strings.TrimLeft(textOf(p), "•o\t "))
		if w, ok := want[text]; ok {
			delete(want, text)
			if got := [2]float64{p.Style.Margin[css.Top].Value, p.Style.Margin[css.Bottom].Value}; got != w {
				t.Errorf("nested %s: before, after %v, want %v", text, got, w)
			}
		}
	}
	if len(want) > 0 {
		t.Errorf("nested items %v missing", want)
	}
}

// TestAltChunk_TableAfterList checks that the first cell of a table that
// follows a list keeps no space after in its first paragraph, its other
// cells and a table after a p keeping Normal's.
func TestAltChunk_TableAfterList(t *testing.T) {
	t.Parallel()
	normal := map[string]string{"word/styles.xml": strings.Replace(stylesPart(""), `<w:style w:type="paragraph" w:default="1" w:styleId="Normal"><w:name w:val="Normal"/></w:style>`,
		`<w:style w:type="paragraph" w:default="1" w:styleId="Normal"><w:name w:val="Normal"/><w:pPr><w:spacing w:after="160"/></w:pPr></w:style>`, 1)}
	b := htmlChunk(t, `<ul><li>item</li></ul><table><tr><td>a</td><td>b</td></tr><tr><td>c</td></tr></table>`+
		`<p>p</p><table><tr><td>m</td><td>n</td></tr></table>`, normal)
	want := map[string]float64{"a": 0, "b": 8, "c": 8, "m": 8, "n": 8}
	for _, p := range role(b.root, "P") {
		if w, ok := want[textOf(p)]; ok {
			delete(want, textOf(p))
			if got := p.Style.Margin[css.Bottom].Value; got != w {
				t.Errorf("%s: after %v, want %v", textOf(p), got, w)
			}
		}
	}
	if len(want) > 0 {
		t.Errorf("cells %v missing", want)
	}
}

// TestAltChunk_WebHeadings checks that the h1 to h4 of a chunk in a
// document with no heading style print in Times New Roman bold of 24, 18,
// 13.5 and 12 points, single spaced, and a lower heading keeps its size
// by level.
func TestAltChunk_WebHeadings(t *testing.T) {
	t.Parallel()
	b := htmlChunk(t, "<h1>One</h1><h2>Two</h2><h3>Three</h3><h4>Four</h4><h5>Five</h5><p>end</p>", nil)
	for _, tc := range []struct {
		text  string
		times bool
		size  float64
	}{{"One", true, 24}, {"Two", true, 18}, {"Three", true, 13.5}, {"Four", true, 12}, {"Five", false, 10}} {
		st := runWith(t, b.root, tc.text).Style
		times := len(st.FontFamilies) > 0 && st.FontFamilies[0] == "Times New Roman"
		if times != tc.times || st.FontSize != tc.size || st.FontWeight < 700 {
			t.Errorf("%s: %v %v points, weight %v; want Times New Roman %v, %v points, bold", tc.text, st.FontFamilies, st.FontSize, st.FontWeight, tc.times, tc.size)
		}
		for _, p := range find(b.root, func(x *layout.Node) bool { return len(x.Role) == 2 && x.Role[0] == 'H' && textOf(x) == tc.text }) {
			if single := p.Style.LineHeight.Kind == css.Normal || p.Style.LineHeight == (css.Dimension{Kind: css.Number, Value: 1}); single != tc.times {
				t.Errorf("%s: line height %v, single %v", tc.text, p.Style.LineHeight, tc.times)
			}
		}
	}
}

// TestAltChunk_HostHeadingMargins checks that a heading the document's own
// heading style styles keeps that style's spacing, its own margin rules
// left out.
func TestAltChunk_HostHeadingMargins(t *testing.T) {
	t.Parallel()
	styles := map[string]string{"word/styles.xml": stylesPart(`<w:style w:type="paragraph" w:styleId="Heading1"><w:name w:val="heading 1"/>` +
		`<w:pPr><w:spacing w:before="240" w:after="0"/><w:outlineLvl w:val="0"/></w:pPr></w:style>`)}
	b := htmlChunk(t, `<html><head><style>h1{margin:6px 0}</style></head><body><h1>Head</h1><p>after</p></body></html>`, styles)
	for _, p := range role(b.root, "H1") {
		if got := [2]float64{p.Style.Margin[css.Top].Value, p.Style.Margin[css.Bottom].Value}; got != [2]float64{12, 0} {
			t.Errorf("Head: before, after %v, want the style's [12 0]", got)
		}
	}
}

// TestAltChunk_NamesItsOwnDocument checks that a chunk whose part is the
// document that imports it is left out with a warning, not imported
// again and again.
func TestAltChunk_NamesItsOwnDocument(t *testing.T) {
	t.Parallel()
	files := pkgFiles(`<w:p><w:r><w:t>once</w:t></w:r></w:p><w:altChunk r:id="rIdS"/>`, nil)
	files["word/_rels/document.xml.rels"] = strings.Replace(files["word/_rels/document.xml.rels"], `</Relationships>`,
		`<Relationship Id="rIdS" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/aFChunk" Target="document.xml"/></Relationships>`, 1)
	pkg, err := ooxml.Open(t.Context(), zipFiles(t, files))
	if err != nil {
		t.Fatal(err)
	}
	d, err := load(context.Background(), pkg, testFonts(t), office.Options{})
	if err != nil {
		t.Fatal(err)
	}
	root := &layout.Node{Kind: layout.Element, Style: d.blockStyle()}
	for _, s := range d.body(d.root) {
		root.Children = append(root.Children, d.sectionNode(s, nil))
	}
	if n := strings.Count(textOf(root), "once"); n != 1 {
		t.Errorf("document printed %d times, want once", n)
	}
	if len(d.warnings) == 0 {
		t.Errorf("no warning of the chunk left out")
	}
}

// TestAltChunk_TablesRestartFromTypeRules checks that a table's text
// takes the type rules of the elements around the table, not their
// class rules or style attributes, and the paragraphs outside it both.
func TestAltChunk_TablesRestartFromTypeRules(t *testing.T) {
	t.Parallel()
	html := `<html><head><style>body{font-family:Georgia;font-size:11pt;color:#333} .k{font-family:'Courier New';font-size:14pt}</style></head>` +
		`<body class="k"><p>outside</p><div style="font-size:20pt"><table><tr><td>inside</td><td style="font-size:8pt">own</td></tr></table></div></body></html>`
	b := htmlChunk(t, html, nil)
	for _, c := range []struct {
		text   string
		family string
		size   float64
	}{{"outside", "Courier New", 14}, {"inside", "Georgia", 11}, {"own", "Georgia", 8}} {
		st := runWith(t, b.root, c.text).Style
		if len(st.FontFamilies) == 0 || st.FontFamilies[0] != c.family || st.FontSize != c.size {
			t.Errorf("%s: %v %v, want %s %v", c.text, st.FontFamilies, st.FontSize, c.family, c.size)
		}
	}
}

// TestAltChunk_HeadingStyleKeepsItsOwn checks that in a heading of a level
// the document's own heading style styles, the values the heading's own
// rules set are left to the style and those it inherits stand; without
// such a style, the heading's rules stand.
func TestAltChunk_HeadingStyleKeepsItsOwn(t *testing.T) {
	t.Parallel()
	html := `<html><head><style>body{color:#333333;font-size:9pt} h1{font-size:15pt;font-style:italic} h2{font-size:13pt}</style></head>` +
		`<body><h1>One <span style="font-size:20pt">big</span></h1><h2>Two</h2></body></html>`
	styles := stylesPart(`<w:style w:type="paragraph" w:styleId="Heading1"><w:name w:val="heading 1"/><w:rPr><w:sz w:val="32"/><w:color w:val="2F5496"/></w:rPr></w:style>`)
	b := htmlChunk(t, html, map[string]string{"word/styles.xml": styles})
	gray := css.Color{R: 0x33 / 255.0, G: 0x33 / 255.0, B: 0x33 / 255.0, A: 1}
	for _, c := range []struct {
		text   string
		size   float64
		italic bool
	}{{"One", 16, false}, {"big", 20, false}, {"Two", 13, false}} {
		st := runWith(t, b.root, c.text).Style
		if st.FontSize != c.size || (st.FontStyle != css.FontNormal) != c.italic || st.Color != gray {
			t.Errorf("%s: %v points, style %v, colour %v; want %v points, italic %v, the body's #333", c.text, st.FontSize, st.FontStyle, st.Color, c.size, c.italic)
		}
	}
}

// TestAltChunk_PlainText checks that a plain text chunk becomes a
// paragraph a line, its tabs tabs, its bytes read as UTF-8, UTF-16 after
// a byte order mark or Windows-1252, with a warning that the import is
// approximate.
func TestAltChunk_PlainText(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, data, want string
	}{
		{"utf-8", "one\r\ntwo\tthree\r\n\r\nfour\n", "Before.|one|two\tthree||four|After."},
		{"windows-1252", "caf\xe9\rend", "Before.|café|end|After."},
		{"utf-16", "\xff\xfeh\x00i\x00\n\x00o\x00k\x00", "Before.|hi|ok|After."},
	} {
		files := pkgFiles(`<w:p><w:r><w:t>Before.</w:t></w:r></w:p><w:altChunk r:id="rIdT"/><w:p><w:r><w:t>After.</w:t></w:r></w:p>`, map[string]string{"word/chunk.txt": c.data})
		files["word/_rels/document.xml.rels"] = strings.Replace(files["word/_rels/document.xml.rels"], `</Relationships>`,
			`<Relationship Id="rIdT" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/aFChunk" Target="chunk.txt"/></Relationships>`, 1)
		pkg, err := ooxml.Open(t.Context(), zipFiles(t, files))
		if err != nil {
			t.Fatal(err)
		}
		d, err := load(context.Background(), pkg, testFonts(t), office.Options{})
		if err != nil {
			t.Fatal(err)
		}
		root := &layout.Node{Kind: layout.Element, Style: d.blockStyle()}
		for _, s := range d.body(d.root) {
			root.Children = append(root.Children, d.sectionNode(s, nil))
		}
		var got []string
		for _, p := range role(root, "P") {
			got = append(got, textOf(p))
		}
		if strings.Join(got, "|") != c.want {
			t.Errorf("%s: paragraphs %q, want %q", c.name, got, c.want)
		}
		warned := false
		for _, w := range d.warnings {
			warned = warned || strings.Contains(w.Message, "plain text chunk")
		}
		if !warned {
			t.Errorf("%s: no warning that the import is approximate", c.name)
		}
	}
}

// TestAltChunk_Bullets checks that a list's bullets follow its
// list-style-type, a list in a list taking a 10-point Courier New "o".
func TestAltChunk_Bullets(t *testing.T) {
	t.Parallel()
	b := htmlChunk(t, `<ul><li>one<ul><li>inner<ul><li>deep</li></ul></li></ul></li></ul><ul style="list-style-type:square"><li>sq</li></ul>`, nil)
	for _, c := range []struct{ text, mark, family string }{
		{"one", "•", ""}, {"inner", "o", "Courier New"}, {"deep", "▪", ""}, {"sq", "▪", ""},
	} {
		var item *layout.Node
		for _, p := range role(b.root, "P") {
			if strings.HasSuffix(textOf(p), c.text) {
				item = p
			}
		}
		if item == nil {
			t.Fatalf("no item %s", c.text)
		}
		mark := runWith(t, item, c.mark)
		if !strings.HasPrefix(textOf(item), c.mark) || mark.Style.FontSize != 10 {
			t.Errorf("%s: item %q, mark at %v points, want %q at 10", c.text, textOf(item), mark.Style.FontSize, c.mark)
		}
		if c.family != "" && (len(mark.Style.FontFamilies) == 0 || mark.Style.FontFamilies[0] != c.family) {
			t.Errorf("%s: mark in %v, want %s", c.text, mark.Style.FontFamilies, c.family)
		}
	}
}

func TestAltChunk_DataPictures(t *testing.T) {
	t.Parallel()
	url := func(mime, data string) string {
		return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString([]byte(data))
	}
	wide := url("image/png", pngData(t, 64, 32))
	html := `<p>A <img src="` + wide + `">B` +
		`<img width="48" height="48" src="` + wide + `">` +
		`<img style="width:96px" src="` + wide + `">` +
		`<img width="96px" src="` + wide + `">` +
		`<img height="16" src="` + wide + `">` +
		`<img src="https://example.invalid/remote.png" width="48" height="48">` +
		`<img src="data:image/png;base64,AAAA">` +
		`<img src="` + url("image/gif", pngData(t, 2, 2)) + `">` +
		`<img src="data:image/png,raw">` +
		`</p>`
	b := htmlChunk(t, html, nil)
	pics := find(b.root, func(n *layout.Node) bool { return n.Kind == layout.Replaced && n.Picture != nil })
	var got []string
	for _, p := range pics {
		got = append(got, fmt.Sprintf("%vx%v", p.Style.Width.Value, p.Style.Height.Value))
	}
	// 96 pixels to the inch: 64 by 32 pixels are 48 by 24 points; the
	// remote picture of 48 by 48 pixels is Word's placeholder box.
	if want := "48x24 36x36 48x24 72x36 24x12 36x36"; strings.Join(got, " ") != want {
		t.Errorf("pictures %v, want %v", got, want)
	}
	if len(pics) > 1 && pics[0].Picture != pics[1].Picture {
		t.Error("one data: URL decoded twice")
	}
	if got := textOf(role(b.root, "P")[1]); !strings.HasPrefix(got, "A B") {
		t.Errorf("text around the pictures %q, want the space before the first kept", got)
	}
	if len(b.d.warnings) != 4 {
		t.Errorf("warnings %+v, want the remote, malformed, mislabelled and unencoded pictures", b.d.warnings)
	}
}

func TestAltChunk_DataPicturesCount(t *testing.T) {
	t.Parallel()
	var html strings.Builder
	html.WriteString("<p>")
	for i := range limits.MaxConvertPictures + 10 {
		fmt.Fprintf(&html, `<img src="data:image/gif;base64,%s">`, base64.StdEncoding.EncodeToString([]byte(gifData(i))))
	}
	html.WriteString("</p>")
	b := htmlChunk(t, html.String(), nil)
	if n := len(b.d.pictures); n != limits.MaxConvertPictures {
		t.Errorf("%d pictures decoded, want %d", n, limits.MaxConvertPictures)
	}
	if len(b.d.warnings) == 0 || b.d.warnings[len(b.d.warnings)-1].Code != warn.LimitReached {
		t.Errorf("no warning past the cap: %+v", b.d.warnings)
	}
}

// gifData returns a 1 by 1 GIF that differs for each i.
func gifData(i int) string {
	var buf bytes.Buffer
	img := image.NewPaletted(image.Rect(0, 0, 1, 1), color.Palette{color.Gray{Y: uint8(i)}, color.Gray{Y: uint8(i >> 8)}})
	if err := gif.Encode(&buf, img, nil); err != nil {
		panic(err)
	}
	return buf.String()
}

func TestAltChunk_ParagraphsSingleSpaced(t *testing.T) {
	t.Parallel()
	got := chunkXML(t, `<p>a</p><p style="line-height:2">b</p>`)
	for _, want := range []string{`line="240" lineRule="auto"`, `line="480" lineRule="auto"`} {
		if !strings.Contains(got, want) {
			t.Errorf("no %s in %s", want, got)
		}
	}
}

func TestAltChunk_FirstInFlowNoSpaceBefore(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, body string
		want       float64
	}{
		{"first in the body", `<w:altChunk r:id="rIdH"/><w:p><w:r><w:t>After.</w:t></w:r></w:p>`, 0},
		{"after a paragraph", `<w:p><w:pPr><w:spacing w:after="0"/></w:pPr><w:r><w:t>Before.</w:t></w:r></w:p><w:altChunk r:id="rIdH"/>`, 14},
	} {
		files := pkgFiles(c.body, map[string]string{"word/chunk.htm": `<p>first</p><p style="margin-top:20pt">second</p>`})
		files["word/_rels/document.xml.rels"] = strings.Replace(files["word/_rels/document.xml.rels"], `</Relationships>`,
			`<Relationship Id="rIdH" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/aFChunk" Target="chunk.htm"/></Relationships>`, 1)
		pkg, err := ooxml.Open(t.Context(), zipFiles(t, files))
		if err != nil {
			t.Fatal(err)
		}
		d, err := load(context.Background(), pkg, testFonts(t), office.Options{})
		if err != nil {
			t.Fatal(err)
		}
		root := &layout.Node{Kind: layout.Element, Style: d.blockStyle()}
		for _, s := range d.body(d.root) {
			root.Children = append(root.Children, d.sectionNode(s, nil))
		}
		var first, second *layout.Node
		for _, p := range role(root, "P") {
			switch textOf(p) {
			case "first":
				first = p
			case "second":
				second = p
			}
		}
		if first == nil || second == nil {
			t.Fatalf("%s: chunk paragraphs missing", c.name)
		}
		if got := first.Style.Margin[css.Top].Value; got != c.want {
			t.Errorf("%s: first p %v points before, want %v", c.name, got, c.want)
		}
		if second.Style.Margin[css.Top].Value == 0 {
			t.Errorf("%s: the second p lost the space its author sets before it", c.name)
		}
	}
}

func TestAltChunk_BodyMarginAfterLastParagraph(t *testing.T) {
	t.Parallel()
	b := htmlChunk(t, `<style>body{margin:20px}</style><p>first</p><p>last</p>`, nil)
	var last *layout.Node
	for _, p := range role(b.root, "P") {
		if textOf(p) == "last" {
			last = p
		}
	}
	if last == nil {
		t.Fatal("no last paragraph")
	}
	if got := last.Style.Margin[css.Bottom].Value; got != 15 {
		t.Errorf("last p %v points after, want the body's 15", got)
	}
}

func TestAltChunk_HeadingsOutlined(t *testing.T) {
	t.Parallel()
	b := htmlChunk(t, `<h1>one</h1><h3>three</h3><h4>four</h4><p>text</p>`, nil)
	var got []string
	for _, h := range b.d.headings {
		got = append(got, fmt.Sprintf("%d %s", h.level, textOf(h.node)))
	}
	if want := "1 one|3 three|4 four"; strings.Join(got, "|") != want {
		t.Errorf("outlined headings %q, want %q", got, want)
	}
}

// htmlChunks builds a document holding the HTML chunks htmls in order,
// each after a paragraph of its own, with the extra parts files.
func htmlChunks(t testing.TB, extra map[string]string, htmls ...string) *built {
	t.Helper()
	files := maps.Clone(extra)
	if files == nil {
		files = map[string]string{}
	}
	body, rels := "", ""
	for i, html := range htmls {
		name := fmt.Sprintf("chunk%d.htm", i)
		files["word/"+name] = html
		body += fmt.Sprintf(`<w:p><w:r><w:t>Before %d.</w:t></w:r></w:p><w:altChunk r:id="rIdH%d"/>`, i, i)
		rels += fmt.Sprintf(`<Relationship Id="rIdH%d" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/aFChunk" Target="%s"/>`, i, name)
	}
	all := pkgFiles(body+`<w:p><w:r><w:t>After.</w:t></w:r></w:p>`, files)
	all["word/_rels/document.xml.rels"] = strings.Replace(all["word/_rels/document.xml.rels"], `</Relationships>`, rels+`</Relationships>`, 1)
	pkg, err := ooxml.Open(t.Context(), zipFiles(t, all))
	if err != nil {
		t.Fatal(err)
	}
	d, err := load(context.Background(), pkg, testFonts(t), office.Options{})
	if err != nil {
		t.Fatal(err)
	}
	b := &built{d: d, secs: d.body(d.root)}
	b.root = &layout.Node{Kind: layout.Element, Style: d.blockStyle()}
	for _, s := range b.secs {
		b.root.Children = append(b.root.Children, d.sectionNode(s, nil))
	}
	return b
}

// chunkPage returns an HTML chunk of the style sheet sheet and the body
// body.
func chunkPage(sheet, body string) string {
	return `<html><head><style>` + sheet + `</style></head><body>` + body + `</body></html>`
}

// checkChunkParas checks the space before and after and the text colour
// of the paragraphs and h2 headings of b by their text.
func checkChunkParas(t *testing.T, b *built, want map[string]chunkPara) {
	t.Helper()
	for _, p := range append(append(role(b.root, "P"), role(b.root, "H2")...), role(b.root, "H3")...) {
		w, ok := want[textOf(p)]
		if !ok {
			continue
		}
		delete(want, textOf(p))
		if got := [2]float64{p.Style.Margin[css.Top].Value, p.Style.Margin[css.Bottom].Value}; w.space != nil && got != *w.space {
			t.Errorf("%s: before, after %v, want %v", textOf(p), got, *w.space)
		}
		color := ""
		for _, r := range find(p, func(n *layout.Node) bool { return n.Kind == layout.Text }) {
			color = fmt.Sprint(r.Style.Color)
		}
		if want := fmt.Sprint(w.color); color != want {
			t.Errorf("%s: colour %s, want %s", textOf(p), color, want)
		}
	}
	if len(want) > 0 {
		t.Errorf("paragraphs %v missing", want)
	}
}

// chunkPara is what checkChunkParas checks of a paragraph: its space
// before and after, unchecked when nil, and its text colour.
type chunkPara struct {
	space *[2]float64
	color css.Color
}

// TestAltChunk_ImportedStyles checks that the rules of an HTML chunk
// that select p, a heading or a class alone style the elements of the
// later chunks, a heading rule only where its chunk holds such a heading,
// while its other rules stay with it; that a later chunk's own rules for
// a style an earlier chunk defined are left out; and that the first chunk
// defines the p style even with no p rule.
func TestAltChunk_ImportedStyles(t *testing.T) {
	t.Parallel()
	black, red, green, blue := css.Color{A: 1}, css.Color{R: 1, A: 1}, css.Color{G: 1, A: 1}, css.Color{B: 1, A: 1}
	six, fourteen := &[2]float64{6, 6}, &[2]float64{14, 14}
	b := htmlChunks(t, nil,
		chunkPage("p{margin:8px 0} .cls{color:#f00} #ident{color:#00f} h2{color:#0f0} h3{color:#0f0} li{color:#00f}", `<p>p8</p><p class="cls">first cls</p><h2>first h2</h2>`),
		chunkPage("", `<p>bare</p><p class="cls">bare cls</p><p id="ident">bare ident</p><h2>bare h2</h2><h3>bare h3</h3>`),
		chunkPage("p{margin:20px 0;color:#00f} .cls{color:#0f0} .new{color:#00f}", `<p>own</p><p class="cls">own cls</p><p class="new">own new</p>`),
		chunkPage("", `<p class="new">later new</p>`),
	)
	checkChunkParas(t, b, map[string]chunkPara{
		"p8":         {six, black},
		"bare":       {six, black},
		"bare cls":   {nil, red},
		"bare ident": {nil, black},
		"first h2":   {nil, green},
		"bare h2":    {nil, green},
		"bare h3":    {nil, black},
		"own":        {six, black},
		"own cls":    {nil, red},
		"own new":    {nil, blue},
		"later new":  {nil, blue},
	})
	b = htmlChunks(t, nil, chunkPage("", "<p>plain</p>"), chunkPage("p{margin:8px 0}", "<p>p8a</p><p>p8b</p>"))
	checkChunkParas(t, b, map[string]chunkPara{"plain": {fourteen, black}, "p8a": {fourteen, black}})
	b = htmlChunks(t, nil, chunkPage("body{color:#000} p{margin:8px 0} .cls{color:#f00}", `<p>body p8</p><p class="cls">body cls</p>`),
		chunkPage("p{margin:20px 0}", `<p>after body</p><p class="cls">after body cls</p>`))
	checkChunkParas(t, b, map[string]chunkPara{"body p8": {six, black}, "after body": {six, black}, "after body cls": {nil, red}})
}

// TestAltChunk_ClassParagraphLeavesCarriedP checks that a p of a later
// HTML chunk whose class names a style an earlier chunk defined takes
// Word's 14 points, not the p rule the earlier chunk hands on, while its
// class rule stands.
func TestAltChunk_ClassParagraphLeavesCarriedP(t *testing.T) {
	t.Parallel()
	black, red := css.Color{A: 1}, css.Color{R: 1, A: 1}
	six := &[2]float64{6, 6}
	b := htmlChunks(t, nil,
		chunkPage("p{margin:8px 0} .cls{color:#f00}", `<p>first</p><p class="cls">first cls</p>`),
		chunkPage("", `<p>plain a</p><p class="cls">class b</p><p>plain c</p>`),
	)
	checkChunkParas(t, b, map[string]chunkPara{
		"first cls": {six, red},
		"plain a":   {&[2]float64{6, 6}, black},
		"class b":   {&[2]float64{14, 14}, red},
		"plain c":   {six, black},
	})
}

// TestAltChunk_HeadingSpacing checks that a heading of an HTML chunk the
// document gives no style takes Word's automatic 14 points before and
// after, as a p does.
func TestAltChunk_HeadingSpacing(t *testing.T) {
	t.Parallel()
	b := htmlChunks(t, nil, chunkPage("", "<h2>opening h2</h2><p>after</p>"))
	checkChunkParas(t, b, map[string]chunkPara{
		"opening h2": {&[2]float64{14, 14}, css.Color{A: 1}},
		"after":      {&[2]float64{14, 14}, css.Color{A: 1}},
	})
}

// TestAltChunk_RulesWithoutElements checks that a chunk's p and class
// rules define no style where the chunk holds no p or no element of the
// class: a later chunk's own rules for them apply, and carry on.
func TestAltChunk_RulesWithoutElements(t *testing.T) {
	t.Parallel()
	black, blue := css.Color{A: 1}, css.Color{B: 1, A: 1}
	b := htmlChunks(t, nil,
		chunkPage("p{margin:30px 0;color:#000} .ghost{color:#f00}", `<div>div</div>`),
		chunkPage("p{color:#00f} .ghost{color:#00f} .ghost2{color:#f00}", `<p>two a</p><p>two b</p><p class="ghost">two ghost</p>`),
		chunkPage(".ghost2{color:#000}", `<p class="ghost2">three ghost2</p><p class="ghost">three ghost</p><p>three a</p>`),
	)
	fourteen := &[2]float64{14, 14}
	checkChunkParas(t, b, map[string]chunkPara{
		"two a":        {fourteen, blue},
		"two ghost":    {nil, blue},
		"three ghost2": {nil, black},
		"three ghost":  {nil, blue},
		"three a":      {fourteen, blue},
	})
}

// TestAltChunk_ContainerKeepsStyleSpacing checks that a container with no
// margins of the author's leaves its last paragraph the space after its
// style gives it.
func TestAltChunk_ContainerKeepsStyleSpacing(t *testing.T) {
	t.Parallel()
	normal := map[string]string{"word/styles.xml": strings.Replace(stylesPart(""), `<w:name w:val="Normal"/></w:style>`,
		`<w:name w:val="Normal"/><w:pPr><w:spacing w:after="160"/></w:pPr></w:style>`, 1)}
	b := htmlChunk(t, "<div>div text</div>", normal)
	for _, p := range role(b.root, "P") {
		if textOf(p) == "div text" && p.Style.Margin[css.Bottom].Value != 8 {
			t.Errorf("div text: after %v, want Normal's 8", p.Style.Margin[css.Bottom].Value)
		}
	}
}

// TestAltChunk_HostNormalWeb checks that the p of every HTML chunk take
// the document's own Normal (Web) style, the chunks' p rules left out.
func TestAltChunk_HostNormalWeb(t *testing.T) {
	t.Parallel()
	styles := `<w:styles ` + nsDecl + `><w:style w:type="paragraph" w:default="1" w:styleId="Normal"><w:name w:val="Normal"/></w:style>` +
		`<w:style w:type="paragraph" w:styleId="NormalWeb"><w:name w:val="Normal (Web)"/><w:basedOn w:val="Normal"/>` +
		`<w:pPr><w:spacing w:before="0" w:after="0"/></w:pPr><w:rPr><w:color w:val="00FF00"/></w:rPr></w:style></w:styles>`
	b := htmlChunks(t, map[string]string{"word/styles.xml": styles},
		chunkPage("p{margin:8px 0;color:#f00}", "<p>first</p>"), chunkPage("", "<p>second</p>"))
	zero := &[2]float64{0, 0}
	green := css.Color{G: 1, A: 1}
	checkChunkParas(t, b, map[string]chunkPara{"first": {zero, green}, "second": {zero, green}})
}
