package ods

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	imgcolor "image/color"
	_ "image/gif"  // registers GIF with image.Decode
	_ "image/jpeg" // registers JPEG with image.Decode
	_ "image/png"  // registers PNG with image.Decode
	"strings"

	_ "golang.org/x/image/bmp"  // registers BMP with image.Decode
	_ "golang.org/x/image/tiff" // registers TIFF with image.Decode

	"github.com/gotenberg/litho/pkg/internal/chart"
	"github.com/gotenberg/litho/pkg/internal/convert/sheet"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/imagefile"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/metafile"
	"github.com/gotenberg/litho/pkg/internal/odf"
	"github.com/gotenberg/litho/pkg/internal/svg"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// maxShapeGroupDepth bounds the nesting of draw:g shape groups read at
// [limits.MaxSourceGroupDepth], which says why: [reader.drawing] walks
// them recursively.
const maxShapeGroupDepth = limits.MaxSourceGroupDepth

// picResult is one decoded picture, nil when it is not drawn.
type picResult struct {
	pic *layout.Picture
	// pdfErr, set when pic is nil, is why an embedded PDF file does not
	// draw: its frame then draws its replacement picture.
	pdfErr error
}

// drawing reads a shape of a table:shapes element (at nil: placed from
// the sheet's origin) or of a cell (ODF 1.3, Part 3, 9.2.4 and 10.4): a
// draw:frame with a picture or a chart becomes a drawing, a drawing shape
// a drawing of its geometry ([reader.shape]), a text box its text
// ([reader.textBox]). A cell's frame is anchored
// to its cell, its svg:x and svg:y being from the cell's corner as Calc
// reads them, and its table:end-cell-address, end-x and end-y anchor its
// bottom-right corner; a picture under a draw:transform is drawn turned
// and skewed as the transform asks. depth is the number of draw:g groups
// around el; the content of a group nested past [maxShapeGroupDepth] is
// left out, with a warning.
func (r *reader) drawing(ts *tableState, el *odf.Element, at *sheet.Anchor, depth int) {
	if !el.Is(odf.NSDraw, "frame") {
		switch {
		case el.Is(odf.NSDraw, "g"):
			if depth >= maxShapeGroupDepth {
				r.warn("group-depth", warn.LimitReached, warn.Omitted, fmt.Sprintf("shape groups nested past %d levels are not drawn", maxShapeGroupDepth))
				return
			}
			for _, c := range el.Children {
				if !c.IsText() {
					r.drawing(ts, c, at, depth+1)
				}
			}
		case el.Is(odf.NSDraw, "control"):
			r.control(ts, el, at)
		case shapeElement(el):
			r.shape(ts, el, at)
		default:
			r.warn("shapes", warn.ContentUnsupported, warn.Omitted, "drawing shapes of this kind are not drawn")
		}
		return
	}
	if r.drawings >= maxDrawings {
		r.warn("too-many-drawings", warn.LimitReached, warn.Omitted, fmt.Sprintf("pictures and charts past %d are not drawn", maxDrawings))
		return
	}
	d := sheet.Drawing{Name: el.A(odf.NSDraw, "name"), Alt: odf.Describe(el), Decorative: r.decorative(el), Unbounded: true}
	if obj := el.Child(odf.NSDraw, "object"); obj != nil {
		if pic, alt, ok := r.formula(obj); ok {
			d.Picture, d.Formula = pic, pic != nil
			if d.Alt == "" {
				d.Alt = alt
			}
		} else {
			d.Chart = r.object(obj)
		}
	}
	if d.Chart == nil && !d.Formula {
		img := el.Child(odf.NSDraw, "image")
		if img == nil {
			if tb := el.Child(odf.NSDraw, "text-box"); tb != nil {
				r.textBox(ts, el, tb, at)
			} else if el.Child(odf.NSDraw, "object") == nil && el.Child(odf.NSDraw, "object-ole") != nil {
				r.warn("ole-objects", warn.ContentUnsupported, warn.Omitted, "embedded OLE objects are not drawn")
			}
			return
		}
		// A frame whose picture is not drawn, linked from outside the
		// package or in a format litho does not read, keeps its place:
		// Calc prints the pages it covers ([sheet.Drawing.Picture] nil).
		d.Picture = r.framePicture(el)
	}
	x, _ := odf.Length(el.A(odf.NSSVG, "x"))
	y, _ := odf.Length(el.A(odf.NSSVG, "y"))
	w, okW := odf.Length(el.A(odf.NSSVG, "width"))
	h, okH := odf.Length(el.A(odf.NSSVG, "height"))
	if !okW || !okH || w <= 0 || h <= 0 {
		if d.Picture == nil {
			return
		}
		w, h = d.Picture.Width, d.Picture.Height
	}
	d.Width, d.Height = w, h
	if tr := el.A(odf.NSDraw, "transform"); tr != "" && d.Picture != nil {
		r.transformedPicture(ts, el, at, d.Picture, tr, w, h)
		return
	}
	if at == nil {
		d.Absolute, d.X, d.Y = true, max(x, 0), max(y, 0)
	} else {
		d.From = sheet.Anchor{Row: at.Row, Column: at.Column, DX: max(x, 0), DY: max(y, 0)}
		if end, ok := cellRef(el.A(odf.NSTable, "end-cell-address")); ok {
			ex, _ := odf.Length(el.A(odf.NSTable, "end-x"))
			ey, _ := odf.Length(el.A(odf.NSTable, "end-y"))
			d.To = &sheet.Anchor{Row: end.row, Column: end.col, DX: max(ex, 0), DY: max(ey, 0)}
		}
	}
	r.drawings++
	ts.sh.Drawings = append(ts.sh.Drawings, d)
	ts.order = append(ts.order, stackKeyOf(el))
}

