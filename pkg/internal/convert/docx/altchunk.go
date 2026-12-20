package docx

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"path"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	dom "golang.org/x/net/html"
	"golang.org/x/net/html/atom"
	"golang.org/x/text/encoding/charmap"

	"github.com/gotenberg/litho/pkg/internal/convert/html"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/intconv"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// The bounds of an imported HTML chunk. Anti-DoS guards, not
// spec-mandated: a chunk is a fragment of a page, its elements a few
// thousand at most; each element read is a paragraph, a run or a cell of
// the WordprocessingML it becomes.
const (
	// maxChunkBytes caps the size of an HTML chunk read.
	maxChunkBytes = 8 << 20
	// maxChunkElements caps the WordprocessingML elements a chunk
	// becomes.
	maxChunkElements = 1 << 16
	// maxChunkDepth caps the nesting of the HTML walked.
	maxChunkDepth = 128
)

// maxWordChunks caps the WordprocessingML chunks a conversion imports,
// those nested in a chunk included. Anti-DoS guard, not spec-mandated:
// each opens and parses a package of its own, and a body can name one
// part from thousands of altChunk elements; a generated document merges
// a handful.
const maxWordChunks = 32

// altChunk imports the alternative format chunk e (ECMA-376 Part 1,
// 17.17.2.1 altChunk) in place: an HTML part (its content type
// application/xhtml+xml or text/html, or an .htm, .html or .xhtml name)
// becomes WordprocessingML paragraphs and tables that flow in the body
// with the document's page geometry and styles, as Word imports it; a
// WordprocessingML document flows in the same way ([document.wordChunk]);
// a plain text part becomes paragraphs, one a line ([textChunk]). A chunk
// of another kind (MHTML, RTF) is left out with a warning that names it.
//
// The HTML becomes what Word's import makes of it: a heading h1 to h6 a
// paragraph of the document's heading 1 to 6 style, a p or a pre one in
// Times New Roman of 12 points with 14 points before and after, a list
// item a Normal paragraph indented 0.5 inch behind its bullet or number, a
// table one whose cells hold Normal paragraphs, b, strong, i, em, u, s,
// sub, sup and code their run properties, a link blue and underlined.
// What the chunk's style elements, style attributes and presentational
// attributes set overrides that ([chunkCSS]). A chunk whose body ends with
// a table ends with an empty Normal paragraph ([closeChunk]).
//
// # Corpus evidence
//
//   - litho/docx: altchunks prints its HTML chunk's h2 in the document's
//     Heading 2 style, its p in Times New Roman 12 points, its list items
//     and table cells in Calibri 11 points (Normal), the table's cells
//     boxed; its RTF chunk prints too, which litho leaves out.
func (d *document) altChunk(s *story, c *cond, e *ooxml.Element, depth int, out *[]blockNode) {
	id, _ := e.AttrNS(ooxml.NSR, "id")
	rel, ok := d.pkg.RelationshipByID(d.ctx, s.part, id)
	if !ok || rel.External {
		d.warn(warn.ContentUnsupported, warn.Omitted, "an imported chunk (altChunk) whose part is missing is left out")
		return
	}
	kind := chunkKind(d.pkg.ContentType(rel.Target), rel.Target)
	if kind == "WordprocessingML" {
		d.wordChunk(s, c, rel.Target, depth, out)
		return
	}
	if kind != "HTML" && kind != "plain text" {
		d.warn(warn.ContentUnsupported, warn.Omitted, "an imported chunk (altChunk) of "+kind+" is left out")
		return
	}
	data, err := d.pkg.Read(rel.Target)
	if err != nil {
		if d.stop(err) {
			return
		}
		d.warn(warn.ContentUnsupported, warn.Omitted, fmt.Sprintf("an imported %s chunk cannot be read: %v", kind, err))
		return
	}
	if len(data) > maxChunkBytes {
		d.warn(warn.LimitReached, warn.Omitted, fmt.Sprintf("an imported %s chunk past %d bytes is left out", kind, maxChunkBytes))
		return
	}
	if kind == "plain text" {
		d.blocksInto(s, c, d.textChunk(data), depth+1, out)
		return
	}
	if body := d.htmlChunk(data); body != nil {
		d.blocksInto(s, c, body, depth+1, out)
		d.closeChunk(s, c, body, depth, out)
	}
}

// textChunk returns the WordprocessingML body of the plain text chunk
// data: a paragraph of the document's default style a line, a tab a tab.
// Its bytes read as UTF-8, as UTF-16 after a byte order mark, and as
// Windows-1252 where they are not UTF-8. Word's import of a text chunk is
// application-defined (17.17.2.1) and no Office print shows it: this is
// the least wrong reading, warned as approximate. At most
// [maxChunkElements] lines are read.
func (d *document) textChunk(data []byte) *ooxml.Element {
	d.warn(warn.ContentUnsupported, warn.Approximated, "an imported plain text chunk (altChunk) is laid out as paragraphs of the default style, one a line")
	body := &ooxml.Element{Space: w, Local: "body"}
	text := decodeText(data)
	el := func(local string) *ooxml.Element { return &ooxml.Element{Space: w, Local: local} }
	lines := strings.Split(strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n"), "\n")
	if len(lines) > 1 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) > maxChunkElements {
		d.warn(warn.LimitReached, warn.Omitted, fmt.Sprintf("an imported plain text chunk past %d lines is cut", maxChunkElements))
		lines = lines[:maxChunkElements]
	}
	for _, line := range lines {
		p := el("p")
		if line != "" {
			r := el("r")
			for i, part := range strings.Split(line, "\t") {
				if i > 0 {
					with(r, el("tab"))
				}
				if part != "" {
					t := el("t")
					t.Text = part
					with(r, t)
				}
			}
			with(p, r)
		}
		with(body, p)
	}
	return body
}

