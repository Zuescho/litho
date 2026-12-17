package docx

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	dom "golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"github.com/gotenberg/litho/pkg/internal/css"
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
// computes with the user agent sheet alone (base). A property whose two
// values differ on an element is one the author set on it or on an
// ancestor it inherits from; where they are equal Word's own import of
// the element stands. Nothing is fetched: a link element and an @import
// load no sheet.
type chunkCSS struct {
	auth, base *css.Computed
}

// chunkCascade computes the styling of the HTML chunk root, nil when it
// cannot: a cascade past its step budget is reported and the chunk takes
// Word's import alone.
//
// Word's import is not a print: the sheets are read for a screen, as the
// chunk shows in Word.
func (d *document) chunkCascade(root *dom.Node) *chunkCSS {
	ua := css.Sheet{Sheet: css.HTMLUserAgent(), Origin: css.UserAgent}
	sheets := []css.Sheet{ua}
	read := 0
	var visit func(n *dom.Node, depth int)
	visit = func(n *dom.Node, depth int) {
		if depth > maxChunkDepth || d.ctx.Err() != nil {
			return
		}
		if n.Type == dom.ElementNode && n.Namespace == "" && n.DataAtom == atom.Style {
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
			sheets = append(sheets, css.Sheet{Sheet: s, Origin: css.Author, Owner: n})
			return
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			visit(c, depth+1)
		}
	}
	visit(root, 0)
	media := css.Media{Type: "screen"}
	auth, err := css.NewResolver(media, sheets).Compute(d.ctx, root, css.ComputeOptions{Hints: css.HTMLHints})
	if err == nil {
		// The user agent's styles read no style attribute: the cascade
		// reads them from the tree, so they are set aside while it runs.
		restore := stripStyleAttrs(root, 0)
		var base *css.Computed
		base, err = css.NewResolver(media, []css.Sheet{ua}).Compute(d.ctx, root, css.ComputeOptions{})
		restore()
		if err == nil {
			return &chunkCSS{auth: auth, base: base}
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

// stripStyleAttrs removes the style attributes of the elements under n
// and returns the function that puts them back.
func stripStyleAttrs(n *dom.Node, depth int) func() {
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
		if n.Type == dom.ElementNode && slices.ContainsFunc(n.Attr, func(a dom.Attribute) bool { return a.Namespace == "" && a.Key == "style" }) {
			all = append(all, held{n, n.Attr})
			n.Attr = slices.DeleteFunc(slices.Clone(n.Attr), func(a dom.Attribute) bool { return a.Namespace == "" && a.Key == "style" })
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
	if a == nil || b == nil {
		return nil, nil
	}
	return a, b
}

// authorRun returns the run properties the author's styling gives the
// text of the element n, by the properties text inherits: the font
// family, size, weight and style, and the colour; nil for none. They
// override what Word's import of the element gives its runs.
//
// # Corpus evidence
//
//   - poi/docx: stress012's paragraphs print in Georgia 11 #333, the
//     family and size of the body's .cke_editable rule and the colour of
//     the body rule; its h1 in Arial Bold 15, its h4 in Georgia Bold
//     Italic 15, its h5 in Georgia Italic 13 (font-weight: normal), its
//     links #0782C1 (the a rule).
func (hb *htmlBody) authorRun(n *dom.Node) []*ooxml.Element {
	a, b := hb.css.styles(n)
	if a == nil {
		return nil
	}
	var out []*ooxml.Element
	if !slices.Equal(a.FontFamilies, b.FontFamilies) {
		if f := wordFamily(a.FontFamilies); f != "" {
			out = append(out, hb.el("rFonts", "ascii", f, "hAnsi", f, "cs", f))
		}
	}
	if a.FontSize != b.FontSize && a.FontSize > 0 {
		// ST_HpsMeasure, half-points (17.3.2.38); fits int: clamped.
		hp := strconv.Itoa(int(math.Round(min(a.FontSize, maxFontSize) * 2)))
		out = append(out, hb.el("sz", "val", hp), hb.el("szCs", "val", hp))
	}
	if bold := a.FontWeight >= 600; bold != (b.FontWeight >= 600) {
		v := onOff(bold)
		out = append(out, hb.el("b", "val", v), hb.el("bCs", "val", v))
	}
	if italic := a.FontStyle != css.FontNormal; italic != (b.FontStyle != css.FontNormal) {
		v := onOff(italic)
		out = append(out, hb.el("i", "val", v), hb.el("iCs", "val", v))
	}
	if a.Color != b.Color && a.Color.A > 0 {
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