// object returns the chart a draw:object embeds (ODF 1.3, Part 3,
// 10.4.6): the object directory its xlink:href names whose manifest media
// type is a chart's, or the inline office:document of a flat document
// that says it is one; nil for any other object, whose replacement
// picture, a sibling draw:image, is drawn instead.
func (r *reader) object(obj *odf.Element) *chart.Chart {
	if inline := obj.Child(odf.NSOffice, "document"); inline != nil {
		if inline.A(odf.NSOffice, "mimetype") == odf.MimeChart {
			return r.chartOf("", inline)
		}
		return nil
	}
	dir := strings.TrimSuffix(strings.TrimPrefix(obj.A(odf.NSXLink, "href"), "./"), "/")
	if dir == "" || strings.Contains(dir, "://") {
		return nil
	}
	if r.pkg.MediaType(dir+"/") == odf.MimeChart || r.pkg.MediaType(dir) == odf.MimeChart {
		return r.chartOf(dir, nil)
	}
	return nil
}

// chartOf reads the chart document of a draw:object: the package
// directory dir, or, for a flat document, its inline office:document;
// nil with a warning when it does not parse. The chart's warnings become
// the document's, and its series read the sheets' cells through
// [reader.rangeValues] when the chart holds no data table of its own.
func (r *reader) chartOf(dir string, inline *odf.Element) *chart.Chart {
	var (
		c   *chart.Chart
		err error
	)
	if inline != nil {
		c, err = odf.ChartFromDocument(r.ctx, inline, inline)
	} else {
		c, err = odf.ParseChart(r.ctx, r.pkg, dir)
	}
	if err != nil {
		if r.stop(err) {
			return nil
		}
		r.warn("chart-malformed", warn.PartMalformed, warn.Omitted, "a chart does not parse and is left out: "+err.Error())
		return nil
	}
	for _, w := range c.Warnings {
		r.warn(chartWarning(w.Code), w.Code, w.Effect, w.Message)
	}
	c.Resolver = func(ref string) []chart.Value {
		return r.chartData(chartRange{ref: ref, resolver: true}, func() []chart.Value { return r.rangeValues(ref) })
	}
	visible := c.VisibleOnly
	c.Cells = func(ref string) []chart.Value {
		return r.chartData(chartRange{ref: ref, visible: visible}, func() []chart.Value { return r.liveValues(ref, visible) })
	}
	c.CellGrid = func(ref string) [][]chart.Value {
		return r.chartGrid(chartRange{ref: ref, visible: visible}, func() [][]chart.Value { return r.liveGrid(ref, visible) })
	}
	c.OmitHidden = visible
	c.Locale = r.locale
	r.linked = append(r.linked, linkedChart{chart: c, visible: visible})
	if c.PivotSource != "" {
		r.pivots = append(r.pivots, c)
	}
	return c
}

