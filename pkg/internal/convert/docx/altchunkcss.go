package docx

import (
	"cmp"
	"encoding/xml"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	dom "golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/intconv"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// maxChunkSheets caps the style elements of an HTML chunk read. Anti-DoS
// guard, not spec-mandated: each is parsed and indexed; a page holds a
// few, an editor's export one.
const maxChunkSheets = 64

// chunkCSS is the author's styling of an HTML chunk: the styles the
// cascade computes over the chunk with its style elements, its style
// attributes and its presentational attributes (auth), and those it
// computes with the user agent sheet alone over the bare elements (base).
// A property whose two values differ on an element is one the author set
// on it or on an ancestor it inherits from; where they are equal Word's
// own import of the element stands. Nothing is fetched: a link element
// and an @import load no sheet.
//
// A table and what it holds take their author's styling from the cascade
// over the chunk with the class, id and style attributes of the
// elements around the table set aside (cells), nil when none of them
// has one: Word's import starts a table's text again from the type rules
// of the elements around it (body { font-family: Georgia }), not from
// their class rules (.cke_editable { font-family: Courier New }).
//
// # Corpus evidence
//
//   - probe, docx: a chunk whose body rule sets Georgia 11 and whose
//     body's class rule Courier New 14 prints its paragraphs in Courier
//     New 14 and the text of its table's cells in Georgia 11.
//   - poi/docx: stress012's table cells print in Arial 9, the family and
//     size of its body rule, under a body whose class rule sets Georgia
//     11 for every paragraph outside the tables.
//
// A p of a later chunk whose class names a style an earlier chunk defined
// takes its author's styling from the cascade without the p rules the
// earlier chunks hand on (classP), as Word gives it that class's style
// rather than Normal (Web) ([document.chunkCascade]).
type chunkCSS struct {
	auth, base, cells *css.Computed
	// classP is the cascade without the carried p rules and plain the p
	// elements that take it; nil for none.
	classP *css.Computed
	plain  map[*dom.Node]bool
}

// maxCarriedSheets caps the style sheets the HTML chunks of a document
// hand on to the chunks after them. Anti-DoS guard, not spec-mandated:
// each later chunk's cascade reads them all, and a document may hold any
// number of chunks; past it a chunk's rules stay with it.
const maxCarriedSheets = 64

// importedStyles is what Word's import of the HTML chunks of a document
// makes document styles of: the style rules of the chunks so far that
// defined a style (rules), the style keys defined ("p", "h2", ".note"),
// and the id of the document's own Normal (Web) paragraph style, "" for
// none.
type importedStyles struct {
	rules []css.Sheet
	keys  map[string]bool
	web   string
}

// wordStyleKeys reports whether every key of keys is a style key Word's
// import makes a document style of: p (Normal (Web)), a heading (heading
// n) or a class.
func wordStyleKeys(keys []string) bool {
	for _, k := range keys {
		if k != "p" && !strings.HasPrefix(k, ".") && !headingKey(k) {
			return false
		}
	}
	return true
}

// pRule reports whether keys are those of a rule that selects p alone.
func pRule(keys []string) bool {
	for _, k := range keys {
		if k != "p" {
			return false
		}
	}
	return len(keys) > 0
}

// headingKey reports whether k is the style key of a heading, h1 to h6.
func headingKey(k string) bool {
	return len(k) == 2 && k[0] == 'h' && k[1] >= '1' && k[1] <= '6'
}

// chunkCascade computes the styling of the HTML chunk root, nil when it
// cannot: a cascade past its step budget is reported and the chunk takes
// Word's import alone.
//
// Word's import is not a print: the sheets are read for a screen, as the
// chunk shows in Word.
//
// Word's import makes the rules of an HTML chunk that select p, a heading
// or a class alone document styles, each defined once, by the first
// chunk whose rules state it: the elements of the later chunks take its
// rules, and their own rules for it are left out. A rule defines its
// style only in a chunk that holds such an element: a heading of its
// level, a p, an element of its class. The first chunk that holds a p
// defines the p style even with no p rule, as Word's own Normal (Web); a
// document that defines Normal (Web) itself defines it for every chunk
// (see [htmlBody.webPara]). Rules of any other selector (an id, body, li,
// td) and @page rules stay with their chunk. A DOCX chunk between two
// HTML chunks changes nothing.
//
// # Corpus evidence
//
//   - probe, docx: after a chunk whose sheet is p{margin:8px 0}, a chunk
//     with no sheet and one whose sheet is p{margin:20px 0;color:#c00000}
//     print their paragraphs 6 points apart and in black, as the first
//     chunk does; so does a chunk with no sheet after a DOCX chunk, and
//     after a first chunk whose sheet adds a body, .cls, #ident, li, td
//     or @page rule to p{margin:8px 0}, or whose body opens with an h2.
//     After a first chunk with no sheet, a chunk whose sheet is
//     p{margin:8px 0} prints its paragraphs 14 points apart.
//   - probe, docx: after a chunk whose .cls rule is red, whose #ident
//     rule blue, whose h2 rule green, whose li rule olive and whose body
//     rule Courier New, a chunk with no sheet prints its p.cls red and
//     its h2 green, its p#ident and its li black and its text in Times
//     New Roman. A chunk's td{padding:0} sets its cells after a chunk
//     whose rule is td{padding:4px}. No page takes the first chunk's
//     @page margin.
//   - probe, docx: after a chunk whose .cls rule is red and whose h2 and
//     h3 rules green, holding a p.cls and an h2, a chunk whose .cls and
//     h2 rules are blue and whose .later and h4 rules purple prints its
//     p.cls red, its h2 green and its p.later and h4 purple; a third
//     chunk with no sheet prints the same and its h3 black.
//   - probe, docx: after a chunk holding a div alone, whose sheet is
//     p{color:#008000;margin:30px 0} .ghost{color:#c00000}, a chunk whose
//     sheet is .ghost{color:#0000c0} .ghost2{color:#c000c0}
//     p{color:#c08000} prints its p in orange 14 points apart and its
//     p.ghost in blue; a third chunk whose sheet is .ghost2{color:#00a0a0}
//     prints its p.ghost2 in teal, its p.ghost in blue and its p in
//     orange.
//   - probe, docx: after a chunk whose sheet sets p{margin:8px 0} and a
//     red .cls rule, a chunk with no sheet prints its plain p 6 points
//     apart and its p.cls 14 points from the plain p around it, in red;
//     a later chunk opening with a p.cls prints it 14 points below the
//     host paragraph before it, where the first chunk's plain p is 6.
func (d *document) chunkCascade(root *dom.Node) *chunkCSS {
	cs := d.imported
	first := cs == nil
	if first {
		cs = &importedStyles{keys: map[string]bool{}}
		if d.styles != nil {
			cs.web = d.styles.paragraphStyleNamed("Normal (Web)")
		}
		if cs.web != "" {
			cs.keys["p"] = true
		}
		d.imported = cs
	}
	ua := css.Sheet{Sheet: css.HTMLUserAgent(), Origin: css.UserAgent}
	sheets := append([]css.Sheet{ua}, cs.rules...)
	// defined reports whether every key of a rule names a style an
	// earlier chunk or the document defined.
	defined := func(keys []string) bool {
		for _, k := range keys {
			if !cs.keys[k] {
				return false
			}
		}
		return len(keys) > 0
	}
	var held [7]bool // the heading levels the chunk holds
	heldP := false
	classes := map[string]bool{} // the classes the chunk's elements carry
	var plain map[*dom.Node]bool
	var newKeys []string
	read := 0
	var visit func(n *dom.Node, depth int)
	visit = func(n *dom.Node, depth int) {
		if depth > maxChunkDepth || d.ctx.Err() != nil {
			return
		}
		if n.Type == dom.ElementNode && n.Namespace == "" {
			for _, c := range strings.Fields(attrOf(n, "class")) {
				classes["."+c] = true
			}
			switch n.DataAtom { //nolint:exhaustive // the headings and style elements alone
			case atom.H1, atom.H2, atom.H3, atom.H4, atom.H5, atom.H6:
				held[n.Data[1]-'0'] = true
			case atom.P:
				heldP = true
				for _, c := range strings.Fields(attrOf(n, "class")) {
					if cs.keys["."+c] {
						if plain == nil {
							plain = map[*dom.Node]bool{}
						}
						plain[n] = true
						break
					}
				}
			case atom.Style:
				if read >= maxChunkSheets {
					return
				}
				read++
				if t := attrOf(n, "type"); t != "" && !strings.EqualFold(strings.TrimSpace(t), "text/css") {
					return
				}
				var b strings.Builder
				for c := n.FirstChild; c != nil; c = c.NextSibling {
					if c.Type == dom.TextNode {
						b.WriteString(c.Data)
					}
				}
				// No Fetch: an @import loads nothing.
				s, err := css.Parse(d.ctx, []byte(b.String()), css.ParseOptions{})
				if err != nil {
					return
				}
				s = s.Filter(func(keys []string) bool { return !defined(keys) })
				sheets = append(sheets, css.Sheet{Sheet: s, Origin: css.Author, Owner: n})
				return
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			visit(c, depth+1)
		}
	}
	visit(root, 0)
	carriedBefore := len(cs.rules)
	// The chunk's rules that define a style are handed on once the chunk
	// is read whole: a heading rule needs a heading of its level in it.
	for _, sh := range sheets[1+len(cs.rules):] {
		if len(cs.rules) >= maxCarriedSheets {
			break
		}
		carried := 0
		c := sh.Sheet.Filter(func(keys []string) bool {
			if len(keys) == 0 || !wordStyleKeys(keys) {
				return false
			}
			for _, k := range keys {
				switch {
				case headingKey(k) && !held[k[1]-'0'], k == "p" && !heldP, k[0] == '.' && !classes[k]:
					return false
				}
			}
			carried++
			newKeys = append(newKeys, keys...)
			return true
		})
		if carried > 0 {
			cs.rules = append(cs.rules, css.Sheet{Sheet: c, Origin: css.Author})
		}
	}
	for _, k := range newKeys {
		cs.keys[k] = true
	}
	if heldP {
		cs.keys["p"] = true
	}
	media := css.Media{Type: "screen"}
	auth, err := css.NewResolver(media, sheets).Compute(d.ctx, root, css.ComputeOptions{Hints: css.HTMLHints})
	if err == nil {
		// The user agent's styles are those of the bare elements: the
		// cascade reads style attributes and the user agent sheet's
		// attribute selectors (a table's border, a cell's nowrap) from
		// the tree, so the attributes are set aside while it runs, but an
		// href, which makes an a element a link (:link) rather than
		// styling it.
		restore := stripAttrs(root, 0)
		var base, cells *css.Computed
		base, err = css.NewResolver(media, []css.Sheet{ua}).Compute(d.ctx, root, css.ComputeOptions{})
		restore()
		if err == nil {
			if restore := stripTableAncestors(root); restore != nil {
				cells, err = css.NewResolver(media, sheets).Compute(d.ctx, root, css.ComputeOptions{Hints: css.HTMLHints})
				restore()
			}
		}
		var classP *css.Computed
		if err == nil && plain != nil && carriedBefore > 0 {
			noP := make([]css.Sheet, 0, len(sheets))
			for i, sh := range sheets {
				if i >= 1 && i <= carriedBefore {
					sh.Sheet = sh.Sheet.Filter(func(keys []string) bool { return !pRule(keys) })
				}
				noP = append(noP, sh)
			}
			classP, err = css.NewResolver(media, noP).Compute(d.ctx, root, css.ComputeOptions{Hints: css.HTMLHints})
		}
		if err == nil {
			c := &chunkCSS{auth: auth, base: base, cells: cells}
			if classP != nil {
				c.classP, c.plain = classP, plain
			}
			return c
		}
	}
	if errors.Is(err, css.ErrTooComplex) {
		d.warn(warn.LimitReached, warn.Approximated, "the style sheets of an imported HTML chunk are past the cascade's budget: the chunk prints as Word imports it unstyled")
		return nil
	}
	if !d.stop(err) {
		d.warn(warn.ContentUnsupported, warn.Approximated, fmt.Sprintf("the style sheets of an imported HTML chunk cannot be applied: %v", err))
	}
	return nil
}

// stripAttrs removes the attributes of the elements under n but their
// href and returns the function that puts them back.
func stripAttrs(n *dom.Node, depth int) func() {
	type held struct {
		n     *dom.Node
		attrs []dom.Attribute
	}
	var all []held
	var visit func(n *dom.Node, depth int)
	visit = func(n *dom.Node, depth int) {
		if depth > maxChunkDepth {
			return
		}
		if n.Type == dom.ElementNode && len(n.Attr) > 0 {
			all = append(all, held{n, n.Attr})
			n.Attr = slices.DeleteFunc(slices.Clone(n.Attr), func(a dom.Attribute) bool { return a.Namespace != "" || a.Key != "href" })
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			visit(c, depth+1)
		}
	}
	visit(n, depth)
	return func() {
		for _, h := range all {
			h.n.Attr = h.attrs
		}
	}
}

// stripTableAncestors removes the class, id and style attributes of the
// elements around the tables under root and returns the function that
// puts them back, nil when none of them has one.
func stripTableAncestors(root *dom.Node) func() {
	type held struct {
		n     *dom.Node
		attrs []dom.Attribute
	}
	var all []held
	seen := map[*dom.Node]bool{}
	var visit func(n *dom.Node, depth int)
	visit = func(n *dom.Node, depth int) {
		if depth > maxChunkDepth {
			return
		}
		if n.Type == dom.ElementNode && n.DataAtom == atom.Table {
			for p := n.Parent; p != nil && !seen[p]; p = p.Parent {
				seen[p] = true
				kept := slices.DeleteFunc(slices.Clone(p.Attr), func(a dom.Attribute) bool {
					return a.Namespace == "" && (a.Key == "class" || a.Key == "id" || a.Key == "style")
				})
				if len(kept) != len(p.Attr) {
					all = append(all, held{p, p.Attr})
					p.Attr = kept
				}
			}
			return
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			visit(c, depth+1)
		}
	}
	visit(root, 0)
	if len(all) == 0 {
		return nil
	}
	return func() {
		for _, h := range all {
			h.n.Attr = h.attrs
		}
	}
}

// inTable reports whether n is a table or inside one.
func inTable(n *dom.Node) bool {
	for depth := 0; n != nil && depth <= maxChunkDepth; n, depth = n.Parent, depth+1 {
		if n.Type == dom.ElementNode && n.DataAtom == atom.Table {
			return true
		}
	}
	return false
}

// attrOf returns the value of the attribute key of n, "" when absent.
func attrOf(n *dom.Node, key string) string {
	for _, a := range n.Attr {
		if a.Namespace == "" && a.Key == key {
			return a.Val
		}
	}
	return ""
}

// styles returns the author's and the user agent's style of the element
// n, nil when the chunk has no styling or n none.
func (c *chunkCSS) styles(n *dom.Node) (auth, base *css.Style) {
	if c == nil || n == nil {
		return nil, nil
	}
	a, b := c.auth.Style(n), c.base.Style(n)
	switch {
	case c.cells != nil && inTable(n):
		a = c.cells.Style(n)
	case c.plain[n]:
		a = c.classP.Style(n)
	}
	if a == nil || b == nil {
		return nil, nil
	}
	return a, b
}

// authorRun returns the run properties the author's styling gives the
// text of the element n, by the properties text inherits: the font
// family, size, weight and style, and the colour; nil for none. They
// override what Word's import of the element gives its runs, but in a
// heading of a level the document's own heading style styles: there the
// values the heading's own rules set (h1 { font-size: 15pt }) are left
// to the document's style, and those the heading inherits stand.
//
// # Corpus evidence
//
//   - poi/docx: stress012's paragraphs print in Georgia 11 #333, the
//     family and size of the body's .cke_editable rule and the colour of
//     the body rule; its h1 in Arial Bold 15, its h4 in Georgia Bold
//     Italic 15, its h5 in Georgia Italic 13 (font-weight: normal), its
//     links #0782C1 (the a rule). The document has no styles part.
//   - probe, docx: a chunk's h1 of Arial 15 under a body of colour #333
//     prints in the document's Heading 1, Calibri 16, in #333.
func (hb *htmlBody) authorRun(n *dom.Node) []*ooxml.Element {
	a, b := hb.css.styles(n)
	if a == nil {
		return nil
	}
	// A property the heading's own rules set has the heading's value on n
	// and another value on the heading's parent.
	var ownFamily, ownSize, ownBold, ownItalic, ownColor bool
	if h := hb.heading; h != nil {
		hs, _ := hb.css.styles(h)
		ps, _ := hb.css.styles(h.Parent)
		if hs != nil && ps != nil {
			ownFamily = slices.Equal(a.FontFamilies, hs.FontFamilies) && !slices.Equal(hs.FontFamilies, ps.FontFamilies)
			ownSize = a.FontSize == hs.FontSize && hs.FontSize != ps.FontSize
			ownBold = a.FontWeight == hs.FontWeight && hs.FontWeight != ps.FontWeight
			ownItalic = a.FontStyle == hs.FontStyle && hs.FontStyle != ps.FontStyle
			ownColor = a.Color == hs.Color && hs.Color != ps.Color
		}
	}
	var out []*ooxml.Element
	if !slices.Equal(a.FontFamilies, b.FontFamilies) && !ownFamily {
		if f := wordFamily(a.FontFamilies); f != "" {
			out = append(out, hb.el("rFonts", "ascii", f, "hAnsi", f, "cs", f))
		}
	}
	if a.FontSize != b.FontSize && a.FontSize > 0 && !ownSize {
		// ST_HpsMeasure, half-points (17.3.2.38); fits int: clamped.
		hp := strconv.Itoa(int(math.Round(min(a.FontSize, maxFontSize) * 2)))
		out = append(out, hb.el("sz", "val", hp), hb.el("szCs", "val", hp))
	}
	if bold := a.FontWeight >= 600; bold != (b.FontWeight >= 600) && !ownBold {
		v := onOff(bold)
		out = append(out, hb.el("b", "val", v), hb.el("bCs", "val", v))
	}
	if italic := a.FontStyle != css.FontNormal; italic != (b.FontStyle != css.FontNormal) && !ownItalic {
		v := onOff(italic)
		out = append(out, hb.el("i", "val", v), hb.el("iCs", "val", v))
	}
	if a.Color != b.Color && a.Color.A > 0 && !ownColor {
		out = append(out, hb.el("color", "val", hexColor(a.Color)))
	}
	return out
}

// ownRun returns the run properties the author's styling of the inline
// element n gives the text inside it, by the properties text does not
// inherit but shows: its background as shading (17.3.2.32 shd) and its
// text decoration lines; nil for none.
//
// # Corpus evidence
//
//   - poi/docx: stress012's spans of background-color rgb(211, 211, 211),
//     rgb(0, 255, 0) and rgb(255, 255, 0) are shaded runs.
func (hb *htmlBody) ownRun(n *dom.Node) []*ooxml.Element {
	a, b := hb.css.styles(n)
	if a == nil {
		return nil
	}
	var out []*ooxml.Element
	if a.BackgroundColor != b.BackgroundColor && a.BackgroundColor.A > 0 {
		out = append(out, hb.el("shd", "val", "clear", "color", "auto", "fill", hexColor(a.BackgroundColor)))
	}
	if under := a.TextDecoration&css.Underline != 0; under != (b.TextDecoration&css.Underline != 0) && under {
		out = append(out, hb.el("u", "val", "single"))
	}
	if strike := a.TextDecoration&css.LineThrough != 0; strike != (b.TextDecoration&css.LineThrough != 0) && strike {
		out = append(out, hb.el("strike"))
	}
	return out
}

// onOff returns the ST_OnOff value of v.
func onOff(v bool) string {
	if v {
		return "1"
	}
	return "0"
}

// hexColor returns c as the hexadecimal RRGGBB of ST_HexColorRGB, its
// alpha left out.
func hexColor(c css.Color) string {
	ch := func(v float64) int { return int(math.Round(max(0, min(1, v)) * 255)) }
	return fmt.Sprintf("%02X%02X%02X", ch(c.R), ch(c.G), ch(c.B))
}

// wordFamily returns the face Word sets for the CSS family list fams: the
// first family that is not a generic one, else the face Word maps the
// first generic family to (serif Times New Roman, sans-serif Arial,
// monospace Courier New), "" for none.
//
// # Corpus evidence
//
//   - poi/docx: stress012's table cells, of font-family: sans-serif,
//     Arial, Verdana, "Trebuchet MS", print in Arial; its paragraphs, of
//     georgia, serif, in Georgia.
func wordFamily(fams []string) string {
	generic := ""
	for _, f := range fams {
		switch strings.ToLower(f) {
		case "serif":
			generic = cmp.Or(generic, "Times New Roman")
		case "sans-serif", "system-ui", "ui-sans-serif":
			generic = cmp.Or(generic, "Arial")
		case "monospace", "ui-monospace":
			generic = cmp.Or(generic, "Courier New")
		case "cursive", "fantasy", "math", "emoji", "fangsong", "ui-serif", "ui-rounded", "":
		default:
			return strings.Trim(f, `"'`)
		}
	}
	return generic
}

// twips returns the length v points in twips, clamped to the longest page
// side: fits int.
func twips(v float64) int {
	return int(math.Round(max(-office.MaxPageSide, min(v, office.MaxPageSide)) * 20))
}

// movedLength returns, in twips, the length a where the author's styling
// moves it from the user agent's b, and whether it does: a length in
// points alone, a negative one read as zero.
func movedLength(a, b css.Dimension) (int, bool) {
	if a == b || a.Kind != css.Points {
		return 0, false
	}
	return twips(max(0, a.Value)), true
}

// margins returns the space before and after the open paragraph, in
// twips: the margins of its element where the author's styling sets
// them, else Word's import's; -1 for what the paragraph's style decides.
// The margins of a heading the document's own heading style styles are
// that style's.
//
// # Corpus evidence
//
//   - probe, docx: altchunk-next-h1-font-rule.docx and
//     altchunk-next-h1-bare-rule.docx, printed by Word for the web: under
//     a heading 1 style of 12 points before, a chunk's h1 of
//     h1{margin:6px 0} prints 24.2 and 26.5 points below the host
//     paragraph before it, as the h1 of a chunk with no sheet does.
func (hb *htmlBody) margins() (before, after int) {
	before, after = hb.mt, hb.mb
	if !hb.own || hb.from == hb.heading {
		return before, after
	}
	a, b := hb.css.styles(hb.from)
	if a == nil {
		return before, after
	}
	if v, ok := movedLength(a.Margin[css.Top], b.Margin[css.Top]); ok {
		before = v
	}
	if v, ok := movedLength(a.Margin[css.Bottom], b.Margin[css.Bottom]); ok {
		after = v
	}
	return before, after
}

// contain walks the block container n through kids: the margins and
// padding the author's styling gives its sides indent the paragraphs
// inside it, and its top and bottom margins collapse with theirs.
//
// # Corpus evidence
//
//   - poi/docx: stress012's body, of margin: 20px, sets every paragraph
//     15 points in from both margins: the text starts at 87, and its
//     right-aligned heading ends at 525.2 on a page whose margins are at
//     72 and 540.
//   - probe, docx: altchunk-edges2.docx, printed by Word for the web: a
//     chunk of body{margin:20px} sets its two p 15 points in, the first
//     15 points below the host paragraph before it, and the host
//     paragraph after it 15 points below the last, where a p alone
//     spaces 14.
//   - probe, docx: altchunk-next-ghost.docx, printed by Word for the web:
//     a chunk holding a div alone, with no margin of the author's, prints
//     its text with the 8 points after of the document's Normal style
//     above the host paragraph after it.
func (hb *htmlBody) contain(n *dom.Node, kids func()) {
	keepIndent, keepBox := hb.indent, hb.box
	hb.box = n
	a, b := hb.css.styles(n)
	var mb int
	if a != nil {
		for i, side := range [2]css.Side{css.Left, css.Right} {
			m, _ := movedLength(a.Margin[side], b.Margin[side])
			p, _ := movedLength(a.Padding[side], b.Padding[side])
			hb.indent[i] += m + p
		}
		if v, ok := movedLength(a.Margin[css.Top], b.Margin[css.Top]); ok {
			hb.pending = max(hb.pending, v)
		}
		mb, _ = movedLength(a.Margin[css.Bottom], b.Margin[css.Bottom])
	}
	last := hb.last
	kids()
	hb.flush()
	if hb.last != nil && hb.last != last && mb > 0 && mb > hb.after {
		// The bottom margin collapses with the space after the last
		// paragraph inside: it takes the larger, the chunk's last
		// paragraph too.
		setChild(hb, hb.last, "spacing", "after", strconv.Itoa(mb))
		setChild(hb, hb.last, "spacing", "afterAutospacing", "0")
		hb.after = mb
	} else {
		hb.pending = max(hb.pending, mb)
	}
	hb.indent, hb.box = keepIndent, keepBox
}

// paraStyle sets the paragraph properties of the open paragraph by the
// author's styling and the paragraphs before it: its space before
// collapses with the space after the paragraph before it and the margins
// pending, as adjoining margins collapse (CSS 2.1, 8.3.1), and is marked
// automatic where it is the import's [webSpacing]. The layout keeps the
// larger of the two spaces, but in a document that adds them
// (doNotUseHTMLParagraphAutoSpacing) the space before keeps only what
// passes the space after. Its line height, alignment, first-line indent
// and side indents come from its element, or from its container's
// inherited properties for a paragraph a container opens for its text.
//
// A line-height of a length is a least line height (17.3.1.33 spacing,
// lineRule atLeast), of a number a multiple of single spacing.
//
// # Corpus evidence
//
//   - poi/docx: stress012's paragraphs of margin: 8px 0 print 6 points
//     apart (18.5 between baselines of 12.5-point lines), its h1 of
//     margin: 10px 0 7.5 points above the paragraph after it, an h2 of
//     margin: 8px 0 after an h1 24.0 points below it (3.18 + 7.5 +
//     13.24), not 6 more; its headings of line-height: 16pt print
//     Georgia 15 lines 17 points apart and Georgia 13 lines 16 apart; its
//     h3 of text-align: right ends at the right indent.
//   - probe, docx: altchunk-edges.docx, printed by Word for the web: the
//     first p of an HTML chunk that opens the document sits on the top
//     margin, its 14 points before dropped as automatic spacing is at the
//     start of a document; between host paragraphs stating no space, the
//     same chunk's first p is 14 points below the one before it and its
//     last p 14 points above the one after it.
//   - probe, docx: an h2 of margin: 4px after a p of margin: 8px 0, and
//     a p of 8px after it, print the p 6 points below the h2, the larger
//     space, not 3.
func (hb *htmlBody) paraStyle() {
	pPr := hb.cur.Children[0]
	before, after := hb.margins()
	if before >= 0 || hb.pending > 0 {
		v := max(before, hb.pending)
		if hb.d.settings.addSpacing && hb.after > 0 {
			// The layout adds the two spaces there: the collapse is
			// made here.
			v = max(0, v-hb.after)
		}
		setChild(hb, pPr, "spacing", "before", strconv.Itoa(v))
		if v == webSpacing && before == hb.mt {
			setChild(hb, pPr, "spacing", "beforeAutospacing", "1")
		}
	}
	if after >= 0 {
		setChild(hb, pPr, "spacing", "after", strconv.Itoa(after))
		if hb.mb == webSpacing && after == hb.mb {
			setChild(hb, pPr, "spacing", "afterAutospacing", "1")
		}
	}
	hb.after, hb.pending, hb.last = after, 0, pPr
	a, b := hb.css.styles(hb.from)
	left, right := hb.indent[0], hb.indent[1]
	if a != nil {
		if hb.own {
			m, _ := movedLength(a.Margin[css.Left], b.Margin[css.Left])
			p, _ := movedLength(a.Padding[css.Left], b.Padding[css.Left])
			left += m + p
			m, _ = movedLength(a.Margin[css.Right], b.Margin[css.Right])
			p, _ = movedLength(a.Padding[css.Right], b.Padding[css.Right])
			right += m + p
		}
		if a.LineHeight != b.LineHeight {
			switch a.LineHeight.Kind { //nolint:exhaustive // normal keeps the style's spacing
			case css.Points:
				setChild(hb, pPr, "spacing", "line", strconv.Itoa(max(1, twips(a.LineHeight.Value))))
				setChild(hb, pPr, "spacing", "lineRule", "atLeast")
			case css.Number:
				// fits int: a multiple of a 240th of a line, clamped.
				setChild(hb, pPr, "spacing", "line", strconv.Itoa(int(math.Round(max(0.01, min(a.LineHeight.Value, 100))*240))))
				setChild(hb, pPr, "spacing", "lineRule", "auto")
			}
		}
		if a.TextAlign != b.TextAlign {
			if jc := wordAlign(a.TextAlign, a.Direction); jc != "" {
				setChild(hb, pPr, "jc", "val", jc)
			}
		}
		if a.TextIndent != b.TextIndent && a.TextIndent.Kind == css.Points {
			if v := twips(a.TextIndent.Value); v >= 0 {
				setChild(hb, pPr, "ind", "firstLine", strconv.Itoa(v))
			} else {
				setChild(hb, pPr, "ind", "hanging", strconv.Itoa(-v))
			}
		}
	}
	if ind := pPr.Child(w, "ind"); left != 0 && (ind == nil || !hasAttr(ind, "left")) {
		setChild(hb, pPr, "ind", "left", strconv.Itoa(left))
	}
	if right != 0 {
		setChild(hb, pPr, "ind", "right", strconv.Itoa(right))
	}
}

// wordAlign returns the ST_Jc value of the CSS text alignment ta in the
// direction dir, "" for one Word's default stands for.
func wordAlign(ta css.TextAlign, dir css.Direction) string {
	switch ta { //nolint:exhaustive // the others keep the default
	case css.AlignLeft:
		return "left"
	case css.AlignRight:
		return "right"
	case css.AlignStart, css.AlignEnd:
		if (ta == css.AlignEnd) != (dir == css.RTL) {
			return "right"
		}
		return "left"
	case css.AlignCenter:
		return "center"
	case css.AlignJustify, css.AlignJustifyAll:
		return "both"
	}
	return ""
}

// setChild sets the attribute key of the child local of e to val, adding
// the child when e has none.
func setChild(hb *htmlBody, e *ooxml.Element, local, key, val string) {
	c := e.Child(w, local)
	if c == nil {
		c = hb.el(local)
		with(e, c)
	}
	for i, a := range c.Attrs {
		if a.Name.Local == key {
			c.Attrs[i].Value = val
			return
		}
	}
	c.Attrs = append(c.Attrs, xml.Attr{Name: xml.Name{Space: w, Local: key}, Value: val})
}

// maxColSpan caps the columns an HTML cell spans, the HTML Standard's own
// limit (4.9.11, colspan clamped to 1000).
const maxColSpan = 1000

// tableProps returns the table properties of the HTML table n: its
// width, the borders the author's styling or its border attribute give
// it, its cell spacing in the separated borders model (half the CSS
// border spacing: Word keeps the spacing on each side of a cell,
// 17.4.45 tblCellSpacing), and the indent of its containers. A table in
// the separated model keeps a cell spacing of at least a twip, so that
// the table's borders and its cells' are drawn apart, a 3-D border in
// Word's two shades, as Word draws a table of cellspacing="0": a table
// of no cell spacing would collapse them into one line.
//
// # Corpus evidence
//
//   - poi/docx: stress012's tables of style="width:647px" print 485.25
//     points wide, starting at the body's 15-point indent; of border="1"
//     and cellspacing="0", with 0.75-point 3-D borders (outset around the
//     table, inset around each cell) and no space between the cells.
//   - probe, docx: a table of border="1" and cellspacing="0" prints its
//     own border and each cell's side by side, 0.75 points each, the
//     table's FFFFE1 on its top and left and A0A0A0 on its bottom and
//     right, each cell's the other way round; of border="3" and
//     cellspacing="4", a 2.25-point table border and 0.75-point cell
//     borders in the same shades, the cells 3 points apart.
//   - litho/docx: altchunks's table of no border attribute and cells of
//     border: 1px solid prints no border of its own, each cell boxed
//     apart from the next by HTML's default 2-pixel spacing.
func (hb *htmlBody) tableProps(n *dom.Node) []*ooxml.Element {
	out := []*ooxml.Element{hb.el("tblW", "w", "0", "type", "auto")}
	a, b := hb.css.styles(n)
	if a != nil {
		if kind, v := cssWidth(a.Width, b.Width); kind != "" {
			out[0] = hb.el("tblW", "w", v, "type", kind)
		}
		if borders := hb.borders("tblBorders", a, b); borders != nil {
			out = append(out, borders)
		}
		if a.BorderCollapse == css.SeparateBorders {
			out = append(out, hb.el("tblCellSpacing", "w", strconv.Itoa(max(1, twips(a.BorderSpacing[0]/2))), "type", "dxa"))
		}
	}
	if hb.indent[0] != 0 {
		out = append(out, hb.el("tblInd", "w", strconv.Itoa(hb.indent[0]), "type", "dxa"))
	}
	return out
}

// cellProps returns the cell properties of the HTML cell c and the least
// height its styling asks of its row, in twips: its width, the columns
// it spans, its borders and padding where the author's styling or the
// table's attributes set them, and its vertical alignment, centred by
// default as HTML centres a cell's content (td and th inherit
// vertical-align: middle from their row).
//
// # Corpus evidence
//
//   - poi/docx: stress012's cells of style="width:95px" and the like are
//     71.25 points wide; its first row's cells of height:73px make a row
//     54.75 points high; a cell's one line prints centred in a row two
//     lines high; cellpadding="0" leaves no margin in its cells; a cell
//     of colspan="2" spans two columns.
func (hb *htmlBody) cellProps(c *dom.Node) (*ooxml.Element, int) {
	tcPr := hb.el("tcPr")
	if span, err := intconv.Atoi(strings.TrimSpace(attrOf(c, "colspan"))); err == nil && span > 1 {
		with(tcPr, hb.el("gridSpan", "val", strconv.Itoa(min(span, maxColSpan))))
	}
	a, b := hb.css.styles(c)
	if a == nil {
		return tcPr, 0
	}
	if kind, v := cssWidth(a.Width, b.Width); kind != "" {
		tcPr.Children = append([]*ooxml.Element{hb.el("tcW", "w", v, "type", kind)}, tcPr.Children...)
	}
	if borders := hb.borders("tcBorders", a, b); borders != nil {
		with(tcPr, borders)
	}
	var mar []*ooxml.Element
	for _, side := range [4]css.Side{css.Top, css.Left, css.Bottom, css.Right} {
		if a.Padding[side] != b.Padding[side] && a.Padding[side].Kind == css.Points {
			mar = append(mar, hb.el(sideNames[side], "w", strconv.Itoa(twips(max(0, a.Padding[side].Value))), "type", "dxa"))
		}
	}
	if len(mar) > 0 {
		with(tcPr, with(hb.el("tcMar"), mar...))
	}
	switch a.VerticalAlign.Kind { //nolint:exhaustive // the others align to the top
	case css.Middle:
		with(tcPr, hb.el("vAlign", "val", "center"))
	case css.AlignBottom, css.TextBottom:
		with(tcPr, hb.el("vAlign", "val", "bottom"))
	}
	height := 0
	if a.Height != b.Height && a.Height.Kind == css.Points {
		height = twips(max(0, a.Height.Value))
	}
	return tcPr, height
}

// rowHeight returns the least height the styling of the HTML row r asks,
// in twips, 0 for none.
func (hb *htmlBody) rowHeight(r *dom.Node) int {
	a, b := hb.css.styles(r)
	if a == nil || a.Height == b.Height || a.Height.Kind != css.Points {
		return 0
	}
	return twips(max(0, a.Height.Value))
}

// sideNames names the sides of a box as WordprocessingML border and
// margin elements do.
var sideNames = [4]string{css.Top: "top", css.Right: "right", css.Bottom: "bottom", css.Left: "left"}

// cssWidth returns the ST_TblWidth type and value of the CSS width a
// where the author's styling moves it from b: dxa for points, pct for a
// percentage in fiftieths of a percent; "" for none.
func cssWidth(a, b css.Dimension) (kind, val string) {
	if a == b {
		return "", ""
	}
	switch a.Kind { //nolint:exhaustive // auto and the content keywords leave the width to the content
	case css.Points:
		return "dxa", strconv.Itoa(twips(max(0, a.Value)))
	case css.Percent:
		// fits int: clamped to ten times the width.
		return "pct", strconv.Itoa(int(math.Round(max(0, min(a.Value, 10)) * 5000)))
	}
	return "", ""
}

// borders returns the element local (tblBorders or tcBorders) of the
// borders the author's styling a gives a table or a cell where it moves
// them from the user agent's b, nil for none. An inset or outset border,
// which the border attribute gives a table and its cells, keeps Word's
// automatic colour, from which Word draws its light and dark sides.
func (hb *htmlBody) borders(local string, a, b *css.Style) *ooxml.Element {
	var sides []*ooxml.Element
	for _, side := range [4]css.Side{css.Top, css.Left, css.Bottom, css.Right} {
		bd := a.Border[side]
		if bd == b.Border[side] || bd.Width <= 0 {
			continue
		}
		val := ""
		switch bd.Style { //nolint:exhaustive // none and hidden draw nothing
		case css.Solid:
			val = "single"
		case css.Dotted:
			val = "dotted"
		case css.Dashed:
			val = "dashed"
		case css.Double:
			val = "double"
		case css.Groove:
			val = "threeDEngrave"
		case css.Ridge:
			val = "threeDEmboss"
		case css.Inset:
			val = "inset"
		case css.Outset:
			val = "outset"
		}
		if val == "" {
			continue
		}
		// ST_EighthPointMeasure, 2 to 96 (17.18.2); fits int: clamped.
		sz := strconv.Itoa(int(math.Round(max(2, min(bd.Width*8, 96)))))
		color := "auto"
		if val != "inset" && val != "outset" && bd.Color.A > 0 {
			color = hexColor(bd.Color)
		}
		sides = append(sides, hb.el(sideNames[side], "val", val, "sz", sz, "space", "0", "color", color))
	}
	if len(sides) == 0 {
		return nil
	}
	return with(hb.el(local), sides...)
}
