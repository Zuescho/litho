package docx

import (
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// maxGridColumns caps the grid columns of a table. Anti-DoS guard, not
// spec-mandated: Word allows 63 columns.
const maxGridColumns = 1000

// defaultCellMargin is the left and right cell margin of a table that sets
// none, 108 twips (Word's Normal Table style, ECMA-376 Part 1, 17.4.42).
const defaultCellMargin = 5.4

// unstyledCellMargin is the left and right cell margin of a table that
// sets none in a document whose styles define no default table style, a
// document without a styles part among them, which has no Normal Table
// style to give it one: half a point, as Word prints it.
//
// # Corpus evidence
//
//   - probe, docx: a styles part holding docDefaults and Normal alone and
//     a table of two 90-point columns stating no cell margins: Word prints
//     the cells' text 0.53 and 0.58 points right of their edges.
//   - libreoffice/docx ooxmlimport/tdf108714.docx and poi/docx
//     document/Bug66263-table.docx, without a styles part: Word prints a
//     table's first cell text 0.5 points right of the margin the body's
//     text starts at, not 5.4 points in; the second cell's text of the
//     latter, a table sized by its content, starts a point after the
//     first cell's text ends.
const unstyledCellMargin = 0.5

// widthSpec is a table measure (17.18.87 ST_TblWidth): points for dxa, a
// fraction for pct, or auto.
type widthSpec struct {
	kind string
	v    float64
}

// parseWidth reads a tblW, tcW or similar element.
func parseWidth(e *ooxml.Element) *widthSpec {
	if e == nil {
		return nil
	}
	typ := attrOr(e, "type")
	val := attrOr(e, "w")
	switch {
	case typ == "pct" || strings.HasSuffix(val, "%"):
		if before, ok := strings.CutSuffix(val, "%"); ok {
			v, err := strconv.ParseFloat(before, 64)
			if err != nil {
				return nil
			}
			return &widthSpec{kind: "pct", v: max(0, min(10, v/100))}
		}
		v, ok := ooxml.Int(val)
		if !ok {
			return nil
		}
		// Fiftieths of a percent.
		return &widthSpec{kind: "pct", v: max(0, min(10, float64(v)/5000))}
	case typ == "dxa" || typ == "":
		v, ok := ooxml.Twips(val)
		if !ok {
			return nil
		}
		return &widthSpec{kind: "dxa", v: max(0, v)}
	case typ == "nil":
		return &widthSpec{kind: "dxa"}
	}
	return &widthSpec{kind: "auto"}
}

// tableLook is a w:tblLook (17.4.56): which conditional formats apply.
type tableLook struct {
	firstRow, lastRow, firstCol, lastCol, noHBand, noVBand bool
}

// tableProps are the table properties the converter reads (17.4.60).
type tableProps struct {
	style       string
	width       *widthSpec
	jc          *string
	ind         *float64
	borders     map[string]*borderSpec
	shading     *css.Color
	layoutFixed *bool
	cellMar     map[string]float64
	cellSpacing *float64
	look        *tableLook
	bidi        *bool
	floating    *ooxml.Element
	rowBand     *int
	colBand     *int
}

// merge returns t with the properties o sets laid over it.
func (t tableProps) merge(o *tableProps) tableProps {
	if o == nil {
		return t
	}
	if o.style != "" {
		t.style = o.style
	}
	if o.width != nil {
		t.width = o.width
	}
	if o.jc != nil {
		t.jc = o.jc
	}
	if o.ind != nil {
		t.ind = o.ind
	}
	t.borders = mergeBorders(t.borders, o.borders)
	if o.shading != nil {
		t.shading = o.shading
	}
	if o.layoutFixed != nil {
		t.layoutFixed = o.layoutFixed
	}
	if len(o.cellMar) > 0 {
		m := map[string]float64{}
		maps.Copy(m, t.cellMar)
		maps.Copy(m, o.cellMar)
		t.cellMar = m
	}
	if o.cellSpacing != nil {
		t.cellSpacing = o.cellSpacing
	}
	if o.look != nil {
		t.look = o.look
	}
	if o.bidi != nil {
		t.bidi = o.bidi
	}
	if o.floating != nil {
		t.floating = o.floating
	}
	if o.rowBand != nil {
		t.rowBand = o.rowBand
	}
	if o.colBand != nil {
		t.colBand = o.colBand
	}
	return t
}

// mergeBorders returns a with the borders of b laid over it.
func mergeBorders(a, b map[string]*borderSpec) map[string]*borderSpec {
	if len(b) == 0 {
		return a
	}
	m := make(map[string]*borderSpec, len(a)+len(b))
	maps.Copy(m, a)
	maps.Copy(m, b)
	return m
}

// parseBorders reads a tblBorders or tcBorders element, start and end
// read as left and right, each border as wide as Word draws it.
func (d *document) parseBorders(e *ooxml.Element) map[string]*borderSpec {
	m := map[string]*borderSpec{}
	for _, b := range e.Kids() {
		name := b.Local
		switch name {
		case "start":
			name = "left"
		case "end":
			name = "right"
		}
		bs := d.parseBorder(b)
		if v, ok := ooxml.Int(attrOr(b, "sz")); ok && bs.Width > 0 {
			if w := tableBorderWidth(attrOr(b, "val"), float64(float64(max(2, min(96, v)))/8)); w > 0 {
				bs.Width = w
			}
		}
		m[name] = bs
	}
	return m
}

// tableBorderWidth returns the width Word draws a table border of style
// val and sz w points at, 0 where the border is as wide as w or a double
// line's three widths: ST_Border (ECMA-376 Part 1, 17.18.2) leaves the
// drawn width of the compound lines to the application.
//
// # Corpus evidence
//
//   - libreoffice/docx ooxmlexport/all_gaps_word.docx: Word draws a
//     small-gap thick and thin border a 0.75 pt line and a 0.75 pt gap
//     beside the thick line of sz (1.5 to 6 pt); a medium-gap one a gap
//     and a thin line of half the sz each, in quarter points (0.5 to
//     6 pt); a large-gap one a 1.5 pt line, a 0.75 pt line and a gap as
//     wide as the sz (0.5 to 6 pt); a 3D border the sz between two lines
//     of 0.75 pt below 3 pt and of 1.5 pt from 3 pt (1.5 to 6 pt).
//   - litho/docx tables-borders: at sz 12 (1.5 pt) Word draws a triple
//     border 7.5 pt wide (three 1.5 pt lines, two 1.5 pt gaps) and at sz
//     6 a wave border 3 pt wide; its rows grow by those widths.
func tableBorderWidth(val string, w float64) float64 {
	switch val {
	case "triple":
		return 5 * w
	case "thinThickSmallGap", "thickThinSmallGap":
		return w + 1.5
	case "thinThickMediumGap", "thickThinMediumGap":
		return w + float64(2*math.Floor(w/2*4)/4)
	case "thinThickLargeGap", "thickThinLargeGap":
		return w + 2.25
	case "threeDEmboss", "threeDEngrave":
		if w < 3 {
			return w + 1.5
		}
		return w + 3
	case "wave":
		return 4 * w
	}
	return 0
}

// fixedTextRoom is the least room a column of a fixed-layout table keeps
// for its text between its cell margins ([fixedFloor]).
const fixedTextRoom = 1.05

// fixedFloor widens each column of grid, a fixed-layout table's
// (17.4.53 tblLayout), that holds a cell of its own in rows and is
// narrower than the cell margins of its sides, margins, to those margins
// and [fixedTextRoom], as Word prints it: its text then breaks between its
// letters. A column only spanning cells cover keeps its width.
//
// # Corpus evidence
//
//   - probe, docx: a fixed table of columns of 1, 200 and 2400 twips and
//     cell margins of 5.4 points prints its first two columns 11.88 and
//     11.82 points wide, one letter a line, the third at its width.
//   - libreoffice/docx layout/tdf134685.docx: fixed tables whose grid
//     holds columns of 20, 28 and 133 twips under spanning cells print
//     at their grid.
func fixedFloor(grid []float64, rows [][]*cellRef, margins float64) []bool {
	widened := make([]bool, len(grid))
	for _, r := range rows {
		for _, c := range r {
			if c.span == 1 && c.col < len(grid) && grid[c.col] < margins+fixedTextRoom {
				grid[c.col], widened[c.col] = margins+fixedTextRoom, true
			}
		}
	}
	return widened
}

// parseMargins reads a tblCellMar or tcMar element into points by side
// name.
func parseMargins(e *ooxml.Element) map[string]float64 {
	m := map[string]float64{}
	for _, c := range e.Kids() {
		name := c.Local
		switch name {
		case "start":
			name = "left"
		case "end":
			name = "right"
		}
		if ws := parseWidth(c); ws != nil && ws.kind == "dxa" {
			m[name] = ws.v
		}
	}
	return m
}

// parseTableProps reads a w:tblPr.
//
// # Corpus evidence
//
//   - poi/docx document/table-indent.docx: Word prints a table of tblInd
//     1234 of type nil at the margin, as one of no indent.
func (d *document) parseTableProps(e *ooxml.Element) *tableProps {
	t := &tableProps{}
	for _, c := range e.Kids() {
		if c.Space != w {
			continue
		}
		val := attrOr(c, "val")
		switch c.Local {
		case "tblStyle":
			t.style = val
			// The schema puts tblStyle first (17.4.60 tblPr): Word drops
			// a tblpPr written before it and lays the table out in the
			// flow, its style kept.
			t.floating = nil
		case "tblW":
			t.width = parseWidth(c)
		case "jc":
			t.jc = new(val)
		case "tblInd":
			// A nil width is none (17.18.87 ST_TblWidth nil), whatever its
			// w says. A dxa indent may be negative.
			if ws := parseWidth(c); ws != nil && ws.kind == "dxa" && attrOr(c, "type") != "nil" {
				v, _ := ooxml.Twips(attrOr(c, "w"))
				t.ind = new(v)
			}
		case "tblBorders":
			t.borders = d.parseBorders(c)
		case "shd":
			if col, ok := d.shadingColor(c); ok {
				t.shading = &col
			}
		case "tblLayout":
			t.layoutFixed = new(attrOr(c, "type") == "fixed")
		case "tblCellMar":
			t.cellMar = parseMargins(c)
		case "tblCellSpacing":
			if ws := parseWidth(c); ws != nil && ws.kind == "dxa" {
				t.cellSpacing = new(ws.v)
			}
		case "tblLook":
			t.look = parseLook(c)
		case "bidiVisual":
			t.bidi = new(ooxml.Toggle(c))
		case "tblpPr":
			t.floating = c
		case "tblStyleRowBandSize":
			if v, ok := ooxml.Int(val); ok && v > 0 {
				t.rowBand = new(v)
			}
		case "tblStyleColBandSize":
			if v, ok := ooxml.Int(val); ok && v > 0 {
				t.colBand = new(v)
			}
		}
	}
	return t
}

// parseLook reads a w:tblLook (17.4.56): from its attributes, or from its
// hexadecimal val only where it carries none of them, as Word reads it
// (MS-OI29500, note c on 17.4.55).
func parseLook(c *ooxml.Element) *tableLook {
	l := &tableLook{}
	fields := []struct {
		name string
		dst  *bool
	}{{"firstRow", &l.firstRow}, {"lastRow", &l.lastRow}, {"firstColumn", &l.firstCol}, {"lastColumn", &l.lastCol}, {"noHBand", &l.noHBand}, {"noVBand", &l.noVBand}}
	named := false
	for _, f := range fields {
		if v, ok := c.Attr(f.name); ok {
			*f.dst = ooxml.OnOff(v, true)
			named = true
		}
	}
	if named {
		return l
	}
	if v, err := strconv.ParseUint(attrOr(c, "val"), 16, 16); err == nil {
		*l = lookBits(v)
	}
	return l
}

// lookBits returns the options of a tblLook bitmask (ISO/IEC 29500-4,
// 14.4.12).
func lookBits(v uint64) tableLook {
	return tableLook{
		firstRow: v&0x20 != 0, lastRow: v&0x40 != 0,
		firstCol: v&0x80 != 0, lastCol: v&0x100 != 0,
		noHBand: v&0x200 != 0, noVBand: v&0x400 != 0,
	}
}

// wordLook is the tblLook of a table that states none: Word reads it as
// 0x04A0, a header row, a first column and banded rows (MS-OI29500, note
// a on 17.4.55), where the clause says 0x0000.
var wordLook = lookBits(0x04A0)

// cellProps are the cell properties the converter reads (17.4.70).
type cellProps struct {
	width   *widthSpec
	span    int
	vMerge  *string
	borders map[string]*borderSpec
	shading *css.Color
	// pattern is the URL of the tile of a pattern shading, "" for a
	// shading of one colour ([document.shadePattern]).
	pattern  string
	margins  map[string]float64
	vAlign   *string
	noWrap   *bool
	textDir  string
	hideMark bool
}

// merge returns c with the properties o sets laid over it.
func (c cellProps) merge(o *cellProps) cellProps {
	if o == nil {
		return c
	}
	if o.width != nil {
		c.width = o.width
	}
	if o.span > 0 {
		c.span = o.span
	}
	if o.vMerge != nil {
		c.vMerge = o.vMerge
	}
	c.borders = mergeBorders(c.borders, o.borders)
	if o.shading != nil {
		c.shading, c.pattern = o.shading, o.pattern
	}
	if len(o.margins) > 0 {
		m := map[string]float64{}
		maps.Copy(m, c.margins)
		maps.Copy(m, o.margins)
		c.margins = m
	}
	if o.vAlign != nil {
		c.vAlign = o.vAlign
	}
	if o.noWrap != nil {
		c.noWrap = o.noWrap
	}
	if o.textDir != "" {
		c.textDir = o.textDir
	}
	return c
}

// parseCellProps reads a w:tcPr.
func (d *document) parseCellProps(e *ooxml.Element) *cellProps {
	c := &cellProps{}
	for _, x := range e.Kids() {
		if x.Space != w {
			continue
		}
		val, hasVal := x.Attr("val")
		switch x.Local {
		case "tcW":
			c.width = parseWidth(x)
		case "gridSpan":
			if v, ok := ooxml.Int(val); ok && v > 0 {
				c.span = min(v, maxGridColumns)
			}
		case "vMerge":
			if !hasVal {
				val = "continue"
			}
			c.vMerge = new(val)
		case "tcBorders":
			c.borders = d.parseBorders(x)
		case "shd":
			col, ok := d.shadingColor(x)
			if p := d.shadePattern(x); p != "" {
				// A pattern paints its tile whatever its colours: auto
				// ones are black on white.
				c.pattern = p
				if !ok {
					col, ok = css.Color{R: 1, G: 1, B: 1, A: 1}, true
				}
			}
			if ok {
				c.shading = &col
			}
		case "tcMar":
			c.margins = parseMargins(x)
		case "vAlign":
			c.vAlign = new(val)
		case "noWrap":
			c.noWrap = new(ooxml.Toggle(x))
		case "textDirection":
			c.textDir = val
		case "hideMark":
			c.hideMark = ooxml.Toggle(x)
		}
	}
	return c
}

// rowProps are the row properties the converter reads (17.4.82).
type rowProps struct {
	// borders are the row's table borders, its tblPrEx tblBorders.
	borders    map[string]*borderSpec
	height     *float64
	hRule      string
	cantSplit  *bool
	header     *bool
	gridBefore int
	gridAfter  int
}

// parseRowProps reads a w:trPr.
func parseRowProps(e *ooxml.Element) *rowProps {
	r := &rowProps{}
	for _, x := range e.Kids() {
		if x.Space != w {
			continue
		}
		val := attrOr(x, "val")
		switch x.Local {
		case "trHeight":
			if v, ok := ooxml.Twips(val); ok && v > 0 {
				r.height = new(v)
			}
			r.hRule = attrOr(x, "hRule")
		case "cantSplit":
			r.cantSplit = new(ooxml.Toggle(x))
		case "tblHeader":
			r.header = new(ooxml.Toggle(x))
		case "gridBefore":
			if v, ok := ooxml.Int(val); ok && v > 0 {
				r.gridBefore = min(v, maxGridColumns)
			}
		case "gridAfter":
			if v, ok := ooxml.Int(val); ok && v > 0 {
				r.gridAfter = min(v, maxGridColumns)
			}
		}
	}
	return r
}

// cellRef is a cell placed on the grid while a table is built.
type cellRef struct {
	node  *layout.Node
	col   int
	span  int
	props cellProps
	xml   *ooxml.Element
}

// tableRows returns the w:tr of a table, through the content controls and
// custom XML that may wrap them.
func tableRows(t *ooxml.Element, depth int) []*ooxml.Element {
	var out []*ooxml.Element
	for _, c := range t.Kids() {
		switch {
		case c.Is(w, "tr"):
			out = append(out, c)
		case depth < maxNesting && (c.Is(w, "sdt") || c.Is(w, "customXml") || c.Is(w, "sdtContent")):
			out = append(out, tableRows(c, depth+1)...)
		}
	}
	return out
}

// rowCells returns the w:tc of a row, through the wrappers.
func rowCells(r *ooxml.Element, depth int) []*ooxml.Element {
	var out []*ooxml.Element
	for _, c := range r.Kids() {
		switch {
		case c.Is(w, "tc"):
			out = append(out, c)
		case depth < maxNesting && (c.Is(w, "sdt") || c.Is(w, "customXml") || c.Is(w, "sdtContent")):
			out = append(out, rowCells(c, depth+1)...)
		}
	}
	return out
}

// table builds a w:tbl (17.4.38) in the CSS table model: a table box of
// fixed layout over its grid columns, collapsed borders, a header row
// group of its leading tblHeader rows unless it lies in a table cell,
// cells spanning the grid columns of their gridSpan and the rows of their
// vertical merge, the table style's conditional formatting applied per
// cell (17.7.6).
//
// # Corpus evidence
//
//   - probe, docx: n03-docx-nested-header-repeat: Word repeats no
//     tblHeader row of a nested table where it breaks, inside a row of 60
//     lines (H1) or between one-line rows (H2); in an outer table with a
//     tblHeader row of its own, page 6 starts with the outer heading alone
//     (H3).
func (d *document) table(s *story, t *ooxml.Element, depth int) *layout.Node {
	if depth > maxNesting {
		d.warn(warn.LimitReached, warn.Omitted, "a table nested too deep is left out")
		return nil
	}
	direct := d.parseTableProps(t.Child(w, "tblPr"))
	chain := d.styles.tableStyle(direct.style)
	var tp tableProps
	var styleCell cellProps
	var stylePara paraProps
	var styleRun runProps
	conds := map[string]*condFormat{}
	for _, st := range chain {
		tp = tp.merge(st.tbl)
		styleCell = styleCell.merge(st.tc)
		stylePara = stylePara.merge(st.ppr)
		styleRun = styleRun.merge(st.rpr)
		maps.Copy(conds, st.cond)
	}
	styleShading := tp.shading
	tp = tp.merge(direct)
	tp.shading = cellsShading(&tp, direct, styleShading)
	look := wordLook
	if direct.look != nil {
		look = *direct.look
	}
	var grid []float64
	for _, g := range t.Child(w, "tblGrid").Kids() {
		if g.Is(w, "gridCol") && len(grid) < maxGridColumns {
			v, _ := ooxml.Twips(attrOr(g, "w"))
			grid = append(grid, max(0, v))
		}
	}
	stated := len(grid)
	rows := tableRows(t, depth)
	// Place every cell on the grid, extending the grid for rows wider than
	// it.
	type rowRef struct {
		props *rowProps
		cells []*cellRef
	}
	placed := make([]rowRef, 0, len(rows))
	for _, r := range rows {
		rp := parseRowProps(r.Child(w, "trPr"))
		if ex := r.Child(w, "tblPrEx").Child(w, "tblBorders"); ex != nil {
			rp.borders = d.parseBorders(ex)
		}
		col := rp.gridBefore
		var cells []*cellRef
		for _, tc := range rowCells(r, depth) {
			cp := d.parseCellProps(tc.Child(w, "tcPr"))
			span := max(cp.span, 1)
			cells = append(cells, &cellRef{col: col, span: span, props: *cp, xml: tc})
			col += span
		}
		for len(grid) < col+rp.gridAfter && len(grid) < maxGridColumns {
			grid = append(grid, 0)
		}
		placed = append(placed, rowRef{props: rp, cells: cells})
	}
	ncols := len(grid)
	if ncols == 0 || len(placed) == 0 {
		return nil
	}
	cells := make([][]*cellRef, len(placed))
	for i, r := range placed {
		cells[i] = r.cells
	}
	if ncols > stated {
		gridFromCells(grid, cells)
	}
	// Columns without a width share what the table's width leaves.
	total := 0.0
	zero := 0
	for _, g := range grid {
		total += g
		if g == 0 {
			zero++
		}
	}
	if zero > 0 {
		fill := 36.0
		if tp.width != nil && tp.width.kind == "dxa" && tp.width.v > total {
			fill = (tp.width.v - total) / float64(zero)
		}
		for i := range grid {
			if grid[i] == 0 {
				grid[i] = fill
			}
		}
	}
	tableSt := d.blockStyle()
	tableSt.Display = css.Table
	tableSt.BorderCollapse = css.CollapseBorders
	// In the collapsing border model the table's decoration break
	// decides for every cell's: Writer closes a split row's borders.
	tableSt.BoxDecorationBreak = css.DecorationCloneAll
	tableSt.TableLayout = css.TableFixed
	tableSt.LineHeight = css.Dimension{Kind: css.Normal}
	spaced := tp.cellSpacing != nil && *tp.cellSpacing > 0
	if spaced {
		d.spaceCells(tableSt, *tp.cellSpacing, tp.borders)
	}
	side := defaultCellMargin
	if d.styles.absent || d.styles.defaultTable == "" {
		side = unstyledCellMargin
	}
	cellMar := map[string]float64{"left": side, "right": side, "top": 0, "bottom": 0}
	maps.Copy(cellMar, tp.cellMar)
	var widened []bool
	if boolOf(tp.layoutFixed) {
		widened = fixedFloor(grid, cells, cellMar["left"]+cellMar["right"])
	}
	width := 0.0
	for _, g := range grid {
		width += g
	}
	tableSt.Width = css.Pts(width)
	if tp.width != nil && tp.width.kind == "pct" && tp.width.v > 0 {
		tableSt.Width = css.Dimension{Kind: css.Percent, Value: tp.width.v}
	}
	sized := contentSized(&tp, cells)
	fitted := !sized && !d.inFixed && fitsText(&tp, cells, d.settings.compat, d.inCell > 0)
	if fitted {
		tableSt.TableLayout = css.TableAuto
		tableSt.Width = css.Dimension{Kind: css.Auto}
	}
	if sized {
		tableSt.TableLayout = css.TableAuto
		tableSt.Width = css.Dimension{Kind: css.Auto}
		if tp.width != nil && tp.width.kind == "dxa" && tp.width.v > 0 {
			tableSt.Width = css.Pts(tp.width.v)
		}
	}
	indent := 0.0
	if tp.ind != nil {
		indent = *tp.ind
	}
	firstLeft := cellMar["left"]
	leftBorder := tp.borders["left"]
	if cells := placed[0].cells; len(cells) > 0 {
		if m, ok := cells[0].props.margins["left"]; ok {
			firstLeft = m
		}
		if b, ok := cells[0].props.borders["left"]; ok {
			leftBorder = b
		}
	}
	// outdent is how far left of the first cell's text Word sets the
	// outer side of the table's left border before Word 2013: the edge
	// the border is centred on sits the cell's left margin out, or half
	// the border when that is wider.
	outdent := firstLeft
	if leftBorder != nil && leftBorder.Width > 0 {
		half := float64(leftBorder.Width / 2)
		outdent = max(firstLeft, half) + half
	}
	if d.settings.compat < 15 && tp.ind != nil && d.inCell == 0 {
		// Before Word 2013 an indent places the first cell's text, so the
		// table's edge sits its left margin further out, as LibreOffice
		// lays such documents out (MS-DOCX, 2.3.4); a table without an
		// indent keeps its edge at the margin. Word places a nested
		// table's edge at its indent from the cell's text whatever the
		// mode (see [tableIndent]).
		indent -= outdent
		if fitted {
			// The room such a table fits extends past the right margin by
			// the last cell's right margin, as the text of the first cell
			// starts at the left one.
			tableSt.Margin[css.Right] = css.Pts(-cellMar["right"])
		}
	}
	tableSt.Margin[css.Left] = css.Pts(indent)
	// Only the table's own alignment (17.4.28) places it: Word prints a
	// table whose row carries the legacy row alignment (17.4.27) where
	// the table's properties put it.
	if jc := tp.jc; jc != nil {
		switch *jc {
		case "center":
			tableSt.Margin[css.Left], tableSt.Margin[css.Right] = css.Dimension{Kind: css.Auto}, css.Dimension{Kind: css.Auto}
		case "right", "end":
			tableSt.Margin[css.Left] = css.Dimension{Kind: css.Auto}
		}
	}
	if boolOf(tp.bidi) {
		tableSt.Direction = css.RTL
	}
	// A floating table in a section of several columns stays a float of
	// its column. One no paragraph follows floats too: Word places it as
	// one the paragraph after it anchors.
	floating := tp.floating != nil
	if floating {
		d.inFloating++
		defer func() { d.inFloating-- }()
	}
	anchored := floating && d.pageAnchors() && !d.columned
	banded := floating && !anchored && d.inMargin && d.nested == 0 && bandTable(tp.floating)
	if floating && !anchored && !banded {
		d.floatTable(tableSt, tp.floating)
	}
	tbl := &layout.Node{Kind: layout.Element, Style: tableSt, Role: "Table"}
	shift := 0.0
	if d.settings.compat < 15 {
		shift = outdent
	}
	switch {
	case anchored:
		d.anchorTable(tbl, tp.floating, shift)
	case banded:
		d.placeBandTable(tbl, tp.floating, shift, width)
	}
	shares := gridShares(grid, *tableSt, d.settings.compat)
	for i, g := range grid {
		cs := d.blockOf()
		cs.Display = css.TableColumn
		switch {
		case shares != nil:
			cs.Width = css.Dimension{Kind: css.Percent, Value: shares[i]}
		case !sized:
			cs.Width = css.Pts(g)
		}
		tbl.Children = append(tbl.Children, &layout.Node{Kind: layout.Element, Style: d.share(&cs)})
	}
	// Word bands no rows or columns where no band size is stated: it
	// reads an absent tblStyleRowBandSize or tblStyleColBandSize as 0 and
	// bands nothing at 0 (MS-OI29500, notes on 17.7.6.5 and 17.7.6.7).
	rowBand, colBand := 0, 0
	if tp.rowBand != nil {
		rowBand = *tp.rowBand
	}
	if tp.colBand != nil {
		colBand = *tp.colBand
	}
	// open maps a grid column to the cell a vertical merge continues.
	open := make([]*cellRef, ncols)
	var header, body []*layout.Node
	inHeader := true
	nrows := len(placed)
	keepsNext := false
	for ri, row := range placed {
		rv := d.blockOf()
		rst := &rv
		rst.Display = css.TableRow
		// A height without a rule is a minimum, as Word and LibreOffice
		// read it; an exact one fixes the row's height.
		if row.props.height != nil && row.props.hRule != "auto" {
			rst.Height = css.Pts(*row.props.height)
			setExactHeight(rst, row.props.hRule == "exact")
		}
		if boolOf(row.props.cantSplit) {
			rst.BreakInside = css.InsideAvoid
		}
		isHeader := inHeader && boolOf(row.props.header)
		if !isHeader {
			inHeader = false
		}
		rn := &layout.Node{Kind: layout.Element, Style: d.share(rst), Role: "TR"}
		if b := min(row.props.gridBefore, ncols); b > 0 {
			rn.Children = append(rn.Children, d.skippedCells(b))
		}
		rowTypes := rowCondTypes(look, rowBand, colBand, ri, nrows, row.cells, ncols)
		for ci, c := range row.cells {
			if c.col >= ncols {
				break
			}
			span := min(c.span, ncols-c.col)
			if c.props.vMerge != nil && *c.props.vMerge != "restart" {
				if prev := open[c.col]; prev != nil && prev.node != nil {
					prev.node.RowSpan = max(prev.node.RowSpan, 1) + 1
					continue
				}
			}
			regions := condRegions(look, rowBand, colBand, condPlace{ri, nrows, c.col, span, ncols})
			cp := styleCell
			cc := &cond{ppr: stylePara, rpr: styleRun}
			tblBorders := tp.borders
			shading := tp.shading
			for _, r := range regions {
				cf := conds[r.typ]
				if cf == nil {
					continue
				}
				if cf.tc != nil {
					own := *cf.tc
					own.borders = regionBorders(cf.tc.borders, r)
					own.vAlign, own.margins, own.noWrap = nil, nil, nil
					cp = cp.merge(&own)
				}
				cc.ppr = cc.ppr.merge(cf.ppr)
				cc.rpr = cc.rpr.merge(cf.rpr)
				if cf.tbl != nil {
					tblBorders = mergeBorders(tblBorders, cf.tbl.borders)
					if cf.tbl.shading != nil {
						shading = cf.tbl.shading
					}
				}
			}
			// A row's table property exceptions override the table's
			// borders for its cells (ECMA-376 Part 1, 17.4.61 tblPrEx).
			tblBorders = mergeBorders(tblBorders, row.props.borders)
			for _, typ := range rowTypes {
				if cf := conds[typ]; cf != nil && cf.tc != nil {
					cp = cp.merge(&cellProps{vAlign: cf.tc.vAlign, margins: cf.tc.margins, noWrap: cf.tc.noWrap})
				}
			}
			cp = cp.merge(&c.props)
			first, last := ri == 0, ri == nrows-1
			cv := d.cellOf(cp, cellMar, tblBorders, shading, cellPlace{first, last, c.col == 0, c.col+span >= ncols, spaced})
			cst := &cv
			if ci == 0 && row.props.gridBefore > 0 {
				cst.Border[css.Left] = css.Border{}
			}
			d.nested++
			d.inCell++
			cellPad, inFixed := d.cellPad, d.inFixed
			if p := cst.Padding[css.Left]; p.Kind == css.Points {
				d.cellPad = p.Value
			}
			d.inFixed = boolOf(tp.layoutFixed)
			under := d.under
			if cst.BackgroundColor.A > 0 {
				bg := cst.BackgroundColor
				d.under = &bg
			}
			narrow := d.narrow
			d.narrow = c.col < len(widened) && slices.Contains(widened[c.col:min(c.col+span, len(widened))], true)
			pitch := d.linePitch
			if cellOffGrid(cp.textDir) {
				d.linePitch = 0
			}
			bs := d.blocks(s, cc, c.xml, depth+1)
			d.linePitch = pitch
			if last && !floating && len(bs) > 0 && keptWithNext(bs[0]) {
				keepsNext = true
			}
			d.narrow = narrow
			d.under = under
			if n := len(bs); n >= 2 && endsWithTableMark(c.xml) && bs[n-2].node.Role == "Table" && bs[n-1].node.Role == "P" && bs[n-1].node.ID == "" {
				bs = bs[:n-1]
			}
			kids := d.finish(bs, true)
			if c.props.hideMark && markOnly(c.xml) {
				kids = nil
			}
			d.cellPad, d.inFixed = cellPad, inFixed
			d.inCell--
			d.nested--
			role := "TD"
			if isHeader {
				role = "TH"
			}
			if clipsCell(&tp, kids) {
				cst.Overflow = css.OverflowHidden
			}
			cn := &layout.Node{Kind: layout.Element, Style: d.share(cst), Role: role, Children: kids}
			if isHeader {
				// A tblHeader row repeats atop every page as the table's
				// heading (ECMA-376 Part 1, 17.4.49): its cells head
				// their columns (ISO 32000-1, 14.8.5.7, Table 349;
				// ISO 14289-1, 7.5).
				cn.Scope = typeset.ScopeColumn
			}
			if span > 1 {
				cn.ColSpan = span
			}
			c.node = cn
			for k := c.col; k < c.col+span; k++ {
				open[k] = nil
			}
			if c.props.vMerge != nil && *c.props.vMerge == "restart" {
				open[c.col] = c
			}
			rn.Children = append(rn.Children, cn)
		}
		// The margins count before alignRowTops grows a cell's top padding
		// for its row's borders.
		if row.props.height != nil && row.props.hRule != "auto" && row.props.hRule != "exact" {
			d.leastBeyondMargins(rn)
		}
		d.alignRowTops(rn.Children, spaced)
		if isHeader {
			header = append(header, rn)
		} else {
			body = append(body, rn)
		}
	}
	if len(header) > 0 && d.inCell > 0 {
		// Word repeats the heading rows of a table in the body alone: a
		// nested table's run on where it breaks as its other rows do.
		body = append(header, body...)
		header = nil
	}
	if len(header) > 0 {
		hs := d.blockOf()
		hs.Display = css.TableHeaderGroup
		tbl.Children = append(tbl.Children, &layout.Node{Kind: layout.Element, Style: d.share(&hs), Children: header})
	}
	bs := d.blockOf()
	bs.Display = css.TableRowGroup
	tbl.Children = append(tbl.Children, &layout.Node{Kind: layout.Element, Style: d.share(&bs), Children: body})
	if keepsNext {
		tableSt.BreakAfter = css.BreakAvoidPage
	}
	return tbl
}

// markOnly reports whether the cell tc holds nothing but empty
// paragraphs: under hideMark (ECMA-376 Part 1, 17.4.20) Word leaves the
// end-of-cell mark out of its row's height, and such a cell gives the row
// none.
//
// # Corpus evidence
//
//   - libreoffice/docx ooxmlexport/cell-grid-span.docx: between a
//     paragraph of afterAutospacing and one of beforeAutospacing, Trebuchet
//     MS 10 on a 11.75-point pitch, Word leaves a one-row table of five
//     empty hideMark cells, then an empty paragraph whose mark is hidden,
//     and sets the next line 39.75 points below the last one: 11.75 and
//     the two 14-point spaces; the row takes nothing.
func markOnly(tc *ooxml.Element) bool {
	for _, k := range tc.Kids() {
		switch {
		case k.Is(w, "tcPr"):
		case k.Is(w, "p"):
			for _, x := range k.Kids() {
				switch {
				case x.Space == w && (x.Local == "pPr" || x.Local == "bookmarkStart" || x.Local == "bookmarkEnd" || x.Local == "proofErr"):
				case x.Is(w, "r"):
					for _, y := range x.Kids() {
						if !y.Is(w, "rPr") {
							return false
						}
					}
				default:
					return false
				}
			}
		default:
			return false
		}
	}
	return true
}

// keptWithNext reports a paragraph of a table cell that keeps with the
// next (ECMA-376 Part 1, 17.3.1.15 keepNext): Word keeps the table's last
// row whose cell starts with one on the page of what follows the table,
// the table moving to the next page with it. A later paragraph of the
// cell keeping with the next keeps nothing.
//
// # Corpus evidence
//
//   - poi/docx: document/form_footnotes.docx ends with a one-row table
//     whose first paragraph, of the Heading5 style, keeps with the next,
//     and a 6-point empty paragraph; the table fits the foot of page 2,
//     the paragraph does not, and Word prints both on page 3.
//   - probe, docx: d54-docx-row-keep: Word moves a one-row table to the
//     page of the 1-inch paragraph after it when the first of the row's
//     three paragraphs keeps with the next (K1, K8 with cantSplit, K9 by
//     a paragraph style) or all three do (K5), and leaves it when only
//     the second or the third does (K3, K2) or none (K4).
func keptWithNext(b blockNode) bool {
	return b.node != nil && b.node.Style != nil && b.node.Style.BreakAfter == css.BreakAvoidPage
}

// skippedCells returns the cell that holds the place of the n grid
// columns a row's gridBefore skips (ECMA-376 Part 1, 17.4.15): empty, with
// no border and no fill, so that the row's first cell starts in the grid
// column after them, as Word lays it out, where the table's layout would
// set it in the first column. It is a TD of the table's structure, as
// [padTableRows] would add.
//
// # Corpus evidence
//
//   - libreoffice/docx ooxmlexport/fdo38414.docx: Word starts the rows of
//     gridBefore 1 in the table's second grid column, 1872 twips wide,
//     their first cell's text beside the narrow first column, which the
//     last row's cell alone spans.
func (d *document) skippedCells(n int) *layout.Node {
	cs := d.blockOf()
	cs.Display = css.TableCell
	return &layout.Node{Kind: layout.Element, Style: d.share(&cs), Role: "TD", ColSpan: n}
}

// endsWithTableMark reports a cell whose last paragraph is empty and
// follows a nested table: the paragraph a cell must end with (ECMA-376
// Part 1, 17.4.66), which Word does not lay out after a table.
//
// # Corpus evidence
//
//   - litho/docx tables-nested: Word ends the row of a cell holding a
//     table and an empty paragraph at the nested table's bottom border;
//     the paragraph's line and its 8 pt space after take no room.
//   - libreoffice/docx ooxmlexport/fdo73389.docx: the row of a cell ending
//     with a nested table and an empty paragraph ends at the nested
//     table, 13.2 pt above where one more line would end it.
func endsWithTableMark(tc *ooxml.Element) bool {
	var prev, last *ooxml.Element
	for _, k := range tc.Kids() {
		if k.Space != w || k.Local == "tcPr" || k.Local == "bookmarkStart" || k.Local == "bookmarkEnd" || k.Local == "proofErr" {
			continue
		}
		prev, last = last, k
	}
	return last != nil && prev != nil && last.Is(w, "p") && prev.Is(w, "tbl") && emptyParagraph(last) && last.Child(w, "pPr").Child(w, "numPr") == nil
}

// gridShares returns each grid column's share of the grid's width when the
// table of style st is laid out on its grid at a percentage of its room
// (17.4.63 tblW of type pct under a fixed layout) in a document of Word
// 2013's compatibility mode or later (compat 15), nil otherwise. Word
// scales such a grid to the table's width, keeping the columns'
// proportions; CSS's fixed layout makes a table as wide as columns stated
// in points when they pass its width (CSS 2.1, 17.5.2.1), so the columns
// are stated as their shares of it. In earlier modes Word keeps a grid
// that runs past the room by the cells' side margins, the table's edges
// set out by them.
//
// # Corpus evidence
//
//   - litho/docx paper-mixed-sizes, paper-b5-portrait (compat 15): a
//     table of tblW 5000 pct and four 2340-twip grid columns (468 points)
//     on A5 and B5 pages prints between the margins in Word, four columns
//     of 68.8 points across A5's 275.6, where the grid in points ran 192
//     points past them.
//   - openxmlsdk/docx O12_templates/Framework_for_KPIs_TP10203699.dotx
//     (no compatibility mode): a table of tblW 5000 pct over a grid 216
//     twips wider than its 12,240-twip room, two cell margins of 108,
//     prints on its grid; scaled to the room, its layout falls from 0.751
//     to 0.725.
func gridShares(grid []float64, st css.Style, compat int) []float64 {
	if compat < 15 || st.TableLayout != css.TableFixed || st.Width.Kind != css.Percent {
		return nil
	}
	total := 0.0
	for _, g := range grid {
		total += g
	}
	if total <= 0 {
		return nil
	}
	shares := make([]float64, len(grid))
	for i, g := range grid {
		shares[i] = g / total
	}
	return shares
}

// gridFromCells sets the columns of grid, a table's grid that its rows
// outgrow (17.4.48 tblGrid), from the widths its cells state (17.4.72
// tcW), as Word rebuilds such a grid: a column takes the width of the
// first cell spanning it alone, and the columns a spanning cell covers
// that none sets share what its width leaves of theirs. A column no cell
// sets keeps its width.
//
// # Corpus evidence
//
//   - libreoffice/docx ooxmlexport/fdo76586.docx: Word prints a row of
//     cells of tcW 1602 and 7843 on a grid of one 9444-twip column with
//     its columns 80.1 and 392.2 points wide.
//   - libreoffice/docx ooxmlimport/n780645.docx: Word prints a table of
//     no grid on its cells' widths, a row of five cells under one of two,
//     the second spanning four.
func gridFromCells(grid []float64, rows [][]*cellRef) {
	set := make([]bool, len(grid))
	stated := func(c *cellRef) float64 {
		if w := c.props.width; w != nil && w.kind == "dxa" && w.v > 0 && c.col >= 0 && c.col+c.span <= len(grid) {
			return w.v
		}
		return 0
	}
	for _, r := range rows {
		for _, c := range r {
			if v := stated(c); v > 0 && c.span == 1 && !set[c.col] {
				grid[c.col], set[c.col] = v, true
			}
		}
	}
	for _, r := range rows {
		for _, c := range r {
			v := stated(c)
			if v == 0 || c.span == 1 {
				continue
			}
			known, open := 0.0, 0
			for i := c.col; i < c.col+c.span; i++ {
				if set[i] {
					known += grid[i]
				} else {
					open++
				}
			}
			if open == 0 || v <= known {
				continue
			}
			share := (v - known) / float64(open)
			for i := c.col; i < c.col+c.span; i++ {
				if !set[i] {
					grid[i], set[i] = share, true
				}
			}
		}
	}
}

// contentSized reports whether the table of properties tp, whose rows
// hold rows, takes its columns' widths from its content, as Word sizes a
// table none of whose cells states a width (17.4.72 tcW), each one's
// absent or auto, and whose layout is not fixed (17.4.53 tblLayout): its
// grid (17.4.48 tblGrid) is left unread, the table as wide as its content, or as its tblW in points,
// the room past the content shared in proportion to the columns'
// content.
//
// # Corpus evidence
//
//   - probe, docx: Word prints a table of a grid of two 120-point
//     columns and no widths with columns 40.3 and 46.3 points wide, its
//     two cells' text and their margins; with a tblW of 7200 the same
//     table is 360 points wide, its columns 167.6 and 192.1.
//   - poi/docx document/Bug66263-table.docx: Word prints a table of no
//     grid and no widths with each cell's text on one line.
//   - litho/docx tables-widths-layout: Word prints a table of tcW auto
//     with its columns as wide as their text, and one of tblW and tcW
//     nil on its grid.
func contentSized(tp *tableProps, rows [][]*cellRef) bool {
	if boolOf(tp.layoutFixed) || tp.width != nil && tp.width.kind == "pct" {
		return false
	}
	for _, r := range rows {
		for _, c := range r {
			if w := c.props.width; w != nil && w.kind != "auto" {
				return false
			}
		}
	}
	return true
}

// fitsText reports whether the table of properties tp, which states its
// columns' widths and whose rows hold rows, is laid out as Word fits an
// autofit table (17.4.53 tblLayout autofit) of no preferred width
// (17.4.63 tblW absent, auto or 0): its grid's widths are the columns'
// preferred widths, a column grows to hold its longest word, and a grid
// wider than the room shrinks to it, as CSS's automatic table layout
// does a table of auto width and columns of stated widths (CSS 2.1,
// 17.5.2.2). From Word 2013's compatibility mode (compat 15), a table
// holding a cell that spans columns (17.4.17 gridSpan) fits the same
// way, a spanning cell wrapping within its columns, and so does a
// floating table (17.4.57 tblpPr); before it both keep their grid, but
// for a floating table in a table cell (nested), which fits its cell in
// every mode.
//
// # Corpus evidence
//
//   - probe, docx: Word prints seven autofit columns of 1800 twips, 630
//     points, 68.5 points each between margins 468 points apart, the
//     table from the left margin less its cell margin to the right one
//     plus its cell margin; with a tblW of 12600, or a fixed layout, at
//     90 points each, past the right margin.
//   - probe, docx: Word prints two autofit columns of 300 twips holding
//     "Unbreakable" and "words here" 68.2 and 38 points wide, the long
//     word on one line, "words" and "here" on two.
//   - probe, docx: in compat 15, seven 1800-twip columns under a title
//     spanning them, and the same columns floating, print 66.8 points
//     apart, the table from 72 to 540; three 300-twip floating columns
//     widen the middle one to "Extraordinarily" as in the flow; a title
//     longer than four 600-twip columns wraps inside them, 30 points
//     each.
//   - libreoffice/docx ooxmlexport/fdo68607.docx: in compat 14 a floating
//     table of no width whose grid is the text width and both cell
//     margins prints at its grid.
//   - openxmlsdk/docx v2FxTestFiles/wordprocessing/complexDocx/complex_tables.docx:
//     in an earlier mode, a table of auto width with spanning cells
//     prints at its grid.
//   - probe, docx: n02-docx-nested-tables-compat14 F2: in compat 14 a
//     floating table of grid 2 by 2500 twips in an autofit cell of 3000
//     prints 138.8 points wide, its cell's text width, the cell 150
//     points, as n01 prints it in compat 15.
func fitsText(tp *tableProps, rows [][]*cellRef, compat int, nested bool) bool {
	if compat < 15 && (tp.floating != nil && !nested || spans(rows)) {
		return false
	}
	return !boolOf(tp.layoutFixed) && (tp.width == nil || tp.width.kind == "auto" || tp.width.v <= 0)
}

// spans reports a cell of rows that spans columns.
func spans(rows [][]*cellRef) bool {
	for _, r := range rows {
		for _, c := range r {
			if c.span > 1 {
				return true
			}
		}
	}
	return false
}

// cellsShading returns the shading that fills the cells of the table of
// properties tp, its own properties direct over its style's, whose
// shading is styleShading: Word fills the cells of a table without cell
// spacing with no shading of the table's own properties (17.4.60 tblPr,
// its shd), the table style's, if any, filling them.
//
// # Corpus evidence
//
//   - litho/docx tables-diagonal-shading, tables-nested and
//     tables-floating: Word prints white the cells without their own
//     shading of tables whose tblPr sets a light fill.
func cellsShading(tp, direct *tableProps, styleShading *css.Color) *css.Color {
	if direct.shading != nil && (tp.cellSpacing == nil || *tp.cellSpacing <= 0) {
		return styleShading
	}
	return tp.shading
}

// clipsCell reports whether a cell of the table of properties tp, whose
// content is kids, clips what is wider than it: a cell of a table of
// fixed layout (17.4.53 tblLayout) does, as Word prints it, unless it
// holds a drawing anchored in it, which Word lays out whole.
//
// # Corpus evidence
//
//   - litho/docx tables-images-lists: Word cuts a picture wider than its
//     fixed cell at the cell's right edge.
//   - libreoffice/docx layout/tdf136613.docx: it leaves whole the
//     pictures anchored in a fixed cell, floated or positioned, which a
//     clip would cut away.
func clipsCell(tp *tableProps, kids []*layout.Node) bool {
	return boolOf(tp.layoutFixed) && !holdsAnchored(kids, 0)
}

// holdsAnchored reports whether the nodes or their descendants hold a
// floated or positioned box, a drawing anchored in a cell that Word lays
// out whole wherever it sits.
func holdsAnchored(ns []*layout.Node, depth int) bool {
	if depth > maxNesting {
		return true
	}
	for _, n := range ns {
		if st := n.Style; st != nil && (st.Float != css.FloatNone || st.Position != css.Static || st.PageClamp) {
			return true
		}
		if holdsAnchored(n.Children, depth+1) {
			return true
		}
	}
	return false
}

// alignRowTops starts the content of every cell of a row below the
// thickest top border of the row, as Word lays a row out: a cell under a
// thinner border gets the difference as padding, half of it where the
// collapsing border model already starts each cell half its own border
// lower, all of it where the table spaces its cells apart.
//
// # Corpus evidence
//
//   - libreoffice/docx ooxmlexport/all_gaps_word.docx: Word prints the
//     text of a row whose cells have top borders 3 to 7.5 pt wide on one
//     line, 20.7 pt below the paragraph above, where it would be 2.2 pt
//     higher under the thinnest border alone; the text of a row of a
//     table with cell spacing whose cells have top borders 0.25 to 6 pt
//     wide on one line too.
//
// The cells' styles are shared: a cell whose padding grows takes a
// changed copy, shared in turn.
func (d *document) alignRowTops(cells []*layout.Node, spaced bool) {
	share := 0.5
	if spaced {
		share = 1
	}
	top := func(st *css.Style) float64 {
		if b := st.Border[css.Top]; b.Style != css.BorderNone {
			return b.Width
		}
		return 0
	}
	thickest := 0.0
	for _, c := range cells {
		thickest = max(thickest, top(c.Style))
	}
	for _, c := range cells {
		if gap := thickest - top(c.Style); gap > 0 && c.Style.Padding[css.Top].Kind == css.Points {
			st := *c.Style
			st.Padding[css.Top] = css.Pts(st.Padding[css.Top].Value + float64(gap*share))
			c.Style = d.share(&st)
		}
	}
}

// leastBeyondMargins grows the least height of the row rn by the top and
// bottom margins of its cells: Word reads a trHeight without a rule or of
// rule atLeast (ECMA-376 Part 1, 17.4.81) as the least height of the
// row's content, its cells' top and bottom margins standing outside it,
// with or without borders, in every compatibility mode. The cell whose
// margins add the most sets it. The row's style is shared: it takes a
// changed copy.
//
// # Corpus evidence
//
//   - probe, docx: d60a- and d60b-docx-row-height-margins (compatibility
//     modes 12 and 15), printed by Word for the web: rows of trHeight 282
//     twips (14.1 points) holding one 11.5 point line, with top and bottom
//     margins of 39 twips, step 18.0 points without borders and 18.75 with
//     0.75 point ones; trHeight 600 with the same margins 33.9; margins of
//     120 twips 26.0; trHeight 282 atLeast with the margins from
//     tblCellMar 18.0; rows without trHeight 15.4 (the line and the
//     margins).
//   - poi/docx 60329: Word steps its one-line rows of trHeight 282 and
//     39 twip margins 18.0 points apart, its two-line rows 26.9.
func (d *document) leastBeyondMargins(rn *layout.Node) {
	add := 0.0
	for _, c := range rn.Children {
		if c.Style == nil {
			continue
		}
		top, bottom := c.Style.Padding[css.Top], c.Style.Padding[css.Bottom]
		if top.Kind == css.Points && bottom.Kind == css.Points {
			add = max(add, top.Value+bottom.Value)
		}
	}
	if add <= 0 || rn.Style.Height.Kind != css.Points {
		return
	}
	st := *rn.Style
	st.Height = css.Pts(st.Height.Value + add)
	rn.Style = d.share(&st)
}

// spaceCells separates the cells of the table st by its cell spacing
// (ECMA-376 Part 1, 17.4, tblCellSpacing) in the separated borders model:
// the table draws its outer borders around its cells, which draw their
// own.
//
// # Corpus evidence
//
//   - litho/docx tables-borders: with a cell spacing of 72 twips (3.6 pt)
//     Word leaves 7 pt between two cells and 6.25 pt between a cell and
//     the table's border, its columns 107.3 pt apart on a 100 pt grid,
//     its rows 32.5 pt apart around 25.5 pt cells: twice the spacing
//     between the cells, as the spacing is the space each cell keeps on
//     its sides.
func (d *document) spaceCells(st *css.Style, spacing float64, tb map[string]*borderSpec) {
	st.BorderCollapse = css.SeparateBorders
	st.BorderSpacing = [2]float64{2 * spacing, 2 * spacing}
	for _, sn := range [...]struct {
		side css.Side
		name string
	}{{css.Top, "top"}, {css.Right, "right"}, {css.Bottom, "bottom"}, {css.Left, "left"}} {
		if b := tb[sn.name]; b != nil {
			st.Border[sn.side] = spacedShade(b, sn.side, false)
		}
	}
	strokeBorders(st)
}

// Shades of the 3-D borders of a table of spaced cells in auto colour.
var (
	spacedLight = css.Color{R: 1, G: 1, B: 0xE1 / 255.0, A: 1}
	spacedDark  = css.Color{R: 0xA0 / 255.0, G: 0xA0 / 255.0, B: 0xA0 / 255.0, A: 1}
)

// spacedShade returns the border b on side of a table of spaced cells,
// of the table itself or, when cell is set, of a cell: an inset or
// outset border (17.18.2) is a solid line in a light or a dark shade, the
// table's outset light on its top and left and dark on its bottom and
// right, its inset the other way round, a cell's in the shades of the
// opposite kind; any other border is b's own. In auto colour the shades
// are Word's own two; in a colour of its own the light shade is the colour
// and the dark one each channel of it halved ([halfShade]).
//
// # Corpus evidence
//
//   - libreoffice/docx ooxmlexport/TCTagMisMatch.docx: Word prints the
//     auto outset borders of a table of spaced cells FFFFE1 on the
//     table's top and left and A0A0A0 on its bottom, and its cell's
//     A0A0A0 on top and left and FFFFE1 at the bottom.
//   - libreoffice/docx ooxmlexport/all_gaps_word.docx: a cell's own
//     outset top border, of 0.25 to 6 points, prints A0A0A0 under the
//     table's FFFFE1; a cell's inset top border FFFFE1 under the table's
//     inset A0A0A0.
//   - probe, docx: Word prints outset and inset borders of 1.5 points in
//     2F5496, C00000, 000000 and FFFFFF between cells spaced 1.5 points
//     apart in those colours and in 172A4B, 600000, 000000 and 7F7F7F.
func spacedShade(b *borderSpec, side css.Side, cell bool) css.Border {
	if b == nil {
		return css.Border{}
	}
	out := b.Border
	if out.Style != css.Inset && out.Style != css.Outset {
		return out
	}
	light := (out.Style == css.Outset) != cell
	if side == css.Bottom || side == css.Right {
		light = !light
	}
	switch {
	case b.auto && light:
		out.Color = spacedLight
	case b.auto:
		out.Color = spacedDark
	case !light:
		out.Color = halfShade(out.Color)
	}
	out.Style = css.Solid
	return out
}

// halfShade returns the colour c with each of its 8-bit channels halved,
// rounded down: the dark shade of a 3-D border Word prints between spaced
// cells.
func halfShade(c css.Color) css.Color {
	half := func(v float64) float64 {
		return float64(math.Floor(math.Round(v*255)/2) / 255)
	}
	return css.Color{R: half(c.R), G: half(c.G), B: half(c.B), A: c.A}
}

// cellPlace is where a cell sits in its table: on which of its edges,
// and whether the table spaces its cells apart.
type cellPlace struct {
	first, last, firstCol, lastCol, spaced bool
}

// cellOf returns the style of a table cell: its margins as padding,
// its borders (its own, else the table's outer or inside borders by its
// place), its shading and its vertical alignment. Word measures a cell's
// left and right margins from the middle of its collapsed border.
//
// # Corpus evidence
//
//   - litho/docx tables-borders: Word prints the first cell's text of a
//     table at 78.3 pt on a 72 pt margin with 1.5 pt single borders, at
//     79.8 pt with 4.5 pt double borders, at 81.3 pt with 7.5 pt triple
//     borders: 5.4 pt from the middle of the border.
//   - litho/docx tables-nested: at 78.5 pt with 2.25 pt double borders.
//   - libreoffice/docx ooxmlexport/NumberedList.docx: the text of a
//     nested table with 1.5 pt borders and 4.3 pt margins sits 5.05 pt
//     right of the table's edge, half the border and the margin.
func (d *document) cellOf(cp cellProps, tableMar map[string]float64, tb map[string]*borderSpec, shading *css.Color, at cellPlace) css.Style {
	sv := d.blockOf()
	st := &sv
	st.Display = css.TableCell
	st.LineHeight = css.Dimension{Kind: css.Normal}
	for side, name := range map[css.Side]string{css.Top: "top", css.Right: "right", css.Bottom: "bottom", css.Left: "left"} {
		v := tableMar[name]
		if m, ok := cp.margins[name]; ok {
			v = m
		}
		st.Padding[side] = css.Pts(v)
	}
	pick := func(side css.Side, own, outer, inner string, edge bool) css.Border {
		b := cp.borders[own]
		if b == nil {
			name := inner
			if edge {
				name = outer
			}
			b = tb[name]
		}
		if b == nil {
			return css.Border{}
		}
		if at.spaced {
			return spacedShade(b, side, true)
		}
		return b.Border
	}
	st.Border[css.Top] = pick(css.Top, "top", "top", "insideH", at.first)
	st.Border[css.Bottom] = pick(css.Bottom, "bottom", "bottom", "insideH", at.last)
	st.Border[css.Left] = pick(css.Left, "left", "left", "insideV", at.firstCol)
	st.Border[css.Right] = pick(css.Right, "right", "right", "insideV", at.lastCol)
	if !at.spaced {
		for side := range st.Border {
			st.Border[side] = singleLine3D(st.Border[side])
		}
		// Word repeats the table's outer borders where a page break falls
		// between rows: the cell takes the borders of a first and a last
		// row there.
		st.BreakBorders = [2]css.Border{
			singleLine3D(pick(css.Top, "top", "top", "insideH", true)),
			singleLine3D(pick(css.Bottom, "bottom", "bottom", "insideH", true)),
		}
	}
	strokeBorders(st)
	// Word measures a cell's left and right margins from the middle of
	// its collapsed border (17.4.42 tblCellMar): the inner half of the
	// border takes from the margin. A spaced cell's margin starts inside
	// its whole border.
	for _, side := range []css.Side{css.Left, css.Right} {
		if b := st.Border[side]; !at.spaced && b.Style != css.BorderNone && b.Width > 0 && st.Padding[side].Kind == css.Points {
			st.Padding[side] = css.Pts(max(0, st.Padding[side].Value-float64(b.Width/2)))
		}
	}
	if shading != nil {
		st.BackgroundColor = *shading
	}
	if cp.shading != nil {
		st.BackgroundColor = *cp.shading
		if cp.pattern != "" {
			setShadePattern(st, cp.pattern)
		}
	}
	if u := diagonalsURL(cp.borders["tl2br"], cp.borders["tr2bl"]); u != "" {
		setDiagonals(st, u)
	}
	st.VerticalAlign = css.VerticalAlign{Kind: css.AlignTop}
	if cp.vAlign != nil {
		switch *cp.vAlign {
		case "center":
			st.VerticalAlign = css.VerticalAlign{Kind: css.Middle}
		case "bottom":
			st.VerticalAlign = css.VerticalAlign{Kind: css.AlignBottom}
		}
	}
	if boolOf(cp.noWrap) {
		st.WhiteSpace = css.Pre
	}
	// Writer draws a cell's borders whole on every page its row spans:
	// the bottom border at the cut, the top border again on the next
	// page.
	st.BoxDecorationBreak = css.DecorationCloneAll
	d.warnTextDirection(cp.textDir)
	setWritingMode(st, cellTextDirection(cp.textDir))
	return sv
}

// cellOffGrid reports a cell whose text direction w:textDirection
// (17.4.72) turns its lines into columns from top to bottom, right to
// left (tbRl, rl): Word sets its columns off the section's line grid
// (17.6.5 docGrid), at the spacing of the cell's paragraphs, as if the
// section had none.
//
// # Corpus evidence
//
//   - probe, docx: rv-cell-grid and rv-cell, a tbRl cell of ruby lines
//     of MS Mincho 10.5, 14 and 20 in a section with a lines grid of 18
//     points and in one without: Word sets every column of the eleven
//     pages at the same x in both, 14.0 points apart for the 10.5-point
//     lines, where a column of the grid would take 18.
func cellOffGrid(textDir string) bool {
	return cellTextDirection(textDir) == "vert"
}

// floatTable floats a table with a w:tblpPr (17.4.58) on the side its
// horizontal alignment says, a position at page coordinates approximated
// by the float; a centred one is centred in its own line, as far below
// the text as its vertical offset says (a float keeps its place: its
// margin would push the text beside it down too).
func (d *document) floatTable(st *css.Style, f *ooxml.Element) {
	st.Float = css.FloatLeft
	switch attrOr(f, "tblpXSpec") {
	case "right", "outside":
		st.Float = css.FloatRight
	case "center":
		st.Float = css.FloatNone
		st.Margin[css.Left], st.Margin[css.Right] = css.Dimension{Kind: css.Auto}, css.Dimension{Kind: css.Auto}
		d.centreTable(st, attrOr(f, "horzAnchor"))
		tableOffset(st, f)
		return
	}
	for side, name := range map[css.Side]string{css.Left: "leftFromText", css.Right: "rightFromText", css.Top: "topFromText", css.Bottom: "bottomFromText"} {
		if v, ok := ooxml.Twips(attrOr(f, name)); ok {
			st.Margin[side] = css.Pts(max(0, v))
		}
	}
	if d.inCell > 0 {
		cellOffsets(st, f, d.cellPad)
	}
}

// cellOffsets places the floating table st of a table cell whose left
// padding is pad, floated left, by its w:tblpPr f (17.4.58) as Word
// places it: the cell stands for the page and its text area for the
// margins and the text. Its edge sits tblpX right of the cell's text when
// it is positioned from the text or the margin, tblpX right of the cell's
// edge from the page, and on the cell's text edge when tblpXSpec aligns
// it left; its top sits tblpY below its paragraph's top when anchored to
// the text. Its leftFromText and topFromText keep the text away from it
// and move it nowhere (17.4.58: distances, not offsets).
//
// # Corpus evidence
//
//   - openxmlsdk/docx v2FxTestFiles/wordprocessing/O12_templates/BingoSheet_TP10220238.dotx:
//     Word prints a table of leftFromText 187, vertAnchor text and tblpY
//     174 at the start of a cell with its left border on the cell's text
//     edge and its top border 8.75 points below the cell's top.
//   - openxmlsdk/docx v2FxTestFiles/wordprocessing/complexDocx/complex_tables.docx:
//     Word prints a table of horzAnchor margin, no tblpX and
//     leftFromText 180 in a cell whose text starts at 213.4 points with
//     its left border at 213.8, not at the page's margin and not 9
//     points further right.
//   - probe, docx: n01 and n02-docx-nested-tables F3, F4, F5 (modes 15
//     and 14): in a cell whose text starts at 227.5 points (221.75 in
//     mode 14), tblpX 1440 of horzAnchor margin puts the left border
//     71.8 points right of where tblpXSpec left with leftFromText 720
//     puts it, on the text edge; of horzAnchor page 66.8 points, tblpX
//     less the cell's 5.4-point margin.
func cellOffsets(st *css.Style, f *ooxml.Element, pad float64) {
	x, _ := ooxml.Twips(attrOr(f, "tblpX"))
	switch spec := attrOr(f, "tblpXSpec"); {
	case spec == "left":
		st.Margin[css.Left] = css.Pts(0)
	case spec != "":
	case attrOr(f, "horzAnchor") == "page":
		st.Margin[css.Left] = css.Pts(x - pad)
	default:
		st.Margin[css.Left] = css.Pts(x)
	}
	if a := attrOr(f, "vertAnchor"); (a == "" || a == "text") && !hasAttr(f, "tblpYSpec") {
		y, _ := ooxml.Twips(attrOr(f, "tblpY"))
		st.Margin[css.Top] = css.Pts(max(0, y))
	}
}

// anchorTable places the floating table tbl of the body by its w:tblpPr f
// (17.4.58) as Word places an anchored drawing that wraps the text on
// both sides ([document.placeWord]): its left edge tblpX right of the
// start of the area horzAnchor names, the text column when it names none,
// or aligned in it by tblpXSpec; its top edge tblpY below the top of the
// area vertAnchor names, or aligned in it by tblpYSpec. A table anchored
// to the text is offset from where the flow stands, and aligned in the
// margins, the area Word aligns it in. The text keeps the table's
// topFromText, rightFromText, bottomFromText and leftFromText from it.
// The table's indent does not apply. Word sets the table's edge at its
// offset, where before Word 2013 the offset places the first cell's text,
// the edge outdent further out, as an indent does ([document.table]).
//
// # Corpus evidence
//
//   - litho/docx tables-floating: Word sets a table of tblpX 1800 and
//     tblpY 7200 from the page with its left edge at 90 points and its top
//     at 360; one of tblpXSpec right from the margin against the right
//     margin, 5 points (tblpY 100) below its paragraph's top; one of tblpX
//     -500 from the text 25 points left of the margin; one of tblpXSpec
//     center and tblpYSpec bottom from the margin centred on the page with
//     its bottom edge at the bottom margin.
//   - openxmlsdk/docx: v2FxTestFiles/wordprocessing/cover_page/coverpage1.docx
//     prints a table of tblpYSpec bottom and no vertAnchor with its bottom
//     edge at the bottom margin, and one of vertAnchor and horzAnchor page
//     and tblpYSpec top at the page's top-left corner.
//   - libreoffice/docx: ooxmlexport/fdo68607.docx, of compatibility mode
//     14, prints a table of horzAnchor margin and no tblpX with its first
//     cell's text at the margin, its edge 5.4 points (108 twips) left of
//     it.
func (d *document) anchorTable(tbl *layout.Node, f *ooxml.Element, outdent float64) {
	p := tablePlacement(f, outdent)
	st := tbl.Style
	if st.Width.Kind == css.Points {
		p.w = st.Width.Value
	}
	d.placeWord(p, tbl)
	// A table taller than its page runs on across the pages it reaches,
	// where a drawing stays on its anchor's page; one offset from the
	// text breaks where it passes the bottom of its page's area.
	st.PageClamp = false
	st.WordAnchor.BreakPastArea = p.relV == "paragraph"
	switch {
	case p.alignH == "center" && st.Width.Kind != css.Points:
		st.WordAnchor.AlignX = 0.5
	case (p.alignH == "right" || p.alignH == "outside") && st.Width.Kind != css.Points:
		st.WordAnchor.AlignX = 1
	}
	switch p.alignV {
	case "center":
		st.WordAnchor.AlignY = 0.5
	case "bottom", "outside":
		st.WordAnchor.AlignY = 1
	}
}

// bandTable reports a floating table of a header or footer that Word
// places at its offsets from the page (17.4.58): one positioned, not
// aligned, from the page or the margins.
func bandTable(f *ooxml.Element) bool {
	switch attrOr(f, "vertAnchor") {
	case "page", "margin":
		return !hasAttr(f, "tblpYSpec")
	}
	return false
}

// placeBandTable places the floating table tbl of a header or footer,
// grid points wide, by its w:tblpPr f at its offsets from the page
// ([bandTable]), as [document.anchorTable] places one of the body: out
// of its header's or footer's flow, which it does not grow, the body's
// text keeping clear of it on the page as of a table of the body (an
// area of [layout.PageBox.Exclusions], set once the table's size is
// measured).
//
// # Corpus evidence
//
//   - libreoffice/docx layout/tdf122878.docx: Word prints a footer's
//     table of vertAnchor page and tblpY 14743 with its top at 737
//     points and the body's last line on the page ending above it, at
//     722.5, the footer's empty paragraph at its distance.
func (d *document) placeBandTable(tbl *layout.Node, f *ooxml.Element, outdent, grid float64) {
	p := tablePlacement(f, outdent)
	st := tbl.Style
	p.w = grid
	if st.Width.Kind == css.Points {
		p.w = st.Width.Value
	}
	st.Position = css.Absolute
	st.Margin = [4]css.Dimension{css.Pts(0), css.Pts(0), css.Pts(0), css.Pts(0)}
	st.FrameWrap = css.FrameWrapBoth
	setWrapGap(st, p.dist)
	d.marginAnchors = append(d.marginAnchors, pendingAnchor{n: tbl, st: st, p: p, page: true, area: true})
}

// tablePlacement returns the placement of a floating table by its
// w:tblpPr f (17.4.58), outdent the distance its edge lies left of its
// offset ([document.anchorTable]).
func tablePlacement(f *ooxml.Element, outdent float64) placement {
	twips := func(name string) float64 {
		v, _ := ooxml.Twips(attrOr(f, name))
		return v
	}
	p := placement{wrap: "wrapSquare", posH: twips("tblpX"), posV: twips("tblpY")}
	for i, name := range [4]string{"topFromText", "rightFromText", "bottomFromText", "leftFromText"} {
		p.dist[i] = max(0, twips(name))
	}
	switch attrOr(f, "horzAnchor") {
	case "page", "margin":
		p.relH = attrOr(f, "horzAnchor")
	default:
		p.relH = "column"
	}
	switch v := attrOr(f, "tblpXSpec"); v {
	case "left", "center", "right", "inside", "outside":
		p.alignH = v
	default:
		p.posH -= outdent
	}
	switch v := attrOr(f, "tblpYSpec"); v {
	case "top", "center", "bottom", "inside", "outside":
		p.alignV = v
	}
	switch attrOr(f, "vertAnchor") {
	case "page", "margin":
		p.relV = attrOr(f, "vertAnchor")
	default:
		p.relV = "paragraph"
		if p.alignV != "" {
			p.relV = "margin"
		}
	}
	return p
}

// centreTable centres the floating table st, of a width in points, on
// the area its horzAnchor names (17.4.58: the text column by default, the
// margins or the page), as Word places it: a table wider than the area
// reaches past both its edges by the same amount, where the auto margins
// of CSS would start it at the column's start edge.
//
// # Corpus evidence
//
//   - libreoffice/docx layout/fdo48718-1.docx and
//     ooxmlexport/fdo77887.docx: Word prints a 504-point table centred on
//     margins 442 points apart 31 points left of the left margin.
func (d *document) centreTable(st *css.Style, anchor string) {
	if d.page == nil || st.Width.Kind != css.Points {
		return
	}
	rel := anchor
	if rel == "text" || rel == "" {
		rel = "column"
	}
	left, width := hArea(d.page, rel)
	x := left + float64((width-st.Width.Value)/2)
	st.Margin[css.Left] = css.Pts(x - d.page.margin[css.Left] - d.page.gutter)
	st.Margin[css.Right] = css.Dimension{Kind: css.Auto}
}

// tableOffset moves a floating table anchored to the text (17.4.58
// vertAnchor text, the default) down by its tblpY, when positive and not
// an alignment.
func tableOffset(st *css.Style, f *ooxml.Element) {
	if attrOr(f, "vertAnchor") == "page" && !hasAttr(f, "tblpYSpec") {
		if v, ok := ooxml.Twips(attrOr(f, "tblpY")); ok {
			setPageTop(st, v)
		}
		return
	}
	if a := attrOr(f, "vertAnchor"); a != "" && a != "text" || hasAttr(f, "tblpYSpec") {
		return
	}
	if v, ok := ooxml.Twips(attrOr(f, "tblpY")); ok && v > 0 {
		st.Margin[css.Top] = css.Pts(v)
	}
}
