package slides

import (
	"math"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// maxTileCells caps the cells of a tiled picture fill over its area,
// which a reader paints one by one. Anti-DoS guard, not spec-mandated: a
// slide tiled with a 2-point texture, the smallest the corpora print,
// takes about 120,000 cells; past the cap a cell is under a tenth of a
// point, too small to show a texture, and the picture is stretched.
const maxTileCells = 1 << 20

// colorOf returns c as a composition colour.
func colorOf(c css.Color) typeset.Color {
	return typeset.Color{R: c.R, G: c.G, B: c.B, A: c.A}
}

// fill returns what paints the area ops encloses, box being the shape's
// box the fill is fitted to (ECMA-376 Part 1, 20.1.8: solidFill, gradFill,
// blipFill, pattFill): a solid colour, tinted by the path's fill mode
// (shape.Shade), and a gradient through the shape engine's fill; a
// picture or a pattern through the builder's own, which draw a vector
// picture and a pattern's pixel cell the engine does not.
func (b *builder) fill(f *Fill, box typeset.Rect, ops []typeset.PathOp, mode shape.FillMode) []typeset.Fragment {
	if f == nil || len(ops) == 0 || !finite(box) {
		return nil
	}
	switch f.Kind {
	case FillSolid:
		if f.Color.A <= 0 {
			return nil
		}
		return shape.Fill(ops, box, shape.Paint{Kind: shape.PaintSolid, Color: shape.Shade(colorOf(f.Color), mode)})
	case FillGradient:
		if f.Gradient == nil || len(f.Gradient.Stops) < 2 {
			return nil
		}
		g := f.Gradient
		p := shape.Paint{Kind: shape.PaintGradient, Angle: g.Angle, Radial: g.Radial}
		// The border is a band of the first stop's colour the stops start
		// after (ODF 1.3 Part 3, 20.150 draw:border).
		border := 0.0
		if g.Border > 0 && g.Border < 1 {
			border = g.Border
			p.Stops = append(p.Stops, typeset.ColorStop{Offset: 0, Color: colorOf(g.Stops[0].Color)})
		}
		stops := g.Stops
		if g.Blend != nil {
			stops = g.Blend
		}
		for _, st := range stops {
			p.Stops = append(p.Stops, typeset.ColorStop{Offset: border + float64(st.Position*(1-border)), Color: colorOf(st.Color)})
		}
		p.Rect = g.Rect
		out := shape.Fill(ops, box, p)
		switch {
		case g.Circle:
			circleRadial(out, box, g.Tile)
		case g.Radial && !g.Rect:
			centreRadial(out, box, g.CenterX, g.CenterY)
		}
		return out
	case FillPicture:
		content := b.pictureFill(f.Picture, f, box)
		if len(content) == 0 {
			return nil
		}
		return []typeset.Fragment{&typeset.Group{Transform: typeset.Identity, Opacity: 1, Clip: &typeset.Path{Ops: ops, Fill: &typeset.Fill{}}, Content: content}}
	case FillPattern:
		return b.patternFill(f, box, ops)
	case FillNone:
	}
	return nil
}

// centreRadial moves the radial shadings of frags, which the engine
// centres on box, to the centre (cx, cy), fractions of the box, keeping
// their size, as Impress draws a radial gradient whose centre is off the
// middle (ODF 1.3 Part 3, 20.150 draw:cx and draw:cy; ECMA-376 Part 1,
// 20.1.8.31 fillToRect). A zero centre is the middle.
func centreRadial(frags []typeset.Fragment, box typeset.Rect, cx, cy float64) {
	if cx == 0 && cy == 0 || math.IsNaN(cx) || math.IsNaN(cy) {
		return
	}
	cx, cy = min(max(cx, -1), 2), min(max(cy, -1), 2)
	for _, f := range frags {
		if p, ok := f.(*typeset.Path); ok && p.Fill != nil && p.Fill.Shading != nil && p.Fill.Shading.Kind == typeset.Radial {
			p.Fill.Shading.Transform.E = box.X + float64(cx*box.Width)
			p.Fill.Shading.Transform.F = box.Y + float64(cy*box.Height)
		}
	}
}

// circleRadial makes the radial shadings of frags, which the engine draws
// as the ellipse through box's corners, the circle centred on the tile
// rectangle through its corners ([Gradient.Circle]), tile being its
// insets from box's left, top, right and bottom edges as fractions of
// box's size. A tile of no area leaves the shadings as they are.
func circleRadial(frags []typeset.Fragment, box typeset.Rect, tile [4]float64) {
	x0 := box.X + float64(tile[0]*box.Width)
	y0 := box.Y + float64(tile[1]*box.Height)
	x1 := box.X + box.Width - float64(tile[2]*box.Width)
	y1 := box.Y + box.Height - float64(tile[3]*box.Height)
	w, h := x1-x0, y1-y0
	if !numeric.PositiveFinite(w) || !numeric.PositiveFinite(h) {
		return
	}
	r := detmath.Hypot(w, h) / 2
	for _, f := range frags {
		if p, ok := f.(*typeset.Path); ok && p.Fill != nil && p.Fill.Shading != nil && p.Fill.Shading.Kind == typeset.Radial {
			p.Fill.Shading.Transform = typeset.Matrix{A: r, D: r, E: x0 + float64(w/2), F: y0 + float64(h/2)}
		}
	}
}

// pictureFill returns the fragments of the picture pic over box:
// stretched to it, or, for a tiled fill, a tiling pattern of one cell
// (ISO 32000-1, 8.7.3.1) the reader repeats over the box: the picture at
// its natural size times the rule's scales, the first tile aligned in
// the box and moved by the rule's offsets (ECMA-376 Part 1, 20.1.8.58
// tile). A fill whose cells over the box pass [maxTileCells] is
// stretched, with a warning.
//
// # Corpus evidence
//
//   - openxmlsdk/pptx: O12_templates/FamilyTree_TP10107970.potx prints in
//     PowerPoint its theme's tiled background, a 6-point texture under sx
//     35% and sy 40%, as a tiling pattern of one 2.16-point cell.
func (b *builder) pictureFill(pic *layout.Picture, f *Fill, box typeset.Rect) []typeset.Fragment {
	if pic == nil || (pic.Source == nil && pic.Vector == nil) {
		b.warn(warn.PictureMissing, warn.Omitted, "a picture fill has no picture and paints nothing")
		return nil
	}
	if !f.Tile || !numeric.Positive(pic.Width) || !numeric.Positive(pic.Height) {
		return b.picture(pic, box)
	}
	rule := TileRule{ScaleX: 1, ScaleY: 1}
	if f.TileRule != nil {
		rule = *f.TileRule
	}
	w, h := float64(pic.Width*rule.ScaleX), float64(pic.Height*rule.ScaleY)
	if !numeric.PositiveFinite(w) || !numeric.PositiveFinite(h) || math.Ceil(box.Width/w)*math.Ceil(box.Height/h) > maxTileCells {
		b.warn(warn.LimitReached, warn.Approximated, "a tiled picture fill needs too many copies and is stretched instead")
		return b.picture(pic, box)
	}
	content := b.picture(pic, typeset.Rect{Width: w, Height: h})
	if f := b.tiling(box, rule, w, h, content); f != nil {
		return f
	}
	return b.picture(pic, box)
}

// tiling returns the path filling box with a tiling pattern of one cell
// of w by h drawn by content, its first tile placed by rule's alignment
// and offsets; nil when the placement is not finite.
func (b *builder) tiling(box typeset.Rect, rule TileRule, w, h float64, content []typeset.Fragment) []typeset.Fragment {
	x := box.X + float64(rule.AlignX*(box.Width-w)) + rule.OffsetX
	y := box.Y + float64(rule.AlignY*(box.Height-h)) + rule.OffsetY
	if !numeric.Finite(x) || !numeric.Finite(y) {
		return nil
	}
	return []typeset.Fragment{&typeset.Path{Ops: rectOps(box), Fill: &typeset.Fill{Tiling: &typeset.Tiling{
		Content: content, Width: w, Height: h, XStep: w, YStep: h,
		Transform: typeset.Matrix{A: 1, D: 1, E: x, F: y},
	}}}}
}

// picture returns the fragments that paint pic into r.
func (b *builder) picture(pic *layout.Picture, r typeset.Rect) []typeset.Fragment {
	if pic == nil || r.Width <= 0 || r.Height <= 0 {
		return nil
	}
	if pic.Vector != nil {
		return pic.Vector(b.ctx, r)
	}
	if pic.Source == nil {
		return nil
	}
	return []typeset.Fragment{&typeset.Image{Rect: r, Source: pic.Source}}
}

// patternFill returns the pattern fill f of the area ops encloses within
// box (ECMA-376 Part 1, 20.1.8.47 pattFill, 20.1.10.51
// ST_PresetPatternVal). With PatternTile set it is Office's: the preset's
// 8 by 8 tile at 96 pixels to the inch, through the shape engine. Without,
// it is Impress's: the hatch its import maps the preset to, sets of
// parallel lines 0.1 point wide in the foreground colour, over the
// background colour (LibreOffice's oox/inc/drawingml/hatchmap.hxx), a
// preset the map lacks painting the foreground at half opacity over the
// background.
//
// # Corpus evidence
//
//   - litho/pptx: background-pattern's dkDnDiag slide prints in PowerPoint's
//     reference as diagonal bands 3 points apart, the preset's 4-pixel
//     pitch at 96 pixels to the inch, where the 0.1-point hatch lines
//     print the slide nearly white.
//   - libreoffice/pptx: sd/tdf107608.pptx, a shape turned 270 degrees,
//     prints its ltDnDiag lines falling to the right: the hatch keeps its
//     angle on the page.
func (b *builder) patternFill(f *Fill, box typeset.Rect, ops []typeset.PathOp) []typeset.Fragment {
	if f.PatternTile {
		return shape.Fill(ops, box, shape.Paint{Kind: shape.PaintPattern, Pattern: f.Pattern, Color: colorOf(f.Color), Background: colorOf(f.Background)})
	}
	var out []typeset.Fragment
	if f.Background.A > 0 {
		out = append(out, &typeset.Path{Ops: ops, Fill: &typeset.Fill{Color: colorOf(f.Background)}})
	}
	if f.Color.A <= 0 {
		return out
	}
	h, ok := presetHatches[f.Pattern]
	// The hatch keeps its angle on the page: the shape's clockwise turn
	// turns it back.
	h.angle += float64(10 * b.hatchTurn)
	lines := hatchOps(h, box)
	if !ok || lines == nil {
		b.warn(warn.ContentUnsupported, warn.Approximated, "the pattern "+quote(f.Pattern)+" is drawn as its foreground at half opacity")
		c := colorOf(f.Color)
		c.A /= 2
		return append(out, &typeset.Path{Ops: ops, Fill: &typeset.Fill{Color: c}})
	}
	return append(out, &typeset.Group{
		Transform: typeset.Identity, Opacity: 1,
		Clip:    &typeset.Path{Ops: ops, Fill: &typeset.Fill{}},
		Content: []typeset.Fragment{&typeset.Path{Ops: lines, Stroke: &typeset.Stroke{Color: colorOf(f.Color), Width: hatchLineWidth}}},
	})
}

// hatchLineWidth is the width of a hatch's lines, in points: the line
// width Impress sets at the top of every page and leaves in place.
const hatchLineWidth = 0.1

// maxHatchLines caps the lines of one hatch drawn. Anti-DoS guard, not
// spec-mandated: the densest preset over a full slide takes about 3,000.
const maxHatchLines = 1 << 14

// hatchStyle is how many sets of lines a hatch draws: one; two crossing at
// a right angle; three, the third at 45 degrees to the first
// (drawing::HatchStyle).
type hatchStyle uint8

// The hatch styles.
const (
	hatchSingle hatchStyle = iota
	hatchDouble
	hatchTriple
)

// hatch is a hatch fill: its style, the distance between its lines in
// hundredths of a millimetre, and the angle of its first set of lines in
// tenths of a degree, counter-clockwise from the horizontal
// (drawing::Hatch).
type hatch struct {
	style    hatchStyle
	distance float64
	angle    float64
}

// hatchOps returns the lines of the hatch h over box, through its top-left
// corner, nil for a hatch without spacing or with too many lines.
func hatchOps(h hatch, box typeset.Rect) []typeset.PathOp {
	d := h.distance * 72 / 2540
	if !numeric.Positive(d) || !finite(box) {
		return nil
	}
	angles := []float64{h.angle / 10}
	switch h.style {
	case hatchDouble:
		angles = append(angles, h.angle/10+90)
	case hatchTriple:
		angles = append(angles, h.angle/10+90, h.angle/10+45)
	case hatchSingle:
	}
	cx, cy := box.X+float64(box.Width/2), box.Y+float64(box.Height/2)
	r := float64(detmath.Hypot(box.Width, box.Height) / 2)
	var ops []typeset.PathOp
	for _, a := range angles {
		// With y down, a counter-clockwise angle runs up the page.
		s, c := detmath.Sincos(a * math.Pi / 180)
		dx, dy := c, -s
		nx, ny := s, c
		// The lines pass through the top-left corner: the offsets along
		// the normal of the lines that cross the box.
		o := float64((box.X-cx)*nx) + float64((box.Y-cy)*ny)
		lo := math.Ceil((-r - o) / d)
		hi := math.Floor((r - o) / d)
		if hi-lo+1 > maxHatchLines || len(ops)/2+int(hi-lo+1) > maxHatchLines {
			return nil
		}
		for k := lo; k <= hi; k++ {
			px, py := cx+float64((o+float64(k*d))*nx), cy+float64((o+float64(k*d))*ny)
			ops = append(ops,
				typeset.PathOp{Kind: typeset.MoveTo, P: [3]typeset.Point{{X: px - float64(r*dx), Y: py - float64(r*dy)}}},
				typeset.PathOp{Kind: typeset.LineTo, P: [3]typeset.Point{{X: px + float64(r*dx), Y: py + float64(r*dy)}}})
		}
	}
	return ops
}

// presetHatches maps the DrawingML preset patterns to the hatches
// Impress draws them as (LibreOffice's oox/inc/drawingml/hatchmap.hxx,
// createHatch, at the commit the corpora pin).
var presetHatches = map[string]hatch{
	"pct5":       {hatchSingle, 250, 450},
	"pct10":      {hatchSingle, 200, 450},
	"pct20":      {hatchSingle, 150, 450},
	"dashUpDiag": {hatchSingle, 150, 450},
	"pct25":      {hatchDouble, 200, 450},
	"pct30":      {hatchDouble, 175, 450},
	"pct40":      {hatchDouble, 150, 450},
	"weave":      {hatchDouble, 150, 450},
	"pct50":      {hatchDouble, 125, 450},
	"pct60":      {hatchTriple, 150, 450},
	"pct70":      {hatchTriple, 125, 450},
	"pct75":      {hatchTriple, 100, 450},
	"pct80":      {hatchTriple, 75, 450},
	"pct90":      {hatchTriple, 50, 450},
	"horz":       {hatchSingle, 100, 0},
	"wave":       {hatchSingle, 100, 0},
	"vert":       {hatchSingle, 100, 900},
	"ltHorz":     {hatchSingle, 50, 0},
	"narHorz":    {hatchSingle, 50, 0},
	"ltVert":     {hatchSingle, 50, 900},
	"narVert":    {hatchSingle, 50, 900},
	"dkHorz":     {hatchSingle, 25, 0},
	"dkVert":     {hatchSingle, 25, 900},
	"dashHorz":   {hatchSingle, 150, 0},
	"dashVert":   {hatchSingle, 150, 900},
	"cross":      {hatchDouble, 100, 0},
	"lgGrid":     {hatchDouble, 100, 0},
	"dnDiag":     {hatchSingle, 100, 1350},
	"wdDnDiag":   {hatchSingle, 100, 1350},
	"upDiag":     {hatchSingle, 100, 450},
	"wdUpDiag":   {hatchSingle, 100, 450},
	"ltDnDiag":   {hatchSingle, 50, 1350},
	"dkDnDiag":   {hatchSingle, 50, 1350},
	"ltUpDiag":   {hatchSingle, 50, 450},
	"dkUpDiag":   {hatchSingle, 50, 450},
	"dashDnDiag": {hatchSingle, 150, 1350},
	"diagCross":  {hatchDouble, 100, 450},
	"smCheck":    {hatchDouble, 50, 450},
	"lgCheck":    {hatchDouble, 100, 450},
	"smGrid":     {hatchDouble, 50, 0},
	"dotGrid":    {hatchDouble, 400, 0},
	"smConfetti": {hatchSingle, 200, 600},
	"lgConfetti": {hatchSingle, 100, 600},
	"horzBrick":  {hatchDouble, 300, 0},
	"diagBrick":  {hatchDouble, 300, 450},
	"dotDmnd":    {hatchDouble, 300, 450},
	"solidDmnd":  {hatchDouble, 100, 450},
	"openDmnd":   {hatchDouble, 100, 450},
	"plaid":      {hatchTriple, 200, 900},
	"sphere":     {hatchTriple, 100, 0},
	"divot":      {hatchTriple, 400, 450},
	"shingle":    {hatchSingle, 200, 1350},
	"trellis":    {hatchDouble, 75, 450},
	"zigZag":     {hatchSingle, 75, 0},
}
