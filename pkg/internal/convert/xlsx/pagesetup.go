package xlsx

import (
	"math"
	"strconv"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/convert/sheet"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
)

// paperSize is a paper's portrait width and height in inches or
// millimetres.
type paperSize struct {
	w, h float64
	mm   bool
}

// paperSizes maps the paperSize codes (ECMA-376 Part 1, 18.3.1.63, the
// table of paper sizes) onto the sizes LibreOffice gives them, which read
// codes 12 and 13 as JIS B4 and B5 and add the Windows codes 50 to 90
// (LibreOffice's msfilter PaperSizeConv). A code the table lacks takes
// the printer's paper ([printerPaper]).
var paperSizes = map[int]paperSize{
	1: {8.5, 11, false}, 2: {8.5, 11, false}, 3: {11, 17, false}, 4: {17, 11, false},
	5: {8.5, 14, false}, 6: {5.5, 8.5, false}, 7: {7.25, 10.5, false}, 8: {297, 420, true},
	9: {210, 297, true}, 10: {210, 297, true}, 11: {148, 210, true}, 12: {257, 364, true},
	13: {182, 257, true}, 14: {8.5, 13, false}, 15: {215, 275, true}, 16: {10, 14, false},
	17: {11, 17, false}, 18: {8.5, 11, false}, 19: {3.875, 8.875, false}, 20: {4.125, 9.5, false},
	21: {4.5, 10.375, false}, 22: {4.75, 11, false}, 23: {5, 11.5, false}, 24: {17, 22, false},
	25: {22, 34, false}, 26: {34, 44, false}, 27: {110, 220, true}, 28: {162, 229, true},
	29: {324, 458, true}, 30: {229, 324, true}, 31: {114, 162, true}, 32: {114, 229, true},
	33: {250, 353, true}, 34: {176, 250, true}, 35: {176, 125, true}, 36: {110, 230, true},
	37: {3.875, 7.5, false}, 38: {3.625, 6.5, false}, 39: {14.875, 11, false}, 40: {8.5, 12, false},
	41: {8.5, 13, false}, 42: {250, 353, true}, 43: {200, 148, true}, 44: {9, 11, false},
	45: {10, 11, false}, 46: {15, 11, false}, 47: {220, 220, true},
	50: {9.5, 12, false}, 51: {9.5, 15, false}, 52: {11.69, 18, false}, 53: {235, 322, true},
	54: {8.5, 11, false}, 55: {210, 297, true}, 56: {9.5, 12, false}, 57: {227, 356, true},
	58: {305, 487, true}, 59: {8.5, 12.69, false}, 60: {210, 330, true}, 61: {148, 210, true},
	62: {182, 257, true}, 63: {322, 445, true}, 64: {174, 235, true}, 65: {201, 276, true},
	66: {420, 594, true}, 67: {297, 420, true}, 68: {322, 445, true}, 69: {200, 148, true},
	70: {105, 148, true}, 75: {11, 8.5, false}, 76: {420, 297, true}, 77: {297, 210, true},
	78: {210, 148, true}, 79: {364, 257, true}, 80: {257, 182, true}, 81: {148, 100, true},
	82: {148, 200, true}, 83: {148, 105, true}, 88: {128, 182, true}, 89: {182, 128, true},
	90: {12, 11, false},
}

// points returns the paper's size in points, through hundredths of a
// millimetre as LibreOffice stores it.
func (p paperSize) points() (w, h float64) {
	unit := 25.4
	if p.mm {
		unit = 1
	}
	return hmmPt(math.Round(p.w * unit * 100)), hmmPt(math.Round(p.h * unit * 100))
}

// hmmPt converts hundredths of a millimetre to points.
func hmmPt(v float64) float64 { return v * 72 / 2540 }

// The page margins of a sheet without pageMargins, or of a margin
// pageMargins leaves out, in inches: Excel's Normal margins (ECMA-376
// Part 1, 18.3.1.62 leaves them to the application), where LibreOffice's
// import gives 0.748 at the sides and 0.984 at the top and the bottom.
// The header and footer distances are Excel's Normal ones, not measured.
//
// # Corpus evidence
//
//   - poi/xlsx: 59746_NoRowNums.xlsx, 64450.xlsx and 66365.xlsx, and
//     libreoffice/xlsx sc/tdf122336.xlsx, sheets without pageMargins,
//     print their first column's text at x 52.8 (0.7 inch and the cell's
//     2.4-point inset) and their first row from y 54 (0.75 inch).
const (
	defaultMarginLR = 0.7
	defaultMarginTB = 0.75
	defaultMarginHF = 0.3
)

