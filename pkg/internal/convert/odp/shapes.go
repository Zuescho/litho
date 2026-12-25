package odp

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/convert/slides"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/intconv"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/odf"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// shapeList reads the drawing shapes among els (ODF 1.3, Part 3, 10.3 to
// 10.6) in stacking order: by draw:z-index (19.231) where a shape gives
// one, by document order otherwise. On a master page, the presentation
// placeholders a slide does not show are left out.
func (r *reader) shapeList(els []*odf.Element, pc *pageCtx, depth int) []*slides.Shape {
	// The key is read in 64 bits: a draw:z-index is an unbounded
	// nonNegativeInteger, and two indices past 2^31 order alike where
	// int is 32 or 64 bits.
	type entry struct {
		key   int64
		shape *slides.Shape
	}
	var list []entry
	for i, el := range els {
		if el.IsText() || !r.tick() {
			continue
		}
		if pc.master && depth == 0 && !pc.masterShows(el.A(odf.NSPresentation, "class")) {
			continue
		}
		key := int64(i)
		if z, err := strconv.ParseInt(el.A(odf.NSDraw, "z-index"), 10, 64); err == nil && z >= 0 {
			key = z
		}
		for _, s := range r.shape(el, pc, depth, "") {
			list = append(list, entry{key: key, shape: s})
		}
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].key < list[j].key })
	out := make([]*slides.Shape, 0, len(list))
	for _, e := range list {
		out = append(out, e.shape)
	}
	return out
}

// shape reads one element of a page, a master page or a group: a shape,
// a group, or a draw:a hyperlink around shapes (10.4.12), whose href the
// shapes carry; nil for an element that draws nothing printed. An empty
// placeholder (19.411 presentation:placeholder) prints its fill and its
// line, its prompt text being the screen's alone (measured on the pinned
// LibreOffice).
func (r *reader) shape(el *odf.Element, pc *pageCtx, depth int, href string) []*slides.Shape {
	if depth > maxGroupDepth {
		r.warn("group-depth", warn.LimitReached, warn.Omitted, fmt.Sprintf("groups nested past %d levels are not drawn", maxGroupDepth))
		return nil
	}
	switch {
	case el.Is(odf.NSDraw, "a"):
		var out []*slides.Shape
		for _, k := range el.Children {
			if !k.IsText() {
				out = append(out, r.shape(k, pc, depth+1, r.pkg.LinkTarget(el.A(odf.NSXLink, "href")))...)
			}
		}
		return out
	case el.Name.Space == odf.NSAnim, el.Is(odf.NSPresentation, "animations"):
		r.warn("animations", warn.ContentUnsupported, warn.Approximated, "animations are not played: every shape prints in its final place")
		return nil
	case el.Is(odf.NSDr3d, "scene"):
	case el.Name.Space == odf.NSDr3d:
		r.warn("3d-scene", warn.ContentUnsupported, warn.Omitted, "3D scenes other than one sphere are not drawn")
		return nil
	case el.Is(odf.NSOffice, "annotation"), el.Is(odf.NSOfficeOOO, "annotation"):
		if !r.annotate {
			r.warn("comments", warn.ContentUnsupported, warn.Omitted, "comments are not printed")
		}
		return nil
	case el.Is(odf.NSDraw, "control"):
		if !pc.master {
			r.formControl(el, pc)
			return nil
		}
		r.warn("form-controls", warn.FormWidgetOmitted, warn.Omitted, "form controls of a master page are not drawn")
		return nil
	case el.Is(odf.NSOffice, "forms"), el.Is(odf.NSPresentation, "notes"), el.Is(odf.NSDraw, "page-thumbnail"),
		el.Is(odf.NSOffice, "event-listeners"), el.Name.Space == odf.NSLOExt:
		return nil
	case el.Name.Space != odf.NSDraw:
		return nil
	}
	if d := r.layers[el.A(odf.NSDraw, "layer")]; d == "none" || d == "screen" {
		return nil
	}
	if r.shapes >= maxShapes {
		r.warn("too-many-shapes", warn.LimitReached, warn.Omitted, fmt.Sprintf("shapes past %d are not drawn", maxShapes))
		return nil
	}
	r.shapes++
	jump := r.eventJump(el, pc)
	if h := eventHref(el); h != "" && jump == 0 {
		href = r.pkg.LinkTarget(h)
	}
	var s *slides.Shape
	switch el.Name.Local {
	case "frame":
		s = r.frame(el, pc)
	case "g":
		s = r.group(el, pc, depth)
	case "custom-shape", "rect", "ellipse", "circle", "line", "connector", "polygon", "polyline", "path", "regular-polygon", "caption", "measure":
		s = r.drawShape(el, pc)
	case "scene":
		var ok bool
		if s, ok = r.scene(el, pc); !ok {
			r.warn("3d-scene", warn.ContentUnsupported, warn.Omitted, "3D scenes other than one sphere are not drawn")
		}
	default:
		r.warn("shape-"+el.Name.Local, warn.ContentUnsupported, warn.Omitted, fmt.Sprintf("draw:%s is not drawn", warn.Shown(el.Name.Local)))
	}
	if s == nil {
		return nil
	}
	s.Name = el.A(odf.NSDraw, "name")
	if s.Alt == "" {
		s.Alt = odf.Describe(el)
	}
	if !pc.master && el.A(odf.NSPresentation, "class") == "title" && s.Text != nil {
		s.Text.Heading = true
	}
	if pc.master && depth == 0 && el.A(odf.NSPresentation, "class") == "" {
		// A master page's own drawing repeats on every slide that shows
		// it, as a page's background does: a pagination artifact (ISO
		// 32000-1, 14.8.2.2.2), as the master page of a text document is.
		s.Decorative = true
	}
	s.Jump = jump
	if s.Href == "" && jump == 0 {
		s.Href = href
	}
	return []*slides.Shape{s}
}

