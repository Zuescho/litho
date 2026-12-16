package pptx

import (
	"bytes"
	"context"
	"fmt"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/warn"
	"image"
	"image/color"
	"image/png"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/slides"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// pngBytes returns a 4 by 2 red PNG.
func pngBytes(t testing.TB) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 4, 2))
	for y := range 2 {
		for x := range 4 {
			img.Set(x, y, color.RGBA{R: 255, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

// sp returns an autoshape named name of geometry and properties spPr
// content, with an optional p:style.
func sp(name, spPr, style string) string {
	return `<p:sp><p:nvSpPr><p:cNvPr id="3" name="` + name + `"/><p:cNvSpPr/><p:nvPr/></p:nvSpPr><p:spPr><a:xfrm rot="5400000" flipH="1"><a:off x="12700" y="25400"/><a:ext cx="127000" cy="254000"/></a:xfrm>` +
		spPr + `</p:spPr>` + style + `</p:sp>`
}

// TestShapes_DashesAsPowerPointStrokesThem checks the dashes of a 4-point
// line as PowerPoint strokes them in litho/pptx line-dashes: under a round
// cap each dash a width shorter and each gap a width longer, the rule of
// Word and Excel; under a flat cap the preset's lengths.
func TestShapes_DashesAsPowerPointStrokesThem(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		dash, cap string
		want      []float64
		wantCap   slides.Cap
	}{
		{"dot", "rnd", []float64{0, 16}, slides.CapRound},
		{"sysDot", "rnd", []float64{0, 8}, slides.CapRound},
		{"dash", "rnd", []float64{12, 16}, slides.CapRound},
		{"sysDash", "rnd", []float64{8, 8}, slides.CapRound},
		{"lgDashDotDot", "rnd", []float64{28, 16, 0, 16, 0, 16}, slides.CapRound},
		{"dash", "flat", []float64{16, 12}, slides.CapFlat},
		{"dashDot", "flat", []float64{16, 12, 4, 12}, slides.CapFlat},
		{"dash", "sq", []float64{16, 12}, slides.CapFlat},
	} {
		ln := `<a:ln w="50800" cap="` + tc.cap + `"><a:solidFill><a:srgbClr val="1F4E79"/></a:solidFill><a:prstDash val="` + tc.dash + `"/></a:ln>`
		doc, _ := readDeck(t, testDeck{slides: []testSlide{{tree: sp("line", `<a:prstGeom prst="line"/>`+ln, "")}}})
		if l := doc.Slides[0].Shapes[0].Line; !slices.Equal(l.Dash, tc.want) || l.Cap != tc.wantCap {
			t.Errorf("%s under %s: dash %v cap %v, want %v cap %v", tc.dash, tc.cap, l.Dash, l.Cap, tc.want, tc.wantCap)
		}
	}
}

func TestShapes_FillsAndLines(t *testing.T) {
	t.Parallel()
	style := `<p:style><a:lnRef idx="2"><a:schemeClr val="accent2"/></a:lnRef><a:fillRef idx="3"><a:schemeClr val="accent1"/></a:fillRef><a:effectRef idx="0"><a:schemeClr val="accent1"/></a:effectRef><a:fontRef idx="minor"/></p:style>`
	for _, tc := range []struct {
		name, spPr, style string
		check             func(t *testing.T, s *slides.Shape)
	}{
		{"a style reference's colour stands for phClr with its alpha", "", `<p:style><a:lnRef idx="0"/><a:fillRef idx="1"><a:srgbClr val="FF0000"><a:alpha val="50000"/></a:srgbClr></a:fillRef><a:effectRef idx="0"/><a:fontRef idx="minor"/></p:style>`, func(t *testing.T, s *slides.Shape) {
			if s.Fill.Kind != slides.FillSolid || s.Fill.Color != (css.Color{R: 1, A: 0.5}) {
				t.Errorf("fill %+v, want red at half alpha", s.Fill)
			}
		}},
		{"a line of zero width strokes the narrowest line PowerPoint prints", `<a:ln w="0"><a:solidFill><a:srgbClr val="000000"/></a:solidFill></a:ln>`, "", func(t *testing.T, s *slides.Shape) {
			if s.Line.Hairline || s.Line.Width != 0.14 {
				t.Errorf("line %+v, want a 0.14-point line", s.Line)
			}
		}},
		{"a line of one EMU strokes the narrowest line PowerPoint prints", `<a:ln w="1"><a:solidFill><a:srgbClr val="000000"/></a:solidFill></a:ln>`, "", func(t *testing.T, s *slides.Shape) {
			if s.Line.Width != 0.14 {
				t.Errorf("line %+v, want a 0.14-point line", s.Line)
			}
		}},
		{"a thin line with an arrowhead strokes a point wide", `<a:ln w="3175"><a:solidFill><a:srgbClr val="000000"/></a:solidFill><a:tailEnd type="arrow"/></a:ln>`, "", func(t *testing.T, s *slides.Shape) {
			if s.Line.Width != 1 {
				t.Errorf("width %v, want 1", s.Line.Width)
			}
		}},
		{"a line of zero width with an arrowhead strokes a point wide", `<a:ln w="0"><a:solidFill><a:srgbClr val="000000"/></a:solidFill><a:headEnd type="arrow"/></a:ln>`, "", func(t *testing.T, s *slides.Shape) {
			if s.Line.Hairline || s.Line.Width != 1 {
				t.Errorf("line %+v, want a 1-point line", s.Line)
			}
		}},
		{"a compound line", `<a:ln w="152400" cmpd="thickThin"><a:solidFill><a:srgbClr val="000000"/></a:solidFill></a:ln>`, "", func(t *testing.T, s *slides.Shape) {
			if s.Line.Width != 12 || s.Line.Compound != shape.CompoundThickThin {
				t.Errorf("line %+v, want 12 pt thickThin", s.Line)
			}
		}},
		{"a thin line without an arrowhead keeps its width", `<a:ln w="3175"><a:solidFill><a:srgbClr val="000000"/></a:solidFill></a:ln>`, "", func(t *testing.T, s *slides.Shape) {
			if s.Line.Width != 0.25 {
				t.Errorf("width %v, want 0.25", s.Line.Width)
			}
		}},
		{"solid fill and dashed line with arrows", `<a:prstGeom prst="roundRect"><a:avLst><a:gd name="adj" fmla="val 25000"/></a:avLst></a:prstGeom><a:solidFill><a:srgbClr val="00FF00"/></a:solidFill>` +
			`<a:ln w="25400" cap="rnd"><a:solidFill><a:schemeClr val="tx1"/></a:solidFill><a:prstDash val="dash"/><a:bevel/><a:headEnd type="triangle" w="lg" len="sm"/><a:tailEnd type="oval"/></a:ln>`, "", func(t *testing.T, s *slides.Shape) {
			if s.Geometry == nil || s.Geometry.Preset != "roundRect" || len(s.Geometry.Adjust) != 1 || s.Geometry.Adjust[0].Value != 25000 {
				t.Errorf("geometry %+v", s.Geometry)
			}
			if s.Fill.Kind != slides.FillSolid || !sameColor(s.Fill.Color, rgb(0x00FF00)) {
				t.Errorf("fill %+v", s.Fill)
			}
			l := s.Line
			// A round cap shortens the dash by a width, lengthens the gap.
			if l.Width != 2 || !slices.Equal(l.Dash, []float64{6, 8}) || l.Cap != slides.CapRound || l.Join != slides.JoinBevel {
				t.Errorf("line %+v", l)
			}
			if l.Head != (slides.Arrow{Kind: slides.ArrowTriangle, Width: 2, Length: 0.5}) || l.Tail.Kind != slides.ArrowOval {
				t.Errorf("arrows %+v %+v", l.Head, l.Tail)
			}
			if s.Box != (typeset.Rect{X: 1, Y: 2, Width: 10, Height: 20}) || s.Rotation != 90 || !s.FlipH {
				t.Errorf("placement %+v %v %v", s.Box, s.Rotation, s.FlipH)
			}
		}},
		{"style matrix", `<a:prstGeom prst="ellipse"/>`, style, func(t *testing.T, s *slides.Shape) {
			// fillRef 3 is the theme's shaded solid fill of accent1.
			if s.Fill.Kind != slides.FillSolid || sameColor(s.Fill.Color, rgb(0x4F81BD)) {
				t.Errorf("fill %+v", s.Fill)
			}
			if s.Line.Width != 2 || !sameColor(s.Line.Color, rgb(0xC0504D)) {
				t.Errorf("line %+v", s.Line)
			}
		}},
		{"own properties over the style", `<a:prstGeom prst="rect"/><a:noFill/><a:ln><a:noFill/></a:ln>`, style, func(t *testing.T, s *slides.Shape) {
			if s.Fill.Kind != slides.FillNone || s.Line.Width != 0 || s.Geometry != nil {
				t.Errorf("shape %+v", s)
			}
		}},
		{"stops at one position keep the first, at 0 the last", `<a:gradFill><a:gsLst><a:gs pos="0"><a:srgbClr val="FF0000"/></a:gs><a:gs pos="0"><a:srgbClr val="0070C0"/></a:gs><a:gs pos="40000"><a:srgbClr val="00B050"/></a:gs><a:gs pos="40000"><a:srgbClr val="FFFFFF"/></a:gs><a:gs pos="100000"><a:srgbClr val="000000"/></a:gs></a:gsLst><a:lin ang="5400000"/></a:gradFill>`, "", func(t *testing.T, s *slides.Shape) {
			g := s.Fill.Gradient
			want := []struct {
				pos float64
				c   css.Color
			}{{0, rgb(0x0070C0)}, {0.4, rgb(0x00B050)}, {1, rgb(0x000000)}}
			if len(g.Stops) != len(want) {
				t.Fatalf("stops %+v", g.Stops)
			}
			for i, w := range want {
				if g.Stops[i].Position != w.pos || !sameColor(g.Stops[i].Color, w.c) {
					t.Errorf("stop %d %+v, want %v at %v", i, g.Stops[i], w.c, w.pos)
				}
			}
		}},
		{"three last stops at one position blend from the first to the last", `<a:gradFill><a:gsLst><a:gs pos="50000"><a:srgbClr val="FFFFFF"/></a:gs><a:gs pos="50000"><a:srgbClr val="FF0000"/></a:gs><a:gs pos="50000"><a:srgbClr val="0070C0"/></a:gs></a:gsLst><a:lin ang="5400000"/></a:gradFill>`, "", func(t *testing.T, s *slides.Shape) {
			g := s.Fill.Gradient
			if len(g.Stops) != 2 || g.Stops[0].Position != 0.5 || !sameColor(g.Stops[0].Color, rgb(0xFFFFFF)) || g.Stops[1].Position != 1 || !sameColor(g.Stops[1].Color, rgb(0x0070C0)) {
				t.Errorf("stops %+v", g.Stops)
			}
		}},
		{"a path gradient's stops at one position blend into the later colour there", `<a:gradFill><a:gsLst><a:gs pos="50000"><a:srgbClr val="FF0000"/></a:gs><a:gs pos="50000"><a:srgbClr val="0070C0"/></a:gs></a:gsLst><a:path path="circle"/></a:gradFill>`, "", func(t *testing.T, s *slides.Shape) {
			g := s.Fill.Gradient
			if len(g.Stops) != 2 || !nearly(g.Stops[0].Position, 1.0/3) || !sameColor(g.Stops[0].Color, rgb(0xFF0000)) || g.Stops[1].Position != 0.5 || !sameColor(g.Stops[1].Color, rgb(0x0070C0)) {
				t.Errorf("stops %+v, want FF0000 at 1/3 and 0070C0 at 1/2", g.Stops)
			}
		}},
		{"a path gradient's stops at 100% keep the first colour", `<a:gradFill><a:gsLst><a:gs pos="100000"><a:srgbClr val="FF0000"/></a:gs><a:gs pos="100000"><a:srgbClr val="0070C0"/></a:gs></a:gsLst><a:path path="circle"/></a:gradFill>`, "", func(t *testing.T, s *slides.Shape) {
			g := s.Fill.Gradient
			if len(g.Stops) != 2 || !sameColor(g.Stops[0].Color, rgb(0xFF0000)) || !sameColor(g.Stops[1].Color, rgb(0xFF0000)) {
				t.Errorf("stops %+v, want FF0000 whole", g.Stops)
			}
		}},
		{"a path gradient's stops at 0 keep the last colour", `<a:gradFill><a:gsLst><a:gs pos="0"><a:srgbClr val="FF0000"/></a:gs><a:gs pos="0"><a:srgbClr val="0070C0"/></a:gs></a:gsLst><a:path path="circle"/></a:gradFill>`, "", func(t *testing.T, s *slides.Shape) {
			g := s.Fill.Gradient
			if len(g.Stops) != 2 || !sameColor(g.Stops[0].Color, rgb(0x0070C0)) || !sameColor(g.Stops[1].Color, rgb(0x0070C0)) {
				t.Errorf("stops %+v, want 0070C0 whole", g.Stops)
			}
		}},
		{"two stops at 0 paint the later colour", `<a:gradFill><a:gsLst><a:gs pos="0"><a:srgbClr val="FF0000"/></a:gs><a:gs pos="0"><a:srgbClr val="0070C0"/></a:gs></a:gsLst><a:lin ang="5400000"/></a:gradFill>`, "", func(t *testing.T, s *slides.Shape) {
			g := s.Fill.Gradient
			if len(g.Stops) != 2 || !sameColor(g.Stops[0].Color, rgb(0x0070C0)) || !sameColor(g.Stops[1].Color, rgb(0x0070C0)) {
				t.Errorf("stops %+v", g.Stops)
			}
		}},
		{"the later of two last stops at one position moves to the end", `<a:gradFill><a:gsLst><a:gs pos="50000"><a:srgbClr val="FFFFFF"/></a:gs><a:gs pos="50000"><a:srgbClr val="0070C0"/></a:gs></a:gsLst><a:lin ang="5400000"/></a:gradFill>`, "", func(t *testing.T, s *slides.Shape) {
			g := s.Fill.Gradient
			if len(g.Stops) != 2 || g.Stops[0].Position != 0.5 || g.Stops[1].Position != 1 || !sameColor(g.Stops[1].Color, rgb(0x0070C0)) {
				t.Errorf("stops %+v", g.Stops)
			}
		}},
		{"stops reduced to two blend straight", `<a:gradFill><a:gsLst><a:gs pos="0"><a:srgbClr val="FF0000"/></a:gs><a:gs pos="0"><a:srgbClr val="0070C0"/></a:gs><a:gs pos="100000"><a:srgbClr val="00B050"/></a:gs></a:gsLst><a:lin ang="5400000"/></a:gradFill>`, "", func(t *testing.T, s *slides.Shape) {
			if g := s.Fill.Gradient; len(g.Stops) != 2 || g.Blend != nil {
				t.Errorf("stops %+v, blend %+v, want two stops blended straight", g.Stops, g.Blend)
			}
		}},
		{"gradient", `<a:gradFill><a:gsLst><a:gs pos="100000"><a:srgbClr val="0000FF"/></a:gs><a:gs pos="0"><a:srgbClr val="FF0000"/></a:gs></a:gsLst><a:lin ang="5400000"/></a:gradFill>`, "", func(t *testing.T, s *slides.Shape) {
			g := s.Fill.Gradient
			if s.Fill.Kind != slides.FillGradient || g.Angle != 90 || g.Radial || len(g.Stops) != 2 || len(g.Blend) < 3 || !sameColor(g.Blend[0].Color, rgb(0xFF0000)) || !sameColor(g.Blend[len(g.Blend)-1].Color, rgb(0x0000FF)) {
				t.Errorf("fill %+v %+v", s.Fill, g)
			}
		}},
		{"radial gradient", `<a:gradFill><a:gsLst><a:gs pos="0"><a:srgbClr val="FF0000"/></a:gs></a:gsLst><a:path path="circle"/></a:gradFill>`, "", func(t *testing.T, s *slides.Shape) {
			if g := s.Fill.Gradient; !g.Radial || len(g.Stops) != 2 || g.CenterX != 0.5 || g.CenterY != 0.5 {
				t.Errorf("gradient %+v", g)
			}
		}},
		{"radial gradient from a corner", `<a:gradFill><a:gsLst><a:gs pos="0"><a:srgbClr val="FF0000"/></a:gs></a:gsLst><a:path path="circle"><a:fillToRect l="100000" t="100000"/></a:path></a:gradFill>`, "", func(t *testing.T, s *slides.Shape) {
			if g := s.Fill.Gradient; !g.Radial || g.CenterX != 1 || g.CenterY != 1 {
				t.Errorf("gradient %+v", g)
			}
		}},
		{"rect and shape path gradients run along rectangles", `<a:gradFill><a:gsLst><a:gs pos="0"><a:srgbClr val="FF0000"/></a:gs></a:gsLst><a:path path="shape"><a:fillToRect l="50000" t="50000" r="50000" b="50000"/></a:path></a:gradFill>`, "", func(t *testing.T, s *slides.Shape) {
			if g := s.Fill.Gradient; !g.Rect || g.Circle {
				t.Errorf("gradient %+v, want rectangles", g)
			}
		}},
		{"a circle path gradient is fitted to its tile rectangle", `<a:gradFill><a:gsLst><a:gs pos="0"><a:srgbClr val="FF0000"/></a:gs></a:gsLst><a:path path="circle"><a:fillToRect r="100000" b="100000"/></a:path><a:tileRect l="-100000" t="-100000"/></a:gradFill>`, "", func(t *testing.T, s *slides.Shape) {
			if g := s.Fill.Gradient; !g.Circle || g.Rect || g.Tile != [4]float64{-1, -1, 0, 0} {
				t.Errorf("gradient %+v, want a circle on the tile l, t -1", g)
			}
		}},
		{"pattern", `<a:pattFill prst="dkUpDiag"><a:fgClr><a:srgbClr val="FF0000"/></a:fgClr><a:bgClr><a:srgbClr val="00FF00"/></a:bgClr></a:pattFill>`, "", func(t *testing.T, s *slides.Shape) {
			f := s.Fill
			if f.Kind != slides.FillPattern || f.Pattern != "dkUpDiag" || !sameColor(f.Color, rgb(0xFF0000)) || !sameColor(f.Background, rgb(0x00FF00)) {
				t.Errorf("fill %+v", f)
			}
		}},
		{"picture fill tiled by a rule", `<a:blipFill><a:blip r:embed="rIdP"/><a:tile tx="12700" ty="-25400" sx="35000" sy="40000" flip="xy" algn="ctr"/></a:blipFill>`, "", func(t *testing.T, s *slides.Shape) {
			r := s.Fill.TileRule
			if !s.Fill.Tile || r == nil || !nearly(r.ScaleX, 0.35) || !nearly(r.ScaleY, 0.4) || r.OffsetX != 1 || r.OffsetY != -2 || r.AlignX != 0.5 || r.AlignY != 0.5 {
				t.Errorf("tile rule %+v, want 35%% by 40%%, moved 1 pt right and 2 pt up, centred", r)
			}
		}},
		{"picture fill tiled", `<a:blipFill><a:blip r:embed="rIdP"/><a:tile/></a:blipFill>`, "", func(t *testing.T, s *slides.Shape) {
			if s.Fill.Kind != slides.FillPicture || s.Fill.Picture == nil || !s.Fill.Tile {
				t.Errorf("fill %+v", s.Fill)
			}
		}},
		{"custom geometry", `<a:custGeom><a:pathLst/></a:custGeom>`, "", func(t *testing.T, s *slides.Shape) {
			// The shared geometry reader parses the custom geometry.
			if s.Geometry == nil || s.Geometry.Preset != "" || s.Geometry.Custom == nil {
				t.Errorf("geometry %+v", s.Geometry)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			doc, _ := readDeck(t, testDeck{
				slides: []testSlide{{tree: sp("S", tc.spPr, tc.style), rels: `<Relationship Id="rIdP" Type="` + tRelImage + `" Target="../media/image1.png"/>`}},
				parts:  map[string]string{"ppt/media/image1.png": pngBytes(t)},
			})
			tc.check(t, doc.Slides[0].Shapes[0])
		})
	}
}

// TestShapes_InkPrintsNothing checks that ink, a p:contentPart in a Choice
// requiring PowerPoint 2010's namespace, prints nothing, as PowerPoint
// prints it, where its Fallback holds a picture, and that a Choice of
// another namespace still takes its Fallback.
func TestShapes_InkPrintsNothing(t *testing.T) {
	t.Parallel()
	alt := func(prefix, ns string) string {
		return `<mc:AlternateContent xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006"><mc:Choice xmlns:` + prefix + `="` + ns + `" Requires="` + prefix + `">` +
			`<p:contentPart r:id="rIdI"><p14:nvContentPartPr xmlns:p14="http://schemas.microsoft.com/office/powerpoint/2010/main"><p14:cNvPr id="3" name="Ink"/><p14:cNvContentPartPr/><p14:nvPr/></p14:nvContentPartPr></p:contentPart></mc:Choice>` +
			`<mc:Fallback><p:pic><p:nvPicPr><p:cNvPr id="3" name="Ink"/><p:cNvPicPr/><p:nvPr/></p:nvPicPr><p:blipFill><a:blip r:embed="rIdP"/><a:stretch/></p:blipFill>` +
			`<p:spPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="38100" cy="25400"/></a:xfrm><a:prstGeom prst="rect"/></p:spPr></p:pic></mc:Fallback></mc:AlternateContent>`
	}
	rels := `<Relationship Id="rIdP" Type="` + tRelImage + `" Target="../media/image1.png"/>`
	doc, warnings := readDeck(t, testDeck{
		slides: []testSlide{
			{tree: alt("p14", "http://schemas.microsoft.com/office/powerpoint/2010/main"), rels: rels},
			{tree: alt("p15", "http://schemas.microsoft.com/office/powerpoint/2012/main"), rels: rels},
		},
		parts: map[string]string{"ppt/media/image1.png": pngBytes(t)},
	})
	if ink := shapeNamed(doc.Slides[0].Shapes, "Ink"); ink != nil {
		t.Errorf("ink printed as %+v, want nothing", ink)
	}
	if !slices.ContainsFunc(warnings, func(w typeset.Warning) bool { return strings.Contains(w.Message, "ink") }) {
		t.Errorf("warnings %+v, want the ink reported", warnings)
	}
	if pic := shapeNamed(doc.Slides[1].Shapes, "Ink"); pic == nil || pic.Kind != slides.KindPicture {
		t.Errorf("fallback %+v, want its picture", pic)
	}
}

func TestShapes_BackgroundGroupPictureConnector(t *testing.T) {
	t.Parallel()
	pic := `<p:pic><p:nvPicPr><p:cNvPr id="4" name="Pic"><a:hlinkClick r:id="rIdH"/></p:cNvPr><p:cNvPicPr/><p:nvPr/></p:nvPicPr><p:blipFill><a:blip r:embed="rIdP"/><a:srcRect l="25000"/><a:stretch/></p:blipFill>` +
		`<p:spPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="38100" cy="25400"/></a:xfrm><a:prstGeom prst="rect"/><a:solidFill><a:srgbClr val="00FF00"/></a:solidFill></p:spPr></p:pic>`
	round := `<p:pic><p:nvPicPr><p:cNvPr id="5" name="Round"/><p:cNvPicPr/><p:nvPr/></p:nvPicPr><p:blipFill><a:blip r:embed="rIdP"/></p:blipFill>` +
		`<p:spPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="38100" cy="25400"/></a:xfrm><a:prstGeom prst="ellipse"/></p:spPr></p:pic>`
	group := `<p:grpSp><p:nvGrpSpPr><p:cNvPr id="6" name="G"/><p:cNvGrpSpPr/><p:nvPr/></p:nvGrpSpPr><p:grpSpPr><a:xfrm><a:off x="127000" y="127000"/><a:ext cx="254000" cy="254000"/><a:chOff x="0" y="0"/><a:chExt cx="127000" cy="127000"/></a:xfrm><a:solidFill><a:srgbClr val="FFFF00"/></a:solidFill></p:grpSpPr>` +
		`<p:sp><p:nvSpPr><p:cNvPr id="7" name="Member"/><p:cNvSpPr/><p:nvPr/></p:nvSpPr><p:spPr><a:xfrm><a:off x="12700" y="0"/><a:ext cx="12700" cy="12700"/></a:xfrm><a:prstGeom prst="rect"/><a:grpFill/></p:spPr></p:sp></p:grpSp>`
	cxn := `<p:cxnSp><p:nvCxnSpPr><p:cNvPr id="8" name="Conn"/><p:cNvCxnSpPr/><p:nvPr/></p:nvCxnSpPr><p:spPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="12700" cy="0"/></a:xfrm><a:prstGeom prst="straightConnector1"/><a:ln w="12700"><a:solidFill><a:srgbClr val="000000"/></a:solidFill><a:tailEnd type="arrow"/></a:ln></p:spPr></p:cxnSp>`
	doc, _ := readDeck(t, testDeck{
		masterBg: `<p:bg><p:bgRef idx="1001"><a:schemeClr val="bg2"/></p:bgRef></p:bg>`,
		slides: []testSlide{
			{tree: pic + round + group + cxn, rels: `<Relationship Id="rIdP" Type="` + tRelImage + `" Target="../media/image1.png"/>` +
				`<Relationship Id="rIdH" Type="` + tRelLink + `" Target="https://example.com/pic" TargetMode="External"/>`},
			{tree: title("x"), bg: `<p:bg><p:bgPr><a:solidFill><a:srgbClr val="123456"/></a:solidFill><a:effectLst/></p:bgPr></p:bg>`},
		},
		parts: map[string]string{"ppt/media/image1.png": pngBytes(t)},
	})
	s := doc.Slides[0]
	if f := s.Background; f.Kind != slides.FillSolid || !sameColor(f.Color, rgb(0xEEECE1)) {
		t.Errorf("master background %+v", f)
	}
	if f := doc.Slides[1].Background; !sameColor(f.Color, rgb(0x123456)) {
		t.Errorf("slide background %+v", f)
	}
	p := shapeNamed(s.Shapes, "Pic")
	if p == nil || p.Kind != slides.KindPicture || p.Picture == nil || p.Href != "https://example.com/pic" {
		t.Fatalf("picture %+v", p)
	}
	if p.Fill.Kind != slides.FillSolid || !sameColor(p.Fill.Color, rgb(0x00FF00)) {
		t.Errorf("picture's own fill %+v", p.Fill)
	}
	// A quarter cut off the left of a 3-point-wide picture.
	if w := p.Picture.Width; w < 2.24 || w > 2.26 {
		t.Errorf("cropped width %v", w)
	}
	if r := shapeNamed(s.Shapes, "Round"); r == nil || r.Kind != slides.KindGeometry || !r.Figure || r.Fill.Kind != slides.FillPicture || r.Geometry.Preset != "ellipse" {
		t.Errorf("round picture %+v", r)
	}
	g := shapeNamed(s.Shapes, "G")
	if g == nil || g.Kind != slides.KindGroup || g.Box != (typeset.Rect{X: 10, Y: 10, Width: 20, Height: 20}) || g.Child != (typeset.Rect{Width: 10, Height: 10}) {
		t.Fatalf("group %+v", g)
	}
	if m := g.Kids[0]; m.Box != (typeset.Rect{X: 1, Width: 1, Height: 1}) || !sameColor(m.Fill.Color, rgb(0xFFFF00)) {
		t.Errorf("member %+v", m)
	}
	c := shapeNamed(s.Shapes, "Conn")
	if c == nil || c.Geometry.Preset != "straightConnector1" || c.Line.Width != 1 || c.Line.Tail.Kind != slides.ArrowOpen {
		t.Errorf("connector %+v", c)
	}
}

func TestShapes_PictureTiledOrInset(t *testing.T) {
	t.Parallel()
	pic := func(name, fill string) string {
		return `<p:pic><p:nvPicPr><p:cNvPr id="4" name="` + name + `"/><p:cNvPicPr/><p:nvPr/></p:nvPicPr><p:blipFill><a:blip r:embed="rIdP"/>` + fill + `</p:blipFill>` +
			`<p:spPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="381000" cy="254000"/></a:xfrm><a:prstGeom prst="rect"/></p:spPr></p:pic>`
	}
	doc, _ := readDeck(t, testDeck{
		slides: []testSlide{{
			tree: pic("Plain", `<a:stretch><a:fillRect/></a:stretch>`) + pic("Inset", `<a:stretch><a:fillRect l="10000" r="10000"/></a:stretch>`) +
				pic("Tiled", `<a:tile tx="0" ty="0" sx="50000" sy="50000" algn="ctr"/>`),
			rels: `<Relationship Id="rIdP" Type="` + tRelImage + `" Target="../media/image1.png"/>`,
		}},
		parts: map[string]string{"ppt/media/image1.png": pngBytes(t)},
	})
	s := doc.Slides[0]
	plain, inset := shapeNamed(s.Shapes, "Plain"), shapeNamed(s.Shapes, "Inset")
	if plain == nil || inset == nil || plain.Picture == nil || inset.Picture == nil {
		t.Fatalf("pictures %+v %+v", plain, inset)
	}
	// A tenth of the box blank at each side: the picture fills 80% of it,
	// so the picture drawn over the box is 1.25 times as wide.
	if w, want := inset.Picture.Width, plain.Picture.Width*1.25; !nearly(w, want) {
		t.Errorf("inset picture width %v, want %v", w, want)
	}
	tiled := shapeNamed(s.Shapes, "Tiled")
	if tiled == nil || tiled.Kind != slides.KindGeometry || !tiled.Figure || tiled.Fill.Kind != slides.FillPicture || !tiled.Fill.Tile || tiled.Fill.TileRule == nil || tiled.Fill.TileRule.ScaleX != 0.5 || tiled.Fill.TileRule.AlignX != 0.5 {
		t.Errorf("tiled picture %+v", tiled)
	}
}

func TestShapes_Table(t *testing.T) {
	t.Parallel()
	cell := func(text, attrs, pr string) string {
		return `<a:tc ` + attrs + `><a:txBody><a:bodyPr/><a:lstStyle/><a:p><a:r><a:t>` + text + `</a:t></a:r></a:p></a:txBody><a:tcPr ` + pr + `</a:tc>`
	}
	frame := func(tblPr string) string {
		return `<p:graphicFrame><p:nvGraphicFramePr><p:cNvPr id="3" name="T"/><p:cNvGraphicFramePr/><p:nvPr/></p:nvGraphicFramePr><p:xfrm><a:off x="0" y="0"/><a:ext cx="254000" cy="254000"/></p:xfrm>` +
			`<a:graphic><a:graphicData uri="http://schemas.openxmlformats.org/drawingml/2006/table"><a:tbl>` + tblPr + `<a:tblGrid><a:gridCol w="127000"/><a:gridCol w="127000"/></a:tblGrid>` +
			`<a:tr h="127000">` + cell("A", `gridSpan="2"`, `marL="0" anchor="ctr"/>`) + cell("", `hMerge="1"`, `/>`) + `</a:tr>` +
			`<a:tr h="127000">` + cell("C", "", `><a:lnL w="25400"><a:solidFill><a:srgbClr val="FF0000"/></a:solidFill></a:lnL><a:solidFill><a:srgbClr val="00FF00"/></a:solidFill></a:tcPr>`) + cell("D", "", "/>") + `</a:tr>` +
			`<a:tr h="127000">` + cell("E", "", `><a:lnTlToBr w="19050"><a:solidFill><a:srgbClr val="C00000"/></a:solidFill></a:lnTlToBr><a:lnBlToTr w="12700"><a:solidFill><a:srgbClr val="00B050"/></a:solidFill></a:lnBlToTr></a:tcPr>`) + cell("F", "", "/>") + `</a:tr>` +
			`</a:tbl></a:graphicData></a:graphic></p:graphicFrame>`
	}
	// A table without a:tblPr (21.1.3.15 makes it optional) prints, its
	// effect list empty.
	if s := oneSlide(t, frame("")); len(s.Shapes) != 1 || s.Shapes[0].Kind != slides.KindTable {
		t.Fatalf("table without tblPr: %+v", s.Shapes)
	}
	// The default Medium Style 2 - Accent 1 as Impress draws it.
	s := oneSlide(t, frame(`<a:tblPr firstRow="1" bandRow="1"><a:tableStyleId>{5C22544A-7EE6-4342-B048-85BDC9FD1C3A}</a:tableStyleId></a:tblPr>`))
	tb := s.Shapes[0].Table
	if s.Shapes[0].Kind != slides.KindTable || tb == nil || !slices.Equal(tb.ColumnWidths, []float64{10, 10}) || len(tb.Rows) != 3 || tb.Rows[0].Height != 10 {
		t.Fatalf("table %+v", tb)
	}
	a, b := tb.Rows[0].Cells[0], tb.Rows[0].Cells[1]
	if a.ColSpan != 2 || !b.Covered || a.Text.Insets[3] != 0 || a.Text.Anchor != slides.AnchorMiddle {
		t.Errorf("spanning cell %+v, covered %+v", a, b)
	}
	if !sameColor(a.Fill.Color, rgb(0x4F81BD)) || !sameColor(a.Text.Paragraphs[0].Runs[0].Style.Color, rgb(0xFFFFFF)) {
		t.Errorf("header %+v %+v", a.Fill, a.Text.Paragraphs[0].Runs[0].Style)
	}
	c, d, e := tb.Rows[1].Cells[0], tb.Rows[1].Cells[1], tb.Rows[2].Cells[0]
	if !sameColor(c.Fill.Color, rgb(0x00FF00)) || c.Borders[3].Width != 2 || !sameColor(c.Borders[3].Color, rgb(0xFF0000)) {
		t.Errorf("own cell properties %+v", c)
	}
	if !sameColor(d.Fill.Color, rgb(0xD0D8E7)) || !sameColor(e.Fill.Color, rgb(0xE9ECF3)) {
		t.Errorf("bands %+v %+v", d.Fill, e.Fill)
	}
	if dg := e.Diagonals; dg[0].Width != 1.5 || !sameColor(dg[0].Color, rgb(0xC00000)) || dg[1].Width != 1 || !sameColor(dg[1].Color, rgb(0x00B050)) {
		t.Errorf("diagonals %+v, want 1.5 pt C00000 down and 1 pt 00B050 up", dg)
	}
	if d.Diagonals[0].Width != 0 || d.Diagonals[1].Width != 0 {
		t.Errorf("diagonals %+v of a cell stating none", d.Diagonals)
	}
	if d.Borders[0].Width != 1 || !sameColor(d.Borders[0].Color, rgb(0xFFFFFF)) {
		t.Errorf("inside border %+v", d.Borders[0])
	}
	if r := d.Text.Paragraphs[0].Runs[0].Style; !sameColor(r.Color, rgb(0)) || r.Size != 18 {
		t.Errorf("body text %+v", r)
	}
	// A table naming one of the presentation's styles takes it; one naming
	// an unknown style prints without one.
	s = oneSlide(t, frame(`<a:tblPr><a:tableStyleId>{00000000-0000-0000-0000-000000000000}</a:tableStyleId></a:tblPr>`))
	if f := s.Shapes[0].Table.Rows[2].Cells[1].Fill; f.Kind != slides.FillNone {
		t.Errorf("unknown style fills %+v", f)
	}
	doc, _ := readDeck(t, testDeck{
		slides: []testSlide{{tree: frame(`<a:tblPr><a:tableStyleId>{AB}</a:tableStyleId></a:tblPr>`)}},
		parts: map[string]string{"ppt/tableStyles.xml": `<a:tblStyleLst xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" def="{AB}">` +
			`<a:tblStyle styleId="{AB}" styleName="x"><a:wholeTbl><a:tcTxStyle b="on"><a:schemeClr val="accent2"/></a:tcTxStyle><a:tcStyle><a:fill><a:solidFill><a:srgbClr val="ABCDEF"/></a:solidFill></a:fill></a:tcStyle></a:wholeTbl></a:tblStyle></a:tblStyleLst>`},
	})
	f := doc.Slides[0].Shapes[0].Table.Rows[2].Cells[1]
	if !sameColor(f.Fill.Color, rgb(0xABCDEF)) || !f.Text.Paragraphs[0].Runs[0].Style.Bold || !sameColor(f.Text.Paragraphs[0].Runs[0].Style.Color, rgb(0xC0504D)) {
		t.Errorf("presentation style cell %+v %+v", f.Fill, f.Text.Paragraphs[0].Runs[0].Style)
	}
}

func TestShapes_NamesAndSymbolBullets(t *testing.T) {
	t.Parallel()
	doc, _ := readDeck(t, testDeck{slides: []testSlide{
		{tree: title("Hello")},
		{tree: title("Hello")},
		{tree: textBox("TB", 0, 0, 1, 1, `<a:bodyPr/><a:p><a:pPr marL="0"><a:buFont typeface="Wingdings"/><a:buChar char="q"/></a:pPr><a:r><a:t>x</a:t></a:r></a:p>`)},
		{tree: title("Hello")},
	}})
	var names []string
	for _, s := range doc.Slides {
		names = append(names, s.Name)
	}
	if want := []string{"Hello", "Hello (2)", "Slide 3", "Hello (3)"}; !slices.Equal(names, want) {
		t.Errorf("names %q, want %q", names, want)
	}
	if b := doc.Slides[2].Shapes[0].Text.Paragraphs[0].Bullet; b == nil || b.Char != "q" || !slices.Equal(b.Families, []string{"Wingdings"}) {
		t.Errorf("bullet %+v", b)
	}
}

func TestShapes_LayoutColorMapOverride(t *testing.T) {
	t.Parallel()
	files := deckFiles(testDeck{slides: []testSlide{{tree: textBox("TB", 0, 0, 1, 1, para("x"))}}})
	files["ppt/slideLayouts/slideLayout1.xml"] = `<p:sldLayout ` + nsDecl + `><p:cSld><p:spTree>` + spGroup + defaultLayoutTree + `</p:spTree></p:cSld>` +
		`<p:clrMapOvr><a:overrideClrMapping bg1="dk1" tx1="lt1" bg2="dk2" tx2="lt2" accent1="accent1" accent2="accent2" accent3="accent3" accent4="accent4" accent5="accent5" accent6="accent6" hlink="hlink" folHlink="folHlink"/></p:clrMapOvr></p:sldLayout>`
	d := loadFiles(t, files)
	if c := d.Slides[0].Shapes[0].Text.Paragraphs[0].Runs[0].Style.Color; !sameColor(c, rgb(0xFFFFFF)) {
		t.Errorf("a slide takes its layout's colour map: %+v", c)
	}
	// No layer states a background: the slide is filled with bg1, here
	// dk1 ([reader.background]).
	if bg := d.Slides[0].Background; bg.Kind != slides.FillSolid || !sameColor(bg.Color, rgb(0x000000)) {
		t.Errorf("background %+v, want bg1 mapped to dk1", bg)
	}
	plain := loadFiles(t, deckFiles(testDeck{slides: []testSlide{{tree: textBox("TB", 0, 0, 1, 1, para("x"))}}}))
	if bg := plain.Slides[0].Background; bg.Kind != slides.FillNone {
		t.Errorf("background %+v, want none for bg1 white", bg)
	}
}

func TestFillRectCrop(t *testing.T) {
	cases := []struct {
		name, fillRect string
		want           [4]float64
	}{
		{"no fill rectangle", ``, [4]float64{}},
		{"a picture wider than the box is cut", `<a:fillRect l="-25000" r="-25000"/>`, [4]float64{css.Left: 0.25 / 1.5, css.Right: 0.25 / 1.5}},
		{"an inset leaves blank room", `<a:fillRect t="10000" b="10000"/>`, [4]float64{css.Top: -0.1 / 0.8, css.Bottom: -0.1 / 0.8}},
		{"an empty rectangle draws the picture whole", `<a:fillRect l="60000" r="60000"/>`, [4]float64{}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var fr *ooxml.Element
			if c.fillRect != "" {
				root, err := ooxml.Parse(context.Background(), []byte(`<a:stretch xmlns:a="`+ooxml.NSA+`">`+c.fillRect+`</a:stretch>`), nil)
				if err != nil {
					t.Fatal(err)
				}
				fr = root.Child(ooxml.NSA, "fillRect")
			}
			got := fillRectCrop(fr)
			for i := range got {
				if d := got[i] - c.want[i]; d > 1e-9 || d < -1e-9 {
					t.Fatalf("crop %v, want %v", got, c.want)
				}
			}
		})
	}
}

func TestShapes_Jumps(t *testing.T) {
	link := func(name, action, id string) string {
		h := `<a:hlinkClick r:id="` + id + `" action="` + action + `"/>`
		return `<p:sp><p:nvSpPr><p:cNvPr id="3" name="` + name + `">` + h + `</p:cNvPr><p:cNvSpPr/><p:nvPr/></p:nvSpPr><p:spPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="12700" cy="12700"/></a:xfrm></p:spPr></p:sp>`
	}
	tree := link("next", "ppaction://hlinkshowjump?jump=nextslide", "") + link("previous", "ppaction://hlinkshowjump?jump=previousslide", "") +
		link("first", "ppaction://hlinkshowjump?jump=firstslide", "") + link("last", "ppaction://hlinkshowjump?jump=lastslide", "") +
		link("third", "ppaction://hlinksldjump", "rIdJ") + link("none", "ppaction://hlinkshowjump?jump=endshow", "")
	doc, _ := readDeck(t, testDeck{slides: []testSlide{
		{tree: link("before first", "ppaction://hlinkshowjump?jump=previousslide", "")},
		{tree: tree, rels: `<Relationship Id="rIdJ" Type="` + tRelSlide + `" Target="slide3.xml"/>`},
		{},
	}})
	for name, want := range map[string]int{"next": 3, "previous": 1, "first": 1, "last": 3, "third": 3, "none": 0} {
		if s := shapeNamed(doc.Slides[1].Shapes, name); s == nil || s.Jump != want {
			t.Errorf("%s: shape %+v, want a jump to %d", name, s, want)
		}
	}
	// A run's link jumps alike and takes the hyperlink colour.
	run := textBox("run", 0, 0, 12700, 12700, `<a:bodyPr/><a:p><a:r><a:rPr><a:hlinkClick r:id="" action="ppaction://hlinkshowjump?jump=lastslide"/></a:rPr><a:t>x</a:t></a:r></a:p>`)
	doc2, _ := readDeck(t, testDeck{slides: []testSlide{{tree: run}, {}}})
	if r := doc2.Slides[0].Shapes[0].Text.Paragraphs[0].Runs[0]; r.Jump != 2 || r.Href != "" || !r.Style.Underline || !sameColor(r.Style.Color, rgb(0x0000FF)) {
		t.Errorf("run jump %+v", r)
	}
	// A link run's own colour gives way to the hyperlink colour, unless
	// the link asks for the text's.
	own := textBox("own", 0, 0, 12700, 12700, `<a:bodyPr/><a:p><a:r><a:rPr><a:solidFill><a:srgbClr val="CCCCFF"/></a:solidFill><a:hlinkClick r:id="" action="ppaction://hlinkshowjump?jump=firstslide"/></a:rPr><a:t>x</a:t></a:r>`+
		`<a:r><a:rPr><a:solidFill><a:srgbClr val="CCCCFF"/></a:solidFill><a:hlinkClick r:id="" action="ppaction://hlinkshowjump?jump=firstslide"><a:extLst><a:ext uri="{A12FA001-AC4F-418D-AE19-62706E023703}"><ahyp:hlinkClr xmlns:ahyp="http://schemas.microsoft.com/office/drawing/2018/hyperlinkcolor" val="tx"/></a:ext></a:extLst></a:hlinkClick></a:rPr><a:t>y</a:t></a:r></a:p>`)
	runs := oneSlide(t, own).Shapes[0].Text.Paragraphs[0].Runs
	if !sameColor(runs[0].Style.Color, rgb(0x0000FF)) || !sameColor(runs[1].Style.Color, rgb(0xCCCCFF)) {
		t.Errorf("link colours %+v %+v", runs[0].Style.Color, runs[1].Style.Color)
	}
	if s := shapeNamed(doc.Slides[0].Shapes, "before first"); s == nil || s.Jump != 0 {
		t.Errorf("a jump before the first slide: %+v", s)
	}
}

// TestShapes_Scene3D checks that a parallel camera becomes the shape's
// scene, the shape keeping its own turn for the camera to compose, and
// that its extrusion's walls take the extrusion colour, else the line's,
// else the fill's; a perspective camera leaves the shape flat with a
// warning.
func TestShapes_Scene3D(t *testing.T) {
	t.Parallel()
	scene := func(prst, rot string) string {
		return `<a:scene3d><a:camera prst="` + prst + `">` + rot + `</a:camera><a:lightRig rig="harsh" dir="t"/></a:scene3d>`
	}
	fill := `<a:solidFill><a:srgbClr val="00FF00"/></a:solidFill>`
	line := `<a:ln w="12700"><a:solidFill><a:srgbClr val="0000FF"/></a:solidFill></a:ln>`
	for _, tc := range []struct {
		name, spPr, camera string
		side               uint32
	}{
		{"a front camera's revolution", fill + scene("orthographicFront", `<a:rot lat="0" lon="0" rev="5400000"/>`), "orthographicFront", 0x00FF00},
		{"an isometric camera, sides in the line's colour", fill + line + scene("isometricRightUp", "") + `<a:sp3d extrusionH="12700"/>`, "isometricRightUp", 0x0000FF},
		{"an extrusion colour", fill + line + scene("obliqueTopLeft", "") + `<a:sp3d extrusionH="12700"><a:extrusionClr><a:srgbClr val="FF0000"/></a:extrusionClr></a:sp3d>`, "obliqueTopLeft", 0xFF0000},
		{"a perspective camera's field of view", fill + `<a:scene3d><a:camera prst="perspectiveFront" fov="7200000"/><a:lightRig rig="harsh" dir="t"/></a:scene3d>`, "perspectiveFront", 0x00FF00},
		{"an unknown camera prints flat", fill + scene("nonesuch", ""), "", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			doc, warnings := readDeck(t, testDeck{slides: []testSlide{{tree: sp("S", tc.spPr, "")}}})
			s := doc.Slides[0].Shapes[0]
			if s.Rotation != 90 {
				t.Errorf("rotation %v, want the shape's own 90", s.Rotation)
			}
			if tc.camera == "" {
				if s.Scene != nil || !hasWarning(warnings, warn.ContentUnsupported) {
					t.Errorf("scene %+v, warnings %v: want none, and a warning", s.Scene, warnings)
				}
				return
			}
			if s.Scene == nil || s.Scene.Camera != tc.camera || s.Scene.Rig != "harsh" {
				t.Fatalf("scene %+v, want camera %s under harsh", s.Scene, tc.camera)
			}
			if side := s.Scene.Side; !sameColor(css.Color{R: side.R, G: side.G, B: side.B, A: side.A}, rgb(tc.side)) {
				t.Errorf("side colour %+v, want %06X", side, tc.side)
			}
			if tc.camera == "perspectiveFront" && (!s.Scene.HasFOV || s.Scene.FOV != 120) {
				t.Errorf("field of view %v, want 120 degrees", s.Scene.FOV)
			}
		})
	}
}

func TestShapes_GradientTurn(t *testing.T) {
	t.Parallel()
	grad := func(attrs string) string {
		return `<a:gradFill ` + attrs + `><a:gsLst><a:gs pos="0"><a:srgbClr val="FFFF00"/></a:gs><a:gs pos="100000"><a:srgbClr val="00B0F0"/></a:gs></a:gsLst><a:lin ang="0"/></a:gradFill>`
	}
	camera := `<a:scene3d><a:camera prst="orthographicFront"><a:rot lat="0" lon="0" rev="5400000"/></a:camera><a:lightRig rig="threePt" dir="t"/></a:scene3d>`
	for _, tc := range []struct {
		name, spPr string
		want       float64
	}{
		{"a gradient turns with its shape", grad(""), 0},
		{"a gradient that does not rotate with the shape keeps the page's direction", grad(`rotWithShape="0"`), 270},
		{"a camera's turn turns the gradient with the shape", grad("") + camera, 0},
		{"one that does not rotate with the shape too", grad(`rotWithShape="0"`) + camera, 270},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := oneSlide(t, sp("S", tc.spPr, "")).Shapes[0]
			if s.Fill.Gradient == nil || s.Fill.Gradient.Angle != tc.want {
				t.Errorf("gradient %+v, want an angle of %v", s.Fill.Gradient, tc.want)
			}
		})
	}
}

