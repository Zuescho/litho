package sheet

import (
	"slices"

	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// tagTable rebuilds the structure of a page's Table element, the first
// Table among root's kids, as a regular table: one TR per row the page
// prints that holds content, the repeated rows first, and in each one
// cell per column it
// prints, the repeated columns first, a merge one cell with its spans
// and nothing for the cells it covers (ISO 14289-1, 7.2; ISO 14289-2,
// 8.2.5.26; ISO 32000-1, 14.8.5.7, Table 349). A run of empty cells in a
// row is one TD spanning them: a reader finds the next cell in its
// column all the same, and a sparse sheet's page does not carry an
// element per empty cell, which doubles the file of a large one. table is the layout tree
// the engine built root from; frags and links are what it laid out,
// whose parents move to the cells that hold them.
//
// Each printed page is its own Table: a sheet cut into pages across and
// down prints columns on one page that the next does not, so one Table
// over the pages could not keep its rows regular. The rows and columns a
// sheet repeats on every page (its print titles) are header cells, TH
// with a column scope for a repeated row and a row scope for a repeated
// column (Table 349): they are what the sheet's author asked to title
// every page with. So are the header row of a table the sheet holds,
// heading its columns, and the table's first column when its style sets
// it apart, heading its rows (Sheet.Headers). Every other cell is a TD.
//
// A cell whose text overflows into the page from a column the page does
// not print belongs to the printed cell of its row nearest that column.
// The row and column headings Calc prints are artifacts: the application
// draws them, like line numbers, and they are not the sheet's content
// (ISO 32000-1, 14.8.2.2.2).
//
// The structure the engine built stays when the page holds more than
// [maxPageCells] cells or when the cells it tagged do not match the
// layout tree.
func (b *pageBuilder) tagTable(table *layout.Node, root *typeset.StructElem, frags []typeset.Fragment, links []typeset.Link) {
	if root == nil {
		return
	}
	var tbl *typeset.StructElem
	for _, k := range root.Kids {
		if k.Role == "Table" {
			tbl = k
			break
		}
	}
	if tbl == nil {
		return
	}
	var nodes []*layout.Node
	collectCells(table, &nodes)
	var elems []*typeset.StructElem
	collectCellElems(tbl, &elems)
	if len(nodes) != len(elems) {
		return
	}
	rows, cols := b.printedRows(), b.printedCols()
	if len(rows) == 0 || len(cols) == 0 || len(rows) > maxPageCells/len(cols) {
		return
	}
	g := b.g
	key := func(r, c int) [2]int {
		if tl, ok := g.covered[[2]int{r, c}]; ok {
			return tl
		}
		return [2]int{r, c}
	}
	ps := &g.sh.Page
	inRows := func(rg *Range, r int) bool { return rg != nil && r >= rg.FirstRow && r <= rg.LastRow }
	inCols := func(rg *Range, c int) bool { return rg != nil && c >= rg.FirstColumn && c <= rg.LastColumn }
	heads := b.headerCells(rows, cols)
	printed := map[[2]int]bool{}
	for _, r := range rows {
		for _, c := range cols {
			printed[key(r, c)] = true
		}
	}
	// target is the cell each tagged node's content belongs to; filled
	// marks the cells that hold content.
	target := make([][2]int, len(nodes))
	filled := map[[2]int]bool{}
	for i, n := range nodes {
		at := b.cellKeys[n]
		k := key(at[0], at[1])
		if !printed[k] {
			k = nearestCell(key, rows, cols, at)
		}
		target[i] = k
		filled[k] = true
	}
	// A row that holds no content, no header cell and no part of a merge
	// is left out: it tells a reader nothing, and the rows kept stay
	// regular. So is a row whose every column continues a merge of the
	// row kept before it: it would be a TR without a cell, which counts
	// no column (ISO 14289-2, 8.2.5.26), and the merges spanning it span
	// one row fewer instead.
	kept := rows[:0:0]
	for _, r := range rows {
		keep := inRows(ps.RepeatRows, r)
		for _, c := range cols {
			if k := key(r, c); keep || filled[k] || !g.single(k, r, c) || inCols(ps.RepeatColumns, c) || heads[[2]int{r, c}] != typeset.ScopeNone {
				keep = true
				break
			}
		}
		if keep && len(kept) > 0 {
			prev := kept[len(kept)-1]
			keep = slices.ContainsFunc(cols, func(c int) bool { return key(r, c) != key(prev, c) })
		}
		if keep {
			kept = append(kept, r)
		}
	}
	rows = kept
	cellAt := map[[2]int]*typeset.StructElem{}
	taken := make([]bool, len(rows)*len(cols)) // fits int: len(rows) <= maxPageCells/len(cols) (2^17), line 63; rows only shrink
	var placed []placedCell
	trs := make([]*typeset.StructElem, len(rows))
	for i := range rows {
		trs[i] = &typeset.StructElem{Role: "TR"}
	}
	for i, r := range rows {
		for j, c := range cols {
			if taken[i*len(cols)+j] {
				continue
			}
			k := key(r, c)
			colHead, rowHead := inRows(ps.RepeatRows, r), inCols(ps.RepeatColumns, c)
			switch heads[[2]int{r, c}] {
			case typeset.ScopeColumn:
				colHead = true
			case typeset.ScopeRow:
				rowHead = true
			case typeset.ScopeBoth:
				colHead, rowHead = true, true
			case typeset.ScopeNone:
			}
			cs := 1
			if g.single(k, r, c) && !filled[k] && !colHead && !rowHead {
				// A run of empty cells is one cell spanning them: the
				// row keeps its columns, and the page does not carry an
				// element per empty cell.
				for j+cs < len(cols) && !taken[i*len(cols)+j+cs] {
					c2 := cols[j+cs]
					if k2 := key(r, c2); !g.single(k2, r, c2) || filled[k2] || inCols(ps.RepeatColumns, c2) || heads[[2]int{r, c2}] != typeset.ScopeNone {
						break
					}
					cs++
				}
			} else {
				for j+cs < len(cols) && !taken[i*len(cols)+j+cs] && key(r, cols[j+cs]) == k {
					cs++
				}
			}
			rs := 1
			for i+rs < len(rows) && key(rows[i+rs], c) == k {
				rs++
			}
			for y := i; y < i+rs; y++ {
				for x := j; x < j+cs; x++ {
					taken[y*len(cols)+x] = true
				}
			}
			el := &typeset.StructElem{Role: "TD"}
			switch {
			case colHead && rowHead:
				el.Role, el.Scope = "TH", typeset.ScopeBoth
			case colHead:
				el.Role, el.Scope = "TH", typeset.ScopeColumn
			case rowHead:
				el.Role, el.Scope = "TH", typeset.ScopeRow
			}
			if cs > 1 {
				el.ColSpan = cs
			}
			if rs > 1 {
				el.RowSpan = rs
			}
			trs[i].Kids = append(trs[i].Kids, el)
			if _, ok := cellAt[k]; !ok {
				cellAt[k] = el
			}
			if heads != nil {
				placed = append(placed, placedCell{el: el, row: i, col: j, rows: rs, cols: cs, empty: !filled[k]})
			}
		}
	}
	connectHeaders(placed, len(rows), len(cols))
	remap := map[*typeset.StructElem]*typeset.StructElem{tbl: nil}
	b.dropRepeatedMerges(elems, target, rows, cols, links, remap)
	for i := range nodes {
		if _, gone := remap[elems[i]]; gone {
			continue
		}
		el := cellAt[target[i]]
		remap[elems[i]] = el
		if el != nil {
			el.Kids = append(el.Kids, elems[i].Kids...)
		}
	}
	reparent(frags, remap)
	for i := range links {
		if p, ok := remap[links[i].Parent]; ok {
			links[i].Parent = p
		}
	}
	tbl.Kids = trs
}

// dropRepeatedMerges maps to nil, in remap, the cell elements whose
// content belongs to a merge that starts on another page, with their
// descendants: a merge cut by a page break prints its content on each
// page it spans, and the page that holds its first row and column tags
// it, the others painting it as an artifact (ISO 32000-1, 14.8.2.2.2: a
// pagination artifact). A cell holding a link stays: a link annotation
// needs its Link element (ISO 14289-1, 7.18.5).
func (b *pageBuilder) dropRepeatedMerges(elems []*typeset.StructElem, target [][2]int, rows, cols []int, links []typeset.Link, remap map[*typeset.StructElem]*typeset.StructElem) {
	if len(b.g.merges) == 0 {
		return
	}
	onPage := make(map[[2]int]bool, len(rows)+len(cols))
	for _, r := range rows {
		onPage[[2]int{r, -1}] = true
	}
	for _, c := range cols {
		onPage[[2]int{-1, c}] = true
	}
	var gone map[*typeset.StructElem]bool
	for i := range elems {
		k := target[i]
		if _, merged := b.g.merges[k]; !merged || onPage[[2]int{k[0], -1}] && onPage[[2]int{-1, k[1]}] {
			continue
		}
		sub := map[*typeset.StructElem]bool{}
		stack := []*typeset.StructElem{elems[i]}
		for len(stack) > 0 {
			e := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			sub[e] = true
			stack = append(stack, e.Kids...)
		}
		if slices.ContainsFunc(links, func(l typeset.Link) bool { return sub[l.Parent] }) {
			continue
		}
		if gone == nil {
			gone = map[*typeset.StructElem]bool{}
		}
		for e := range sub {
			gone[e] = true
		}
	}
	for e := range gone {
		remap[e] = nil
	}
}

// placedCell is a cell element of a page's Table at its row and column
// in the table's grid, with its spans, and whether it holds no content.
type placedCell struct {
	el                    *typeset.StructElem
	row, col, rows, cols  int
	empty, fixed, demoted bool
}

// connectHeaders makes every data cell of cells find its header cells by
// their Scope (ISO 14289-1, 7.5; ISO 32000-1, 14.8.5.7, Table 349: a
// column header heads the cells below it, a row header the cells after
// it). A data cell that a header cell precedes in its row or column but
// none of them heads, a cell beside a table's header row or under its
// first column, would leave its headers undeterminable. An empty one
// becomes a header cell of the header row or column it continues, as a
// gap in a header row is; one that holds content takes the header cells
// it stands beside out, as TD, since they head its row or column only in
// part. A cell is made a header once at most and taken out once at most,
// so the passes end. rows and cols are the grid's size.
func connectHeaders(cells []placedCell, rows, cols int) {
	if len(cells) == 0 {
		return
	}
	byRow := make([][]int, rows)
	byCol := make([][]int, cols)
	index := func() {
		for i := range byRow {
			byRow[i] = byRow[i][:0]
		}
		for j := range byCol {
			byCol[j] = byCol[j][:0]
		}
		for n, c := range cells {
			if c.el.Role != "TH" {
				continue
			}
			for i := c.row; i < c.row+c.rows; i++ {
				byRow[i] = append(byRow[i], n)
			}
			for j := c.col; j < c.col+c.cols; j++ {
				byCol[j] = append(byCol[j], n)
			}
		}
	}
	for changed := true; changed; {
		changed = false
		index()
		for n := range cells {
			t := &cells[n]
			if t.el.Role != "TD" {
				continue
			}
			connected := false
			var beside []int
			scope := typeset.ScopeNone
			look := func(h int, left bool) {
				th := cells[h]
				if left && th.col >= t.col || !left && th.row >= t.row {
					return
				}
				switch th.el.Scope {
				case typeset.ScopeBoth:
					connected = true
				case typeset.ScopeRow:
					connected = connected || left
				case typeset.ScopeColumn:
					connected = connected || !left
				case typeset.ScopeNone:
				}
				if !connected {
					beside = append(beside, h)
					if scope == typeset.ScopeNone {
						scope = typeset.ScopeColumn
						if !left {
							scope = typeset.ScopeRow
						}
					}
				}
			}
			for i := t.row; i < t.row+t.rows && !connected; i++ {
				for _, h := range byRow[i] {
					look(h, true)
				}
			}
			for j := t.col; j < t.col+t.cols && !connected; j++ {
				for _, h := range byCol[j] {
					look(h, false)
				}
			}
			if connected || len(beside) == 0 {
				continue
			}
			if t.empty && !t.demoted && !t.fixed {
				t.el.Role, t.el.Scope, t.fixed = "TH", scope, true
				changed = true
				continue
			}
			for _, h := range beside {
				if th := &cells[h]; th.el.Role == "TH" {
					th.el.Role, th.el.Scope, th.demoted = "TD", typeset.ScopeNone, true
					changed = true
				}
			}
		}
	}
}

// headerCells returns the printed cells of rows and cols that head a
// table of the sheet (Sheet.Headers), each with the scope it heads: its
// column for a table's header row, its row for a table's first column. A
// header range is one row or one column, so each adds at most a row or a
// column of the page.
func (b *pageBuilder) headerCells(rows, cols []int) map[[2]int]typeset.TableScope {
	if len(b.g.sh.Headers) == 0 {
		return nil
	}
	out := map[[2]int]typeset.TableScope{}
	var rs, cs []int
	for _, h := range b.g.sh.Headers {
		rg := h.Cells
		rs, cs = rs[:0], cs[:0]
		for _, r := range rows {
			if r >= rg.FirstRow && r <= rg.LastRow {
				rs = append(rs, r)
			}
		}
		for _, c := range cols {
			if c >= rg.FirstColumn && c <= rg.LastColumn {
				cs = append(cs, c)
			}
		}
		if len(rs) > 1 && len(cs) > 1 {
			// A range of more than one row and one column heads nothing
			// a reader could follow.
			continue
		}
		scope := typeset.ScopeColumn
		if h.Row {
			scope = typeset.ScopeRow
		}
		for _, r := range rs {
			for _, c := range cs {
				if _, ok := out[[2]int{r, c}]; !ok {
					out[[2]int{r, c}] = scope
				}
			}
		}
	}
	return out
}

// single reports that the cell at r, c, whose key is k, is no part of a
// merge.
func (g *grid) single(k [2]int, r, c int) bool {
	if k != [2]int{r, c} {
		return false
	}
	_, merged := g.merges[k]
	return !merged
}

// nearestCell returns the cell of the printed row of at whose column is
// nearest at's, for text overflowing into the page from a column it does
// not print, and at itself when the page does not print its row.
func nearestCell(key func(r, c int) [2]int, rows, cols []int, at [2]int) [2]int {
	if !slices.Contains(rows, at[0]) {
		return at
	}
	best, dist := -1, 0
	for _, c := range cols {
		d := c - at[1]
		if d < 0 {
			d = -d
		}
		if best < 0 || d < dist {
			best, dist = c, d
		}
	}
	return key(at[0], best)
}

// printedRows returns the rows the page prints, in order: the repeated
// rows, then the band's, hidden rows left out.
func (b *pageBuilder) printedRows() []int {
	var out []int
	add := func(bd band) {
		for r := bd.first; r <= bd.last && len(out) < maxPageCells; r++ {
			if !b.g.rowHidden(r) {
				out = append(out, r)
			}
		}
	}
	if b.p.repRows != nil {
		add(*b.p.repRows)
	}
	add(b.p.rows)
	return out
}

// printedCols returns the columns the page prints, in order: the repeated
// columns, then the band's, hidden columns left out.
func (b *pageBuilder) printedCols() []int {
	var out []int
	add := func(bd band) {
		for c := bd.first; c <= bd.last && len(out) < maxPageCells; c++ {
			if !b.g.colHidden(c) {
				out = append(out, c)
			}
		}
	}
	if b.p.repCols != nil {
		add(*b.p.repCols)
	}
	add(b.p.cols)
	return out
}

// collectCells appends the nodes of Role TD under n, in document order.
func collectCells(n *layout.Node, out *[]*layout.Node) {
	for _, k := range n.Children {
		if k.Role == "TD" {
			*out = append(*out, k)
			continue
		}
		collectCells(k, out)
	}
}

// collectCellElems appends the TD elements under the rows of e, in order.
func collectCellElems(e *typeset.StructElem, out *[]*typeset.StructElem) {
	for _, k := range e.Kids {
		switch k.Role {
		case "TD":
			*out = append(*out, k)
		case "TR":
			collectCellElems(k, out)
		}
	}
}

// reparent moves the fragments of frags, and those of their groups,
// whose parent remap names to the element it maps it to.
func reparent(frags []typeset.Fragment, remap map[*typeset.StructElem]*typeset.StructElem) {
	stack := append([]typeset.Fragment(nil), frags...)
	for len(stack) > 0 {
		f := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		switch v := f.(type) {
		case *typeset.Group:
			stack = append(stack, v.Content...)
		case *typeset.Text:
			if p, ok := remap[v.Parent]; ok {
				v.Parent = p
			}
		case *typeset.Image:
			if p, ok := remap[v.Parent]; ok {
				v.Parent = p
			}
		case *typeset.Path:
			if p, ok := remap[v.Parent]; ok {
				v.Parent = p
			}
		}
	}
}