// eventHref returns the target of a shape's click action that opens a
// document or a URL (ODF 1.3, Part 3, 10.9.2 presentation:event-listener
// with presentation:action show), "" for none.
func eventHref(el *odf.Element) string {
	for _, l := range el.Child(odf.NSOffice, "event-listeners").All(odf.NSPresentation, "event-listener") {
		if l.A(odf.NSPresentation, "action") == "show" {
			if h := l.A(odf.NSXLink, "href"); h != "" {
				return h
			}
		}
	}
	return ""
}

// eventJump returns the 1-based position in the document of the slide a
// shape's click action goes to (ODF 1.3, Part 3, 19.414
// presentation:action): next-page and previous-page from the slide pc
// reads, first-page, last-page, and show with an xlink:href "#name"
// naming a page by its draw:name or the name Impress shows ("Slide 2");
// 0 for none, for a master page's shape, or for a target out of the
// document.
func (r *reader) eventJump(el *odf.Element, pc *pageCtx) int {
	if pc.master || pc.number <= 0 {
		return 0
	}
	for _, l := range el.Child(odf.NSOffice, "event-listeners").All(odf.NSPresentation, "event-listener") {
		n := 0
		switch l.A(odf.NSPresentation, "action") {
		case "next-page":
			n = pc.number + 1
		case "previous-page":
			n = pc.number - 1
		case "first-page":
			n = 1
		case "last-page":
			n = r.pageCount
		case "show":
			if name, ok := strings.CutPrefix(l.A(odf.NSXLink, "href"), "#"); ok {
				n = r.pageNames[name]
			}
		}
		if n >= 1 && n <= r.pageCount {
			return n
		}
	}
	return 0
}

// placement reads a shape's svg:x, svg:y, svg:width, svg:height and
// draw:transform (ODF 1.3, Part 3, 19.228) into its unrotated box, its
// clockwise rotation about the box's centre and its mirroring.
type placement struct {
	box          typeset.Rect
	rotation     float64
	flipH, flipV bool
	// skew shears the box about its centre before the rotation, in
	// degrees, the top moving right for a positive angle.
	skew float64
}

// placementOf returns the placement of el, the box of def standing in for
// a missing size.
func (r *reader) placementOf(el *odf.Element, def *typeset.Rect) placement {
	x, _ := odf.Length(el.A(odf.NSSVG, "x"))
	y, _ := odf.Length(el.A(odf.NSSVG, "y"))
	w, okW := odf.Length(el.A(odf.NSSVG, "width"))
	h, okH := odf.Length(el.A(odf.NSSVG, "height"))
	if def != nil && (!okW || !okH) {
		x, y, w, h = def.X, def.Y, def.Width, def.Height
	}
	w, h = max(w, 0), max(h, 0)
	tr := el.A(odf.NSDraw, "transform")
	if tr == "" {
		return placement{box: typeset.Rect{X: x, Y: y, Width: w, Height: h}}
	}
	m, _, ok := parseTransform(tr)
	if !ok {
		r.warn("transform", warn.ContentUnsupported, warn.Approximated, "a draw:transform that does not parse is not applied")
		return placement{box: typeset.Rect{X: x, Y: y, Width: w, Height: h}}
	}
	m = m.mul(translation(x, y))
	return m.place(w, h)
}

