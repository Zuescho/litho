package layout

import (
	"strings"
	"unicode"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// boxKind says what a [box] is.
type boxKind uint8

const (
	// kindBlock is a block container: a block, a list item, an inline
	// block, a float, or an anonymous block wrapping inline content.
	kindBlock boxKind = iota
	// kindInline is a non-replaced inline box.
	kindInline
	// kindText is a run of characters inside an inline formatting context.
	kindText
	// kindBreak is a forced line break.
	kindBreak
	// kindReplaced is a replaced box, inline-level or block-level.
	kindReplaced
)

// link is the target of an Href subtree.
type link struct {
	href string
	// elem is the Link structure element of the subtree, nil when it has
	// none.
	elem *typeset.StructElem
	// node is the node the Href sits on.
	node *Node
	// contents caches [link.describe], and described reports it is set.
	contents  string
	described bool
	// comment, when set, makes the region the box of a line of the text a
	// comment covers, or its point when point is set, rather than a link
	// (Node.Comment): elem is then its Annot element.
	comment *typeset.Comment
	point   bool
	// to, when set, is the target of a link of a frame's document to a
	// part of that document the frame shows: a place in the flow, and
	// toElem the structure element there, nil for none
	// ([painter.embedded]). href is then empty.
	to     *typeset.Point
	toElem *typeset.StructElem
}

// maxLinkContents bounds the characters of a link's description. Anti-DoS
// guard, not spec-mandated: ISO 14289-1, 7.18.5 asks for a description, and
// a link wrapping a whole section would otherwise copy its text into every
// annotation of every page it crosses; a sentence of the text says what
// the link is.
const maxLinkContents = 1000

// describe returns the description of the link for a reader who cannot see
// it (typeset.Link Contents): the node's Alt, else the text it shows, white
// space collapsed and cut at [maxLinkContents] characters, a picture's Alt
// standing for the picture, else the target.
func (l *link) describe() string {
	if l.described {
		return l.contents
	}
	l.described = true
	if l.node == nil {
		l.contents = l.href
		return l.contents
	}
	if l.node.Alt != "" {
		l.contents = l.node.Alt
		return l.contents
	}
	var sb strings.Builder
	n := 0
	space := false
	put := func(s string) {
		for _, r := range s {
			if n >= maxLinkContents {
				return
			}
			if unicode.IsSpace(r) {
				space = sb.Len() > 0
				continue
			}
			if space {
				sb.WriteByte(' ')
				n++
				space = false
			}
			sb.WriteRune(r)
			n++
		}
	}
	stack := []*Node{l.node}
	for len(stack) > 0 && n < maxLinkContents {
		c := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		switch c.Kind {
		case Text:
			put(c.Text)
		case Replaced:
			put(" " + c.Alt + " ")
		case Element, LineBreak:
		}
		for i := len(c.Children) - 1; i >= 0; i-- {
			stack = append(stack, c.Children[i])
		}
	}
	l.contents = sb.String()
	if l.contents == "" {
		l.contents = l.href
	}
	return l.contents
}

// deco is one text decoration a box draws on its text (CSS 2.1, 16.3.1):
// the lines, colour, style, thickness and underline offset of the
// decorating box (CSS Text Decoration 4, 2 and 3).
type deco struct {
	// origin is the decorating box, size its font size: the decoration
	// keeps one thickness, and an underline one position, across all the
	// text it decorates on a line (CSS Text Decoration 3, 2.5).
	origin *box
	size   float64
	lines  css.TextDecoration
	color  css.Color
	style  css.DecorationStyle
	// thick is the thickness in points, autoThickness or fromFont.
	thick float64
	// under is the decorating box's text-underline-position.
	under css.UnderlinePosition
	// offset is the underline offset below the baseline in points, valid
	// when hasOffset.
	offset    float64
	hasOffset bool
	// office is the decorating box's Office underline kind and unit the
	// length its pattern is measured in, in points, 0 for the
	// decoration's thickness ([css.Office.OfficeUnderline]). They sit in
	// hasOffset's padding: a deco is allocated per decorating box. line
	// is how its underline joins those of the runs beside it
	// ([css.Office.OfficeUnderlineLine]), in the same padding.
	office css.OfficeUnderline
	line   css.OfficeUnderlineLine
	unit   float32
	// through is the line-through's top above the baseline and
	// throughThick its thickness, in points, valid when throughThick is
	// positive ([css.Style.LineThroughOffset]).
	through, throughThick float64
}

// The keyword thicknesses of a [deco].
const (
	autoThickness = -1
	fromFont      = -2
)

// newDeco returns the decoration the box origin of style st draws on its
// text.
func newDeco(origin *box, st *css.Style) deco {
	size := min(max(clamp(st.FontSize), 0), maxFontSize)
	d := deco{origin: origin, size: size, lines: st.TextDecoration, color: st.DecorationColor(), style: st.TextDecorationStyle, thick: autoThickness, under: st.TextUnderlinePosition}
	switch t := st.TextDecorationThickness; t.Kind {
	case css.Points, css.Percent, css.Calc:
		d.thick = max(resolve(t, size), 0)
	case css.Normal:
		d.thick = fromFont
	case css.Auto, css.None, css.Number, css.FlexContent, css.MinContent, css.MaxContent, css.FitContent, css.FitContentOf, css.Stretch:
	}
	if o := st.TextUnderlineOffset; o.IsLength() {
		d.offset, d.hasOffset = resolve(o, size), true
	}
	if t := st.LineThroughThickness; t > 0 {
		d.through, d.throughThick = float64(st.LineThroughOffset), float64(t)
	}
	d.line = st.OfficeUnderlineLine
	if st.OfficeUnderline != css.OfficeUnderlineNone || d.line != css.OfficeLineNone {
		d.office = st.OfficeUnderline
		if u := st.OfficeUnderlineUnit; u > 0 && u < maxFontSize {
			d.unit = u
		}
	}
	return d
}

// box is one box of the box tree: generated once from the content tree,
// laid out as many times as the engine needs, and painted once.
type box struct {
	node *Node
	// chain is what the box paints as a link of a chain of linked boxes,
	// nil for none (chain.go).
	chain *chainLink
	// clipExact reports a table cell whose rows are all of an exact
	// height: it clips its content to its padding box
	// (css.Office.ExactHeight).
	// clipOpen marks one of a row of css.Office.ExactOpenSides: it clips
	// at its top and bottom alone.
	clipExact, clipOpen bool
	st                  *css.Style
	kind                boxKind
	// ortho reports the root of an orthogonal flow, a box of a vertical
	// writing mode whose one child, an anonymous block, holds its
	// content turned (writing.go).
	ortho bool
	// inline reports an inline-level box: an inline box, a text run, a
	// break, an inline block or an inline replaced box.
	inline bool
	// float is the float side, FloatNone for a box in flow.
	float css.Float
	// abs reports an absolutely or fixed positioned box, out of flow (CSS
	// 2.1, 9.6). sx and sy are its static position (CSS 2.1, 10.3.7 and
	// 10.6.4) in flow coordinates, the start edge of its hypothetical box,
	// srtl whether that start is the right edge, staticSet whether the
	// flow reached it. cbBox is its containing block's box, nil for the
	// initial one or the page; fixed reports a box positioned on the page,
	// which repeats on every page (CSS 2.1, 9.6.1).
	abs       bool
	sx, sy    float64
	srtl      bool
	staticSet bool
	cbBox     *box
	fixed     bool
	// pageAnchored reports an absolutely positioned box whose containing
	// block is the page box of page anchorPage (css.Style.PageAnchor).
	pageAnchored bool
	anchorPage   int
	// anchorTop is the top of the first line of the paragraph a float of
	// css.Office.WordAnchor is positioned from.
	anchorTop float64
	// anon reports an anonymous block box (CSS 2.1, 9.2.1.1).
	anon bool
	// inlineKids reports a block container whose children are all
	// inline-level (or floats), which establishes an inline formatting
	// context.
	inlineKids bool
	// ruby is the ruby column an atomic inline lays out (ruby.go), nil
	// for any other box. rubyLine reports the base or annotation block of
	// a column, whose lines take ruby-align, and rubyAnn the annotation,
	// which paints after the line that holds its column.
	ruby     *rubyCol
	rubyLine bool
	rubyAnn  bool
	// first and last are false on the pieces of an inline box split
	// around a block (CSS 2.1, 9.2.1.1) that do not start or end it: they
	// draw no start or end edge.
	first, last bool
	// host is the inline box a block-level box was split out of (CSS
	// 2.1, 9.2.1.1), nil for none: its relative offset moves the block.
	host   *box
	parent *box
	kids   []*box
	// text is the characters of a text box; marker reports a marker's text
	// or image box, whose white space is preserved.
	text   string
	marker bool
	// symbol reports the bullet of an inside disc, circle or square marker,
	// a replaced box without a picture that paints the bullet's shape
	// ([engine.symbolMarkerOf]).
	symbol bool
	// turn is the writing mode of the turned flow a replaced box sits in
	// under the browser rules, whose picture stands upright on the page
	// (writing.go); HorizontalTB elsewhere.
	turn css.WritingMode
	// initial reports an initial letter, a float the converter made of a
	// ::first-letter (Node.InitialLetter, initialletter.go).
	initial bool
	// lang is the language in force.
	lang string
	// elem is the structure element the box's fragments hang from, nil for
	// artifacts.
	elem *typeset.StructElem
	link *link
	// decos are the text decorations propagated to the box's text.
	decos []deco
	// id is the anchor the box records, "" for none: only the first box of
	// a node carries its ID.
	id string
	// outside is the outside marker of a list item, nil for none.
	outside *markerBox
	// hidden reports visibility: hidden or collapse: laid out, not painted.
	hidden bool
	// depth is the nesting depth in the box tree.
	depth int
	// seq is the box's place among the boxes generated from the content
	// tree, which generation walks in document order: the logical order
	// of what the box paints (see [painter.ordered]). A box the engine
	// makes of its own, such as an anonymous one, keeps 0.
	seq int

	// Layout results, in flow coordinates: x and y are the border box's
	// top-left corner, w and h the content box's size.
	x, y, w, h float64
	m, bd, pd  [4]float64
	lines      []*lineBox
	// baseline is the offset of the last line box's baseline from the
	// border box top, for an inline block; hasBaseline says whether there
	// is one.
	baseline    float64
	hasBaseline bool
	laidOut     bool
	// anchor is where the box's first fragment landed, for Result.Anchors.
	anchorX, anchorY float64
	anchorSet        bool
	// ifc is the shaped inline content of a block container.
	ifc *ifcData
	// settled reports a block that no layout around it lays out again,
	// whose children release their shaped text once final, and released
	// a box whose shaped text and its descendants' is released
	// (release.go).
	settled, released bool
	// intrinsic caches the min- and max-content border box widths.
	minW, maxW float64
	measured   bool
	// picture is the picture of a replaced box, nil for none.
	picture *Picture

	// tpart is the box's part in a table (CSS 2.1, 17.2), partNone outside
	// one. tdata is the table model of a table wrapper box and of its table
	// box, cell the grid slot of a cell.
	tpart tablePart
	tdata *tableData
	cell  *cellData

	// flex is the flex layout state of a flex container (CSS Flexbox 1),
	// nil for any other box; flexItem reports a flex item.
	flex     *flexData
	flexItem bool

	// grid is the grid layout state of a grid container (CSS Grid 1),
	// nil for any other box; gridItem reports a grid item.
	grid     *gridData
	gridItem bool

	// orig is the computed style whose sizing keywords st resolves, nil
	// when st is the computed style; minHContent and maxHContent report a
	// min-height or max-height bound to the content height (CSS Sizing 3,
	// 3.2); heightCalced reports a calc-size() height its formatter
	// already applied to the content height it returns.
	orig                                   *css.Style
	minHContent, maxHContent, heightCalced bool
	// fnBody is the footnote body of a footnote call, laid out in the
	// footnote area of a page rather than in the flow (CSS GCPM 3, 3.2).
	fnBody *box
	// note reports a call whose body goes to the note area rather than
	// the footnote area.
	note bool
	// mc is the multi-column layout of a multi-column container (CSS
	// Multicol 1), nil for any other box.
	mc *mcolData
	// monoCol reports a box laid out whole in one column, a scroll
	// container (CSS Fragmentation 3, 4.1): it paints in that column.
	monoCol bool
	// moved holds what moves the box off the place its flow gave it, nil
	// for nearly every box: a pin to a later column, the offset of a
	// sticky box. It is apart from the box so that a box stays within its
	// size class of the allocator (TestBox_FitsItsSizeClass).
	moved *boxMove
}

// boxMove is what moves a box off the place its flow gave it.
type boxMove struct {
	// colPin, when above 0, is how far below the box's top the column it
	// paints in starts: the box lies in an earlier column's slice of the
	// column flow than content before it reached, and paints as a unit in
	// that later column, above its top ([engine.pinToColumn]).
	colPin float64
	// stickyX and stickyY are the offset of a sticky box at the initial
	// scroll position ([engine.placeSticky]).
	stickyX, stickyY float64
	// motionCB, when set, is the containing block a box's offset path is
	// laid in when no box generates it: the initial containing block or
	// the page area, in flow coordinates ([motionFrame]).
	motionCB *typeset.Rect
}

// setMotionCB records r, the containing block no box generates, for a box
// whose offset path is laid in its containing block ([motionFrame]); a
// box without one records nothing.
func (b *box) setMotionCB(r typeset.Rect) {
	m := b.st.Motion()
	if m == nil || m.Path.Kind == css.OffsetNone || m.Path.Kind == css.OffsetURL || m.Path.Kind == css.OffsetShape && m.Path.Shape != nil && m.Path.Shape.Kind == css.ShapePath {
		return
	}
	if b.moved == nil {
		b.moved = &boxMove{}
	}
	b.moved.motionCB = &r
}

// colPin returns the box's pin to a later column, 0 for none
// ([boxMove]).
func (b *box) colPin() float64 {
	if b.moved == nil {
		return 0
	}
	return b.moved.colPin
}

// setColPin pins the box to a later column, or frees it with 0.
func (b *box) setColPin(pin float64) {
	if b.moved == nil {
		if pin == 0 {
			return
		}
		b.moved = &boxMove{}
	}
	b.moved.colPin = pin
}

// sticky returns the offset of a sticky box, 0 and 0 for none
// ([boxMove]).
func (b *box) sticky() (float64, float64) {
	if b.moved == nil {
		return 0, 0
	}
	return b.moved.stickyX, b.moved.stickyY
}

// setSticky sets the offset of a sticky box.
func (b *box) setSticky(x, y float64) {
	if b.moved == nil {
		if x == 0 && y == 0 {
			return
		}
		b.moved = &boxMove{}
	}
	b.moved.stickyX, b.moved.stickyY = x, y
}

// inColumn reports a box that paints as a unit in one column of the
// multi-column container around it: a monolithic box, or one pinned to a
// column ([engine.pinToColumn]).
func (b *box) inColumn() bool { return b.monoCol || b.colPin() > 0 }

// markerBox is the outside marker of a list item (CSS 2.1, 12.5).
type markerBox struct {
	text string
	// parts are the runs of text, each in a style of its own, of an
	// Office marker whose text nodes differ in style ([markerParts]); nil
	// for a marker of one style, st.
	parts   []markerPart
	picture *Picture
	elem    *typeset.StructElem
	// st is the marker's style: the ::marker's, else the item's.
	st *css.Style
	// boxW, when not 0, is the width of the marker box an Office list
	// marker takes outside the item, its label aligned in it; a negative
	// width starts the box past the item's content edge.
	boxW float64
	// symbol marks the bullet of disc, circle or square a list item draws
	// for content: normal, which paints as a shape in sym rather than as
	// text ([placeSymbol]).
	symbol bool
	sym    typeset.Rect
	// Layout results: the marker's left edge and baseline, flow
	// coordinates.
	x, baseline float64
	// glyph runs, laid out relative to the marker's baseline origin.
	runs   []*typeset.Text
	width  float64
	ascent float64
	placed bool
}

// markerPart is a run of a marker's text in a style of its own.
type markerPart struct {
	text string
	st   *css.Style
}

// contentX returns the left edge of the content box.
func (b *box) contentX() float64 { return b.x + b.bd[css.Left] + b.pd[css.Left] }

// contentY returns the top edge of the content box.
func (b *box) contentY() float64 { return b.y + b.bd[css.Top] + b.pd[css.Top] }

// borderW returns the border box width.
func (b *box) borderW() float64 {
	return b.w + b.bd[css.Left] + b.bd[css.Right] + b.pd[css.Left] + b.pd[css.Right]
}

// borderH returns the border box height.
func (b *box) borderH() float64 {
	return b.h + b.bd[css.Top] + b.bd[css.Bottom] + b.pd[css.Top] + b.pd[css.Bottom]
}

// marginW returns the margin box width.
func (b *box) marginW() float64 { return b.borderW() + b.m[css.Left] + b.m[css.Right] }

// marginH returns the margin box height.
func (b *box) marginH() float64 { return b.borderH() + b.m[css.Top] + b.m[css.Bottom] }

// establishesBFC reports whether a block-level box establishes a new block
// formatting context (CSS 2.1, 9.4.1): floats, absolutely positioned
// boxes, inline blocks, boxes with overflow other than visible or clip
// (CSS Overflow 3, 3.1) but for the one [toViewport] reports, flow-root
// boxes (CSS Display 3, 2.3), containers for size queries (CSS
// Conditional 5, 5.1), boxes under layout or paint containment (CSS
// Contain 2, 3.2 and 3.5), and the root; and the table wrapper boxes,
// captions and cells (CSS 2.1, 17.4).
func (b *box) establishesBFC() bool {
	return b.parent == nil || b.float != css.FloatNone || b.abs || (b.inline && b.kind == kindBlock) ||
		(b.st.Overflow != css.OverflowVisible && !b.st.ClipOnly() || b.st.ScrollContainer()) && !b.toViewport() || b.kind == kindReplaced || b.st.Display == css.FlowRoot || b.st.ListItemRoot || b.st.SizeContainer() || b.st.Contain&(css.ContainLayout|css.ContainPaint) != 0 ||
		b.tpart == partWrapper || b.tpart == partCaption || b.tpart == partCell ||
		b.flex != nil || b.flexItem || b.grid != nil || b.gridItem || b.st.Clamps() || isMulticol(b) || b.ortho
}

// toViewport reports a box whose overflow went to the viewport: the
// root's child [viewportBox] picks, whose used overflow is then visible
// (CSS Overflow 3, 3.3). The body of an HTML document of overflow hidden
// or scroll thus collapses its margins with its children's, as Chromium
// lays it.
//
// # Corpus evidence
//
//   - wpt: css/CSS2/positioning/auto-position-rtl-child-viewport-scrollbar
//     (body of overflow scroll): Chromium draws the paragraph 16px from the
//     top, its margin collapsed with the body's.
func (b *box) toViewport() bool {
	return b.st.Overflow != css.OverflowVisible && b.parent != nil && b.parent.parent == nil && viewportBox(b.parent) == b
}

// layered reports whether the box paints in the positioned layers of its
// stacking context rather than with the in-flow content: a positioned
// box, or one that creates a stacking context (CSS 2.1, 9.9.1 and Appendix
// E, steps 2, 8 and 9), a flex item with a z-index among them (CSS
// Flexbox 1, 4.3).
func (b *box) layered() bool {
	if b.kind == kindInline {
		return effectInline(b)
	}
	if b.parent == nil || b.kind == kindText || b.kind == kindBreak {
		return false
	}
	if b.tpart.internal() {
		// A positioned or transformed row group, row or cell paints in
		// its stacking context's layers with the cells it holds (CSS
		// Position 3, 3.3; CSS Transforms 1, 3); neither applies to a
		// column or a column group.
		return b.tpart <= partCell && (b.st.Position != css.Static || b.transformed())
	}
	return b.st.Position != css.Static || b.st.Opacity < 1 || b.transformed() || b.composited() || b.isItem() && !b.st.ZIndex.Auto || b.hostMoves() ||
		b.st.WillChange&css.WillStack != 0
}

// effectInline reports a non-atomic inline box of an element that draws
// through a group effect: an opacity below 1 (CSS Color 4, 15), a blend
// mode or isolation (CSS Compositing 1, 3.2 and 3.3), a clip-path (CSS
// Masking 1, 5.1), a mask (6.1), a filter (Filter Effects 1, 6) or a
// backdrop filter (Filter Effects 2, 2.1). Each makes the element a
// stacking context that paints in its parent's layer of z-index 0, all
// its fragments and the blocks and floats it holds as one unit
// ([painter.inlineUnit]). litho draws no backdrop filter on an inline box
// ([painter.backdropOf]).
func effectInline(b *box) bool {
	st := b.st
	return b.kind == kindInline && b.node != nil && b.parent != nil &&
		(st.Opacity < 1 || st.MixBlendMode != css.BlendNormal || st.Isolation == css.IsolationIsolate ||
			!st.ClipPath.None() || len(st.Mask.Images) > 0 || len(st.Filter) > 0 || len(st.BackdropFilter) > 0)
}

// hostMoves reports a block-level box split out of a relatively
// positioned inline box: it paints with that box's layer, moved by its
// offset (CSS 2.1, 9.2.1.1).
func (b *box) hostMoves() bool {
	for a := b.host; a != nil && a.kind == kindInline; a = a.parent {
		if a.st.Position == css.Relative || a.st.Position == css.Sticky {
			return true
		}
	}
	return false
}

// isStackingContext reports whether the box creates a stacking context: a
// positioned box with an integer z-index (CSS 2.1, 9.9.1), a fixed box
// (CSS Position 3, 3.4), an opacity below 1 (CSS Color 3, 3.2), a
// transform (CSS Transforms 1, 6), a blend mode or isolation (CSS
// Compositing 1, 3.2 and 3.3), or a will-change that names a property
// that would make one (CSS Will Change 1, 3).
func (b *box) isStackingContext() bool {
	if !b.layered() {
		return false
	}
	return (b.st.Position != css.Static || b.isItem()) && !b.st.ZIndex.Auto || b.st.Position == css.Fixed || b.st.Opacity < 1 || b.transformed() || holds3D(b) || b.composited() ||
		b.st.WillChange&css.WillStack != 0
}

// composited reports a box whose blend mode is not normal, whose
// isolation is isolate or that has a clip-path, a mask, a mask border, a
// filter or a backdrop-filter: each makes it a stacking context (CSS
// Compositing 1, 3.2 and 3.3; CSS Masking 1, 5.1, 6.1 and 7; Filter
// Effects 1, 6; Filter Effects 2, 3).
func (b *box) composited() bool {
	return b.st.MixBlendMode != css.BlendNormal || b.st.Isolation == css.IsolationIsolate || !b.st.ClipPath.None() || len(b.st.Mask.Images) > 0 ||
		b.maskBordered() || len(b.st.Filter) > 0 || len(b.st.BackdropFilter) > 0
}

// zLevel returns the stack level of a stacking context: its z-index, 0
// for one that a positioned z-index does not create.
func (b *box) zLevel() int {
	if b.st.Position == css.Static && !b.isItem() || b.st.ZIndex.Auto {
		return 0
	}
	return b.st.ZIndex.Level
}

// transformed reports a box its transform applies to: a block-level or
// atomic box, a row group, a row or a cell, not a non-replaced inline box,
// a column or a column group (CSS Transforms 1, 3).
func (b *box) transformed() bool {
	return b.st.HasTransform() && (b.kind == kindBlock || b.kind == kindReplaced) && b.tpart <= partCell
}

// shift moves the box and everything laid out inside it by (dx, dy).
func (b *box) shift(dx, dy float64) {
	if dx == 0 && dy == 0 {
		return
	}
	b.x += dx
	b.y += dy
	b.sx += dx
	b.sy += dy
	b.anchorX += dx
	b.anchorY += dy
	for _, l := range b.lines {
		l.x += dx
		l.y += dy
		for _, it := range l.items {
			if it.atomic != nil {
				it.atomic.shift(dx, dy)
			}
		}
	}
	if b.outside != nil {
		b.outside.x += dx
		b.outside.baseline += dy
		b.outside.sym.X += dx
		b.outside.sym.Y += dy
	}
	if b.tpart == partTable {
		// Column boxes hold no content and are no kids of the table box.
		for _, c := range b.tdata.colBoxes {
			c.shift(dx, dy)
		}
		b.tdata.shiftPieces(dy)
	}
	for _, k := range b.kids {
		switch k.kind {
		case kindBlock, kindReplaced:
			if !k.inline {
				k.shift(dx, dy)
			}
		case kindInline:
			k.shiftInline(dx, dy)
		case kindText, kindBreak:
			k.anchorX += dx
			k.anchorY += dy
		}
	}
}

// shiftInline moves the anchors of an inline box and the blocks laid out
// inside it: its floats, whose positions are absolute.
func (b *box) shiftInline(dx, dy float64) {
	b.anchorX += dx
	b.anchorY += dy
	for _, k := range b.kids {
		switch {
		case k.kind == kindInline:
			k.shiftInline(dx, dy)
		case k.float != css.FloatNone || k.abs:
			k.shift(dx, dy)
		case k.kind == kindText || k.kind == kindBreak:
			k.anchorX += dx
			k.anchorY += dy
		}
	}
}
