package ooxml

import (
	"encoding/xml"
	"math"
	"strconv"

	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/shape"
)

// Element returns the laid out shape s as the shape element a diagram's
// saved drawing holds (MS-ODRAWXML, 2.4 dsp:sp), in the namespace space:
// its spPr with the geometry a point states, else the preset geometry
// unless a rectangle, and the fill, line and effects of its data when
// draws is set; its style, each style matrix
// reference carrying the colour the colour definition gives it; and its
// text as [DiagramShape.TextBody] returns it.
func (s *DiagramShape) Element(space, preset string, draws bool) *Element {
	sp := &Element{Space: space, Local: "sp"}
	pr := &Element{Space: space, Local: "spPr"}
	switch {
	case draws && s.Geometry != nil:
		pr.Children = append(pr.Children, s.Geometry)
	case draws && preset != "rect":
		pr.Children = append(pr.Children, newA("prstGeom", []string{"prst", preset}, s.avLst(preset)))
	}
	if draws {
		if f := fillChild(s.FillSpPr); f != nil {
			pr.Children = append(pr.Children, f)
		}
		if ln := s.LineSpPr.Child(NSA, "ln"); ln != nil {
			pr.Children = append(pr.Children, ln)
		}
		if fx := effectChild(s.FillSpPr); fx != nil {
			pr.Children = append(pr.Children, fx)
		}
		pr.Children = append(pr.Children, s.threeD()...)
	}
	sp.Children = append(sp.Children, pr)
	style := &Element{Space: space, Local: "style"}
	for _, ref := range []struct {
		ref, col *Element
		local    string
	}{{s.Style.Line, s.StyleColor.Line, "lnRef"}, {s.Style.Fill, s.StyleColor.Fill, "fillRef"}, {s.Style.Effect, s.StyleColor.Effect, "effectRef"}, {s.Style.Font, s.StyleColor.Font, "fontRef"}} {
		if ref.ref == nil {
			continue
		}
		e := &Element{Space: NSA, Local: ref.local, Attrs: ref.ref.Attrs, Children: ref.ref.Children}
		if ref.col != nil {
			e.Children = []*Element{ref.col}
		}
		style.Children = append(style.Children, e)
	}
	sp.Children = append(sp.Children, style)
	if tb := s.TextBody(space); tb != nil {
		sp.Children = append(sp.Children, tb)
	}
	return sp
}

// threeD returns the 3-D scene and shape the shape takes as DrawingML
// shape properties (20.1.4.1.26 scene3d, 20.1.5.12 sp3d): its data
// point's own, else its style label's when the label gives the shape a
// depth, a bevel or a camera other than the front one (21.4.4.8
// styleLbl); nil for none. A label's front camera over a flat shape
// changes nothing PowerPoint prints, and is left out.
func (s *DiagramShape) threeD() []*Element {
	scene, sp := s.FillSpPr.Child(NSA, "scene3d"), s.FillSpPr.Child(NSA, "sp3d")
	if scene != nil || sp != nil {
		var out []*Element
		for _, e := range []*Element{scene, sp} {
			if e != nil {
				out = append(out, e)
			}
		}
		return out
	}
	if s.Style.Scene == nil && s.Style.Shape3D == nil {
		return nil
	}
	cam := attrOr(s.Style.Scene.Child(NSA, "camera"), "prst")
	shaped := s.Style.Shape3D != nil && (len(s.Style.Shape3D.Attrs) > 0 || len(s.Style.Shape3D.Kids()) > 0)
	if !shaped && (cam == "" || cam == "orthographicFront") {
		return nil
	}
	var out []*Element
	if s.Style.Scene != nil {
		out = append(out, &Element{Space: NSA, Local: "scene3d", Attrs: s.Style.Scene.Attrs, Children: s.Style.Scene.Children})
	}
	if s.Style.Shape3D != nil {
		out = append(out, &Element{Space: NSA, Local: "sp3d", Attrs: s.Style.Shape3D.Attrs, Children: s.Style.Shape3D.Children})
	}
	return out
}