// chartRange names what a chart reads from the cells: the cell range
// address ref through [reader.liveValues] or [reader.liveGrid] under
// visible, or through [reader.rangeValues] when resolver is set.
type chartRange struct {
	ref               string
	visible, resolver bool
}

// chartValueCost is what one value a chart reads from the cells costs the
// conversion's budget, as the chart reader charges the values of a
// chart's table: the value, 32 bytes on a 64-bit platform, and what
// drawing its point holds while the chart is drawn.
const chartValueCost = 64

// chartData returns the values read gives for the chart range k, read
// once for every chart that names it and charged to the conversion's
// budget at chartValueCost a value for as long as the document is
// converted: a chart reads its series' ranges each time it is drawn and
// described, so 255 series of one column of 32,000 cells would otherwise
// hold 8 million values a time, uncharged. A range whose values the
// budget cannot hold reads none, and the refusal stops the conversion.
func (r *reader) chartData(k chartRange, read func() []chart.Value) []chart.Value {
	if v, ok := r.chartCells[k]; ok {
		return v
	}
	v := read()
	if !limits.BudgetFrom(r.ctx).Take(int64(len(v)), chartValueCost, "chart data") {
		v = nil
	}
	if r.chartCells == nil {
		r.chartCells = make(map[chartRange][]chart.Value)
	}
	r.chartCells[k] = v
	return v
}

// chartGrid is [reader.chartData] for the rows of a range of several
// columns.
func (r *reader) chartGrid(k chartRange, read func() [][]chart.Value) [][]chart.Value {
	if v, ok := r.chartGrids[k]; ok {
		return v
	}
	v := read()
	var n int64
	for _, row := range v {
		n += int64(len(row))
	}
	if !limits.BudgetFrom(r.ctx).Take(n, chartValueCost, "chart data") {
		v = nil
	}
	if r.chartGrids == nil {
		r.chartGrids = make(map[chartRange][][]chart.Value)
	}
	r.chartGrids[k] = v
	return v
}

// linkedChart is a chart whose linked value axes wait for the sheets
// ([reader.linkAxisFormats]), visible its chart:include-hidden-cells
// false.
type linkedChart struct {
	chart   *chart.Chart
	visible bool
}

// linkAxisFormats sets the format of each value axis of c linked to its
// source's (ODF 1.3, Part 3, 20.20 chart:link-data-style-to-source) as
// Calc formats it from the cells: the format most of the axis's series
// hold, a series' the format of its first value cell, a series none of
// whose values shows, its cells all hidden under visible, holding
// General; General wins a tie with another format, and of two others the
// first series' wins. An axis of a percent-stacked group takes Calc's
// percent format, 0%, whatever the cells hold (chart2's
// ExplicitValueProvider::getExplicitNumberFormatKeyForAxis, for a scale of
// AxisType PERCENT).
//
// # Corpus evidence
//
//   - libreoffice/ods sc/tdf121612.ods: the value axis of a percent-stacked
//     area chart over currency cells, linked to its source, prints 0% to
//     100% in LibreOffice.
//   - probe, ods: chart2/tdf146463.ods, fourteen series a row in currency
//     cells, with 1, 2, 3, 4 and 7 rows left visible by the filter prints
//     its value axis in General (43.5, 500); with 8, 9, 10, 12, 13 and 14
//     in its currency format (600.00 €).
func (r *reader) linkAxisFormats(c *chart.Chart, visible bool) {
	for i, a := range c.Axes {
		if a == nil || !a.SourceLinked || a.Kind != chart.ValueAxis {
			continue
		}
		if percentAxis(c, i) {
			a.Format = "0%"
			continue
		}
		counts := map[string]int{}
		var order []string
		for _, g := range c.Groups {
			if g.YAxis != i {
				continue
			}
			for _, s := range g.Series {
				if s.Values.Ref == "" {
					continue
				}
				code, ok := r.seriesFormat(s.Values.Ref, visible)
				if !ok {
					continue
				}
				if counts[code] == 0 {
					order = append(order, code)
				}
				counts[code]++
			}
		}
		if len(order) == 0 {
			continue
		}
		best := order[0]
		for _, code := range order[1:] {
			if counts[code] > counts[best] || counts[code] == counts[best] && code == "" {
				best = code
			}
		}
		if best == "" {
			best = "General"
		}
		a.Format = best
	}
}

