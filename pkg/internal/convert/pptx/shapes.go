package pptx

import (
	"fmt"
	"math"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/convert/slides"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// The graphic data URIs of a graphic frame (ECMA-376 Part 1, 20.1.2.2.17
// graphicData; 19.3.2.4 for the OLE object).
const (
	uriTable = "http://schemas.openxmlformats.org/drawingml/2006/table"
	uriChart = "http://schemas.openxmlformats.org/drawingml/2006/chart"
	// uriChartEx is an Office 2016 chart (MS-ODRAWXML, 2.24 cx:chart:
	// funnel, waterfall, sunburst, treemap, histogram, box and whisker),
	// which PowerPoint wraps in an mc:AlternateContent requiring the cx1
	// or cx2 namespace, its Fallback a picture of the chart.
	uriChartEx = "http://schemas.microsoft.com/office/drawing/2014/chartex"
	uriDiagram = "http://schemas.openxmlformats.org/drawingml/2006/diagram"
	uriOLE     = "http://schemas.openxmlformats.org/presentationml/2006/ole"
)

// shapeCtx is where a shape tree is read: its layer, the colour scope its
// shapes resolve in, the namespace of its elements (PresentationML, or the
// diagram drawing's), the part its relationships belong to, and the fill
// a member of a group takes for grpFill.
type shapeCtx struct {
	layer *layer
	sc    scope
	ns    string
	part  string
	// slide marks the slide's own tree, whose placeholders print; a
	// layout's or master's placeholders are prompts and never print.
	slide bool
	// master marks a master's or a layout's tree shown under a slide: its
	// shapes repeat on every slide that shows them, as a page's
	// background does, and are pagination artifacts (ISO 32000-1,
	// 14.8.2.2.2).
	master bool
	group  *slides.Fill
	// title collects the text of the slide's title placeholder.
	title string
	// fontColor, when not nil, is the colour every font reference of the
	// tree takes: a diagram drawing's, from its colour definition.
	fontColor *ooxml.Element
	// bg is the slide's background, which a shape filled with it takes
	// (19.3.1.43 sp useBgFill); nil off a slide.
	bg *slides.Fill
}

// kid returns el's child local in el's own namespace.
func kid(el *ooxml.Element, local string) *ooxml.Element {
	if el == nil {
		return nil
	}
	return el.Child(el.Space, local)
}

// shapeList reads the shapes of the shape tree or group tree into out, in
// stacking order (ECMA-376 Part 1, 19.3.1.45 spTree). It stops with
// errStop past [maxShapes].
func (r *reader) shapeList(out *[]*slides.Shape, c *shapeCtx, tree *ooxml.Element, depth int) error {
	for _, el := range tree.Kids() {
		if el.Space != c.ns {
			continue
		}
		switch el.Local {
		case "sp", "cxnSp", "pic", "graphicFrame", "grpSp":
		case "contentPart":
			r.warn(warn.ContentUnsupported, warn.Omitted, "ink drawn on a slide is left out")
			continue
		default:
			continue
		}
		if err := r.ctx.Err(); err != nil {
			return err
		}
		r.shapes++
		if r.shapes > maxShapes {
			r.warn(warn.LimitReached, warn.Omitted, fmt.Sprintf("the presentation holds more than %d shapes: the rest are left out", maxShapes))
			return errStop
		}
		if hidden(el) {
			continue
		}
		if _, isPh := phOf(el); isPh && !c.slide {
			continue
		}
		var s *slides.Shape
		var err error
		switch el.Local {
		case "sp", "cxnSp":
			s = r.autoShape(c, el)
		case "pic":
			s = r.picture(c, el)
		case "graphicFrame":
			s, err = r.graphicFrame(c, el, depth)
		case "grpSp":
			s, err = r.group(c, el, depth)
		}
		if err != nil {
			return err
		}
		if s != nil {
			s.Decorative = s.Decorative || c.master
			*out = append(*out, s)
		}
	}
	return nil
}

// nvProps returns a shape's non-visual drawing properties, its cNvPr
// (20.1.2.2.8).
func nvProps(el *ooxml.Element) *ooxml.Element {
	for _, nv := range el.Kids() {
		if strings.HasPrefix(nv.Local, "nv") {
			if pr := kid(nv, "cNvPr"); pr != nil {
				return pr
			}
		}
	}
	return nil
}

// hidden reports a shape its cNvPr hides.
func hidden(el *ooxml.Element) bool {
	return boolAttr(nvProps(el), "hidden", false)
}

// spPr returns a shape's properties, p:spPr (or the diagram drawing's).
func spPr(el *ooxml.Element) *ooxml.Element {
	if el.Local == "grpSp" {
		return kid(el, "grpSpPr")
	}
	return kid(el, "spPr")
}

// placement is a shape's transform (20.1.7.6 xfrm): its box in its
// parent's coordinates, its rotation and flips, and for a group the child
// box (20.1.7.5 chOff and chExt).
type placement struct {
	box          typeset.Rect
	rot          float64
	flipH, flipV bool
	child        typeset.Rect
}

// readXfrm reads an a:xfrm or p:xfrm, false when it lacks off or ext.
func readXfrm(x *ooxml.Element) (placement, bool) {
	var p placement
	off, ext := x.Child(ooxml.NSA, "off"), x.Child(ooxml.NSA, "ext")
	if off == nil || ext == nil {
		return p, false
	}
	p.box = typeset.Rect{X: emuAttr(off, "x"), Y: emuAttr(off, "y"), Width: max(0, emuAttr(ext, "cx")), Height: max(0, emuAttr(ext, "cy"))}
	p.rot, p.flipH, p.flipV = ooxml.Transform2D(x)
	if co, ce := x.Child(ooxml.NSA, "chOff"), x.Child(ooxml.NSA, "chExt"); co != nil && ce != nil {
		p.child = typeset.Rect{X: emuAttr(co, "x"), Y: emuAttr(co, "y"), Width: max(0, emuAttr(ce, "cx")), Height: max(0, emuAttr(ce, "cy"))}
	}
	return p, true
}

// placeOf returns the transform of the first shape of chain that has one:
// a placeholder without its own xfrm takes its layout's or master's
// (19.3.1.36).
func placeOf(chain []*ooxml.Element) (placement, bool) {
	for _, el := range chain {
		x := spPr(el).Child(ooxml.NSA, "xfrm")
		if el.Local == "graphicFrame" {
			x = kid(el, "xfrm")
		}
		if p, ok := readXfrm(x); ok {
			return p, true
		}
	}
	return placement{}, false
}

// place sets s's box, rotation and flips from chain, false when no shape
// of the chain places it.
func place(s *slides.Shape, chain []*ooxml.Element) bool {
	p, ok := placeOf(chain)
	if !ok {
		return false
	}
	s.Box, s.Rotation, s.FlipH, s.FlipV = p.box, p.rot, p.flipH, p.flipV
	return true
}

// geometryOf returns the geometry of the first shape of chain that sets
// one (20.1.9.18 prstGeom with its 20.1.9.5 avLst, 20.1.9.8 custGeom),
// through the shared DrawingML reader; nil for a plain rectangle.
func (r *reader) geometryOf(chain []*ooxml.Element) *shape.Geometry {
	for _, el := range chain {
		pr := spPr(el)
		if pr == nil {
			continue
		}
		g := ooxml.ParseGeometry(pr)
		if g == nil {
			continue
		}
		if g.Custom == nil && (g.Preset == "rect" || g.Preset == "") && len(g.Adjust) == 0 {
			return nil
		}
		return g
	}
	return nil
}

// styleRefs returns the p:style of the first shape of chain that has one
// (20.1.2.2.37 style).
func styleRefs(chain []*ooxml.Element) *ooxml.Element {
	for _, el := range chain {
		if st := kid(el, "style"); st != nil {
			return st
		}
	}
	return nil
}

// href returns the target of a hyperlink element (21.1.2.3.5 hlinkClick)
// of part: an external relationship's URI, "" for an internal jump or
// none.
func (r *reader) href(part string, h *ooxml.Element) string {
	if h == nil {
		return ""
	}
	id, _ := h.AttrNS(ooxml.NSR, "id")
	if id == "" {
		return ""
	}
	if rel, ok := r.pkg.RelationshipByID(r.ctx, part, id); ok && rel.External {
		return rel.Target
	}
	return ""
}

// jump returns the 1-based show position of the slide a hyperlink element
// of part jumps to (19.3.1.19 hlinkClick with the actions of 21.1.2.3.5:
// ppaction://hlinkshowjump?jump= nextslide, previousslide, firstslide or
// lastslide from the slide being read, ppaction://hlinksldjump with its
// relationship to a slide), 0 for none or a slide past the show's ends.
func (r *reader) jump(part string, h *ooxml.Element) int {
	action := strings.TrimSpace(attr(h, "action"))
	n := 0
	switch {
	case strings.HasPrefix(action, "ppaction://hlinkshowjump"):
		_, to, _ := strings.Cut(action, "jump=")
		switch to {
		case "nextslide":
			n = r.cur + 1
		case "previousslide":
			n = r.cur - 1
		case "firstslide":
			n = 1
		case "lastslide":
			n = r.slideCount
		}
	case strings.HasPrefix(action, "ppaction://hlinksldjump"):
		id, _ := h.AttrNS(ooxml.NSR, "id")
		if rel, ok := r.pkg.RelationshipByID(r.ctx, part, id); ok && !rel.External {
			n = r.slideAt[rel.Target]
		}
	}
	if n < 1 || n > r.slideCount {
		return 0
	}
	return n
}

// footerKind reports a date, footer, slide number or header placeholder.
func footerKind(p placeholder) bool {
	switch p.typ {
	case "dt", "ftr", "sldNum", "hdr":
		return true
	}
	return false
}

// autoShape reads a p:sp or p:cxnSp (19.3.1.43 sp, 19.3.1.19 cxnSp): its
// placement, geometry, fill, line and text, each inherited from its
// placeholders as far as the slide leaves them unset. A placeholder
// without text is an empty prompt whose text never prints, its fill and
// outline only; a date, footer or slide number
// placeholder prints when the slide's layout has one of its type, or when
// it places itself (its own spPr xfrm), as PowerPoint prints a slide's
// shapes.
//
// # Corpus evidence
//
//   - litho/pptx: a slide's slide number placeholder prints the slide's number
//     at the slide's own place when its layout holds one, and nothing when
//     only the master does, whatever the master's p:hf says; a placeholder
//     no layer places prints nothing.
//   - libreoffice/pptx: sd/n778859's slide number placeholder, of idx
//     4294967295 and its own xfrm, whose layout holds none, prints "1";
//     no other slide of the PPTX corpora holds a date, footer or slide
//     number placeholder its layout lacks.
//   - libreoffice/pptx: sd/tdf104015's empty title placeholder prints its red fill and
//     blue outline.
//   - libreoffice/pptx: sd/tdf127964's rectangle filled with the background
//     prints white over the white slide, not its style's accent1;
//     sd/tdf105150's hides the red frame under it.
func (r *reader) autoShape(c *shapeCtx, el *ooxml.Element) *slides.Shape {
	chain := inherited(c.layer, el)
	p, isPh := phOf(el)
	nv := nvProps(el)
	if isPh && footerKind(p) && c.layer.parent.find(p) == nil && spPr(el).Child(ooxml.NSA, "xfrm") == nil {
		return nil
	}
	s := &slides.Shape{Kind: slides.KindGeometry, Name: attr(nv, "name"), Href: r.href(c.part, nv.Child(ooxml.NSA, "hlinkClick")), Jump: r.jump(c.part, nv.Child(ooxml.NSA, "hlinkClick"))}
	s.Alt, s.Decorative = ooxml.Describe(nv)
	if !place(s, chain) {
		// Impress drops a placeholder neither the slide, its layout nor
		// its master places.
		return nil
	}
	s.Geometry = r.geometryOf(chain)
	if el.Local == "cxnSp" && s.Geometry == nil {
		s.Geometry = &shape.Geometry{Preset: "line"}
	}
	style := styleRefs(chain)
	fc := &fillCtx{sc: c.sc, part: c.part, group: c.group}
	s.Fill = r.shapeFill(fc, chain, style)
	if boolAttr(el, "useBgFill", false) && c.bg != nil {
		// A shape filled with the background of a slide without one is
		// white, as the slide prints.
		s.Fill = *c.bg
		if s.Fill.Kind == slides.FillNone {
			s.Fill = slides.Fill{Kind: slides.FillSolid, Color: css.Color{R: 1, G: 1, B: 1, A: 1}}
		}
		if s.Fill.Kind == slides.FillPicture && !s.Fill.Tile && c.group == nil {
			s.Fill.Picture = r.slideWindow(s.Fill.Picture, s.Box)
		}
	}
	s.Line = r.shapeLine(fc, chain, style)
	turn := s.Rotation
	r.effects(fc, chain, style, s)
	r.effectList(chain, style, fc, s)
	fixGradient(s, chain, turn)
	if el.Local == "sp" {
		ref := style.Child(ooxml.NSA, "fontRef")
		if ref != nil && c.fontColor != nil {
			ref = &ooxml.Element{Space: ref.Space, Local: ref.Local, Attrs: ref.Attrs, Children: []*ooxml.Element{c.fontColor}}
		}
		s.Text = r.textBody(c, chain, p, ref)
		if s.Text != nil {
			fitInsets(s.Text, chain, s.Box, s.Geometry)
		}
	}
	if isPh {
		if s.Text == nil || empty(s.Text) {
			// The prompt text never prints; the outline and fill do.
			if s.Fill.Kind == slides.FillNone && s.Line.Width == 0 {
				return nil
			}
			s.Text = nil
		}
		if p.class() == "title" && c.title == "" && s.Text != nil {
			c.title = plain(s.Text)
		}
		if p.class() == "title" && c.slide && s.Text != nil {
			s.Text.Heading = true
		}
	}
	if tx := kid(el, "txXfrm"); tx != nil && s.Text != nil {
		return splitText(s, tx)
	}
	return s
}

// fitInsets shrinks the text insets a shape's body properties state when
// a side's pair reaches across the room it has, as Impress applies them
// (oox TextBodyProperties::pushTextDistances): the left and right insets
// against the shape's width, the top and bottom ones against its
// geometry's text rectangle, each pair losing half the excess.
//
// # Corpus evidence
//
//   - libreoffice/pptx: sd-data/TextDistancesInsets3's 2 cm boxes with 0 and 4 cm
//     top and bottom insets print their text above the box.
func fitInsets(b *slides.TextBody, chain []*ooxml.Element, box typeset.Rect, g *shape.Geometry) {
	var set [4]bool
	for _, el := range chain {
		pr := kid(el, "txBody").Child(ooxml.NSA, "bodyPr")
		for side, name := range [4]string{"tIns", "rIns", "bIns", "lIns"} {
			if _, ok := pr.Attr(name); ok {
				set[side] = true
			}
		}
	}
	fit := func(a, b *float64, room float64) {
		if room > 0 && *a+*b >= room {
			d := float64((*a + *b - room) / 2)
			*a, *b = *a-d, *b-d
		}
	}
	if set[css.Left] && set[css.Right] {
		fit(&b.Insets[css.Left], &b.Insets[css.Right], box.Width)
	}
	if set[css.Top] && set[css.Bottom] {
		fit(&b.Insets[css.Top], &b.Insets[css.Bottom], shape.TextRect(g, box).Height)
	}
}

// splitText returns a diagram drawing's shape whose text sits in a box of
// its own (MS-ODRAWXML, 2.4.2 txXfrm) as a group of the shape without its
// text and a shape of the text alone in that box. The box's rotation
// turns the text further than the shape, as Impress adds it to the
// shape's.
//
// # Corpus evidence
//
//   - libreoffice/pptx: sd/smartart-rotation2's three shapes turned half a turn with
//     their txXfrm turned half a turn print their text upright.
func splitText(s *slides.Shape, tx *ooxml.Element) *slides.Shape {
	p, ok := readXfrm(tx)
	if !ok {
		return s
	}
	text := &slides.Shape{Kind: slides.KindGeometry, Name: s.Name, Box: p.box, Rotation: math.Mod(s.Rotation+p.rot, 360), FlipH: p.flipH, FlipV: p.flipV, Text: s.Text}
	shape := *s
	shape.Text = nil
	g := &slides.Shape{Kind: slides.KindGroup, Name: s.Name, Kids: []*slides.Shape{&shape, text}}
	g.Box = union(g.Kids)
	g.Child = g.Box
	return g
}

// effects reads the 3-D scene and shape (20.1.4.1.26 scene3d, 20.1.5.12
// sp3d) of the first shape of chain that sets them, else of the theme's
// effect style the shape's style references (20.1.4.2.7 effectRef,
// 20.1.4.1.11 effectStyle, which holds them as a shape's properties do):
// a parallel or perspective camera becomes s's scene, which maps or
// projects the shape and lights it, its top bevel drawn as lit bands, its
// extrusion in the extrusion colour ([ooxml.ExtrusionColor]); a camera
// 20.1.10.47 does not list is reported and the shape prints flat, and a
// bottom bevel is reported. fc resolves the extrusion colour.
//
// # Corpus evidence
//
//   - libreoffice/pptx: oox/camera-rotation-revolution-nonwps's text box of camera
//     revolution 90 degrees prints turned a quarter anticlockwise, its
//     rectangle of 305 degrees turned 55 degrees clockwise.
func (r *reader) effects(fc *fillCtx, chain []*ooxml.Element, style *ooxml.Element, s *slides.Shape) {
	props := make([]*ooxml.Element, 0, len(chain)+1)
	for _, el := range chain {
		props = append(props, spPr(el))
	}
	if ref := style.Child(ooxml.NSA, "effectRef"); ref != nil {
		if idx, ok := intAttr(ref, "idx"); ok && idx >= 1 && idx <= len(fc.sc.theme.effects) {
			props = append(props, fc.sc.theme.effects[idx-1])
		}
	}
	for _, pr := range props {
		sc, ok := ooxml.ParseScene3D(pr)
		if !ok {
			continue
		}
		if !sc.Scene.Drawn() {
			r.warn(warn.ContentUnsupported, warn.Approximated, "an unknown 3-D camera is not drawn: the shape prints flat")
			return
		}
		if sc.BottomBevel {
			r.warn(warn.ContentUnsupported, warn.Approximated, "a 3-D bottom bevel is not drawn")
		}
		scene := sc.Scene
		fill := s.Fill.Color
		if s.Fill.Kind == slides.FillGradient && s.Fill.Gradient != nil && len(s.Fill.Gradient.Stops) > 0 {
			fill = s.Fill.Gradient.Stops[0].Color
		}
		ext, hasExt := fc.sc.color(sc.Extrusion, fc.ph)
		side := ooxml.ExtrusionColor(ext, s.Line.Color, fill, hasExt, s.Line.Width > 0 && s.Line.Color.A > 0)
		scene.Side = typeset.Color{R: side.R, G: side.G, B: side.B, A: side.A}
		s.Scene = &scene
		return
	}
}

// fixGradient turns a shape's linear gradient so it keeps the direction
// PowerPoint gives it on the page: the gradient's angle turned by the
// shape's whole rotation, or, when the gradient does not rotate with the
// shape (20.1.8.33 gradFill rotWithShape false), by its camera's turn
// alone, not its own rotation turn (20.1.7.6 xfrm rot): the camera turns
// the shape as drawn, its fill with it.
//
// # Corpus evidence
//
//   - libreoffice/pptx: oox/Scene3d_orthographicFront's wave, of a
//     left-to-right gradient that does not rotate with it, turned a
//     quarter anticlockwise by its camera, prints its gradient from the
//     bottom up.
func fixGradient(s *slides.Shape, chain []*ooxml.Element, turn float64) {
	if s.Fill.Kind != slides.FillGradient || s.Fill.Gradient.Radial {
		return
	}
	page := s.Rotation
	for _, el := range chain {
		if g := spPr(el).Child(ooxml.NSA, "gradFill"); g != nil {
			if v, ok := g.Attr("rotWithShape"); ok && !ooxml.OnOff(v, true) {
				page = s.Rotation - turn
			}
			break
		}
	}
	if d := page - s.Rotation; d != 0 {
		g := *s.Fill.Gradient
		g.Angle = math.Mod(g.Angle+d+720, 360)
		s.Fill.Gradient = &g
	}
}

// group reads a p:grpSp (19.3.1.22): its box and child space, and its
// members in the child space; members with grpFill take the group's
// fill.
func (r *reader) group(c *shapeCtx, el *ooxml.Element, depth int) (*slides.Shape, error) {
	if depth >= maxGroupDepth {
		r.warn(warn.LimitReached, warn.Omitted, fmt.Sprintf("shape groups nested deeper than %d are left out", maxGroupDepth))
		return nil, nil
	}
	nv := nvProps(el)
	s := &slides.Shape{Kind: slides.KindGroup, Name: attr(nv, "name"), Href: r.href(c.part, nv.Child(ooxml.NSA, "hlinkClick")), Jump: r.jump(c.part, nv.Child(ooxml.NSA, "hlinkClick"))}
	s.Alt, s.Decorative = ooxml.Describe(nv)
	pr := kid(el, "grpSpPr")
	p, ok := readXfrm(pr.Child(ooxml.NSA, "xfrm"))
	if ok {
		s.Box, s.Rotation, s.FlipH, s.FlipV, s.Child = p.box, p.rot, p.flipH, p.flipV, p.child
		if s.Child.Width <= 0 || s.Child.Height <= 0 {
			s.Child = typeset.Rect{}
		}
	}
	inner := *c
	if f, ok := r.fillOf(&fillCtx{sc: c.sc, part: c.part, group: c.group}, pr); ok {
		inner.group = &f
	}
	if err := r.shapeList(&s.Kids, &inner, el, depth+1); err != nil {
		return nil, err
	}
	c.title = inner.title
	if !ok {
		// A group without a transform places its members in its parent's
		// space: its box is their union.
		s.Box = union(s.Kids)
	}
	if len(s.Kids) == 0 {
		return nil, nil
	}
	return s, nil
}

// union returns the bounding box of the shapes' boxes.
func union(kids []*slides.Shape) typeset.Rect {
	var u typeset.Rect
	for i, k := range kids {
		b := k.Box
		if i == 0 {
			u = b
			continue
		}
		x0, y0 := min(u.X, b.X), min(u.Y, b.Y)
		x1, y1 := max(u.X+u.Width, b.X+b.Width), max(u.Y+u.Height, b.Y+b.Height)
		u = typeset.Rect{X: x0, Y: y0, Width: x1 - x0, Height: y1 - y0}
	}
	return u
}