// avLst returns the adjust values of the shape's layout shape as the
// avLst of its preset (21.4.3.1 adj; 20.1.9.5 avLst): an angle in
// degrees written in 60000ths of a degree, any other value, a share of
// the shape's size, in 100000ths. An index the preset does not have is
// left out.
//
// # Corpus evidence
//
//   - openxmlsdk/pptx: O12_templates/CycleDiagram_TP10174326's cycle8
//     states each pie's angles in degrees (270 to 342 for the first of
//     five): Office prints five wedges of 72 degrees around the circle.
//   - openxmlsdk/pptx: O12_templates/HorizHierChart_TP10220217's
//     hierarchy2 boxes state roundRect 0.1: Office rounds a 170.6 by 85.7
//     point box by 8.57 points, 0.1 of its shorter side (the preset's
//     default would give 14.3).
func (s *DiagramShape) avLst(preset string) *Element {
	av := newA("avLst", nil)
	adjust := s.adjust
	if adjust == nil && s.tmpl != nil {
		adjust = s.tmpl.adjust
	}
	if len(adjust) == 0 {
		return av
	}
	names, angles := shape.AdjustGuides(preset)
	for _, a := range adjust {
		if a.Idx < 1 || a.Idx > len(names) {
			continue
		}
		unit := 100000.0
		if angles[a.Idx-1] {
			unit = 60000
		}
		v := math.Round(a.Val * unit)
		av.Children = append(av.Children, newA("gd", []string{"name", names[a.Idx-1], "fmla", "val " + strconv.FormatFloat(v, 'f', -1, 64)}))
	}
	return av
}

// fillChild returns the fill among e's children, nil for none.
func fillChild(e *Element) *Element {
	for _, k := range e.Kids() {
		if k.Space != NSA {
			continue
		}
		switch k.Local {
		case "noFill", "solidFill", "gradFill", "blipFill", "pattFill", "grpFill":
			return k
		}
	}
	return nil
}

// geometryChild returns the preset or custom geometry of spPr e (20.1.9.18
// prstGeom, 20.1.9.8 custGeom), nil for none. A shape the user changed in
// a diagram keeps its new geometry in its presentation point's spPr, and a
// point's own spPr may state one: either replaces the layout shape's
// preset.
//
// # Corpus evidence
//
//   - openxmlsdk/pptx: O14ISOStrict/Graphics/5.9.3.7_unfinished_.pptx's
//     second diagram, without a saved drawing: PowerPoint draws the
//     smiley face its first picture placeholder's presentation point
//     states, and the triangle the custom geometry of the "Blah" point
//     states, where the layout gives rounded rectangles and a rectangle.
func geometryChild(e *Element) *Element {
	for _, k := range e.Kids() {
		if k.Space == NSA && (k.Local == "prstGeom" || k.Local == "custGeom") {
			return k
		}
	}
	return nil
}

// effectChild returns the effect list or effect container of spPr e
// (20.1.8.26 effectLst, 20.1.8.25 effectDag), nil for none: a diagram
// point's own effects, the background's included, are drawn under its
// shape as a shape's are.
//
// # Corpus evidence
//
//   - openxmlsdk/pptx: O14ISOStrict/Graphics/5.9.3.7_unfinished_.pptx,
//     whose diagram has no saved drawing: PowerPoint casts the outer
//     shadow of the diagram's translucent background, the interior
//     printed (220, 198, 197) where the fill alone over white gives
//     (242, 220, 219), and the enlarged shadow of the P4 point under its
//     shape.
func effectChild(e *Element) *Element {
	for _, k := range e.Kids() {
		if k.Space == NSA && (k.Local == "effectLst" || k.Local == "effectDag") {
			return k
		}
	}
	return nil
}

// newA returns a new DrawingML element with the attributes of the name and
// value pairs kv and the children kids.
func newA(local string, kv []string, kids ...*Element) *Element {
	return &Element{Space: NSA, Local: local, Attrs: attrList(kv...), Children: kids}
}

// attrList returns the attributes of the name and value pairs kv.
func attrList(kv ...string) []xml.Attr {
	var out []xml.Attr
	for i := 0; i+1 < len(kv); i += 2 {
		out = append(out, xml.Attr{Name: xml.Name{Local: kv[i]}, Value: kv[i+1]})
	}
	return out
}

// withAttrSet returns list with the attribute name set to v.
func withAttrSet(list []xml.Attr, name, v string) []xml.Attr {
	for i := range list {
		if list[i].Name.Local == name {
			list[i].Value = v
			return list
		}
	}
	return append(list, attrList(name, v)...)
}

// pPrWith returns a copy of the paragraph properties e, a new a:pPr when
// nil, with the attribute name set to v.
func pPrWith(e *Element, name, v string) *Element {
	out := &Element{Space: NSA, Local: "pPr"}
	if e != nil {
		*out = *e
		out.Attrs = append([]xml.Attr(nil), e.Attrs...)
	}
	out.Attrs = withAttrSet(out.Attrs, name, v)
	return out
}