func TestShapes_BackgroundFill(t *testing.T) {
	t.Parallel()
	shape := `<p:sp useBgFill="1"><p:nvSpPr><p:cNvPr id="3" name="Bg"/><p:cNvSpPr/><p:nvPr/></p:nvSpPr><p:spPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="12700" cy="12700"/></a:xfrm></p:spPr>` +
		`<p:style><a:lnRef idx="0"/><a:fillRef idx="1"><a:schemeClr val="accent1"/></a:fillRef><a:effectRef idx="0"/><a:fontRef idx="minor"/></p:style></p:sp>`
	doc, _ := readDeck(t, testDeck{slides: []testSlide{{tree: shape, bg: `<p:bg><p:bgPr><a:solidFill><a:srgbClr val="00FF00"/></a:solidFill><a:effectLst/></p:bgPr></p:bg>`}}})
	if f := doc.Slides[0].Shapes[0].Fill; f.Kind != slides.FillSolid || f.Color != (css.Color{G: 1, A: 1}) {
		t.Errorf("fill %+v, want the slide's green background", f)
	}
	doc, _ = readDeck(t, testDeck{slides: []testSlide{{tree: shape}}})
	if f := doc.Slides[0].Shapes[0].Fill; f.Kind != slides.FillSolid || f.Color != (css.Color{R: 1, G: 1, B: 1, A: 1}) {
		t.Errorf("fill %+v, want white for a slide without a background", f)
	}
}

