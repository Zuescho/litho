package flatten

import (
	"bytes"
	"context"
	"testing"
)

// translucentPattern is a coloured tiling pattern of a 7.5 unit step, which
// a renderer rounds to 8 pixels at 72 dpi and to 31 at 300: a red bar and a
// grey stroke a cell, set through cs and sc, q and Q.
var translucentPattern = stream("/Type /Pattern /PatternType 1 /PaintType 1 /TilingType 1 /BBox [0 0 7.5 7.5] /XStep 7.5 /YStep 7.5 /Resources << >>",
	"q 1 0 0 rg 0 0 3 7.5 re f Q /DeviceGray cs 0.25 sc 0.5 w 4 1 m 7 6 l /DeviceGray CS 0.25 SC S")

// TestFlattenKeepsATranslucentPatternVector pins [Analysis.tints]: a tiling
// pattern filled or stroked at a constant alpha over one colour, a filled
// rectangle drawn by re or by lines or the paper, stays vector in its colours
// blended with that colour, so the flattened page draws as the source does at
// 72 dpi and at 300, where a composite drawn at 300 dpi puts the cells on
// another period than the vector cells beside it at 72 dpi.
func TestFlattenKeepsATranslucentPatternVector(t *testing.T) {
	t.Parallel()
	for name, f := range map[string]fixture{
		"fill over re": {
			resources: "/Pattern << /P 7 0 R >>",
			content:   "0.2 0.6 0.9 rg 0 0 100 100 re f q /GS1 gs /Pattern cs /P scn 10.3 10 80 80 re f Q 0 g 5 5 5 5 re f",
		},
		"fill over lines under a turned clip": {
			resources: "/Pattern << /P 7 0 R >>",
			content:   "q 0 1 -1 0 100 0 cm 0 0 m 100 0 l 100 100 l 0 100 l h W n 0.9 0.9 0.5 rg 0 0 m 100 0 l 100 100 l 0 100 l h f Q q /GS1 gs /Pattern cs /P scn 20 20 m 90 20 l 55 90 l h f Q",
		},
		"stroke over the paper": {
			resources: "/Pattern << /P 7 0 R >>",
			content:   "q /GS1 gs /Pattern CS /P SCN 12 w 20 20 m 80 70 l S Q",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f.objs = []string{translucentPattern}
			in := f.bytes()
			out, report := flattenBytes(t, in, Options{})
			if len(report.Pages) != 1 || report.Pages[0].Regions != 0 {
				t.Fatalf("report %+v, want the page changed with no composite", report)
			}
			for _, dpi := range []float64{72, 96, 300} {
				if d := differing(renderAt(t, in, dpi), renderAt(t, out, dpi), 2); d > 0 {
					t.Errorf("at %v dpi %.3f%% of the pixels differ", dpi, 100*d)
				}
			}
			assertOpaque(t, out)
			if !bytes.Contains(contentOf(t, out), []byte("/FlatPt")) {
				t.Error("the painting does not name the opaque copy of its pattern")
			}
		})
	}
}