// percentAxis reports whether a percent-stacked group of c is drawn
// against its axis i.
func percentAxis(c *chart.Chart, i int) bool {
	for _, g := range c.Groups {
		if g.YAxis == i && g.Grouping == chart.PercentStacked {
			return true
		}
	}
	return false
}

// seriesFormat returns the format of the first cell of the range ref, ""
// for General, or "" when visible leaves none of its values in view;
// false when ref names no cells of the document.
func (r *reader) seriesFormat(ref string, visible bool) (string, bool) {
	sh, rg, ok := r.cellRange(ref)
	if !ok {
		return "", false
	}
	if visible && len(sheet.ChartVisibleValues(sh, rg)) == 0 {
		return "", true
	}
	return sheet.ChartFormat(sh, &r.doc.Default, rg), true
}

// liveValues returns the values of the cells the cell range address ref
// names, as Calc draws a chart from its cells whatever the chart's table
// caches, without the cells of hidden and filtered rows and columns when
// visible is set (ODF 1.3, Part 3, 19.15 chart:include-hidden-cells
// false); nil for an address [reader.rangeValues] does not read, or one
// spanning rows and columns both.
//
// # Corpus evidence
//
//   - libreoffice/ods: chart2/multilevelcat.ods and chart2/tdf136011.ods
//     name their categories by two columns, A2:B7 and A2:B10: the chart's
//     table caches them as the levels Calc draws.
func (r *reader) liveValues(ref string, visible bool) []chart.Value {
	sh, rg, ok := r.cellRange(ref)
	if !ok || rg.LastRow > rg.FirstRow && rg.LastColumn > rg.FirstColumn {
		// A range of rows and columns both holds categories of several
		// levels, which the chart's table caches as their innermost level.
		return nil
	}
	if visible {
		if out := sheet.ChartVisibleValues(sh, rg); out != nil {
			return out
		}
		return []chart.Value{}
	}
	return sheet.ChartValues(sh, rg)
}

// liveGrid returns the cells of the range ref of rows and columns row by
// row, as Calc reads categories of several levels; nil when ref names no
// cells of the document, or, under visible, when the range hides some of
// its rows or columns, whose categories Calc leaves out of its levels too.
func (r *reader) liveGrid(ref string, visible bool) [][]chart.Value {
	sh, rg, ok := r.cellRange(ref)
	if !ok {
		return nil
	}
	rows, cols := rg.LastRow-rg.FirstRow+1, rg.LastColumn-rg.FirstColumn+1
	if rows > chart.MaxPoints || cols > chart.MaxPoints {
		// A chart reads at most chart.MaxPoints cells; rows*cols stays
		// under 2^31 below it.
		return nil
	}
	vals := sheet.ChartValues(sh, rg)
	if len(vals) != rows*cols || visible && len(sheet.ChartVisibleValues(sh, rg)) != len(vals) { // fits int: rows, cols <= chart.MaxPoints (32,000), checked at line 396
		return nil
	}
	out := make([][]chart.Value, rows)
	for i := range out {
		out[i] = vals[i*cols : (i+1)*cols]
	}
	return out
}

