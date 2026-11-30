package flatten

import (
	"context"
	"maps"
	"math"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/graphics"
	"github.com/gotenberg/litho/pkg/internal/graphics/content"
	"github.com/gotenberg/litho/pkg/internal/render/geom"
)

// maxTintCellBytes bounds the decoded content of a tiling pattern cell
// [flattener.tintedPattern] rewrites. Anti-DoS guard, not spec-mandated: a
// cell of hatching, dots or a checker is a few hundred bytes, and a cell past
// a megabyte is composited as any other translucent fill.
const maxTintCellBytes = 1 << 20

// Tint is a translucent fill with a tiling pattern that the flattening keeps
// as vector content: the pattern's cell paints in opaque colours, its only
// transparency is the constant alpha of the painting, and what lies under it
// is one opaque colour, so the colours it composites to are known without
// drawing the page.
type Tint struct {
	// Unit is the painting's index in [Analysis.Units].
	Unit int
	// Pattern names the tiling pattern in the page's /Pattern resources.
	Pattern string
	// Alpha is the constant alpha of the painting, CA for a stroke and ca
	// for a fill (ISO 32000-2, 11.6.4.4).
	Alpha float64
	// Backdrop is the colour under the painting, in RGB.
	Backdrop [3]float64
	// Stroke reports a stroke, else a fill.
	Stroke bool
}

// tintPaint is what a path painting with a translucent tiling pattern needs
// for [Tint]: the pattern, the alpha, and whether it strokes.
type tintPaint struct {
	pattern string
	alpha   float64
	stroke  bool
}

// tintPaintOf returns the [tintPaint] of painting p under st, or nil when its
// transparency is more than a constant alpha on one painted colour that a
// tiling pattern gives: a soft mask, a blend mode other than Normal, alpha is
// shape, or a painting that fills and strokes.
func tintPaintOf(st *graphics.State, p paints) *tintPaint {
	if p.fill == p.stroke || st.SoftMask != nil || st.AlphaIsShape {
		return nil
	}
	switch st.BlendMode {
	case "", "Normal", "Compatible":
	default:
		return nil
	}
	c, alpha := st.Fill, st.FillAlpha
	if p.stroke {
		c, alpha = st.Stroke, st.StrokeAlpha
	}
	if c.Pattern == "" || c.PatternType != "Tiling" || !(alpha > 0 && alpha < 1) {
		return nil
	}
	return &tintPaint{pattern: c.Pattern, alpha: alpha, stroke: p.stroke}
}

// solidRGB returns, in RGB, an opaque colour a fill paints in DeviceGray or
// DeviceRGB, the spaces a page whose transparency blends in RGB composites
// without conversion (ISO 32000-2, 10.3.2).
func solidRGB(c graphics.Color) ([3]float64, bool) {
	clamp := func(v float64) float64 { return min(1, max(0, v)) }
	switch {
	case c.Pattern != "":
		return [3]float64{}, false
	case c.Space.Family == graphics.FamilyDeviceGray && len(c.Components) == 1:
		g := clamp(c.Components[0])
		return [3]float64{g, g, g}, true
	case c.Space.Family == graphics.FamilyDeviceRGB && len(c.Components) == 3:
		return [3]float64{clamp(c.Components[0]), clamp(c.Components[1]), clamp(c.Components[2])}, true
	}
	return [3]float64{}, false
}

// pathShape follows the path under construction to tell whether it is one
// rectangle with its sides along the axes of default user space: a re, or a
// moveto and three or four linetos round its corners, closed or not.
type pathShape struct {
	points   []geom.Point
	subpaths int
	rect     bool
	other    bool
}

// add records a path construction operator op under ctm.
func (s *pathShape) add(op content.Operation, ctm geom.Matrix) {
	nums := func(n int) ([]float64, bool) {
		if len(op.Operands) != n {
			return nil, false
		}
		out := make([]float64, n)
		for i, o := range op.Operands {
			v, ok := document.Number(o)
			if !ok {
				return nil, false
			}
			out[i] = v
		}
		return out, true
	}
	switch op.Operator {
	case "re":
		v, ok := nums(4)
		s.subpaths++
		if !ok || s.subpaths > 1 {
			s.other = true
			return
		}
		s.rect = true
		for _, p := range []geom.Point{{X: v[0], Y: v[1]}, {X: v[0] + v[2], Y: v[1]}, {X: v[0] + v[2], Y: v[1] + v[3]}, {X: v[0], Y: v[1] + v[3]}} {
			s.points = append(s.points, ctm.Apply(p))
		}
	case "m", "l":
		v, ok := nums(2)
		if op.Operator == "m" {
			s.subpaths++
		}
		if !ok || s.subpaths > 1 || s.rect || len(s.points) > 5 {
			s.other = true
			return
		}
		s.points = append(s.points, ctm.Apply(geom.Point{X: v[0], Y: v[1]}))
	case "h":
	default:
		s.other = true
	}
}

