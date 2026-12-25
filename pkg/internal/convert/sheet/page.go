package sheet

import (
	"errors"
	"fmt"
	"math"
	"strconv"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// maxPageCells caps the cells one page lays out. Anti-DoS guard, not
// spec-mandated: an A3 page at the smallest zoom shows about 200 rows by
// 80 columns of default cells, 16,000 cells.
const maxPageCells = 1 << 17

// pageBuilder builds one page.
type pageBuilder struct {
	*builder
	g          *grid
	p          *pagePlan
	cellBudget int
	// fills, borderPaths and gridPaths are the page's vector content in
	// the coordinates of its cells, under and over the text.
	fills, borderPaths, gridPaths []typeset.Fragment
	// circles are the red ellipses around the cells marked invalid.
	circles []typeset.Fragment
	// dataW and dataH are the size of the page's cells, headings
	// included, in sheet points.
	dataW, dataH float64
	// textBottom is the lowest a cell's text box may reach on the page,
	// which runs past the bottom of its row when its text is taller.
	textBottom float64
	// hung is the lowest the texts of the region being laid out hang below
	// their rows ([pageBuilder.excelHang]), 0 when none does.
	hung float64
	// cellKeys maps each TD node to the row and column of the cell or
	// merge whose content it holds.
	cellKeys map[*layout.Node][2]int
	// styles holds the styles the page's cells share.
	styles cellStyles
	// marks are the comment marks of the page's notes, in the coordinates
	// of its cells ([pageBuilder.commentMarks]); fields its form fields
	// alike ([pageBuilder.fieldOf]).
	marks  []typeset.CommentMark
	fields []typeset.Field
}

// style returns the base style of a node.
func (b *builder) style() *css.Style {
	st := css.Initial()
	st.Display = css.Block
	st.FontFamilies = []string{defaultFamily}
	st.FontSize = defaultFontSize
	st.FontKerning = css.KerningNone
	// LibreOffice wraps Korean at its spaces alone; Excel's rules are
	// not measured.
	st.KeepHangul = !b.doc.ExcelRules
	if b.doc.ExcelRules {
		// Drawn as measured: Excel's text asks for the text presentation
		// of emoji (see [excelEmoji]).
		st.FontVariantEmoji = css.EmojiText
	}
	return st
}

// layoutRegions returns the page's regions: the repeated rows over the repeated
// columns, the repeated rows over the band, the band's rows beside the
// repeated columns, the band, after the headings.
func (b *pageBuilder) layoutRegions() []*region {
	g := b.g
	p := b.p
	x0, y0 := 0.0, 0.0
	if g.sh.Page.Headings {
		x0, y0 = g.headW, g.headH
	}
	repW, repH := 0.0, 0.0
	if p.repCols != nil {
		repW = g.spanW(p.repCols.first, p.repCols.last)
	}
	if p.repRows != nil {
		repH = g.spanH(p.repRows.first, p.repRows.last)
	}
	bandW := g.spanW(p.cols.first, p.cols.last)
	bandH := g.spanH(p.rows.first, p.rows.last)
	var out []*region
	if p.repRows != nil && p.repCols != nil {
		out = append(out, &region{rows: *p.repRows, cols: *p.repCols, x0: x0, y0: y0, w: repW, h: repH})
	}
	if p.repRows != nil {
		out = append(out, &region{rows: *p.repRows, cols: p.cols, x0: x0 + repW, y0: y0, w: bandW, h: repH})
	}
	if p.repCols != nil {
		out = append(out, &region{rows: p.rows, cols: *p.repCols, x0: x0, y0: y0 + repH, w: repW, h: bandH})
	}
	out = append(out, &region{rows: p.rows, cols: p.cols, x0: x0 + repW, y0: y0 + repH, w: bandW, h: bandH})
	b.dataW, b.dataH = x0+repW+bandW, y0+repH+bandH
	for _, rg := range out {
		rg.heads = g.sh.Page.Headings && rg.x0 == g.headW
		if g.mirrored() {
			rg.rtl = true
			rg.x0 = b.dataW - rg.x0 - rg.w
		}
	}
	return out
}

// build lays the page's cells out and returns their fragments in sheet
// points from the top-left corner of the cells, with their links.
func (b *pageBuilder) build() ([]typeset.Fragment, []typeset.Link, *typeset.StructElem, error) {
	b.cellBudget = maxPageCells
	b.cellKeys = map[*layout.Node][2]int{}
	regs := b.layoutRegions()
	root := b.style()
	root.Position = css.Relative
	root.Width = css.Pts(b.dataW)
	root.Height = css.Pts(b.dataH)
	table := &layout.Node{Kind: layout.Element, Style: root, Role: "Table", Lang: b.lang}
	for _, rg := range regs {
		table.Children = append(table.Children, b.region(rg))
	}
	if b.g.sh.Page.Headings {
		table.Children = append(table.Children, b.headings(regs)...)
	}
	if b.cellBudget <= 0 {
		b.warn(warn.LimitReached, warn.Omitted, fmt.Sprintf("a page of sheet %s holds more than %d cells; the rest are left out", quote(b.g.sh.Name), maxPageCells))
	}
	lay := func(height float64) (*layout.Result, error) {
		return layout.Layout(b.ctx, table, b.fonts, layout.Options{
			Page:        layout.PageBox{Width: max(b.dataW, 1), Height: height},
			FittedLimit: b.layoutLimit(),
			Lang:        b.lang,
			Fallback:    b.fallback(),
			MaxPages:    maxSubPages,
			Logger:      b.opts.Logger,
		})
	}
	height := b.layoutHeight()
	res, err := lay(height)
	if errors.Is(err, limits.ErrTooManyPages) && height < b.layoutLimit() {
		// Wrapped text far taller than its row runs on past the pages
		// the cells' page leaves out; its cell clips it, so a page as tall
		// as the layout takes holds it and draws nothing more.
		res, err = lay(b.layoutLimit())
	}
	if err != nil {
		return nil, nil, nil, fmt.Errorf("sheet %s: %w", quote(b.g.sh.Name), err)
	}
	b.warnings = append(b.warnings, res.Warnings...)
	// The page holds the first page the cells lay out on: the others are
	// given back.
	res.Keep(1)
	var frags []typeset.Fragment
	frags = append(frags, b.fills...)
	frags = append(frags, b.borderPaths...)
	var links []typeset.Link
	if len(res.Pages) > 0 {
		frags = append(frags, res.Pages[0].Content...)
		links = res.Pages[0].Links
	}
	if !b.untagged {
		b.tagTable(table, res.Structure, frags, links)
	}
	frags = append(frags, b.gridPaths...)
	frags = append(frags, b.circles...)
	drawn, figs, drawnLinks := b.drawings(regs)
	frags = append(frags, drawn...)
	frags = append(frags, b.traceFrags(regs)...)
	links = append(links, drawnLinks...)
	st := res.Structure
	b.marks = b.commentMarks(regs[len(regs)-1])
	if len(figs) > 0 || len(b.marks) > 0 {
		// The Figures read after the cells they lie over, the notes'
		// annotations after them.
		if st == nil {
			st = &typeset.StructElem{Role: "Document", Lang: b.lang}
		}
		st.Kids = append(st.Kids, figs...)
		for _, m := range b.marks {
			st.Kids = append(st.Kids, m.Parent)
		}
	}
	return frags, links, st, nil
}

// layoutHeight returns the height of the page the cells are laid out on:
// the data area, or more when a cell's text box runs past it. The text of
// the last row may be taller than the row, and the layout moves a line
// that crosses its page's bottom to a page of its own, which the cells'
// page leaves out; each region's box clips what runs past it, so the room
// draws nothing more. A page that needs no room is the data area, and
// so is its page-area clip. Of wrapped text only the lines Excel keeps of
// a top-aligned cell are measured. The height stops at the layout's limit
// ([pageBuilder.layoutLimit]).
func (b *pageBuilder) layoutHeight() float64 {
	h := max(b.dataH, 1)
	if b.textBottom > h+epsilon {
		h = min(math.Ceil(b.textBottom)+1, b.layoutLimit())
	}
	return h
}

// layoutLimit returns the longest side of the page the cells are laid out
// on: that of a page sized from its content for a sheet on one page.
func (b *pageBuilder) layoutLimit() float64 {
	if b.p.sp.single {
		return b.opts.FittedPageLimit()
	}
	return maxSide
}

// maxSubPages caps the pages of a layout call that lays out one page.
// Anti-DoS guard, not spec-mandated: the cells fit one page by
// construction.
const maxSubPages = 4

// region lays out one region: its fills and borders as paths, its text in
// row nodes inside a clipping box.
func (b *pageBuilder) region(rg *region) *layout.Node {
	g := b.g
	bs := newBorders()
	rows := map[int]*layout.Node{}
	var rowOrder []int
	box := b.style()
	box.Position = css.Absolute
	box.Left, box.Top = css.Pts(rg.x0), css.Pts(rg.y0)
	box.Width, box.Height = css.Pts(max(rg.w, 0.01)), css.Pts(max(rg.h, 0.01))
	box.Overflow = css.OverflowHidden
	node := &layout.Node{Kind: layout.Element, Style: box}
	b.hung = 0
	clipFills := len(b.fills)
	spans := map[int][][2]float64{}
	add := func(u *unit) {
		n, cx0, cx1 := b.textNode(rg, u)
		if n == nil || cx1 <= rg.x0+epsilon || cx0 >= rg.x0+rg.w-epsilon {
			return
		}
		b.cellKeys[n] = [2]int{u.r, u.c}
		if cx1-cx0 > u.w+epsilon {
			spans[u.r] = append(spans[u.r], [2]float64{cx0, cx1})
		}
		row, ok := rows[u.r]
		if !ok {
			st := b.style()
			st.Position = css.Absolute
			st.Left = css.Pts(0)
			st.Top = css.Pts(u.y - rg.y0)
			st.Width = css.Pts(max(rg.w, 0.01))
			st.Height = css.Pts(max(g.rowHeight(u.r), 0.01))
			row = &layout.Node{Kind: layout.Element, Style: st, Role: "TR"}
			rows[u.r] = row
			rowOrder = append(rowOrder, u.r)
		}
		row.Children = append(row.Children, n)
	}
	draft := g.sh.Page.Draft
	b.units(rg, func(u *unit) {
		if gr := u.st.Fill.Gradient; gr != nil && !draft {
			b.fills = append(b.fills, gradientPaths(u.x, u.y, u.w, u.h, gr)...)
		} else if c := u.st.Fill.Color; c.A > 0 && !draft {
			ops := rectOps(u.x, u.y, u.w, u.h)
			if b.doc.ExcelRules {
				z := g.printZoom()
				start, bleed := excelFillStart/z, excelFillBleed/z
				ops = rectOps(u.x+start, u.y+start, u.w+bleed, u.h+bleed)
			}
			if s := b.shear(u); s != 0 {
				ops = parallelogramOps(u, s)
			}
			b.fills = append(b.fills, &typeset.Path{Ops: ops, Fill: &typeset.Fill{Color: colorOf(c)}})
		}
		if !g.sh.Page.BlackAndWhite {
			// A sheet printed in black and white draws no data bar and
			// no icon ([grid.inBlack]).
			b.drawDataBar(u)
			b.drawIcon(u)
		}
		if u.cell != nil && u.cell.MarkedInvalid {
			b.circles = append(b.circles, invalidCircle(u))
		}
		if !draft {
			b.unitBorders(bs, rg, u)
		}
		if !b.g.valueHidden(u.r, u.c, u.cell) {
			add(u)
		}
	})
	// Text from cells left and right of the region that overflows into
	// it.
	for r := rg.rows.first; r <= rg.rows.last; r++ {
		if g.rowHidden(r) {
			continue
		}
		for _, side := range []int{-1, 1} {
			c := rg.cols.first - 1
			if side > 0 {
				c = rg.cols.last + 1
			}
			for i := 0; i < maxOverflowScan && c >= 0 && c < maxColumns; i, c = i+1, c+side {
				if !b.emptyAt(r, c) {
					break
				}
			}
			cell := g.cell(r, c)
			if !hasContent(cell) || c < 0 || c >= maxColumns {
				continue
			}
			if _, merged := g.merges[[2]int{r, c}]; merged {
				continue
			}
			u := &unit{r: r, c: c, lastR: r, lastC: c, cell: cell, st: g.style(r, c, cell)}
			u.x, u.y = rg.x(g, c), rg.y(g, r)
			u.w, u.h = g.colWidth(c), g.rowHeight(r)
			if u.w <= 0 {
				continue
			}
			add(u)
		}
	}
	if low := b.hung - rg.y0; low > rg.h {
		// The text that hangs below the last row shows in the grid line's
		// room, where Excel's print area ends.
		box.Height = css.Pts(min(low, rg.h+excelGridLine/g.printZoom()))
	}
	b.borderPaths = append(b.borderPaths, bs.paths(b.excelScale())...)
	// Fills and borders of a region stay in it.
	if len(b.fills) > clipFills {
		grp := &typeset.Group{
			Clip:    &typeset.Path{Ops: rectOps(rg.x0, rg.y0, rg.w, rg.h), Fill: &typeset.Fill{}},
			Opacity: 1, Transform: typeset.Identity, Content: append([]typeset.Fragment(nil), b.fills[clipFills:]...),
		}
		b.fills = append(b.fills[:clipFills], grp)
	}
	if g.sh.Page.GridLines && !draft {
		b.grid(rg, spans)
	}
	for _, r := range rowOrder {
		node.Children = append(node.Children, rows[r])
	}
	return node
}

// grid draws the grid lines of a region: every row and column edge but
// those inside a merge or crossed by overflowing text, and its frame.
// Under Excel's rules a grid line is a printer pixel wide, in the band a
// hair border takes ([excelBand]).
//
// # Corpus evidence
//
//   - litho/xlsx: the paper-grid sheets and paper_sizes print their grid
//     lines as 0.12-point rules 0.48 to 0.60 points right of and below the
//     cells' edges; grid lines print in 34 of the 632 XLSX references.
func (b *pageBuilder) grid(rg *region, spans map[int][][2]float64) {
	g := b.g
	stroke := &typeset.Stroke{Color: typeset.Black, Width: gridWidth}
	d := 0.0
	if b.doc.ExcelRules {
		stroke.Width, d = excelBand(excelPixel, g.printZoom())
	}
	add := func(x1, y1, x2, y2 float64) {
		b.gridPaths = append(b.gridPaths, &typeset.Path{Ops: lineOps(x1+d, y1+d, x2+d, y2+d), Stroke: stroke})
	}
	inMerge := func(r, c int, vertical bool) bool {
		if tl, ok := g.covered[[2]int{r, c}]; ok {
			if vertical {
				return c > tl[1]
			}
			return r > tl[0]
		}
		return false
	}
	// Horizontal lines, at the top of every row and the bottom of the
	// last.
	for r := rg.rows.first; r <= rg.rows.last+1; r++ {
		if r <= rg.rows.last && g.rowHidden(r) {
			continue
		}
		y := rg.y(g, r)
		for c := rg.cols.first; c <= rg.cols.last; c++ {
			w := g.colWidth(c)
			if w == 0 {
				continue
			}
			if r > rg.rows.last || !inMerge(r, c, false) {
				x := rg.x(g, c)
				add(x, y, x+w, y)
			}
		}
	}
	for c := rg.cols.first; c <= rg.cols.last+1; c++ {
		if c <= rg.cols.last && g.colHidden(c) {
			continue
		}
		x := rg.edge(g, c)
		y := rg.y0
		for r := rg.rows.first; r <= rg.rows.last; r++ {
			h := g.rowHeight(r)
			if h == 0 {
				continue
			}
			skip := c <= rg.cols.last && inMerge(r, c, true)
			for _, s := range spans[r] {
				if x > s[0]+epsilon && x < s[1]-epsilon {
					skip = true
				}
			}
			if !skip {
				add(x, y, x, y+h)
			}
			y += h
		}
	}
}

// excelHeadingFrame is the width of the frame Excel draws around each of
// its printed headings, in points: 8 printer pixels, a thin border's band
// ([excelBand]) right of and below each edge.
//
// # Corpus evidence
//
//   - probe, xlsx: x59a-headings-calibri and x59b-headings-verdana frame
//     their row headings from 50.40 to 51.36 points across, the left
//     margin, and from 71.16 to 72.12 where column A starts, their column
//     headings from 54.00 to 54.96 down, the top margin, and the corner
//     where the headings meet alike; the labels' baselines lie within
//     0.1 point of those of the cells beside them, their centres 0.96
//     right of their frames' middles.
const excelHeadingFrame = 8 * excelPixel

// headings draws the row numbers and column letters of a page whose
// sheet prints them: a frame per row and column in black, the label
// centred in Calc's default font (ScPrintFunc::PrintColHdr,
// PrintRowHdr), in the Normal font under Excel's rules.
func (b *pageBuilder) headings(regs []*region) []*layout.Node {
	g := b.g
	var out []*layout.Node
	stroke := &typeset.Stroke{Color: typeset.Black, Width: gridWidth}
	d := 0.0
	if b.doc.ExcelRules {
		// Excel frames its headings as thin borders ([excelHeadingFrame])
		// and centres a label a band right of and half a band below its
		// frame's edges.
		stroke.Width, d = excelBand(excelHeadingFrame, g.printZoom())
	}
	label := func(x, y, w, h float64, s string) {
		b.gridPaths = append(b.gridPaths, &typeset.Path{Ops: rectOps(x+d, y+d, w, h), Stroke: stroke})
		st := b.style()
		st.Position = css.Absolute
		st.Left, st.Top, st.Width, st.Height = css.Pts(x+2*d), css.Pts(y+d), css.Pts(max(w, 0.01)), css.Pts(max(h, 0.01))
		st.Display = css.Flex
		st.FlexDirection = css.FlexColumn
		st.JustifyContent = css.BoxCenter
		st.Overflow = css.OverflowHidden
		p := b.style()
		p.FontSize = headingFontSize
		size := float64(headingFontSize)
		if b.doc.ExcelRules {
			// Excel prints the headings in the Normal font.
			f := resolveFont(Font{}, b.doc.Default.Font)
			f.excel = true
			p.FontFamilies, p.FontSize = f.cssFamilies(true), f.size
			size = f.size
		}
		// A label's line, centred, may run past a row lower than it; the
		// layout moves a line that crosses its page's bottom off the page
		// ([pageBuilder.layoutHeight]), and the label's box clips it.
		b.textBottom = max(b.textBottom, y+d+h+size)
		p.TextAlign = css.AlignCenter
		p.WhiteSpace = css.Pre
		out = append(out, &layout.Node{Kind: layout.Element, Style: st, Children: []*layout.Node{
			{Kind: layout.Element, Style: p, Children: []*layout.Node{{Kind: layout.Text, Style: p, Text: s}}},
		}})
	}
	for _, rg := range regs {
		if rg.y0 == g.headH {
			for c := rg.cols.first; c <= rg.cols.last; c++ {
				if w := g.colWidth(c); w > 0 {
					label(rg.x(g, c), 0, w, g.headH, columnName(c))
				}
			}
		}
		if rg.heads {
			x := 0.0
			if rg.rtl {
				x = b.dataW - g.headW
			}
			for r := rg.rows.first; r <= rg.rows.last; r++ {
				if h := g.rowHeight(r); h > 0 {
					label(x, rg.y(g, r), g.headW, h, strconv.Itoa(r+1))
				}
			}
			if b.doc.ExcelRules && rg.y0 == g.headH {
				// Excel frames the corner where the headings meet.
				b.gridPaths = append(b.gridPaths, &typeset.Path{Ops: rectOps(x+d, d, g.headW, g.headH), Stroke: stroke})
			}
		}
	}
	return out
}

// columnName returns the letters of column c: A to Z, AA and so on.
func columnName(c int) string {
	var b []byte
	c++
	for c > 0 {
		c--
		b = append([]byte{byte('A' + c%26)}, b...)
		c /= 26
	}
	return string(b)
}

// The detective's circle around a cell marked invalid, in points: grown
// 0.25 cm left and right and 0.07 cm up and down from the cell, stroked
// red 0.55 mm wide (ScDetectiveFunc::DrawCircle).
const (
	circleGrowX = 0.25 / 2.54 * 72
	circleGrowY = 0.07 / 2.54 * 72
	circleWidth = 0.055 / 2.54 * 72
)

// invalidCircle returns the red ellipse Calc's detective draws around the
// cell or merge of u, its value refused by its validity rule.
//
// # Corpus evidence
//
//   - libreoffice/ods: sc/deleteCirclesInRowAndCol.ods prints a 1.559-point red
//     ellipse 78.18 by 16.78 points around each 64 by 12.78 point cell
//     marked invalid.
func invalidCircle(u *unit) typeset.Fragment {
	x0, y0 := u.x-circleGrowX, u.y-circleGrowY
	rx, ry := float64(u.w/2)+circleGrowX, float64(u.h/2)+circleGrowY
	ops := ellipse(x0+rx, y0+ry, rx, ry)
	return &typeset.Path{Ops: ops, Stroke: &typeset.Stroke{Color: typeset.Color{R: 1, A: 1}, Width: circleWidth, Join: typeset.RoundJoin}}
}