// TestFlattenCompositesATranslucentPatternOverMore pins what [Analysis.tints]
// leaves to the composite: a backdrop that is not one colour (a pattern, a
// shading, an image, a rectangle that covers part of the painting, text), a
// cell that paints more than paths in device grey and RGB, an uncoloured
// pattern, and a painting under a soft mask or a blend mode.
func TestFlattenCompositesATranslucentPatternOverMore(t *testing.T) {
	t.Parallel()
	fill := " q /GS1 gs /Pattern cs /P scn 10 10 80 80 re f Q"
	opaque := stream("/Type /Pattern /PatternType 1 /PaintType 1 /TilingType 1 /BBox [0 0 6 6] /XStep 6 /YStep 6 /Resources << >>", "0 0 1 rg 0 0 3 3 re f")
	for name, f := range map[string]fixture{
		"over a pattern": {
			resources: "/Pattern << /P 7 0 R /Q 8 0 R >>",
			content:   "/Pattern cs /Q scn 0 0 100 100 re f" + fill,
			objs:      []string{translucentPattern, opaque},
		},
		"over a shading": {
			resources: "/Pattern << /P 7 0 R >> /Shading << /Sh 8 0 R >>",
			content:   "q 0 0 100 100 re W n /Sh sh Q" + fill,
			objs:      []string{translucentPattern, "<< /ShadingType 2 /ColorSpace /DeviceRGB /Coords [0 0 100 0] /Function << /FunctionType 2 /Domain [0 1] /C0 [1 0 0] /C1 [0 0 1] /N 1 >> >>"},
		},
		"over an image": {
			resources: "/Pattern << /P 7 0 R >> /XObject << /Im 8 0 R >>",
			content:   "q 100 0 0 100 0 0 cm /Im Do Q" + fill,
			objs:      []string{translucentPattern, stream("/Type /XObject /Subtype /Image /Width 2 /Height 1 /ColorSpace /DeviceRGB /BitsPerComponent 8", "\xff\x00\x00\x00\x00\xff")},
		},
		"over part of a rectangle": {
			resources: "/Pattern << /P 7 0 R >>",
			content:   "0.2 0.6 0.9 rg 0 0 50 100 re f" + fill,
			objs:      []string{translucentPattern},
		},
		"over text": {
			resources: "/Pattern << /P 7 0 R >>",
			content:   "1 1 0 rg 0 0 100 100 re f BT /F1 24 Tf 20 40 Td (Hi) Tj ET" + fill,
			objs:      []string{translucentPattern},
		},
		"cell with an image": {
			resources: "/Pattern << /P 7 0 R >>",
			content:   "1 1 0 rg 0 0 100 100 re f" + fill,
			objs: []string{stream("/Type /Pattern /PatternType 1 /PaintType 1 /TilingType 1 /BBox [0 0 6 6] /XStep 6 /YStep 6 /Resources << /XObject << /Im 8 0 R >> >>", "q 3 0 0 3 0 0 cm /Im Do Q"),
				stream("/Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceGray /BitsPerComponent 8", "\x40")},
		},
		"cell in CMYK": {
			resources: "/Pattern << /P 7 0 R >>",
			content:   "1 1 0 rg 0 0 100 100 re f" + fill,
			objs:      []string{stream("/Type /Pattern /PatternType 1 /PaintType 1 /TilingType 1 /BBox [0 0 6 6] /XStep 6 /YStep 6 /Resources << >>", "0 1 1 0 k 0 0 3 3 re f")},
		},
		"uncoloured": {
			resources: "/Pattern << /P 7 0 R >> /ColorSpace << /PC [/Pattern /DeviceRGB] >>",
			content:   "1 1 0 rg 0 0 100 100 re f q /GS1 gs /PC cs 0 0 1 /P scn 10 10 80 80 re f Q",
			objs:      []string{stream("/Type /Pattern /PatternType 1 /PaintType 2 /TilingType 1 /BBox [0 0 6 6] /XStep 6 /YStep 6 /Resources << >>", "0 0 3 3 re f")},
		},
		"multiply": {
			resources: "/Pattern << /P 7 0 R >> /ExtGState << /GM << /Type /ExtGState /BM /Multiply /ca 0.5 >> >>",
			content:   "1 1 0 rg 0 0 100 100 re f q /GM gs /Pattern cs /P scn 10 10 80 80 re f Q",
			objs:      []string{translucentPattern},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			out, report := flattenBytes(t, f.bytes(), Options{})
			if len(report.Pages) != 1 || report.Pages[0].Regions == 0 {
				t.Fatalf("report %+v, want the painting composited", report)
			}
			if bytes.Contains(contentOf(t, out), []byte("/FlatPt")) {
				t.Error("the painting is kept vector")
			}
		})
	}
}

// TestFlattenTintsNoPatternOutsideRGB pins that a page whose transparency
// blends in CMYK, the space its group names, composites its translucent
// pattern: the blended colours [cellTint] writes are RGB.
func TestFlattenTintsNoPatternOutsideRGB(t *testing.T) {
	t.Parallel()
	_, report := flattenBytes(t, fixture{
		page:      "/Group << /S /Transparency /CS /DeviceCMYK >>",
		resources: "/Pattern << /P 7 0 R >>",
		content:   "0.2 0.6 0.9 rg 0 0 100 100 re f q /GS1 gs /Pattern cs /P scn 10 10 80 80 re f Q",
		objs:      []string{translucentPattern},
	}.bytes(), Options{})
	if len(report.Pages) != 1 || report.Pages[0].Regions != 1 {
		t.Fatalf("report %+v, want the painting composited", report)
	}
}

func TestCellTint(t *testing.T) {
	t.Parallel()
	backdrop := [3]float64{1, 0.5, 0}
	for _, tc := range []struct {
		name, cell, want string
	}{
		{"device colours", "1 0 0 rg 0 0 1 1 re f 0.5 G 0 0 m 1 1 l S",
			"0.5 0.25 0 rg 0.5 0.25 0 RG\n 1 0.25 0 rg 0 0 1 1 re f 0.75 0.5 0.25 RG 0 0 m 1 1 l S"},
		{"spaces through q and Q", "/DeviceRGB cs q /DeviceGray cs 1 sc Q 0 0 1 sc",
			"0.5 0.25 0 rg 0.5 0.25 0 RG\n 0.5 0.25 0 rg q 0.5 0.25 0 rg 1 0.75 0.5 rg Q 0.5 0.25 0.5 rg"},
		{"marked content", "/Artifact BMC 0 g 0 0 1 1 re f EMC", "0.5 0.25 0 rg 0.5 0.25 0 RG\n/Artifact BMC 0.5 0.25 0 rg 0 0 1 1 re f EMC"},
	} {
		got, ok := cellTint(context.Background(), []byte(tc.cell), 0.5, backdrop)
		if !ok || string(got) != tc.want {
			t.Errorf("%s: %q, %v; want %q", tc.name, got, ok, tc.want)
		}
	}
	for _, refused := range []string{
		"0 0 0 1 k 0 0 1 1 re f", "/CS0 cs 1 sc", "/GS0 gs", "BT /F1 1 Tf (a) Tj ET", "/Im Do", "/Sh sh", "1 0 rg", "/Pattern cs /P scn",
	} {
		if _, ok := cellTint(context.Background(), []byte(refused), 0.5, backdrop); ok {
			t.Errorf("%q: rewritten, want refused", refused)
		}
	}
}