// defaultPage is the page setup of a sheet without pageSetup and
// pageMargins on paper w by h, the conversion's default paper, else
// Letter, the paperSize SpreadsheetML defaults to (ECMA-376 Part 1,
// 18.3.1.63): Excel's default margins, a scale of 100, the pages
// numbered down then over and from the previous sheet's.
func defaultPage(w, h float64) sheet.PageSetup {
	p := sheet.PageSetup{Width: w, Height: h, Scale: 100}
	p.Margin[css.Left], p.Margin[css.Right] = marginPt(defaultMarginLR), marginPt(defaultMarginLR)
	p.Margin[css.Top], p.Margin[css.Bottom] = marginPt(defaultMarginTB), marginPt(defaultMarginTB)
	p.HeaderTop, p.FooterBottom = marginPt(defaultMarginHF), marginPt(defaultMarginHF)
	return p
}

// marginPt converts a margin in inches to points through the hundredths
// of a millimetre LibreOffice rounds it to.
func marginPt(in float64) float64 {
	if !numeric.NonNegative(in) {
		return 0
	}
	return hmmPt(math.Round(min(in, maxMarginInches) * 2540))
}

// maxMarginInches caps a margin. Anti-DoS guard, not spec-mandated: a
// margin past the largest page side leaves nothing to print.
const maxMarginInches = 200

// The ranges LibreOffice clamps the print scale and the fit-to-pages
// counts to (ECMA-376 Part 1, 18.3.1.63 scale 10 to 400).
const (
	minScale   = 10
	maxScale   = 400
	maxFitPage = 1000
	maxFirstPg = 9999
)

// pageSetup reads the sheet's printOptions, pageMargins and pageSetup
// (ECMA-376 Part 1, 18.3.1.70, 18.3.1.62, 18.3.1.63) over the defaults.
func (w *sheetReader) pageSetup(root *ooxml.Element) {
	p := &w.sh.Page
	if po := root.Child(nsMain, "printOptions"); po != nil {
		p.GridLines = boolAttr(po, "gridLines")
		p.Headings = boolAttr(po, "headings")
		p.CenterHorizontally = boolAttr(po, "horizontalCentered")
		p.CenterVertically = boolAttr(po, "verticalCentered")
	}
	if pm := root.Child(nsMain, "pageMargins"); pm != nil {
		for _, m := range []struct {
			name string
			def  float64
			to   *float64
		}{
			{"left", defaultMarginLR, &p.Margin[css.Left]},
			{"right", defaultMarginLR, &p.Margin[css.Right]},
			{"top", defaultMarginTB, &p.Margin[css.Top]},
			{"bottom", defaultMarginTB, &p.Margin[css.Bottom]},
			{"header", defaultMarginHF, &p.HeaderTop},
			{"footer", defaultMarginHF, &p.FooterBottom},
		} {
			v := m.def
			if f, err := strconv.ParseFloat(attr(pm, m.name), 64); err == nil {
				v = f
			}
			*m.to = marginPt(v)
		}
	}
	ps := root.Child(nsMain, "pageSetup")
	if w.fitToPage {
		p.Scale = 0
		p.FitWidth = max(0, min(intAttr(ps, "fitToWidth", 1), maxFitPage))
		p.FitHeight = max(0, min(intAttr(ps, "fitToHeight", 1), maxFitPage))
	} else if s := intAttr(ps, "scale", 100); s > 0 {
		p.Scale = max(minScale, min(s, maxScale))
	}
	if ps == nil {
		return
	}
	landscape := attr(ps, "orientation") == "landscape"
	if _, printer := ps.Attr("usePrinterDefaults"); printer {
		p.Width, p.Height = paperSizes[printerPaper].points()
	} else {
		code := intAttr(ps, "paperSize", 1)
		size, ok := paperSizes[code]
		if !ok {
			size = paperSizes[printerPaper]
		}
		pw, ph := size.points()
		if code >= 1 && code <= lastPaperCode && !webPapers[code] {
			pw, ph = w.r.paperW, w.r.paperH
		}
		if cw, ok := paperMeasure(attr(ps, "paperWidth")); ok {
			if chh, ok := paperMeasure(attr(ps, "paperHeight")); ok {
				pw, ph = cw, chh
			}
		}
		p.Width, p.Height = pw, ph
	}
	if landscape {
		p.Width, p.Height = p.Height, p.Width
	}
	if attr(ps, "pageOrder") == "overThenDown" {
		p.Order = sheet.OverThenDown
	}
	p.Draft = boolAttr(ps, "draft")
	p.BlackAndWhite = boolAttr(ps, "blackAndWhite")
	p.Notes = cellComments(ps)
	// ECMA-376 Part 1, 18.18.60 ST_PrintError; "displayed", the default,
	// and any other value print the error.
	switch attr(ps, "errors") {
	case "blank":
		p.Errors = sheet.ErrorsBlank
	case "dash":
		p.Errors = sheet.ErrorsDash
	case "NA":
		p.Errors = sheet.ErrorsNA
	}
	if boolAttr(ps, "useFirstPageNumber") {
		p.FirstPageNumber = max(0, min(intAttr(ps, "firstPageNumber", 1), maxFirstPg))
	}
}