// decodeText returns the text of the bytes data: UTF-16 after its byte
// order mark, UTF-8 (its byte order mark dropped) where they are UTF-8,
// else Windows-1252.
func decodeText(data []byte) string {
	switch {
	case bytes.HasPrefix(data, []byte{0xFF, 0xFE}), bytes.HasPrefix(data, []byte{0xFE, 0xFF}):
		big := data[0] == 0xFE
		u := make([]uint16, 0, len(data)/2)
		for i := 2; i+1 < len(data); i += 2 {
			if big {
				u = append(u, uint16(data[i])<<8|uint16(data[i+1]))
			} else {
				u = append(u, uint16(data[i+1])<<8|uint16(data[i]))
			}
		}
		return string(utf16.Decode(u))
	case utf8.Valid(data):
		return strings.TrimPrefix(string(data), "\uFEFF")
	}
	s, err := charmap.Windows1252.NewDecoder().Bytes(data)
	if err != nil {
		return strings.ToValidUTF8(string(data), "\uFFFD")
	}
	return string(s)
}

// closeChunk ends a chunk with an empty Normal paragraph when the last
// block of its body is a table, as Word's import keeps a paragraph
// after a chunk's last table: the blocks after the chunk start one
// paragraph lower.
//
// # Corpus evidence
//
//   - litho/docx: altchunks prints "After all chunks." 36.6 points below
//     the last row of its DOCX chunk's table, 13.9 plus a Normal line and
//     its 8 points after; "Before the RTF chunk." 50.3 points below its
//     HTML chunk's last cell.
func (d *document) closeChunk(s *story, c *cond, body *ooxml.Element, depth int, out *[]blockNode) {
	var last *ooxml.Element
	for _, k := range body.Children {
		if k.Space == w && k.Local != "sectPr" && k.Local != "bookmarkStart" && k.Local != "bookmarkEnd" {
			last = k
		}
	}
	if last == nil || !last.Is(w, "tbl") {
		return
	}
	end := &ooxml.Element{Space: w, Local: "body", Children: []*ooxml.Element{{Space: w, Local: "p"}}}
	d.blocksInto(s, c, end, depth+1, out)
}

// htmlChunk returns the WordprocessingML body Word's import makes of the
// HTML chunk data, nil when it does not parse.
func (d *document) htmlChunk(data []byte) *ooxml.Element {
	// The chunk is an HTML document of its own: its byte order mark and
	// the charset it declares say how its bytes read, as a page's do.
	root, err := dom.Parse(strings.NewReader(html.Decode(data)))
	if err != nil {
		d.warn(warn.ContentUnsupported, warn.Omitted, fmt.Sprintf("an imported HTML chunk does not parse: %v", err))
		return nil
	}
	hb := &htmlBody{d: d, body: &ooxml.Element{Space: w, Local: "body"}, css: d.chunkCascade(root), after: -1}
	hb.walk(root, 0)
	hb.flush()
	if hb.full {
		d.warn(warn.LimitReached, warn.Omitted, fmt.Sprintf("an imported HTML chunk past %d elements is cut", maxChunkElements))
	}
	return hb.body
}