// frame reads a draw:frame (ODF 1.3, Part 3, 10.4.2) from the first of
// its contents it draws: a text box, a picture, a chart object, a table;
// an object it does not draw gives way to its replacement picture, the
// draw:image after it. A picture linked outside the package prints
// nothing, its replacement included; a media object without a
// replacement picture prints as a #434343 box.
//
// # Corpus evidence
//
//   - libreoffice/odp: sd/tdf116266's frame of a linked SVG and a PNG
//     prints nothing.
//   - libreoffice/odp: sd/tdf53970_linked.odp's linked video prints as a
//     #434343 box.
func (r *reader) frame(el *odf.Element, pc *pageCtx) *slides.Shape {
	pl := r.placementOf(el, r.placeholderBox(el, pc))
	ss := r.shapeStyle(el, pc)
	s := &slides.Shape{Box: pl.box, Rotation: pl.rotation, FlipH: pl.flipH, FlipV: pl.flipV, SkewX: pl.skew}
	s.Alt, s.Decorative = odf.Describe(el), odf.Decorative(ss.graphic)
	media := false
	var pdfErr error
	defer func() {
		if pdfErr != nil && s.Picture == nil {
			r.warn("picture-pdf", warn.PictureUnreadable, warn.Omitted, fmt.Sprintf("an embedded PDF page is left out, its frame holding no replacement picture: the PDF does not read (%v)", pdfErr))
		}
	}()
	for _, k := range el.Children {
		switch {
		case k.Is(odf.NSDraw, "text-box"):
			s.Kind = slides.KindGeometry
			s.Fill = r.fill(ss.graphic, "solid")
			s.Line = r.line(ss.graphic)
			s.Text = r.textBody(k, ss, pc)
			r.textBodyProps(s.Text, ss.graphic, true)
			r.effects(ss.graphic, s)
			return s
		case k.Is(odf.NSDraw, "image"):
			pic := r.picture(k)
			if pic == nil && linkedOutside(k.A(odf.NSXLink, "href")) {
				// A picture linked outside the package prints nothing, its
				// replacement picture included, as Impress, which does not
				// fetch the link on a conversion, prints its frame.
				return nil
			}
			if pic == nil {
				if err := r.pdfFailure(k); err != nil && pdfErr == nil {
					pdfErr = err
				}
				continue
			}
			if pdfErr != nil {
				r.warn("picture-pdf", warn.PictureUnreadable, warn.Approximated, fmt.Sprintf("an embedded PDF page is drawn as its frame's replacement picture: the PDF does not read (%v)", pdfErr))
			}
			s.Kind = slides.KindPicture
			s.Picture = r.cropped(odf.AdjustPicture(r.ctx, &r.adjusted, pic, ss.graphic), ss.graphic.Get("fo:clip"))
			if msg := r.adjusted.Cut(); msg != "" {
				r.warn("picture-adjust", warn.LimitReached, warn.Omitted, msg)
			}
			if v, ok := odf.Percent(ss.graphic.Get("draw:image-opacity")); ok && v < 1 {
				s.Picture = translucent(s.Picture, max(v, 0))
			}
			switch m := ss.graphic.Get("style:mirror"); {
			case strings.Contains(m, "horizontal"):
				s.FlipH = !s.FlipH
				if strings.Contains(m, "vertical") {
					s.FlipV = !s.FlipV
				}
			case m == "vertical":
				s.FlipV = !s.FlipV
			}
			if hasParagraphs(k) && strings.TrimSpace(k.TextContent()) != "" {
				// A picture's text is drawn over it, in the frame's box,
				// as Impress draws it.
				t := &slides.Shape{Kind: slides.KindGeometry, Box: s.Box, Rotation: s.Rotation, Text: r.textBody(k, ss, pc)}
				r.textBodyProps(t.Text, ss.graphic, false)
				return &slides.Shape{Kind: slides.KindGroup, Box: s.Box, Child: s.Box, Kids: []*slides.Shape{s, t}}
			}
			return s
		case k.Is(odf.NSDraw, "object"):
			if pic, alt, ok := r.formula(k); ok {
				if pic == nil {
					continue
				}
				s.Kind, s.Picture, s.Formula = slides.KindPicture, pic, true
				if s.Alt == "" {
					s.Alt = alt
				}
				return s
			}
			if c := r.object(k); c != nil {
				s.Kind = slides.KindChart
				s.Chart = c
				return s
			}
		case k.Is(odf.NSDraw, "object-ole"):
			r.warn("ole-object", warn.ContentUnsupported, warn.Approximated, "embedded OLE objects are drawn as their replacement picture")
		case k.Is(odf.NSTable, "table"):
			if t := r.table(k, s.Box, pc); t != nil {
				s.Kind = slides.KindTable
				s.Table = t
				return s
			}
		case k.Is(odf.NSDraw, "plugin"):
			r.warn("media", warn.ContentUnsupported, warn.Approximated, "audio and video are drawn as their replacement picture")
			media = true
		case k.Is(odf.NSDraw, "applet"), k.Is(odf.NSDraw, "floating-frame"):
			r.warn("frame-"+k.Name.Local, warn.ContentUnsupported, warn.Omitted, fmt.Sprintf("draw:%s is not drawn", warn.Shown(k.Name.Local)))
		}
	}
	if media {
		// A media object without a replacement picture prints as a dark
		// grey box, #434343.
		s.Kind = slides.KindGeometry
		s.Fill = slides.Fill{Kind: slides.FillSolid, Color: css.Color{R: 0x43 / 255.0, G: 0x43 / 255.0, B: 0x43 / 255.0, A: 1}}
		return s
	}
	return nil
}