// rangeValues returns the values of the cells the cell range address ref
// names (ODF 1.3, Part 3, 9.2.2 and 19.67: "Sheet1.B2:Sheet1.B5", the
// second cell taking the first's table when it names none), as
// sheet.ChartValues reads them; nil when the address does not parse or
// names no sheet of the document.
func (r *reader) rangeValues(ref string) []chart.Value {
	sh, rg, ok := r.cellRange(ref)
	if !ok {
		return nil
	}
	return sheet.ChartValues(sh, rg)
}

// cellRange returns the sheet and the cells a cell range address names,
// false when it does not parse or names no sheet of the document.
func (r *reader) cellRange(ref string) (*sheet.Sheet, sheet.Range, bool) {
	a, b, two := strings.Cut(ref, ":")
	from, ok := cellRef(a)
	if !ok || from.whole {
		return nil, sheet.Range{}, false
	}
	to := from
	if two {
		if to, ok = cellRef(b); !ok || to.whole {
			return nil, sheet.Range{}, false
		}
	}
	name := tableName(a)
	for _, sh := range r.doc.Sheets {
		if sh.Name == name {
			return sh, sheet.Range{FirstRow: min(from.row, to.row), FirstColumn: min(from.col, to.col), LastRow: max(from.row, to.row), LastColumn: max(from.col, to.col)}, true
		}
	}
	return nil, sheet.Range{}, false
}

// tableName returns the table a cell address names, quoted or not,
// "" for none (".A1").
func tableName(s string) string {
	s = strings.TrimPrefix(strings.TrimSpace(s), "$")
	if strings.HasPrefix(s, "'") {
		var b strings.Builder
		for i := 1; i < len(s); i++ {
			if s[i] == '\'' {
				if i+1 < len(s) && s[i+1] == '\'' {
					b.WriteByte('\'')
					i++
					continue
				}
				return b.String()
			}
			b.WriteByte(s[i])
		}
		return b.String()
	}
	if i := strings.LastIndexByte(s, '.'); i >= 0 {
		return s[:i]
	}
	return ""
}

// picture decodes the picture of a draw:image, nil with a warning for
// one it does not draw.
func (r *reader) picture(img *odf.Element) *layout.Picture {
	key := img.A(odf.NSXLink, "href")
	if key == "" {
		key = fmt.Sprintf("binary:%p", img)
	}
	if res, ok := r.pics[key]; ok {
		return res.pic
	}
	res := &picResult{pic: r.decodePicture(img)}
	res.pdfErr, r.pdfErr = r.pdfErr, nil
	r.pics[key] = res
	return res.pic
}

// framePicture returns the picture of the first draw:image of the frame
// el, or, when that one is an embedded PDF file that does not draw, of the
// replacement picture after it, as Calc prints it; nil when none draws.
func (r *reader) framePicture(el *odf.Element) *layout.Picture {
	var pdfErr error
	for _, k := range el.Children {
		if !k.Is(odf.NSDraw, "image") {
			continue
		}
		pic := r.picture(k)
		if pic != nil {
			if pdfErr != nil {
				r.warn("picture-pdf", warn.PictureUnreadable, warn.Approximated, fmt.Sprintf("an embedded PDF page is drawn as its frame's replacement picture: the PDF does not read (%v)", pdfErr))
			}
			return pic
		}
		key := k.A(odf.NSXLink, "href")
		if key == "" {
			key = fmt.Sprintf("binary:%p", k)
		}
		res := r.pics[key]
		if res == nil || res.pdfErr == nil {
			// Any other picture that does not draw keeps the frame empty.
			return nil
		}
		if pdfErr == nil {
			pdfErr = res.pdfErr
		}
	}
	if pdfErr != nil {
		r.warn("picture-pdf", warn.PictureUnreadable, warn.Omitted, fmt.Sprintf("an embedded PDF page is left out, its frame holding no replacement picture: the PDF does not read (%v)", pdfErr))
	}
	return nil
}