// wordChunk imports the WordprocessingML document of part name, a chunk
// (17.17.2.1 altChunk), in place: the paragraphs and tables of its body
// flow in the document's body under the document's styles and page
// geometry, as Word merges a chunk that does not ask to keep its own
// formatting, its pictures, links and lists read from its own package.
// Its section properties, notes and comments are left out. Everything
// the chunk's blocks read from its package (pictures, charts, diagrams,
// links, numbering, bound data, VML shape types) is read during the walk,
// while the chunk's package stands in for the document's. A conversion
// imports at most [maxWordChunks] chunks, those nested in a chunk
// included.
//
// # Corpus evidence
//
//   - litho/docx: altchunks prints its DOCX chunk's heading in the
//     document's Heading 1 style, its paragraphs and its table of Table
//     Grid in the document's Normal, between the paragraphs around it.
func (d *document) wordChunk(s *story, c *cond, name string, depth int, out *[]blockNode) {
	if depth+1 > maxNesting {
		d.warn(warn.LimitReached, warn.Omitted, "an imported chunk nested too deep is left out")
		return
	}
	if d.wordChunks >= maxWordChunks {
		d.warn(warn.LimitReached, warn.Omitted, fmt.Sprintf("imported WordprocessingML chunks past %d are left out", maxWordChunks))
		return
	}
	d.wordChunks++
	// The chunk's reads count against the document's package allowance.
	pkg, err := d.pkg.OpenPart(d.ctx, name)
	if err != nil {
		if !d.stop(err) {
			d.warn(warn.ContentUnsupported, warn.Omitted, fmt.Sprintf("an imported WordprocessingML chunk does not open: %v", err))
		}
		return
	}
	main, err := pkg.MainPart(d.ctx)
	if err != nil || !strings.Contains(pkg.ContentType(main), "wordprocessingml") {
		d.warn(warn.ContentUnsupported, warn.Omitted, "an imported chunk without a WordprocessingML document is left out")
		return
	}
	// The chunk's parts resolve against its own package: its
	// relationships, pictures and numbering are its own.
	keepPkg, keepMain, keepNum, keepPics := d.pkg, d.main, d.numbering, d.pictures
	keepFoot, keepEnd, keepComments := d.footnotes, d.endnotes, d.comments
	keepBound, keepTypes, keepTypeElems := d.bound, d.vmlTypes, d.vmlTypeElems
	defer func() {
		d.pkg, d.main, d.numbering, d.pictures = keepPkg, keepMain, keepNum, keepPics
		d.footnotes, d.endnotes, d.comments = keepFoot, keepEnd, keepComments
		// The bindings the chunk resolved count against the document's.
		keepBound.count, keepBound.warned = d.bound.count, d.bound.warned
		d.bound, d.vmlTypes, d.vmlTypeElems = keepBound, keepTypes, keepTypeElems
	}()
	d.pkg, d.main, d.pictures = pkg, main, map[string]*layout.Picture{}
	d.footnotes, d.endnotes, d.comments = nil, nil, nil
	d.bound = bindings{count: keepBound.count, warned: keepBound.warned}
	d.vmlTypes, d.vmlTypeElems = map[string]int{}, map[string]*ooxml.Element{}
	root, err := d.part(main)
	if err != nil {
		if !d.stop(err) {
			d.warn(warn.ContentUnsupported, warn.Omitted, fmt.Sprintf("an imported WordprocessingML chunk does not parse: %v", err))
		}
		return
	}
	var numRoot *ooxml.Element
	numPart := pkg.RelatedPart(d.ctx, main, ooxml.RelNumbering)
	if numPart != "" {
		if numRoot, err = d.part(numPart); err != nil && d.stop(err) {
			return
		}
	}
	d.numbering = d.parseNumbering(numPart, numRoot)
	if stylesPart := pkg.RelatedPart(d.ctx, main, ooxml.RelStyles); stylesPart != "" {
		stylesRoot, err := d.part(stylesPart)
		if err != nil && d.stop(err) {
			return
		}
		d.chunkStyles(stylesRoot)
	}
	oneBody(root)
	body := root.Child(w, "body")
	if !root.Is(w, "document") || body == nil {
		d.warn(warn.ContentUnsupported, warn.Omitted, "an imported chunk without a document body is left out")
		return
	}
	cs := &story{part: main, fields: s.fields, note: s.note}
	d.blocksInto(cs, c, body, depth+1, out)
	d.closeChunk(cs, c, body, depth, out)
}

// chunkStyles adds to the document's styles those of the styles part
// root of a WordprocessingML chunk whose ids the document does not
// define: a chunk's paragraphs and runs take the document's definition of
// a style both define, and the chunk's own of one only the chunk defines,
// as Word imports a chunk (17.17.2.1 altChunk), whether or not it asks to
// keep its source formatting (17.17.2.3 matchSrc).
//
// # Corpus evidence
//
//   - probe, docx: a document whose Heading1 is blue 14 points imports a
//     chunk whose Heading1 is red 20 points and which alone defines a
//     green italic 16-point style: Word prints the chunk's heading blue
//     at 14 points and its paragraph of the chunk's own style green,
//     italic, at 16, with matchSrc as without.
func (d *document) chunkStyles(root *ooxml.Element) {
	if root == nil {
		return
	}
	unit := d.charUnit
	chunk := d.parseStyles(root)
	d.charUnit = unit
	for id, st := range chunk.byID {
		if _, ok := d.styles.byID[id]; !ok {
			d.styles.byID[id] = st
			d.styles.headings = nil
		}
	}
}

// chunkKind names the format of a chunk part by its content type, else
// its extension: HTML, MHTML, RTF, a WordprocessingML document, plain
// text, or the content type itself.
func chunkKind(contentType, name string) string {
	ct := strings.ToLower(strings.TrimSpace(contentType))
	switch {
	case ct == "application/xhtml+xml" || ct == "text/html":
		return "HTML"
	case ct == "message/rfc822" || ct == "multipart/related":
		return "MHTML"
	case ct == "application/rtf" || ct == "text/rtf":
		return "RTF"
	case strings.Contains(ct, "wordprocessingml"):
		return "WordprocessingML"
	case ct == "text/plain":
		return "plain text"
	}
	switch strings.ToLower(path.Ext(name)) {
	case ".htm", ".html", ".xhtml":
		return "HTML"
	case ".mht", ".mhtml":
		return "MHTML"
	case ".rtf":
		return "RTF"
	case ".docx", ".docm", ".dotx", ".dotm":
		return "WordprocessingML"
	case ".txt":
		return "plain text"
	}
	if ct != "" {
		return "type " + ct
	}
	return "an unknown type"
}