func TestShapes_ChartEx(t *testing.T) {
	t.Parallel()
	frame := `<p:graphicFrame><p:nvGraphicFramePr><p:cNvPr id="6" name="Funnel"/><p:cNvGraphicFramePr/><p:nvPr/></p:nvGraphicFramePr><p:xfrm><a:off x="0" y="0"/><a:ext cx="12700" cy="12700"/></p:xfrm>` +
		`<a:graphic><a:graphicData uri="http://schemas.microsoft.com/office/drawing/2014/chartex"><cx:chart xmlns:cx="http://schemas.microsoft.com/office/drawing/2014/chartex" r:id="rIdX"/></a:graphicData></a:graphic></p:graphicFrame>`
	fallback := `<p:pic><p:nvPicPr><p:cNvPr id="7" name="Picture of the funnel"/><p:cNvPicPr/><p:nvPr/></p:nvPicPr><p:blipFill><a:blip r:embed="rIdP"/></p:blipFill><p:spPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="12700" cy="12700"/></a:xfrm></p:spPr></p:pic>`
	rels := `<Relationship Id="rIdP" Type="` + tRelImage + `" Target="../media/image1.png"/>`
	parts := map[string]string{"ppt/media/image1.png": pngBytes(t)}
	doc, warnings := readDeck(t, testDeck{slides: []testSlide{{tree: frame}}})
	if len(doc.Slides[0].Shapes) != 0 || !strings.Contains(fmt.Sprint(warnings), "Office 2016 chart") {
		t.Errorf("a bare chartex frame: shapes %q, warnings %+v", shapeNames(doc.Slides[0].Shapes), warnings)
	}
	wrapped := `<mc:AlternateContent xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006"><mc:Choice xmlns:cx2="http://schemas.microsoft.com/office/drawing/2015/10/21/chartex" Requires="cx2">` +
		frame + `</mc:Choice><mc:Fallback>` + fallback + `</mc:Fallback></mc:AlternateContent>`
	chartRels := rels + `<Relationship Id="rIdX" Type="http://schemas.microsoft.com/office/2014/relationships/chartEx" Target="../charts/chartEx1.xml"/>`
	parts["ppt/charts/chartEx1.xml"] = `<cx:chartSpace xmlns:cx="http://schemas.microsoft.com/office/drawing/2014/chartex"><cx:chart><cx:plotArea><cx:plotAreaRegion>` +
		`<cx:series layoutId="funnel"><cx:dataId val="0"/></cx:series></cx:plotAreaRegion></cx:plotArea></cx:chart></cx:chartSpace>`
	doc, warnings = readDeck(t, testDeck{slides: []testSlide{{tree: wrapped, rels: chartRels}}, parts: parts})
	if sh := doc.Slides[0].Shapes; len(sh) != 1 || sh[0].Kind != slides.KindChart || sh[0].Chart == nil || sh[0].Name != "Funnel" {
		t.Errorf("a wrapped chartex frame prints %q, warnings %+v: want the chart, as Impress draws it over the fallback picture", shapeNames(sh), warnings)
	}
	doc, _ = readDeck(t, testDeck{slides: []testSlide{{tree: wrapped, rels: rels}}, parts: parts})
	if n := len(doc.Slides[0].Shapes); n != 0 {
		t.Errorf("a wrapped chartex frame without its part prints %d shapes, want none: the Choice is taken and its chart is missing", n)
	}
}

