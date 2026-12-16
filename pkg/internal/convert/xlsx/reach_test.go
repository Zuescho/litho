package xlsx

import (
	"cmp"
	"context"
	"math"
	"strconv"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/sheet"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestRead_DrawingReach locks the box a drawing covers past its anchors
// ([reach]), for a rectangle of 144 by 114 points at (0, 0): turned, under
// an isometric camera, over a hard shadow, inside a thick outline; a
// rectangle that paints within its anchors has no reach.
func TestRead_DrawingReach(t *testing.T) {
	t.Parallel()
	const w, h = 144.0, 114.0
	c, s := math.Cos(math.Pi/6), math.Sin(math.Pi/6)
	tw, th := w*c+h*s, w*s+h*c
	for _, tc := range []struct {
		name, xfrm, extra, geom string
		line, tol               float64
		box, want               *typeset.Rect
	}{
		{name: "plain", xfrm: `<a:xfrm><a:off x="0" y="0"/><a:ext cx="1828800" cy="1447800"/></a:xfrm>`},
		{name: "flipped", xfrm: `<a:xfrm flipH="1" flipV="1"><a:off x="0" y="0"/><a:ext cx="1828800" cy="1447800"/></a:xfrm>`},
		{
			name: "turned", xfrm: `<a:xfrm rot="1800000"><a:off x="0" y="0"/><a:ext cx="1828800" cy="1447800"/></a:xfrm>`,
			want: &typeset.Rect{X: (w - tw) / 2, Y: (h - th) / 2, Width: tw, Height: th},
		},
		{
			// The curve's own extent, not its turned box's nor the
			// anchors': an ellipse of semi-axes 72 and 57 turned 30
			// degrees reaches 68.6 points left and right of its centre
			// and 61.1 above and below.
			name: "turned ellipse", xfrm: `<a:xfrm rot="1800000"><a:off x="0" y="0"/><a:ext cx="1828800" cy="1447800"/></a:xfrm>`, geom: "ellipse",
			want: &typeset.Rect{X: w/2 - 68.60, Y: h/2 - 61.10, Width: 2 * 68.60, Height: 2 * 61.10}, tol: 0.05,
		},
		{
			// A quarter turn's anchor holds the box turned a quarter, 20
			// by 200 for a rectangle of 200 by 20: turned 45 degrees the
			// rectangle paints 155.6 points down, within the anchor's
			// 200, and that is the reach.
			name: "anchor past the paint", xfrm: `<a:xfrm rot="2700000"><a:off x="0" y="0"/><a:ext cx="2540000" cy="254000"/></a:xfrm>`,
			box:  &typeset.Rect{Width: 20, Height: 200},
			want: &typeset.Rect{X: 10 - 110/math.Sqrt2, Y: 100 - 110/math.Sqrt2, Width: 220 / math.Sqrt2, Height: 220 / math.Sqrt2}, tol: 1e-6,
		},
		{
			name: "shadow", xfrm: `<a:xfrm><a:off x="0" y="0"/><a:ext cx="1828800" cy="1447800"/></a:xfrm>`,
			extra: `<a:effectLst><a:outerShdw dist="508000" dir="5400000" algn="t" rotWithShape="0"><a:srgbClr val="000000"/></a:outerShdw></a:effectLst>`,
			want:  &typeset.Rect{Width: w, Height: h + 40},
		},
		{
			name: "blurred shadow", xfrm: `<a:xfrm><a:off x="0" y="0"/><a:ext cx="1828800" cy="1447800"/></a:xfrm>`,
			extra: `<a:effectLst><a:outerShdw blurRad="254000" dist="508000" dir="5400000" algn="t" rotWithShape="0"><a:srgbClr val="000000"/></a:outerShdw></a:effectLst>`,
			want:  &typeset.Rect{X: -20, Y: 0, Width: w + 40, Height: h + 60},
		},
		{
			name: "preset shadow", xfrm: `<a:xfrm><a:off x="0" y="0"/><a:ext cx="1828800" cy="1447800"/></a:xfrm>`,
			extra: `<a:effectLst><a:prstShdw prst="shdw1" dist="508000" dir="5400000"><a:srgbClr val="000000"/></a:prstShdw></a:effectLst>`,
			want:  &typeset.Rect{Width: w, Height: h + 40},
		},
		{
			// shdw20 mirrors the shape about its bottom edge.
			name: "mirrored preset shadow", xfrm: `<a:xfrm><a:off x="0" y="0"/><a:ext cx="1828800" cy="1447800"/></a:xfrm>`,
			extra: `<a:effectLst><a:prstShdw prst="shdw20" dist="0" dir="0"><a:srgbClr val="000000"/></a:prstShdw></a:effectLst>`,
			want:  &typeset.Rect{Width: w, Height: 2 * h},
		},
		{
			name: "outline", xfrm: `<a:xfrm><a:off x="0" y="0"/><a:ext cx="1828800" cy="1447800"/></a:xfrm>`, line: 24,
			want: &typeset.Rect{X: -12, Y: -12, Width: w + 24, Height: h + 24},
		},
		{
			name: "glow", xfrm: `<a:xfrm><a:off x="0" y="0"/><a:ext cx="1828800" cy="1447800"/></a:xfrm>`,
			extra: `<a:effectLst><a:glow rad="254000"><a:srgbClr val="FF0000"/></a:glow></a:effectLst>`,
			want:  &typeset.Rect{X: -20, Y: -20, Width: w + 40, Height: h + 40},
		},
		{
			// A full reflection mirrors the shape about its bottom edge,
			// grown by its 4-point blur.
			name: "reflection", xfrm: `<a:xfrm><a:off x="0" y="0"/><a:ext cx="1828800" cy="1447800"/></a:xfrm>`,
			extra: `<a:effectLst><a:reflection blurRad="50800" stA="52000" endA="300" endPos="100000" dist="0" dir="5400000" sy="-100000" algn="bl" rotWithShape="0"/></a:effectLst>`,
			want:  &typeset.Rect{X: -4, Y: 0, Width: w + 8, Height: 2*h + 4},
		},
		{
			name: "transparent glow", xfrm: `<a:xfrm><a:off x="0" y="0"/><a:ext cx="1828800" cy="1447800"/></a:xfrm>`,
			extra: `<a:effectLst><a:glow rad="254000"><a:srgbClr val="FF0000"><a:alpha val="0"/></a:srgbClr></a:glow></a:effectLst>`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ln := ""
			if tc.line > 0 {
				ln = `<a:ln w="` + strconv.Itoa(int(tc.line*12700)) + `"><a:solidFill><a:srgbClr val="C00000"/></a:solidFill></a:ln>`
			}
			sp := `<xdr:sp><xdr:nvSpPr><xdr:cNvPr id="2" name="R"/><xdr:cNvSpPr/></xdr:nvSpPr><xdr:spPr>` + tc.xfrm +
				`<a:prstGeom prst="` + cmp.Or(tc.geom, "rect") + `"><a:avLst/></a:prstGeom><a:solidFill><a:srgbClr val="4472C4"/></a:solidFill>` + ln + tc.extra + `</xdr:spPr></xdr:sp>`
			d := readDrawing(t, sp)
			box := typeset.Rect{Width: w, Height: h}
			if tc.box != nil {
				box = *tc.box
			}
			if tc.want == nil {
				if d.Reach != nil {
					if got, ok := reached(t.Context(), d, box); ok {
						t.Errorf("reach %+v, want none", got)
					}
				}
				return
			}
			if d.Reach == nil {
				t.Fatal("no reach")
			}
			got, ok := reached(t.Context(), d, box)
			tol := cmp.Or(tc.tol, 1e-6)
			if !ok || math.Abs(got.X-tc.want.X) > tol || math.Abs(got.Y-tc.want.Y) > tol || math.Abs(got.Width-tc.want.Width) > tol || math.Abs(got.Height-tc.want.Height) > tol {
				t.Errorf("reach %+v %t, want %+v", got, ok, *tc.want)
			}
		})
	}
}

