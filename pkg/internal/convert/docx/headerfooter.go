package docx

import (
	"math"
	"strconv"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// maxSubLayoutPages caps the pages of a header or footer laid out on its
// own. Anti-DoS guard, not spec-mandated: a header is a few lines.
const maxSubLayoutPages = 4

// measureSide is the height of the page a header or footer is measured
// on, in points: taller than any header.
const measureSide = 14400

// measureLift is how far down its page a header or footer is measured,
// in points: room above it for its drawings positioned above their
// paragraphs, which [layout.Result.Extents] would cut at the page's top.
// A drawing more than measureLift above its paragraph lies off its page:
// Word's largest page side is 22 inches (17.6.13 pgSz).
const measureLift = 1584

// pages holds the page setup the layout asks for: the sections by page
// name and the first page of each, once the layout placed them.
type pages struct {
	d      *document
	secs   []*section
	byName map[string]*section
	// height is the height of a single page, 0 until its content is laid
	// out: the page is then [office.MaxPageSide] tall and trimmed, or
	// [office.Options.FittedPageLimit] tall once tall is set.
	height float64
	// tall lays a single page out past [office.MaxPageSide], once the
	// content was found to pass it.
	tall bool
	// firstPage holds, by page name, the index of the first page the
	// layout asked a box of that name for: the section's first page.
	firstPage map[string]int
	// notices holds the footnote continuation notice laid out at each
	// text width of the sections, none when the document has none.
	notices map[float64]*layout.FootnoteNotice
	// grown holds, by 0-based page index, the heights of the header and
	// footer of the pages whose running heads (STYLEREF) made them taller
	// than measured, which their page boxes take; seen collects them as
	// the pages are painted, for the next layout ([document.convert]).
	grown, seen map[int][2]float64
	// lineMarks holds the line numbers of each page by its 0-based index
	// ([pages.linesPlaced]).
	lineMarks map[int][]lineMark
	// hfComments are the comment marks of the header and footer the last
	// margins call laid out, which marginComments hands over.
	hfComments []typeset.CommentMark
}

// maxRunningHeadPasses caps the layouts the running heads of a document
// add: a page whose header grows with the heading it shows is laid out
// again on a page box that holds it, which may move the headings. Anti-DoS
// guard, not spec-mandated: one more layout settles a header that grows
// on some pages, a second one the pages it moved.
const maxRunningHeadPasses = 2

// heightSlack is how much taller than measured a header or footer may lay
// out, in points, before its page box grows: rounding of the layout, not
// a line.
const heightSlack = 0.01

// relayout reports whether the running heads of the pages just painted
// need page boxes other than those they were laid out on, and takes them
// for the next layout.
func (p *pages) relayout() bool {
	same := len(p.seen) == len(p.grown)
	for k, v := range p.seen {
		if p.grown[k] != v {
			same = false
		}
	}
	p.grown, p.seen = p.seen, nil
	return !same
}

// newPages measures the headers and footers of every section and returns
// the page setup.
func (d *document) newPages(secs []*section) *pages {
	p := &pages{d: d, secs: secs, byName: map[string]*section{}, firstPage: map[string]int{}}
	for _, s := range secs {
		if _, ok := p.byName[s.name]; !ok {
			p.byName[s.name] = s
		}
		for _, kind := range []string{"default", "first", "even"} {
			probe := &fieldValues{page: 1, pages: 1, sectionPages: 1, format: "decimal"}
			if part := s.headers[kind]; part != "" {
				s.headerH[kind], s.areas[kind] = p.measure(s, part, probe, false)
			}
			if part := s.footers[kind]; part != "" {
				var areas []layout.PageExclusion
				s.footerH[kind], areas = p.measure(s, part, probe, true)
				s.areas[kind] = append(s.areas[kind], areas...)
			}
		}
		if d.footNotice != nil && p.notices[s.contentWidth()] == nil {
			if p.notices == nil {
				p.notices = map[float64]*layout.FootnoteNotice{}
			}
			p.notices[s.contentWidth()] = p.notice(s.contentWidth())
		}
	}
	return p
}

// notice lays out the footnote continuation notice of the document
// (ECMA-376 Part 1, 17.11.6 continuationNotice) at width points, nil when
// it shows no text: Word prints it under the last line a page shows of a
// footnote that continues on the next page.
//
// # Corpus evidence
//
//   - litho/docx footnotes: Word prints "(continued on next page)", the
//     right-aligned paragraph of the continuationNotice footnote, one
//     footnote line below the last line page 1 shows of a long footnote,
//     the footnote's lines one line higher than without it.
func (p *pages) notice(width float64) *layout.FootnoteNotice {
	d := p.d
	ns := &story{part: d.footnotesPart}
	d.nested++
	content := d.finish(d.blocks(ns, nil, d.footNotice, 1), false)
	d.nested--
	if !showsText(content, 0) {
		return nil
	}
	st := d.blockStyle()
	st.Display = css.FlowRoot
	st.Width = css.Pts(width)
	n := &layout.Node{Kind: layout.Element, Style: st, ID: "\x00notice", Children: content}
	res, err := layout.Layout(d.ctx, wrap(d.blockStyle(), n), d.fonts, layout.Options{
		Page:     layout.PageBox{Width: width, Height: measureSide},
		Lang:     d.lang(),
		Image:    d.loadShade,
		MaxPages: maxSubLayoutPages,
	})
	defer res.Release()
	if err != nil || len(res.Pages) == 0 {
		// A notice that does not lay out prints nothing.
		d.stop(err)
		return nil
	}
	r, ok := res.Extents[n.ID]
	if !ok || !(r.Height > 0) {
		return nil
	}
	return &layout.FootnoteNotice{Height: r.Height, Content: artifacts(res.Pages[0].Content)}
}

// content builds the blocks of a header or footer part with the page
// fields v, and returns the drawings in it positioned from the page,
// which the caller places once it knows where the part sits.
//
// # Corpus evidence
//
//   - litho/docx doc-watermark-picture: Word prints a picture anchored in
//     a header from the page at its page offsets, mid-page, not beside
//     the header's paragraph.
//   - libreoffice/docx ooxmlimport/n779627b: layout rises from 0 to 0.37.
func (p *pages) content(sec *section, part string, v *fieldValues) (*layout.Node, []pendingAnchor) {
	r := p.d.hfRoot(part)
	st := p.d.blockStyle()
	// A flow root keeps its paragraphs' margins inside it, as the header
	// and footer areas of Writer do.
	st.Display = css.FlowRoot
	n := &layout.Node{Kind: layout.Element, Style: st}
	if r == nil {
		return n, nil
	}
	s := &story{part: part, fields: v}
	// A drawing sized from the page takes the page of the section the
	// part is laid out for.
	page := p.d.page
	p.d.inMargin, p.d.marginAnchors, p.d.page = true, nil, sec
	// No comment range of the body reaches into the part.
	restore := p.d.comments.apart()
	n.Children = p.d.finish(p.d.blocks(s, nil, r, 1), false)
	restore()
	anchors := p.d.marginAnchors
	p.d.inMargin, p.d.marginAnchors, p.d.page = false, nil, page
	return n, anchors
}

// measure returns the height of a header or footer part laid out at the
// width of section s's text, a footer when foot is set, and the areas its
// floating tables and its drawings that wrap take on a page of s, grown
// by the room the text keeps from them ([document.placeBandTable],
// [bandArea]).
func (p *pages) measure(s *section, part string, v *fieldValues, foot bool) (float64, []layout.PageExclusion) {
	n, anchors := p.content(s, part, v)
	n.ID = "\x00measure"
	for i, a := range anchors {
		if a.area {
			a.n.ID = "\x00area" + strconv.Itoa(i)
		}
		if a.inPart {
			a.resolve(s)
		}
	}
	areaW := max(s.width-s.margin[css.Left]-s.margin[css.Right]-s.gutter, minPageArea)
	n.Style.Width = css.Pts(areaW)
	root := p.d.blockStyle()
	root.Padding[css.Top] = css.Pts(measureLift)
	res, err := layout.Layout(p.d.ctx, wrap(root, n), p.d.fonts, layout.Options{
		Page:     layout.PageBox{Width: areaW, Height: measureSide},
		Lang:     p.d.lang(),
		Image:    p.d.loadShade,
		MaxPages: maxSubLayoutPages,
	})
	defer res.Release()
	if err != nil {
		// A header or footer that does not lay out takes no room.
		p.d.stop(err)
		return 0, nil
	}
	h := 0.0
	if r, ok := res.Extents[n.ID]; ok {
		h = r.Height
	}
	// The part's top-left corner on the page, as [pages.margins] sets it.
	x0, y0 := s.margin[css.Left]+s.gutter, max(0, s.headerAt(h))
	if foot {
		y0 = max(0, s.height-s.footerAt(h)-h)
	}
	for _, a := range anchors {
		if !a.inPart {
			a.resolve(s)
		}
	}
	clearBand(anchors, s.width)
	var areas []layout.PageExclusion
	for _, a := range anchors {
		if r, ok := res.Extents[a.n.ID]; ok && a.area {
			areas = append(areas, bandArea(a, r, x0, y0))
		}
	}
	return h, areas
}

// clearBand moves each drawing of a header or footer that wraps the text
// and keeps off the other drawings (20.4.2.3 allowOverlap off),
// positioned from the page, off the drawings of the part before it that
// it overlaps, as Word moves one: right of each one it meets, or, where
// it would pass the page's right edge, width, below it at its own left
// offset. Sizes are the drawings' extents (20.4.2.7).
//
// # Corpus evidence
//
//   - libreoffice/docx layout/tdf124600.docx: of two header text boxes
//     of allowOverlap 0, 453 and 454 points wide, at 99.75 and 92.6
//     points from the page's top, Word prints the second 156.5 points
//     down, under the first, which ends at 156.
func clearBand(anchors []pendingAnchor, width float64) {
	placed := func(a pendingAnchor) bool {
		return a.area && a.page && !a.inPart && a.p.h > 0 && a.st.Left.Kind == css.Points && a.st.Top.Kind == css.Points
	}
	for i, a := range anchors {
		if !placed(a) || !a.p.noOverlap {
			continue
		}
		x, y, x0 := a.st.Left.Value, a.st.Top.Value, a.st.Left.Value
		for range i + 1 {
			moved := false
			for _, b := range anchors[:i] {
				if !placed(b) {
					continue
				}
				bx, by := b.st.Left.Value, b.st.Top.Value
				if x < bx+b.p.w && x+a.p.w > bx && y < by+b.p.h && y+a.p.h > by {
					if bx+b.p.w+a.p.w <= width {
						x = bx + b.p.w
					} else {
						x, y = x0, by+b.p.h
					}
					moved = true
				}
			}
			if !moved {
				break
			}
		}
		a.st.Left, a.st.Top = css.Pts(x), css.Pts(y)
	}
}

// bandArea returns the area of the page the box of a, a floating table
// or a drawing that wraps of a header or footer, takes, r its extent in
// its part's layout and x0, y0 the part's top-left corner on the page:
// its border box, at its offsets from the page or, positioned from its
// paragraph, where its part's layout put it, grown by the room the text
// keeps from it. The body's text keeps clear of it as of a drawing of
// the body: Word wraps the body's lines around a header's or footer's
// drawing by its wrapping and distances (ECMA-376 Part 1, 20.4.2.3), and
// lays the header's own text out over it unwrapped.
//
// # Corpus evidence
//
//   - libreoffice/docx layout/tdf124600.docx: Word prints a header's text
//     box of wrapSquare at 99.75 points from the page's top, the body's
//     first paragraph, 99.25 points down, moved below it.
//   - poi/docx document/zero-length.docx: Word prints a header's picture
//     of wrapSquare 32.75 points above its paragraph, out of the page's
//     top margin, at 23.95 points, the header not grown by it.
//   - poi/docx integration/stress017.docx: Word prints a header's text
//     box of wrapTopAndBottom 7.2 points under its paragraph's top beside
//     the paragraph's inline logo, which stays on the paragraph's first
//     line.
//   - probe, docx: Word prints a header's text box of wrapSquare 100
//     points from the page and 60 tall over the whole text width, the
//     body's first line above it, its second at its bottom.
func bandArea(a pendingAnchor, r typeset.Rect, x0, y0 float64) layout.PageExclusion {
	g, pd := a.st.WrapGap, a.st.Padding
	// The extent holds the box's content and borders: its padding, a
	// text box's insets, is the box's too.
	pad := func(side css.Side) float64 {
		if pd[side].Kind == css.Points {
			return max(pd[side].Value, 0)
		}
		return 0
	}
	x, y := a.st.Left.Value, a.st.Top.Value
	if a.inPart {
		x, y = x0+r.X-pad(css.Left), y0+r.Y-measureLift-pad(css.Top)
	}
	w, h := r.Width+pad(css.Left)+pad(css.Right), r.Height+pad(css.Top)+pad(css.Bottom)
	if a.p.w > 0 && a.p.h > 0 {
		// A drawing takes its extent (20.4.2.7), whatever its text
		// overflows.
		w, h = a.p.w, a.p.h
	}
	return layout.PageExclusion{
		X: x - g[css.Left], Y: y - g[css.Top],
		Width:  w + g[css.Left] + g[css.Right],
		Height: h + g[css.Top] + g[css.Bottom],
		Wrap:   a.st.FrameWrap,
	}
}

// wrap returns a root block holding n.
func wrap(st *css.Style, n ...*layout.Node) *layout.Node {
	return &layout.Node{Kind: layout.Element, Style: st, Children: n}
}

// box returns the page box of the page info names (PageFor): its section's
// size and margins, the top and bottom margins grown to hold a header or
// footer taller than its distance leaves, as Word and Writer grow them,
// the section's page borders and the document's page background.
func (p *pages) box(info layout.PageInfo) layout.PageBox {
	if p.d.opts.SinglePage {
		return p.singleBox()
	}
	s := p.byName[info.Name]
	if s == nil {
		s = p.secs[0]
	}
	first, ok := p.firstPage[info.Name]
	if !ok || info.Index < first {
		p.firstPage[info.Name], first = info.Index, info.Index
	}
	return p.sectionBox(s, info.Index, s.titlePage && info.Index == first)
}

// singleBox returns the page box of a single page: the first section's
// width, side and top margins, the last section's bottom margin, and
// [office.MaxPageSide] tall, or [office.Options.FittedPageLimit] once
// [pages.tall] is set, the page the layout trims to its content, or the
// height its content measured once it is known.
func (p *pages) singleBox() layout.PageBox {
	b := p.sectionBox(p.secs[0], 0, false)
	b.Margin[css.Bottom] = p.sectionBox(p.secs[len(p.secs)-1], 0, false).Margin[css.Bottom]
	b.Height = office.MaxPageSide
	if p.tall {
		b.Height = p.d.opts.FittedPageLimit()
	}
	if p.height > 0 {
		b.Height = p.height
	}
	return b
}

// bandHeights returns the heights of the header and of the footer that
// size a page of section s: those of its title page, or the taller of the
// default and the even one of any other.
func (s *section) bandHeights(titlePage bool) (header, footer float64) {
	for _, kind := range [...]string{"default", "even", "first"} {
		if titlePage != (kind == "first") {
			continue
		}
		header, footer = max(header, s.headerH[kind]), max(footer, s.footerH[kind])
	}
	return header, footer
}

// bodyEdges returns how far from the top and from the bottom of its page
// the text of section s starts and ends beside a header and a footer of
// those heights: at its margins, further in for a header or a footer they
// do not hold, to half the page. A margin the caller gives is never cut to
// half the page: [section.checkRoom] refuses those that leave no room.
func (s *section) bodyEdges(header, footer float64) (top, bottom float64) {
	m := s.margin
	half := max(float64(s.height/2)-minPageArea/2, 0)
	edge := func(side css.Side, height, at float64) float64 {
		v := math.Abs(m[side])
		if m[side] >= 0 && height > 0 {
			v = max(v, at+height)
		}
		v = min(v, half)
		if s.asked[side] {
			v = max(v, m[side])
		}
		return v
	}
	return edge(css.Top, header, s.headerAt(header)), edge(css.Bottom, footer, s.footerAt(footer))
}

// headerAt returns how far from the page's top a header of height points
// starts: at the distance its section states, or less where the top margin
// the caller gives does not hold it there ([office.Band]).
func (s *section) headerAt(height float64) float64 {
	if !s.asked[css.Top] {
		return s.header
	}
	at, _ := office.Band(s.margin[css.Top], s.header, height)
	return at
}

// footerAt returns how far from the page's bottom a footer of height points
// ends, as [section.headerAt] places a header.
func (s *section) footerAt(height float64) float64 {
	if !s.asked[css.Bottom] {
		return s.footer
	}
	at, _ := office.Band(s.margin[css.Bottom], s.footer, height)
	return at
}

// sectionBox returns the page box of a page of section s, index being
// the page's 0-based position in the document (see [pages.box]). The
// first page of a section with a title page grows its margins by the
// first header and footer alone, the parts it prints (17.10.1), any other
// page by the section's taller default or even part.
//
// # Corpus evidence
//
//   - libreoffice/docx ooxmlexport/FDO76312.docx: Word prints a text box
//     placed at 35% of the first page, a title page without a first
//     header, at 294.6 points down, where a default header 55 points
//     taller than its distance leaves grows the top margin of the pages
//     after it.
func (p *pages) sectionBox(s *section, index int, titlePage bool) layout.PageBox {
	m := s.margin
	hh, fh := s.bandHeights(titlePage)
	kind := "default"
	switch {
	case titlePage:
		kind = "first"
	case p.d.settings.evenAndOdd && index%2 == 1:
		kind = "even"
	}
	if g, ok := p.grown[index]; ok {
		hh, fh = max(hh, g[0]), max(fh, g[1])
	}
	var areas *[]layout.PageExclusion
	if a, ok := s.areas[kind]; ok && len(a) > 0 {
		areas = &a
	}
	top, bottom := s.bodyEdges(hh, fh)
	if over := top + bottom + minPageArea - s.height; over > 0 {
		// A running head grown on this page alone passes the room the
		// caller's margins leave: the text keeps the least area.
		top = max(top-over, 0)
	}
	left, right := m[css.Left]+s.gutter, m[css.Right]
	if p.d.settings.mirrorMargins && index%2 == 1 {
		// An even page of mirrored margins has its inside margin, and
		// the gutter, on the right (17.15.1.57 mirrorMargins).
		left, right = right, left
	}
	return layout.PageBox{
		Width: s.width, Height: s.height,
		Margin:        [4]float64{top, right, bottom, left},
		Frame:         s.frame,
		AlignContent:  s.align,
		SpreadContent: s.spread,
		Background:    p.d.background,
		FootnoteRule:  footnoteRule(s.contentWidth(), p.notices[s.contentWidth()], p.d.blankSeparator),
		Exclusions:    areas,
		WritingMode:   s.mode,
	}
}

// The footnote separator LibreOffice prints for a DOCX document, whatever
// its separator footnote (ECMA-376 Part 1, 17.11.23 separator) holds: a
// black rule 144 points (two inches) long and 0.75 point thick at the
// start of the text area, 8.1 points below the body text and 4.95 points
// above the first note.
const (
	footnoteRuleLength     = 144
	footnoteRuleThickness  = 0.75
	footnoteRuleSpaceAbove = 8.1
	footnoteRuleSpaceBelow = 4.95
)

// showsText reports whether the nodes hold text other than white space.
func showsText(nodes []*layout.Node, depth int) bool {
	if depth > maxNesting {
		return false
	}
	for _, n := range nodes {
		if n.Kind == layout.Text && strings.TrimSpace(n.Text) != "" || showsText(n.Children, depth+1) {
			return true
		}
	}
	return false
}

// footnoteRule returns the footnote separator of a page whose text area
// is width points wide, ending a footnote that continues with notice; a
// blank separator note draws no rule and keeps its room.
func footnoteRule(width float64, notice *layout.FootnoteNotice, blank bool) *layout.FootnoteRule {
	line := css.Solid
	if blank {
		line = css.BorderNone
	}
	return &layout.FootnoteRule{
		Width:      min(1, footnoteRuleLength/max(width, minPageArea)),
		Thickness:  footnoteRuleThickness,
		Color:      css.Color{A: 1},
		Align:      css.AlignLeft,
		Line:       line,
		SpaceAbove: footnoteRuleSpaceAbove,
		SpaceBelow: footnoteRuleSpaceBelow,
		// Word breaks a footnote too long for its call's page and
		// continues it on the next.
		Split:  true,
		Notice: notice,
		// Word sets the footnotes of a page under a multi-column section
		// in the section's columns.
		Columns: true,
	}
}

// place records where each section starts, and where the paragraphs
// STYLEREF fields show landed (Placed).
func (p *pages) place(anchors map[string]typeset.Dest) {
	if p.d.refs != nil {
		p.d.refs.setAnchors(anchors)
	}
	for _, s := range p.secs {
		if d, ok := anchors[s.id]; ok {
			s.start = d.Page
		}
	}
}

// numbering returns the section owning page (1-based) and the page's
// number: a section owns the pages from the
// page it starts on, a continuous section from the next one; a section
// numbers its pages from its pgNumType start, else on from the previous
// section (17.6.12).
func (p *pages) numbering(page, total int) (*section, int) {
	owner := 0
	starts := make([]int, len(p.secs))
	for i, s := range p.secs {
		st := s.start
		if st == 0 {
			st = total + 1
		}
		if s.breakType == "continuous" && i > 0 && s.name == p.secs[i-1].name {
			st++
		}
		starts[i] = st
		if st <= page {
			owner = i
		}
	}
	number := 0
	for i := 0; i <= owner; i++ {
		first := starts[i]
		if i == owner {
			first = min(first, page)
		}
		if s := p.secs[i].pageStart; s != nil {
			number = *s - 1
		}
		if i < owner {
			next := starts[i+1]
			if next > first {
				number += next - first
			}
			continue
		}
		number += page - first + 1
	}
	return p.secs[owner], number
}

// sectionPages returns the count of the pages of the section that owns
// page (1-based) in a document of total pages, as [pages.numbering]
// assigns pages to sections: what SECTIONPAGES shows (17.16.5.53).
func (p *pages) sectionPages(page, total int) int {
	first, last := 1, total
	for i, s := range p.secs {
		st := s.start
		if st == 0 {
			st = total + 1
		}
		if s.breakType == "continuous" && i > 0 && s.name == p.secs[i-1].name {
			st++
		}
		if st <= page {
			first = st
		} else {
			last = min(last, st-1)
			break
		}
	}
	return max(last-first+1, 1)
}

// margins returns what the margins of a page show (MarginContent): its
// section's header and footer for the page's kind (17.10.1: the first
// page of a section with a title page takes the first header, even pages
// the even one when the settings ask for them, every other page the
// default; a first or even one the sections leave undefined is empty),
// with the page fields of the page.
func (p *pages) margins(info layout.PageInfo, total int) []typeset.Fragment {
	p.hfComments = nil
	if info.Blank {
		return nil
	}
	s, number := p.numbering(info.Index+1, total)
	sectionPages := p.sectionPages(info.Index+1, total)
	kind := "default"
	switch {
	case s.titlePage && info.Index+1 == max(s.start, 1):
		kind = "first"
	case p.d.settings.evenAndOdd && number%2 == 0:
		kind = "even"
	}
	foot, footKind := s, kind
	if p.d.opts.SinglePage {
		s, number, kind, foot, footKind = p.singleParts()
		total, sectionPages = 1, 1
	}
	pb := p.box(info)
	if info.Height > 0 {
		pb.Height = info.Height
	}
	areaW := max(pb.Width-pb.Margin[css.Left]-pb.Margin[css.Right], minPageArea)
	root := &layout.Node{Kind: layout.Element, Style: p.d.blockStyle()}
	place := func(s *section, part string, y float64, fromBottom bool, h float64) {
		if part == "" {
			return
		}
		v := &fieldValues{page: number, pages: total, sectionPages: sectionPages, format: pageFormat(s.pageFormat), sheet: info.Index + 1}
		n, anchors := p.content(s, part, v)
		if p.d.refs != nil {
			n.ID = "\x00head"
			if fromBottom {
				n.ID = "\x00foot"
			}
		}
		n.Style.Position = css.Absolute
		n.Style.Left = css.Pts(pb.Margin[css.Left])
		n.Style.Width = css.Pts(areaW)
		if fromBottom {
			y = pb.Height - y - h
		}
		n.Style.Top = css.Pts(max(0, y))
		// A drawing positioned from the page sits on the page drawn, the
		// single page trimmed to its content included.
		geo := *s
		geo.height = pb.Height
		for _, a := range anchors {
			a.resolve(&geo)
		}
		clearBand(anchors, geo.width)
		for _, a := range anchors {
			// The part is the drawing's containing block: its offsets
			// from the page become offsets from the part's corner.
			if a.inPart {
				continue
			}
			a.st.Left = css.Pts(a.st.Left.Value - pb.Margin[css.Left])
			a.st.Top = css.Pts(a.st.Top.Value - n.Style.Top.Value)
		}
		root.Children = append(root.Children, n)
	}
	headH, footH := s.headerH[kind], foot.footerH[footKind]
	if g, ok := p.grown[info.Index]; ok {
		headH, footH = max(headH, g[0]), max(footH, g[1])
	}
	place(s, s.headers[kind], s.headerAt(headH), false, headH)
	place(foot, foot.footers[footKind], foot.footerAt(footH), true, footH)
	root.Children = append(root.Children, p.lineNumberNodes(info.Index)...)
	if len(root.Children) == 0 {
		return nil
	}
	res, err := layout.Layout(p.d.ctx, wrap(p.d.blockStyle(), root), p.d.fonts, layout.Options{
		Page:      layout.PageBox{Width: pb.Width, Height: pb.Height},
		Lang:      p.d.lang(),
		Image:     p.d.loadShade,
		CellMarks: true,
		MaxPages:  maxSubLayoutPages,
	})
	defer res.Release()
	if err != nil || len(res.Pages) == 0 {
		// A header or footer that does not lay out prints nothing.
		p.d.stop(err)
		return nil
	}
	if p.d.refs != nil {
		p.noteGrown(info.Index, res, [2]float64{s.headerH[kind], foot.footerH[footKind]})
	}
	p.hfComments = res.Pages[0].Comments
	return artifacts(res.Pages[0].Content)
}

// marginComments is the layout's MarginComments when the comments print
// in the margin: the comment marks of the header and footer the last
// margins call laid out, for the same page.
func (p *pages) marginComments(layout.PageInfo) []typeset.CommentMark {
	out := p.hfComments
	p.hfComments = nil
	return out
}

// noteGrown records the heights of the header and footer of page index
// laid out in res where they pass measured, the heights they were
// measured at: their running heads (STYLEREF) show another heading than
// the one measured. Word grows the page's margin to hold its header and
// footer (17.10.1), as [pages.sectionBox] does for the measured ones.
func (p *pages) noteGrown(index int, res *layout.Result, measured [2]float64) {
	var g [2]float64
	grew := false
	for side, id := range [2]string{"\x00head", "\x00foot"} {
		if r, ok := res.Extents[id]; ok && r.Height > measured[side]+heightSlack {
			g[side], grew = r.Height, true
		}
	}
	if !grew {
		return
	}
	if p.seen == nil {
		p.seen = map[int][2]float64{}
	}
	p.seen[index] = g
}

// singleParts returns what the margins of a single page show: the
// header of the first section's first page, its kind and the page's
// number, then the footer of the last section on a page after its first,
// as the last page of the document shows it, and its kind (17.10.1). The
// page is numbered as the first section numbers its first page (17.6.12
// pgNumType start), and counts one page.
func (p *pages) singleParts() (head *section, number int, headKind string, foot *section, footKind string) {
	head, foot = p.secs[0], p.secs[len(p.secs)-1]
	number = 1
	if head.pageStart != nil {
		number = *head.pageStart
	}
	even := p.d.settings.evenAndOdd && number%2 == 0
	headKind, footKind = "default", "default"
	switch {
	case head.titlePage:
		headKind = "first"
	case even:
		headKind = "even"
	}
	if even {
		footKind = "even"
	}
	return head, number, headKind, foot, footKind
}

// artifacts returns frags with no structure element: headers and footers
// are pagination artifacts (ISO 32000-1, 14.8.2.2.2).
func artifacts(frags []typeset.Fragment) []typeset.Fragment {
	for _, f := range frags {
		switch v := f.(type) {
		case *typeset.Text:
			v.Parent = nil
		case *typeset.Image:
			v.Parent = nil
		case *typeset.Path:
			v.Parent = nil
		case *typeset.Group:
			artifacts(v.Content)
		}
	}
	return frags
}