// decodePicture reads and decodes one picture: PNG, JPEG, GIF, BMP, TIFF,
// SVG, EMF or WMF; the StarView metafile is not drawn.
func (r *reader) decodePicture(img *odf.Element) *layout.Picture {
	data, err := r.pkg.PictureBytes(r.ctx, img)
	switch {
	case errors.Is(err, odf.ErrExternalPicture):
		r.warn("external-picture", warn.PictureMissing, warn.Omitted, "a linked picture outside the package is not fetched")
		return nil
	case r.stop(err):
		return nil
	case err != nil:
		r.warn("missing-picture", warn.PictureMissing, warn.Omitted, fmt.Sprintf("a picture is not read: %v", err))
		return nil
	}
	if odf.IsPDF(data) {
		// Calc prints an embedded PDF's first page as the page itself, its
		// text text, ahead of the frame's bitmap replacement.
		src, err := typeset.PDFPageImage(r.ctx, data, 0)
		if err != nil {
			if r.stop(err) {
				return nil
			}
			// The frame warns, drawing its replacement picture if it has
			// one (see [reader.framePicture]).
			r.pdfErr = err
			return nil
		}
		return &layout.Picture{Width: float64(src.Width), Height: float64(src.Height), Source: src}
	}
	if name := metafile.Format(data); name != "" {
		mf, err := metafile.Parse(r.ctx, data, metafile.Options{Fonts: r.fonts, Fallback: text.FallbackLibreOffice})
		if err != nil {
			if r.stop(err) {
				return nil
			}
			r.warn("picture-"+strings.ToLower(name), warn.PictureUnreadable, warn.Omitted, fmt.Sprintf("a %s picture is not drawn: %v", name, err))
			return nil
		}
		svg.Collect(r.ctx, mf, metafile.Label(data, img.A(odf.NSXLink, "href")))
		return &layout.Picture{Width: max(mf.Width, minMetafileSide), Height: max(mf.Height, minMetafileSide), Vector: mf.Draw, Held: &mf.Held}
	}
	if vectorFormat(data) == "SVM" {
		r.warn("picture-svm", warn.PictureFormatUnsupported, warn.Omitted, "SVM pictures are not drawn")
		return nil
	}
	if imagefile.Sniff(data) == imagefile.SVG {
		doc, err := svg.Parse(r.ctx, data, svg.Options{Fonts: r.fonts})
		if err != nil {
			if r.stop(err) {
				return nil
			}
			r.warn("svg", warn.PictureUnreadable, warn.Omitted, fmt.Sprintf("an SVG picture is not drawn: %v", err))
			return nil
		}
		svg.Collect(r.ctx, doc, svg.PictureLabel(img.A(odf.NSXLink, "href")))
		s := doc.Size()
		w, h := s.Width, s.Height
		if !s.HasWidth || !s.HasHeight || w <= 0 || h <= 0 {
			w, h = svgDefaultWidth, svgDefaultHeight
		}
		return &layout.Picture{Width: w, Height: h, Vector: doc.Draw}
	}
	if name := odf.UndrawnFormat(data); name != "" {
		r.warn("picture-"+strings.ToLower(name), warn.PictureFormatUnsupported, warn.Omitted, fmt.Sprintf("%s pictures are not drawn", name))
		return nil
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		r.warn("picture-format", warn.PictureFormatUnsupported, warn.Omitted, "a picture in an unknown format is not drawn")
		return nil
	}
	tooLarge := limits.BudgetFrom(r.ctx).CheckPicture(cfg.Width, cfg.Height)
	pic := &layout.Picture{Width: float64(cfg.Width) * css.Pt, Height: float64(cfg.Height) * css.Pt}
	if limits.Stops(tooLarge) {
		// Strict limits: the picture is not read reduced.
		r.stop(fmt.Errorf("%s: %w", odf.PictureLabel(img.A(odf.NSXLink, "href")), tooLarge))
		return nil
	}
	if tooLarge != nil {
		pic, _ = r.reducedPicture(pic, data, tooLarge)
		return pic
	}
	if format == "jpeg" && (cfg.ColorModel == imgcolor.GrayModel || cfg.ColorModel == imgcolor.YCbCrModel || cfg.ColorModel == imgcolor.CMYKModel) {
		src, err := typeset.JPEGImage(r.ctx, data)
		if err != nil {
			if r.stop(err) {
				return nil
			}
			r.warn("picture-decode", warn.PictureUnreadable, warn.Omitted, "a jpeg picture does not decode")
			return nil
		}
		pic.Source = src
		return pic
	}
	if format == "png" {
		src, ok, err := typeset.PNGImage(r.ctx, data, nil)
		if err != nil {
			if r.stop(err) {
				return nil
			}
			r.warn("picture-decode", warn.PictureUnreadable, warn.Omitted, fmt.Sprintf("a png picture does not encode: %v", err))
			return nil
		}
		if ok {
			pic.Source = src
			return pic
		}
	}
	if !imagefile.DecodeFits(r.ctx, data, cfg) {
		if pic, done := r.reducedPicture(pic, data, nil); done {
			return pic
		}
	}
	im, err := imagefile.Decode(r.ctx, data)
	if err != nil {
		if r.stop(err) {
			return nil
		}
		r.warn("picture-decode", warn.PictureUnreadable, warn.Omitted, fmt.Sprintf("a %s picture does not decode", format))
		return nil
	}
	src, err := typeset.EncodeImage(r.ctx, im)
	if err != nil {
		if r.stop(err) {
			return nil
		}
		r.warn("picture-decode", warn.PictureUnreadable, warn.Omitted, fmt.Sprintf("a %s picture does not encode: %v", format, err))
		return nil
	}
	pic.Source = src
	return pic
}

