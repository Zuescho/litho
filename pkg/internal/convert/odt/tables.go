package odt

import (
	"slices"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/intconv"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/odf"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// maxRepeat bounds what one table:number-columns-repeated or
// table:number-rows-repeated expands to, and maxTableCells the cells of
// one table: 1,024 and 100,000. Anti-DoS guard, not spec-mandated: a text
// document's table has tens of columns and hundreds of rows, while a
// spreadsheet pasted into one may repeat an empty row a million times.
const (
	maxRepeat     = 1024
	maxTableCells = 100_000
)

// repeat returns the count of a number-*-repeated attribute, at least 1
// and at most [maxRepeat].
func repeat(el *odf.Element, attr string) int {
	n, err := intconv.Atoi(el.A(odf.NSTable, attr))
	if err != nil || n < 1 {
		return 1
	}
	return min(n, maxRepeat)
}

// tableBuild is one table being built.
type tableBuild struct {
	cells int
	ctx   blockCtx
	// table is the table:table, whose cells the formulas of its cells
	// name.
	table *odf.Element
}

// table builds a table:table (ODF 1.3, Part 3, 9.1) through the CSS table
// model: a fixed-layout table of its columns' widths, its header rows
// repeated on every page, its rows and cells with their spans, borders,
// padding, backgrounds and vertical alignment. A table whose
// style:writing-mode is rl-tb lays its columns out from the right (ODF
// 1.3, Part 3, 20.394). A table that states no width, of its own or of
// its columns, and no table:align spans its area, as Writer lays it out.
//
// # Corpus evidence
//
//   - litho/odt: ar-rtl and he-bidi-numbers print the first column of
//     their tables of style:writing-mode rl-tb on the right.
//   - libreoffice/odt: layout/cell-vertical-align-middle-in-fly-at-page.fodt
//     holds in a frame a table of no width and columns of none, which
//     LibreOffice prints across the frame.
//   - probe, odt: through gotenberg/gotenberg:9.4.1, a table of three
//     columns and no style prints across the page's text area, its
//     columns a third of it each.
func (b *builder) table(c *odf.Element, ctx blockCtx) []*layout.Node {
	props := b.styles.Resolve(b.scope, odf.FamilyTable, c.A(odf.NSTable, "style-name"), odf.TableProps)
	st := baseStyle()
	st.Display = css.Table
	st.TableLayout = css.TableFixed
	st.BorderCollapse = css.CollapseBorders
	// In the collapsing border model the table's decoration break
	// decides for every cell's: Writer closes a split row's borders.
	st.BoxDecorationBreak = css.DecorationCloneAll
	if props.Get("table:border-model") == "separating" {
		st.BorderCollapse = css.SeparateBorders
	}
	for i, s := range sideNames {
		if pt, ok := odf.Length(props.Get("fo:margin-" + s)); ok {
			st.Margin[i] = css.Pts(pt)
		}
	}
	width, hasWidth := odf.Length(props.Get("style:width"))
	switch props.Get("table:align") {
	case "center":
		st.Margin[css.Left], st.Margin[css.Right] = css.Dimension{Kind: css.Auto}, css.Dimension{Kind: css.Auto}
	case "right":
		st.Margin[css.Left] = css.Dimension{Kind: css.Auto}
	case "margins":
		hasWidth = false
		st.Width = css.Dimension{Kind: css.Percent, Value: 1}
		st.BoxSizing = css.BorderBox
		if m := st.Margin[css.Left].Value + st.Margin[css.Right].Value; m != 0 {
			st.Width = css.Dimension{Kind: css.Auto}
		}
	}
	if hasWidth && width > 0 {
		st.Width = css.Pts(width)
	}
	if v := props.Get("fo:background-color"); v != "" {
		if col, ok := odf.ParseColor(v); ok {
			st.BackgroundColor = cssColor(col)
		}
	}
	if strings.HasPrefix(props.Get("style:writing-mode"), "rl") {
		st.Direction = css.RTL
	}
	st.BreakBefore = pageBreak(props.Get("fo:break-before"), css.BreakAuto)
	st.BreakAfter = pageBreak(props.Get("fo:break-after"), css.BreakAuto)
	if props.Get("fo:keep-with-next") == "always" {
		st.BreakAfter = css.BreakAvoid
	}
	if props.Get("style:may-break-between-rows") == "false" {
		st.BreakInside = css.InsideAvoid
	}
	n := b.node(&layout.Node{Kind: layout.Element, Style: st, Role: "Table", ID: c.A(odf.NSTable, "name")})
	tb := &tableBuild{ctx: ctx, table: c}
	tb.ctx.item, tb.ctx.indent, tb.ctx.list = nil, nil, nil
	n.Children = b.tableParts(c, tb, false)
	if !hasWidth && st.Width.Kind == css.Auto {
		if sum := columnsWidth(n.Children); sum > 0 {
			st.Width = css.Pts(sum)
		} else if props.Get("table:align") == "" {
			// Writer spans a table that states no width, of its own or
			// of its columns, across its area.
			st.Width = css.Dimension{Kind: css.Percent, Value: 1}
			st.BoxSizing = css.BorderBox
		}
	}
	return []*layout.Node{n}
}

// columnsWidth returns the sum of the widths of the column nodes of kids.
//
// # Corpus evidence
//
//   - libreoffice/odt: layout/cell-vertical-align-middle-in-fly-at-page.fodt
//     holds in a frame a table of no width and columns of none, which
//     LibreOffice prints across the frame.
//   - probe, odt: through gotenberg/gotenberg:9.4.1, a table of three
//     columns and no style prints across the page's text area, its
//     columns a third of it each.
func columnsWidth(kids []*layout.Node) float64 {
	sum := 0.0
	for _, k := range kids {
		if k.Style.Display == css.TableColumn && k.Style.Width.Kind == css.Points {
			sum += float64(k.Style.Width.Value * float64(max(k.Span, 1)))
		}
	}
	return sum
}

// tableParts builds the columns, row groups and rows of el, a table or
// one of its groups; header marks the rows of table:table-header-rows.
func (b *builder) tableParts(el *odf.Element, tb *tableBuild, header bool) []*layout.Node {
	var out []*layout.Node
	for _, c := range el.Children {
		if b.err != nil {
			return out
		}
		if c.Name.Space != odf.NSTable {
			continue
		}
		switch c.Name.Local {
		case "table-column":
			out = append(out, b.column(c))
		case "table-columns", "table-header-columns", "table-column-group":
			out = append(out, b.tableParts(c, tb, header)...)
		case "table-header-rows":
			g := baseValue()
			g.Display = css.TableHeaderGroup
			out = append(out, b.node(&layout.Node{Kind: layout.Element, Style: b.share(&g), Role: "THead", Children: b.tableParts(c, tb, true)}))
		case "table-rows", "table-row-group":
			out = append(out, b.tableParts(c, tb, header)...)
		case "table-row":
			for range repeat(c, "number-rows-repeated") {
				if tb.cells > maxTableCells {
					b.warn("table-cells", warn.LimitReached, warn.Omitted, "a table's rows past its cell cap are left out")
					return out
				}
				out = append(out, b.row(c, tb, header))
			}
		}
	}
	return out
}

// column builds a table:table-column (9.1.6): a column node of its
// style's width, spanning its repeat count.
func (b *builder) column(c *odf.Element) *layout.Node {
	st := baseValue()
	st.Display = css.TableColumn
	props := b.styles.Resolve(b.scope, odf.FamilyColumn, c.A(odf.NSTable, "style-name"), odf.ColumnProps)
	if w, ok := odf.Length(props.Get("style:column-width")); ok && w > 0 {
		st.Width = css.Pts(w)
	}
	return b.node(&layout.Node{Kind: layout.Element, Style: b.share(&st), Span: repeat(c, "number-columns-repeated")})
}

// row builds a table:table-row (9.1.3): its height, minimum height,
// keep-together and background, and its cells.
func (b *builder) row(c *odf.Element, tb *tableBuild, header bool) *layout.Node {
	sv := baseValue()
	st := &sv
	st.Display = css.TableRow
	props := b.styles.Resolve(b.scope, odf.FamilyRow, c.A(odf.NSTable, "style-name"), odf.RowProps)
	if h, ok := odf.Length(props.Get("style:row-height")); ok && h > 0 {
		st.Height = css.Pts(h)
		applyExactHeight(st, props.Get("style:use-optimal-row-height") != "true")
	}
	if h, ok := odf.Length(props.Get("style:min-row-height")); ok && h > 0 {
		st.Height = css.Pts(h)
		applyExactHeight(st, false)
	}
	if props.Get("fo:keep-together") == "always" {
		st.BreakInside = css.InsideAvoid
	}
	if v := props.Get("fo:background-color"); v != "" {
		if col, ok := odf.ParseColor(v); ok {
			st.BackgroundColor = cssColor(col)
		}
	}
	fill, filled := b.rowFill(c)
	if filled {
		st.BackgroundColor = fill
	}
	n := b.node(&layout.Node{Kind: layout.Element, Style: b.share(st), Role: "TR"})
	for _, cell := range c.Children {
		if !cell.Is(odf.NSTable, "table-cell") {
			// A covered cell is the room a spanning cell takes.
			continue
		}
		for range repeat(cell, "number-columns-repeated") {
			tb.cells++
			if tb.cells > maxTableCells {
				return n
			}
			k := b.cell(cell, tb, header)
			if filled {
				// The marked view's ground covers the cell's own.
				ks := *k.Style
				ks.BackgroundColor = css.Transparent
				k.Style = b.share(&ks)
			}
			n.Children = append(n.Children, k)
		}
	}
	return n
}

// cellAligns maps style:vertical-align of a cell (ODF 1.3, Part 3,
// 20.386) to css.
var cellAligns = map[string]css.AlignKind{"top": css.AlignTop, "middle": css.Middle, "bottom": css.AlignBottom}

// cell builds a table:table-cell (9.1.4): its spans, borders, padding,
// background and vertical alignment, and its content.
//
// # Corpus evidence
//
//   - libreoffice/odt: layout/table-extrusion2.odt nests a 9.61 cm table
//     in a 5 cm cell; LibreOffice draws its borders cut at the cell's.
//   - probe, odt: through gotenberg/gotenberg:9.4.1, the text of a
//     9.6 cm table in a 5 cm cell, left-aligned or centred, breaks at
//     the table's width and is cut at the cell's right edge.
func (b *builder) cell(c *odf.Element, tb *tableBuild, header bool) *layout.Node {
	sv := baseValue()
	st := &sv
	st.Display = css.TableCell
	props := b.styles.Resolve(b.scope, odf.FamilyCell, c.A(odf.NSTable, "style-name"), odf.CellProps)
	var pad [4]float64
	st.Border, pad = foldBox(st.Border, pad, props)
	strokeBorders(st)
	for i := range pad {
		st.Padding[i] = css.Pts(pad[i])
	}
	st.Padding[css.Top] = css.Pts(writerTwips(pad[css.Top]))
	st.Padding[css.Bottom] = css.Pts(writerTwips(pad[css.Bottom]))
	if v := props.Get("fo:background-color"); v != "" {
		if col, ok := odf.ParseColor(v); ok {
			st.BackgroundColor = cssColor(col)
		}
	}
	// Writer closes a cell's border at a page cut and opens it again on
	// the next page.
	st.BoxDecorationBreak = css.DecorationCloneAll
	applyWritingMode(st, writingMode(props))
	st.VerticalAlign = css.VerticalAlign{Kind: css.AlignTop}
	if k, ok := cellAligns[props.Get("style:vertical-align")]; ok {
		st.VerticalAlign = css.VerticalAlign{Kind: k}
	}
	if c.Child(odf.NSTable, "table") != nil {
		// Writer lays a table in a cell out at its own width and clips
		// what passes the cell's edges.
		// TODO: Writer clips the content of every cell; a clipped cell
		// keeps the layout from breaking its row across pages
		// (libreoffice/odt layout/C4_must_start_on_p1.fodt), so the cells
		// that hold a table alone clip.
		st.SetClipOnly()
	}
	role := "TD"
	if header {
		role = "TH"
	}
	n := b.node(&layout.Node{Kind: layout.Element, Style: b.share(st), Role: role})
	if header {
		// The rows of table:table-header-rows repeat atop every page as
		// the table's heading (ODF 1.3 Part 3, 9.1.12): their cells head
		// their columns (ISO 32000-1, 14.8.5.7, Table 349; ISO 14289-1,
		// 7.5).
		n.Scope = typeset.ScopeColumn
	}
	if v, err := intconv.Atoi(c.A(odf.NSTable, "number-columns-spanned")); err == nil && v > 1 {
		n.ColSpan = min(v, maxRepeat)
	}
	if v, err := intconv.Atoi(c.A(odf.NSTable, "number-rows-spanned")); err == nil && v > 1 {
		n.RowSpan = min(v, maxRepeat)
	}
	content := withoutParagraphAfterTable(c)
	if text, ok := b.cellValueText(tb.table, c); ok {
		content = valueParagraph(c, text)
	}
	b.boxed++
	saved, savedIn, savedBack := b.cellStyle, b.inCell, b.backdrop
	b.cellStyle, b.inCell = c.A(odf.NSTable, "style-name"), true
	if st.BackgroundColor.A > 0 {
		b.backdrop = st.BackgroundColor
	}
	n.Children = b.wrapLists(b.blocks(content, tb.ctx), 0)
	b.cellStyle, b.inCell, b.backdrop = saved, savedIn, savedBack
	b.boxed--
	return n
}

// withoutParagraphAfterTable returns the table cell c without its last
// child when that child is an empty text:p that follows a table: Writer
// prints a cell that ends with a nested table and one empty paragraph
// as tall as one that ends with the table. It returns c itself
// otherwise.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.4.1, a cell holding a
//     nested table then an empty paragraph takes the height of one
//     holding the table alone; an empty paragraph before the table, a
//     paragraph of text after it, and each of two empty paragraphs after
//     it take a line each.
//   - libreoffice/odt: odfexport/nestedTableInFooter.odt prints its
//     footer's row as tall as the nested table and the cell's padding.
func withoutParagraphAfterTable(c *odf.Element) *odf.Element {
	last, prev := -1, -1
	for i := len(c.Children) - 1; i >= 0; i-- {
		k := c.Children[i]
		if k.IsText() && strings.TrimSpace(k.Text) == "" {
			continue
		}
		if last < 0 {
			last = i
			continue
		}
		prev = i
		break
	}
	if prev < 0 || !c.Children[prev].Is(odf.NSTable, "table") || !c.Children[last].Is(odf.NSText, "p") {
		return c
	}
	for _, k := range c.Children[last].Children {
		if !k.IsText() || strings.TrimSpace(k.Text) != "" {
			return c
		}
	}
	out := *c
	out.Children = slices.Delete(slices.Clone(c.Children), last, last+1)
	return &out
}