func TestShapes_ThemePictureFill(t *testing.T) {
	t.Parallel()
	theme := strings.Replace(testTheme, `<a:bgFillStyleLst><a:solidFill><a:schemeClr val="phClr"/></a:solidFill>`,
		`<a:bgFillStyleLst><a:blipFill><a:blip r:embed="rIdT"/><a:stretch/></a:blipFill>`, 1)
	doc, warnings := readDeck(t, testDeck{
		masterBg: `<p:bg><p:bgRef idx="1001"><a:schemeClr val="bg2"/></p:bgRef></p:bg>`,
		slides:   []testSlide{{}},
		parts: map[string]string{
			"ppt/theme/theme1.xml":            theme,
			"ppt/theme/_rels/theme1.xml.rels": `<Relationships ` + relsNS + `><Relationship Id="rIdT" Type="` + tRelImage + `" Target="../media/image1.png"/></Relationships>`,
			"ppt/media/image1.png":            pngBytes(t),
		},
	})
	if f := doc.Slides[0].Background; f.Kind != slides.FillPicture || f.Picture == nil {
		t.Errorf("background %+v, warnings %+v: want the theme's picture", f, warnings)
	}
}

// TestShapes_Describe checks what a reader hears of a deck's drawings: a
// picture's descr, else its title; a picture its author marked
// decorative; and the master's own shapes, which repeat on every slide,
// as decorative.
func TestShapes_Describe(t *testing.T) {
	t.Parallel()
	pic := func(name, nv string) string {
		return `<p:pic><p:nvPicPr><p:cNvPr id="4" name="` + name + `"` + nv + `</p:cNvPr><p:cNvPicPr/><p:nvPr/></p:nvPicPr><p:blipFill><a:blip r:embed="rIdP"/><a:stretch/></p:blipFill>` +
			`<p:spPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="38100" cy="25400"/></a:xfrm><a:prstGeom prst="rect"/></p:spPr></p:pic>`
	}
	rel := `<Relationship Id="rIdP" Type="` + tRelImage + `" Target="../media/image1.png"/>`
	doc, _ := readDeck(t, testDeck{
		masterTree: defaultMasterTree + `<p:sp><p:nvSpPr><p:cNvPr id="20" name="Band"/><p:cNvSpPr/><p:nvPr/></p:nvSpPr><p:spPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="12700" cy="12700"/></a:xfrm><a:prstGeom prst="rect"/></p:spPr></p:sp>`,
		slides: []testSlide{{
			tree: pic("Described", ` descr=" A cat " title="Cat">`) + pic("Titled", ` title="Logo">`) +
				pic("Decorative", ` descr="x"><a:extLst><a:ext uri="{C183D7F6-B498-43B3-948B-1728B52AA6E4}"><adec:decorative xmlns:adec="http://schemas.microsoft.com/office/drawing/2017/decorative" val="1"/></a:ext></a:extLst>`),
			rels: rel,
		}},
		parts: map[string]string{"ppt/media/image1.png": pngBytes(t)},
	})
	s := doc.Slides[0]
	for _, tc := range []struct {
		name, alt  string
		decorative bool
	}{{"Described", "A cat", false}, {"Titled", "Logo", false}, {"Decorative", "x", true}, {"Band", "", true}} {
		sh := shapeNamed(s.Shapes, tc.name)
		if sh == nil {
			t.Fatalf("no shape %q", tc.name)
		}
		if sh.Alt != tc.alt || sh.Decorative != tc.decorative {
			t.Errorf("%s: alt %q decorative %v, want %q %v", tc.name, sh.Alt, sh.Decorative, tc.alt, tc.decorative)
		}
	}
}

