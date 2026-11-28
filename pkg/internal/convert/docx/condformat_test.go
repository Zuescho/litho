package docx

import (
	"strconv"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
)

// TestTables_ConditionalFormats locks the conditional formatting of a
// table style as Word lays it out: its order, the corners, the tblLook a
// table states or Word assumes, the band sizes, the borders of a region
// and the row-wide cell alignment.
func TestTables_ConditionalFormats(t *testing.T) {
	t.Parallel()
	fill := func(typ, hex, extra string) string {
		return `<w:tblStylePr w:type="` + typ + `"><w:tcPr>` + extra + `<w:shd w:val="clear" w:fill="` + hex + `"/></w:tcPr></w:tblStylePr>`
	}
	style := func(bands string) string {
		return stylesPart(`<w:style w:type="table" w:styleId="Banded"><w:tblPr>` + bands + `</w:tblPr>` +
			fill("band1Horz", "110000", "") + fill("band2Horz", "220000", "") +
			fill("band1Vert", "001100", "") + fill("band2Vert", "002200", "") +
			fill("firstCol", "000011", `<w:tcBorders><w:bottom w:val="single" w:sz="8"/><w:insideH w:val="nil"/></w:tcBorders><w:vAlign w:val="center"/>`) +
			fill("firstRow", "000022", "") + fill("lastRow", "000033", "") +
			fill("nwCell", "AA0000", "") + fill("swCell", "BB0000", "") + `</w:style>`)
	}
	sized := `<w:tblStyleRowBandSize w:val="1"/><w:tblStyleColBandSize w:val="1"/>`
	table := func(look string) string {
		row := func(r int) string {
			out := `<w:tr>`
			for c := range 3 {
				out += `<w:tc><w:p><w:r><w:t>r` + strconv.Itoa(r) + `c` + strconv.Itoa(c) + `</w:t></w:r></w:p></w:tc>`
			}
			return out + `</w:tr>`
		}
		return `<w:tbl><w:tblPr><w:tblStyle w:val="Banded"/>` + look + `</w:tblPr><w:tblGrid><w:gridCol w:w="1000"/><w:gridCol w:w="1000"/><w:gridCol w:w="1000"/></w:tblGrid>` +
			row(0) + row(1) + row(2) + row(3) + `</w:tbl>`
	}
	cells := func(bands, look string) map[string]*css.Style {
		b := build(t, table(look), map[string]string{"word/styles.xml": style(bands)})
		out := map[string]*css.Style{}
		for _, c := range role(b.root, "TD") {
			out[textOf(c)] = c.Style
		}
		return out
	}
	hex := func(st *css.Style) string {
		c := st.BackgroundColor
		if c.A == 0 {
			return "none"
		}
		return strconv.FormatInt(int64(c.R*255+0.5)<<16|int64(c.G*255+0.5)<<8|int64(c.B*255+0.5), 16)
	}
	for _, tc := range []struct {
		name, bands, look string
		want              map[string]string
	}{
		// Column bands over row bands, the first column over both, the
		// header row over the columns, a corner over the rows; no last
		// row, so no bottom-left corner.
		{"both bands", sized, `<w:tblLook w:firstRow="1" w:firstColumn="1" w:lastRow="0" w:noHBand="0" w:noVBand="0"/>`, map[string]string{
			"r0c0": "aa0000", "r0c1": "22", "r1c0": "11", "r1c1": "1100", "r1c2": "2200", "r3c0": "11", "r3c1": "1100",
		}},
		// No tblLook: a header row, a first column and row bands.
		{"no look", sized, ``, map[string]string{
			"r0c1": "22", "r1c1": "110000", "r2c1": "220000", "r1c0": "11",
		}},
		// The attributes win over val, which Word reads only without them.
		{"attributes over val", sized, `<w:tblLook w:val="0020" w:lastRow="1" w:noVBand="1"/>`, map[string]string{
			"r0c1": "110000", "r3c1": "33", "r3c0": "33",
		}},
		{"val alone", sized, `<w:tblLook w:val="00E0"/>`, map[string]string{
			"r0c1": "22", "r3c0": "bb0000", "r1c1": "1100",
		}},
		// No band size stated: no bands.
		{"no band size", ``, `<w:tblLook w:firstRow="1" w:firstColumn="0" w:noHBand="0" w:noVBand="0"/>`, map[string]string{
			"r1c1": "none", "r0c1": "22",
		}},
	} {
		got := cells(tc.bands, tc.look)
		for cell, want := range tc.want {
			if st := got[cell]; st == nil || hex(st) != want {
				t.Errorf("%s: %s fill %v, want %s", tc.name, cell, st, want)
			}
		}
	}
	got := cells(sized, `<w:tblLook w:firstRow="1" w:firstColumn="1" w:noHBand="0" w:noVBand="0"/>`)
	// The first column's bottom border closes the column, its insideH
	// (nil) parts its cells.
	if b := got["r1c0"].Border[css.Bottom]; b.Style != css.BorderNone && b.Width > 0 {
		t.Errorf("first column inside border %+v, want none", b)
	}
	if b := got["r3c0"].Border[css.Bottom]; b.Style == css.BorderNone || b.Width != 1 {
		t.Errorf("first column bottom border %+v, want 1 pt", b)
	}
	// The first column's vAlign centres every cell of its rows.
	for _, c := range []string{"r1c0", "r1c2", "r3c1"} {
		if got[c].VerticalAlign.Kind != css.Middle {
			t.Errorf("%s vertical align %v, want middle", c, got[c].VerticalAlign)
		}
	}
}
