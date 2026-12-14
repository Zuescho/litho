package sheet

import (
	"sort"

	"github.com/gotenberg/litho/pkg/internal/chart"
)

// ChartValues returns the values of the cells of sh in the range rg, row
// by row, as the points of a chart series whose file holds no cache: a
// number or a boolean as a number, a string or an error as its text, and
// an absent cell as an empty point. At most chart.MaxPoints values are
// returned.
func ChartValues(sh *Sheet, rg Range) []chart.Value {
	return chartValues(sh, rg, false)
}

// ChartVisibleValues returns the values of the cells of sh in the range
// rg as [ChartValues] does, leaving out the cells of hidden rows and
// columns: the points of a chart that plots visible cells alone
// (ECMA-376 Part 1, 21.2.2.143 plotVisOnly).
func ChartVisibleValues(sh *Sheet, rg Range) []chart.Value {
	return chartValues(sh, rg, true)
}

// chartValues returns the values of the cells of sh in rg, row by row,
// without those of hidden rows and columns when visible is set.
//
// Its work is bounded by the values it returns and the rows and columns
// sh lists, never by the size of rg: a range can name every row and
// column of a sheet, so a stretch of unlisted hidden rows, or a hidden
// column range, is passed over in one step, the row's cells are walked
// once as the columns rise, and the first row is found by search.
func chartValues(sh *Sheet, rg Range, visible bool) []chart.Value {
	var out []chart.Value
	next := sort.Search(len(sh.Rows), func(i int) bool { return sh.Rows[i].Index >= rg.FirstRow })
	for ri := rg.FirstRow; ri <= rg.LastRow; ri++ {
		for next < len(sh.Rows) && sh.Rows[next].Index < ri {
			next++
		}
		var row *Row
		if next < len(sh.Rows) && sh.Rows[next].Index == ri {
			row = &sh.Rows[next]
		}
		if visible && row == nil && sh.UnlistedRowsHidden {
			if next == len(sh.Rows) {
				break
			}
			// The rows up to the next listed one are hidden too.
			ri = sh.Rows[next].Index - 1
			continue
		}
		if visible && row != nil && row.Hidden {
			continue
		}
		col, at := 0, 0
		for c := rg.FirstColumn; c <= rg.LastColumn; c++ {
			if visible && columnHidden(sh.Columns, c, &col) {
				// The rest of the hidden range is hidden too.
				c = max(c, min(sh.Columns[col].Last, rg.LastColumn))
				continue
			}
			if len(out) >= chart.MaxPoints {
				return out
			}
			out = append(out, chartValue(cellAt(row, c, &at)))
		}
	}
	return out
}

// cellAt returns the cell of row at column col, nil for none or a nil
// row, searching row's cells, sorted by column, from *at and moving *at
// forward, so rising columns walk them once.
func cellAt(row *Row, col int, at *int) *Cell {
	if row == nil {
		return nil
	}
	for *at < len(row.Cells) && row.Cells[*at].Column < col {
		*at++
	}
	if *at < len(row.Cells) && row.Cells[*at].Column == col {
		return &row.Cells[*at]
	}
	return nil
}

// columnHidden reports whether column c lies in a hidden range of cols,
// sorted by First; *at is where the search starts and is moved forward,
// so rising columns walk the ranges once.
func columnHidden(cols []Column, c int, at *int) bool {
	for *at < len(cols) && cols[*at].Last < c {
		*at++
	}
	return *at < len(cols) && cols[*at].First <= c && cols[*at].Hidden
}

// ChartFormat returns the number format of the first cell of rg in sh,
// the format of the source data a chart's axis linked to its source
// shows (ECMA-376 Part 1, 21.2.2.121 numFmt, sourceLinked): the cell's
// own style's, else its row's, else its column's, else def's; "" for
// General. A style's [Style.ChartFormat] takes over its Format.
func ChartFormat(sh *Sheet, def *Style, rg Range) string {
	st := def
	i := sort.Search(len(sh.Rows), func(i int) bool { return sh.Rows[i].Index >= rg.FirstRow })
	var row *Row
	if i < len(sh.Rows) && sh.Rows[i].Index == rg.FirstRow {
		row = &sh.Rows[i]
	}
	cols := sh.Columns
	j := sort.Search(len(cols), func(j int) bool { return cols[j].Last >= rg.FirstColumn })
	switch c := rowCell(row, rg.FirstColumn); {
	case c != nil && c.Style != nil:
		st = c.Style
	case row != nil && row.Style != nil:
		st = row.Style
	case j < len(cols) && cols[j].First <= rg.FirstColumn && cols[j].Style != nil:
		st = cols[j].Style
	}
	if st == nil {
		return ""
	}
	if st.ChartFormat != "" {
		return st.ChartFormat
	}
	return st.Format
}

// rowCell returns the cell of row at column col, nil for none or a nil
// row.
func rowCell(row *Row, col int) *Cell {
	if row == nil {
		return nil
	}
	for i := range row.Cells {
		if row.Cells[i].Column == col {
			return &row.Cells[i]
		}
		if row.Cells[i].Column > col {
			break
		}
	}
	return nil
}

// chartValue turns a cell's value into a chart point.
func chartValue(c *Cell) chart.Value {
	if c == nil {
		return chart.Value{}
	}
	switch c.Value.Kind {
	case Number, Bool:
		return chart.Num(c.Value.Number)
	case Text, Error:
		return chart.Value{Kind: chart.Text, Text: c.Value.Text}
	case Empty:
	}
	return chart.Value{}
}
