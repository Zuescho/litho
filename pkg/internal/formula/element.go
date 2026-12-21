package formula

import (
	"strings"

	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// Element is one element of a formula: a MathML Core element (MathML
// Core, 3) with its attributes, the text of a token, and its children.
//
// A converter builds the tree and does not change it once it hands it to
// [Setter.Layout], which only reads it.
type Element struct {
	// Name is the element's local name in lowercase: math, mrow, mi, mn,
	// mo, mtext, ms, mspace, mfrac, msqrt, mroot, msub, msup, msubsup,
	// munder, mover, munderover, mmultiscripts, mprescripts, mtable, mtr,
	// mtd, mpadded, mphantom, mstyle, merror, semantics or maction. A name
	// outside that list is laid out as an mrow, as MathML Core, 4.1 lays
	// out an unknown MathML element.
	Name string
	// Attrs are the element's attributes in source order, their names in
	// lowercase. Values are as the source writes them: the layout trims
	// and compares them as MathML Core says of each.
	Attrs []Attr
	// Text is the text of a token element (mi, mn, mo, mtext, ms), its
	// white space collapsed by the layout as CSS white-space: normal
	// does. Other elements ignore it.
	Text string
	// Children are the element's children in source order.
	Children []*Element
	// Style, when not nil, is the element's computed style, as a CSS
	// cascade gave it. nil derives it from the parent's style by the
	// user agent stylesheet of MathML Core (Appendix A) and the
	// element's attributes, which is what a converter without CSS needs.
	Style *Style
}

// Attr is one attribute of an [Element].
type Attr struct {
	Name, Value string
}

// Attr returns the value of the attribute name, and whether the element
// has it.
func (e *Element) Attr(name string) (string, bool) {
	for _, a := range e.Attrs {
		if a.Name == name {
			return a.Value, true
		}
	}
	return "", false
}

// attrIs reports whether the attribute name is an ASCII case-insensitive
// match to value, leading and trailing white space aside (MathML Core,
// 2.1.2: booleans and keywords compare without case).
func (e *Element) attrIs(name, value string) bool {
	v, ok := e.Attr(name)
	return ok && strings.EqualFold(strings.TrimSpace(v), value)
}

// Style is the computed style of an [Element]: what the layout reads of
// the CSS properties that apply to MathML (MathML Core, 2.2.2 and 4).
// Lengths are in points.
type Style struct {
	// Families are the font families in preference order, as
	// [text.Style.Families] takes them; the first available font, the
	// face they match, gives the MATH table (MathML Core, 5).
	Families []string
	// Size is the font size, positive.
	Size float64
	// Weight is the CSS font weight, 400 for normal.
	Weight int
	// Italic asks for an italic face.
	Italic bool
	// Lang is the BCP 47 language of the text, "" when unknown.
	Lang string
	// Fallback picks the face of a character the first available font
	// lacks.
	Fallback text.Fallback
	// Color paints the text, the fraction bars and the radical's
	// overbar.
	Color typeset.Color
	// Background fills the element's border box; transparent fills
	// nothing.
	Background typeset.Color
	// Display is math-style: normal, false for compact (MathML Core,
	// 4.3).
	Display bool
	// Cramped is math-shift: compact, false for normal (MathML Core,
	// 4.4).
	Cramped bool
	// Depth is the computed math-depth (MathML Core, 4.5).
	Depth int
	// MathAuto is text-transform: math-auto (MathML Core, 4.2): a token
	// of one character found in the italic mappings is drawn as its
	// mathematical italic form.
	MathAuto bool
	// FontVariants reads mathvariant as a font style, the reading of
	// MathML 3, 3.2.2 and 3.3.4.2, in place of MathML Core's 4.2:
	// normal, italic, bold and bold-italic on any element set the weight
	// and slant of its text and its descendants', and a token math-auto
	// would draw as a Mathematical Alphanumeric Symbol is drawn in the
	// italic face of its families. The other values change nothing.
	// LibreOffice Math draws formulas so; MathML Core and Chromium do
	// not, and the HTML converter leaves it off.
	FontVariants bool
	// OperatorFamilies, when not empty, are the families an mo element's
	// text is drawn in, before Families, which take the characters they
	// lack. LibreOffice Math draws its operators in a font of their own.
	OperatorFamilies []string
	// ScriptScale is the factor one step of math-depth scales the font
	// size by when the first available font has no MATH table, in (0, 1];
	// 0 takes MathML Core's 0.71 (4.5).
	ScriptScale float64
	// Hidden is visibility: hidden: the element keeps its box and paints
	// nothing.
	Hidden bool
	// RTL is direction: rtl: the element's children are placed from the
	// right (MathML Core, 3.1.1, the inline offset of a child box).
	RTL bool
	// Padding, Border and Margin are the widths of each side, indexed
	// top, right, bottom, left (MathML Core, 3.1.2).
	Padding, Border, Margin [4]float64
	// BorderColor paints each side's border.
	BorderColor [4]typeset.Color
	// ScriptKerning moves a script toward its base by the math kerning of
	// the MATH table's MathKernInfo when both are single glyphs, as the
	// OpenType MATH table describes it for subscripts and superscripts.
	// MathML Core defines no math kerning and Chromium applies none; the
	// HTML converter leaves it off.
	ScriptKerning bool
	// Distances, when not nil, lays the formula out by font boxes and
	// fixed distances where its first available font has no MATH table;
	// nil takes MathML Core's fallbacks there. The HTML converter leaves
	// it nil.
	Distances *Distances
	// Enclose, when not nil, draws the notations of menclose by its
	// measures (MathML 4, 3.3.9); nil lays menclose out as an mrow, as
	// MathML Core and Chromium do, and the HTML converter leaves it so.
	Enclose *Enclosure
	// Width and Height, when HasWidth and HasHeight are set, size the
	// element's content box in place of its math content box (MathML
	// Core, 3.1.2): the CSS width and height of the element.
	Width, Height       float64
	HasWidth, HasHeight bool
}

// Sides of the [Style] edge arrays.
const (
	top = iota
	right
	bottom
	left
)

// AltText returns the alternate description of the formula root: its
// alttext attribute when it has one that is not blank (MathML Core,
// 2.1.1), else the text of its tokens in reading order, one space
// between two tokens. The children of semantics and maction past the
// first, and the content of mphantom, which no layout draws, are left
// out (MathML Core, 3.3.7).
func AltText(root *Element) string {
	return AltTextJoining(root, nil)
}

// AltTextJoining returns [AltText] of root, a token read right after the
// token before it with no space between when join, if not nil, reports
// the two read as one word.
func AltTextJoining(root *Element, join func(prev, next *Element) bool) string {
	if root == nil {
		return ""
	}
	if v, ok := root.Attr("alttext"); ok && strings.TrimSpace(v) != "" {
		return strings.Join(strings.Fields(v), " ")
	}
	var words []string
	var prev *Element
	var walk func(e *Element, depth int)
	walk = func(e *Element, depth int) {
		if depth > MaxDepth || e.Name == "mphantom" {
			return
		}
		if isToken(e.Name) {
			if t := strings.Join(strings.Fields(e.Text), " "); t != "" {
				if join != nil && prev != nil && len(words) > 0 && join(prev, e) {
					words[len(words)-1] += t
				} else {
					words = append(words, t)
				}
				prev = e
			}
			return
		}
		// Any other element, a space among them, parts two words.
		prev = nil
		for i, c := range e.Children {
			if i > 0 && (e.Name == "semantics" || e.Name == "maction") {
				break
			}
			walk(c, depth+1)
		}
		prev = nil
	}
	walk(root, 0)
	return strings.Join(words, " ")
}

// isToken reports the token elements, whose content is text (MathML
// Core, 3.2).
func isToken(name string) bool {
	switch name {
	case "mi", "mn", "mo", "mtext", "ms":
		return true
	}
	return false
}