// svgDefaultWidth and svgDefaultHeight are the size of an SVG picture that
// gives none: 300 by 150 pixels, a replaced element's default object size
// (CSS 2.1, 10.3.2 and 10.6.2).
const (
	svgDefaultWidth  = 300 * css.Pt
	svgDefaultHeight = 150 * css.Pt
)

// minMetafileSide is the smallest side a metafile picture takes, in
// points: the layout refuses a picture without a positive size.
const minMetafileSide = 1e-3

// vectorFormat names the StarView metafile, which is not drawn: "SVM", ""
// for anything else. The Windows metafiles, EMF and WMF, are drawn by
// package metafile.
func vectorFormat(d []byte) string {
	if bytes.HasPrefix(d, []byte("VCLMTF")) {
		return "SVM"
	}
	return ""
}

// ref is a cell address, 0-based.
type ref struct {
	row, col int
	// whole reports a column reference without a row, "A".
	whole bool
}

// cellRef parses a cell address of ODF 1.3, Part 3, 9.2.1 (OpenFormula's
// cell address in the [.A1] notation without brackets): an optional table
// name, quoted or not, a period, then a column and a row, either with a
// "$". "Sheet1.$B$3", ".A1", "'My sheet'.C5".
func cellRef(s string) (ref, bool) {
	s = strings.TrimSpace(s)
	if q := strings.TrimPrefix(s, "$"); strings.HasPrefix(q, "'") {
		// A quoted table name, its quotes doubled inside.
		end := -1
		for i := 1; i < len(q); i++ {
			if q[i] == '\'' {
				if i+1 < len(q) && q[i+1] == '\'' {
					i++
					continue
				}
				end = i
				break
			}
		}
		if end < 0 {
			return ref{}, false
		}
		s = q[end+1:]
	}
	if i := strings.LastIndexByte(s, '.'); i >= 0 {
		s = s[i+1:]
	}
	s = strings.ReplaceAll(s, "$", "")
	i, col := 0, 0
	for i < len(s) && (s[i] >= 'A' && s[i] <= 'Z' || s[i] >= 'a' && s[i] <= 'z') {
		ch := s[i]
		if ch >= 'a' {
			ch -= 'a' - 'A'
		}
		col = col*26 + int(ch-'A'+1)
		if col > maxColumns {
			return ref{}, false
		}
		i++
	}
	if i == 0 {
		return ref{}, false
	}
	if i == len(s) {
		return ref{col: col - 1, whole: true}, true
	}
	row := 0
	for _, ch := range s[i:] {
		if ch < '0' || ch > '9' {
			return ref{}, false
		}
		row = row*10 + int(ch-'0')
		if row > maxRows {
			return ref{}, false
		}
	}
	if row < 1 {
		return ref{}, false
	}
	return ref{row: row - 1, col: col - 1}, true
}

