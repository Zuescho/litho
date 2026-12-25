package sheet

import (
	"context"
	"fmt"
	"math"
	"strconv"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// The header and footer text of a span naming no font where
// HeaderFooter.Font names none either: Calc's header and footer edit engine
// default, Liberation Sans 10 points.
//
// # Corpus evidence
//
//   - probe, ods: a flat ODS with every header field, converted by
//     Gotenberg 9.0.0, draws the header and footer in Liberation Sans 10 points; a
//     part is centred in the header's height, the date shows as
//     11/07/2026 and the time as 21:39:35, the file name as the
//     document's URL and the title as the document's title.
const (
	headerFamily = "Liberation Sans"
	headerSize   = 10
)

// excelHeaderInset and excelFooterInset are how far inside the header and
// footer margins Excel sets the parts of a header and of a footer, in
// points: each part on its own, the top of a header part's first line 8
// printer pixels below the header margin, the largest line gap of its
// faces above its ascent as GDI sets a line, the bottom of a footer part's
// last line 15 above the footer margin, so that a part in a taller font
// takes more room into the page. The specification gives the margins
// alone (ECMA-376 Part 1, 18.3.1.62 pageMargins header and footer); the
// insets are Excel's, measured.
//
// # Corpus evidence
//
//   - litho/xlsx: the 37 paper-grid and margins_centering references, on
//     every paper and header margin from 0 to 2.5 inches, set the
//     baseline of a Calibri 11 header 96 printer pixels below the header
//     margin (8 and an ascent of 87.6) and of a Calibri 11 footer 40 above
//     the footer margin (15 and a descent of 24.7).
//   - litho/xlsx: headers_footers_codes sets its Times New Roman Italic 11
//     centre part 94 pixels below the margin (8, a line gap of 3.9 and an
//     ascent of 82), and its Calibri 8 right footer part 32.75 above the
//     margin (15 and 18) beside a Calibri 11 one at 40.75.
//   - probe, xlsx: a Cambria 11 header part is set 95 pixels below the
//     margin (8 and 87.4); Excel for the web sets a Times New Roman 11 part
//     2.4 points below a Calibri 20 one beside it (8, a line gap of 3.9
//     and an ascent of 82 against 8 and 159).
//   - probe, xlsx: footer parts in Times New Roman, Verdana, Courier New
//     and Arial keep their descent 15 pixels above the margin: the gap is
//     above the line.
//   - litho/xlsx: real_budget, fitted to its page's width at 68%, sets its
//     Calibri 11 header, drawn at 7.56 points, 68 pixels below the margin
//     (8 whole and an ascent of 60).
const (
	excelHeaderInset = 8 * excelPixel
	excelFooterInset = 15 * excelPixel
)

// hfFields are the values of a page's header and footer fields.
type hfFields struct {
	page, pages int
	sheet       string
}

// spanText returns what a span shows on a page. A page number or count
// is moved by the span's offset when the page is drawn, the sum wrapped in
// 32-bit two's complement as Excel prints it ([Wrap32]), the same digits
// where int is 32 or 64 bits.
func (b *builder) spanText(s Span, f hfFields) string {
	switch s.Field {
	case FieldPage:
		return strconv.Itoa(Wrap32(int64(f.page) + int64(s.Offset)))
	case FieldPages:
		return strconv.Itoa(Wrap32(int64(f.pages) + int64(s.Offset)))
	case FieldSheet:
		return f.sheet
	case FieldTitle:
		return b.doc.Meta.Title
	case FieldDate:
		// Desktop Excel prints the date and time a header asks for
		// (Microsoft, "Formatting and VBA codes for headers and footers":
		// &D prints the current date, &T the time); Office for the web
		// prints neither (probe, xlsx: "&L&D&C&T&R&Z&F" prints nothing).
		// The conversion has no clock: it prints the date the caller
		// gives, and nothing without one.
		if b.opts.PrintDate.IsZero() {
			return ""
		}
		return b.opts.PrintDate.Format("01/02/2006")
	case FieldTime:
		if b.opts.PrintDate.IsZero() {
			return ""
		}
		return b.opts.PrintDate.Format("15:04:05")
	case FieldFile, FieldPath:
		// The folder of a path is the caller's to know: the name stands
		// alone.
		if b.opts.SourceFileName == "" {
			b.warn(warn.PageSetupUnsupported, warn.Omitted, "the file name and path fields of headers and footers show nothing: the conversion has no file name")
		}
		return b.opts.SourceFileName
	case FieldFolder:
		b.warn(warn.PageSetupUnsupported, warn.Omitted, "the file path fields of headers and footers show nothing: the conversion knows no folder")
		return ""
	case FieldNone, FieldRestart:
	}
	return s.Text
}

// Wrap32 returns v wrapped to 32-bit two's complement: the low 32 bits of
// v read as a signed number. Excel adds a header's page offset this way.
func Wrap32(v int64) int {
	v &= 1<<32 - 1
	if v >= 1<<31 {
		v -= 1 << 32
	}
	return int(v) // fits int: within the 32-bit range
}

// partNode returns the block of one header or footer part, nil when it
// shows nothing; def is the font of its spans that name none
// (HeaderFooter.Font), and zoom the scale it prints at under Excel's
// rules ([font.zoom]), 0 for none.
func (b *builder) partNode(spans []Span, f hfFields, align css.TextAlign, def Font, zoom float64) *layout.Node {
	if len(spans) == 0 {
		return nil
	}
	base := resolveFont(def, Font{Families: []string{headerFamily}, Size: headerSize})
	base.excel = b.doc.ExcelRules
	base.zoom = zoom
	st := b.style()
	base.apply(st)
	st.TextAlign = align
	st.WhiteSpace = css.PreWrap
	st.OverflowWrap = css.BreakWord
	st.LineHeight = css.Dimension{Kind: css.Number, Value: b.m.lineHeight(base) / base.size}
	if b.doc.ExcelRules {
		st.LineHeight = css.Dimension{Kind: css.Number}
	}
	n := &layout.Node{Kind: layout.Element, Style: st}
	empty := true
	gap := 0.0
	for _, s := range spans {
		t := b.spanText(s, f)
		if t == "" {
			continue
		}
		empty = false
		rs := b.style()
		fnt := base
		if s.Font != nil {
			fnt = resolveFont(*s.Font, Font{Families: base.families, Size: base.size})
			fnt.excel, fnt.zoom = base.excel, base.zoom
		}
		fnt.apply(rs)
		rs.Display = css.Inline
		rs.WhiteSpace = css.PreWrap
		rs.LineHeight = st.LineHeight
		if b.doc.ExcelRules {
			// Excel sets a header line by the fonts of its runs alone, the
			// largest line gap of its faces above it ([excelHeaderInset]).
			rs.LineHeight = css.Dimension{Kind: css.Number, Value: b.m.lineHeight(fnt) / math.Max(rs.FontSize, 0.01)}
			gap = max(gap, b.m.lineGap(fnt))
		}
		n.Children = append(n.Children, &layout.Node{
			Kind: layout.Element, Style: rs,
			Children: []*layout.Node{{Kind: layout.Text, Style: rs, Text: t}},
		})
	}
	if empty {
		return nil
	}
	st.Padding[css.Top] = css.Pts(gap)
	return n
}

// margins returns the header and footer of page p, numbered number of
// total, in page coordinates: each part laid out across the width between
// the margins, the left part aligned left, the centre centred and the
// right right, centred down the header's height, as Calc prints them
// (ScPrintFunc::PrintHF).
func (b *builder) margins(p *pagePlan, first bool, number, total int, width, height float64) []typeset.Fragment {
	hf := &p.sp.g.sh.HeaderFooter
	m := hf.Odd
	switch {
	case hf.DifferentFirst && first:
		m = hf.First
	case hf.DifferentOddEven && number%2 == 0:
		m = hf.Even
	}
	f := hfFields{page: number, pages: total, sheet: p.sp.g.sh.Name}
	// Calc prints the header and footer at the sheet's print scale
	// (ScPrintFunc::PrintHF draws in the zoomed twip map mode): they are
	// laid out on the page divided by the zoom and drawn multiplied by
	// it, their distances from the edges kept. Excel does so when the
	// sheet's scaleWithDoc says to ([HeaderFooter.ScaleWithDoc]).
	z := p.zoom()
	headAt, _ := p.sp.band(css.Top, z)
	footAt, _ := p.sp.band(css.Bottom, z)
	if !numeric.Positive(z) || p.sp.g.doc.ExcelRules && !hf.ScaleWithDoc {
		z = 1
	}
	pageW, pageH := width, height
	width, height = width/z, height/z
	left, right := p.sp.margin[css.Left]/z, p.sp.margin[css.Right]/z
	areaW := width - left - right
	if areaW <= 1 {
		return nil
	}
	root := b.style()
	root.Position = css.Relative
	root.Width = css.Pts(width)
	root.Height = css.Pts(height)
	tree := &layout.Node{Kind: layout.Element, Style: root}
	var fills []typeset.Fragment
	place := func(parts [3][]Span, top float64, fromBottom bool, minH float64, fill *BandFill) {
		var nodes []*layout.Node
		for _, bl := range partBlocks(parts) {
			if n := b.partNode(bl.spans, f, bl.align, hf.Font, z); n != nil {
				nodes = append(nodes, n)
			}
		}
		if len(nodes) == 0 && fill == nil {
			return
		}
		h := 0.0
		heights := make([]float64, len(nodes))
		for i, n := range nodes {
			heights[i] = b.measureBlock(n, areaW)
			h = max(h, heights[i])
		}
		h = max(h, minH)
		y := top
		if fromBottom {
			y = height - top - h
		}
		fills = append(fills, bandFill(b.ctx, fill, typeset.Rect{X: left, Y: y, Width: areaW, Height: h})...)
		excel := p.sp.g.doc.ExcelRules
		for i, n := range nodes {
			box := b.style()
			box.Position = css.Absolute
			box.Left = css.Pts(left)
			box.Width = css.Pts(areaW)
			box.Top = css.Pts(y + float64(max(h-heights[i], 0)/2))
			if excel {
				// The insets are kept whole at any print scale.
				box.Top = css.Pts(top + excelHeaderInset/z)
				if fromBottom {
					// The line gap above a footer part's first line is
					// outside its measured height.
					box.Top = css.Pts(height - top - excelFooterInset/z - heights[i] - n.Style.Padding[css.Top].Value)
				}
			}
			tree.Children = append(tree.Children, &layout.Node{Kind: layout.Element, Style: box, Children: []*layout.Node{n}})
		}
	}
	place(m.Header, headAt/z, false, max(hf.HeaderMinHeight, 0), hf.HeaderFill)
	place(m.Footer, footAt/z, true, max(hf.FooterMinHeight, 0), hf.FooterFill)
	pics := fills
	pics = append(pics, b.headerPictures(m.Header, left, areaW, headAt/z, false, height)...)
	pics = append(pics, b.headerPictures(m.Footer, left, areaW, footAt/z, true, height)...)
	if len(tree.Children) == 0 {
		if len(pics) == 0 {
			return nil
		}
		return zoomed(artifacts(pics), z, pageW, pageH)
	}
	res, err := layout.Layout(b.ctx, tree, b.fonts, layout.Options{
		Page:     layout.PageBox{Width: width, Height: height},
		Lang:     b.lang,
		Fallback: b.fallback(),
		MaxPages: maxSubPages,
	})
	if err != nil || len(res.Pages) == 0 {
		b.warn(warn.PageSetupUnsupported, warn.Omitted, fmt.Sprintf("a header or footer of sheet %s could not be laid out", quote(p.sp.g.sh.Name)))
		return nil
	}
	frags := artifacts(append(pics, res.Pages[0].Content...))
	return zoomed(frags, z, pageW, pageH)
}

// bandFill returns the fragments that paint fill over the box r of a
// header or a footer, the picture clipped to it; none for a nil fill or
// an empty box.
func bandFill(ctx context.Context, fill *BandFill, r typeset.Rect) []typeset.Fragment {
	if fill == nil || !numeric.Positive(r.Width) || !numeric.Positive(r.Height) {
		return nil
	}
	var out []typeset.Fragment
	if fill.Color.A > 0 {
		out = append(out, &typeset.Path{Ops: rectOps(r.X, r.Y, r.Width, r.Height), Fill: &typeset.Fill{Color: fill.Color}})
	}
	pic, w, h := fill.Picture, fill.Width, fill.Height
	if pic == nil || !numeric.PositiveFinite(w) || !numeric.PositiveFinite(h) {
		return out
	}
	var tiles []typeset.Rect
	switch fill.Repeat {
	case BandStretch:
		tiles = append(tiles, r)
	case BandOnce:
		tiles = append(tiles, typeset.Rect{X: r.X + float64((r.Width-w)*fill.Position[0]), Y: r.Y + float64((r.Height-h)*fill.Position[1]), Width: w, Height: h})
	case BandTile:
		if math.Ceil(r.Width/w)*math.Ceil(r.Height/h) > maxBandTiles {
			return out
		}
		for y := r.Y; y < r.Y+r.Height; y += h {
			for x := r.X; x < r.X+r.Width; x += w {
				tiles = append(tiles, typeset.Rect{X: x, Y: y, Width: w, Height: h})
			}
		}
	}
	g := &typeset.Group{Transform: typeset.Identity, Opacity: 1, Clip: &typeset.Path{Ops: rectOps(r.X, r.Y, r.Width, r.Height), Fill: &typeset.Fill{}}}
	for _, t := range tiles {
		switch {
		case pic.Vector != nil:
			g.Content = append(g.Content, pic.Vector(ctx, t)...)
		case pic.Source != nil:
			g.Content = append(g.Content, &typeset.Image{Rect: t, Source: pic.Source})
		}
	}
	return append(out, g)
}

// maxBandTiles caps the copies of a header's or a footer's background
// picture. Anti-DoS guard, not spec-mandated: a one-pixel picture tiled
// over the header of an A3 page takes some 30,000 copies, a logo a
// handful.
const maxBandTiles = 1 << 15

// zoomed returns the header and footer fragments frags, laid out on the
// page divided by z, drawn at z on the page pageW by pageH.
func zoomed(frags []typeset.Fragment, z, pageW, pageH float64) []typeset.Fragment {
	if z == 1 {
		return frags
	}
	return []typeset.Fragment{&typeset.Group{
		Transform: typeset.Matrix{A: z, D: z},
		Clip:      &typeset.Path{Ops: rectOps(0, 0, pageW/z, pageH/z), Fill: &typeset.Fill{}},
		Opacity:   1,
		Content:   frags,
	}}
}

// headerPictures returns the pictures of the header or footer parts, each
// part's first, at its size: a header's top at the header margin top, a
// footer's bottom at the footer margin bottom above the page's bottom
// edge of height; the left part's at the left margin left, the centre
// part's centred across the area areaW wide, the right part's at its
// right edge. The text insets ([excelHeaderInset]) do not move them.
//
// # Corpus evidence
//
//   - litho/xlsx: header_footer_images prints the left header's 160 by 60
//     pixel logo at x 50.4, the 0.7-inch left margin, its top at 21.6,
//     the 0.3-inch header margin; the centre footer's 120 by 30 pixel
//     stripe centred on the page, its bottom 21.6 above the page's bottom.
func (b *builder) headerPictures(parts [3][]Span, left, areaW, margin float64, footer bool, height float64) []typeset.Fragment {
	var out []typeset.Fragment
	for i, part := range parts {
		for _, sp := range part {
			hp := sp.Picture
			if hp == nil || hp.Picture == nil || hp.Width <= 0 || hp.Height <= 0 {
				continue
			}
			x := left
			switch i {
			case 1:
				x = left + float64((areaW-hp.Width)/2)
			case 2:
				x = left + areaW - hp.Width
			}
			y := margin
			if footer {
				y = height - margin - hp.Height
			}
			r := typeset.Rect{X: x, Y: y, Width: hp.Width, Height: hp.Height}
			switch {
			case hp.Picture.Vector != nil:
				out = append(out, hp.Picture.Vector(b.ctx, r)...)
			case hp.Picture.Source != nil:
				out = append(out, &typeset.Image{Rect: r, Source: hp.Picture.Source})
			}
			break
		}
	}
	return out
}

// hfBlock is a run of a header or footer part's spans laid out as one
// block, with its part's alignment.
type hfBlock struct {
	spans []Span
	align css.TextAlign
}

// partBlocks returns the blocks of the left, centre and right parts, in
// that order: each part cut at its FieldRestart spans, every block of a
// part laid out at the part's place, the later over the earlier.
func partBlocks(parts [3][]Span) []hfBlock {
	aligns := [3]css.TextAlign{css.AlignLeft, css.AlignCenter, css.AlignRight}
	var out []hfBlock
	for i, part := range parts {
		start := 0
		for k, sp := range part {
			if sp.Field == FieldRestart {
				out = append(out, hfBlock{part[start:k], aligns[i]})
				start = k + 1
			}
		}
		out = append(out, hfBlock{part[start:], aligns[i]})
	}
	return out
}

// headerShown reports a sheet whose pages show a header, footer when
// footer is set.
func headerShown(hf *HeaderFooter, footer bool) bool {
	for _, m := range []*Margins{&hf.Odd, &hf.Even, &hf.First} {
		parts := m.Header
		if footer {
			parts = m.Footer
		}
		for _, p := range parts {
			if len(p) > 0 {
				return true
			}
		}
	}
	return false
}

// measureBlock returns the height of the block n laid out w points wide.
func (b *builder) measureBlock(n *layout.Node, w float64) float64 {
	n.ID = "\x00hf"
	defer func() { n.ID = "" }()
	st := b.style()
	st.Width = css.Pts(w)
	res, err := layout.Layout(b.ctx, &layout.Node{Kind: layout.Element, Style: st, Children: []*layout.Node{n}}, b.fonts, layout.Options{
		Page:     layout.PageBox{Width: w, Height: measureHeight},
		Lang:     b.lang,
		Fallback: b.fallback(),
		MaxPages: maxSubPages,
	})
	defer res.Release()
	if err != nil {
		// A block that cannot be laid out takes no room: the caller keeps
		// its default height, and a cancelled ctx fails the conversion at
		// Convert's next check.
		return 0
	}
	return res.Extents[n.ID].Height
}

// measureHeight is the height of the page a header part is measured on,
// in points: taller than any header.
const measureHeight = 14400

// artifacts returns frags with no structure element: headers and footers
// are pagination artifacts (ISO 32000-1, 14.8.2.2.2).
func artifacts(frags []typeset.Fragment) []typeset.Fragment {
	for _, f := range frags {
		switch v := f.(type) {
		case *typeset.Text:
			v.Parent = nil
		case *typeset.Image:
			v.Parent = nil
		case *typeset.Path:
			v.Parent = nil
		case *typeset.Group:
			artifacts(v.Content)
		}
	}
	return frags
}

// hfBand is what a sheet's header or footer needs of the margin a caller
// gives on its side: the height of its tallest text, or of the box it fills,
// past the inset Excel sets it at, and that of its tallest picture, in
// points at 100%. scaled reports a header drawn at the sheet's print scale.
type hfBand struct {
	inset, text, picture float64
	scaled               bool
}

// need returns the height the header or footer takes on a page printed at
// the zoom z.
func (h hfBand) need(z float64) float64 {
	if !h.scaled {
		z = 1
	}
	n := float64(h.picture * z)
	if h.text > 0 {
		n = max(n, h.inset+float64(h.text*z))
	}
	return n
}

// band returns how far from the page's edge the header lies, for the top
// side, or the footer, for the bottom one, on a page printed at the zoom z,
// and how far the cells start. The margin a caller gives is the distance to
// the cells whole, at any zoom, where Calc shrinks the header's room in it
// ([sheetPlan.docArea]).
func (sp *sheetPlan) band(side css.Side, z float64) (at, content float64) {
	ps := &sp.g.sh.Page
	edge, i := max(ps.HeaderTop, 0), 0
	if side == css.Bottom {
		edge, i = max(ps.FooterBottom, 0), 1
	}
	if !sp.asked[side] {
		return edge, sp.margin[side]
	}
	return office.Band(sp.margin[side], edge, sp.bands[i].need(z))
}

// growMargins makes room for a header or footer whose height follows its
// content (Calc's ScPrintFunc::UpdateHFHeight): the tallest part of every
// variant laid out across the page between the margins, plus the
// spacing, moves the cells down from the header, or up from the footer,
// when it needs more room than the margin leaves. On a side whose margin
// the caller gives, it measures what the header or footer needs instead
// ([sheetPlan.band]), whatever the sheet's program does with one too tall
// for its margin.
func (b *builder) growMargins(sp *sheetPlan) {
	hf := &sp.g.sh.HeaderFooter
	ps := &sp.g.sh.Page
	areaW := sp.width - sp.margin[css.Left] - sp.margin[css.Right]
	if areaW <= 1 {
		return
	}
	f := hfFields{page: 1, pages: 1, sheet: sp.g.sh.Name}
	variants := []Margins{hf.Odd}
	if hf.DifferentOddEven {
		variants = append(variants, hf.Even)
	}
	if hf.DifferentFirst {
		variants = append(variants, hf.First)
	}
	// tallest returns the height of the tallest part laid out w points
	// wide, and that of the tallest with the line gap above its first line
	// ([builder.partNode]).
	tallest := func(footer bool, w float64) (h, whole float64) {
		for _, m := range variants {
			parts := m.Header
			if footer {
				parts = m.Footer
			}
			for _, bl := range partBlocks(parts) {
				if n := b.partNode(bl.spans, f, bl.align, hf.Font, 0); n != nil {
					ph := b.measureBlock(n, w)
					h, whole = max(h, ph), max(whole, ph+n.Style.Padding[css.Top].Value)
				}
			}
		}
		return h, whole
	}
	need := func(footer bool, minHeight, inset, margin, edge float64) hfBand {
		if !headerShown(hf, footer) {
			return hfBand{}
		}
		band := hfBand{inset: inset, scaled: !b.doc.ExcelRules || hf.ScaleWithDoc}
		if !b.doc.ExcelRules {
			band.inset = 0
		}
		w := areaW
		if band.scaled {
			// Parts drawn at the sheet's scale are laid out on the page
			// divided by it ([builder.margins]).
			w /= sp.fixedZoom()
		}
		_, band.text = tallest(footer, w)
		band.text = max(band.text, minHeight)
		for _, m := range variants {
			parts := m.Header
			if footer {
				parts = m.Footer
			}
			for _, part := range parts {
				for _, s := range part {
					// A picture the file's own margin does not hold lies
					// under the cells by design: a watermark.
					if s.Picture != nil && edge+s.Picture.Height <= margin {
						band.picture = max(band.picture, s.Picture.Height)
					}
				}
			}
		}
		return band
	}
	if sp.asked[css.Top] {
		sp.bands[0] = need(false, hf.HeaderMinHeight, excelHeaderInset, ps.Margin[css.Top], ps.HeaderTop)
	}
	if sp.asked[css.Bottom] {
		sp.bands[1] = need(true, hf.FooterMinHeight, excelFooterInset, ps.Margin[css.Bottom], ps.FooterBottom)
	}
	if !sp.asked[css.Top] && hf.GrowHeader && headerShown(hf, false) && ps.HeaderTop >= 0 {
		if h, _ := tallest(false, areaW); h+max(hf.HeaderSpacing, 0) > sp.margin[css.Top]-ps.HeaderTop {
			sp.margin[css.Top] = min(ps.HeaderTop+(h+max(hf.HeaderSpacing, 0)), maxSide)
		}
	}
	if !sp.asked[css.Bottom] && hf.GrowFooter && headerShown(hf, true) && ps.FooterBottom >= 0 {
		if h, _ := tallest(true, areaW); h+max(hf.FooterSpacing, 0) > sp.margin[css.Bottom]-ps.FooterBottom {
			sp.margin[css.Bottom] = min(ps.FooterBottom+(h+max(hf.FooterSpacing, 0)), maxSide)
		}
	}
}