// htmlBody builds the WordprocessingML of an HTML chunk.
type htmlBody struct {
	d    *document
	body *ooxml.Element
	// heading is the heading element being walked whose level the
	// document's own heading style styles, nil for none ([htmlBody.authorRun]).
	heading *dom.Node
	// cur is the paragraph inline content goes into, nil for none yet;
	// rPr the run properties every run of it takes.
	cur  *ooxml.Element
	rPr  []*ooxml.Element
	run  []*ooxml.Element // the run properties of the inline elements open
	into []*ooxml.Element // the containers blocks go into, the body first
	list []listLevel
	n    int
	full bool
	// space records that a collapsible space is due before the next text.
	space bool
	// link is the HYPERLINK field of the open paragraph the runs of an a
	// element go into, nil outside one; linkRun the length of run outside
	// it.
	link    *ooxml.Element
	linkRun int
	// css is the chunk's styling, nil for none; at the element whose
	// text is being added.
	css *chunkCSS
	at  *dom.Node
	// box is the innermost block container open, whose inherited
	// properties a paragraph it opens for its text takes.
	box *dom.Node
	// from is the element of the open paragraph, own whether the
	// paragraph is that element's own (its margins are the paragraph's)
	// rather than one its container opens for its text, and mt and mb
	// the space Word's import puts before and after it, in twips, -1 for
	// what its style decides.
	from   *dom.Node
	own    bool
	mt, mb int
	// after is the space after the last paragraph of the container, in
	// twips, -1 for none or unknown; pending the margins of the empty
	// blocks and the containers since, which collapse with the next
	// paragraph's (CSS 2.1, 8.3.1).
	after, pending int
	// last is the paragraph properties of the last paragraph laid out,
	// nil after a table.
	last *ooxml.Element
	// indent is the left and right indentation of the containers open,
	// in twips.
	indent [2]int
}

// listLevel is an open ul or ol, with the number of its next item.
type listLevel struct {
	ordered bool
	next    int
}

// el returns a new WordprocessingML element of attributes kv (name,
// value pairs), counted against maxChunkElements.
func (hb *htmlBody) el(local string, kv ...string) *ooxml.Element {
	hb.n++
	if hb.n > maxChunkElements {
		hb.full = true
	}
	e := &ooxml.Element{Space: w, Local: local}
	for i := 0; i+1 < len(kv); i += 2 {
		e.Attrs = append(e.Attrs, xml.Attr{Name: xml.Name{Space: w, Local: kv[i]}, Value: kv[i+1]})
	}
	return e
}

// with returns e holding kids.
func with(e *ooxml.Element, kids ...*ooxml.Element) *ooxml.Element {
	e.Children = append(e.Children, kids...)
	return e
}

// container returns the element blocks go into.
func (hb *htmlBody) container() *ooxml.Element {
	if len(hb.into) > 0 {
		return hb.into[len(hb.into)-1]
	}
	return hb.body
}

// flush closes the open paragraph. A paragraph that holds nothing, the
// element it comes from no text, no break and no list mark, is dropped:
// an empty block has no line box (CSS 2.1, 9.4.2), and Word imports none.
//
// # Corpus evidence
//
//   - poi/docx: stress012's h2 elements follow an empty p, an h1's
//     baseline 24 points above the h2's, as without it.
func (hb *htmlBody) flush() {
	if hb.cur != nil {
		if len(hb.cur.Children) > 1 {
			hb.paraStyle()
			with(hb.container(), hb.cur)
		} else {
			// An empty block's margins collapse through it.
			before, after := hb.margins()
			hb.pending = max(hb.pending, before, after)
		}
	}
	hb.cur, hb.space, hb.link = nil, false, nil
}

// para opens a paragraph of properties pPr and run properties rPr, which
// every run of it takes.
func (hb *htmlBody) para(pPr, rPr []*ooxml.Element) {
	hb.flush()
	hb.rPr = rPr
	hb.cur = with(hb.el("p"), with(hb.el("pPr"), pPr...))
	hb.from, hb.own, hb.mt, hb.mb = hb.box, false, -1, -1
}

// ownPara marks the open paragraph as the element n's, Word's import putting
// before and after twips before and after it, -1 for what its style
// decides.
func (hb *htmlBody) ownPara(n *dom.Node, before, after int) {
	hb.from, hb.own, hb.mt, hb.mb = n, true, before, after
}