// linkedOutside reports an xlink:href naming a file outside the package:
// one of a scheme, or a relative path leaving it (ODF 1.3, Part 3,
// 19.910: a package-relative href never starts with "../" or "/").
func linkedOutside(href string) bool {
	return strings.Contains(href, "://") || strings.HasPrefix(href, "../") || strings.HasPrefix(href, "/")
}

// hasParagraphs reports an element holding text:p or text:list children.
func hasParagraphs(el *odf.Element) bool {
	for _, k := range el.Children {
		if k.Is(odf.NSText, "p") || k.Is(odf.NSText, "h") || k.Is(odf.NSText, "list") {
			return true
		}
	}
	return false
}

// placeholderBox returns the box of the master page's placeholder of the
// same presentation class as el, which a slide's placeholder without a
// size of its own takes (ODF 1.3, Part 3, 19.393); nil for none.
func (r *reader) placeholderBox(el *odf.Element, pc *pageCtx) *typeset.Rect {
	class := el.A(odf.NSPresentation, "class")
	if class == "" || pc.master || pc.mp == nil {
		return nil
	}
	for _, k := range pc.mp.El.Children {
		if k.Is(odf.NSDraw, "frame") && k.A(odf.NSPresentation, "class") == class {
			x, _ := odf.Length(k.A(odf.NSSVG, "x"))
			y, _ := odf.Length(k.A(odf.NSSVG, "y"))
			w, _ := odf.Length(k.A(odf.NSSVG, "width"))
			h, _ := odf.Length(k.A(odf.NSSVG, "height"))
			return &typeset.Rect{X: x, Y: y, Width: w, Height: h}
		}
	}
	return nil
}

// group reads a draw:g (ODF 1.3, Part 3, 10.3.15). An ODF group has no
// coordinate space of its own: its shapes are placed on the page, so the
// group's box and child space are both the bounding box of its shapes.
func (r *reader) group(el *odf.Element, pc *pageCtx, depth int) *slides.Shape {
	kids := r.shapeList(el.Children, pc, depth+1)
	if len(kids) == 0 {
		return nil
	}
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, k := range kids {
		b := k.Box
		x0, y0 = min(x0, b.X), min(y0, b.Y)
		x1, y1 = max(x1, b.X+b.Width), max(y1, b.Y+b.Height)
	}
	box := typeset.Rect{X: x0, Y: y0, Width: x1 - x0, Height: y1 - y0}
	return &slides.Shape{Kind: slides.KindGroup, Box: box, Child: box, Kids: kids}
}