// TestShapes_PlaceholderStyleOverInherited locks that a placeholder's own
// p:style fills and outlines it over the noFill and the line its layout's
// placeholder states ([reader.shapeFill], [reader.shapeLine]).
func TestShapes_PlaceholderStyleOverInherited(t *testing.T) {
	t.Parallel()
	layout := `<p:sp><p:nvSpPr><p:cNvPr id="3" name="Body"/><p:cNvSpPr/><p:nvPr><p:ph type="body" idx="1"/></p:nvPr></p:nvSpPr>` +
		`<p:spPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="1270000" cy="1270000"/></a:xfrm><a:noFill/><a:ln><a:noFill/></a:ln></p:spPr><p:txBody>` + para("Click") + `</p:txBody></p:sp>`
	styled := `<p:sp><p:nvSpPr><p:cNvPr id="4" name="Styled"/><p:cNvSpPr/><p:nvPr><p:ph type="body" idx="1"/></p:nvPr></p:nvSpPr><p:spPr/>` +
		`<p:style><a:lnRef idx="2"><a:schemeClr val="accent1"/></a:lnRef><a:fillRef idx="1"><a:schemeClr val="accent2"/></a:fillRef><a:effectRef idx="0"><a:schemeClr val="accent2"/></a:effectRef><a:fontRef idx="minor"><a:schemeClr val="lt1"/></a:fontRef></p:style>` +
		`<p:txBody>` + para("x") + `</p:txBody></p:sp>`
	d, _ := readDeck(t, testDeck{layoutTree: layout, slides: []testSlide{{tree: styled}}})
	s := shapeNamed(d.Slides[0].Shapes, "Styled")
	if s == nil {
		t.Fatal("no styled placeholder")
	}
	if s.Fill.Kind != slides.FillSolid || !sameColor(s.Fill.Color, rgb(0xC0504D)) {
		t.Errorf("fill %+v, want the style's accent2", s.Fill)
	}
	if s.Line.Width <= 0 || !sameColor(s.Line.Color, rgb(0x4F81BD)) {
		t.Errorf("line %+v, want the style's accent1", s.Line)
	}
}

