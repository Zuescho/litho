package docx

// condOrder ranks the conditional formats of a table style in the order
// Word lays them over each other, each later one over the earlier
// (MS-OI29500, note a on 17.7.6.6): the whole table, the row bands, the
// column bands, the first and last columns, the first and last rows, then
// the four corner cells. The clause puts the column bands under the row
// bands and the rows under the columns; Word does the reverse.
//
// # Corpus evidence
//
//   - libreoffice/docx ooxmlexport/conditionalstyles-tbllook.docx: in a
//     table banding both rows and columns, whose bands all shade, Word
//     paints the column bands' fills; the header row's fill runs over the
//     band columns, the first and last columns' fills down their rows,
//     each corner its own fill.
var condOrder = [...]string{
	"wholeTable",
	"band1Horz", "band2Horz",
	"band1Vert", "band2Vert",
	"firstCol", "lastCol",
	"firstRow", "lastRow",
	"nwCell", "neCell", "swCell", "seCell",
}

// condPlace is where a cell sits in its table: its row of nrows, its
// first grid column and how many it spans of ncols.
type condPlace struct {
	row, nrows, col, span, ncols int
}

// condRegion is a conditional format that applies to a cell and the edges
// of its region the cell lies on: the row, column, band or corner the
// format covers.
type condRegion struct {
	typ                      string
	top, bottom, left, right bool
}

// condRegions returns the conditional formats that apply to the cell at
// at, in [condOrder], under the table's tblLook and band sizes (17.7.6,
// 17.4.56). A band size of 0 bands nothing. The row bands skip a header
// row, the column bands a first column (17.7.6.5, 17.7.6.7). A corner
// applies only where both its row and its column are on (MS-OI29500, note
// b on 17.4.55).
func condRegions(look tableLook, rowBand, colBand int, at condPlace) []condRegion {
	first, last := at.row == 0, at.row == at.nrows-1
	firstCol, lastCol := at.col == 0, at.col+at.span >= at.ncols
	var out []condRegion
	add := func(typ string, top, bottom, left, right bool) {
		out = append(out, condRegion{typ, top, bottom, left, right})
	}
	add("wholeTable", first, last, firstCol, lastCol)
	if !look.noHBand && rowBand > 0 {
		if b := at.row - boolInt(look.firstRow); b >= 0 {
			add([...]string{"band1Horz", "band2Horz"}[(b/rowBand)%2], b%rowBand == 0, (b+1)%rowBand == 0 || last, firstCol, lastCol)
		}
	}
	if !look.noVBand && colBand > 0 {
		if v := at.col - boolInt(look.firstCol); v >= 0 {
			add([...]string{"band1Vert", "band2Vert"}[(v/colBand)%2], first, last, v%colBand == 0, (v+at.span)%colBand == 0 || lastCol)
		}
	}
	if look.firstCol && firstCol {
		add("firstCol", first, last, true, true)
	}
	if look.lastCol && lastCol {
		add("lastCol", first, last, true, true)
	}
	if look.firstRow && first {
		add("firstRow", true, true, firstCol, lastCol)
	}
	if look.lastRow && last {
		add("lastRow", true, true, firstCol, lastCol)
	}
	for _, c := range [...]struct {
		typ string
		on  bool
	}{
		{"nwCell", look.firstRow && look.firstCol && first && firstCol},
		{"neCell", look.firstRow && look.lastCol && first && lastCol},
		{"swCell", look.lastRow && look.firstCol && last && firstCol},
		{"seCell", look.lastRow && look.lastCol && last && lastCol},
	} {
		if c.on {
			add(c.typ, true, true, true, true)
		}
	}
	return out
}

// rowCondTypes returns, in [condOrder], the conditional formats any cell
// of a row applies: Word sets the vAlign, tcMar and noWrap of a format on
// whole rows, even one of a column or a corner (MS-OI29500, note a on
// 17.7.6.8).
func rowCondTypes(look tableLook, rowBand, colBand, row, nrows int, cells []*cellRef, ncols int) []string {
	on := map[string]bool{}
	for _, c := range cells {
		if c.col >= ncols {
			break
		}
		for _, r := range condRegions(look, rowBand, colBand, condPlace{row, nrows, c.col, min(c.span, ncols-c.col), ncols}) {
			on[r.typ] = true
		}
	}
	var out []string
	for _, typ := range condOrder {
		if on[typ] {
			out = append(out, typ)
		}
	}
	return out
}

// regionBorders returns the cell borders a conditional format's tcBorders
// b give a cell on the edges r names: its top, bottom, left and right
// borders on the region's edges, its insideH and insideV between the
// region's cells (17.7.6.8, 17.4.66). The diagonals apply to every cell.
//
// # Corpus evidence
//
//   - libreoffice/docx ooxmlexport/conditionalstyles-tbllook.docx: a
//     first column whose format states a bottom border, no top and no
//     insideH prints no line between its cells; a header row whose format
//     states no insideV prints no line between its cells, under a table
//     style whose insideV draws one between the other rows' cells.
func regionBorders(b map[string]*borderSpec, r condRegion) map[string]*borderSpec {
	if len(b) == 0 {
		return nil
	}
	out := map[string]*borderSpec{}
	for _, s := range [...]struct {
		side, edge, inside string
		on                 bool
	}{
		{"top", "top", "insideH", r.top},
		{"bottom", "bottom", "insideH", r.bottom},
		{"left", "left", "insideV", r.left},
		{"right", "right", "insideV", r.right},
		{"tl2br", "tl2br", "tl2br", true},
		{"tr2bl", "tr2bl", "tr2bl", true},
	} {
		name := s.inside
		if s.on {
			name = s.edge
		}
		if v := b[name]; v != nil {
			out[s.side] = v
		}
	}
	return out
}

// boolInt returns 1 for true, 0 for false.
func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