// drawShape reads a drawing shape (ODF 1.3, Part 3, 10.3 and 10.6): its
// geometry, its fill and stroke, and its text.
//
// # Corpus evidence
//
//   - probe, odp: an L of either draw:mirror-horizontal or
//     draw:mirror-vertical and draw:transform rotate (-0.349) leans 20
//     degrees the other way in the pinned LibreOffice; with both mirrors,
//     a half turn, it does not.
func (r *reader) drawShape(el *odf.Element, pc *pageCtx) *slides.Shape {
	ss := r.shapeStyle(el, pc)
	if el.Name.Local == "measure" {
		return r.measure(el, ss, pc)
	}
	pl := r.placementOf(el, nil)
	s := &slides.Shape{Kind: slides.KindGeometry, Box: pl.box, Rotation: pl.rotation, FlipH: pl.flipH, FlipV: pl.flipV, SkewX: pl.skew}
	s.Alt, s.Decorative = odf.Describe(el), odf.Decorative(ss.graphic)
	s.Fill = r.fill(ss.graphic, "solid")
	s.Line = r.line(ss.graphic)
	switch el.Name.Local {
	case "custom-shape":
		s.Geometry = r.enhancedGeometry(el.Child(odf.NSDraw, "enhanced-geometry"))
		if g := s.Geometry; g != nil && g.MirrorH != g.MirrorV && s.Rotation != 0 {
			// Impress mirrors a rotated custom shape about the page's axes
			// through its centre, after the rotation: the mirror of a
			// shape turned one way is the mirrored shape turned the other.
			s.Rotation = 360 - s.Rotation
		}
	case "rect":
		if rad, ok := odf.Length(el.A(odf.NSDraw, "corner-radius")); ok && rad > 0 {
			if side := min(s.Box.Width, s.Box.Height); side > 0 {
				s.Geometry = &shape.Geometry{Preset: "roundRect", Adjust: []shape.Adjust{{Name: "adj", Value: math.Min(rad/side, 0.5) * 100000}}}
			}
		}
	case "ellipse", "circle":
		s.Geometry = ellipseGeometry(el)
	case "line", "connector":
		x1, _ := odf.Length(el.A(odf.NSSVG, "x1"))
		y1, _ := odf.Length(el.A(odf.NSSVG, "y1"))
		x2, _ := odf.Length(el.A(odf.NSSVG, "x2"))
		y2, _ := odf.Length(el.A(odf.NSSVG, "y2"))
		s.Box = typeset.Rect{X: min(x1, x2), Y: min(y1, y2), Width: math.Abs(x2 - x1), Height: math.Abs(y2 - y1)}
		s.FlipH, s.FlipV = x2 < x1, y2 < y1
		s.Fill = slides.Fill{}
		s.Geometry = &shape.Geometry{Preset: "line"}
		if el.Name.Local == "connector" {
			s.Geometry = &shape.Geometry{Preset: connectorPreset(el.A(odf.NSDraw, "type"))}
			if box, g := connectorRoute(el); g != nil {
				s.Box, s.FlipH, s.FlipV, s.Geometry = box, false, false, g
			}
		}
	case "polyline":
		s.Fill = slides.Fill{}
		s.Geometry = r.outline(el)
	case "polygon", "path", "regular-polygon":
		s.Geometry = r.outline(el)
	case "caption":
		s.Geometry = odf.CaptionGeometry(el, s.Box.Width, s.Box.Height)
	}
	if hasParagraphs(el) {
		r.inFontwork = el.Name.Local == "custom-shape" && isFontwork(el.Child(odf.NSDraw, "enhanced-geometry"))
		s.Text = r.textBody(el, ss, pc)
		r.inFontwork = false
		r.textBodyProps(s.Text, ss.graphic, false)
		if el.Name.Local == "custom-shape" {
			r.fontwork(el.Child(odf.NSDraw, "enhanced-geometry"), s)
		}
	}
	r.effects(ss.graphic, s)
	return s
}

