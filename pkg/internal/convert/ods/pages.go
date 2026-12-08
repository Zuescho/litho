package ods

import (
	"slices"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/convert/sheet"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/intconv"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/odf"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// The defaults of Calc's Default page style. Its paper is the
// conversion's default paper, sheet.FallbackWidth by sheet.FallbackHeight
// without one.
//
// # Corpus evidence
//
//   - gotenberg/ods: figures.ods, whose page layout names no size or margin,
//     prints its cells' text 1 point right of 56.69 points (2 cm) and its
//     first row's top 77.95 points below the page's top: the 2 cm margin
//     and the 0.75 cm header.
//   - probe, ods: a sheet with a 1 cm top margin and a header of 2 cm
//     min-height and 0.5 cm spacing starts its cells 85.04 points down:
//     the min-height includes the spacing; the header's text is centred
//     in the 1.5 cm left above the spacing, as the footer's alike.
const (
	// defaultMargin is the 2 cm of every side, 1,134 twips.
	defaultMargin = 1134.0 / 20
	// defaultHFHeight is the 0.75 cm a header or footer takes with its
	// spacing, 425 twips, defaultHFSpacing the 0.25 cm spacing to the
	// cells, 142 twips.
	defaultHFHeight  = 425.0 / 20
	defaultHFSpacing = 142.0 / 20
)

// pageResult is a master page read into the model.
type pageResult struct {
	page      sheet.PageSetup
	hf        sheet.HeaderFooter
	hideZeros bool
	// continues is set when the page layout's first page number is
	// "continue" ([reader.restartNumbers]).
	continues bool
}

// pageSetup reads the master page name (ODF 1.3, Part 3, 16.9) and its
// page layout (16.5, 17.2 page-layout-properties, 17.4
// header-footer-properties) into a page setup and the headers and
// footers, every field resolved: what the file does not say takes Calc's
// Default page style's value. A name no master page has takes Calc's
// Default page style whole.
func (r *reader) pageSetup(name string) pageResult {
	if pr, ok := r.pages[name]; ok {
		return pr
	}
	mp := r.styles.Master(name)
	var pr pageResult
	if mp == nil {
		pr = defaultPage(r.paperW, r.paperH)
	} else {
		pr = r.readPage(mp)
	}
	pr.hf.Font = r.doc.Default.Font
	r.pages[name] = pr
	return pr
}

// defaultPage returns Calc's Default page style on paper w by h: 2 cm
// margins, the sheet name centred in the header and "Page n" in the
// footer.
func defaultPage(w, h float64) pageResult {
	pg := sheet.PageSetup{Width: w, Height: h, Scale: 100}
	for i := range pg.Margin {
		pg.Margin[i] = defaultMargin
	}
	pg.HeaderTop, pg.FooterBottom = defaultMargin, defaultMargin
	pg.Margin[css.Top] += defaultHFHeight
	pg.Margin[css.Bottom] += defaultHFHeight
	var hf sheet.HeaderFooter
	hf.Odd.Header[1] = []sheet.Span{{Field: sheet.FieldSheet}}
	hf.Odd.Footer[1] = []sheet.Span{{Text: "Page "}, {Field: sheet.FieldPage}}
	hf.HeaderMinHeight = defaultHFHeight - defaultHFSpacing
	hf.FooterMinHeight = defaultHFHeight - defaultHFSpacing
	hf.GrowHeader, hf.HeaderSpacing = true, defaultHFSpacing
	hf.GrowFooter, hf.FooterSpacing = true, defaultHFSpacing
	return pageResult{page: pg, hf: hf}
}

// shown reports a header or footer element that is shown: present, and
// style:display not false (ODF 1.3, Part 3, 19.506).
func shown(el *odf.Element) bool {
	return el != nil && el.A(odf.NSStyle, "display") != "false"
}

// readPage reads one master page.
//
// # Corpus evidence
//
//   - libreoffice/ods: sc/tdf129940.ods, whose page layout says landscape and names no
//     size, prints on 595.3 by 841.89 point pages; chart2/chartWithDotInSheetName
//     .ods, landscape with an 841.89 by 595.3 point size, on that size.
func (r *reader) readPage(mp *odf.MasterPage) pageResult {
	var pl odf.PageLayout
	if p := r.styles.PageLayouts[mp.PageLayout]; p != nil {
		pl = *p
	}
	pp := pl.Page
	pg := sheet.PageSetup{Width: r.paperW, Height: r.paperH, Scale: 100}
	if w, ok := odf.Length(pp.Get("fo:page-width")); ok && w > 0 {
		pg.Width = w
	}
	if h, ok := odf.Length(pp.Get("fo:page-height")); ok && h > 0 {
		pg.Height = h
	}
	// style:print-orientation is not read: the page size is written
	// oriented, and Calc prints a page layout that names landscape without
	// a size on its default portrait paper.
	all, hasAll := odf.Length(pp.Get("fo:margin"))
	for i, side := range sideNames {
		pg.Margin[i] = defaultMargin
		if hasAll && all >= 0 {
			pg.Margin[i] = calcTwips(all)
		}
		if m, ok := odf.Length(pp.Get("fo:margin-" + side)); ok && m >= 0 {
			pg.Margin[i] = calcTwips(m)
		}
	}
	pg.HeaderTop, pg.FooterBottom = pg.Margin[css.Top], pg.Margin[css.Bottom]
	hideZeros := false
	if v, ok := pp.Lookup("style:print"); ok {
		// style:print lists what is printed (ODF 1.3, Part 3, 20.325);
		// a list without zero-values leaves zeros blank.
		f := strings.Fields(v)
		pg.GridLines = slices.Contains(f, "grid")
		pg.Headings = slices.Contains(f, "headers")
		hideZeros = !slices.Contains(f, "zero-values")
		if slices.Contains(f, "annotations") {
			// Calc prints the notes on pages after the sheet's.
			pg.Notes = sheet.NotesAtEnd
		}
	}
	if pp.Get("style:print-page-order") == "ltr" {
		pg.Order = sheet.OverThenDown
	}
	if n, err := intconv.Atoi(pp.Get("style:first-page-number")); err == nil && n > 0 {
		pg.FirstPageNumber = min(n, intconv.MaxCountStart)
	}
	continues := pp.Get("style:first-page-number") == "continue"
	r.scale(&pg, pp)
	switch pp.Get("style:table-centering") {
	case "horizontal":
		pg.CenterHorizontally = true
	case "vertical":
		pg.CenterVertically = true
	case "both":
		pg.CenterHorizontally, pg.CenterVertically = true, true
	}
	var hf sheet.HeaderFooter
	if shown(mp.Header) {
		g := hfHeight(pl.Header, "fo:margin-bottom")
		pg.Margin[css.Top] += g.room
		hf.HeaderMinHeight = g.room - g.spacing
		hf.GrowHeader, hf.HeaderSpacing = g.dynamic, g.spacing
		hf.HeaderFill = r.bandFill(pl.Header)
		hf.Odd.Header = r.regions(mp.Header)
		if shown(mp.HeaderLeft) {
			hf.DifferentOddEven = true
		}
		if shown(mp.HeaderFirst) {
			hf.DifferentFirst = true
		}
	}
	if shown(mp.Footer) {
		g := hfHeight(pl.Footer, "fo:margin-top")
		pg.Margin[css.Bottom] += g.room
		hf.FooterMinHeight = g.room - g.spacing
		hf.GrowFooter, hf.FooterSpacing = g.dynamic, g.spacing
		hf.FooterFill = r.bandFill(pl.Footer)
		hf.Odd.Footer = r.regions(mp.Footer)
		if shown(mp.FooterLeft) {
			hf.DifferentOddEven = true
		}
		if shown(mp.FooterFirst) {
			hf.DifferentFirst = true
		}
	}
	if pl.Header.Has("fo:border") || pl.Footer.Has("fo:border") {
		r.warn("header-footer-box", warn.PageSetupUnsupported, warn.Approximated, "the borders of headers and footers are not drawn")
	}
	hf.Even, hf.First = hf.Odd, hf.Odd
	if hf.DifferentOddEven {
		if shown(mp.Header) && shown(mp.HeaderLeft) {
			hf.Even.Header = r.regions(mp.HeaderLeft)
		}
		if shown(mp.Footer) && shown(mp.FooterLeft) {
			hf.Even.Footer = r.regions(mp.FooterLeft)
		}
	}
	if hf.DifferentFirst {
		if shown(mp.Header) && shown(mp.HeaderFirst) {
			hf.First.Header = r.regions(mp.HeaderFirst)
		}
		if shown(mp.Footer) && shown(mp.FooterFirst) {
			hf.First.Footer = r.regions(mp.FooterFirst)
		}
	}
	return pageResult{page: pg, hf: hf, hideZeros: hideZeros, continues: continues}
}

// calcTwipScale is how much larger than its own size Calc draws a picture
// it tiles behind a header or a footer: it reads the picture's size, kept
// in hundredths of a millimetre, as twips, 2540/1440 times the length.
const calcTwipScale = 2540.0 / 1440

// bandFill returns the background of a header's or a footer's box whose
// header-footer-properties are p (ODF 1.3, Part 3, 17.5): its
// fo:background-color and the picture of its style:background-image
// (17.3), tiled from the box's top-left corner unless style:repeat says
// stretch or no-repeat, a copy as large as Calc draws it
// ([calcTwipScale]): the picture's pixels at the resolution it states,
// else 96 pixels to the inch. nil for none.
//
// # Corpus evidence
//
//   - libreoffice/ods: sc/header-image.ods tiles a 64-pixel PNG of 90
//     pixels to the inch behind its header in copies 90.3 points wide,
//     from the header's top-left corner, clipped to the 0.5 cm the
//     header's height leaves past its spacing.
func (r *reader) bandFill(p odf.Props) *sheet.BandFill {
	fill := &sheet.BandFill{Position: [2]float64{0.5, 0.5}}
	if c, ok := color(p.Get("fo:background-color")); ok {
		fill.Color = typeset.Color{R: c.R, G: c.G, B: c.B, A: c.A}
	}
	if img := p.Child("style:background-image"); img != nil && (img.A(odf.NSXLink, "href") != "" || img.Child(odf.NSOffice, "binary-data") != nil) {
		if pic := r.picture(img); pic != nil {
			w, h := pic.Width, pic.Height
			if pic.Source != nil {
				w, h = r.pictureSize(img, pic)
			}
			fill.Picture, fill.Width, fill.Height = pic, w*calcTwipScale, h*calcTwipScale
			switch img.A(odf.NSStyle, "repeat") {
			case "stretch":
				fill.Repeat = sheet.BandStretch
			case "no-repeat":
				fill.Repeat = sheet.BandOnce
				pos := img.A(odf.NSStyle, "position")
				for i, kw := range [][2]string{{"left", "right"}, {"top", "bottom"}} {
					switch {
					case strings.Contains(pos, kw[0]):
						fill.Position[i] = 0
					case strings.Contains(pos, kw[1]):
						fill.Position[i] = 1
					}
				}
			}
		}
	}
	if fill.Color.A == 0 && fill.Picture == nil {
		return nil
	}
	return fill
}

// pictureSize returns the size of the raster picture pic of the element
// img, in points: its pixels at the resolution its file states, else at
// 96 pixels to the inch.
func (r *reader) pictureSize(img *odf.Element, pic *layout.Picture) (float64, float64) {
	w, h := pic.Width, pic.Height
	data, err := r.pkg.PictureBytes(r.ctx, img)
	if err != nil {
		return w, h
	}
	if x, y, ok := office.Density(data); ok {
		// pic.Width and Height are the pixels at 96 to the inch.
		w, h = float64(w*96/x), float64(h*96/y)
	}
	return w, h
}

// hfGeometry is the room a shown header or footer takes from the page
// margin, room, which includes its spacing to the cells, spacing; dynamic
// reports a height that grows with the content.
type hfGeometry struct {
	room, spacing float64
	dynamic       bool
}

// hfHeight returns the geometry of a shown header or footer whose
// header-footer-properties are p (ODF 1.3, Part 3, 17.5): fo:min-height
// is a least height the content grows past, svg:height a fixed one, each
// including the spacing (spacing, fo:margin-bottom of a header,
// fo:margin-top of a footer), as Calc reads them, in whole twips
// ([calcTwips]). A style without either
// takes Calc's default, 0.75 cm with 0.25 cm spacing, which grows.
//
// # Corpus evidence
//
//   - litho/ods paper-grid-margins-narrow-a5-portrait: a header of 0.2 in
//     min-height and 0.1 in spacing under a 0.5 in top margin, its text
//     in Carlito 11 points 13.43 points tall, starts the cells 56.63
//     points down: the margin, the text and the spacing.
//   - probe, ods: the same header in Carlito 14 points starts the cells
//     3.66 points lower, the text's own growth.
func hfHeight(p odf.Props, spacing string) hfGeometry {
	h, ok := odf.Length(p.Get("fo:min-height"))
	dynamic := ok
	if !ok {
		h, ok = odf.Length(p.Get("svg:height"))
	}
	if !ok || h <= 0 {
		return hfGeometry{room: defaultHFHeight, spacing: defaultHFSpacing, dynamic: true}
	}
	sp, ok := odf.Length(p.Get(spacing))
	if !ok || sp < 0 {
		sp = 0
	}
	h, sp = calcTwips(h), calcTwips(sp)
	return hfGeometry{room: h, spacing: min(sp, h), dynamic: dynamic}
}

// maxScaleTo bounds the page counts of style:scale-to-pages, -X and -Y
// read: 1,000. Anti-DoS guard, not spec-mandated: the builder fits the
// sheet to this many pages.
const maxScaleTo = 1000

// minScale and maxScale bound a print scale read, in percent: 1 to 400,
// at most Calc's largest print scale.
const (
	minScale = 1
	maxScale = 400
)

// scale reads the print scale (ODF 1.3, Part 3, 20.354 style:scale-to,
// 20.355 style:scale-to-pages, and style:scale-to-X and -Y): a
// percentage, or a page count. A total page count reads as that many
// pages across and down, which fits a sheet of one page exactly.
func (r *reader) scale(pg *sheet.PageSetup, pp odf.Props) {
	count := func(key string) (int, bool) {
		v, ok := pp.Lookup(key)
		if !ok {
			v, ok = pp.Lookup("loext:" + strings.TrimPrefix(key, "style:"))
		}
		n, err := intconv.Atoi(v)
		if !ok || err != nil || n < 0 {
			return 0, false
		}
		return min(n, maxScaleTo), true
	}
	if pc, ok := odf.Percent(pp.Get("style:scale-to")); ok && pc > 0 {
		pg.Scale = numeric.ClampInt(float64(pc*100)+0.5, minScale, maxScale)
	}
	x, okX := count("style:scale-to-X")
	y, okY := count("style:scale-to-Y")
	if okX || okY {
		pg.Scale, pg.FitWidth, pg.FitHeight = 0, x, y
		return
	}
	if n, ok := count("style:scale-to-pages"); ok && n > 0 {
		pg.Scale, pg.FitWidth, pg.FitHeight = 0, n, n
		if n > 1 {
			r.warn("scale-to-pages", warn.PageSetupUnsupported, warn.Approximated, "a sheet fitted to a page count is fitted to as many pages across and down")
		}
	}
}

// regions reads a style:header or style:footer (ODF 1.3, Part 3, 16.10)
// into its three parts: style:region-left, -center and -right, or the
// paragraphs alone, which Calc shows centred.
func (r *reader) regions(el *odf.Element) [3][]sheet.Span {
	var out [3][]sheet.Span
	left, center, right := el.Child(odf.NSStyle, "region-left"), el.Child(odf.NSStyle, "region-center"), el.Child(odf.NSStyle, "region-right")
	if left == nil && center == nil && right == nil {
		out[1] = r.spans(el)
		return out
	}
	for i, reg := range []*odf.Element{left, center, right} {
		if reg != nil {
			out[i] = r.spans(reg)
		}
	}
	return out
}

// maxSpans bounds the spans of one header or footer part: 256. Anti-DoS
// guard, not spec-mandated: a part holds a few fields and styled words.
const maxSpans = 256

// maxPartText bounds the bytes of text one header or footer part holds:
// [maxCellText]. Anti-DoS guard, not spec-mandated: a part holds a line or
// two, and each text:s asks for up to [maxSpaces] spaces, so a small file
// would otherwise ask for gigabytes.
const maxPartText = maxCellText

// spans reads the paragraphs of a header or footer part: the text, the
// spans with their fonts (the styles.xml text styles), and the fields
// (ODF 1.3, Part 3, 7.3 and 7.5) a header shows.
func (r *reader) spans(el *odf.Element) []sheet.Span {
	var out []sheet.Span
	// tail collects the text of the last span while text of its font
	// follows: adding to the span's string at each text node would copy
	// it whole each time.
	var tail strings.Builder
	settle := func() {
		if n := len(out); n > 0 && out[n-1].Field == sheet.FieldNone {
			out[n-1].Text = tail.String()
		}
	}
	size := 0
	add := func(s sheet.Span) {
		if len(out) >= maxSpans || size+len(s.Text) > maxPartText {
			return
		}
		size += len(s.Text)
		if n := len(out); n > 0 && s.Field == sheet.FieldNone && out[n-1].Field == sheet.FieldNone && out[n-1].Font == s.Font {
			tail.WriteString(s.Text)
			return
		}
		settle()
		out = append(out, s)
		tail.Reset()
		tail.WriteString(s.Text)
	}
	// space marks white space written or a paragraph's start: a run of
	// white space in the text is one space, none at a paragraph's start
	// (ODF 1.3, Part 3, 6.1.2); collapsed marks such a space ending the
	// text written so far.
	space, collapsed := true, false
	var walk func(e *odf.Element, f *sheet.Font, depth int)
	walk = func(e *odf.Element, f *sheet.Font, depth int) {
		if depth > maxTextDepth {
			return
		}
		for _, c := range e.Children {
			if len(out) >= maxSpans {
				// Past the cap add keeps nothing.
				return
			}
			if c.IsText() {
				var b strings.Builder
				for _, ch := range c.Text {
					if ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r' {
						if !space {
							b.WriteByte(' ')
							space, collapsed = true, true
						}
						continue
					}
					b.WriteRune(ch)
					space, collapsed = false, false
				}
				if b.Len() > 0 {
					add(sheet.Span{Text: b.String(), Font: f})
				}
				continue
			}
			space, collapsed = false, false
			if c.Name.Space != odf.NSText {
				continue
			}
			switch c.Name.Local {
			case "span", "a":
				g := f
				if c.Name.Local == "span" {
					g = r.hfFont(f, c.A(odf.NSText, "style-name"))
				}
				walk(c, g, depth+1)
			case "s":
				n := 1
				if v, err := intconv.Atoi(c.A(odf.NSText, "c")); err == nil && v > 1 {
					n = min(v, maxSpaces)
				}
				add(sheet.Span{Text: strings.Repeat(" ", n), Font: f})
			case "tab":
				add(sheet.Span{Text: "\t", Font: f})
			case "line-break":
				add(sheet.Span{Text: "\n", Font: f})
			case "sheet-name":
				add(sheet.Span{Field: sheet.FieldSheet, Font: f})
			case "page-number":
				// Calc reads no text:page-adjust nor text:select-page
				// (TestRead_PageNumberAdjust): the field shows the page's
				// own number.
				add(sheet.Span{Field: sheet.FieldPage, Font: f})
			case "page-count":
				add(sheet.Span{Field: sheet.FieldPages, Font: f})
			case "date":
				add(sheet.Span{Field: sheet.FieldDate, Font: f})
			case "time":
				add(sheet.Span{Field: sheet.FieldTime, Font: f})
			case "file-name":
				fd := sheet.FieldFile
				if d := c.A(odf.NSText, "display"); d == "full" || d == "path" {
					fd = sheet.FieldPath
				}
				add(sheet.Span{Field: fd, Font: f})
			case "title":
				add(sheet.Span{Field: sheet.FieldTitle, Font: f})
			default:
				walk(c, f, depth+1)
			}
		}
	}
	for i, p := range el.All(odf.NSText, "p") {
		if len(out) >= maxSpans {
			break
		}
		if i > 0 {
			trimTail(&tail, collapsed)
			add(sheet.Span{Text: "\n"})
		}
		space, collapsed = true, false
		walk(p, nil, 0)
	}
	trimTail(&tail, collapsed)
	settle()
	return out
}

// trimTail drops the space ending the text tail collects when collapsed
// says it is the white space of the file's text that ends a paragraph of a
// header or footer part, which Calc does not print: a centred part is
// centred on its text. A text:s space is kept.
//
// # Corpus evidence
//
//   - libreoffice/ods: sc/spreadsheet13e.ods centres its header, a
//     text:sheet-name between the line ends and indents of the file's
//     XML, exactly on the page.
func trimTail(tail *strings.Builder, collapsed bool) {
	t := tail.String()
	if collapsed && strings.HasSuffix(t, " ") {
		tail.Reset()
		tail.WriteString(t[:len(t)-1])
	}
}

// hfFont returns the font of a header span of the text style name, laid
// over cur, or over Calc's header font (the Default style's) when cur is
// nil; cur itself when the style sets no text property.
func (r *reader) hfFont(cur *sheet.Font, name string) *sheet.Font {
	layers := r.styles.Layers(odf.ScopeStyles, odf.FamilyText, name, odf.TextProps)
	if len(layers) == 0 {
		return cur
	}
	f := r.doc.Default.Font
	if cur != nil {
		f = *cur
	}
	f = r.foldFont(f, layers)
	return &f
}
