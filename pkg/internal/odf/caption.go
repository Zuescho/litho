package odf

import (
	"fmt"
	"math"

	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// CaptionGeometry returns the outline of a draw:caption (ODF 1.3, Part 3,
// 10.3.11): its rectangle, filled and stroked, and its callout line,
// stroked, from the middle of the rectangle's side nearest the caption
// point to that point, draw:caption-point-x and -y (19.120, 19.121),
// which are relative to the shape's corner. The line is straight, a
// caption's simplest kind; nil without a caption point or for a box of
// no size, w by h points.
func CaptionGeometry(el *Element, w, h float64) *shape.Geometry {
	px, okX := Length(el.A(NSDraw, "caption-point-x"))
	py, okY := Length(el.A(NSDraw, "caption-point-y"))
	if !okX || !okY || w <= 0 || h <= 0 {
		return nil
	}
	// The side whose outward direction points most at the caption point.
	dx, dy := (px-float64(w/2))/w, (py-float64(h/2))/h
	sx, sy := w/2, 0.0
	switch {
	case math.Abs(dx) >= math.Abs(dy) && dx < 0:
		sx, sy = 0, h/2
	case math.Abs(dx) >= math.Abs(dy):
		sx, sy = w, h/2
	case dy > 0:
		sx, sy = w/2, h
	}
	rect := Points(fmt.Sprintf("0,0 %g,0 %g,%g 0,%g", w, w, h, h), typeset.Rect{Width: w, Height: h}, true)
	line := Points(fmt.Sprintf("%g,%g %g,%g", sx, sy, px, py), typeset.Rect{Width: w, Height: h}, false)
	if rect == nil || line == nil {
		return nil
	}
	rect.Paths = append(rect.Paths, line.Paths...)
	return &shape.Geometry{Custom: rect}
}