// TestRead_DrawingReachCamera locks the reach of a rectangle under an
// isometric camera: the projected corners, past the anchors' box on every
// side, as x61a-painted-extent prints 3.5 points of it past a break that
// the anchors end above.
func TestRead_DrawingReachCamera(t *testing.T) {
	t.Parallel()
	sp := `<xdr:sp><xdr:nvSpPr><xdr:cNvPr id="2" name="R"/><xdr:cNvSpPr/></xdr:nvSpPr><xdr:spPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="1828800" cy="1454150"/></a:xfrm>` +
		`<a:prstGeom prst="rect"><a:avLst/></a:prstGeom><a:solidFill><a:srgbClr val="4472C4"/></a:solidFill>` +
		`<a:scene3d><a:camera prst="isometricOffAxis1Right"/><a:lightRig rig="threePt" dir="t"/></a:scene3d></xdr:spPr></xdr:sp>`
	d := readDrawing(t, sp)
	box := typeset.Rect{Width: 144, Height: 114.5}
	if d.Reach == nil {
		t.Fatal("no reach")
	}
	got, ok := reached(t.Context(), d, box)
	if !ok || got.Y+got.Height <= box.Height || got.Y >= 0 {
		t.Errorf("reach %+v %t, want past the box's top and bottom", got, ok)
	}
}

// reached returns the union of the boxes d's Reach returns for box,
// false for none.
func reached(ctx context.Context, d sheet.Drawing, box typeset.Rect) (typeset.Rect, bool) {
	parts := d.Reach(ctx, box)
	if len(parts) == 0 {
		return typeset.Rect{}, false
	}
	out := parts[0]
	for _, p := range parts[1:] {
		x0, y0 := min(out.X, p.X), min(out.Y, p.Y)
		x1, y1 := max(out.X+out.Width, p.X+p.Width), max(out.Y+out.Height, p.Y+p.Height)
		out = typeset.Rect{X: x0, Y: y0, Width: x1 - x0, Height: y1 - y0}
	}
	return out, true
}

// readDrawing reads a workbook of one sheet whose drawing anchors obj from
// B12 to E19, and returns that drawing.
func readDrawing(t *testing.T, obj string) sheet.Drawing {
	t.Helper()
	drawing := `<xdr:wsDr ` + drawingNS + `><xdr:twoCellAnchor>` +
		`<xdr:from><xdr:col>1</xdr:col><xdr:colOff>0</xdr:colOff><xdr:row>11</xdr:row><xdr:rowOff>0</xdr:rowOff></xdr:from>` +
		`<xdr:to><xdr:col>4</xdr:col><xdr:colOff>0</xdr:colOff><xdr:row>18</xdr:row><xdr:rowOff>0</xdr:rowOff></xdr:to>` +
		obj + `<xdr:clientData/></xdr:twoCellAnchor></xdr:wsDr>`
	files := workbookFiles([]testSheet{{
		name: "S", xml: `<sheetData/><drawing r:id="rIdD"/>`,
		rels: `<Relationship Id="rIdD" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/drawing" Target="../drawings/drawing1.xml"/>`,
	}}, minimalStyles, "", "", map[string]string{"xl/drawings/drawing1.xml": drawing})
	doc, _ := readBytes(t, zipFiles(t, files))
	if len(doc.Sheets) != 1 || len(doc.Sheets[0].Drawings) != 1 {
		t.Fatalf("want one drawing: %+v", doc.Sheets)
	}
	return doc.Sheets[0].Drawings[0]
}