// text adds the characters s to the open paragraph, opening a Normal one
// when none is; white space collapses as HTML collapses it.
func (hb *htmlBody) text(s string) {
	if hb.full {
		return
	}
	// White space is ASCII white space (HTML Standard, 2.3.4.2): a
	// no-break space is a character of the text, kept.
	isSpace := func(r rune) bool { return r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\f' }
	words := strings.FieldsFunc(s, isSpace)
	if len(words) == 0 {
		hb.space = hb.space || len(s) > 0 && hb.cur != nil
		return
	}
	lead := hb.space || isSpace(rune(s[0]))
	if hb.cur == nil {
		hb.para(nil, nil)
		lead = false
	} else if len(hb.cur.Children) == 1 || len(hb.cur.Children) == 2 && hb.link != nil && len(hb.link.Children) == 0 {
		// Nothing but the paragraph properties, and an empty link: no
		// space starts a line.
		lead = false
	}
	if lead && hb.link != nil && len(hb.link.Children) == 0 {
		// The space before a link belongs to the text before it: it goes
		// before the field, in the runs' properties outside the link.
		last := len(hb.cur.Children) - 1
		hb.cur.Children = append(hb.cur.Children[:last], hb.textRun(" ", hb.run[:hb.linkRun]), hb.link)
		lead = false
	}
	txt := strings.Join(words, " ")
	if lead {
		txt = " " + txt
	}
	hb.space = isSpace(rune(s[len(s)-1]))
	into := hb.cur
	if hb.link != nil {
		into = hb.link
	}
	with(into, hb.textRun(txt, hb.run))
}

// textRun returns a run of the characters txt in the paragraph's run
// properties and run.
func (hb *htmlBody) textRun(txt string, run []*ooxml.Element) *ooxml.Element {
	t := hb.el("t")
	t.Attrs = append(t.Attrs, xml.Attr{Name: xml.Name{Space: "http://www.w3.org/XML/1998/namespace", Local: "space"}, Value: "preserve"})
	t.Text = txt
	rpr := hb.el("rPr")
	rpr.Children = append(append(append(rpr.Children, hb.rPr...), run...), hb.authorRun(hb.at)...)
	return with(hb.el("r"), rpr, t)
}

// webSpacing is the space, in twips, Word's import puts before and after
// a p and around a list: 14 points, the automatic spacing of
// beforeAutospacing and afterAutospacing (17.3.1.33), which it marks the
// paragraph with.
const webSpacing = 280

// webPara returns the paragraph and run properties Word's import gives a
// p: 14 points before and after, single line spacing whatever the
// document's default, Times New Roman 12. In a document that defines a
// paragraph style named Normal (Web), a p takes that style alone.
//
// # Corpus evidence
//
//   - probe, docx: altchunk-edges.docx, printed by Word for the web: three
//     p of an HTML chunk print 27.75 points apart, the 13.75 points of a
//     single-spaced Times New Roman 12 line and 14 points between them,
//     in a document whose default spacing is 1.08 lines; the host
//     paragraph after the last one is 27.2 points below it.
//   - probe, docx: in a document whose Normal (Web) style, based on its
//     Normal of Calibri 11 and 1.08 lines, states green and no space
//     before or after, the p of a chunk whose sheet is p{margin:8px 0}
//     and of a chunk with no sheet print green Calibri 11, 14.5 points
//     apart, with no space beside the host paragraphs.
func (hb *htmlBody) webPara() ([]*ooxml.Element, []*ooxml.Element) {
	return []*ooxml.Element{hb.el("spacing", "before", strconv.Itoa(webSpacing), "after", strconv.Itoa(webSpacing), "line", "240", "lineRule", "auto")},
		[]*ooxml.Element{hb.el("rFonts", "ascii", "Times New Roman", "hAnsi", "Times New Roman", "cs", "Times New Roman"), hb.el("sz", "val", "24"), hb.el("szCs", "val", "24")}
}

// headingPara returns the paragraph and run properties of an HTML heading
// of the given level: the document's own heading style where it defines
// one, else bold text outlined to its level, as the heading style Word's
// import adds would outline it, with Word's automatic 14 points before
// and after, as a p has ([webSpacing]): an h1, h2, h3 or h4 single spaced
// in Times New Roman of 24, 18, 13.5 and 12 points ([webHeadingSizes]), a
// lower one of a size by level in the document's line spacing.
//
// # Corpus evidence
//
//   - probe, docx: a chunk opening with an h2 or an h3, in a document
//     that defines no style of either, prints it 14 points below the
//     host paragraph before it, which states no space after, and on the
//     top margin as the document's first block; after a chunk's p, 14
//     points below it.
//   - poi/docx: stress012, whose document defines no style, has Word's
//     PDF outline every heading of its chunk at its level and page: its
//     h3 and four h1 at the top, three h2 under the second h1, an h4
//     under the last and two h5 under that.
//   - probe, docx: altchunk-next-h1-none-norule.docx and
//     altchunk-open-edges.docx, printed by Word for the web: in a
//     document that defines no heading style, a chunk's h1 prints in
//     Times New Roman bold 24, its h2 18 and its h3 13.5, and
//     altchunk-open-later.docx its h4 12, each a single line of its
//     size above the paragraph after it under a Normal of 1.08 lines;
//     altchunk-next-h1-none-rule.docx prints an h1 of a 20pt rule in
//     Times New Roman bold 20.
func (hb *htmlBody) headingPara(level int) (pPr, rPr []*ooxml.Element) {
	if id := hb.headingStyle(level); id != "" {
		return []*ooxml.Element{hb.el("pStyle", "val", id)}, nil
	}
	pPr = []*ooxml.Element{hb.el("outlineLvl", "val", strconv.Itoa(level-1))}
	if level <= len(webHeadingSizes) {
		sz := strconv.Itoa(webHeadingSizes[level-1])
		pPr = append(pPr, hb.el("spacing", "line", "240", "lineRule", "auto"))
		return pPr, []*ooxml.Element{
			hb.el("rFonts", "ascii", "Times New Roman", "hAnsi", "Times New Roman", "cs", "Times New Roman"),
			hb.el("b"), hb.el("sz", "val", sz), hb.el("szCs", "val", sz),
		}
	}
	return pPr, []*ooxml.Element{hb.el("b"), hb.el("sz", "val", strconv.Itoa(max(20, 40-4*level)))}
}

// webHeadingSizes are the sizes in half points of the h1 to h4 Word's
// import prints in Times New Roman bold where the document gives them no
// style of its own.
var webHeadingSizes = [...]int{48, 36, 27, 24}

// headingStyle returns the id of the document's paragraph style named
// "heading n", the least id of several, "" for none.
func (hb *htmlBody) headingStyle(n int) string {
	if st := hb.d.styles; st != nil {
		return st.headingStyle(n)
	}
	return ""
}

// walk converts the HTML node n.
func (hb *htmlBody) walk(n *dom.Node, depth int) {
	if depth > maxChunkDepth || hb.full {
		return
	}
	switch n.Type { //nolint:exhaustive // comments, doctypes and raw nodes draw nothing
	case dom.TextNode:
		hb.at = n.Parent
		hb.text(n.Data)
		return
	case dom.ElementNode, dom.DocumentNode:
	default:
		return
	}
	kids := func() {
		for k := n.FirstChild; k != nil; k = k.NextSibling {
			hb.walk(k, depth+1)
		}
	}
	switch n.DataAtom { //nolint:exhaustive // every other element is walked through for its content
	case atom.Head, atom.Script, atom.Style, atom.Title, atom.Template, atom.Noscript:
		return
	case atom.H1, atom.H2, atom.H3, atom.H4, atom.H5, atom.H6:
		level := int(n.Data[1] - '0')
		pPr, rPr := hb.headingPara(level)
		hb.para(pPr, rPr)
		if rPr == nil {
			hb.ownPara(n, -1, -1)
		} else {
			hb.ownPara(n, webSpacing, webSpacing)
		}
		keep := hb.heading
		if rPr == nil {
			// The document's own heading style sets it.
			hb.heading = n
		}
		kids()
		hb.flush()
		hb.heading = keep
	case atom.P, atom.Pre, atom.Address:
		pPr, rPr := hb.webPara()
		mt, mb := webSpacing, webSpacing
		switch {
		case n.DataAtom == atom.Pre:
			rPr = []*ooxml.Element{hb.el("rFonts", "ascii", "Courier New", "hAnsi", "Courier New"), hb.el("sz", "val", "20")}
		case n.DataAtom == atom.P && hb.d.imported != nil && hb.d.imported.web != "":
			pPr, rPr, mt, mb = []*ooxml.Element{hb.el("pStyle", "val", hb.d.imported.web)}, nil, -1, -1
		}
		hb.para(pPr, rPr)
		hb.ownPara(n, mt, mb)
		kids()
		hb.flush()
	case atom.Div, atom.Section, atom.Article, atom.Header, atom.Footer, atom.Main, atom.Nav, atom.Aside, atom.Blockquote, atom.Center, atom.Form, atom.Fieldset, atom.Figure, atom.Body, atom.Html:
		hb.flush()
		hb.contain(n, kids)
		hb.flush()
	case atom.Ul, atom.Ol:
		hb.flush()
		hb.list = append(hb.list, listLevel{ordered: n.DataAtom == atom.Ol, next: 1})
		hb.contain(n, kids)
		hb.list = hb.list[:len(hb.list)-1]
		hb.flush()
	case atom.Li:
		hb.item(n, kids)
	case atom.Table:
		hb.table(n, depth)
	case atom.Br:
		if hb.cur == nil {
			hb.para(nil, nil)
		}
		with(hb.cur, with(hb.el("r"), hb.el("br")))
		hb.space = false
	case atom.Img:
		hb.image(n)
	case atom.Hr, atom.Input, atom.Select, atom.Button, atom.Textarea, atom.Iframe, atom.Object, atom.Svg:
		return
	case atom.A:
		hb.anchor(n, kids)
	default:
		if props := append(hb.inline(n.DataAtom), hb.ownRun(n)...); len(props) > 0 {
			hb.run = append(hb.run, props...)
			kids()
			hb.run = hb.run[:len(hb.run)-len(props)]
			return
		}
		kids()
	}
}

// anchor converts an a element: its runs blue and underlined, and, when
// it has an href and sits in no other link, a HYPERLINK field to it
// (17.16.5.25) around them, as Word imports a link. An href holding a
// quotation mark, which no field argument can carry, keeps its runs
// unlinked.
//
// # Corpus evidence
//
//   - litho/docx: altchunks prints its HTML chunk's "link" as a link to
//     https://example.com/.
func (hb *htmlBody) anchor(n *dom.Node, kids func()) {
	var href string
	for _, a := range n.Attr {
		if a.Namespace == "" && a.Key == "href" {
			href = strings.TrimSpace(a.Val)
		}
	}
	props := append(hb.inline(atom.A), hb.ownRun(n)...)
	outside := len(hb.run)
	hb.run = append(hb.run, props...)
	defer func() { hb.run = hb.run[:len(hb.run)-len(props)] }()
	if href == "" || strings.ContainsRune(href, '"') || hb.link != nil || hb.full {
		kids()
		return
	}
	if hb.cur == nil {
		hb.para(nil, nil)
	}
	hb.link, hb.linkRun = hb.el("fldSimple", "instr", ` HYPERLINK "`+href+`" `), outside
	with(hb.cur, hb.link)
	kids()
	hb.link = nil
}

// inline returns the run properties an inline element adds, nil for
// none.
func (hb *htmlBody) inline(a atom.Atom) []*ooxml.Element {
	switch a { //nolint:exhaustive // every other element adds no run property
	case atom.B, atom.Strong:
		return []*ooxml.Element{hb.el("b")}
	case atom.I, atom.Em, atom.Cite, atom.Var, atom.Dfn:
		return []*ooxml.Element{hb.el("i")}
	case atom.U, atom.Ins:
		return []*ooxml.Element{hb.el("u", "val", "single")}
	case atom.S, atom.Strike, atom.Del:
		return []*ooxml.Element{hb.el("strike")}
	case atom.Sub:
		return []*ooxml.Element{hb.el("vertAlign", "val", "subscript")}
	case atom.Sup:
		return []*ooxml.Element{hb.el("vertAlign", "val", "superscript")}
	case atom.Code, atom.Tt, atom.Kbd, atom.Samp:
		return []*ooxml.Element{hb.el("rFonts", "ascii", "Courier New", "hAnsi", "Courier New")}
	case atom.A:
		return []*ooxml.Element{hb.el("color", "val", "0000FF"), hb.el("u", "val", "single")}
	}
	return nil
}

// siblingItem returns the li element next to n in the direction next
// goes, nil for none.
func siblingItem(n *dom.Node, next func(*dom.Node) *dom.Node) *dom.Node {
	for k := next(n); k != nil; k = next(k) {
		if k.Type == dom.ElementNode && k.DataAtom == atom.Li {
			return k
		}
	}
	return nil
}

// bullet returns the bullet of the item n of a list nested lvl deep and
// its run properties, by the item's list-style-type, else by its depth as
// HTML's own style sheet sets it (a disc, then a circle, then a square):
// a 10-point disc, a 10-point "o" of Courier New for a circle, a 10-point
// small square.
//
// # Corpus evidence
//
//   - probe, docx: Word prints the items of a list in a list with a
//     10-point Courier New "o" before them, those of the outer list a
//     10-point Symbol bullet.
func (hb *htmlBody) bullet(n *dom.Node, lvl int) (string, []*ooxml.Element) {
	kind := [3]css.ListStyleType{css.Disc, css.Circle, css.Square}[min(lvl, 3)-1]
	if a, _ := hb.css.styles(n); a != nil {
		kind = a.ListStyleType
	}
	size := []*ooxml.Element{hb.el("sz", "val", "20"), hb.el("szCs", "val", "20")}
	switch kind { //nolint:exhaustive // every other kind takes the disc
	case css.Circle:
		return "o", append([]*ooxml.Element{hb.el("rFonts", "ascii", "Courier New", "hAnsi", "Courier New", "cs", "Courier New")}, size...)
	case css.Square:
		return "\u25AA", size
	}
	return "•", size
}

// item converts a list item: a Normal paragraph of single line spacing
// indented 0.5 inch, its bullet or number hanging 0.25 inch before it, a
// level deeper each list it is nested in. The items of a list are not
// spaced apart; the first item of a list nested in none has 14 points
// before it and the last 14 points after, as Word spaces a p.
//
// # Corpus evidence
//
//   - litho/docx: altchunks prints its HTML chunk's two list items 13.5
//     points apart, Calibri 11 single spaced, the first a line and 14
//     points below the p before the list, the table after the list 14
//     points below the last item's line.
func (hb *htmlBody) item(n *dom.Node, kids func()) {
	lvl := max(len(hb.list), 1)
	mark, markPr := hb.bullet(n, lvl)
	if len(hb.list) > 0 {
		l := &hb.list[len(hb.list)-1]
		if l.ordered {
			mark, markPr = strconv.Itoa(l.next)+".", nil
		}
		l.next++
	}
	left := strconv.Itoa(hb.indent[0] + 720*lvl)
	hb.para([]*ooxml.Element{hb.el("spacing", "before", "0", "after", "0", "line", "240", "lineRule", "auto"), hb.el("ind", "left", left, "hanging", "360"), with(hb.el("tabs"), hb.el("tab", "val", "left", "pos", left))}, nil)
	before, after := 0, 0
	if len(hb.list) <= 1 {
		if siblingItem(n, func(k *dom.Node) *dom.Node { return k.PrevSibling }) == nil {
			before = webSpacing
		}
		if siblingItem(n, func(k *dom.Node) *dom.Node { return k.NextSibling }) == nil {
			after = webSpacing
		}
	}
	hb.ownPara(n, before, after)
	own := hb.cur.Children[0]
	t := hb.el("t")
	t.Text = mark
	with(hb.cur, with(hb.el("r"), with(hb.el("rPr"), markPr...), t), with(hb.el("r"), hb.el("tab")))
	kids()
	hb.flush()
	if hb.last != nil && hb.last != own && nestsList(n) {
		hb.moveAfter(own)
	}
}

// moveAfter moves the space after the paragraph whose properties are pPr
// to the last paragraph since, where it is larger: the space after a list
// item goes after the list nested in it, not between the item's text and
// that list.
//
// # Corpus evidence
//
//   - probe, docx: altchunk-open-edges.docx, printed by Word for the web:
//     a list's one item holding a nested list prints the nested item a
//     line below the item's text, 13.5 points, and the table after the
//     list 14 points below the nested item.
func (hb *htmlBody) moveAfter(pPr *ooxml.Element) {
	sp := pPr.Child(w, "spacing")
	if sp == nil {
		return
	}
	v, err := intconv.Atoi32(attrOr(sp, "after"))
	if err != nil || v <= 0 {
		return
	}
	auto := attrOr(sp, "afterAutospacing") == "1"
	setChild(hb, pPr, "spacing", "after", "0")
	setChild(hb, pPr, "spacing", "afterAutospacing", "0")
	if last := hb.last.Child(w, "spacing"); last != nil {
		if cur, err := intconv.Atoi32(attrOr(last, "after")); err == nil && cur >= v {
			return
		}
	}
	setChild(hb, hb.last, "spacing", "after", strconv.Itoa(v))
	if auto {
		setChild(hb, hb.last, "spacing", "afterAutospacing", "1")
	}
	hb.after = v
}

// followsList reports whether the element n follows a list, with
// nothing but white space between them.
func followsList(n *dom.Node) bool {
	for k := n.PrevSibling; k != nil; k = k.PrevSibling {
		switch k.Type { //nolint:exhaustive // the others end the search
		case dom.CommentNode:
			continue
		case dom.TextNode:
			if strings.TrimSpace(k.Data) == "" {
				continue
			}
		case dom.ElementNode:
			return k.Namespace == "" && (k.DataAtom == atom.Ul || k.DataAtom == atom.Ol)
		}
		return false
	}
	return false
}

// nestsList reports whether the list item n holds a list of its own.
func nestsList(n *dom.Node) bool {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == dom.ElementNode && (c.DataAtom == atom.Ul || c.DataAtom == atom.Ol) {
			return true
		}
	}
	return false
}