// TestShapes_StoplessGradient checks that a gradFill stating no stops
// takes those of the gradient its style's fill reference names, along its
// own direction, and that one whose reference names no gradient paints
// nothing.
func TestShapes_StoplessGradient(t *testing.T) {
	t.Parallel()
	grad := `<a:prstGeom prst="rect"/><a:gradFill><a:lin ang="2700000" scaled="1"/></a:gradFill>`
	ref := func(idx string) string {
		return `<p:style><a:lnRef idx="0"/><a:fillRef idx="` + idx + `"><a:schemeClr val="accent1"/></a:fillRef><a:effectRef idx="0"/><a:fontRef idx="minor"/></p:style>`
	}
	f := oneSlide(t, sp("G", grad, ref("2"))).Shapes[0].Fill
	if f.Kind != slides.FillGradient || f.Gradient == nil || len(f.Gradient.Stops) != 2 || f.Gradient.Angle != 45 || !sameColor(f.Gradient.Stops[1].Color, rgb(0x4F81BD)) {
		t.Errorf("fill %+v, want the theme's two stops of accent1 at 45 degrees", f)
	}
	if f := oneSlide(t, sp("G", grad, ref("1"))).Shapes[0].Fill; f.Kind != slides.FillNone {
		t.Errorf("fill %+v, want none", f)
	}
	// A theme gradient of no stops gives none either.
	stopless := strings.Replace(testTheme, `<a:gsLst><a:gs pos="0"><a:schemeClr val="phClr"><a:tint val="50000"/></a:schemeClr></a:gs><a:gs pos="100000"><a:schemeClr val="phClr"/></a:gs></a:gsLst>`, "", 1)
	if stopless == testTheme {
		t.Fatal("the test theme has no gradient to strip")
	}
	doc, _ := readDeck(t, testDeck{slides: []testSlide{{tree: sp("G", grad, ref("2"))}}, parts: map[string]string{"ppt/theme/theme1.xml": stopless}})
	if f := doc.Slides[0].Shapes[0].Fill; f.Kind != slides.FillNone {
		t.Errorf("fill %+v under a stopless theme gradient, want none", f)
	}
}

