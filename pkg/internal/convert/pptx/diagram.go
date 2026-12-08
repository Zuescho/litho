package pptx

import (
	"fmt"
	"math"

	"github.com/gotenberg/litho/pkg/internal/convert/slides"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// emuPerPoint is the EMUs in a point (ECMA-376 Part 1, 20.1.2.1).
const emuPerPoint = 12700

// diagramParts are the parts of a SmartArt diagram a graphic frame names
// (21.4.2.5 relIds: the data model, layout, quick style and colours).
type diagramParts struct {
	data, layout, style, colors string
}

// diagram reads a SmartArt graphic frame (ECMA-376 Part 1, 21.4 dgm:relIds)
// as Impress draws it: the group of shapes its drawing part holds when
// PowerPoint saved one with shapes (MS-ODRAWXML, 2.4: the dsp:drawing the
// data part's dsp:dataModelExt names), else the shapes the layout engine
// lays out from the data model, layout definition, quick style and
// colours; the data model's background first. A saved drawing's font
// references take the last text colour of the colour definition's node0
// label, as Impress gives them.
//
// # Corpus evidence
//
//   - libreoffice/pptx: sd/bnc862510_6's drawing, whose font reference names lt1 on
//     a white box, prints its text in node0's dk1.
//   - libreoffice/pptx: sd/smartart-cycle's five ellipses on a circle with an arrow
//     between each two, laid out from the layout definition, its drawing
//     part empty.
func (r *reader) diagram(c *shapeCtx, data *ooxml.Element, s *slides.Shape, depth int) (*slides.Shape, error) {
	if depth >= maxGroupDepth {
		return nil, nil
	}
	ids := data.Child(nsDgm, "relIds")
	var parts diagramParts
	for _, p := range []struct {
		name string
		dst  *string
	}{{"dm", &parts.data}, {"lo", &parts.layout}, {"qs", &parts.style}, {"cs", &parts.colors}} {
		if id, ok := ids.AttrNS(ooxml.NSR, p.name); ok {
			if rel, ok := r.pkg.RelationshipByID(r.ctx, c.part, id); ok && !rel.External && r.pkg.Has(rel.Target) {
				*p.dst = rel.Target
			}
		}
	}
	dataRoot, err := r.diagramPart(parts.data)
	if err != nil {
		return nil, err
	}
	d := ooxml.ParseDiagram(dataRoot, nil, nil, nil)
	s.Kind = slides.KindGroup
	// The diagram's shapes are placed in the frame's coordinates, from its
	// top left corner.
	s.Child = typeset.Rect{Width: s.Box.Width, Height: s.Box.Height}
	inner := &shapeCtx{layer: c.layer, sc: c.sc, ns: nsDSP, part: parts.data}
	if bg := r.diagramShape(inner, &ooxml.DiagramShape{W: emu(s.Box.Width), H: emu(s.Box.Height), FillSpPr: d.Background, LineSpPr: d.Whole}, "rect", 0, 0); bg != nil && (bg.Fill.Kind != slides.FillNone || bg.Line.Width > 0) {
		s.Kids = append(s.Kids, bg)
	}
	if part := r.diagramDrawing(c, d); part != "" {
		colors, err := r.diagramPart(parts.colors)
		if err != nil {
			return nil, err
		}
		root, err := r.pkg.ParseXML(r.ctx, part, understood)
		if err != nil {
			if isMalformed(err) {
				r.warn(warn.PartMalformed, warn.Omitted, fmt.Sprintf("the SmartArt drawing %s does not parse and is left out: %v", warn.Shown(part), err))
				return nil, nil
			}
			return nil, err
		}
		drawn := &shapeCtx{layer: c.layer, sc: c.sc, ns: nsDSP, part: part}
		// Impress gives the drawing's font references the last text colour
		// of the colour definition's node0 label.
		if cd := ooxml.ParseDiagram(nil, nil, nil, colors).Colors["node0"]; cd != nil && len(cd.TextFill) > 0 {
			drawn.fontColor = cd.TextFill[len(cd.TextFill)-1]
		}
		if err := r.shapeList(&s.Kids, drawn, root.Child(nsDSP, "spTree"), depth+1); err != nil {
			return nil, err
		}
	} else {
		var roots [3]*ooxml.Element
		for i, p := range []string{parts.layout, parts.style, parts.colors} {
			if roots[i], err = r.diagramPart(p); err != nil {
				return nil, err
			}
		}
		d = ooxml.ParseDiagram(dataRoot, roots[0], roots[1], roots[2])
		if d.Layout == nil {
			r.warn(warn.ContentUnsupported, warn.Omitted, "a SmartArt diagram without a saved drawing or a layout definition is left out")
			return nil, nil
		}
		root := d.LayOut(emu(s.Box.Width), emu(s.Box.Height), func(ds *ooxml.DiagramShape) bool {
			return r.diagramTextFits(inner, ds)
		})
		for _, k := range root.Kids {
			if k.Name == "background" && k.FillSpPr == d.Background {
				continue
			}
			r.diagramShapes(&s.Kids, inner, k, 0, 0, 0)
		}
		r.shrinkGroups(s.Kids, roots[0])
		fitAgain(s.Kids)
		r.diagramCamera(d, s)
	}
	if len(s.Kids) == 0 {
		return nil, nil
	}
	return s, nil
}

// diagramCamera turns the shapes a diagram laid out, the background
// aside, by the parallel camera its document point states (21.4.3.7 pt
// type doc, its spPr's 20.1.4.1.26 scene3d) as one plane about the
// frame's centre: each shape's centre moves as the camera maps the
// frame's plane, and the shape takes the camera, which turns it about
// its own centre, where its own scene has a front camera or none. A
// perspective camera is not drawn, with a warning.
//
// # Corpus evidence
//
//   - openxmlsdk/pptx: O14ISOStrict/Graphics/5.9.3.7_unfinished_'s
//     hProcess7, whose document point states isometricOffAxis1Right,
//     prints its five tiles as one turned row, the first lowest.
func (r *reader) diagramCamera(d *ooxml.Diagram, s *slides.Shape) {
	var pr *ooxml.Element
	for _, p := range d.Points {
		if p.Type == "doc" {
			pr = p.SpPr
			break
		}
	}
	sc, ok := ooxml.ParseScene3D(pr)
	if !ok || sc.Scene.Camera == "orthographicFront" && !sc.Scene.HasRot {
		return
	}
	if !sc.Scene.Parallel() {
		r.warn(warn.ContentUnsupported, warn.Approximated, "a SmartArt diagram's own 3-D camera is not drawn: the diagram prints flat")
		return
	}
	frame := typeset.Rect{Width: s.Box.Width, Height: s.Box.Height}
	cam := sc.Scene
	cam.Depth, cam.Z, cam.Top, cam.Material = 0, 0, nil, ""
	m := cam.Map(frame, 0, false, false)
	for i, k := range s.Kids {
		if i == 0 && k.Name == "" {
			// The background stays flat.
			continue
		}
		cx, cy := k.Box.X+float64(k.Box.Width/2), k.Box.Y+float64(k.Box.Height/2)
		nx := float64(m.A*cx) + float64(m.C*cy) + m.E
		ny := float64(m.B*cx) + float64(m.D*cy) + m.F
		k.Box.X += nx - cx
		k.Box.Y += ny - cy
		if k.Scene == nil {
			c := cam
			k.Scene = &c
		} else if k.Scene.Camera == "orthographicFront" && !k.Scene.HasRot {
			k.Scene.Camera = cam.Camera
			k.Scene.Lat, k.Scene.Lon, k.Scene.Rev, k.Scene.HasRot = cam.Lat, cam.Lon, cam.Rev, cam.HasRot
		}
	}
}

// diagramTextFits reports whether the text of a laid out shape fits it,
// measured as the slide builder draws it (slides.TextFits). Measuring
// counts nothing against the reader's caps: the shape is read again to be
// drawn.
func (r *reader) diagramTextFits(c *shapeCtx, ds *ooxml.DiagramShape) bool {
	runes := r.runes
	defer func() { r.runes = runes }()
	s := r.diagramShape(c, ds, ds.Preset(), 0, 0)
	if s == nil {
		return true
	}
	if s.Kind == slides.KindGroup {
		// A text turned against its shape is the group's last kid.
		for _, k := range s.Kids {
			if k.Text != nil {
				s = k
			}
		}
	}
	return s.Text == nil || slides.TextFits(r.ctx, r.fonts, s)
}

// fitAgain makes the shrinking text bodies of shapes laid out from a
// diagram's data fit their text again rather than take a saved scale:
// nothing saved a scale for a layout litho computed.
//
// # Corpus evidence
//
//   - libreoffice/pptx: sd/smartart-autofit-sync and sd/smartart-dir, laid
//     out from their data, print their text whole only when it fits again.
func fitAgain(shapes []*slides.Shape) {
	for _, k := range shapes {
		if k.Text != nil {
			k.Text.SavedFit = false
		}
		fitAgain(k.Kids)
	}
}

// shrinkGroups ties the text bodies of a laid out diagram's shapes into
// shrink groups, one per layout node name whose primary font size a
// layout node's own constraints make equal among its descendants
// (21.4.2.8 constr type primFontSz, for des, op equ, forName), so the
// builder shrinks the text of all of them by one scale, the smallest any
// needs, as Impress syncs a SmartArt diagram's font heights (oox
// Shape::syncDiagramFontHeights); a constraint inside a choose or for
// the children alone, and any other shape, fits alone.
//
// # Corpus evidence
//
//   - libreoffice/pptx: sd/smartart-maxdepth's "parTxOnly" nodes, made equal by a
//     constraint of a dgm:else branch, print "first" broken as "fi rs t"
//     and "second" as "se co nd", each at its own size;
//     sd/smartart-background's "node" children, made equal for ch,
//     print "Backgrou nd" smaller than "should", "be" and "green";
//     sd/smartart-vertical-block-list holds its constraint for des in
//     its layout node's own list.
func (r *reader) shrinkGroups(shapes []*slides.Shape, layoutDef *ooxml.Element) {
	equal := map[string]bool{}
	var walk func(e *ooxml.Element, depth int)
	walk = func(e *ooxml.Element, depth int) {
		if depth > maxGroupDepth*4 {
			return
		}
		for _, k := range e.Kids() {
			if k.Local == "constrLst" && e.Local == "layoutNode" {
				for _, c := range k.Kids() {
					if c.Local == "constr" && attr(c, "type") == "primFontSz" && attr(c, "for") == "des" && attr(c, "op") == "equ" && attr(c, "forName") != "" {
						equal[attr(c, "forName")] = true
					}
				}
			}
			walk(k, depth+1)
		}
	}
	walk(layoutDef, 0)
	ids := map[string]int{}
	var tie func(list []*slides.Shape)
	tie = func(list []*slides.Shape) {
		for _, k := range list {
			if k.Text != nil && equal[k.Name] {
				id, ok := ids[k.Name]
				if !ok {
					r.shrinkGroupCount++
					id = r.shrinkGroupCount
					ids[k.Name] = id
				}
				k.Text.ShrinkGroup = id
			}
			tie(k.Kids)
		}
	}
	tie(shapes)
}

// emu converts points to whole EMUs.
func emu(pt float64) int64 {
	return int64(math.Round(pt * emuPerPoint))
}

// diagramPart parses a diagram part, nil for none or one that does not
// parse (with a warning).
func (r *reader) diagramPart(part string) (*ooxml.Element, error) {
	if part == "" {
		return nil, nil
	}
	root, err := r.pkg.ParseXML(r.ctx, part, understood)
	if err != nil {
		if isMalformed(err) {
			r.warn(warn.PartMalformed, warn.Approximated, fmt.Sprintf("the SmartArt part %s does not parse: %v", warn.Shown(part), err))
			return nil, nil
		}
		return nil, err
	}
	return root, nil
}

// diagramDrawing returns the drawing part PowerPoint saved for a diagram
// when it holds shapes, as Impress takes it over its own layout: the
// first dsp:dataModelExt relationship of the slide whose drawing holds a
// dsp:sp; "" for none.
func (r *reader) diagramDrawing(c *shapeCtx, d *ooxml.Diagram) string {
	for _, id := range d.Drawings {
		rel, ok := r.pkg.RelationshipByID(r.ctx, c.part, id)
		if !ok || rel.External || !r.pkg.Has(rel.Target) {
			continue
		}
		root, err := r.pkg.ParseXML(r.ctx, rel.Target, understood)
		if err != nil {
			if r.stop(err) {
				return ""
			}
			// A drawing that does not parse is no drawing: the layout
			// engine draws the diagram.
			continue
		}
		if root.Find(nsDSP, "sp") != nil {
			return rel.Target
		}
	}
	return ""
}

// diagramShapes appends a laid out shape and its kids to out, flattened
// into the frame's coordinates: a group draws only its kids, a shape
// draws itself under its kids.
func (r *reader) diagramShapes(out *[]*slides.Shape, c *shapeCtx, ds *ooxml.DiagramShape, ox, oy int64, depth int) {
	if depth >= maxGroupDepth {
		return
	}
	x, y := ox+ds.X, oy+ds.Y
	if !ds.Group {
		if s := r.diagramShape(c, ds, ds.Preset(), x, y); s != nil {
			*out = append(*out, s)
		}
	}
	for _, k := range ds.Kids {
		r.diagramShapes(out, c, k, x, y, depth+1)
	}
}

// diagramShape returns a laid out shape at x, y as a slide shape, read
// through the drawing's shape reader: a dsp:sp made of its preset, the
// fill, line and effects of its data, its style references with the colour
// definition's colours, and its text. A shape without a geometry Impress
// draws (no preset, a hidden geometry, an unconverted connector) prints
// its text alone; nil when nothing prints.
func (r *reader) diagramShape(c *shapeCtx, ds *ooxml.DiagramShape, preset string, x, y int64) *slides.Shape {
	box := typeset.Rect{X: float64(x) / emuPerPoint, Y: float64(y) / emuPerPoint, Width: float64(max(0, ds.W)) / emuPerPoint, Height: float64(max(0, ds.H)) / emuPerPoint}
	draws := preset != "" && shape.Known(&shape.Geometry{Preset: preset})
	sp := ds.Element(nsDSP, preset, draws)
	style := sp.Child(nsDSP, "style")
	s := &slides.Shape{Kind: slides.KindGeometry, Name: ds.Name, Box: box, Rotation: float64(ds.Rot) / 60000}
	chain := []*ooxml.Element{sp}
	fc := &fillCtx{sc: c.sc, part: c.part}
	if draws {
		s.Geometry = r.geometryOf(chain)
		s.Fill = r.shapeFill(fc, chain, style)
		s.Line = r.shapeLine(fc, chain, style)
		r.effects(fc, chain, style, s)
		r.effectList(chain, style, fc, s)
	}
	s.Text = r.textBody(c, chain, placeholder{}, style.Child(ooxml.NSA, "fontRef"))
	if s.Text != nil && empty(s.Text) {
		s.Text = nil
	}
	if rot := math.Mod(ds.DiagramRot, 360); rot != 0 {
		// The layout shape's rotation turns the geometry inside its box:
		// a quarter turn swaps the box's sides about its centre.
		if q := math.Mod(math.Abs(rot), 180); q == 90 {
			cx, cy := s.Box.X+float64(s.Box.Width/2), s.Box.Y+float64(s.Box.Height/2)
			s.Box = typeset.Rect{X: cx - float64(s.Box.Height/2), Y: cy - float64(s.Box.Width/2), Width: s.Box.Height, Height: s.Box.Width}
		}
		s.Rotation += rot
	}
	if !draws && s.Text == nil {
		return nil
	}
	if ds.TextRot != 0 && s.Text != nil {
		return turnText(s, float64(ds.TextRot))
	}
	return s
}

// turnText returns s as a group of the shape without its text and the
// text alone, turned by rot degrees against the shape (21.4.2.1 tx
// autoTxRot, as Impress turns a diagram text upright).
func turnText(s *slides.Shape, rot float64) *slides.Shape {
	text := &slides.Shape{Kind: slides.KindGeometry, Name: s.Name, Box: s.Box, Rotation: s.Rotation + rot, Text: s.Text}
	if math.Mod(math.Abs(rot), 180) == 90 {
		cx, cy := s.Box.X+float64(s.Box.Width/2), s.Box.Y+float64(s.Box.Height/2)
		text.Box = typeset.Rect{X: cx - float64(s.Box.Height/2), Y: cy - float64(s.Box.Width/2), Width: s.Box.Height, Height: s.Box.Width}
	}
	body := *s
	body.Text = nil
	g := &slides.Shape{Kind: slides.KindGroup, Name: s.Name, Kids: []*slides.Shape{&body, text}}
	g.Box = union(g.Kids)
	g.Child = g.Box
	return g
}