// table converts a table: a row each tr of its own, its row groups' and
// a cell each td or th, the cells' content Normal paragraphs; its width,
// borders, cell spacing and its cells' widths, borders, padding, heights
// and vertical alignment from its styling ([htmlBody.tableProps],
// [htmlBody.cellProps]). In a table that follows a list, the first
// paragraph of the first cell has no space after.
//
// # Corpus evidence
//
//   - probe, docx: altchunk-next-tablelist.docx, printed by Word for the
//     web: in a table after a ul, under a Normal of 8 points after, the
//     first cell's text prints 4 points below the second's in a centred
//     row, level with it in a top-aligned row and 8 below it in a
//     bottom-aligned one; a table of one-cell rows has its first row 8
//     points shorter than the same table after a p.
//     altchunk-next-tablelist-after0.docx, under a Normal of 0 after,
//     prints both cells level and both tables alike.
func (hb *htmlBody) table(n *dom.Node, depth int) {
	hb.flush()
	tbl := with(hb.el("tbl"), with(hb.el("tblPr"), hb.tableProps(n)...))
	afterList := followsList(n)
	var rows func(*dom.Node, int)
	rows = func(p *dom.Node, dd int) {
		if dd > maxChunkDepth {
			return
		}
		for r := p.FirstChild; r != nil && !hb.full; r = r.NextSibling {
			switch r.DataAtom { //nolint:exhaustive // a table holds row groups and rows alone
			case atom.Thead, atom.Tbody, atom.Tfoot:
				rows(r, dd+1)
			case atom.Tr:
				tr := hb.el("tr")
				height := hb.rowHeight(r)
				for c := r.FirstChild; c != nil && !hb.full; c = c.NextSibling {
					if c.DataAtom != atom.Td && c.DataAtom != atom.Th {
						continue
					}
					tcPr, h := hb.cellProps(c)
					height = max(height, h)
					tc := with(hb.el("tc"), tcPr)
					hb.into = append(hb.into, tc)
					keepAfter, keepPending, keepIndent, keepBox := hb.after, hb.pending, hb.indent, hb.box
					hb.after, hb.pending, hb.indent, hb.box = -1, 0, [2]int{}, c
					var bold []*ooxml.Element
					if c.DataAtom == atom.Th {
						bold = []*ooxml.Element{hb.el("b")}
					}
					hb.run = append(hb.run, bold...)
					for k := c.FirstChild; k != nil; k = k.NextSibling {
						hb.walk(k, dd+2)
					}
					hb.run = hb.run[:len(hb.run)-len(bold)]
					hb.flush()
					hb.after, hb.pending, hb.indent, hb.box = keepAfter, keepPending, keepIndent, keepBox
					hb.into = hb.into[:len(hb.into)-1]
					if len(tc.Children) == 1 {
						with(tc, hb.el("p"))
					}
					if afterList {
						// The table's first cell: its first paragraph
						// keeps no space after.
						afterList = false
						if p := tc.Children[1]; p.Local == "p" {
							if len(p.Children) == 0 || p.Children[0].Local != "pPr" {
								p.Children = append([]*ooxml.Element{hb.el("pPr")}, p.Children...)
							}
							setChild(hb, p.Children[0], "spacing", "after", "0")
						}
					}
					with(tr, tc)
				}
				if len(tr.Children) > 0 {
					if height > 0 {
						tr.Children = append([]*ooxml.Element{with(hb.el("trPr"), hb.el("trHeight", "val", strconv.Itoa(height), "hRule", "atLeast"))}, tr.Children...)
					}
					with(tbl, tr)
				}
			}
		}
	}
	rows(n, depth+1)
	with(hb.container(), tbl)
	// A table has no margins of its own: the paragraph after it keeps
	// its space before whole.
	hb.after, hb.pending, hb.last = 0, 0, nil
}
