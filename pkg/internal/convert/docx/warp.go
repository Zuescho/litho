package docx

import (
	"context"
	"fmt"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/officefx"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// warpedBox returns a text box of w by h points whose text its body
// warps (ECMA-376 Part 1, 20.1.9.19 prstTxWarp) as a vector picture: the
// shape's geometry, filled and outlined, under its text laid out in the
// box less its insets and warped to the preset fitted to that area, as
// [officefx.WarpText] warps PowerPoint's; text that does not wrap warps
// over its longest line's width only. nil when the preset draws nothing,
// the caller then laying the text out unwarped.
//
// Word warps a text box's text as PowerPoint warps a shape's: the
// presets, their lanes and the outlines are the ones of the shared warp.
//
// # Corpus evidence
//
//   - litho/docx shapes-wordart: Word prints the text of six WordArt
//     boxes of 201.6 by 72 points, wrap none, warped to textArchUp,
//     textWave1, textCirclePour, textInflate, textSlantUp and
//     textTriangle; "Wave" in 36-point Calibri Bold, a centred paragraph,
//     stretches from the left inset over its own 83.4 points and between
//     the top and bottom insets, and the text stays in the page at its
//     unwarped place.
func (d *document) warpedBox(s *story, sp, bodyPr, content *ooxml.Element, warp *shape.TextWarp, st *css.Style, ss ooxml.ShapeStyle, w, h float64, insets [4]float64, alt string, depth int) *layout.Node {
	if !(w > 0) || !(h > 0) {
		return nil
	}
	inner := typeset.Rect{X: insets[css.Left], Y: insets[css.Top], Width: w - insets[css.Left] - insets[css.Right], Height: h - insets[css.Top] - insets[css.Bottom]}
	if !(inner.Width > 0) || !(inner.Height > 0) {
		return nil
	}
	if lanes := shape.WarpLanes(warp, inner); lanes == nil {
		if warp.Custom != nil || warp.Preset != "textNoShape" {
			d.warn(warn.ContentUnsupported, warn.Approximated, "warped text of an unknown shape is drawn unwarped")
		}
		return nil
	}
	tb := d.textBox(s, content, inner.Width, 0, ooxml.ShapeStyle{}, [4]float64{}, alt, depth)
	if len(tb.Children) == 0 {
		return nil
	}
	// Text that does not wrap (21.1.2.1.1 bodyPr wrap none) spans its
	// longest line, from the box's left inset: the warp spans that.
	unwrapped := attrOr(bodyPr, "wrap") == "none"
	flow := &layout.Node{Kind: layout.Element, Style: d.blockStyle(), ID: measureFlow, Children: tb.Children}
	flow.Style.Width = css.Pts(inner.Width)
	if unwrapped {
		flow.Style.Width = css.Dimension{Kind: css.MaxContent}
	}
	res, err := layout.Layout(d.ctx, flow, d.fonts, layout.Options{
		Page:     layout.PageBox{Width: measureSide, Height: measureSide},
		Lang:     d.lang(),
		Image:    d.loadShade,
		MaxPages: maxSubLayoutPages,
	})
	defer res.Release()
	if err != nil || len(res.Pages) == 0 {
		d.stop(err)
		return nil
	}
	if unwrapped && res.ContentWidth > 0 {
		inner.Width = res.ContentWidth
	}
	// The text keeps its unwarped place, for a reader that copies it, set
	// in the area as the body's anchor says.
	dy := 0.0
	if e, ok := res.Extents[measureFlow]; ok {
		switch attrOr(bodyPr, "anchor") {
		case "ctr":
			dy = (inner.Height - e.Height) / 2
		case "b":
			dy = inner.Height - e.Height
		}
	}
	m := typeset.Matrix{A: 1, D: 1, E: inner.X, F: inner.Y + dy}
	fit := ooxml.OnOff(attrOr(bodyPr, "fromWordArt"), false)
	text, notes, err := officefx.WarpText(d.ctx, res.Pages[0].Content, m, &officefx.Warp{Lanes: shape.WarpLanes(warp, inner), Fit: fit, Block: inner.Width, LinesOutside: true}, &d.outlines)
	if err != nil {
		d.stop(err)
		return nil
	}
	if notes.Capped {
		d.warn(warn.LimitReached, warn.Approximated, fmt.Sprintf("warped text of more than %d glyphs is drawn unwarped", officefx.MaxWarpGlyphs))
	}
	if notes.Effects {
		d.warn(warn.ContentUnsupported, warn.Omitted, "the effects of warped text are not drawn")
	}
	spPr := sp.Child(ooxml.NSWPS, "spPr")
	g := ooxml.ParseGeometry(spPr)
	n := d.vectorShape(st, g, ss, w, h)
	paint := n.Picture.Vector
	n.Picture.Vector = func(ctx context.Context, r typeset.Rect) []typeset.Fragment {
		out := paint(ctx, r)
		if len(text) == 0 {
			return out
		}
		return append(out, &typeset.Group{
			Transform: typeset.Matrix{A: r.Width / w, D: r.Height / h, E: r.X, F: r.Y},
			Opacity:   1,
			Content:   text,
		})
	}
	n.Role, n.Alt = "Figure", alt
	if alt == "" {
		n.Alt = office.ShownText(tb.Children)
	}
	if xfrm := spPr.Child(ooxml.NSA, "xfrm"); xfrm != nil {
		rot, fh, fv := ooxml.Transform2D(xfrm)
		setTransform(n.Style, rot, fh, fv)
	}
	return n
}
