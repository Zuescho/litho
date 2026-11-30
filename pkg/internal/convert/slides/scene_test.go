package slides

import (
	"cmp"
	"errors"
	"math"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/effect"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// TestShape_SceneMapsLightsAndExtrudes checks that a shape in a 3-D scene
// is drawn through its camera, its front in the colour its rig lights it
// with, its text turned with it and kept as text, and the walls of its
// extrusion painted before its front.
func TestShape_SceneMapsLightsAndExtrudes(t *testing.T) {
	t.Parallel()
	s := box(100, 100, 200, 100, para("T", arial(20)))
	s.Fill = Fill{Kind: FillSolid, Color: css.Color{R: 197.0 / 255, G: 224.0 / 255, B: 180.0 / 255, A: 1}}
	s.Scene = &shape.Scene{Camera: "isometricOffAxis1Right", Rig: "harsh", Depth: 30, Side: colorOf(red)}
	pg := convert(t, deck(&Slide{Shapes: []*Shape{s}}), office.Options{}).Pages[0]
	var ps []placedPath
	paths(pg.Content, typeset.Identity, &ps)
	if len(ps) != 3 {
		t.Fatalf("%d paths, want two walls and the front", len(ps))
	}
	for _, w := range ps[:2] {
		if c := w.p.Fill.Color; c.G > 0.5 || c.R < 0.5 {
			t.Errorf("wall colour %+v, want a lit red", c)
		}
	}
	front := ps[2]
	if c := front.p.Fill.Color; !near(c.G*255, 187, 2) {
		t.Errorf("front colour %+v, want C5E0B4 lit by harsh light to A5BB96", c)
	}
	// isometricOffAxis1Right turns the shape's right side away: the front
	// is narrower than the box and its top edge slants.
	if b := front.bounds(); b.Width >= 200 || b.Height <= 100 {
		t.Errorf("front bounds %+v, want the box turned", b)
	}
	if r := find(t, pg, "T"); r.x <= 100 || r.x >= 300 {
		t.Errorf("text at %v, want it on the turned front", r.x)
	}
}

// TestShape_TextSceneExtrudesGlyphs checks that the text's own 3-D scene
// turns the text alone, about its lines, and extrudes the outlines of its
// glyphs into walls painted before it, the text staying text.
//
// # Corpus evidence
//
//   - openxmlsdk/pptx: v2FxTestFiles/presentation/Text_withExtrusion_100chars
//     prints its title and bullets tilted back by latitude 30, their
//     glyphs extruded 10 points in accent2 below them.
func TestShape_TextSceneExtrudesGlyphs(t *testing.T) {
	t.Parallel()
	s := box(100, 100, 400, 300, para("Hello", arial(40)))
	s.Text.Scene = &shape.Scene{Camera: "orthographicFront", HasRot: true, Lat: 30, Depth: 10, Side: colorOf(red)}
	pg := convert(t, deck(&Slide{Shapes: []*Shape{s}}), office.Options{}).Pages[0]
	var ps []placedPath
	paths(pg.Content, typeset.Identity, &ps)
	if len(ps) == 0 {
		t.Fatal("no walls under the text")
	}
	for _, p := range ps {
		// Red lit by the rig: a shade of red, or that with a white
		// highlight.
		if c := p.p.Fill.Color; c.R < c.G || c.G != c.B {
			t.Errorf("wall colour %+v, want a shade of red", c)
		}
	}
	// The line stays at the top of the box: the text turns about its
	// lines, not the box.
	if r := find(t, pg, "Hello"); r.y < 100 || r.y > 160 {
		t.Errorf("text baseline at %v, want it near the box's top", r.y)
	}
}

// TestShape_TextBevelLightsGlyphEdges checks that a text's own top bevel
// paints lit bands over its glyphs, lighter and darker than the glyphs'
// colour, the glyphs staying text in the colour the rig lights a front
// with; and that the bands of gradient text, and past the glyph cap, are
// left out with a warning.
func TestShape_TextBevelLightsGlyphEdges(t *testing.T) {
	t.Parallel()
	blue := css.Color{R: 0x5B / 255.0, G: 0x9B / 255.0, B: 0xD5 / 255.0, A: 1}
	st := arial(60)
	st.Color = blue
	s := box(50, 50, 600, 120, para("Bevel", st))
	s.Text.Scene = &shape.Scene{Camera: "orthographicFront", Rig: "threePt", Top: &shape.Bevel{Width: 3, Height: 3}}
	res := convert(t, deck(&Slide{Shapes: []*Shape{s}}), office.Options{})
	pg := res.Pages[0]
	var ps []placedPath
	paths(pg.Content, typeset.Identity, &ps)
	var lighter, darker int
	for _, p := range ps {
		if p.p.Fill == nil {
			continue
		}
		switch c := p.p.Fill.Color; {
		case c.B > blue.B+0.02:
			lighter++
		case c.B < blue.B-0.02:
			darker++
		}
	}
	if lighter == 0 || darker == 0 {
		t.Fatalf("%d lighter and %d darker bands, want both", lighter, darker)
	}
	var run *typeset.Text
	var walk func(frags []typeset.Fragment)
	walk = func(frags []typeset.Fragment) {
		for _, f := range frags {
			switch v := f.(type) {
			case *typeset.Text:
				run = v
			case *typeset.Group:
				walk(v.Content)
			}
		}
	}
	walk(pg.Content)
	if run == nil || run.Invisible {
		t.Fatal("the bevelled text is not kept as visible text")
	}
	if run.Color == colorOf(blue) {
		t.Error("the glyphs keep the unlit colour, want the rig's light on the face")
	}
	if hasWarning(res, "3-D bevel") {
		t.Errorf("warnings %v, want none", res.Warnings)
	}
	grad := arial(60)
	grad.Paint = &css.OfficeTextPaint{Gradient: []css.OfficeStop{{Pos: 0, Color: blue}, {Pos: 1, Color: css.Color{R: 1, A: 1}}}, Angle: 90}
	s = box(50, 50, 600, 120, para("Bevel", grad))
	s.Text.Scene = &shape.Scene{Camera: "orthographicFront", Rig: "threePt", Top: &shape.Bevel{Width: 3, Height: 3}}
	if res = convert(t, deck(&Slide{Shapes: []*Shape{s}}), office.Options{}); !hasWarning(res, "filled with a gradient") {
		t.Errorf("warnings %v, want the bevel of gradient text reported", res.Warnings)
	}
	long := strings.Repeat("W", maxSolidGlyphs+1)
	s = box(50, 50, 600, 120, para(long, arial(4)))
	s.Text.Scene = &shape.Scene{Camera: "orthographicFront", Top: &shape.Bevel{Width: 1, Height: 1}}
	res = convert(t, deck(&Slide{Shapes: []*Shape{s}}), office.Options{})
	if !hasWarning(res, "3-D bevel of more than") {
		t.Errorf("warnings %v, want the glyph cap reported", res.Warnings)
	}
}

// TestShape_PerspectiveProjectsFrontAndText checks that a shape under a
// perspective camera is drawn projected: its front a path whose side
// nearer the viewpoint prints taller than the other, the walls of its extrusion before
// it, and its text as glyph outlines over the same text set invisible.
func TestShape_PerspectiveProjectsFrontAndText(t *testing.T) {
	t.Parallel()
	s := box(100, 100, 200, 100, para("T", arial(20)))
	s.Fill = Fill{Kind: FillSolid, Color: css.Color{G: 1, A: 1}}
	s.Scene = &shape.Scene{Camera: "perspectiveContrastingLeftFacing", Depth: 40, Side: colorOf(red)}
	pg := convert(t, deck(&Slide{Shapes: []*Shape{s}}), office.Options{}).Pages[0]
	var ps []placedPath
	paths(pg.Content, typeset.Identity, &ps)
	var front *placedPath
	walls := 0
	for i, p := range ps {
		switch c := p.p.Fill.Color; {
		case c.G > 0.5 && c.R < 0.5:
			front = &ps[i]
		case c.R > 0.5 && c.G < 0.5:
			if front != nil {
				t.Error("a wall paints over the front")
			}
			walls++
		}
	}
	if front == nil || walls == 0 {
		t.Fatalf("front %v, %d walls: want both", front, walls)
	}
	if front.m != typeset.Identity {
		t.Errorf("front under %+v, want it projected on the page", front.m)
	}
	// The camera turns the front's right side toward the viewpoint: it
	// prints taller than the left.
	left, right := edgeHeight(front.p.Ops, true), edgeHeight(front.p.Ops, false)
	if right <= left+1 {
		t.Errorf("left side %v tall, right %v, want the near right side taller", left, right)
	}
	var visible, hidden int
	var walk func(frags []typeset.Fragment)
	walk = func(frags []typeset.Fragment) {
		for _, f := range frags {
			switch v := f.(type) {
			case *typeset.Text:
				if v.Invisible {
					hidden++
				} else {
					visible++
				}
			case *typeset.Group:
				walk(v.Content)
			}
		}
	}
	walk(pg.Content)
	if hidden != 1 || visible != 0 {
		t.Errorf("%d invisible and %d visible runs, want the text once, invisible over its outlines", hidden, visible)
	}
}

// edgeHeight returns how far apart in y the two leftmost corners of the
// quadrilateral ops lie, or the two rightmost when left is false.
func edgeHeight(ops []typeset.PathOp, left bool) float64 {
	var pts []typeset.Point
	for _, op := range ops {
		if op.Kind != typeset.ClosePath {
			pts = append(pts, op.P[0])
		}
	}
	slices.SortFunc(pts, func(a, b typeset.Point) int { return cmp.Compare(a.X, b.X) })
	if len(pts) < 4 {
		return 0
	}
	if !left {
		pts = pts[len(pts)-2:]
	}
	return math.Abs(pts[1].Y - pts[0].Y)
}

// TestShape_BevelPaintsBetweenFillAndLine checks that a top bevel's lit
// bands paint over a shape's fill and under its dashed line, and that a
// solid line the bevel covers is drawn by the bands alone.
func TestShape_BevelPaintsBetweenFillAndLine(t *testing.T) {
	t.Parallel()
	s := box(100, 100, 200, 100)
	s.Text = nil
	s.Fill = Fill{Kind: FillSolid, Color: css.Color{R: 0x5B / 255.0, G: 0x9B / 255.0, B: 0xD5 / 255.0, A: 1}}
	s.Line = Line{Width: 2, Color: css.Color{R: 1, A: 1}}
	s.Scene = &shape.Scene{Camera: "orthographicFront", Top: &shape.Bevel{Width: 10, Height: 10}}
	pg := convert(t, deck(&Slide{Shapes: []*Shape{s}}), office.Options{}).Pages[0]
	var solid []placedPath
	paths(pg.Content, typeset.Identity, &solid)
	for _, p := range solid {
		if p.p.Stroke != nil {
			t.Fatal("a solid line the bevel covers is stroked over the bands")
		}
	}
	s.Line.Dash = []float64{4, 2}
	pg = convert(t, deck(&Slide{Shapes: []*Shape{s}}), office.Options{}).Pages[0]
	var ps []placedPath
	paths(pg.Content, typeset.Identity, &ps)
	fill, line, bands := -1, -1, 0
	for i, p := range ps {
		switch {
		case p.p.Stroke != nil:
			line = i
		case fill < 0:
			fill = i
		default:
			if line >= 0 {
				t.Error("a band paints over the line")
			}
			bands++
		}
	}
	if fill < 0 || line < 0 || bands < 4 {
		t.Fatalf("fill %d, line %d, %d bands: want the fill, the bands of four sides, then the line", fill, line, bands)
	}
}

// TestShape_PictureBevelOverlaysTheLight checks that a picture's top
// bevel paints over the picture as overlays of each band's light, the
// picture kept whole under them, and under the picture's line.
func TestShape_PictureBevelOverlaysTheLight(t *testing.T) {
	t.Parallel()
	pic := &Shape{Kind: KindPicture, Box: typeset.Rect{X: 100, Y: 100, Width: 200, Height: 100}, Picture: tinyPicture(t)}
	pic.Line = Line{Width: 2, Color: css.Color{R: 1, A: 1}}
	pic.Scene = &shape.Scene{Camera: "orthographicFront", Top: &shape.Bevel{Width: 10, Height: 10}}
	pg := convert(t, deck(&Slide{Shapes: []*Shape{pic}}), office.Options{}).Pages[0]
	var order []string
	var walk func(frags []typeset.Fragment, blend typeset.BlendMode)
	walk = func(frags []typeset.Fragment, blend typeset.BlendMode) {
		for _, f := range frags {
			switch v := f.(type) {
			case *typeset.Group:
				b := blend
				if v.Blend != typeset.BlendNormal {
					b = v.Blend
				}
				walk(v.Content, b)
			case *typeset.Image:
				order = append(order, "image")
			case *typeset.Path:
				switch {
				case v.Stroke != nil:
					order = append(order, "line")
				case blend == typeset.BlendMultiply:
					order = append(order, "dark")
				case blend == typeset.BlendColorDodge:
					order = append(order, "light")
				}
			}
		}
	}
	walk(pg.Content, typeset.BlendNormal)
	got := strings.Join(slices.Compact(order), " ")
	if !strings.HasPrefix(got, "image ") || !strings.HasSuffix(got, " line") || !strings.Contains(got, "dark") || !strings.Contains(got, "light") {
		t.Errorf("paint order %q, want the image, light and dark overlays, then the line", got)
	}
}

// TestShape_WireframeWithoutALineStrokesBlack checks that the wireframe
// of a shape without a line is stroked in black, 0.75 point wide, and that
// a shape's own line strokes its wireframe.
func TestShape_WireframeWithoutALineStrokesBlack(t *testing.T) {
	t.Parallel()
	s := box(100, 100, 200, 100)
	s.Text = nil
	s.Fill = Fill{Kind: FillSolid, Color: red}
	s.Scene = &shape.Scene{Camera: "isometricOffAxis1Right", Material: "legacyWireframe", Depth: 30, Side: colorOf(red)}
	pg := convert(t, deck(&Slide{Shapes: []*Shape{s}}), office.Options{}).Pages[0]
	var ps []placedPath
	paths(pg.Content, typeset.Identity, &ps)
	strokes := 0
	for _, p := range ps {
		if st := p.p.Stroke; st != nil {
			strokes++
			if c := st.Color; c.R != 0 || c.G != 0 || c.B != 0 || st.Width != wireframeWidth {
				t.Errorf("edges stroked %+v at %v, want black at %v", c, st.Width, wireframeWidth)
			}
		}
	}
	if strokes == 0 {
		t.Error("no wireframe edge stroked")
	}
	s.Line = Line{Width: 2, Color: css.Color{B: 1, A: 1}}
	if l := wireLine(s); l != &s.Line {
		t.Errorf("wireframe line %+v, want the shape's own", l)
	}
}

// hasWarning reports whether a warning of doc's says part.
func hasWarning(doc *typeset.Document, part string) bool {
	for _, w := range doc.Warnings {
		if strings.Contains(w.Message, part) {
			return true
		}
	}
	return false
}

// TestShape_SphereLitAsImpressLightsIt checks that a sphere is drawn as a
// picture clipped to its outline, lit as Impress lights the sphere of
// libreoffice/odp sd/tdf169675_3d_object_anim.odp: its left edge in the
// ambient light alone, its centre lit and highlighted.
func TestShape_SphereLitAsImpressLightsIt(t *testing.T) {
	t.Parallel()
	c := css.Color{R: 0x72 / 255.0, G: 0x9F / 255.0, B: 0xCF / 255.0, A: 1}
	gray := func(v float64) css.Color { return css.Color{R: v, G: v, B: v, A: 1} }
	sp := &Sphere{Color: c, Ambient: gray(0.4), Specular: gray(1), Shininess: 15,
		Lights: []SceneLight{{Dir: [3]float64{0.57735026918963, 0.57735026918963, 0.57735026918963}, Color: gray(0.8), Specular: true}}}
	near := func(got float64, want uint8) bool { return math.Abs(got*255-float64(want)) <= 3 }
	if e := sp.lit(-0.999, 0); !near(e.R, 0x2E) || !near(e.G, 0x40) || !near(e.B, 0x54) {
		t.Errorf("left edge %+v, want 2E4054", e)
	}
	if m := sp.lit(0, 0); !near(m.R, 0x8E) || !near(m.G, 0xB4) || !near(m.B, 0xDB) {
		t.Errorf("centre %+v, want 8EB4DB", m)
	}
	s := &Shape{Kind: KindSphere, Box: typeset.Rect{X: 100, Y: 100, Width: 80, Height: 80}, Sphere: sp}
	pg := convert(t, deck(&Slide{Shapes: []*Shape{s}}), office.Options{}).Pages[0]
	var images, clips int
	var walk func(frags []typeset.Fragment)
	walk = func(frags []typeset.Fragment) {
		for _, f := range frags {
			switch v := f.(type) {
			case *typeset.Image:
				images++
			case *typeset.Group:
				if v.Clip != nil {
					clips++
				}
				walk(v.Content)
			}
		}
	}
	walk(pg.Content)
	if images != 1 || clips == 0 {
		t.Errorf("%d pictures, %d clips: want the lit picture clipped to the outline", images, clips)
	}
}

// TestShape_TextBevelChargedGlyphByGlyph lays a bevel 2^31 - 1 EMU wide
// on 1,500 glyphs under a budget of 16 MiB: each glyph's bands are charged
// as they are made, so the refusal comes once the bands held pass the
// budget, with a few times the budget allocated, where every glyph's bands
// were made before any was charged.
func TestShape_TextBevelChargedGlyphByGlyph(t *testing.T) {
	st := arial(10)
	s := box(0, 0, 700, 500, para(strings.Repeat("Bevel ", 300), st))
	s.Text.Scene = &shape.Scene{Camera: "orthographicFront", Rig: "threePt", Top: &shape.Bevel{Width: 1e9, Height: 1e9}}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err := peakOf(t, deck(&Slide{Shapes: []*Shape{s}}), 16<<20)
	runtime.ReadMemStats(&after)
	if !errors.Is(err, limits.ErrMemoryBudget) {
		t.Fatalf("error %v, want the budget's refusal", err)
	}
	if alloc := after.TotalAlloc - before.TotalAlloc; alloc > 512<<20 {
		t.Errorf("the refused bevel allocated %d MiB, want under 512", alloc>>20)
	}
}

// TestShape_SpheresTakeTheSlidesEffectPixels draws spheres against the
// slide's effect pixels (effect.MaxPagePixels), each pixel of which every
// light lights: a sphere whose picture the slide's pixels still hold is a
// lit picture, one past them a flat disc in its colour, with a warning,
// where a slide of 200 spheres 2,000 points wide was lit pixel by pixel
// for minutes.
func TestShape_SpheresTakeTheSlidesEffectPixels(t *testing.T) {
	t.Parallel()
	gray := css.Color{R: 0.8, G: 0.8, B: 0.8, A: 1}
	sp := &Sphere{Color: css.Color{R: 0.5, A: 1}, Ambient: gray, Specular: gray, Shininess: 15,
		Lights: []SceneLight{{Dir: [3]float64{0, 0, 1}, Color: gray, Specular: true}}}
	s := &Shape{Kind: KindSphere, Sphere: sp}
	box := typeset.Rect{Width: 200, Height: 200}
	b := &builder{ctx: t.Context(), warned: map[string]bool{}}
	lit := b.sphere(s, box)
	if g, ok := lit[0].(*typeset.Group); !ok || len(g.Content) != 1 {
		t.Fatalf("a sphere on an empty slide drew %+v, want a lit picture", lit)
	}
	b.effectPixels.Take(effect.Resolution{W: 8192, H: 8150})
	flat := b.sphere(s, box)
	if p, ok := flat[0].(*typeset.Path); !ok || p.Fill == nil || p.Fill.Color.R != 0.5 {
		t.Errorf("a sphere past the slide's pixels drew %+v, want a disc in its colour", flat)
	}
	if len(b.warnings) != 1 || b.warnings[0].Code != warn.LimitReached {
		t.Errorf("warnings %+v, want the flat disc reported", b.warnings)
	}
}

// TestText_RadialPaintOnWarpedText checks that a path gradient filling a
// warped body's run is drawn linear with a warning, and an unwarped one
// radial without.
func TestText_RadialPaintOnWarpedText(t *testing.T) {
	t.Parallel()
	st := arial(40)
	st.Paint = &css.OfficeTextPaint{Gradient: []css.OfficeStop{{Pos: 0, Color: css.Color{R: 1, G: 1, B: 1, A: 1}}, {Pos: 1, Color: css.Color{R: 0.75, A: 1}}}, Radial: true}
	for _, warped := range []bool{false, true} {
		s := box(50, 50, 400, 120, para("Radial", st))
		if warped {
			s.Text.Warp = &shape.TextWarp{Preset: "textArchUp"}
		}
		d := deck(&Slide{Shapes: []*Shape{s}})
		d.Effects = EffectsPowerPoint
		res := convert(t, d, office.Options{})
		if got := hasWarning(res, "warped text is drawn linear"); got != warped {
			t.Errorf("warped %v: warning %v, want %v", warped, got, warped)
		}
	}
}