// isRect reports whether the path is one rectangle along the axes of
// default user space, each side of some length.
func (s *pathShape) isRect() bool {
	pts := s.points
	if s.other || s.subpaths != 1 {
		return false
	}
	if len(pts) == 5 && pts[4] == pts[0] {
		pts = pts[:4]
	}
	if len(pts) != 4 {
		return false
	}
	// Each side runs along one axis, the sides turning by a right angle.
	for i := range 4 {
		a, b, c := pts[i], pts[(i+1)%4], pts[(i+2)%4]
		horizontal, vertical := a.Y == b.Y, a.X == b.X
		next := b.Y == c.Y
		if horizontal == vertical || next == horizontal {
			return false
		}
	}
	return true
}

// tints turns the translucent tiling pattern paintings whose colours can be
// resolved without drawing into [Tint]s: the unit stops being transparent
// and joins no region. A painting qualifies when its pattern's cell paints
// opaque DeviceGray or DeviceRGB colours alone ([tintableCell]), it sets no
// clip and does not overprint, and the last unit drawn before it that
// reaches its box is a filled rectangle of one such colour, opaque, under
// a clip that is its box, covering the painting's box whole; or nothing
// lies under it, and it lies on the paper, white.
//
// Compositing the painting leaves an image drawn at the resolution of the
// flattening beside vector content drawn at a viewer's, and a renderer
// rounds a pattern's period to its own pixels (ISO 32000-1, 8.7.3.1, Table
// 75: constant spacing), so the cells inside the image and beside it do not
// line up at any resolution but the flattening's. No image can follow every
// viewer's rounding, so the painting stays vector, in colours the cell's own
// blended with the backdrop at the alpha (ISO 32000-2, 11.3.3: the result of
// a colour c at alpha a over an opaque backdrop b is a c + (1 - a) b). That
// is what the painting composites to wherever the cell paints, edges
// included, and where it paints nothing the backdrop shows as before.
//
// # Corpus evidence
//
//   - probe, html: a page whose SVG fills two squares with patterns at
//     fill-opacity 0.6 drew 4,594 of 84,375 pixels apart from its PDF/A-1b
//     output at 72 dpi under the render cell's rule, 8,600 of 150,000 at 96
//     and 34,228 of 366,758 at 150; none at 300, the flattening's own.
func (a *Analysis) tints(ctx context.Context, w *walker) {
	for i := range a.Units {
		u := &a.Units[i]
		if u.tint == nil || !u.Transparent || u.Clips || u.Overprint || u.Box.Empty() {
			continue
		}
		backdrop, ok := a.backdrop(i)
		if !ok || !w.scan.tintableCell(ctx, w.res, u.tint.pattern) {
			continue
		}
		u.Transparent = false
		a.Tints = append(a.Tints, Tint{Unit: i, Pattern: u.tint.pattern, Alpha: u.tint.alpha, Backdrop: backdrop, Stroke: u.tint.stroke})
	}
}

// backdrop returns the one colour under unit i's box, see [Analysis.tints].
func (a *Analysis) backdrop(i int) ([3]float64, bool) {
	box := a.Units[i].Box
	for j := i - 1; j >= 0; j-- {
		under := a.Units[j]
		if under.Box.Intersect(box).Empty() {
			continue
		}
		if under.solid == nil || under.Transparent || under.Overprint || under.Clips || !a.positions[under.Last].boxed {
			return [3]float64{}, false
		}
		if under.Box.Intersect(box) != box {
			return [3]float64{}, false
		}
		return *under.solid, true
	}
	return [3]float64{1, 1, 1}, true
}