// TestShapes_LinkedPictureLeavesItsShape checks that a picture that does
// not load prints its style's fill and line, and one without either
// prints nothing.
func TestShapes_LinkedPictureLeavesItsShape(t *testing.T) {
	t.Parallel()
	pic := func(style string) string {
		return `<p:pic><p:nvPicPr><p:cNvPr id="4" name="Linked"/><p:cNvPicPr/><p:nvPr/></p:nvPicPr><p:blipFill><a:blip r:link="rIdX"/><a:stretch><a:fillRect/></a:stretch></p:blipFill>` +
			`<p:spPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="127000" cy="127000"/></a:xfrm><a:prstGeom prst="rect"><a:avLst/></a:prstGeom></p:spPr>` + style + `</p:pic>`
	}
	rels := `<Relationship Id="rIdX" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/image" Target="http://example.com/x.png" TargetMode="External"/>`
	styled := `<p:style><a:lnRef idx="2"><a:schemeClr val="lt1"/></a:lnRef><a:fillRef idx="1"><a:schemeClr val="accent1"/></a:fillRef><a:effectRef idx="0"/><a:fontRef idx="minor"/></p:style>`
	doc, _ := readDeck(t, testDeck{slides: []testSlide{{tree: pic(styled), rels: rels}, {tree: pic(""), rels: rels}}})
	shapes := doc.Slides[0].Shapes
	if len(shapes) != 1 || shapes[0].Kind != slides.KindGeometry || !sameColor(shapes[0].Fill.Color, rgb(0x4F81BD)) || shapes[0].Line.Width != 2 {
		t.Fatalf("linked picture %+v, want an accent1 box with a 2-point line", shapes)
	}
	if n := len(doc.Slides[1].Shapes); n != 0 {
		t.Errorf("a linked picture without a style prints %d shapes, want none", n)
	}
}

