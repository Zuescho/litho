package sheet

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// marginsOf returns the margins of all four sides, v points each.
func marginsOf(v float64) office.PageMargins {
	return office.PageMargins{Points: [4]float64{v, v, v, v}, Set: [4]bool{true, true, true, true}}
}

// headed returns [grid150] with a one-line header and footer, the header 10
// points from the edge under rules' margins.
func headed(excel bool) *Document {
	sh := grid150(a4())
	sh.Page.HeaderTop, sh.Page.FooterBottom = 10, 10
	sh.HeaderFooter.Odd.Header = [3][]Span{{{Text: "HEAD"}}}
	sh.HeaderFooter.Odd.Footer = [3][]Span{{{Text: "FOOT"}}}
	doc := newDoc(sh)
	if excel {
		doc = excelDoc(sh)
	}
	return doc
}

// TestMargins_Scaled holds a margin the caller gives whole at any scale:
// the first cell starts at it, where Calc shrinks the header's room in the
// file's own margin with the sheet.
func TestMargins_Scaled(t *testing.T) {
	for _, excel := range []bool{false, true} {
		doc := headed(excel)
		sh := doc.Sheets[0]
		b := newBuilder(context.Background(), doc, pinnedFonts(t), office.Options{Margins: marginsOf(100), FitToPages: office.PageFit{Wide: 1}})
		sp := b.planOf(t, 0, sh)
		if sp.zoom >= 1 || len(sp.pages) == 0 {
			t.Fatalf("Excel's rules %t: zoom %v on %d pages, want a shrunk sheet", excel, sp.zoom, len(sp.pages))
		}
		ox, oy := cellsOrigin(sp.pages[0], 0, 0)
		if !near(ox, 100, 1.5) || !near(oy, 100, 1.5) {
			t.Errorf("Excel's rules %t: the cells start at %v, %v, want 100", excel, ox, oy)
		}
	}
}

// TestMargins_HeaderPictures checks that a header picture the file's margin
// holds pushes the cells, and that one that lies under them in the file, a
// watermark, stays there.
func TestMargins_HeaderPictures(t *testing.T) {
	for _, tc := range []struct {
		name   string
		height float64
		want   float64
	}{
		{"logo", 20, 20},
		{"watermark", 400, 5},
	} {
		sh := &Sheet{Name: "S", Rows: []Row{{Index: 0, Cells: []Cell{textCell(0, "cell", nil)}}}}
		doc := excelDoc(sh)
		sh.Page.Margin, sh.Page.HeaderTop = [4]float64{54, 54, 54, 54}, 20
		sh.HeaderFooter.Odd.Header = [3][]Span{{{Picture: &HeaderPicture{Width: 30, Height: tc.height, Picture: &layout.Picture{Width: 30, Height: tc.height, Source: &typeset.ImageSource{Width: 1, Height: 1}}}}}}
		b := newBuilder(context.Background(), doc, pinnedFonts(t), office.Options{Margins: marginsOf(5)})
		sp := b.planOf(t, 0, sh)
		if _, top := sp.band(css.Top, 1); !near(top, tc.want, 0.5) {
			t.Errorf("%s: the cells start %v points down, want %v", tc.name, top, tc.want)
		}
	}
}

// TestFitToPages_SmallestScale checks that a sheet that needs less than the
// smallest scale prints at it, on more pages, and warns.
func TestFitToPages_SmallestScale(t *testing.T) {
	sh := grid150(a4())
	sh.DefaultColumnWidth = 900
	doc := newDoc(sh)
	b := newBuilder(context.Background(), doc, pinnedFonts(t), office.Options{FitToPages: office.PageFit{Wide: 1}})
	sp := b.planOf(t, 0, sh)
	if !near(sp.zoom, float64(minZoom)/100, 1e-9) || len(sp.pages) < 2 {
		t.Errorf("zoom %v on %d pages, want the smallest on several", sp.zoom, len(sp.pages))
	}
	if !slices.ContainsFunc(b.warnings, func(w typeset.Warning) bool {
		return w.Code == warn.PageSetupUnsupported && strings.Contains(w.Message, "does not fit the pages asked for")
	}) {
		t.Errorf("warnings %v, want the fit that does not hold", b.warnings)
	}
}