// tintableCell reports whether the tiling pattern name, in resources, is one
// [cellTint] rewrites: a coloured pattern (ISO 32000-2, 8.7.3.1, PaintType
// 1) whose cell paints no transparency.
func (s *scanner) tintableCell(ctx context.Context, resources ast.PdfDict, name string) bool {
	obj := s.lookup(ctx, resources, "Pattern", ast.PdfName(name))
	stream, err := document.ResolveStream(ctx, s.doc, obj)
	if err != nil || stream.Dict == nil {
		return false
	}
	if paint, err := document.ResolveInt(ctx, s.doc, stream.Dict["PaintType"]); err != nil || paint != 1 {
		return false
	}
	if s.tiling(ctx, obj, stream, 1, nil) {
		return false
	}
	data, err := s.doc.DecodeStream(ctx, stream)
	if err != nil || len(data) > maxTintCellBytes {
		return false
	}
	_, ok := cellTint(ctx, data, 0.5, [3]float64{})
	return ok
}

// cellTint rewrites the content of a tiling pattern cell so that each colour
// it paints, c, becomes alpha c + (1 - alpha) backdrop in DeviceRGB, from its
// initial black on (ISO 32000-2, 8.4.1, Table 51). It refuses, false, a cell
// that paints anything but paths, or in any space but DeviceGray and
// DeviceRGB named directly: an image, text, a shading, a form, a graphics
// state, a named colour space or CMYK.
func cellTint(ctx context.Context, data []byte, alpha float64, backdrop [3]float64) ([]byte, bool) {
	ops, ranges, err := content.ParseStreamDataWithOffsets(ctx, data)
	if err != nil {
		return nil, false
	}
	blend := func(c [3]float64) string {
		var b strings.Builder
		for k, v := range c {
			if k > 0 {
				b.WriteByte(' ')
			}
			b.WriteString(number(float64(alpha*min(1, max(0, v))) + float64((1-alpha)*backdrop[k])))
		}
		return b.String()
	}
	black := blend([3]float64{})
	// The components each painting colour space takes, fill and stroke,
	// saved by q and restored by Q.
	type spaces struct{ fill, stroke int }
	stack := []spaces{{1, 1}}
	var out strings.Builder
	out.WriteString(black + " rg " + black + " RG\n")
	prev := 0
	for i, op := range ops {
		cur := &stack[len(stack)-1]
		stroke := strings.ToUpper(op.Operator) == op.Operator
		set := func(n int) {
			if stroke {
				cur.stroke = n
			} else {
				cur.fill = n
			}
		}
		var replace string
		paint := " rg"
		if stroke {
			paint = " RG"
		}
		switch op.Operator {
		case "m", "l", "c", "v", "y", "h", "re", "f", "F", "f*", "S", "s", "B", "B*", "b", "b*", "n", "W", "W*",
			"cm", "w", "J", "j", "M", "d", "ri", "i", "BMC", "BDC", "EMC", "MP", "DP":
			continue
		case "q":
			stack = append(stack, *cur)
			continue
		case "Q":
			if len(stack) > 1 {
				stack = stack[:len(stack)-1]
			}
			continue
		case "g", "G", "rg", "RG":
			n := 1
			if op.Operator == "rg" || op.Operator == "RG" {
				n = 3
			}
			c, ok := tintComponents(op.Operands, n)
			if !ok {
				return nil, false
			}
			set(n)
			replace = blend(c) + paint
		case "cs", "CS":
			if len(op.Operands) != 1 {
				return nil, false
			}
			switch name, _ := op.Operands[0].(ast.PdfName); name {
			case "DeviceGray":
				set(1)
			case "DeviceRGB":
				set(3)
			default:
				return nil, false
			}
			replace = black + paint
		case "sc", "scn", "SC", "SCN":
			n := cur.fill
			if stroke {
				n = cur.stroke
			}
			c, ok := tintComponents(op.Operands, n)
			if !ok {
				return nil, false
			}
			replace = blend(c) + paint
		default:
			return nil, false
		}
		r := ranges[i]
		out.Write(data[prev:r.Start])
		out.WriteString(" " + replace)
		prev = r.End
	}
	out.Write(data[prev:])
	return []byte(out.String()), true
}

// tintComponents reads n colour components, DeviceGray's one as three.
func tintComponents(operands []ast.PdfObject, n int) ([3]float64, bool) {
	if len(operands) != n {
		return [3]float64{}, false
	}
	var c [3]float64
	for k, o := range operands {
		v, ok := document.Number(o)
		if !ok || math.IsNaN(v) || math.IsInf(v, 0) {
			return [3]float64{}, false
		}
		c[k] = v
	}
	if n == 1 {
		c[1], c[2] = c[0], c[0]
	}
	return c, true
}