// TestShapes_ThemeBevel checks that a shape without a 3-D scene of its own
// takes the scene and bevel of the theme's effect style its style
// references, as an Office 2007 theme's third effect style bevels every
// shape that uses it, and that its own scene wins over the style's.
func TestShapes_ThemeBevel(t *testing.T) {
	t.Parallel()
	theme := strings.Replace(testTheme, `<a:effectStyle><a:effectLst/></a:effectStyle></a:effectStyleLst>`,
		`<a:effectStyle><a:effectLst/><a:scene3d><a:camera prst="orthographicFront"/><a:lightRig rig="threePt" dir="t"/></a:scene3d><a:sp3d><a:bevelT w="63500" h="25400"/></a:sp3d></a:effectStyle></a:effectStyleLst>`, 1)
	style := `<p:style><a:lnRef idx="0"/><a:fillRef idx="0"/><a:effectRef idx="3"/><a:fontRef idx="minor"/></p:style>`
	fill := `<a:solidFill><a:srgbClr val="00FF00"/></a:solidFill>`
	own := fill + `<a:scene3d><a:camera prst="isometricRightUp"/><a:lightRig rig="harsh" dir="t"/></a:scene3d>`
	doc, _ := readDeck(t, testDeck{
		slides: []testSlide{{tree: sp("A", fill, style) + sp("B", own, style)}},
		parts:  map[string]string{"ppt/theme/theme1.xml": theme},
	})
	a, b := doc.Slides[0].Shapes[0], doc.Slides[0].Shapes[1]
	if a.Scene == nil || a.Scene.Top == nil || a.Scene.Top.Width != 5 || a.Scene.Top.Height != 2 {
		t.Errorf("scene %+v: want the effect style's 5 by 2 point bevel", a.Scene)
	}
	if b.Scene == nil || b.Scene.Camera != "isometricRightUp" || b.Scene.Top != nil {
		t.Errorf("scene %+v: want the shape's own camera and no bevel", b.Scene)
	}
}

// TestShapes_TextBevelKept checks that a text body's top bevel reaches the
// text's 3-D scene with no warning, and that a bottom bevel, which is not
// drawn, is reported.
func TestShapes_TextBevelKept(t *testing.T) {
	t.Parallel()
	text := func(sp3d string) string {
		return `<p:txBody><a:bodyPr><a:scene3d><a:camera prst="orthographicFront"/><a:lightRig rig="threePt" dir="t"/></a:scene3d><a:sp3d>` + sp3d + `</a:sp3d></a:bodyPr><a:p><a:r><a:t>Bevel</a:t></a:r></a:p></p:txBody>`
	}
	doc, warnings := readDeck(t, testDeck{slides: []testSlide{{tree: sp("A", "", text(`<a:bevelT w="38100" h="38100"/>`))}}})
	s := doc.Slides[0].Shapes[0]
	if s.Text == nil || s.Text.Scene == nil || s.Text.Scene.Top == nil || s.Text.Scene.Top.Width != 3 {
		t.Fatalf("text scene %+v: want the 3-point top bevel", s.Text)
	}
	if len(warnings) != 0 {
		t.Errorf("warnings %v, want none", warnings)
	}
	_, warnings = readDeck(t, testDeck{slides: []testSlide{{tree: sp("A", "", text(`<a:bevelB/>`))}}})
	if len(warnings) != 1 || !strings.Contains(warnings[0].Message, "bottom bevel") {
		t.Errorf("warnings %v, want the bottom bevel reported", warnings)
	}
}

// TestShapes_ChartUserShapes draws the shapes a chart's drawing part
// anchors by fractions of the chart over the chart, in the box the anchor
// gives, whatever their own offset, and leaves out a shape of absolute
// size with a warning.
func TestShapes_ChartUserShapes(t *testing.T) {
	t.Parallel()
	frame := `<p:graphicFrame><p:nvGraphicFramePr><p:cNvPr id="6" name="Chart 1"/><p:cNvGraphicFramePr/><p:nvPr/></p:nvGraphicFramePr><p:xfrm><a:off x="127000" y="254000"/><a:ext cx="2540000" cy="1270000"/></p:xfrm>` +
		`<a:graphic><a:graphicData uri="http://schemas.openxmlformats.org/drawingml/2006/chart"><c:chart xmlns:c="http://schemas.openxmlformats.org/drawingml/2006/chart" r:id="rIdC"/></a:graphicData></a:graphic></p:graphicFrame>`
	cdr := `xmlns:c="http://schemas.openxmlformats.org/drawingml/2006/chart" xmlns:cdr="http://schemas.openxmlformats.org/drawingml/2006/chartDrawing" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"`
	oval := `<cdr:relSizeAnchor><cdr:from><cdr:x>0.5</cdr:x><cdr:y>0.25</cdr:y></cdr:from><cdr:to><cdr:x>0.75</cdr:x><cdr:y>0.75</cdr:y></cdr:to>` +
		`<cdr:sp macro="" textlink=""><cdr:nvSpPr><cdr:cNvPr id="2" name="Oval 1"/><cdr:cNvSpPr/></cdr:nvSpPr><cdr:spPr><a:xfrm><a:off x="4968875" y="3482975"/><a:ext cx="12700" cy="12700"/></a:xfrm>` +
		`<a:prstGeom prst="ellipse"><a:avLst/></a:prstGeom><a:noFill/><a:ln w="76200"><a:solidFill><a:srgbClr val="FF0000"/></a:solidFill></a:ln></cdr:spPr></cdr:sp></cdr:relSizeAnchor>`
	abs := `<cdr:absSizeAnchor><cdr:from><cdr:x>0</cdr:x><cdr:y>0</cdr:y></cdr:from><cdr:ext cx="12700" cy="12700"/><cdr:sp macro="" textlink=""><cdr:nvSpPr><cdr:cNvPr id="3" name="Abs"/><cdr:cNvSpPr/></cdr:nvSpPr>` +
		`<cdr:spPr><a:prstGeom prst="rect"><a:avLst/></a:prstGeom></cdr:spPr></cdr:sp></cdr:absSizeAnchor>`
	parts := map[string]string{
		"ppt/charts/chart1.xml":            `<c:chartSpace xmlns:c="http://schemas.openxmlformats.org/drawingml/2006/chart"/>`,
		"ppt/charts/_rels/chart1.xml.rels": `<Relationships ` + relsNS + `><Relationship Id="rIdU" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/chartUserShapes" Target="../drawings/drawing1.xml"/></Relationships>`,
		"ppt/drawings/drawing1.xml":        `<c:userShapes ` + cdr + `>` + oval + abs + `</c:userShapes>`,
	}
	rels := `<Relationship Id="rIdC" Type="` + tRelChart + `" Target="../charts/chart1.xml"/>`
	doc, warnings := readDeck(t, testDeck{slides: []testSlide{{tree: frame, rels: rels}}, parts: parts})
	sh := doc.Slides[0].Shapes
	if len(sh) != 1 || sh[0].Kind != slides.KindGroup || len(sh[0].Kids) != 2 {
		t.Fatalf("shapes %q, want a group of the chart and its oval", shapeNames(sh))
	}
	g := sh[0]
	if want := (typeset.Rect{X: 10, Y: 20, Width: 200, Height: 100}); g.Box != want || g.Child != (typeset.Rect{Width: 200, Height: 100}) {
		t.Errorf("group box %+v child %+v, want the frame's box %+v", g.Box, g.Child, want)
	}
	if k := g.Kids[0]; k.Kind != slides.KindChart || k.Chart == nil || k.Box != g.Child {
		t.Errorf("first kid %+v, want the chart filling the frame", k)
	}
	if k := g.Kids[1]; k.Name != "Oval 1" || k.Box != (typeset.Rect{X: 100, Y: 25, Width: 50, Height: 50}) {
		t.Errorf("oval %q at %+v, want its anchor's fractions of the frame", k.Name, k.Box)
	}
	if s := fmt.Sprint(warnings); !strings.Contains(s, "absolute size") || strings.Contains(s, "not drawn") {
		t.Errorf("warnings %v, want the absolute shape reported alone", warnings)
	}
}