// webPapers are the paperSize codes Excel prints on the paper they name
// (ECMA-376 Part 1, 18.3.1.63): the codes whose paper, as the table gives
// it, is one of Letter, Tabloid, Legal, Statement, Executive, A3, A4, A5,
// B4 (JIS) and B5 (JIS), portrait. Excel prints any other code from 1 to
// lastPaperCode on the paper of a sheet that names none, the conversion's
// default paper, else Letter, in the orientation the sheet names: the
// envelopes, the postcards, A2, A6, the rotated papers and the extra
// sizes among them.
//
// # Corpus evidence
//
//   - litho/xlsx: paper_sizes prints its sheets of codes 1, 3, 5, 8, 9, 11
//     and 13 on their papers, and those of Envelope #10 (20), Envelope DL
//     (27), Japanese double postcard (43) and A6 (70) on Letter, in the
//     orientation they name; options_paper_fit_ref prints Statement (6)
//     and paper-grid-executive-portrait and -landscape Executive (7).
//   - probe, xlsx: one portrait sheet a code prints 2, 10, 12, 17, 18, 55
//     (A4 transverse) and 67 (A3 transverse) on their papers, and 4, 14
//     to 16, 19, 24 to 26, 28 to 31, 33 to 35, 37, 39 to 42, 44, 47, 50,
//     52, 60, 63, 66 (A2), 75, 77 (A4 rotated) and 118 on Letter. Codes
//     54, 61 and 62 (Letter, A5 and B5 transverse) are not measured: they
//     name a portrait paper of the list, as 55 and 67 do.
var webPapers = map[int]bool{
	1: true, 2: true, 3: true, 5: true, 6: true, 7: true, 8: true, 9: true, 10: true,
	11: true, 12: true, 13: true, 17: true, 18: true, 54: true, 55: true, 61: true,
	62: true, 67: true,
}

// lastPaperCode is the highest paperSize code Excel was measured to print
// on the default paper (118, PRC Envelope #10 rotated); a code past it,
// or 0, prints on printerPaper.
const lastPaperCode = 118

// printerPaper is the paper code Excel prints on when a page setup leaves
// the paper to the printer: a pageSetup with usePrinterDefaults, either
// value, or a paperSize of 0 or past lastPaperCode (ECMA-376 Part 1,
// 18.3.1.63 lists codes from 1). The printer of Office for the web prints on A4, whatever
// the account's paper.
//
// # Corpus evidence
//
//   - libreoffice/xlsx: sc/check-boolean.xlsx, sc/colorscale.xlsx,
//     sc/empty.xlsx and seven more, whose pageSetup names paperSize 1 with
//     usePrinterDefaults false, print on A4, and every pageSetup naming
//     paperSize 1 without it (14) on Letter.
//   - poi/xlsx: 47504.xlsx, SampleSS.xlsx, Formatting.xlsx and five more,
//     with paperSize 0, print on A4.
const printerPaper = 9

// paperMeasure parses a paperWidth or paperHeight (ECMA-376 Part 1,
// 22.9.2.15 ST_PositiveUniversalMeasure, "210mm") into points, false for
// anything else or a size off the page range.
func paperMeasure(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false
	}
	v, ok := ooxml.Measure(s, 0)
	if !ok || v <= 0 || v > office.MaxPageSide {
		return 0, false
	}
	return v, true
}