// tintKey names the copy [flattener.tintedPattern] makes of a pattern for
// one alpha and backdrop.
type tintKey struct {
	num      int
	alpha    float64
	backdrop [3]float64
}

// tintedPattern returns the opaque copy of the tiling pattern obj that t
// paints with: its cell rewritten by [cellTint], every other entry kept.
func (f *flattener) tintedPattern(ctx context.Context, obj ast.PdfObject, t Tint) (ast.PdfObject, bool, error) {
	ref, isRef := obj.(ast.PdfIndirectRef)
	key := tintKey{num: ref.ObjectNum, alpha: t.Alpha, backdrop: t.Backdrop}
	if isRef {
		if c, ok := f.tinted[key]; ok {
			return c, true, nil
		}
	}
	stream, err := document.ResolveStream(ctx, f.doc, obj)
	if err != nil || stream.Dict == nil {
		return nil, false, ctx.Err()
	}
	data, err := f.doc.DecodeStream(ctx, stream)
	if err != nil || len(data) > maxTintCellBytes {
		return nil, false, ctx.Err()
	}
	cell, ok := cellTint(ctx, data, t.Alpha, t.Backdrop)
	if !ok {
		return nil, false, ctx.Err()
	}
	dict := maps.Clone(stream.Dict)
	for _, k := range []ast.PdfName{"Filter", "DecodeParms", "DL", "Length"} {
		delete(dict, k)
	}
	dict["Length"] = ast.PdfInt(len(cell))
	copied := f.alloc.Alloc(ast.NewStream(dict, cell))
	if isRef {
		f.tinted[key] = copied
	}
	return copied, true, nil
}

// blendsInRGB reports whether pg's transparency composites in RGB, where
// [Tint]'s colours are what the flattening's composite would hold: no page
// group names another blending space (ISO 32000-2, 11.4.7), and no output
// intent gives a grey or CMYK device ([flattener.deviceSpace]).
func (f *flattener) blendsInRGB(ctx context.Context, pg *document.Page) bool {
	if f.deviceSpace(ctx, pg) != nil {
		return false
	}
	group, err := document.ResolveDict(ctx, f.doc, pg.Dict["Group"])
	if err != nil || group == nil || group["CS"] == nil {
		return ctx.Err() == nil
	}
	cs, err := document.ResolveObject(ctx, f.doc, group["CS"])
	name, isName := cs.(ast.PdfName)
	return err == nil && isName && name == "DeviceRGB"
}

// tint paints each of a's [Tint]s that no region took with the opaque copy
// of its pattern, through edit, and returns the copies by the names they
// take in the page's /Pattern resources. A Tint whose cell no longer reads
// keeps its painting as it was.
func (f *flattener) tint(ctx context.Context, a *Analysis, removed map[int]bool, edit func(int) *opEdit) (ast.PdfDict, error) {
	if len(a.Tints) == 0 {
		return nil, nil
	}
	patterns, err := document.ResolveDict(ctx, f.doc, f.scan.pageResources["Pattern"])
	if err != nil || patterns == nil {
		return nil, ctx.Err()
	}
	out := ast.PdfDict{}
	names := map[ast.PdfObject]ast.PdfName{}
	for _, t := range a.Tints {
		if removed[t.Unit] {
			continue
		}
		copied, ok, err := f.tintedPattern(ctx, patterns[ast.PdfName(t.Pattern)], t)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		name, known := names[copied]
		if !known {
			taken := maps.Clone(patterns)
			maps.Copy(taken, out)
			name = f.newName(taken, f.prefix("FlatPt", "Rp"))
			names[copied], out[name] = name, copied
		}
		u := a.Units[t.Unit]
		set := "/Pattern cs /" + string(name) + " scn"
		if t.Stroke {
			set = "/Pattern CS /" + string(name) + " SCN"
		}
		// The painting's own alpha stays in its graphics state, which the
		// flattening makes opaque; q and Q keep the copy to this painting,
		// which sets no clip.
		edit(u.First).before = append(edit(u.First).before, "\nq "+set+"\n"...)
		edit(u.Last).after = append(edit(u.Last).after, "\nQ\n"...)
	}
	return out, nil
}
