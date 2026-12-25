package docx

import (
	"fmt"
	"maps"
	"math"
	"slices"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/intconv"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// The default page of a section without a pgSz or pgMar: US Letter with
// one-inch margins and half-inch header and footer distances, Word's
// defaults (ECMA-376 Part 1, 17.6.13 leaves them to the application). The
// conversion's default paper, office.Options DefaultPageWidth and
// DefaultPageHeight, replaces the page size.
const (
	defaultPageWidth  = 612
	defaultPageHeight = 792
	defaultMargin     = 72
	defaultHFDistance = 36
)

// maxColumns caps the columns of a section: Word's own limit (17.6.4
// cols allows any number; Word lays out at most 45).
const maxColumns = 45

// columnRuleWidth is the width in points of the line Word draws between
// the columns of a section whose cols sets sep (17.6.4); the attribute
// states no width.
//
// # Corpus evidence
//
//   - litho/docx sections-columns, sink-newsletter: Word draws the rules
//     0.75 pt wide.
//   - libreoffice/docx ooxmlimport/tdf103931.docx: 0.75 pt.
//   - libreoffice/docx layout/tdf139336_ColumnsWithFootnoteDoNotOccupyEntirePage.docx:
//     0.75 pt between the body's columns and the footnotes'.
//   - probe, docx: n1-docx-footnote-columns: 0.75 pt on pages 2, 4 and 9.
const columnRuleWidth = 0.75

// minPageArea is the least page area side a section keeps, in points, so
// that margins past the page leave a box the layout accepts.
const minPageArea = 18

// section is one section of the document (17.6.17 sectPr) with the blocks
// it holds.
type section struct {
	index int
	// name is the page type name of its pages: shared with the previous
	// section for a continuous break with the same page setup, which then
	// shares its pages.
	name string
	// id anchors the section's first block, to find its first page.
	id             string
	width, height  float64
	margin         [4]float64
	header, footer float64
	gutter         float64
	// asked tells the sides whose margin the caller gives
	// ([section.applyMargins]).
	asked     [4]bool
	cols      int
	colSpace  float64
	colSep    bool
	colTracks []columnTrack
	// colWidth is the width of the one column a list of columns of
	// different widths gives, in points, 0 for none.
	colWidth float64
	// inset is how far inside the text area of the pages it shares the
	// section's own text area lies, left and right, in points: the
	// difference of its side margins and those of the section whose pages
	// it continues on.
	inset            [2]float64
	breakType        string
	pageStart        *int
	pageFormat       string
	titlePage        bool
	frame            *layout.PageFrame
	headers, footers map[string]string
	blocks           []blockNode
	pending          []pendingAnchor
	headerH, footerH map[string]float64
	// areas are, by header and footer kind, the areas the floating tables
	// of the section's header and footer of that kind take on its pages
	// ([pages.measure]).
	areas map[string][]layout.PageExclusion
	start int
	// rtl lays the columns from right to left (17.6.1 bidi).
	rtl bool
	// balance balances the section's columns: the next section starts
	// on its page, after a continuous break.
	balance bool
	// align is the fraction of a page's free room its text moves down by
	// (17.6.23 vAlign), 0 for top; spread spreads the room between the
	// paragraphs instead (vAlign both).
	align  float64
	spread bool
	// mode is the writing mode of the section's text (17.6.20
	// textDirection, [sectionWritingMode]).
	mode css.WritingMode
	// endnotes is the count of endnote bodies the document holds once the
	// section is built, and noEndnote reports a section that prints none
	// of its own (17.6, noEndnote): they follow the next section's.
	endnotes  int
	noEndnote bool
}

// sectionWritingMode returns the writing mode a section's text direction
// v (17.6.20 textDirection, 17.18.93 ST_TextDirection) lays its text out
// in: tbRl and tbRlV, and their Strict names rl and rlV, set lines top to
// bottom stacking right to left, East Asian characters upright and the
// others sideways; btLr, and its Strict name lr, which Word lays out on
// a section top to bottom as well, every character turned; tbLrV and lrV
// as tbRl, but stacking left to right; every other value sets them
// horizontally.
//
// # Corpus evidence
//
//   - litho/docx: intl-vertical-text prints in Word its tbRl section in
//     columns from the page's right, Japanese upright and Latin sideways.
//   - litho/docx: tables-text-direction-valign prints in Word the
//     Chinese of its tbRlV cell upright.
//   - probe, docx: vert-other-directions prints in Word its btLr section's
//     line "btLr 縦書き Word 2026" at the landscape page's right margin,
//     read top to bottom from its top margin, the ideographs on their
//     side with the Latin, and its tbLrV section's from the left margin,
//     74.2 to 84.6 points across, the ideographs upright.
//   - probe, docx: vert-other-directions-m15, in compatibility mode 15,
//     prints the same: the btLr line at 707.8 to 717.9 points across, y
//     72.8 to 177.5, and the tbLrV text in columns at 74.2 to 84.6 and
//     89.0 to 99.0 from the left margin.
func sectionWritingMode(v string) css.WritingMode {
	switch v {
	case "tbRl", "tbRlV", "rl", "rlV":
		return css.VerticalRL
	case "btLr", "lr":
		return css.SidewaysRL
	case "tbLrV", "lrV":
		return css.VerticalLR
	}
	return css.HorizontalTB
}

// sectionModes gives the sections of tree, one child of its root a
// section of secs in order, the writing modes of their text directions
// ([sectionWritingMode]), and reports whether they differ: each section is
// then laid out in its own, on its own pages ([layout.Options.PageModes]),
// the root taking the first section's. Sections of one writing mode, and
// a single page, lay the document out in the first section's.
//
// # Corpus evidence
//
//   - litho/docx: intl-vertical-text prints in Word its tbRl section on a
//     landscape page in columns from the right, and the lrTb section after
//     it on a portrait page in horizontal lines, its Japanese upright.
func (d *document) sectionModes(tree *layout.Node, secs []*section) bool {
	differ := false
	for _, s := range secs[1:] {
		differ = differ || s.mode != secs[0].mode
	}
	if !differ || d.opts.SinglePage || len(tree.Children) != len(secs) {
		layout.SetWritingMode(d.ctx, tree, secs[0].mode)
		if differ {
			d.warn(warn.PageSetupUnsupported, warn.Approximated, "a section of another text direction than the first one's is laid out in the first one's")
		}
		return false
	}
	if secs[0].mode != tree.Style.WritingMode {
		st := *tree.Style
		st.WritingMode = secs[0].mode
		tree.Style = &st
	}
	for i, k := range tree.Children {
		layout.SetWritingMode(d.ctx, k, secs[i].mode)
	}
	return true
}

// readPage reads the page size and margins of the sectPr e (17.6.13
// pgSz, 17.6.11 pgMar) over those s holds.
func (s *section) readPage(e *ooxml.Element) {
	if sz := e.Child(w, "pgSz"); sz != nil {
		// A side past the longest a PDF page may have (ISO 32000-1,
		// Annex C.2) keeps the default, as a side of zero does: the page
		// prints rather than the conversion failing.
		if v, ok := ooxml.Twips(attrOr(sz, "w")); ok && v > 0 && v <= office.MaxPageSide {
			s.width = v
		}
		if v, ok := ooxml.Twips(attrOr(sz, "h")); ok && v > 0 && v <= office.MaxPageSide {
			s.height = v
		}
		if attrOr(sz, "orient") == "landscape" && s.width < s.height {
			s.width, s.height = s.height, s.width
		}
	}
	if m := e.Child(w, "pgMar"); m != nil {
		for side, name := range map[css.Side]string{css.Top: "top", css.Right: "right", css.Bottom: "bottom", css.Left: "left"} {
			if v, ok := ooxml.Twips(attrOr(m, name)); ok {
				s.margin[side] = v
			}
		}
		if v, ok := ooxml.Twips(attrOr(m, "header")); ok {
			s.header = max(0, v)
		}
		if v, ok := ooxml.Twips(attrOr(m, "footer")); ok {
			s.footer = max(0, v)
		}
		if v, ok := ooxml.Twips(attrOr(m, "gutter")); ok {
			s.gutter = max(0, v)
		}
	}
}

// pageOf returns a section holding the page size and margins of the
// sectPr e alone, as [document.parseSection] reads them: what the
// drawings of the section use before the section is read whole.
func (d *document) pageOf(e *ooxml.Element) *section {
	pw, ph := d.opts.DefaultPage(defaultPageWidth, defaultPageHeight)
	s := &section{
		width: pw, height: ph,
		margin: [4]float64{defaultMargin, defaultMargin, defaultMargin, defaultMargin},
		cols:   1, colSpace: 36,
	}
	if e != nil {
		s.readPage(e)
		s.readColumns(e.Child(w, "cols"))
	}
	s.applyMargins(d.opts.Margins)
	s.applyOptions(d.opts)
	return s
}

// columned reports whether the w:sectPr e sets its text in more than one
// column (17.6.4 cols).
func columned(e *ooxml.Element) bool {
	c := e.Child(w, "cols")
	if c == nil {
		return false
	}
	if v, ok := ooxml.Int(attrOr(c, "num")); ok && v > 1 {
		return true
	}
	if hasAttr(c, "equalWidth") && !ooxml.OnOff(attrOr(c, "equalWidth"), true) {
		n := 0
		for _, col := range c.Kids() {
			if col.Is(w, "col") {
				n++
			}
		}
		return n > 1
	}
	return false
}

// readColumns reads the w:cols c of a section (17.6.4 cols, 17.6.3 col)
// into s; nil leaves one column.
func (s *section) readColumns(c *ooxml.Element) {
	if c == nil {
		return
	}
	if v, ok := ooxml.Int(attrOr(c, "num")); ok && v > 1 {
		s.cols = min(v, maxColumns)
	}
	if v, ok := ooxml.Twips(attrOr(c, "space")); ok {
		s.colSpace = max(0, v)
	}
	s.colSep = hasAttr(c, "sep") && ooxml.OnOff(attrOr(c, "sep"), true)
	if hasAttr(c, "equalWidth") && !ooxml.OnOff(attrOr(c, "equalWidth"), true) {
		// Columns of different widths list each column (17.6.3 col).
		for _, col := range c.Kids() {
			if !col.Is(w, "col") || len(s.colTracks) >= maxColumns {
				continue
			}
			cw, _ := ooxml.Twips(attrOr(col, "w"))
			sp, _ := ooxml.Twips(attrOr(col, "space"))
			s.colTracks = append(s.colTracks, columnTrack{w: max(0, cw), space: max(0, sp)})
		}
		if len(s.colTracks) > 1 {
			s.cols = len(s.colTracks)
		} else {
			if len(s.colTracks) == 1 {
				s.colWidth = s.colTracks[0].w
			}
			s.colTracks = nil
		}
	}
}

// parseSection reads a w:sectPr (17.6.17), headers and footers it does not
// name inherited from prev (17.10.5). A first or even header or footer
// that neither names is none, never the default one (17.10.2
// footerReference, 17.10.5 headerReference).
//
// # Corpus evidence
//
//   - libreoffice/docx ooxmlexport/TestVMLData.docx: a section of a title
//     page that references a default footer before its first header, and
//     no first footer, prints its first page with no footer.
func (d *document) parseSection(e *ooxml.Element, prev *section) *section {
	pw, ph := d.opts.DefaultPage(defaultPageWidth, defaultPageHeight)
	s := &section{
		width: pw, height: ph,
		margin: [4]float64{defaultMargin, defaultMargin, defaultMargin, defaultMargin},
		header: defaultHFDistance, footer: defaultHFDistance,
		cols: 1, colSpace: 36, breakType: "nextPage",
		headers: map[string]string{}, footers: map[string]string{},
		headerH: map[string]float64{}, footerH: map[string]float64{}, areas: map[string][]layout.PageExclusion{},
	}
	if prev != nil {
		maps.Copy(s.headers, prev.headers)
		maps.Copy(s.footers, prev.footers)
	}
	if e == nil {
		s.applyMargins(d.opts.Margins)
		return s
	}
	s.readPage(e)
	s.readColumns(e.Child(w, "cols"))
	if t := e.Child(w, "type"); t != nil {
		s.breakType = attrOr(t, "val")
	}
	if b := e.Child(w, "bidi"); b != nil {
		s.rtl = ooxml.Toggle(b)
	}
	if t := e.Child(w, "textDirection"); t != nil {
		s.mode = sectionWritingMode(attrOr(t, "val"))
	}
	if p := e.Child(w, "pgNumType"); p != nil {
		if v, ok := ooxml.Int(attrOr(p, "start")); ok {
			s.pageStart = new(max(-intconv.MaxCountStart, min(v, intconv.MaxCountStart)))
		}
		s.pageFormat = attrOr(p, "fmt")
		d.checkNumberFormat(s.pageFormat)
	}
	if t := e.Child(w, "titlePg"); t != nil {
		s.titlePage = ooxml.Toggle(t)
	}
	if s.gutter > 0 {
		s.placeGutter(d.settings.gutterAtTop, e.Child(w, "rtlGutter") != nil && ooxml.Toggle(e.Child(w, "rtlGutter")))
	}
	// The page borders measured from the text follow its margins.
	s.applyMargins(d.opts.Margins)
	if v := e.Child(w, "vAlign"); v != nil {
		s.align, s.spread = sectionAlign(attrOr(v, "val"))
	}
	if b := e.Child(w, "pgBorders"); b != nil {
		s.frame = d.pageFrame(b, s)
	}
	for _, c := range e.Kids() {
		var refs map[string]string
		switch {
		case c.Is(w, "headerReference"):
			refs = s.headers
		case c.Is(w, "footerReference"):
			refs = s.footers
		default:
			continue
		}
		id, _ := c.AttrNS(ooxml.NSR, "id")
		rel, ok := d.pkg.RelationshipByID(d.ctx, d.main, id)
		if !ok || rel.External {
			continue
		}
		typ := attrOr(c, "type")
		switch typ {
		case "":
			typ = "default"
		case "odd":
			// ST_HdrFtr names no odd type (17.18.36): Word prints a
			// reference of type odd, which old Apache POI versions wrote,
			// as the default one, unless the section names a default one.
			if namesDefault(e, c.Local) {
				continue
			}
			typ = "default"
		}
		refs[typ] = rel.Target
	}
	return s
}

// namesDefault reports whether the section properties e hold a header or
// footer reference, by its element name local, of type default or of no
// type.
//
// # Corpus evidence
//
//   - poi/docx document/60293.docx: Word prints the header a reference of
//     type odd names on page 3 of a section of even and odd headers and a
//     title page, which names no default header.
func namesDefault(e *ooxml.Element, local string) bool {
	for _, c := range e.Kids() {
		if c.Is(w, local) {
			if t := attrOr(c, "type"); t == "" || t == "default" {
				return true
			}
		}
	}
	return false
}

// placeGutter moves the section's gutter into the margin it widens: the
// top margin when the document puts the gutter at the top (ECMA-376 Part
// 1, 17.15.1.49 gutterAtTop), the right one for a right-to-left gutter
// (17.6.16 rtlGutter), else the gutter stays beside the left margin, on
// the inside edge of a page with mirrored margins.
//
// # Corpus evidence
//
//   - litho/docx sections-gutter-top-rtl: Word prints a 1 inch gutter with
//     gutterAtTop above the text, which starts 1 inch lower and keeps the
//     full width between the side margins.
//   - litho/docx sections-margins-gutter: Word prints the even pages of
//     mirrored margins with the inside margin and the gutter on the right.
func (s *section) placeGutter(atTop, rtl bool) {
	switch {
	case atTop:
		if s.margin[css.Top] < 0 {
			s.margin[css.Top] -= s.gutter
		} else {
			s.margin[css.Top] += s.gutter
		}
	case rtl:
		s.margin[css.Right] += s.gutter
	default:
		return
	}
	s.gutter = 0
}

// applyMargins lays the margins a caller gives over the section's
// ([office.Options.Margins]). Each is the distance to the text: a left one
// takes the gutter's place with the margin's ([section.placeGutter] put a
// gutter on another side in its margin), and a top or bottom one, zero or
// more, ends the exact distance a negative margin states (17.6.11 pgMar),
// so the text keeps clear of the header and the footer. With mirrored
// margins (17.15.1.57 mirrorMargins) the left one is the inside margin, as
// Word names it, and lies on the right of an even page.
//
// The columns of a list of columns of different widths keep their shares of
// the new width, and the one column of a list of one no longer bounds it.
func (s *section) applyMargins(m office.PageMargins) {
	s.asked = m.Set
	if !m.Across() && !m.Down() {
		return
	}
	s.margin = m.Apply(s.margin)
	if m.Set[css.Left] {
		s.gutter = 0
	}
	if !m.Across() {
		return
	}
	s.colWidth = 0
	sum, gaps := 0.0, 0.0
	for i, t := range s.colTracks {
		sum += t.w
		if i+1 < len(s.colTracks) {
			gaps += t.space
		}
	}
	if room := s.contentWidth() - gaps; sum > 0 && room > 0 {
		for i := range s.colTracks {
			s.colTracks[i].w = float64(s.colTracks[i].w * room / sum)
		}
	}
}

// checkRoom returns the error of margins the caller gives that leave the
// text of section s, the number-th, less than [minPageArea]
// ([office.NoRoomError]), the header and footer of its pages included once
// they are measured, and that of a paper the caller gives too low for it;
// nil for a page and margins that are all the file's.
func (s *section) checkRoom(opts office.Options) error {
	where := fmt.Sprintf("section %d", s.index+1)
	if opts.PageHeight > 0 && !opts.SinglePage && s.height < minPageArea {
		return fmt.Errorf("%w: a page %.2f points high leaves no room for text, which needs %d: %s", typeset.ErrInvalidOptions, s.height, minPageArea, where)
	}
	if left, right := s.margin[css.Left]+s.gutter, s.margin[css.Right]; (s.asked[css.Left] || s.asked[css.Right]) && left+right > s.width-minPageArea {
		return office.NoRoomError(where, true, left, right, s.width)
	}
	if !s.asked[css.Top] && !s.asked[css.Bottom] {
		return nil
	}
	for _, titlePage := range [2]bool{false, true} {
		if titlePage && !s.titlePage {
			continue
		}
		if top, bottom := s.bodyEdges(s.bandHeights(titlePage)); top+bottom > s.height-minPageArea {
			return office.NoRoomError(where, false, top, bottom, s.height)
		}
	}
	return nil
}

// applyOptions lays the conversion options over the section's page (see
// office.Options.Paper): the paper size replaces the page size and its
// orientation, landscape turns a portrait page.
func (s *section) applyOptions(opts office.Options) {
	s.width, s.height = opts.Paper(s.width, s.height)
	// Margins of the file never leave less than a minimal page area; those
	// the caller gives fail the conversion ([section.checkRoom]).
	if !opts.Margins.Across() && s.margin[css.Left]+s.margin[css.Right]+s.gutter > s.width-minPageArea {
		s.margin[css.Left], s.margin[css.Right], s.gutter = 0, 0, 0
	}
	if !opts.Margins.Down() && math.Abs(s.margin[css.Top])+math.Abs(s.margin[css.Bottom]) > s.height-minPageArea {
		s.margin[css.Top], s.margin[css.Bottom] = 0, 0
	}
}

// samePage reports two sections whose pages have the same size and
// orientation, so that a continuous break between them keeps the page
// (17.18.77 ST_SectionMark continuous). The page and the pages that
// follow keep the earlier section's top and bottom margins, headers and
// footers; the later section's text keeps its own side margins
// ([sideInset]).
func samePage(a, b *section) bool {
	return a.width == b.width && a.height == b.height
}

// continuesColumns reports whether the section s, after the section prev,
// starts in the next column of prev's page (17.18.77 ST_SectionMark
// nextColumn) rather than on a new page: where prev has several columns,
// and s the same page and the same columns. Word then lays s on as one
// flow with prev, from the next column; the setup of prev rules the
// page.
//
// # Corpus evidence
//
//   - litho/docx sections-columns: a nextColumn section of four columns
//     after a section of four columns whose text ends in the second
//     column starts at the top of the third, on the same page.
func continuesColumns(prev, s *section) bool {
	return prev != nil && s.breakType == "nextColumn" && prev.cols > 1 &&
		samePage(prev, s) && s.cols == prev.cols && s.colSpace == prev.colSpace && s.colSep == prev.colSep &&
		slices.Equal(s.colTracks, prev.colTracks) && s.margin == prev.margin && s.gutter == prev.gutter
}

// sideInset returns how far inside the text area of the pages of owner
// the text area of the section s, which continues on them, lies on the
// left and on the right: Word lays a continuous section's text out
// between its own side margins on the page it shares (ECMA-376 Part 1,
// 17.6.22 type continuous, 17.6.11 pgMar), at most as wide as the width
// its single column states (17.6.3 col). Insets that would leave less
// than [minPageArea] are none.
//
// # Corpus evidence
//
//   - libreoffice/docx ooxmlexport/fdo52208.docx: Word sets the text of a
//     continuous section of side margins 1680 after one of 1460 and 1420
//     at 84 points from the page's left edge, and breaks its lines at the
//     100 points of its one w:col of w 2000.
func sideInset(owner, s *section) [2]float64 {
	in := [2]float64{
		s.margin[css.Left] + s.gutter - owner.margin[css.Left] - owner.gutter,
		s.margin[css.Right] - owner.margin[css.Right],
	}
	if owner.contentWidth()-in[0]-in[1] < minPageArea {
		return [2]float64{}
	}
	return in
}

// pageFrame reads a w:pgBorders (17.6.10) into a page frame: inset by
// its space from the page edge (offsetFrom page) or outside the text
// (offsetFrom text, the default). A right or bottom border of w:shadow
// (17.3.4) casts the frame's shadow: a black band as wide as the right
// border outside it and one as tall as the bottom border below it, the
// frame's border box moved by those widths.
//
// # Corpus evidence
//
//   - libreoffice/docx ooxmlexport/fdo64350.docx: Word prints the shadow
//     of a red dashed 0.5-point page border with shadow on every side as a
//     black 0.5-point band outside the right border, from the top
//     border's inner edge, and one below the bottom border, from the left
//     border's inner edge, meeting at the corner.
func (d *document) pageFrame(b *ooxml.Element, s *section) *layout.PageFrame {
	st := css.Initial()
	drawn, art, shadow := false, false, false
	var space [4]float64
	for side, name := range map[css.Side]string{css.Top: "top", css.Right: "right", css.Bottom: "bottom", css.Left: "left"} {
		e := b.Child(w, name)
		if e == nil {
			switch name {
			case "left":
				e = b.Child(w, "start")
			case "right":
				e = b.Child(w, "end")
			}
		}
		if e == nil {
			continue
		}
		if isArtBorder(attrOr(e, "val")) {
			art = true
			continue
		}
		bs := d.parseBorder(e)
		if bs.Style == css.BorderNone {
			continue
		}
		st.Border[side] = singleLine3D(bs.Border)
		strokeBorders(st)
		space[side] = bs.space
		drawn = true
		if side == css.Right || side == css.Bottom {
			v, ok := e.Attr("shadow")
			shadow = shadow || ok && ooxml.OnOff(v, true)
		}
	}
	if shadow {
		st.BoxShadow = []css.Shadow{{X: st.Border[css.Right].Width, Y: st.Border[css.Bottom].Width, Color: css.Color{A: 1}}}
	}
	if art {
		d.warn(warn.ContentUnsupported, warn.Omitted, "an art page border is left out, as Word prints the document")
	}
	if !drawn {
		return nil
	}
	f := &layout.PageFrame{Style: st}
	fromPage := attrOr(b, "offsetFrom") == "page"
	for i := range f.Inset {
		if fromPage {
			f.Inset[i] = space[i]
		} else {
			f.Inset[i] = max(0, math.Abs(s.margin[i])-space[i]-st.Border[i].Width)
		}
	}
	if f.Inset[css.Left]+f.Inset[css.Right] >= s.width-1 || f.Inset[css.Top]+f.Inset[css.Bottom] >= s.height-1 {
		return nil
	}
	return f
}

// lineBorders are the values of ST_Border (ECMA-376 Part 1, 17.18.2) that
// name a line style; every other value names an art border, a picture
// repeated along the side.
var lineBorders = map[string]bool{
	"nil": true, "none": true, "single": true, "thick": true, "double": true, "dotted": true,
	"dashed": true, "dotDash": true, "dotDotDash": true, "triple": true,
	"thinThickSmallGap": true, "thickThinSmallGap": true, "thinThickThinSmallGap": true,
	"thinThickMediumGap": true, "thickThinMediumGap": true, "thinThickThinMediumGap": true,
	"thinThickLargeGap": true, "thickThinLargeGap": true, "thinThickThinLargeGap": true,
	"wave": true, "doubleWave": true, "dashSmallGap": true, "dashDotStroked": true,
	"threeDEmboss": true, "threeDEngrave": true, "outset": true, "inset": true,
}

// isArtBorder reports a page border side of an art style (17.18.2), which
// Word prints without its picture or any line: the side is not drawn.
//
// # Corpus evidence
//
//   - openxmlsdk/docx O14ISOStrict/Word: the eight documents whose one page
//     border is an art border (holly, zigZagStitch, gems, weavingAngles,
//     cakeSlice, peopleHats, handmade2, whiteFlowers) print a blank page.
//   - litho/docx sections-page-borders: the pages framed in apples and in
//     stars print without a frame, where the single, double, dotted and
//     thick frames of the other pages print.
//   - poi/docx document/bib-chernigovka.netdo.ru_download_docs_17459.docx:
//     its mapleMuffins frame does not print.
func isArtBorder(val string) bool {
	return val != "" && !lineBorders[val]
}

// linePitch returns the line pitch in points of the document grid of the
// section sp (17.6.5 docGrid), 0 when its lines keep no grid: a grid of
// type lines, linesAndChars or snapToChars spaces them (17.18.14
// ST_DocGrid), the default grid does not.
//
// # Corpus evidence
//
//   - litho/docx sections-docgrid: Word sets the lines of a snapToChars
//     section of linePitch 360 two pitches, 36 points, apart, and those of
//     its paragraph of snapToGrid 0, 20.5 points of the face's natural
//     height at the 1.079 multiple apart: a line of 20.5 points takes two
//     18-point pitches.
func linePitch(sp *ooxml.Element) float64 {
	g := sp.Child(w, "docGrid")
	switch attrOr(g, "type") {
	case "lines", "linesAndChars", "snapToChars":
	default:
		return 0
	}
	if v, ok := ooxml.Twips(attrOr(g, "linePitch")); ok && v >= 1 && v <= maxFontSize {
		return v
	}
	return 0
}

// sectionCharGrid returns how the document grid of the section sp sets
// the characters of its lines (17.6.5 docGrid, 17.18.14 ST_DocGrid), on
// a text area width points wide, for a document of default run size
// base ([charGrid]), all 0 for a grid of lines alone or none. charSpace
// adds 4096ths of a point to base for the pitch of a character, the
// width an indent in character units counts on either grid. A
// linesAndChars grid adds that room, the charSpace alone, after every
// character, whatever its size; a snapToChars line holds the whole
// number of such pitches that fit, and its cells share its width
// equally.
//
// # Corpus evidence
//
//   - probe, docx: grid-lac-pos, grid-lac-neg and grid-line-heights, MS
//     Mincho and Calibri at a default run size of 10.5 points on 468-point
//     lines: Word sets ideographs of a linesAndChars grid 11.00 points
//     apart at charSpace 2048, 10.125 at -1536 and 10.50 at 0, not
//     11.14, 10.17 and 10.64 of the line shared out, 42, 46 and 44 to a
//     line left-aligned; ideographs of 16 and 8 points 16.5 and 8.5
//     apart, and Latin letters 0.52 points a character past their
//     advances at charSpace 2048. Two columns of 223.4 points keep the
//     11.00 (grid-lac-columns).
//   - litho/docx sections-docgrid, of a default run size of 11 points, on
//     468-point lines: Word sets the ideographs of a linesAndChars section
//     of charSpace 4096 12.00 points apart, 39 a line; its snapToChars
//     section of charSpace -1024 holds 43 cells of 10.88 points a line
//     ([css.Office.GridCell]), not 10.75, and its paragraph of snapToGrid
//     0 sets its ideographs in them too.
//   - probe, docx: grid-snap and grid-line-heights, snapToChars at 10.5
//     points: Word sets 10.5-point ideographs two cells, 20.785 points,
//     apart at charSpace -1024 (45 cells of 10.40), 16-point ones 21.256
//     at charSpace 0 (44 of 10.64), and 10.5-point ones one cell, 10.64,
//     at charSpace 0, each centred in its cells.
//   - probe, docx: grid-lac-pos, grid-lac-neg and grid-snap, leftChars 200
//     and firstLineChars 100 at a default run size of 10.5 points: Word
//     starts the first line 33.0, 30.5 and 30.75 points from the margin
//     and the next 22.0, 20.25 and 20.8 at charSpace 2048, -1536 and
//     -1024, three and two characters of 11.0, 10.125 and 10.25 points,
//     not of 10.5; the snapped ideograph of grid-snap sits in the cells
//     past the indent.
func sectionCharGrid(sp *ooxml.Element, width, base float64) charGrid {
	g := sp.Child(w, "docGrid")
	kind := attrOr(g, "type")
	if kind != "linesAndChars" && kind != "snapToChars" {
		return charGrid{}
	}
	cs, _ := ooxml.Int(attrOr(g, "charSpace"))
	space := float64(float64(cs) / 4096)
	pitch := base + space
	if !(pitch >= minGridPitch) || !(width >= pitch) {
		return charGrid{}
	}
	if kind == "linesAndChars" {
		return charGrid{space: space, char: pitch}
	}
	return charGrid{cell: width / math.Floor(width/pitch+1e-9), char: pitch}
}

// charGrid is how a document grid sets the characters of a line, in
// points, each 0 for none.
type charGrid struct {
	// space is the room added after every character of a linesAndChars
	// grid ([css.Office.GridSpace]).
	space float64
	// cell is the width of a cell of a snapToChars grid
	// ([css.Office.GridCell]).
	cell float64
	// char is the width of the character an indent in character units
	// counts hundredths of on either grid (17.3.1.12 ind leftChars), in
	// place of the default run size.
	char float64
}

// minGridPitch is the narrowest character pitch, in points, a character
// grid is laid out with ([sectionCharGrid]); a charSpace that takes the pitch
// below it leaves the characters as they are. Anti-DoS guard, not
// spec-mandated: a pitch near zero would set a line of thousands of
// cells.
const minGridPitch = 1.0

// body builds the document body (17.2.2) into its sections.
func (d *document) body(root *ooxml.Element) []*section {
	body := root.Child(w, "body")
	st := &story{part: d.main}
	var secs []*section
	var cur []blockNode
	var prev *section
	// closed counts the sectPr read, a section continuing its
	// predecessor's columns included.
	closed := 0
	closeSection := func(sp *ooxml.Element) {
		closed++
		s := d.parseSection(sp, prev)
		s.applyOptions(d.opts)
		s.index = len(secs)
		s.blocks = cur
		s.pending = d.pending
		cur, d.pending = nil, nil
		// A column break is a page break in a section of one column
		// (17.18.3 ST_BrType column) and a break to the next column in
		// one of several.
		for _, n := range d.columnBreaks {
			st := *n.Style
			st.BreakBefore = css.Page
			if s.cols > 1 {
				st.BreakBefore = css.Column
			}
			n.Style = d.share(&st)
		}
		d.columnBreaks = nil
		d.liftGroups(s)
		if continuesColumns(prev, s) && len(s.blocks) > 0 {
			// The section continues in the next column of its page.
			n := s.blocks[0].node
			st := *n.Style
			st.BreakBefore = css.Column
			n.Style = d.share(&st)
			prev.blocks = append(prev.blocks, s.blocks...)
			prev.pending = append(prev.pending, s.pending...)
			prev.endnotes, prev.noEndnote = len(d.endnoteBodies), s.noEndnote
			return
		}
		s.endnotes = len(d.endnoteBodies)
		if n := sp.Child(w, "noEndnote"); n != nil {
			s.noEndnote = ooxml.Toggle(n)
		}
		secs = append(secs, s)
		prev = s
	}
	d.inBody = true
	if body != nil && d.opts.DerivedAltText {
		d.markCaptions(mergeDeleted(body.Kids()))
	}
	if body != nil {
		// Each paragraph lays its lines on the document grid of the
		// section it belongs to, whose sectPr closes the section after it.
		var grids []float64
		var sects []*ooxml.Element
		for _, e := range mergeDeleted(body.Kids()) {
			if sp := e.Child(w, "pPr").Child(w, "sectPr"); sp != nil && e.Is(w, "p") {
				grids = append(grids, linePitch(sp))
				sects = append(sects, sp)
			}
		}
		grids = append(grids, linePitch(body.Child(w, "sectPr")))
		sects = append(sects, body.Child(w, "sectPr"))
		next := func() {
			d.linePitch, d.page, d.columned, d.noteSect = 0, nil, false, nil
			d.vertical = false
			d.charGrid = charGrid{}
			d.noteSects = closed
			if closed < len(grids) {
				d.linePitch = grids[closed]
				d.page = d.pageOf(sects[closed])
				d.columned = columned(sects[closed])
				d.noteSect = sects[closed]
				d.vertical = sectionWritingMode(attrOr(sects[closed].Child(w, "textDirection"), "val")) != css.HorizontalTB
				d.charGrid = sectionCharGrid(sects[closed], d.page.contentWidth(), d.charUnit)
			}
		}
		next()
		kids := mergeDeleted(body.Kids())
		for _, e := range kids {
			if d.ctx.Err() != nil {
				break
			}
			if e.Is(w, "sectPr") {
				continue
			}
			sp := e.Child(w, "pPr").Child(w, "sectPr")
			if !e.Is(w, "p") {
				sp = nil
			}
			// An empty paragraph that only carries a section break is not
			// laid out, as LibreOffice imports it, unless it starts the
			// document: its section then takes a page of its own.
			if sp == nil || !emptyParagraph(e) || closed == 0 && len(cur) == 0 {
				n := len(cur)
				d.blocksInto(st, nil, &ooxml.Element{Children: []*ooxml.Element{e}}, 0, &cur)
				if sp != nil && n > 0 && fieldCodesOnly(e) {
					// Its field characters are read; its line is not.
					cur = cur[:n]
				}
			}
			if sp != nil {
				closeSection(sp)
				next()
			}
		}
	}
	closeSection(body.Child(w, "sectPr"))
	d.fillTOCs(secs)
	d.inBody = false
	d.linePitch, d.page, d.columned, d.noteSect = 0, nil, false, nil
	d.charGrid = charGrid{}
	// Name the pages: a continuous break keeps the page when its size
	// does not change; any other break starts a page, where the first
	// paragraph keeps only the part of its space before that the last
	// paragraph's space after did not already give, as LibreOffice lays
	// a section's first page out.
	for i, s := range secs {
		s.name = fmt.Sprintf("s%d", i)
		s.id = d.newID("sec")
		switch {
		case i > 0 && d.opts.SinglePage:
			// One page has one width: a section of another lays its
			// content out in the first section's.
			s.name = secs[0].name
			if s.width != secs[0].width {
				d.warn(warn.PageSetupUnsupported, warn.Approximated, fmt.Sprintf("section %d, %.1f points wide, is laid out at the %.1f points of the first section on the single page", i+1, s.width, secs[0].width))
			}
		case i > 0 && s.breakType == "continuous":
			// A page lays its text out in one direction: a section of
			// another starts its own page.
			if samePage(secs[i-1], s) && secs[i-1].mode == s.mode {
				s.name = secs[i-1].name
				secs[i-1].balance = true
			}
		}
		owner := s
		for _, o := range secs[:i] {
			if o.name == s.name {
				owner = o
				break
			}
		}
		if owner != s && s.breakType == "continuous" {
			s.inset = sideInset(owner, s)
		}
		// The drawings take the page of the section whose pages s
		// shares, and the columns of s.
		geo := *owner
		geo.cols, geo.colSpace, geo.colTracks = s.cols, s.colSpace, s.colTracks
		for _, a := range s.pending {
			a.resolve(&geo)
			if !d.opts.SinglePage {
				continue
			}
			if ha, ok := a.heightAnchor(&geo); ok {
				d.heightAnchors = append(d.heightAnchors, ha)
			}
		}
		if i > 0 && s.name != secs[i-1].name && len(s.blocks) > 0 && len(secs[i-1].blocks) > 0 {
			first, last := s.blocks[0].info, secs[i-1].blocks[len(secs[i-1].blocks)-1].info
			if first != nil && last != nil {
				first.before = max(0, first.before-last.after)
			}
		}
	}
	return secs
}

// fieldCodesOnly reports a w:p whose runs hold the start of a field
// alone, its begin and separate characters and its codes (17.16.18
// fldChar, 17.16.23 instrText), and so nothing a page shows: a paragraph
// that carries a section break holding such runs alone prints no line in
// Word, as an empty one prints none. One where a field ends prints its
// line.
//
// # Corpus evidence
//
//   - libreoffice/docx ooxmlexport/IndexFieldFlagF.docx: Word prints the
//     entries of an INDEX field whose begin and separator sit in a
//     paragraph of a continuous section break 25.3 points below the
//     heading before it, as it prints those of an index whose break
//     paragraph is empty, where a line of that paragraph would add 25.
//   - openxmlsdk/docx v2FxTestFiles/wordprocessing/bookmark/bookmark.docx:
//     leaving out the line of a break paragraph that ends a TOC field
//     lowers layout from 0.400 to 0.380.
func fieldCodesOnly(p *ooxml.Element) bool {
	runs := false
	for _, c := range p.Children {
		switch {
		case c.Is(w, "pPr"), c.Is(w, "bookmarkStart"), c.Is(w, "bookmarkEnd"), c.Is(w, "proofErr"):
		case c.Is(w, "r"):
			for _, k := range c.Children {
				if !k.Is(w, "rPr") && !k.Is(w, "fldChar") && !k.Is(w, "instrText") || k.Is(w, "fldChar") && attrOr(k, "fldCharType") == "end" {
					return false
				}
			}
			runs = true
		default:
			return false
		}
	}
	return runs
}

// emptyParagraph reports a w:p without runs, fields or drawings.
func emptyParagraph(p *ooxml.Element) bool {
	for _, c := range p.Children {
		if !c.Is(w, "pPr") && !c.Is(w, "bookmarkStart") && !c.Is(w, "bookmarkEnd") && !c.Is(w, "proofErr") {
			return false
		}
	}
	return true
}

// sectionNode returns the block of section s: its page name, its columns,
// its blocks, its break to an odd or even page.
//
// # Corpus evidence
//
//   - litho/docx intl-rtl-hebrew: Word prints a right-to-left section of
//     two columns from its right column, and leaves the left one empty
//     where the content fits the right one: the document's last section
//     is not balanced.
//   - litho/docx sink-paper: Word balances the columns of the last section
//     with the endnotes that follow it.
func (d *document) sectionNode(s *section, extra []*layout.Node) *layout.Node {
	st := d.blockStyle()
	st.Page = s.name
	st.Margin[css.Left], st.Margin[css.Right] = css.Pts(s.inset[0]), css.Pts(s.inset[1])
	if s.cols <= 1 && s.colWidth > 0 {
		// A list of columns of different widths that holds one column
		// sets the text's width (17.6.3 col).
		st.MaxWidth = css.Pts(s.colWidth)
	}
	if s.cols > 1 {
		st.Columns.Count = s.cols
		st.ColumnGap = css.Pts(s.colSpace)
		if len(s.colTracks) > 0 {
			setColumnTracks(st, s.colTracks)
		}
		if !s.balance && len(extra) == 0 {
			// Word balances the columns of a section only where the next
			// section continues on its page, or where the endnotes follow
			// it; any other section fills its columns one after the
			// other, the document's last included.
			st.Columns.Fill = css.FillAuto
		}
		if s.rtl {
			// A right-to-left section lays its first column on the right
			// (17.6.1 bidi); a paragraph keeps its own direction.
			st.Direction = css.RTL
		}
		if s.colSep {
			st.Columns.RuleStyle = css.Solid
			st.Columns.RuleWidth = columnRuleWidth
			st.Columns.RuleColor = css.Color{A: 1}
		}
	}
	switch s.breakType {
	case "oddPage":
		st.BreakBefore = css.RightPage
	case "evenPage":
		st.BreakBefore = css.LeftPage
	}
	kids := append(d.finish(s.blocks, s.index == 0), extra...)
	return &layout.Node{Kind: layout.Element, Style: st, ID: s.id, Children: kids}
}

// sectionAlign returns how far a section's text moves down its pages, as
// a fraction of the room it leaves, by its vAlign (ECMA-376 Part 1,
// 17.6.23, 17.18.101 ST_VerticalJc): center sets it in the middle of the
// text area, bottom against its bottom; both spreads the room between
// the paragraphs, reported as true.
//
// # Corpus evidence
//
//   - litho/docx sections-valign and sink-report: Word prints a page of a
//     section of vAlign center with its text centred between the margins,
//     and one of bottom with its last line against the bottom margin. On
//     the page of both, its first paragraph starts where it would at
//     the top and each of the three gaps between its four paragraphs
//     grows by 180.4 pt, a third of the room, its last paragraph's space
//     after reaching the bottom margin.
//   - probe, docx: three paragraphs of a section of vAlign both print 305.3
//     pt further apart each, the first at the top margin, the last
//     paragraph's space after ending at the bottom margin.
func sectionAlign(v string) (float64, bool) {
	switch v {
	case "center":
		return 0.5, false
	case "bottom":
		return 1, false
	case "both":
		return 0, true
	}
	return 0, false
}