// TestFitToPages_WideColumn checks a column wider than the page: it shrinks
// a sheet the caller fits across, under both rules, and one its file fits
// under Excel's, and is cut in one its file fits under Calc's.
//
// # Corpus evidence
//
//   - probe, ods: a flat ODS sheet of one column of 30 cm on A4, its page
//     style set to one page across in LibreOffice, prints at 100% on one
//     page, the column cut at the margin.
func TestFitToPages_WideColumn(t *testing.T) {
	for _, tc := range []struct {
		excel, asked, small bool
	}{{false, false, false}, {false, true, true}, {true, false, true}, {true, true, true}} {
		sh := &Sheet{Name: "S", Rows: []Row{{Index: 0, Cells: []Cell{textCell(0, "cell", nil)}}}}
		doc := newDoc(sh)
		if tc.excel {
			doc = excelDoc(sh)
		}
		sh.DefaultColumnWidth = 850
		opts := office.Options{FitToPages: office.PageFit{Wide: 1}}
		if !tc.asked {
			opts.FitToPages = office.PageFit{}
			sh.Page.Scale, sh.Page.FitWidth = 0, 1
		}
		b := newBuilder(context.Background(), doc, pinnedFonts(t), opts)
		if sp := b.planOf(t, 0, sh); (sp.zoom < 0.7) != tc.small || len(sp.pages) != 1 {
			t.Errorf("Excel's rules %t, fit asked %t: zoom %v on %d pages, want a shrunk page %t", tc.excel, tc.asked, sp.zoom, len(sp.pages), tc.small)
		}
	}
}

// TestMargins_NoRoomAtTheScale checks the error of a header that, with the
// margins the caller gives, leaves the cells no room.
func TestMargins_NoRoomAtTheScale(t *testing.T) {
	doc := headed(false)
	m := marginsOf(0)
	m.Points[css.Top] = doc.Sheets[0].Page.Height - 8
	_, err := newBuilder(context.Background(), doc, pinnedFonts(t), office.Options{Margins: m}).planSheet(0, doc.Sheets[0])
	if !errors.Is(err, typeset.ErrInvalidOptions) {
		t.Errorf("error %v, want typeset.ErrInvalidOptions", err)
	}
}

// TestHFBand_Need checks the room a header takes at half the scale: whole
// when it does not print at the sheet's scale, its text alone shrunk past
// the inset when it does.
func TestHFBand_Need(t *testing.T) {
	for _, tc := range []struct {
		name string
		band hfBand
		want float64
	}{
		{"none", hfBand{inset: 1}, 0},
		{"own scale", hfBand{inset: 1, text: 20}, 21},
		{"sheet's scale", hfBand{inset: 1, text: 20, scaled: true}, 11},
		{"taller picture", hfBand{inset: 1, text: 20, picture: 60, scaled: true}, 30},
	} {
		if got := tc.band.need(0.5); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

// TestFitToPages_OfTheFile checks a sheet its file fits to pages: a manual
// break adds no page in the direction fitted, and each print range prints at
// its own scale under Calc's rules, all at the smallest under Excel's.
//
// # Corpus evidence
//
//   - probe, ods: four columns by 60 rows with manual breaks before rows
//     11, 21 and 31, set to one page down in LibreOffice, print on one page.
//   - probe, ods: print ranges of 20 columns by 10 rows and of 2 columns by
//     11, set to one page across in LibreOffice, print the first at 38% and
//     the second at 100%.
func TestFitToPages_OfTheFile(t *testing.T) {
	for _, excel := range []bool{false, true} {
		rules := func(sh *Sheet) *Document {
			if excel {
				return excelDoc(sh)
			}
			return newDoc(sh)
		}
		broken := grid150(a4())
		broken.Page.Scale, broken.Page.FitHeight, broken.Page.RowBreaks = 0, 1, []int{10, 20, 30}
		doc := rules(broken)
		if sp := newBuilder(context.Background(), doc, pinnedFonts(t), office.Options{}).planOf(t, 0, broken); len(sp.cuts) != 1 || len(sp.cuts[0].rows) != 1 {
			t.Errorf("Excel's rules %t: a sheet fitted to one page down with breaks is cut into %d row bands, want 1", excel, len(sp.cuts[0].rows))
		}

		ranges := grid150(a4())
		ranges.Page.Scale, ranges.Page.FitWidth = 0, 1
		ranges.Page.PrintAreas = []Range{{LastRow: 9, LastColumn: 30}, {LastRow: 9, LastColumn: 0}}
		doc = rules(ranges)
		sp := newBuilder(context.Background(), doc, pinnedFonts(t), office.Options{}).planOf(t, 0, ranges)
		if len(sp.pages) < 2 {
			t.Fatalf("Excel's rules %t: %d pages, want one a print range at least", excel, len(sp.pages))
		}
		first, last := sp.pages[0].zoom(), sp.pages[len(sp.pages)-1].zoom()
		if first >= 1 || (last == 1) == excel || excel && first != last {
			t.Errorf("Excel's rules %t: print ranges at %v and %v", excel, first, last)
		}
	}
}