// TextBody returns the shape's text as a txBody in the namespace space:
// its data's body properties with the anchor, insets and autofit the text
// algorithm set, its data's list style, and its paragraphs with the level,
// margin, indent, alignment, spacing and bullet the algorithm set; nil for
// no text.
func (s *DiagramShape) TextBody(space string) *Element {
	if len(s.Paragraphs) == 0 {
		return nil
	}
	body := &Element{Space: NSA, Local: "bodyPr"}
	// Text the sizing gave a size is set at it, as PowerPoint saves the
	// text it sizes: with noAutofit.
	sized := !s.Autofit && s.FontSize > 0 && s.text
	if s.BodyPr != nil {
		body.Attrs = append([]xml.Attr(nil), s.BodyPr.Attrs...)
		for _, k := range s.BodyPr.Kids() {
			if (s.Autofit || sized) && (k.Local == "normAutofit" || k.Local == "spAutoFit" || k.Local == "noAutofit") {
				continue
			}
			body.Children = append(body.Children, k)
		}
	}
	if s.Anchor != "" {
		body.Attrs = withAttrSet(body.Attrs, "anchor", s.Anchor)
	}
	for i, name := range [4]string{"lIns", "tIns", "rIns", "bIns"} {
		if s.Inset[i] {
			body.Attrs = withAttrSet(body.Attrs, name, strconv.FormatInt(s.Insets[i], 10))
		}
	}
	switch {
	case s.Autofit:
		body.Children = append(body.Children, newA("normAutofit", nil))
	case sized:
		body.Children = append(body.Children, newA("noAutofit", nil))
	}
	tb := &Element{Space: space, Local: "txBody", Children: []*Element{body}}
	if s.ListStyle != nil {
		tb.Children = append(tb.Children, s.ListStyle)
	}
	for _, p := range s.Paragraphs {
		ppr := pPrWith(p.PPr, "lvl", strconv.Itoa(max(0, min(p.Level, 8))))
		if p.HasMarL {
			ppr.Attrs = withAttrSet(ppr.Attrs, "marL", strconv.FormatInt(p.MarL, 10))
		}
		if p.HasIndent {
			ppr.Attrs = withAttrSet(ppr.Attrs, "indent", strconv.FormatInt(p.Indent, 10))
		}
		if p.Align != "" {
			ppr.Attrs = withAttrSet(ppr.Attrs, "algn", p.Align)
		}
		// 21.1.2.2.7 pPr: lnSpc and spcAft come first among its children,
		// before the bullet properties.
		var spacing []*Element
		if p.LineSpacing > 0 {
			spacing = append(spacing, newA("lnSpc", nil, newA("spcPct", []string{"val", strconv.FormatInt(p.LineSpacing, 10)})))
		}
		if p.SpaceAfter > 0 {
			spacing = append(spacing, newA("spcAft", nil, newA("spcPct", []string{"val", strconv.FormatInt(p.SpaceAfter, 10)})))
		}
		if len(spacing) > 0 {
			ppr.Children = append(spacing, ppr.Children...)
		}
		if p.Bullet {
			var kids []*Element
			for _, k := range ppr.Children {
				switch k.Local {
				case "buNone", "buChar", "buAutoNum", "buBlip":
					continue
				}
				kids = append(kids, k)
			}
			kids = append(kids, newA("buChar", []string{"char", "•"}))
			ppr.Children = kids
		} else if ppr.Child(NSA, "buChar") == nil && ppr.Child(NSA, "buAutoNum") == nil && ppr.Child(NSA, "buBlip") == nil {
			ppr.Children = append(append([]*Element(nil), ppr.Children...), newA("buNone", nil))
		}
		out := &Element{Space: NSA, Local: "p", Children: []*Element{ppr}}
		for _, k := range p.Source.Kids() {
			if k.Space != NSA || (k.Local != "r" && k.Local != "br" && k.Local != "fld") {
				continue
			}
			if size := s.FontSize; size > 0 {
				if p.Level > 0 && s.ChildFontSize > 0 {
					size = s.ChildFontSize
				}
				k = sizedRun(k, size)
			}
			out.Children = append(out.Children, k)
		}
		tb.Children = append(tb.Children, out)
	}
	return tb
}

// sizedRun returns a run whose rPr sets no size with the size pt.
func sizedRun(run *Element, pt float64) *Element {
	rpr := run.Child(NSA, "rPr")
	if _, ok := rpr.Attr("sz"); ok {
		return run
	}
	out := *run
	out.Children = nil
	nr := &Element{Space: NSA, Local: "rPr"}
	if rpr != nil {
		*nr = *rpr
		nr.Attrs = append([]xml.Attr(nil), rpr.Attrs...)
	}
	nr.Attrs = withAttrSet(nr.Attrs, "sz", strconv.Itoa(numeric.ClampInt(math.Round(pt*100), 0, maxDiagramFontSize*100)))
	out.Children = append(out.Children, nr)
	for _, k := range run.Children {
		if k != rpr {
			out.Children = append(out.Children, k)
		}
	}
	return &out
}