// measure draws the dimension line el of style ss as Impress prints it
// ([odf.LayMeasure], [odf.ImpressMeasure]): a picture of its box, nil
// for one Impress does not draw.
func (r *reader) measure(el *odf.Element, ss *shapeStyle, pc *pageCtx) *slides.Shape {
	m, ok := odf.LayMeasure(r.ctx, el, ss.graphic, r.draw, odf.ImpressMeasure, odf.MeasureTextStyle(r.styles, pc.scope, el, false), r.fonts)
	if !ok {
		return nil
	}
	b := m.Bounds
	pic := &layout.Picture{Width: math.Max(b.Width, 1), Height: math.Max(b.Height, 1), NoRatio: true}
	pic.Vector = func(_ context.Context, box typeset.Rect) []typeset.Fragment {
		return m.Draw(box.X-b.X, box.Y-b.Y)
	}
	s := &slides.Shape{Kind: slides.KindPicture, Box: b, Picture: pic}
	s.Alt, s.Decorative = odf.Describe(el), odf.Decorative(ss.graphic)
	return s
}

// fontwork makes the text of the custom shape s follow its geometry's
// paths when its enhanced geometry eg is a Fontwork shape (ODF 1.3 Part
// 3, 19.224 draw:text-path true): the text is warped between or along
// the paths and the geometry itself is not drawn. Its glyphs take the
// shape's area and line, as LibreOffice paints Fontwork text: a solid
// fill is their colour, a gradient, bitmap or hatch is fitted to the
// shape's box and seen through them, and the line strokes their
// outlines. A Fontwork shape that gives its draw:type and no
// draw:enhanced-path follows the DrawingML text warp its type names
// ([odf.ParseGeometry], [fontworkPreset]: fontwork-wave as textWave1,
// fontwork-arch-up-curve as textArchUp) at its default adjustments; draw:modifiers, in
// LibreOffice's own units, is not read. Each line is centred in the
// text, whatever its paragraph's alignment, as LibreOffice sets Fontwork.
// A draw:text-path-mode of normal draws the text as it is.
//
// # Corpus evidence
//
//   - libreoffice/odp sd/tdf100348_Fontwork2TextWarp.odp: LibreOffice
//     stretches "Fontwork" between the two waves of its fontwork-wave
//     shape and draws no wave.
//   - libreoffice/odp sd/tdf100348_FontworkBitmapFill.odp: LibreOffice
//     shows its stretched spectrum bitmap through the letters, outlined
//     in the shape's 0.1 cm amber line; sd/tdf100348_FontworkGradientGlow
//     shows its square black to mahogany gradient through them.
//   - probe, odp: that wave's two paragraphs set to "HHHH" and "HHHHHHHH"
//     print the shorter line centred over the longer, under
//     fo:text-align start and end alike.
func (r *reader) fontwork(eg *odf.Element, s *slides.Shape) {
	if !isFontwork(eg) || s.Geometry == nil {
		return
	}
	switch {
	case s.Geometry.Custom != nil:
		s.Text.Warp = &shape.TextWarp{Custom: s.Geometry.Custom}
	case shape.KnownTextWarp(fontworkPreset(s.Geometry.Preset)):
		s.Text.Warp = &shape.TextWarp{Preset: fontworkPreset(s.Geometry.Preset)}
	default:
		return
	}
	s.Text.WarpFit = true
	s.Text.ShapeGlyphs = true
	for i := range s.Text.Paragraphs {
		s.Text.Paragraphs[i].Align = css.AlignCenter
	}
	if s.Fill.Kind == slides.FillSolid {
		for i := range s.Text.Paragraphs {
			p := &s.Text.Paragraphs[i]
			for j := range p.Runs {
				p.Runs[j].Style.Color = s.Fill.Color
			}
		}
	} else if s.Fill.Kind != slides.FillNone {
		fill := s.Fill
		s.Text.WarpFill = &fill
	}
	if s.Line.Color.A > 0 {
		line := s.Line
		s.Text.WarpLine = &line
	}
	s.Fill, s.Line = slides.Fill{}, slides.Line{}
	s.Geometry = &shape.Geometry{Custom: &shape.Custom{}}
}

// fontworkPreset returns the DrawingML text warp (ECMA-376 Part 1,
// 20.1.10.76 ST_TextShapeType) that a Fontwork type's preset stands for:
// the name itself, or for the types whose curve and plain forms
// LibreOffice names apart, the warp Microsoft Office names for them.
func fontworkPreset(name string) string {
	switch name {
	case "textPlainText":
		return "textPlain"
	case "textArchUpCurve":
		return "textArchUp"
	case "textArchDownCurve":
		return "textArchDown"
	case "textCircleCurve":
		return "textCircle"
	case "textButtonCurve":
		return "textButton"
	}
	return name
}