// maxPrintRanges bounds the print ranges of one sheet: 256. Anti-DoS
// guard, not spec-mandated: each starts its own pages.
const maxPrintRanges = 256

// parseRanges parses table:print-ranges (ODF 1.3, Part 3, 19.683), a
// space-separated list of cell range addresses "Sheet1.A1:Sheet1.C5";
// a single cell is a range of one cell.
func parseRanges(v string) []sheet.Range {
	var out []sheet.Range
	for _, f := range splitRanges(v) {
		if len(out) >= maxPrintRanges {
			break
		}
		a, b, two := strings.Cut(f, ":")
		from, ok := cellRef(a)
		if !ok {
			continue
		}
		to := from
		if two {
			if to, ok = cellRef(b); !ok {
				continue
			}
		}
		rg := sheet.Range{FirstRow: min(from.row, to.row), FirstColumn: min(from.col, to.col), LastRow: max(from.row, to.row), LastColumn: max(from.col, to.col)}
		if from.whole || to.whole {
			rg.FirstRow, rg.LastRow = 0, maxRows-1
		}
		out = append(out, rg)
	}
	return out
}

// splitRanges splits a range list at the spaces outside quoted table
// names.
func splitRanges(v string) []string {
	var out []string
	var cur strings.Builder
	quoted := false
	for _, ch := range v {
		switch {
		case ch == '\'':
			quoted = !quoted
			cur.WriteRune(ch)
		case ch == ' ' && !quoted:
			if cur.Len() > 0 {
				out = append(out, cur.String())
				cur.Reset()
			}
		default:
			cur.WriteRune(ch)
		}
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

// decorative reports whether the graphic style of a drawing element el
// marks it as carrying no meaning ([odf.Decorative]).
func (r *reader) decorative(el *odf.Element) bool {
	return odf.Decorative(r.styles.Resolve(odf.ScopeContent, odf.FamilyGraphic, el.A(odf.NSDraw, "style-name"), odf.GraphicProps))
}

// reducedPicture reads the picture data reduced into pic
// (imagefile.ReducedPicture): one past the pixel cap, which tooLarge
// reports, or else one the memory budget cannot hold decoded. It returns
// pic with a warning, or nil when the picture is left out with a warning
// or stops the conversion; done is false only for a picture the budget
// cannot hold that cannot be read reduced, which the caller decodes as
// before, so that the budget refuses it.
func (r *reader) reducedPicture(pic *layout.Picture, data []byte, tooLarge error) (_ *layout.Picture, done bool) {
	src, note, err := imagefile.ReducedPicture(r.ctx, data, tooLarge != nil)
	switch {
	case err == nil:
		pic.Source = src
		r.warn("picture-reduced", warn.LimitReached, warn.Approximated, note)
		return pic, true
	case r.stop(err):
	case tooLarge == nil && errors.Is(err, imagefile.ErrUnreducible):
		return nil, false
	case tooLarge != nil:
		r.warn("picture-pixels", warn.LimitReached, warn.Omitted, fmt.Sprintf("a picture is not drawn: %v: %v", tooLarge, err))
	default:
		r.warn("picture-decode", warn.PictureUnreadable, warn.Omitted, fmt.Sprintf("a picture does not decode: %v", err))
	}
	return nil, true
}
