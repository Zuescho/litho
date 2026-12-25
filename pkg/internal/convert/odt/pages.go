package odt

import (
	"cmp"
	"fmt"
	"strconv"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/odf"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// The page Writer lays a document out on when it names no page layout:
// A4 with 2 cm margins.
const (
	defaultPageWidth  = 595.276
	defaultPageHeight = 841.890
	defaultPageMargin = 2 * 72 / 2.54
)

// instance is one use of a master page: the pages from the paragraph
// that names it, which may restart the page numbers, to the next such
// paragraph (ODF 1.3, Part 3, 20.307, style:master-page-name, and
// 20.321, style:page-number). Its pages are a named page of the layout.
type instance struct {
	name    string
	master  *odf.MasterPage
	restart int
	first   int
	seen    bool
}

// pageEntry is what the layout learned of one page: the instance it
// belongs to, the master page drawn on it, its number and its box.
type pageEntry struct {
	inst   *instance
	master *odf.MasterPage
	number int
	box    layout.PageBox
	geom   *pageGeom
	left   bool
	first  bool
}

// pageFlow is the master pages of the body and the pages laid out on
// them.
type pageFlow struct {
	// hfComments are the comment marks of the header and footer the last
	// marginContent call laid out, which marginComments hands over.
	hfComments []typeset.CommentMark
	// hfFront collects the foreground drawings of the header and footer
	// parts being built, and frontPaint holds what the last marginContent
	// call painted of them, which marginFront hands over.
	hfFront    []*layout.Node
	frontPaint []typeset.Fragment
	// hfWraps collects the drawings of the header and footer parts being
	// built that the body's text wraps around ([pageFlow.hfExclusions]).
	hfWraps   []hfWrap
	b         *builder
	opts      office.Options
	instances []*instance
	byName    map[string]*instance
	entries   []pageEntry
	geoms     map[string]*pageGeom
	// blanks marks the pages before which Writer inserts a blank page.
	blanks map[int]bool
	// building counts the geometries being built: a frame of a header
	// that asks for its page's geometry gets one without the header and
	// footer, which are what is being measured.
	building int
	// height is the height of a single page, 0 until its content is laid
	// out: the page is then [office.MaxPageSide] tall and trimmed, or
	// [office.Options.FittedPageLimit] tall once tall is set.
	height float64
	// tall lays a single page out past [office.MaxPageSide], once the
	// content was found to pass it.
	tall bool
	// grown holds, by 0-based page index, the heights of the header and
	// footer of the pages whose chapter fields made them taller than
	// measured, which their page boxes take; seen collects them as the
	// pages are painted, for the next layout ([pageFlow.relayout]).
	grown, seen map[int][2]float64
	// mode is the writing mode of the document's flow, its first page's
	// ([pageWritingMode]).
	mode css.WritingMode
}

// pageWritingMode returns the writing mode a page layout's
// style:writing-mode, wm, lays its flow out in (ODF 1.3, Part 3, 20.404):
// tb-rl and tb set lines top to bottom, stacking right to left; every
// other value sets them horizontally.
func pageWritingMode(wm string) css.WritingMode {
	switch wm {
	case "tb-rl", "tb":
		return css.VerticalRL
	}
	return css.HorizontalTB
}

// writingMode returns the writing mode of the pages of the master page
// mp ([pageWritingMode]).
func (f *pageFlow) writingMode(mp *odf.MasterPage) css.WritingMode {
	if mp == nil {
		return css.HorizontalTB
	}
	pl := f.b.styles.PageLayouts[mp.PageLayout]
	if pl == nil {
		return css.HorizontalTB
	}
	return pageWritingMode(pl.Page.Get("style:writing-mode"))
}

// hfGeom is a header's or footer's placement on its page.
type hfGeom struct {
	el *odf.Element
	// x and w are its box's left edge and width; h its height, at least
	// its minimum; space the room between it and the body.
	x, w, h, space float64
	// border, pad and bg are its box's borders, padding and background
	// colour (ODF 1.3, Part 3, 17.6 style:header-footer-properties): its
	// content is laid out inside them.
	border [4]css.Border
	pad    [4]float64
	bg     css.Color
	// footer reports a footer; wraps one holding a drawing the body's
	// text wraps around ([pageFlow.hfExclusions]).
	footer, wraps bool
}

// edges returns the room g's borders and padding take across and down.
func (g *hfGeom) edges() (across, down float64) {
	for _, sd := range [...]css.Side{css.Left, css.Right} {
		across += usedWidth(g.border[sd]) + g.pad[sd]
	}
	for _, sd := range [...]css.Side{css.Top, css.Bottom} {
		down += usedWidth(g.border[sd]) + g.pad[sd]
	}
	return across, down
}

// boxStyle returns the style of g's box: its borders stroked as Writer
// strokes them, its padding and its background, content-box sized.
func (g *hfGeom) boxStyle(st *css.Style) {
	st.Border = g.border
	strokeBorders(st)
	for i, v := range g.pad {
		st.Padding[i] = css.Pts(v)
	}
	st.BackgroundColor = g.bg
}

// pageGeom is the geometry of a master page in one variant (left or
// right, first or not): the page box and its header and footer.
type pageGeom struct {
	box            layout.PageBox
	header, footer *hfGeom
	format         string
	mirrored       bool
	// top and bottom are the page area's edges less the header and
	// footer: where the header starts and the footer ends.
	top, bottom float64
	// slack is the room a margin the caller gives leaves between the
	// header and the body, and between the body and the footer, which one
	// grown on its page takes first.
	slack [2]float64
	// pictureFill reports a page layout filled with a bitmap, a gradient
	// or a hatch (draw:fill), which a frame without a fill shows through
	// ([builder.pageFill]).
	pictureFill bool
}

// newPageFlow returns the page flow of the document's master pages.
func newPageFlow(b *builder, opts office.Options) *pageFlow {
	return &pageFlow{b: b, opts: opts, byName: map[string]*instance{}, geoms: map[string]*pageGeom{}, blanks: map[int]bool{}}
}

// reset forgets the pages a layout laid out, for another layout of the
// same document.
func (f *pageFlow) reset() {
	f.entries = nil
	f.blanks = map[int]bool{}
	for _, inst := range f.instances {
		inst.first, inst.seen = 0, false
	}
}

// defaultMaster returns the master page the document starts on when its
// first paragraph names none: Writer's "Standard", else the first.
func (f *pageFlow) defaultMaster() *odf.MasterPage {
	if mp := f.b.styles.Master("Standard"); mp != nil {
		return mp
	}
	if len(f.b.styles.Masters) > 0 {
		return f.b.styles.Masters[0]
	}
	return nil
}

// start opens a new instance of the master page named master, restarting
// the numbers at restart when it is positive.
func (f *pageFlow) start(master string, restart int) *instance {
	mp := f.b.styles.Master(master)
	if mp == nil {
		mp = f.defaultMaster()
	}
	inst := &instance{name: "odt-page-" + strconv.Itoa(len(f.instances)+1), master: mp, restart: restart}
	if len(f.instances) == 0 {
		f.mode = f.writingMode(mp)
	}
	f.instances = append(f.instances, inst)
	f.byName[inst.name] = inst
	return inst
}

// maxNextChain bounds the style:next-style-name steps followed for one
// page: 64. Anti-DoS guard, not spec-mandated: a chain of master pages
// is a few deep, and a cycle repeats.
const maxNextChain = 64

// masterAt returns the master page of the page offset pages after the
// first page of an instance whose master is mp: style:next-style-name
// followed that many times (ODF 1.3, Part 3, 16.9).
func (f *pageFlow) masterAt(mp *odf.MasterPage, offset int) *odf.MasterPage {
	for i := 0; i < offset && i < maxNextChain && mp != nil; i++ {
		next := f.b.styles.Master(mp.Next)
		if next == nil || next == mp {
			break
		}
		mp = next
	}
	return mp
}

// pageFor is the layout's PageFor: the page box of the master page the
// page shows, the instance its name says, at its offset in it. A page
// shows the first page's header and footer of its master page when it is
// the first page in a row of that master page (ODF 1.3 Part 3, 16.11
// style:header-first; LibreOffice's loext:footer-first).
//
// # Corpus evidence
//
//   - libreoffice/odt: odfexport/tdf135338_firstLeftPageFooter.odt
//     alternates two master pages that name each other as their next one;
//     LibreOffice prints each one's first footer on every page.
func (f *pageFlow) pageFor(info layout.PageInfo) layout.PageBox {
	if f.opts.SinglePage {
		return f.singleBox(info.Index)
	}
	inst := f.byName[info.Name]
	if inst == nil && len(f.instances) > 0 {
		inst = f.instances[0]
	}
	if inst == nil {
		inst = f.start("", 0)
	}
	if !inst.seen || info.Index < inst.first {
		inst.first, inst.seen = info.Index, true
	}
	offset := info.Index - inst.first
	for i := range f.blanks {
		if i > info.Index {
			delete(f.blanks, i)
		}
	}
	mp := f.masterAt(inst.master, offset)
	restart := 0
	if offset == 0 {
		restart = inst.restart
	}
	var prev *pageEntry
	if info.Index > 0 && info.Index-1 < len(f.entries) {
		prev = &f.entries[info.Index-1]
	}
	number, left, blank := f.pageSide(prev, f.pageUsage(mp), restart)
	if blank {
		f.blanks[info.Index] = true
	} else {
		delete(f.blanks, info.Index)
	}
	// A page is the first of its master page when the page before it
	// shows another: the first page of an instance, or one that
	// style:next-style-name moves to another master page.
	first := offset == 0 || f.masterAt(inst.master, offset-1) != mp
	g := f.geom(mp, left, first)
	box := g.box
	if h, ok := f.grown[info.Index]; ok {
		// A chapter field that resolves to a longer text on this page
		// grows its header or footer, and the body starts lower or ends
		// higher.
		if g.header != nil {
			box.Margin[css.Top] += max(h[0]-g.header.h-g.slack[0], 0)
		}
		if g.footer != nil {
			box.Margin[css.Bottom] += max(h[1]-g.footer.h-g.slack[1], 0)
		}
		// A header grown past the page keeps the body its least area, as
		// the page's own geometry does ([pageFlow.buildGeom]).
		if top, bottom := box.Margin[css.Top], box.Margin[css.Bottom]; top+bottom > box.Height-minPageArea {
			box.Margin[css.Bottom] = max(box.Height-minPageArea-top, 0)
			box.Margin[css.Top] = min(top, box.Height-minPageArea)
		}
	}
	for len(f.entries) <= info.Index {
		f.entries = append(f.entries, pageEntry{})
	}
	f.entries[info.Index] = pageEntry{inst: inst, master: mp, number: number, box: box, geom: g, left: left, first: first}
	f.entries = f.entries[:info.Index+1]
	return box
}

// pageUsage returns the style:page-usage of a master page's layout (ODF
// 1.3 Part 3, 19.505): all, left, right or mirrored; "" when it states
// none.
func (f *pageFlow) pageUsage(mp *odf.MasterPage) string {
	if mp == nil {
		return ""
	}
	if pl := f.b.styles.PageLayouts[mp.PageLayout]; pl != nil {
		return pl.PageUsage
	}
	return ""
}

// pageSide returns the number of a page, whether it is a left page, and
// whether Writer inserts a blank page before it, from the page before it
// (nil for the first page), the page usage of its master page and the
// number it restarts at (0 for none).
//
// Writer puts a page on the side its master page asks: right or left
// for a layout of right or left pages only, else the side of the number
// a restart states (odd numbers on right pages), else the side after the
// page before it. A page that would fall on the other side takes a blank
// page before it, which the page numbers and the page count include and
// the PDF export leaves out. The first page is a right page; a restart
// alone sets its side with no blank page. The side follows the pages,
// not the numbers: a restart at an even number on a right-only master
// page prints that number on a right page.
//
// # Corpus evidence
//
//   - probe, odt: chapters on a right-only master page after a title
//     page print "Right 3 of 7" and "Right 5 of 7" in LibreOffice 26.8,
//     a chapter longer than a page "Right 3" then "Right 5", a first page
//     on a left-only master page "Left 2 of 2", left-only chapters after
//     a title page "Left 2" and "Left 4".
//   - probe, odt: a right-only master page restarting at 2 after a title
//     page prints "Right 2 of 3"; a Standard page after it "Page 3", and
//     the next right-only page "Right 4 of 5", with no blank page before
//     it.
//   - probe, odt: a first page restarting at 2 prints "Page 2 of 2".
func (f *pageFlow) pageSide(prev *pageEntry, usage string, restart int) (number int, left, blank bool) {
	number = 1
	natural := false
	if prev != nil {
		number = prev.number + 1
		natural = !prev.left
	}
	left = natural
	sided := usage == "right" || usage == "left"
	switch {
	case sided:
		left = usage == "left"
	case restart > 0:
		left = restart%2 == 0
	}
	blank = left != natural && (prev != nil || sided)
	if blank {
		number++
	}
	if restart > 0 {
		number = restart
	}
	return number, left, blank
}

// singleParts returns the geometries a single page takes its header and
// its footer from, and the page's number: the first page of the first
// master page use, numbered as it restarts or 1, then the master page a
// page after the first of the last use shows, as the last page of the
// document shows it, on a page of the same number.
func (f *pageFlow) singleParts() (head, foot *pageGeom, number int) {
	first, last := f.instances[0], f.instances[len(f.instances)-1]
	number = 1
	if first.restart > 0 {
		number = first.restart
	}
	left := number%2 == 0
	return f.geom(first.master, left, true), f.geom(f.masterAt(last.master, 1), left, false), number
}

// singleBox returns the page box of a single page, recording the page as
// pageFor does: the header's page with the footer's bottom margin,
// [office.MaxPageSide] tall, or [office.Options.FittedPageLimit] once
// [pageFlow.tall] is set, the page the layout trims to its content, or the
// height its content measured once it is known.
func (f *pageFlow) singleBox(index int) layout.PageBox {
	if len(f.instances) == 0 {
		f.start("", 0)
	}
	head, foot, number := f.singleParts()
	box := head.box
	box.Margin[css.Bottom] = foot.box.Margin[css.Bottom]
	box.Height = office.MaxPageSide
	if f.tall {
		box.Height = f.opts.FittedPageLimit()
	}
	if f.height > 0 {
		box.Height = f.height
	}
	for len(f.entries) <= index {
		f.entries = append(f.entries, pageEntry{})
	}
	f.entries[index] = pageEntry{inst: f.instances[0], master: f.instances[0].master, number: number, box: box, geom: head, first: index == 0}
	f.entries = f.entries[:index+1]
	return box
}

// warnWidths reports each master page use whose page is not as wide as
// the first's: a single page has one width, the first's, and lays the
// content of every use out in it.
func (f *pageFlow) warnWidths() {
	if len(f.instances) == 0 {
		return
	}
	w := f.geom(f.instances[0].master, false, true).box.Width
	for i, inst := range f.instances[1:] {
		if g := f.geom(inst.master, false, true); g.box.Width != w {
			name := "the default master page"
			if inst.master != nil {
				name = "master page " + strconv.Quote(inst.master.Name)
			}
			f.b.warnEach("single-page-width", strconv.Itoa(i+1), warn.PageSetupUnsupported, warn.Approximated,
				fmt.Sprintf("%s, %.1f points wide, is laid out at the %.1f points of the first page on the single page", name, g.box.Width, w))
		}
	}
}

// geom returns the geometry of the master page mp on a left or right
// page, the first of its instance or not.
func (f *pageFlow) geom(mp *odf.MasterPage, left, first bool) *pageGeom {
	key := "\x00"
	if mp != nil {
		key = mp.Name
	}
	if left {
		key += "L"
	} else {
		key += "R"
	}
	if first {
		key += "F"
	}
	if g, ok := f.geoms[key]; ok {
		return g
	}
	if f.building > 0 {
		return f.buildGeom(mp, left, first, false)
	}
	f.building++
	g := f.buildGeom(mp, left, first, true)
	f.building--
	f.geoms[key] = g
	return g
}

// pageSize returns a page layout's size, as office.Options overrides it
// (office.Options.Paper): a side the layout does not name is the
// conversion's default paper's.
func (f *pageFlow) pageSize(pp odf.Props) (float64, float64) {
	dw, dh := f.opts.DefaultPage(defaultPageWidth, defaultPageHeight)
	w, okW := odf.Length(pp.Get("fo:page-width"))
	h, okH := odf.Length(pp.Get("fo:page-height"))
	if !okW || w <= 0 || w > office.MaxPageSide {
		w = dw
	}
	if !okH || h <= 0 || h > office.MaxPageSide {
		h = dh
	}
	return f.opts.Paper(w, h)
}

// minPageArea is the least page area a page keeps on each axis, a
// point: margins and headers that leave less are cut back.
const minPageArea = 1

// buildGeom lays a master page's page layout out (ODF 1.3, Part 3, 17.2
// and 17.5): the size, the margins, the border and padding drawn as the
// page frame inside them, then the header and the footer with their
// spacing, the body below; the left page of a mirrored layout swaps its
// side margins. hf false leaves the header and the footer out.
//
// A margin the caller gives ([office.Options.Margins]) is the distance to
// the body: the page's border and padding, and its header or footer, lie in
// it at their own distances, moved toward the edge where it does not hold
// them. On the left of a mirrored layout it is the inside margin, as Writer
// names it. Margins that leave less than [minPageArea] fail the conversion.
func (f *pageFlow) buildGeom(mp *odf.MasterPage, left, first, hf bool) *pageGeom {
	var pl *odf.PageLayout
	if mp != nil {
		pl = f.b.styles.PageLayouts[mp.PageLayout]
	}
	if pl == nil {
		pl = &odf.PageLayout{}
	}
	pp := pl.Page
	if va := pp.Get("style:vertical-align"); va != "" && va != "top" && va != "auto" {
		f.b.warn("page-vertical-align", warn.PageSetupUnsupported, warn.Approximated, "a page's text is laid out from the top, not "+va)
	}
	if wm := pp.Get("style:writing-mode"); pageWritingMode(wm) != f.mode && (strings.HasPrefix(wm, "tb") || f.mode.Vertical()) {
		// The flow of the document is laid out in one writing mode, the
		// first page's.
		f.b.warn("page-writing-mode", warn.PageSetupUnsupported, warn.Approximated, "a page of writing mode "+cmp.Or(wm, "lr-tb")+" is laid out in the first page's")
	}
	g := &pageGeom{format: pp.Get("style:num-format"), mirrored: pl.PageUsage == "mirrored"}
	switch pp.Get("draw:fill") {
	case "bitmap", "gradient", "hatch":
		g.pictureFill = true
	}
	if _, ok := pp.Lookup("style:num-format"); !ok {
		g.format = "1"
	}
	w, h := f.pageSize(pp)
	margin := [4]float64{defaultPageMargin, defaultPageMargin, defaultPageMargin, defaultPageMargin}
	if !pp.Empty() {
		margin = [4]float64{}
	}
	ps := paraState{}
	ps = foldPara(ps, pp)
	for i := range margin {
		if _, ok := pp.Lookup("fo:margin-" + sideNames[i]); ok || pp.Has("fo:margin") {
			margin[i] = max(ps.margin[i], 0)
		}
	}
	asked, own := f.opts.Margins, margin
	for i, set := range asked.Set {
		if set {
			margin[i] = max(asked.Points[i]-usedWidth(ps.border[i])-ps.padding[i], 0)
		}
	}
	if g.mirrored && left {
		margin[css.Left], margin[css.Right] = margin[css.Right], margin[css.Left]
	}
	box := layout.PageBox{Width: w, Height: h}
	inner := margin
	if hasBorder(ps.border) {
		fs := baseStyle()
		fs.Border = ps.border
		strokeBorders(fs)
		box.Frame = &layout.PageFrame{Inset: margin, Style: fs}
	}
	for i := range inner {
		inner[i] += usedWidth(ps.border[i]) + ps.padding[i]
	}
	bg, fullFill := f.pageBackground(mp, pp, ps)
	if bg != nil {
		box.Background = bg
		inset := margin
		if fullFill {
			inset = [4]float64{}
		}
		box.BackgroundInset = &inset
	}
	areaW := w - inner[css.Left] - inner[css.Right]
	g.top, g.bottom = inner[css.Top], h-inner[css.Bottom]
	if mp != nil && hf {
		g.header = f.hf(hfElement(mp.Header, mp.HeaderLeft, mp.HeaderFirst, left, first), pl.Header, inner[css.Left], areaW, true)
		g.footer = f.hf(hfElement(mp.Footer, mp.FooterLeft, mp.FooterFirst, left, first), pl.Footer, inner[css.Left], areaW, false)
	}
	if g.header != nil {
		inner[css.Top] += g.header.h + g.header.space
	}
	if g.footer != nil {
		inner[css.Bottom] += g.footer.h + g.footer.space
	}
	for i, side := range [2]css.Side{css.Top, css.Bottom} {
		part := [2]*hfGeom{g.header, g.footer}[i]
		if part == nil || !asked.Set[side] {
			continue
		}
		// The header lies in the page's border and padding, which move
		// with it.
		edge := usedWidth(ps.border[side]) + ps.padding[side]
		at, content := office.Band(asked.Points[side]-edge, own[side], part.h)
		g.slack[i], inner[side] = content-at-part.h, content+edge
		if side == css.Top {
			g.top = at + edge
		} else {
			g.bottom = h - at - edge
		}
		if box.Frame != nil {
			box.Frame.Inset[side] = at
		}
		if box.BackgroundInset != nil && !fullFill {
			box.BackgroundInset[side] = at
		}
	}
	if err := checkRoom(mp, asked, inner, w, h); err != nil {
		if f.b.err == nil {
			f.b.err = err
		}
	}
	if inner[css.Top]+inner[css.Bottom] > h-minPageArea {
		inner[css.Bottom] = max(h-minPageArea-inner[css.Top], 0)
		inner[css.Top] = min(inner[css.Top], h-minPageArea)
	}
	if inner[css.Left]+inner[css.Right] > w-minPageArea {
		inner[css.Left], inner[css.Right] = 0, 0
	}
	box.Margin = inner
	box.Footnote = f.b.footnoteArea(pp)
	box.FootnoteRule = footnoteRule(pp)
	g.box = box
	g.box.Exclusions = f.hfExclusions(g)
	return g
}

// checkRoom returns the error of margins the caller asks for that leave
// less than [minPageArea] of a page of the master page mp, w by h
// ([office.NoRoomError]), inner being the distances to its body; nil for
// margins that are all the file's.
func checkRoom(mp *odf.MasterPage, asked office.PageMargins, inner [4]float64, w, h float64) error {
	where := "the default page style"
	if mp != nil {
		where = "page style " + strconv.Quote(warn.Shown(mp.Name))
	}
	if asked.Across() && inner[css.Left]+inner[css.Right] > w-minPageArea {
		return office.NoRoomError(where, true, inner[css.Left], inner[css.Right], w)
	}
	if asked.Down() && inner[css.Top]+inner[css.Bottom] > h-minPageArea {
		return office.NoRoomError(where, false, inner[css.Top], inner[css.Bottom], h)
	}
	return nil
}

// hasBorder reports a border that draws.
func hasBorder(bd [4]css.Border) bool {
	for _, s := range bd {
		if usedWidth(s) > 0 {
			return true
		}
	}
	return false
}

// usedWidth returns a border's used width: 0 for none or hidden.
func usedWidth(bd css.Border) float64 {
	if bd.Style == css.BorderNone || bd.Style == css.BorderHidden {
		return 0
	}
	return bd.Width
}

// pageBackground returns the page box's background, nil for none, and
// whether it covers the whole page rather than the area inside its
// margins. The fill of the master page's drawing-page style (draw:fill,
// which Writer 7 and later writes) wins, then the draw:fill of the page
// layout (Writer 6), each over the page or inside its margins as
// draw:background-size says; when it says nothing, a stretched bitmap
// and a bitmap drawn once inside the margins, any other fill over the
// page; else the
// page layout's fo:background-color and style:background-image (ODF 1.3,
// Part 3, 20.175 and 17.3), which Writer paints inside the margins. A
// solid fill, a bitmap and a hatch ([builder.hatchFill]) are painted; a
// gradient paints the fo:background-color the page layout keeps beside
// it.
//
// # Corpus evidence
//
//   - libreoffice/odt: odfexport/pagestyle_background_ooo33.odt, written
//     by OpenOffice.org 3.3 with fo:background-color alone, prints its
//     colour and its pictures inside the page's 2 cm margins;
//     pagestyle_background_lo64.odt, written by LibreOffice 6.4 with
//     draw:fill on its page layouts and no draw:background-size, prints
//     its colour over the whole page, its stretched bitmap and its bitmap
//     of style:repeat no-repeat inside the margins.
//   - libreoffice/odt: odfexport/pagestyle_background_lo70.odt prints a
//     19-pixel bitmap of style:repeat repeat in tiles of 14.25 points from
//     the page's top-left corner, one of style:repeat stretch and
//     draw:background-size border over the area inside the margins, and
//     one of style:repeat no-repeat at the top-left corner of that area,
//     14.25 points wide.
func (f *pageFlow) pageBackground(mp *odf.MasterPage, pp odf.Props, ps paraState) (*css.Style, bool) {
	fill := pp
	if mp != nil {
		dp := f.b.styles.Resolve(odf.ScopeStyles, odf.FamilyDrawingPage, mp.El.A(odf.NSDraw, "style-name"), odf.DrawingPageProps)
		if dp.Has("draw:fill") {
			fill = dp
		}
	}
	st := baseStyle()
	if !fill.Has("draw:fill") {
		st.BackgroundColor = ps.background
		if ps.bgImage != nil {
			f.b.backgroundImage(st, ps.bgImage)
		}
		if st.BackgroundColor.A == 0 && st.BackgroundImage == "" {
			return nil, false
		}
		return st, false
	}
	full := fill.Get("draw:background-size") != "border"
	if !fill.Has("draw:background-size") && fill.Get("draw:fill") == "bitmap" {
		r := fill.Get("style:repeat")
		full = r != "stretch" && r != "no-repeat"
	}
	switch fill.Get("draw:fill") {
	case "solid":
		if col, ok := odf.ParseColor(fill.Get("draw:fill-color")); ok {
			st.BackgroundColor = cssColor(col)
		}
	case "bitmap":
		f.b.fillImage(st, fill)
	case "gradient":
		st.BackgroundColor = ps.background
	case "hatch":
		f.b.hatchFill(st, fill, 1)
	}
	if st.BackgroundColor.A == 0 && st.BackgroundImage == "" {
		return nil, false
	}
	return st, full
}

// fillImage sets st's background to the bitmap a draw:fill bitmap names
// (ODF 1.3, Part 3, 20.143 draw:fill-image-name, 16.42.4 draw:fill-image):
// tiled at its own size, or the size draw:fill-image-width and
// draw:fill-image-height give, from the area's top-left corner under
// style:repeat repeat; stretched over the area under stretch; drawn once
// at draw:fill-image-ref-point under no-repeat.
func (b *builder) fillImage(st *css.Style, p odf.Props) {
	el := b.draws().FillImages[p.Get("draw:fill-image-name")]
	if el == nil {
		return
	}
	href := el.A(odf.NSXLink, "href")
	if href == "" {
		return
	}
	st.BackgroundImage = pictureURL(href)
	size := func(name string) css.Dimension {
		v := p.Get(name)
		if pc, ok := odf.Percent(v); ok && pc > 0 {
			return css.Dimension{Kind: css.Percent, Value: pc}
		}
		if l, ok := odf.Length(v); ok && l > 0 {
			return css.Pts(l)
		}
		return css.Dimension{Kind: css.Auto}
	}
	switch p.Get("style:repeat") {
	case "stretch":
		st.BackgroundRepeat = [2]css.Repeat{css.RepeatNoRepeat, css.RepeatNoRepeat}
		st.BackgroundSize = css.BackgroundSize{Kind: css.SizeExplicit, Width: css.Dimension{Kind: css.Percent, Value: 1}, Height: css.Dimension{Kind: css.Percent, Value: 1}}
		return
	case "no-repeat":
		st.BackgroundRepeat = [2]css.Repeat{css.RepeatNoRepeat, css.RepeatNoRepeat}
		ref := p.Get("draw:fill-image-ref-point")
		at := [2]float64{0.5, 0.5}
		if strings.Contains(ref, "left") {
			at[0] = 0
		} else if strings.Contains(ref, "right") {
			at[0] = 1
		}
		if strings.Contains(ref, "top") {
			at[1] = 0
		} else if strings.Contains(ref, "bottom") {
			at[1] = 1
		}
		st.BackgroundPosition = [2]css.Dimension{{Kind: css.Percent, Value: at[0]}, {Kind: css.Percent, Value: at[1]}}
	}
	if w, h := size("draw:fill-image-width"), size("draw:fill-image-height"); w.Kind != css.Auto || h.Kind != css.Auto {
		st.BackgroundSize = css.BackgroundSize{Kind: css.SizeExplicit, Width: w, Height: h}
	}
}

// hfElement returns the header or footer element a page shows: the
// first page's on the first page of its instance, the left one on a
// left page, else the default; nil when it is absent or not displayed.
func hfElement(def, leftEl, firstEl *odf.Element, left, first bool) *odf.Element {
	el := def
	if left && leftEl != nil {
		el = leftEl
	}
	if first && firstEl != nil {
		el = firstEl
	}
	if el == nil || el.A(odf.NSStyle, "display") == "false" {
		return nil
	}
	return el
}

// hf returns the placement of the header (top) or footer el, whose
// header-footer-properties are props, on a page whose area starts at x
// and is w wide (ODF 1.3, Part 3, 17.5): its side margins narrow it, its
// height is its content's, at least fo:min-height, or svg:height; its
// spacing is fo:margin-bottom of a header and fo:margin-top of a footer,
// which under style:dynamic-spacing (20.304) the content grows into, the
// header and its spacing then as tall as the content or the minimum;
// its borders, padding and background colour wrap its content, the
// height counting them.
//
// # Corpus evidence
//
//   - probe, odt: LibreOffice of gotenberg/gotenberg:9.10.3 sets the body
//     under a header of style:dynamic-spacing, one line of 6 or 12
//     points and a spacing of 0.2, 0.5 or 1 cm, 0.5 cm under the top
//     margin, 0.3 cm with fo:min-height 0.3 cm, and right under four
//     lines of 12 points, where without it the spacing counts below the
//     lines.
//   - libreoffice/odt odfimport/fdo53210.odt: a header of 3.5 cm with a
//     0.06 pt bottom border prints the rule at the foot of its box, 3.5
//     cm less the 0.499 cm spacing below the top margin.
func (f *pageFlow) hf(el *odf.Element, props odf.Props, x, w float64, top bool) *hfGeom {
	if el == nil {
		return nil
	}
	ps := foldPara(paraState{}, props)
	g := &hfGeom{el: el, x: x + ps.margin[css.Left], w: max(w-ps.margin[css.Left]-ps.margin[css.Right], minPageArea), footer: !top}
	if top {
		g.space = max(ps.margin[css.Bottom], 0)
	} else {
		g.space = max(ps.margin[css.Top], 0)
	}
	g.border, g.pad = foldBox(g.border, g.pad, props)
	if col, ok := odf.ParseColor(props.Get("fo:background-color")); ok {
		g.bg = cssColor(col)
	}
	minH, hasMin := odf.Length(props.Get("fo:min-height"))
	fixed, hasFixed := odf.Length(props.Get("svg:height"))
	if !hasMin && !hasFixed {
		minH = hfMinHeight
	}
	// Writer's minimum and fixed heights include the spacing: the
	// header's box is at least that tall with its spacing.
	_, down := g.edges()
	f.hfWraps = f.hfWraps[:0]
	content := f.measure(g, 0) + down
	g.wraps = len(f.hfWraps) > 0
	f.hfWraps = f.hfWraps[:0]
	g.h = max(content, minH-g.space)
	if props.Get("style:dynamic-spacing") == "true" {
		// The content grows into the spacing: the header and its
		// spacing are its content's height, at least the minimum.
		g.space = max(max(minH, content)-g.h, 0)
	}
	if hasFixed && fixed > 0 {
		g.h = max(fixed-g.space, 0)
	}
	return g
}

// hfMinHeight is the height, spacing included, of a header or footer
// whose properties state no fo:min-height nor svg:height: Writer gives it
// 0.5 cm at least.
//
// # Corpus evidence
//
//   - probe, odt: LibreOffice of gotenberg/gotenberg:9.10.3 sets the body
//     under a header of one 6-point line, its spacing 0.2 cm and no
//     height stated, 0.5 cm under the top margin, and a footer's 6-point
//     line 0.5 cm less its spacing above the bottom margin.
const hfMinHeight = 0.5 / 2.54 * 72

// maxSubLayoutPages bounds the pages a header or footer lays out on: one
// is drawn.
const maxSubLayoutPages = 2

// hfNodes builds the content of a header or footer for the page number
// of pages, after pages following it.
func (f *pageFlow) hfNodes(g *hfGeom, number, pages, after int, format string, page int, top, pageW float64) []*layout.Node {
	b := f.b
	saved, savedScope := b.hf, b.scope
	b.hf = &hfFields{number: number, count: pages, format: format, after: after, page: page, footer: g.footer, geom: g, top: top, pageW: pageW}
	b.scope = odf.ScopeStyles
	if b.pkg.Flat {
		b.scope = odf.ScopeContent
	}
	restore := b.comments.apart()
	savedBack := b.backdrop
	if g.bg.A > 0 {
		b.backdrop = g.bg
	}
	nodes := b.wrapLists(b.blocks(g.el, blockCtx{}), 0)
	b.backdrop = savedBack
	restore()
	f.hfFront = append(f.hfFront, b.hf.front...)
	f.hfWraps = append(f.hfWraps, b.hf.wraps...)
	b.hf, b.scope = saved, savedScope
	return nodes
}

// measure returns the height the header or footer g's content takes.
// Writer leaves out the room a proportional line spacing adds under the
// last line: that line's glyphs end the header or footer, the room hangs
// into the page's margin or the spacing.
//
// # Corpus evidence
//
//   - probe, odt: three-line headers and footers at 150 % and 200 %
//     spacing, 12 pt Liberation Serif, are 55.2 and 69.0 pt tall where
//     the lines take 62.1 and 82.8, the body starting and ending at that
//     height; the last paragraph's 0.5 cm below it changes nothing.
//   - libreoffice/odt layout/abi11870-2.odt: a page number at 150 % in a
//     footer of 0.998 cm keeps the footer at that height.
func (f *pageFlow) measure(g *hfGeom, pages int) float64 {
	if f.b.fonts == nil {
		return 0
	}
	nodes := f.hfNodes(g, 1, max(pages, 1), max(pages-1, 0), "1", 0, 0, g.x+g.w)
	st := baseStyle()
	st.Display = css.Block
	across, _ := g.edges()
	st.Width = css.Pts(max(g.w-across, 0))
	box := &layout.Node{Kind: layout.Element, Style: st, ID: "odt-hf-measure", Children: nodes}
	res, err := layout.Layout(f.b.ctx, wrap(box), f.b.fonts, layout.Options{
		Page: layout.PageBox{Width: g.w + 2, Height: office.MaxPageSide}, MaxPages: maxSubLayoutPages,
		Image: f.b.loadPicture, Fallback: text.FallbackLibreOffice, NoLineGap: f.b.noLineGap, CellSlackOut: true, CellLineSpacing: f.b.cellLineSpacing, CellMarginOut: f.b.cellMarginOut, PrinterMetrics: f.b.printerMetrics,
	})
	defer res.Release()
	if err != nil {
		// A header that does not lay out takes no room.
		f.b.stop(err)
		return 0
	}
	if r, ok := res.Extents["odt-hf-measure"]; ok {
		return max(r.Height-res.TrailingSlack["odt-hf-measure"], 0)
	}
	return 0
}

// wrap returns a root block holding n.
func wrap(n *layout.Node) *layout.Node {
	st := baseStyle()
	st.Display = css.Block
	return &layout.Node{Kind: layout.Element, Style: st, Children: []*layout.Node{n}}
}

// marginContent is the layout's MarginContent: the header and footer of
// the master page a page shows, its page fields resolved, as artifacts.
func (f *pageFlow) marginContent(info layout.PageInfo, pages int) []typeset.Fragment {
	f.hfComments, f.hfFront, f.frontPaint, f.hfWraps = nil, nil, nil, f.hfWraps[:0]
	if info.Index >= len(f.entries) {
		return nil
	}
	e := f.entries[info.Index]
	g := e.geom
	if g == nil {
		return nil
	}
	// Each part sits at its distance from the top or the bottom of its
	// page; a single page takes its footer from the last page's master
	// page and numbers one page.
	head, foot := g, g
	pageH := e.box.Height
	// A blank page counts when the page it precedes is printed: the
	// layout may ask for a page it then leaves out, an empty last one.
	count := pages
	after := pages - 1 - info.Index
	for i := range f.blanks {
		if i < pages {
			count++
			if i > info.Index {
				after++
			}
		}
	}
	if f.opts.SinglePage {
		head, foot, _ = f.singleParts()
		count, after = 1, 0
	}
	if info.Height > 0 {
		pageH = info.Height
	}
	numbers := f.lineNumberNodes(info.Index)
	if head.header == nil && foot.footer == nil && len(numbers) == 0 {
		return nil
	}
	root := baseStyle()
	root.Display = css.Block
	rn := &layout.Node{Kind: layout.Element, Style: root, Children: numbers}
	grown := f.grown[info.Index]
	for k, part := range []struct {
		hg     *hfGeom
		y      float64
		format string
	}{{head.header, head.top, head.format}, {foot.footer, 0, foot.format}} {
		hg := part.hg
		if hg == nil {
			continue
		}
		y := part.y
		if hg == foot.footer {
			y = pageH - (foot.box.Height - foot.bottom) - max(hg.h, grown[1])
		}
		rn.Children = append(rn.Children, partNode(hg, y, hfPartIDs[k], f.hfNodes(hg, e.number, count, after, part.format, info.Index+1, y, e.box.Width)))
	}
	opts := layout.Options{
		Page: layout.PageBox{Width: e.box.Width, Height: pageH}, MaxPages: maxSubLayoutPages,
		Image: f.b.loadPicture, Fallback: text.FallbackLibreOffice, NoLineGap: f.b.noLineGap, CellSlackOut: true, CellLineSpacing: f.b.cellLineSpacing, CellMarginOut: f.b.cellMarginOut, PrinterMetrics: f.b.printerMetrics,
	}
	front := f.hfFront
	f.hfFront = nil
	var kept map[*layout.Node]*css.Style
	if len(front) > 0 {
		kept = map[*layout.Node]*css.Style{}
		for _, n := range front {
			keepStyles(n, kept)
			setVisibility(n, css.Hidden)
		}
	}
	res, err := layout.Layout(f.b.ctx, rn, f.b.fonts, opts)
	defer res.Release()
	if err != nil || len(res.Pages) == 0 {
		// A header or footer that does not lay out prints nothing.
		f.b.stop(err)
		return nil
	}
	if f.b.chapters != nil && !f.opts.SinglePage {
		f.noteGrowth(info.Index, res, [2]*hfGeom{head.header, foot.footer})
	}
	f.hfComments = res.Pages[0].Comments
	if len(front) > 0 {
		// The same parts laid out again with their foreground drawings
		// alone visible: the boxes keep their places, and the drawings
		// paint over the body.
		setVisibility(rn, css.Hidden)
		for n, st := range kept {
			n.Style = st
		}
		fr, err := layout.Layout(f.b.ctx, rn, f.b.fonts, opts)
		defer fr.Release()
		if err != nil || len(fr.Pages) == 0 {
			f.b.stop(err)
		} else {
			f.frontPaint = artifacts(fr.Pages[0].Content)
		}
	}
	return artifacts(res.Pages[0].Content)
}

// partNode returns the box of the header or footer hg whose content is
// kids, placed on its page at y, its borders, padding and background
// drawn around kids.
func partNode(hg *hfGeom, y float64, id string, kids []*layout.Node) *layout.Node {
	st := baseStyle()
	st.Display = css.Block
	st.Position = css.Absolute
	st.Left, st.Top = css.Pts(hg.x), css.Pts(y)
	across, down := hg.edges()
	st.Width = css.Pts(max(hg.w-across, 0))
	if across > 0 || down > 0 || hg.bg.A > 0 {
		hg.boxStyle(st)
		st.Height = css.Pts(max(hg.h-down, 0))
	}
	return &layout.Node{Kind: layout.Element, Style: st, ID: id, Children: kids}
}

// hfWrap is a drawing of a header or footer that the body's text wraps
// around: its node, its style:wrap and its fo:margin, the room the text
// keeps from it, in the order of [css.Side].
type hfWrap struct {
	n    *layout.Node
	mode css.FrameWrap
	gap  [4]float64
}

// maxHFWraps bounds the drawings of one header or footer the body's
// text wraps around: 256. Anti-DoS guard, not spec-mandated: a
// letterhead holds a few, and the layout tracks a bounded count of
// exclusions a page.
const maxHFWraps = 256

// hfExclusionID is the node ID prefix of the drawings
// [pageFlow.hfExclusions] measures.
const hfExclusionID = "odt-hf-wrap-"

// hfExclusions returns the areas of the pages of geometry g that the
// body's lines keep clear of ([layout.PageBox.Exclusions]): the border
// boxes of the header's and footer's drawings that do not run through
// the text, grown by their fo:margin, each taking its style:wrap (ODF
// 1.3 Part 3, 20.393), measured as Writer measures a line against a
// frame. A drawing nested in a text box wraps that box's text alone; one
// of a table cell wraps the body. The parts are laid out once a
// geometry, for the first page: their fields do not move the drawings.
// nil when no part holds such a drawing, under UseFormerTextWrapping
// ([builder.place]) or in a vertical flow.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.10.3, a 6 by 4 cm frame
//     anchored to a header's paragraph (to it or to its character, in a
//     table cell of the header, or placed from the page), reaching 3.9
//     cm into the body, sets the body's lines beside it under parallel
//     (both sides), left, right and dynamic wraps, and below it under
//     none; its fo:margin is the room the text keeps; a footer's frame
//     reaching up into the body alike; first, left and right headers
//     each wrap their own pages; a custom shape of no automatic growth
//     wraps as a frame does; one that runs through, and a frame nested
//     in a header's text box, leave the lines whole.
//   - libreoffice/odt: odfexport/allow-overlap.odt sets its body text
//     below its header's two shapes of parallel wrap, which span the
//     page area.
func (f *pageFlow) hfExclusions(g *pageGeom) *[]layout.PageExclusion {
	if (g.header == nil || !g.header.wraps) && (g.footer == nil || !g.footer.wraps) || f.mode != css.HorizontalTB || f.b.fonts == nil {
		return nil
	}
	saved := f.hfFront
	root := baseStyle()
	root.Display = css.Block
	rn := &layout.Node{Kind: layout.Element, Style: root}
	f.hfWraps = f.hfWraps[:0]
	for k, hg := range [2]*hfGeom{g.header, g.footer} {
		if hg == nil {
			continue
		}
		y := g.top
		if hg.footer {
			y = g.bottom - hg.h
		}
		rn.Children = append(rn.Children, partNode(hg, y, hfPartIDs[k], f.hfNodes(hg, 1, 1, 0, g.format, 0, y, g.box.Width)))
	}
	wraps := f.hfWraps
	f.hfWraps, f.hfFront = nil, saved
	if len(wraps) == 0 {
		return nil
	}
	for i, w := range wraps {
		w.n.ID = hfExclusionID + strconv.Itoa(i)
	}
	res, err := layout.Layout(f.b.ctx, rn, f.b.fonts, layout.Options{
		Page: layout.PageBox{Width: g.box.Width, Height: g.box.Height}, MaxPages: maxSubLayoutPages,
		Image: f.b.loadPicture, Fallback: text.FallbackLibreOffice, NoLineGap: f.b.noLineGap, CellSlackOut: true, CellLineSpacing: f.b.cellLineSpacing, CellMarginOut: f.b.cellMarginOut, PrinterMetrics: f.b.printerMetrics,
	})
	defer res.Release()
	if err != nil {
		// A part that does not lay out wraps nothing.
		f.b.stop(err)
		return nil
	}
	var out []layout.PageExclusion
	for i, w := range wraps {
		r, ok := res.Extents[hfExclusionID+strconv.Itoa(i)]
		if !ok {
			continue
		}
		// An extent is the border box less its padding.
		var pad [4]float64
		if st := w.n.Style; st != nil {
			for s := range pad {
				pad[s] = max(st.Padding[s].Value, 0)
			}
		}
		x0 := r.X - pad[css.Left] - w.gap[css.Left]
		y0 := r.Y - pad[css.Top] - w.gap[css.Top]
		x1 := r.X + r.Width + pad[css.Right] + w.gap[css.Right]
		y1 := r.Y + r.Height + pad[css.Bottom] + w.gap[css.Bottom]
		if x1 > x0 && y1 > y0 {
			out = append(out, layout.PageExclusion{X: x0, Y: y0, Width: x1 - x0, Height: y1 - y0, Wrap: w.mode, Writer: true})
		}
	}
	if len(out) == 0 {
		return nil
	}
	return &out
}

// marginFront is the layout's MarginFront: the foreground drawings of
// the header and footer the last marginContent call laid out, for the
// same page, which Writer paints over the body's text and drawings.
//
// # Corpus evidence
//
//   - libreoffice/odt: odfexport/tdf143793_noBodyWrapping.odt anchors a
//     picture of dynamic wrap to its header's line, reaching over the
//     body; LibreOffice paints it over the body's text.
func (f *pageFlow) marginFront(layout.PageInfo) []typeset.Fragment {
	out := f.frontPaint
	f.frontPaint = nil
	return out
}

// keepStyles records in kept the style of n and of every node under it.
func keepStyles(n *layout.Node, kept map[*layout.Node]*css.Style) {
	kept[n] = n.Style
	for _, c := range n.Children {
		keepStyles(c, kept)
	}
}

// setVisibility gives n and every node under it a copy of its style of
// visibility v.
func setVisibility(n *layout.Node, v css.Visibility) {
	if n.Style != nil && n.Style.Visibility != v {
		st := *n.Style
		st.Visibility = v
		n.Style = &st
	}
	for _, c := range n.Children {
		setVisibility(c, v)
	}
}

// marginComments is the layout's MarginComments when the comments print
// in the margin: the comment marks of the header and footer the last
// marginContent call laid out, for the same page.
func (f *pageFlow) marginComments(layout.PageInfo) []typeset.CommentMark {
	out := f.hfComments
	f.hfComments = nil
	return out
}

// hfPartIDs name the header's and the footer's boxes of a page's margin
// content, whose heights [pageFlow.noteGrowth] reads.
var hfPartIDs = [2]string{"odt-hf-head", "odt-hf-foot"}

// hfSlack is how much taller than measured a header or footer may lay
// out, in points, before its page box grows: rounding of the layout, not
// a line.
const hfSlack = 0.01

// noteGrowth records in seen the heights of the header and footer parts,
// laid out for the page of 0-based index, that their chapter fields made
// taller than measured.
func (f *pageFlow) noteGrowth(index int, res *layout.Result, parts [2]*hfGeom) {
	var h [2]float64
	grew := false
	for k, g := range parts {
		r, ok := res.Extents[hfPartIDs[k]]
		if g == nil || !ok {
			continue
		}
		_, down := g.edges()
		h[k] = max(r.Height-res.TrailingSlack[hfPartIDs[k]], 0) + down
		if h[k] > g.h+hfSlack {
			grew = true
		}
	}
	if !grew {
		return
	}
	if f.seen == nil {
		f.seen = map[int][2]float64{}
	}
	f.seen[index] = h
}

// relayout reports whether the chapter fields of the pages just painted
// need page boxes other than those they were laid out on, and takes them
// for the next layout.
func (f *pageFlow) relayout() bool {
	same := len(f.seen) == len(f.grown)
	for k, v := range f.seen {
		if f.grown[k] != v {
			same = false
		}
	}
	f.grown, f.seen = f.seen, nil
	return !same
}

// artifacts strips the structure from frags: headers and footers are
// pagination artifacts (ISO 32000-1, 14.8.2.2.2).
func artifacts(frags []typeset.Fragment) []typeset.Fragment {
	for _, fr := range frags {
		switch v := fr.(type) {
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

// footnoteArea returns the style of the footnote area of a page layout
// (ODF 1.3, Part 3, 17.2): style:footnote-max-height. The separator above
// it is [footnoteRule]'s.
func (b *builder) footnoteArea(pp odf.Props) *css.Style {
	st := baseStyle()
	st.Display = css.Block
	if mh, ok := odf.Length(pp.Get("style:footnote-max-height")); ok && mh > 0 {
		st.MaxHeight = css.Pts(mh)
	}
	return st
}

// The separator Writer draws when a page layout names none
// (SwPageFootnoteInfo's defaults): a 0.5 pt black rule a quarter of the
// area wide on the left, 57 twips of room on each side.
//
// # Corpus evidence
//
//   - probe, odt: LibreOffice on the pinned image draws a page layout
//     without a style:footnote-sep so.
const (
	defaultSepWidth     = 0.25
	defaultSepThickness = 0.5
	defaultSepSpace     = 57.0 / 20
)

// sepLines maps style:line-style of style:footnote-sep (ODF 1.3, Part 3,
// 19.491) to the rule's line style: the dashed styles draw dashed, any
// other solid.
var sepLines = map[string]css.BorderStyle{
	"none": css.BorderNone, "dotted": css.Dotted, "dash": css.Dashed, "long-dash": css.Dashed,
	"dot-dash": css.Dashed, "dot-dot-dash": css.Dashed,
}

// footnoteRule returns the separator between a page's body and its
// footnotes (ODF 1.3, Part 3, 17.19, style:footnote-sep): style:width the
// rule's thickness, style:rel-width its length in the area's width,
// style:adjustment its side, style:color, style:line-style, and
// style:distance-before-sep and style:distance-after-sep the room above
// and below it; Writer's defaults where the element or an attribute is
// absent. A rule of no thickness is not drawn: its room stays. Writer
// fills the rule and strokes its outline at a hairline.
//
// # Corpus evidence
//
//   - libreoffice/odt odfexport/footnote-collect-at-end-of-section.fodt:
//     LibreOffice writes each 0.5 pt separator as a rectangle filled and
//     stroked (B*) at the page's 0.1 pt line width.
//   - libreoffice/odt layout/redline_footnotes.odt: so drawn, the page's
//     layout reads 0.997 where a filled rule alone read 0.743.
func footnoteRule(pp odf.Props) *layout.FootnoteRule {
	r := &layout.FootnoteRule{
		Width: defaultSepWidth, Thickness: defaultSepThickness, Color: css.Color{A: 1},
		Align: css.AlignLeft, Line: css.Solid, SpaceAbove: defaultSepSpace, SpaceBelow: defaultSepSpace,
		// Writer breaks a footnote too long for its call's page and
		// continues it on the next.
		Split: true,
		// Writer fills its rule and strokes it at a hairline.
		Outlined: true,
	}
	sep := pp.Child("style:footnote-sep")
	if sep == nil {
		return r
	}
	length := func(local string, dst *float64) {
		if v, ok := odf.Length(sep.A(odf.NSStyle, local)); ok && v >= 0 && v < office.MaxPageSide {
			*dst = v
		}
	}
	length("width", &r.Thickness)
	length("distance-before-sep", &r.SpaceAbove)
	length("distance-after-sep", &r.SpaceBelow)
	if v, ok := odf.Percent(sep.A(odf.NSStyle, "rel-width")); ok && v >= 0 {
		r.Width = min(v, 1)
	}
	if col, ok := odf.ParseColor(sep.A(odf.NSStyle, "color")); ok {
		r.Color = cssColor(col)
	}
	switch sep.A(odf.NSStyle, "adjustment") {
	case "center":
		r.Align = css.AlignCenter
	case "right":
		r.Align = css.AlignRight
	}
	if l, ok := sepLines[sep.A(odf.NSStyle, "line-style")]; ok {
		r.Line = l
	}
	if r.Thickness == 0 {
		r.Line = css.BorderNone
	}
	return r
}

// firstPageLeft reports a document whose first page's master page lays
// out left pages only (ODF 1.3 Part 3, 19.505 style:page-usage).
func (b *builder) firstPageLeft() bool {
	if b.pages == nil || len(b.pages.instances) == 0 || b.pages.instances[0].master == nil {
		return false
	}
	pl := b.styles.PageLayouts[b.pages.instances[0].master.PageLayout]
	return pl != nil && pl.PageUsage == "left"
}