// isFontwork reports an enhanced geometry whose text follows its paths
// (ODF 1.3 Part 3, 19.224 draw:text-path true, a draw:text-path-mode other
// than normal).
func isFontwork(eg *odf.Element) bool {
	return eg != nil && eg.A(odf.NSDraw, "text-path") == "true" && eg.A(odf.NSDraw, "text-path-mode") != "normal"
}

// connectorPreset maps a connector's draw:type (ODF 1.3, Part 3, 19.229)
// onto the DrawingML connector drawn alike: standard, the elbow
// connector, as bentConnector3; curve as curvedConnector3; line and
// lines as a straight connector.
func connectorPreset(typ string) string {
	switch typ {
	case "curve":
		return "curvedConnector3"
	case "line", "lines":
		return "straightConnector1"
	}
	return "bentConnector3"
}

// enhancedGeometry reads a custom shape's draw:enhanced-geometry (ODF
// 1.3, Part 3, 10.6.2) through the shared OpenDocument geometry reader:
// its draw:type mapped onto the DrawingML preset of the same shape, or
// its path, equations and modifiers as a custom geometry, with its
// mirroring; nil for none. A freeform of no LibreOffice type fills its
// open subpaths as if closed.
//
// # Corpus evidence
//
//   - libreoffice/odp: the open arc of
//     sd/tdf147978_enhancedPath_viewBox.odp prints filled.
func (r *reader) enhancedGeometry(eg *odf.Element) *shape.Geometry {
	if eg == nil {
		return nil
	}
	g := odf.ParseGeometry(eg)
	if g != nil && g.Custom != nil && eg.A(odf.NSDraw, "type") == "non-primitive" {
		// A freeform of no LibreOffice type fills its open subpaths as if
		// closed.
		g.Custom.OpenUnfilled = false
	}
	if g != nil && g.Custom == nil && isFontwork(eg) && shape.KnownTextWarp(fontworkPreset(g.Preset)) {
		// A Fontwork shape that gives its type alone warps its text to the
		// preset ([reader.fontwork]) and draws no geometry.
		return g
	}
	if g != nil && !shape.Known(g) {
		r.warn("custom-geometry", warn.ContentUnsupported, warn.Approximated, "the shape type "+strconv.Quote(g.Preset)+" is drawn as its bounding box")
	}
	return g
}

// outline reads the outline of a draw:path, draw:polygon, draw:polyline
// or draw:regular-polygon (ODF 1.3, Part 3, 10.3.7, 10.3.5, 10.3.4,
// 10.3.6) as a custom geometry: svg:d or draw:points in the coordinate
// space svg:viewBox fitted to the shape's box, or the regular polygon
// draw:corners, draw:concave and draw:sharpness describe. An outline
// that does not parse is drawn as the bounding box, with a warning.
func (r *reader) outline(el *odf.Element) *shape.Geometry {
	var c *shape.Custom
	view := viewBoxOf(el)
	switch el.Name.Local {
	case "path":
		c = odf.PathData(el.A(odf.NSSVG, "d"), view)
	case "polygon", "polyline":
		c = odf.Points(el.A(odf.NSDraw, "points"), view, el.Name.Local == "polygon")
	case "regular-polygon":
		n, _ := intconv.Atoi(el.A(odf.NSDraw, "corners"))
		sharp, _ := strconv.ParseFloat(strings.TrimSuffix(el.A(odf.NSDraw, "sharpness"), "%"), 64)
		c = odf.RegularPolygon(n, el.A(odf.NSDraw, "concave") == "true", sharp)
	}
	if c == nil {
		r.warn("custom-geometry", warn.ContentUnsupported, warn.Approximated, fmt.Sprintf("the outline of draw:%s is drawn as its bounding box", warn.Shown(el.Name.Local)))
		return nil
	}
	return &shape.Geometry{Custom: c}
}

// maxViewBox bounds a coordinate of an svg:viewBox read. Anti-DoS guard,
// not spec-mandated: a coordinate space of 10^12 units keeps the
// geometry's arithmetic finite, and no drawing needs more.
const maxViewBox = 1e12

