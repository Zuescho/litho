package pptx

import (
	"fmt"
	"slices"

	"github.com/gotenberg/litho/pkg/internal/convert/slides"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// chartShapes returns the chart s with the shapes its drawing part draws
// over it (ECMA-376 Part 1, 21.3.2.18 userShapes), as a group of the
// frame's box: the chart fills it, and each shape anchored by fractions
// of the chart (21.3.2.21 relSizeAnchor) is read as a slide's shape and
// placed over the box its anchor's from and to markers give, its own
// a:xfrm offset left aside. A shape of absolute size (21.3.2.1
// absSizeAnchor) is left out and reported. s alone comes back when the
// part holds nothing drawn.
//
// # Corpus evidence
//
//   - libreoffice/pptx: chart2/tdf106217.pptx, PowerPoint prints the red
//     oval of the chart's drawing part over "UK", in the box of its
//     relSizeAnchor; the oval's a:xfrm offset lies outside the chart.
func (r *reader) chartShapes(c *shapeCtx, s *slides.Shape, part string, depth int) (*slides.Shape, error) {
	if depth >= maxGroupDepth {
		return s, nil
	}
	root, err := r.pkg.ParseXML(r.ctx, part, slices.Concat(understood, []string{ooxml.NSChartDrawing}))
	if err != nil {
		if isMalformed(err) {
			r.warn(warn.PartMalformed, warn.Omitted, fmt.Sprintf("the shapes over chart %s do not parse and are left out: %v", warn.Shown(s.Name), err))
			return s, nil
		}
		return nil, err
	}
	anchors, more := ooxml.ChartShapes(root)
	if more {
		r.warn(warn.LimitReached, warn.Omitted, fmt.Sprintf("chart %s holds more than %d shapes: the rest are left out", warn.Shown(s.Name), ooxml.MaxChartShapes))
	}
	w, h := s.Box.Width, s.Box.Height
	inner := &shapeCtx{layer: c.layer, sc: c.sc, ns: ooxml.NSChartDrawing, part: part, slide: c.slide, master: c.master}
	var over []*slides.Shape
	for _, a := range anchors {
		if a.Absolute {
			r.warn(warn.ContentUnsupported, warn.Omitted, fmt.Sprintf("a shape of absolute size over chart %s is left out", warn.Shown(s.Name)))
			continue
		}
		var got []*slides.Shape
		if err := r.shapeList(&got, inner, &ooxml.Element{Children: a.Objects}, depth+1); err != nil {
			return nil, err
		}
		box := typeset.Rect{X: float64(a.X * w), Y: float64(a.Y * h), Width: float64(a.Width * w), Height: float64(a.Height * h)}
		for _, k := range got {
			k.Box = box
		}
		over = append(over, got...)
	}
	if len(over) == 0 {
		return s, nil
	}
	ch := *s
	ch.Box = typeset.Rect{Width: w, Height: h}
	ch.Rotation, ch.FlipH, ch.FlipV = 0, false, false
	g := &slides.Shape{Kind: slides.KindGroup, Name: s.Name, Box: s.Box, Rotation: s.Rotation, FlipH: s.FlipH, FlipV: s.FlipV, Child: ch.Box}
	g.Kids = append([]*slides.Shape{&ch}, over...)
	return g, nil
}