// viewBoxOf returns a shape's svg:viewBox (ODF 1.3, Part 3, 19.574), the
// coordinate space of its svg:d or draw:points. A missing one, or one of
// zero width or height, is the empty rectangle, which the geometry engine
// reads as the shape's size in 1/100 mm, LibreOffice's unit.
func viewBoxOf(el *odf.Element) typeset.Rect {
	f := strings.FieldsFunc(el.A(odf.NSSVG, "viewBox"), func(r rune) bool { return r == ' ' || r == ',' || r == '\t' || r == '\n' || r == '\r' })
	if len(f) != 4 {
		return typeset.Rect{}
	}
	var v [4]float64
	for i, x := range f {
		n, err := strconv.ParseFloat(x, 64)
		if err != nil || !numeric.Finite(n) || math.Abs(n) > maxViewBox {
			return typeset.Rect{}
		}
		v[i] = n
	}
	if v[2] <= 0 || v[3] <= 0 {
		return typeset.Rect{X: v[0], Y: v[1]}
	}
	return typeset.Rect{X: v[0], Y: v[1], Width: v[2], Height: v[3]}
}

// hundredthMM is a point in 1/100 mm, the unit of a connector's route.
const hundredthMM = 2540.0 / 72

// connectorRoute reads the route LibreOffice writes on a connector as
// svg:d (ODF 1.3, Part 3, 19.530 on draw:connector): the path of the
// drawn connector in page coordinates in 1/100 mm, svg:viewBox giving
// only its size. It returns the route's bounding box in points and the
// geometry that draws it there; a zero box and nil without a route.
func connectorRoute(el *odf.Element) (typeset.Rect, *shape.Geometry) {
	d := el.A(odf.NSSVG, "d")
	if strings.TrimSpace(d) == "" {
		return typeset.Rect{}, nil
	}
	c := odf.PathData(d, typeset.Rect{})
	if c == nil {
		return typeset.Rect{}, nil
	}
	b, ok := odf.Bounds(c.Paths[0].Cmds)
	if !ok {
		return typeset.Rect{}, nil
	}
	*c.View = b
	c.Paths[0].Fill = shape.FillNone
	box := typeset.Rect{X: b.X / hundredthMM, Y: b.Y / hundredthMM, Width: b.Width / hundredthMM, Height: b.Height / hundredthMM}
	return box, &shape.Geometry{Custom: c}
}

// ellipseGeometry returns the outline of a draw:ellipse or draw:circle
// (ODF 1.3, Part 3, 10.3.8 and 10.3.9): the whole ellipse, or for a
// draw:kind (19.188) of section, cut or arc the part between
// draw:start-angle and draw:end-angle, counterclockwise from three
// o'clock: a section closed through the centre, a cut closed by its
// chord, an arc open and unfilled, as Impress draws them. The ellipse is
// drawn in a 2 by 2 space fitted to the box.
//
// # Corpus evidence
//
//   - libreoffice/odp: sd/tdf99497_CircleKind.odp's arc prints its curve
//     alone.
func ellipseGeometry(el *odf.Element) *shape.Geometry {
	kind := el.A(odf.NSDraw, "kind")
	if kind != "section" && kind != "cut" && kind != "arc" {
		return &shape.Geometry{Preset: "ellipse"}
	}
	start, _ := odf.ParseAngle(el.A(odf.NSDraw, "start-angle"), false)
	end, ok := odf.ParseAngle(el.A(odf.NSDraw, "end-angle"), false)
	if !ok {
		end = 360
	}
	lit := func(v ...float64) []shape.Arg {
		out := make([]shape.Arg, len(v))
		for i, x := range v {
			out[i] = shape.Arg{Value: x}
		}
		return out
	}
	var cmds []shape.Cmd
	switch kind {
	case "section":
		cmds = []shape.Cmd{{Kind: shape.CmdMove, Args: lit(1, 1)}, {Kind: shape.CmdAngleEllipseTo, Args: lit(1, 1, 1, 1, start, end)}, {Kind: shape.CmdClose}}
	case "cut":
		cmds = []shape.Cmd{{Kind: shape.CmdAngleEllipse, Args: lit(1, 1, 1, 1, start, end)}, {Kind: shape.CmdClose}}
	default:
		cmds = []shape.Cmd{{Kind: shape.CmdAngleEllipse, Args: lit(1, 1, 1, 1, start, end)}}
	}
	pd := shape.PathDef{Stroke: true, Cmds: cmds}
	if kind == "arc" {
		pd.Fill = shape.FillNone
	}
	return &shape.Geometry{Custom: &shape.Custom{View: &typeset.Rect{Width: 2, Height: 2}, Paths: []shape.PathDef{pd}}}
}
