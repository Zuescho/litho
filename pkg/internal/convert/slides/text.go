package slides

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/formula"
	"github.com/gotenberg/litho/pkg/internal/intconv"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/numfmt"
	"github.com/gotenberg/litho/pkg/internal/officeface"
	"github.com/gotenberg/litho/pkg/internal/officefx"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/symbolfont"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// defaultFontSize is the size of a run whose style gives none: Impress's
// default text size, 18 points.
const defaultFontSize = 18

// maxFontSize caps a run's font size, in points. Anti-DoS guard, not
// spec-mandated: DrawingML stops at 4000 points (20.1.10.81
// ST_TextFontSize), the text stack at 1000.
const maxFontSize = 1000

// FallbackFamily is the face a run falls back to when none of its
// families is installed and no metric alias serves them, the face Impress
// draws such a family with in the pinned image.
//
// # Corpus evidence
//
//   - libreoffice/pptx: sd/bnc862510_7.pptx (Segoe UI) prints in Noto Sans.
//   - probe, odp: frames in NoSuchFont, Segoe UI and Tahoma print in Noto
//     Sans.
const FallbackFamily = "Noto Sans"

// defaultTab is the distance between the default tab stops of a
// PresentationML text, in points: one inch, what PowerPoint's masters state
// (ECMA-376 Part 1, 21.1.2.2.7 defTabSz). odfDefaultTab is an OpenDocument
// text's, half an inch, Impress's default.
//
// # Corpus evidence
//
//   - probe, odp: a frame of Liberation Sans 20 with three tabs and no tab stop
//     distance prints its digits 36 points apart.
const (
	defaultTab    = 72
	odfDefaultTab = 36
)

// minDefaultTab is the smallest interval of default tab stops laid out,
// in points. Anti-DoS guard, not spec-mandated: a line of tabs at a
// smaller interval takes thousands of stops.
const minDefaultTab = 1

// maxParagraphs caps the paragraphs of a text body laid out. Anti-DoS
// guard, not spec-mandated: a slide's text box shows a few dozen.
const maxParagraphs = 4096

// maxRuns caps the runs of a paragraph laid out. Anti-DoS guard, not
// spec-mandated: a paragraph holds a few dozen runs.
const maxRuns = 4096

// maxBodyText caps the characters of a text body laid out. Anti-DoS
// guard, not spec-mandated: a full slide of 10-point text holds about
// 5,000 characters.
const maxBodyText = 1 << 18

// fixedLineFactor is a line's height over its largest font size when
// the line's height does not follow the faces' metrics: Impress's
// font-independent line spacing, the size plus 20%
// (ImplCalculateFontIndependentLineSpacing), the baseline the size below
// the line's top.
const fixedLineFactor = 1.2

// scriptScale is the size of a superscript or a subscript, 58% of the
// text's (DFLT_ESC_PROP); superRise and subDrop how far a PresentationML
// one moves, 30% of the size up or 25% down, the shifts PowerPoint writes
// (ECMA-376 Part 1, 21.1.2.3.9 baseline) and Impress prints as stated.
// An OpenDocument one moves automatically instead (scriptShift).
const (
	scriptScale = 0.58
	superRise   = 0.30
	subDrop     = 0.25
)

// powerPointScriptScale is the size of a superscript or a subscript under
// PowerPoint's rules, two thirds of the text's.
//
// # Corpus evidence
//
//   - libreoffice/pptx: sd/n828390_3's "®" of baseline -25000 after 20
//     point text advances 6.75 points, Calibri's 0.506 em at 13.33
//     points.
//   - litho/pptx: text-character-format's "2" of E=mc² and H₂O at 16
//     points advance 5.37 points, Calibri's 0.507 em at 10.6 points.
const powerPointScriptScale = 2.0 / 3

// scriptScale returns the size of a superscript or a subscript over the
// text's, by the judging engine's rule: PowerPoint's two thirds, else
// Impress's [scriptScale].
func (b *builder) scriptScale() float64 {
	if powerPointLinesOutside(b.doc) {
		return powerPointScriptScale
	}
	return scriptScale
}

// maxRise caps a run's shift as a fraction of its size. Anti-DoS guard,
// not spec-mandated: PowerPoint and Impress offer shifts of up to 100% of
// the size, a run so shifted standing a line above or below its own.
const maxRise = 1

// scriptShift returns how far a superscript or a subscript of a text of
// size moves in faces of metrics m, as Impress moves an automatic one
// (SvxFont::SetNonAutoEscapement): the share of the face's height above
// its baseline, or below for a subscript, of the 42% the script's size
// gives up, in whole percents of the size.
//
// # Corpus evidence
//
//   - probe, odp: Liberation Sans 20 with text-position super 58% prints 6.8 points
//     up, sub 58% 1.4 points down, 33% 58% 6.6 points up.
func scriptShift(size float64, m text.Metrics, sub bool) float64 {
	h := m.Ascent + m.Descent
	if !numeric.Positive(h) {
		return 0
	}
	share := m.Ascent / h
	if sub {
		share = m.Descent / h
	}
	return math.Trunc(share*(1-scriptScale)*100) / 100 * size
}

// fit is the scaling a text body is laid out at to fit its box: the font
// scale and the spacing scale, 1 for none (ImpEditEngine's
// ScalingParameters).
type fit struct {
	font, spacing float64
}

// noFit lays text out at its own sizes.
var noFit = fit{1, 1}

// scaleLevels are the scalings Impress tries in turn on text that shrinks
// to fit, until the text fits (ImpEditEngine::ScaleContentToFitWindow,
// constScaleLevels).
var scaleLevels = [...]fit{
	{1, 0.9},
	{0.925, 0.9},
	{0.85, 0.9},
	{0.85, 0.8},
	{0.775, 0.8},
	{0.7, 0.8},
	{0.625, 0.8},
	{0.55, 0.8},
	{0.475, 0.8},
	{0.4, 0.8},
	{0.325, 0.8},
	{0.25, 0.8},
}

// textResult is a text body laid out in its shape.
type textResult struct {
	// box is the shape's box, grown to the text when the body asks.
	box typeset.Rect
	// block is the box of the laid-out lines, in slide coordinates before
	// the shape's turn: what the text's own 3-D scene turns about; the
	// zero Rect for vertical text, which turns about box.
	block typeset.Rect
	// frags, links and structure are the laid-out text, in slide
	// coordinates before the shape's turn.
	frags     []typeset.Fragment
	links     []typeset.Link
	structure []*typeset.StructElem
}

// laidBody is a text body laid out at the origin: its fragments, links
// and structure, and its height.
type laidBody struct {
	// res is the layout the body's fragments come from, which holds the
	// charge of their runs until the body is dropped ([laidBody.drop]) or
	// drawn.
	res       *layout.Result
	frags     []typeset.Fragment
	links     []typeset.Link
	structure []*typeset.StructElem
	height    float64
}

// insetRect returns r less the insets, indexed by css.Side, as the
// application of b's document places a text frame's text rectangle: a
// negative inset widens the rectangle; when the two insets of an axis
// overlap, the rectangle shrinks to nothing at the middle of its two
// edges. Impress stops an inset larger than the box at the box's
// opposite edge first (SdrTextObj::AdjustRectToTextDistance); PowerPoint
// takes every inset whole.
//
// # Corpus evidence
//
//   - libreoffice/pptx: sd-data/TextDistancesInsets3.pptx, printed by
//     PowerPoint: in 56.7-point boxes, top-anchored text with top and
//     bottom insets of 0 and 4, 0 and 3, 0 and 2.5 centimetres starts
//     28.35, 14.17 and 7.09 points above that of 0 and 2 (at the middle
//     of the two overlapping edges), of 4 and 0, 3 and 0 85.05 and 70.87
//     points below its box's top (the same middle, the top inset whole),
//     of 1.5 and 0 at its 42.52-point inset.
//   - poi/pptx: slideshow/with_japanese.pptx's box of no height at 36
//     points, insets of 72 points, anchored at the middle, centres its
//     29 paragraphs on 36 points: PowerPoint prints "Subject is here" to
//     "Row 2 column 2" from -3 to 188 points, the lines above off the
//     page.
//
// OpenDocument presentations keep Impress's rule, which its source
// states.
func (b *builder) insetRect(r typeset.Rect, in [4]float64) typeset.Rect {
	return insetRect(r, in, b.doc == nil || b.doc.Fallback == text.FallbackLibreOffice)
}

// insetRect is [builder.insetRect], an inset larger than the box stopping
// at its opposite edge when impress is set.
func insetRect(r typeset.Rect, in [4]float64, impress bool) typeset.Rect {
	side := func(v float64) float64 {
		if !numeric.Finite(v) {
			return 0
		}
		return min(max(v, -maxCoordinate), maxCoordinate)
	}
	axis := func(start, size, a, b float64) (float64, float64) {
		lo := start + a
		if impress {
			lo = start + min(a, size)
		}
		hi := start + size - b
		if hi < lo {
			mid := (lo + hi) / 2
			return mid, 0
		}
		return lo, hi - lo
	}
	x, w := axis(r.X, r.Width, side(in[css.Left]), side(in[css.Right]))
	y, h := axis(r.Y, r.Height, side(in[css.Top]), side(in[css.Bottom]))
	out := typeset.Rect{X: x, Y: y, Width: w, Height: h}
	if out.Width < 1 {
		out.X, out.Width = out.X+float64(out.Width/2)-0.5, 1
	}
	return out
}

// impressTurnsBlock reports whether the text area's horizontal anchor of
// body places its block of lines along the lines, as for horizontal text:
// under Impress's rules, text turned a quarter turn (LibreOffice's
// writing modes bt-lr and tb-rl90), which Impress lays out as horizontal
// text and turns.
//
// # Corpus evidence
//
//   - libreoffice/odp: sd/tdf149551_btlr.odp and sd/tdf149551_tbrl90.odp,
//     three short lines of textarea-horizontal-align center in a 5.5 by
//     5 cm pentagon, print their block of turned lines centred along the
//     lines, where it stood at the lines' start.
func impressTurnsBlock(doc *Document, body *TextBody) bool {
	return doc != nil && doc.Fallback == text.FallbackLibreOffice && (body.Vertical == css.SidewaysLR || body.Vertical == css.SidewaysRL)
}

// shapeText lays the text of body out in the text rectangle of the
// geometry g fitted to box.
//
// # Corpus evidence
//
//   - libreoffice/odp: sd/tdf99729-new.odp's bottom-anchored frame of 1 centimetre,
//     sd/tdf150966_hugeInset.odp's bottom-anchored shape whose insets meet
//     in the middle print their overflowing text from the rectangle's top;
//     sd/invalidAudio.odp's middle-anchored title overflows both ways.
//   - libreoffice/pptx:
//     sd-data/TextFittingComparisonWithMSO_TopBottomMiddleAlignment.pptx
//     overflows a bottom-anchored body upwards; oox/tdf151008_eaVertAnchor.pptx
//     overflows its unwrapped vertical lines past their end.
//   - libreoffice/odp: sd/style-overflow-behavior-clip.fodp, whose
//     overflow behaviour is clip, leaves its second line out.
func (b *builder) shapeText(body *TextBody, g *shape.Geometry, box typeset.Rect) *textResult {
	res := &textResult{box: box}
	b.stackedBelow = 0
	vertical := body.Vertical.Vertical()
	if body.Wrap && powerPointUnwrapsEmptyRect(b.doc) {
		r := shape.TextRect(g, box)
		along := r.Width
		if vertical {
			along = r.Height
		}
		if !(along > 0) {
			nb := *body
			nb.Wrap = false
			body = &nb
		}
	}
	inner := b.insetRect(shape.TextRect(g, box), body.Insets)
	if body.Vertical == css.VerticalLR && !body.Stacked {
		b.warn(warn.ContentUnsupported, warn.Approximated, "vertical text with lines from left to right is laid out as from right to left")
	}
	lw, lh := inner.Width, inner.Height
	if vertical {
		lw, lh = lh, lw
	}
	if body.Autofit == AutofitStretch && !vertical {
		return b.stretchText(body, inner, res)
	}
	f := b.fitBody(body, lw, lh)
	if g, ok := b.groupFit[body.ShrinkGroup]; ok && body.ShrinkGroup != 0 && body.Autofit == AutofitShrink {
		f = g
	}
	dx := 0.0
	centred := powerPointCentresBlock(b.doc, body)
	if body.HorizontalAnchor != HorizontalStart && (!vertical || centred || impressTurnsBlock(b.doc, body)) {
		// A block of lines anchored at the centre or the end is as wide as
		// its widest line, each line aligned in it, and sits at the
		// rectangle's centre or end (SdrTextObj::TakeTextRect,
		// SDRTEXTHORZADJUST_CENTER and _RIGHT).
		if nat := b.naturalWidth(body, f) + blockSlack; nat < lw {
			dx = lw - nat
			if body.HorizontalAnchor == HorizontalCenter {
				dx /= 2
			}
			lw = nat
		}
	}
	if !body.Wrap {
		// Unwrapped lines wider than the rectangle widen the text block to
		// the longest, which overflows the rectangle on the side its first
		// paragraph's alignment leaves free: right of a start-aligned text,
		// both sides of a centred one, left of an end-aligned one
		// (SdrObjCustomShape::TakeTextRect), and past the end of a vertical
		// text's lines alike.
		if nat := b.naturalWidth(body, f); nat > lw {
			share := overflowShare(body)
			if centred {
				share = 0.5
			}
			dx = (lw - nat) * share
			lw = nat
		}
	}
	lay := b.layoutBody(body, lw, lh, f)
	if lay == nil {
		return res
	}
	if centred && body.Wrap && dx == 0 {
		// The lines wrap at the rectangle; the block then narrows to the
		// widest of them and sits in the rectangle's middle.
		if w := b.widestWrapped(body, lay, lw, lh, f) + maxRightMargin(body) + blockSlack; w < lw {
			if narrow := b.layoutBody(body, w, lh, f); narrow != nil {
				dx = float64(lw-w) / 2
				lay.drop()
				lw, lay = w, narrow
			}
		}
	}
	h := lay.height
	if body.Autofit == AutofitGrow && h > lh && !vertical {
		// Impress grows a frame's height to its text from the anchor:
		// down from the top, up from the bottom, both ways from the
		// middle (SdrTextObj::AdjustTextFrameWidthAndHeight).
		grow := h - lh
		switch body.Anchor {
		case AnchorBottom:
			box.Y -= grow
		case AnchorMiddle:
			box.Y -= float64(grow / 2)
		case AnchorTop:
		}
		box.Height += grow
		res.box = box
		inner = b.insetRect(shape.TextRect(g, box), body.Insets)
		lh = inner.Height
	}
	dy := 0.0
	if body.Columns <= 1 {
		switch body.Anchor {
		case AnchorMiddle:
			dy = (lh - h) / 2
		case AnchorBottom:
			dy = lh - h
		case AnchorTop:
		}
		if body.Anchor == AnchorBottom && body.FontLineSpacing && !vertical {
			// OpenDocument text anchored at the bottom of a rectangle it
			// overflows starts at the rectangle's top instead.
			dy = max(dy, 0)
		}
	}
	if !vertical {
		res.block = typeset.Rect{X: inner.X + dx, Y: inner.Y + dy, Width: lw, Height: h}
	}
	var m typeset.Matrix
	switch body.Vertical {
	case css.HorizontalTB:
		m = translate(inner.X+dx, inner.Y+dy)
	case css.SidewaysLR:
		// Turned a quarter turn counter-clockwise: the lines read bottom
		// to top and stack left to right (21.1.10.83 vert270).
		m = typeset.Matrix{A: 0, B: -1, C: 1, D: 0, E: inner.X + dy, F: inner.Y + inner.Height - dx}
	case css.VerticalLR:
		if body.Stacked {
			// Reflected across the diagonal: the lines read top to bottom
			// and stack left to right (wordArtVert), each run reflected
			// back ([reflectRuns]).
			m = typeset.Matrix{A: 0, B: 1, C: 1, D: 0, E: inner.X + dy, F: inner.Y + dx}
			b.reflectRuns(lay.frags)
			break
		}
		m = typeset.Matrix{A: 0, B: 1, C: -1, D: 0, E: inner.X + inner.Width - dy, F: inner.Y + dx}
	case css.VerticalRL, css.SidewaysRL:
		// Turned a quarter turn clockwise: the lines read top to bottom
		// and stack right to left (vert, eaVert).
		m = typeset.Matrix{A: 0, B: 1, C: -1, D: 0, E: inner.X + inner.Width - dy, F: inner.Y + dx}
	default:
		m = translate(inner.X+dx, inner.Y+dy)
	}
	if body.Rotation != 0 {
		m = then(m, skewedAboutCentre(shape.TextRect(g, box), body.Rotation, 0, false, false))
	}
	frags := lay.frags
	if body.Warp != nil {
		if warped, ok := b.warpText(body, res.box, m, lw, frags); ok {
			// The warped text draws outlines in place of its runs.
			lay.drop()
			res.frags = warped
			res.structure = lay.structure
			return res
		}
	}
	if body.Clip && (!vertical || body.Stacked) {
		// A clipped body draws no line whose baseline falls outside its
		// rectangle and cuts the others at it, as Impress prints a text
		// whose overflow behaviour is clip. PowerPoint draws the columns
		// of stacked text that fit whole.
		bottom := lh - dy
		if body.Stacked {
			bottom -= b.stackedBelow
		}
		frags = keepLines(frags, typeset.Identity, -dy, bottom)
		lay.res.Retain(frags)
		r := shape.TextRect(g, box)
		res.frags = []typeset.Fragment{&typeset.Group{
			Transform: typeset.Identity, Opacity: 1,
			Clip:    &typeset.Path{Ops: rectOps(r), Fill: &typeset.Fill{}},
			Content: group(m, frags),
		}}
	} else {
		res.frags = group(m, frags)
	}
	for _, l := range lay.links {
		if !b.resolveJump(&l) {
			continue
		}
		l.Rect = transformRect(m, l.Rect)
		res.links = append(res.links, l)
	}
	res.structure = lay.structure
	return res
}

// warpText returns the laid-out text frags of body, mapped by m, warped
// to the shape body.Warp fitted to the shape's box, and true; false when
// the warp draws nothing, the caller drawing the text unwarped. Vertical
// text is not warped, with a warning. The links of the text keep their
// unwarped places.
func (b *builder) warpText(body *TextBody, box typeset.Rect, m typeset.Matrix, block float64, frags []typeset.Fragment) ([]typeset.Fragment, bool) {
	lanes := shape.WarpLanes(body.Warp, box)
	if lanes == nil {
		if body.Warp.Custom != nil || body.Warp.Preset != "textNoShape" {
			b.warn(warn.ContentUnsupported, warn.Approximated, "warped text of an unknown shape is drawn unwarped")
		}
		return nil, false
	}
	if body.Vertical.Vertical() {
		b.warn(warn.ContentUnsupported, warn.Approximated, "warped vertical text is drawn unwarped")
		return nil, false
	}
	out, notes, err := officefx.WarpText(b.ctx, frags, m, &officefx.Warp{Lanes: lanes, Fit: body.WarpFit, Block: block, LinesOutside: powerPointLinesOutside(b.doc)}, &b.outlines)
	if err != nil {
		return nil, false
	}
	if notes.Capped {
		b.warn(warn.LimitReached, warn.Approximated, fmt.Sprintf("warped text of more than %d glyphs is drawn unwarped", officefx.MaxWarpGlyphs))
	}
	if notes.Effects {
		b.warn(warn.ContentUnsupported, warn.Omitted, "the effects of warped text are not drawn")
	}
	// The warped outlines hold path operations a document can multiply
	// by its glyphs; the page holds them until it is handed over.
	cost := typeset.ContentCost(out)
	if err := b.mem.Charge(cost, "warped text"); err != nil {
		// The refusal stops the conversion, which reports it.
		return nil, true
	}
	b.warped += cost
	if body.WarpFill != nil || body.WarpLine != nil {
		out = b.paintWarped(body, box, out, 0)
	}
	return out, true
}

// paintWarped returns the warped text frags with each glyph outline
// filled by body.WarpFill, fitted to the shape's box, and stroked by
// body.WarpLine; glyphs set on a path as text keep their colour.
func (b *builder) paintWarped(body *TextBody, box typeset.Rect, frags []typeset.Fragment, depth int) []typeset.Fragment {
	out := make([]typeset.Fragment, 0, len(frags))
	for _, f := range frags {
		switch v := f.(type) {
		case *typeset.Path:
			if v.Fill == nil || depth > maxGroupDepth {
				out = append(out, v)
				continue
			}
			if body.WarpFill != nil {
				fill := b.fill(body.WarpFill, box, rectOps(box), shape.FillNorm)
				out = append(out, &typeset.Group{Transform: typeset.Identity, Opacity: 1, Clip: &typeset.Path{Ops: v.Ops, Fill: &typeset.Fill{Rule: v.Fill.Rule}}, Content: fill})
			} else {
				out = append(out, v)
			}
			out = append(out, b.stroke(body.WarpLine, v.Ops)...)
		case *typeset.Group:
			if v.Transform != typeset.Identity {
				out = append(out, v)
				continue
			}
			g := *v
			g.Content = b.paintWarped(body, box, v.Content, depth+1)
			out = append(out, &g)
		default:
			out = append(out, f)
		}
	}
	return out
}

// jumpPrefix starts the target a run's jump to a slide carries through
// the layout, the slide's show position after it; the NUL keeps it apart
// from any hyperlink a file gives.
const jumpPrefix = "\x00slide:"

// resolveJump turns the link l of a run's jump into a link to the page of
// the slide it names, and reports whether l is still a link: false for a
// jump to a slide that does not print.
func (b *builder) resolveJump(l *typeset.Link) bool {
	n, ok := strings.CutPrefix(l.URI, jumpPrefix)
	if !ok {
		return true
	}
	i, err := intconv.Atoi(n)
	if err != nil || i < 1 || i > len(b.doc.Slides) {
		return false
	}
	d := b.dest(b.doc.Slides[i-1])
	if d == nil {
		return false
	}
	l.URI, l.Dest = "", d
	return true
}

// blockSlack widens a block of lines as wide as its widest line, in
// points, so that rounding never wraps that line.
const blockSlack = 0.01

// powerPointCentresBlock reports whether the block of lines of body sits
// in the middle of its text rectangle as PowerPoint places a body anchored
// at the centre (ECMA-376 Part 1, 21.1.2.1.1 bodyPr anchorCtr): the block
// as wide as its widest line, once wrapped at the rectangle, each line
// aligned in it; an unwrapped block wider than the rectangle overflows
// both of its sides; vertical text alike, along its lines. Impress
// centres only a horizontal block narrower than its rectangle, and
// overflows an unwrapped one on the side its alignment leaves free.
// Right-to-left text keeps Impress's placement: no page shows it.
//
// # Corpus evidence
//
//   - probe, pptx: 70-point boxes of Calibri 18 with no insets, wrapped,
//     anchorCtr: lines aligned left start where the widest wrapped line,
//     centred, starts (41.8 for 40 + (70 - 66.5) / 2); lines aligned right
//     end where it ends (368.7 for 368.2); centred lines stay centred; a
//     vert270 line of 116 points in a 150-point box is centred along it.
//   - libreoffice/pptx: oox/tdf151008_eaVertAnchor.pptx's unwrapped eaVert
//     lines of 97 points in 56.7-point squares anchored at the centre
//     overflow both ends equally (207.2 to 303.9 over 226.8 to 283.5).
//   - libreoffice/pptx: oox/tdf149551_TextRot.pptx prints its wrapped,
//     left-aligned Courier New lines centred on the wider one.
func powerPointCentresBlock(doc *Document, body *TextBody) bool {
	if doc == nil || doc.Fallback == text.FallbackLibreOffice {
		return false
	}
	if body.HorizontalAnchor != HorizontalCenter || body.RightToLeft {
		return false
	}
	for i := range body.Paragraphs {
		if body.Paragraphs[i].RightToLeft {
			return false
		}
	}
	return true
}

// maxRightMargin returns the largest right margin of body's paragraphs,
// at least 0.
func maxRightMargin(body *TextBody) float64 {
	m := 0.0
	for i := range body.Paragraphs {
		if v := body.Paragraphs[i].MarginRight; numeric.Finite(v) {
			m = max(m, v)
		}
	}
	return m
}

// widestWrapped returns the right edge of the widest line of body wrapped
// at lw, as if every line started at the left: lay itself when every
// paragraph is aligned at the start, else body laid out again with its
// paragraphs aligned left.
func (b *builder) widestWrapped(body *TextBody, lay *laidBody, lw, lh float64, f fit) float64 {
	left := true
	for i := range body.Paragraphs {
		if a := body.Paragraphs[i].Align; a != css.AlignAuto && a != css.AlignStart && a != css.AlignLeft {
			left = false
			break
		}
	}
	if left {
		return b.widestLine(lay.frags)
	}
	nb := *body
	nb.Paragraphs = make([]Paragraph, len(body.Paragraphs))
	copy(nb.Paragraphs, body.Paragraphs)
	for i := range nb.Paragraphs {
		nb.Paragraphs[i].Align = css.AlignLeft
	}
	l := b.layoutBody(&nb, lw, lh, f)
	if l == nil {
		return lw
	}
	defer l.drop()
	return b.widestLine(l.frags)
}

// widestLine returns the right edge of the furthest glyph of frags, a text
// body laid out at the origin, white space left out: the width of its
// widest line when every line starts at the left.
func (b *builder) widestLine(frags []typeset.Fragment) float64 {
	right := 0.0
	var walk func([]typeset.Fragment, typeset.Matrix, int)
	walk = func(frags []typeset.Fragment, m typeset.Matrix, depth int) {
		if depth > maxGroupDepth {
			return
		}
		for _, f := range frags {
			switch v := f.(type) {
			case *typeset.Text:
				hs := 1.0
				if v.HScale > 0 {
					hs = v.HScale
				}
				for i, g := range v.Glyphs {
					if strings.TrimSpace(v.GlyphText(i)) == "" {
						continue
					}
					x := v.Origin.X + float64(g.X*hs) + b.outlines.Advance(v, i)
					right = max(right, float64(m.A*x)+m.E)
				}
			case *typeset.Group:
				gm := v.Transform
				if gm == (typeset.Matrix{}) {
					gm = typeset.Identity
				}
				walk(v.Content, then(gm, m), depth+1)
			}
		}
	}
	walk(frags, typeset.Identity, 0)
	return right
}

// stretchText lays the body out unwrapped and scales it to fill the
// rectangle inner, its font size to the height and its glyphs' width to
// the width, as Impress draws a frame whose text fits its size
// (SdrTextObj::impDecomposeStretchTextPrimitive; ODF 1.3 Part 3, 20.130
// draw:fit-to-size true or all).
//
// # Corpus evidence
//
//   - libreoffice/odp: sd-data/fit-to-size.fodp's frames 2 (true) and 3 (all), 357 by
//     144 and 357 by 127 points, print "foo" 8 times its width and 2 and
//     1.78 times its height, the two lines filling the frame.
func (b *builder) stretchText(body *TextBody, inner typeset.Rect, res *textResult) *textResult {
	nb := *body
	nb.Wrap, nb.Autofit = false, AutofitNone
	w := b.naturalWidth(&nb, noFit) + blockSlack
	lay := b.layoutBody(&nb, w, inner.Height, noFit)
	if lay == nil || w <= blockSlack || !numeric.Positive(lay.height) {
		lay.drop()
		return res
	}
	sx, sy := inner.Width/w, inner.Height/lay.height
	m := typeset.Matrix{A: sx, D: sy, E: inner.X, F: inner.Y}
	res.frags = group(m, lay.frags)
	for _, l := range lay.links {
		if !b.resolveJump(&l) {
			continue
		}
		l.Rect = transformRect(m, l.Rect)
		res.links = append(res.links, l)
	}
	res.structure = lay.structure
	return res
}

// keepLines returns the fragments of frags, mapped by m, less the text
// runs whose baseline lies above top or below bottom.
func keepLines(frags []typeset.Fragment, m typeset.Matrix, top, bottom float64) []typeset.Fragment {
	out := make([]typeset.Fragment, 0, len(frags))
	for _, f := range frags {
		switch v := f.(type) {
		case *typeset.Text:
			_, y := apply(m, v.Origin.X, v.Origin.Y)
			if y < top-0.01 || y > bottom+0.01 {
				continue
			}
		case *typeset.Group:
			t := v.Transform
			if t == (typeset.Matrix{}) {
				t = typeset.Identity
			}
			g := *v
			g.Content = keepLines(v.Content, then(t, m), top, bottom)
			out = append(out, &g)
			continue
		}
		out = append(out, f)
	}
	return out
}

// naturalWidth returns the width of the body's longest line laid out
// without wrapping at the scaling f, its paragraph's margins included.
func (b *builder) naturalWidth(body *TextBody, f fit) float64 {
	return b.contentWidth(body, f, false)
}

// contentWidth returns the body's widest paragraph at the scaling f, its
// margins included: laid out without wrapping, or, when words is set, as
// wide as its widest word (a paragraph's min-content width).
func (b *builder) contentWidth(body *TextBody, f fit, words bool) float64 {
	best := 0.0
	for i := range body.Paragraphs {
		if i >= maxParagraphs {
			break
		}
		p := &body.Paragraphs[i]
		var runs []text.ParagraphRun
		for k := range p.Runs {
			if k >= maxRuns {
				break
			}
			r := &p.Runs[k]
			ts := b.textStyle(&r.Style, f.font)
			if r.Break {
				runs = append(runs, text.ParagraphRun{Text: "\n", Style: ts})
				continue
			}
			if s := b.fieldText(r); s != "" {
				runs = append(runs, text.ParagraphRun{Text: s, Style: ts})
			}
		}
		if len(runs) == 0 {
			continue
		}
		sp, _, err := b.fonts.Shape(b.ctx, runs, text.ParagraphOptions{})
		if err != nil {
			continue
		}
		ml := max(p.MarginLeft, 0) + max(p.Indent, 0) + max(p.MarginRight, 0)
		content := sp.MaxContent()
		if words {
			content = sp.MinContent()
		}
		// Only the width is kept: the paragraph's items give their charge
		// back.
		sp.Release()
		if w := content + ml; w > best && !math.IsInf(w, 0) {
			best = w
		}
	}
	return min(best, office.MaxPageSide)
}

// overflowShare returns the share of the overflow of a body's unwrapped
// text wider than its rectangle that falls left of it: by its first
// paragraph's alignment, none when it starts at the left, half when it is
// centred, all when it ends at the right.
func overflowShare(body *TextBody) float64 {
	if len(body.Paragraphs) == 0 {
		return 0
	}
	p := &body.Paragraphs[0]
	rtl := p.RightToLeft || body.RightToLeft
	switch p.Align {
	case css.AlignCenter:
		return 0.5
	case css.AlignRight:
		return 1
	case css.AlignEnd:
		if !rtl {
			return 1
		}
	case css.AlignStart, css.AlignAuto, css.AlignJustify, css.AlignJustifyAll:
		if rtl {
			return 1
		}
	case css.AlignLeft:
	}
	return 0
}

// fitBody returns the scaling the body is laid out at in a box w by h: a
// body that shrinks to fit takes the first of Impress's scale levels at
// which its text fits, else the last one, and none when it fits as it is
// (ImpEditEngine::ScaleContentToFitWindow). The scale a file saved is not
// read: Impress computes the fit again whatever the file says. A body
// with SavedFit takes the scale its file saved instead, as PowerPoint
// prints it (ECMA-376 Part 1, 21.1.2.1.3 normAutofit fontScale and
// lnSpcReduction, 100% and 0% by default), whether the text fits or not.
//
// # Corpus evidence
//
//   - libreoffice/pptx: sd/font-scale.pptx saves a font scale of 85% with 20% less
//     spacing and prints at the fourth level whatever it saves (100%, 50% or
//     none measured): its three empty closing paragraphs would push the
//     fit to 70%.
//   - litho/pptx: size-banner's title and subtitle, whose shrinking bodies
//     save no scale, print in PowerPoint's reference at their full size,
//     overflowing the inch-tall slide; text-autofit's bodies
//     print at the scale each saves.
func (b *builder) fitBody(body *TextBody, w, h float64) fit {
	if body.Autofit != AutofitShrink {
		return noFit
	}
	if body.SavedFit {
		return savedFit(body)
	}
	cols := max(body.Columns, 1)
	colW := w
	if cols > 1 {
		colW = (w - float64(float64(cols-1)*max(body.ColumnGap, 0))) / float64(cols)
		colW = max(colW, 1)
	}
	room := float64(h * float64(cols))
	// The empty paragraphs that end the body take no room in the fit, the
	// first paragraph excepted (ImpEditEngine::FormatParagraphs and
	// isInEmptyClusterAtTheEnd).
	paras := body.Paragraphs
	for len(paras) > 1 && emptyParagraph(&paras[len(paras)-1]) {
		paras = paras[:len(paras)-1]
	}
	fits := func(f fit) bool {
		lay := b.layoutBody(&TextBody{
			Paragraphs: paras, Wrap: body.Wrap, RightToLeft: body.RightToLeft, ColumnsRightToLeft: body.ColumnsRightToLeft,
			FontLineSpacing: body.FontLineSpacing, MaxParagraphSpacing: body.MaxParagraphSpacing,
		}, colW, h, f)
		defer lay.drop()
		return lay == nil || lay.height <= room+1e-6
	}
	if fits(noFit) {
		return noFit
	}
	for _, f := range scaleLevels {
		if fits(f) {
			return f
		}
	}
	return scaleLevels[len(scaleLevels)-1]
}

// savedFit returns the scaling a body's file saved, each part in (0, 1],
// none for a part it saved none of or out of range.
func savedFit(body *TextBody) fit {
	f := noFit
	if k := body.FontScale; k > 0 && k <= 1 {
		f.font = k
	}
	if r := body.SpacingReduction; r > 0 && r < 1 {
		f.spacing = 1 - r
	}
	return f
}

// emptyParagraph reports whether p holds no character at all, a line
// break being one.
func emptyParagraph(p *Paragraph) bool {
	for i := range p.Runs {
		if r := &p.Runs[i]; r.Break || r.Text != "" || r.Field != FieldNone {
			return false
		}
	}
	return true
}

// roundPt rounds a font size to a whole point, as Impress rounds the
// sizes of scaled text (ImpEditEngine::SeekCursor, roundToNearestPt).
func roundPt(v float64) float64 {
	return math.Max(1, math.Round(v))
}

// scaledSize returns the size s at the font scale k: s rounded to a
// point, scaled, and rounded again when k is not 1.
func scaledSize(s, k float64) float64 {
	if !numeric.Positive(s) {
		s = defaultFontSize
	}
	s = min(s, maxFontSize)
	if k == 1 {
		return s
	}
	return min(roundPt(roundPt(s)*k), maxFontSize)
}

// layoutBody lays the body out at the origin in a box w wide and h tall
// at the scaling f, nil when the layout fails.
func (b *builder) layoutBody(body *TextBody, w, h float64, f fit) *laidBody {
	paras := body.Paragraphs
	if len(paras) > maxParagraphs {
		b.warn(warn.LimitReached, warn.Omitted, fmt.Sprintf("a text body has more than %d paragraphs; the rest are left out", maxParagraphs))
		paras = paras[:maxParagraphs]
	}
	root := css.Initial()
	root.Display = css.Block
	root.Width = css.Pts(w)
	root.FontFamilies = []string{FallbackFamily}
	root.FontSize = defaultFontSize
	if body.RightToLeft || body.ColumnsRightToLeft {
		root.Direction = css.RTL
	}
	if body.Columns > 1 {
		root.Columns = css.Columns{Count: min(body.Columns, maxColumns), Width: css.Dimension{Kind: css.Auto}, Fill: css.FillAuto, Height: css.Dimension{Kind: css.Auto}}
		root.ColumnGap = css.Pts(max(body.ColumnGap, 0))
		root.Height = css.Pts(h)
	}
	// OpenDocument text, spaced by its faces, moves its scripts
	// automatically.
	b.autoScript = body.FontLineSpacing
	b.warpedBody = body.Warp != nil
	b.recode = map[string]recoded{}
	tree := &layout.Node{Kind: layout.Element, Style: root, ID: "slides-body"}
	nums := numbers(paras)
	budget := maxBodyText
	for i := range paras {
		tree.Children = append(tree.Children, b.paragraph(&paras[i], i, len(paras), body, f, nums[i], &budget))
	}
	res, err := layout.Layout(b.ctx, tree, b.fonts, layout.Options{
		Page:     layout.PageBox{Width: min(max(w, 1), office.MaxPageSide), Height: office.MaxPageSide},
		Lang:     b.lang,
		Fallback: b.doc.Fallback,
		MaxPages: 2,
		Logger:   b.opts.Logger,
		// A slide's run effects count against its effect pixels with its
		// shapes' ([effect.MaxPagePixels]).
		EffectPixels: &b.effectPixels,
	})
	if err != nil {
		if !errors.Is(err, b.ctx.Err()) {
			b.warn(warn.TextNotLaidOut, warn.Omitted, "a text body could not be laid out: "+err.Error())
		}
		return nil
	}
	b.warnings = append(b.warnings, res.Warnings...)
	// The body is the first page: a second holds what overflows it.
	res.Keep(1)
	out := &laidBody{res: res}
	if len(res.Pages) > 0 {
		out.frags = unclipped(res.Pages[0].Content, min(max(w, 1), office.MaxPageSide))
		out.links = res.Pages[0].Links
		if len(b.recode) > 0 {
			out.frags = b.recodeLabels(out.frags, b.recode)
		}
	}
	if res.Structure != nil {
		out.structure = res.Structure.Kids
	}
	if e, ok := res.Extents["slides-body"]; ok {
		out.height = e.Height
	}
	return out
}

// drop gives back what the runs of l are charged, for a body laid out to
// be measured or replaced; nil drops nothing.
func (l *laidBody) drop() {
	if l != nil {
		l.res.Release()
	}
}

// unclipped returns frags, the content of a text body's one page laid out
// w wide, with the clip of the page area the layout cuts each run of the
// flow at opened above and below: a text body is no page, and what its
// lines draw past their tops, a bullet larger than its text or glyphs
// taller than a line that spacing narrows, prints, as PowerPoint prints
// it. The clip keeps the page's sides. The groups are copied, frags left
// unchanged.
//
// # Corpus evidence
//
//   - libreoffice/pptx: sd/tdf126234.pptx's bullet of 400% of 18 points
//     prints whole above its line's top.
func unclipped(frags []typeset.Fragment, w float64) []typeset.Fragment {
	out := make([]typeset.Fragment, len(frags))
	open := &typeset.Path{Ops: rectOps(typeset.Rect{X: 0, Y: -office.MaxPageSide, Width: w, Height: 3 * office.MaxPageSide}), Fill: &typeset.Fill{}}
	for i, f := range frags {
		if g, ok := f.(*typeset.Group); ok && g.Clip != nil {
			c := *g
			c.Clip = open
			f = &c
		}
		out[i] = f
	}
	return out
}

// maxColumns caps a text body's columns. Anti-DoS guard, not
// spec-mandated: DrawingML stops at 16 (21.1.2.1.1 numCol).
const maxColumns = 16

// numbers returns the number of each numbered paragraph of paras, 0 for
// the others: paragraphs count per level, from the StartAt of the first
// of a run of paragraphs of one level and format, a paragraph of a
// shallower level restarting the deeper ones, one of the level without
// the format restarting its own (Outliner::ImplCalcBulletText). A
// paragraph whose StartAt is not 0 and differs from the one its level's
// count began at restarts the count there, as a new start value starts a
// new numbering; the same start again continues it, as the paragraphs of
// one list all state it.
func numbers(paras []Paragraph) []int {
	out := make([]int, len(paras))
	type level struct {
		format string
		n      int
		// start is the StartAt the level's count began from.
		start int
	}
	var levels []level
	for i := range paras {
		p := &paras[i]
		lv := min(max(p.Level, 0), maxLevel)
		if len(levels) > lv+1 {
			levels = levels[:lv+1]
		}
		for len(levels) <= lv {
			levels = append(levels, level{})
		}
		if p.Bullet == nil || p.Bullet.Kind != BulletNumber || len(p.Runs) == 0 {
			if len(p.Runs) > 0 {
				levels[lv] = level{}
			}
			continue
		}
		at := p.Bullet.StartAt
		if l := &levels[lv]; l.format == p.Bullet.Format && l.n > 0 && (at <= 0 || at == l.start) {
			l.n = min(l.n+1, maxNumber)
		} else {
			start := at
			if start <= 0 {
				start = 1
			}
			levels[lv] = level{format: p.Bullet.Format, n: min(start, maxNumber), start: at}
		}
		out[i] = levels[lv].n
	}
	return out
}

// maxLevel caps a paragraph's list level. Anti-DoS guard, not
// spec-mandated: DrawingML has nine levels (21.1.2.2.7 lvl).
const maxLevel = 8

// maxNumber caps a list number. Anti-DoS guard, not spec-mandated:
// DrawingML stops at 32,767 (21.1.2.4.1 buAutoNum startAt).
const maxNumber = 32767

// impressSizesClosingBreak reports whether the empty line a closing line
// break leaves is as tall as the break's own run makes it, under
// Impress's rules, which give the empty line the attributes of the break
// before it; PowerPoint's size it by the paragraph's end mark.
//
// # Corpus evidence
//
//   - libreoffice/odp: sd/tdf169524.odp's first paragraph, 24 points, ends
//     in a break in a 14-point span: its empty line is 15.64 points tall,
//     a 14-point line.
//   - probe, odp: outline-levels.odp's fifth slide: a 24-point line closed
//     by a break in a 12-point span leaves a 12-point empty line whether an
//     empty 12-point span follows or not; a break in the 24-point run
//     followed by an empty 12-point span leaves a 24-point one.
func (b *builder) impressSizesClosingBreak() bool {
	return b.doc != nil && b.doc.Fallback == text.FallbackLibreOffice
}

// impressScalesAscent reports whether a single-spaced line whose spacing
// a fit scales below 1 takes Impress's ascent, four fifths of its scaled
// height at most, as the proportional spacing under 100% takes it
// (ImpEditEngine::CreateLines, SvxInterLineSpaceRule::Prop): under
// Impress's rules. PowerPoint's keeps the glyphs' ascent within the
// scaled line.
//
// # Corpus evidence
//
//   - probe, odp: fit-levels.odp, 6 to 30 lines of 24-point Liberation
//     Sans 0.3 cm apart in a 20 by 8 cm shrinking frame, title, outline
//     and text box alike: at the scalings 100/90, 85/90, 85/80, 70/80 and
//     25/80 the first baseline stands 19.30, 16.08, 14.30, 12.15 and 4.29
//     points below the frame's top, 0.8 times the scaled line height in
//     each, where the glyphs' ascent would set it 2.4 to 3 points lower.
func (b *builder) impressScalesAscent() bool {
	return b.doc != nil && b.doc.Fallback == text.FallbackLibreOffice
}

// powerPointSubtractsReduction reports whether the spacing reduction a
// shrinking body saved (ECMA-376 Part 1, 21.1.2.1.3 normAutofit
// lnSpcReduction) is taken off a paragraph's proportional line spacing
// and leaves its exact spacing whole: under PowerPoint's rules, where 90%
// less 20% spaces lines at 70% and an exact 20 points stays 20 points.
// Impress scales either by the reduction's share.
//
// # Corpus evidence
//
//   - libreoffice/pptx: sd/3columns.pptx's subtitle, 90% spacing under
//     fontScale 62.5% and lnSpcReduction 20%, sets its 15.13-point lines
//     12.64 points apart, 0.70 of 1.2 sizes (litho at 0.72: 12.96).
//   - poi/pptx: slideshow/pptx2svg.pptx's body, lnSpcReduction 10%, sets
//     its lines of an exact 20 and 30 points 19.46 to 20.19 and 29.53 to
//     30.29 apart on PowerPoint's 0.72-point grid (litho at 0.9: 18 and
//     27).
func powerPointSubtractsReduction(doc *Document) bool {
	return doc != nil && doc.Fallback != text.FallbackLibreOffice
}

// powerPointKeepsParagraphSpace reports whether the space before and
// after the paragraphs of body stays whole under the spacing reduction its
// file saved, which reduces line spacing alone (ECMA-376 Part 1, 21.1.2.1.3
// normAutofit lnSpcReduction): under PowerPoint's rules. Impress scales
// paragraph spacing by the reduction's share too, as does the fit of a
// body that saved none.
//
// # Corpus evidence
//
//   - probe, pptx: PowerPoint for the web sets three one-line paragraphs
//     of 12 points before each, under lnSpcReduction 20%, a reduced line
//     plus the whole 12 points apart: Calibri 12 at 100% 23.79 and 23.09
//     (11.52 + 12), at 50% 15.87 and 16.58, exact 20 points 31.73 and
//     32.45, exact 30 points 42.53 and 41.83; Calibri 18, 36 and Arial 18
//     alike, 24 slides.
//   - litho/pptx: text-autofit's body under a 20% reduction keeps the 10
//     points before each paragraph, 22.62 points between its baselines.
func powerPointKeepsParagraphSpace(doc *Document, body *TextBody) bool {
	return body.SavedFit && doc != nil && doc.Fallback != text.FallbackLibreOffice
}

// powerPointSingleAscent reports whether a single spaced line of a body
// whose lines are 1.2 times their size has its baseline where PowerPoint
// puts it: the line split in the proportion of its face's ascent to its
// descent, on [officeGrid] below the line's top. Impress puts it the size
// below the top.
//
// # Corpus evidence
//
//   - litho/pptx, libreoffice/pptx, openxmlsdk/pptx, poi/pptx: the first
//     baselines of 1,371 single spaced boxes in Calibri, Calibri Light,
//     Arial and Times New Roman, a rectangle each, its first paragraph
//     one size: the print's text positions are its slide positions times
//     1.00157 (960-point decks) or 1.0013 (720-point decks) from the page
//     top; with that taken out, 1,349 baselines stand round(1.2 x size x
//     A / (A + D)) hundredths of an inch below the box's top inset, the
//     block's offset in the box added under a middle or bottom anchor, A
//     and D the win ascent and descent of the face the reference embeds
//     (Calibri 1950 and 550, Arial 1854 and 434, Times New Roman 1825 and
//     443 of 2048, which Carlito and Liberation record as their hhea
//     ascent and descent): 0.936 em for Calibri, 0.972 for Arial, 0.966
//     for Times. Twenty Calibri sizes from 8 to 96 points each land on a
//     whole step within 0.01 point. Of the 22 others, 20 stand one step
//     lower: East Asian text drawn in a CJK face, a font alignment
//     (fontAlgn) and a family list naming a symbol or fallback face; one
//     bold Calibri line (chart2/tdf48041) is a step lower unexplained, one
//     distributed anchor 0.29 point.
func powerPointSingleAscent(doc *Document) bool {
	return doc != nil && doc.Fallback != text.FallbackLibreOffice
}

// powerPointAlignsFontAscent reports whether a single spaced line of the
// paragraph p, whose font alignment is top, centre or bottom (ECMA-376
// Part 1, 21.1.2.2.7 pPr fontAlgn), has its baseline where PowerPoint
// puts it: the face's ascent below the line's top where that lies below
// the split line's baseline ([powerPointSingleAscent]), on [officeGrid].
// A line aligned on its baselines splits as powerPointSingleAscent says.
// Impress reads no font alignment.
//
// # Corpus evidence
//
//   - openxmlsdk/pptx: the single spaced Calibri 18 boxes of
//     fontAlgnT_mainLvl1ppr, fontAlgnCtr_mainLvl1ppr,
//     fontAlgnB_mainLvl1ppr and main_ppr_fontalgn_t, top, centre, bottom
//     and top, print their first baseline 24 hundredths of an inch below
//     the top inset, the win ascent 0.952 em (23.8 steps), where the boxes
//     of the same decks aligned on their baselines print it at 23 steps,
//     the split line (23.4).
//   - libreoffice/pptx: the centred Arial 8 table cells of sd/n80340.pptx
//     and sd/n90223.pptx print where the split line puts them (10.8
//     steps), above Arial's ascent (0.905 em, 10.1 steps).
//   - litho/pptx: text-alignment's lines of 12 and 28 point runs print
//     the 28 point run 36 steps down aligned on baselines and 36.3 to 37.3
//     steps down aligned at the bottom, centre and top (the face's ascent
//     37); the 12 point runs move within the line by an alignment of their
//     own, which litho does not draw.
func powerPointAlignsFontAscent(doc *Document, p *Paragraph) bool {
	if doc == nil || doc.Fallback == text.FallbackLibreOffice {
		return false
	}
	switch p.FontAlign {
	case FontAlignTop, FontAlignCenter, FontAlignBottom:
		return true
	case FontAlignAuto, FontAlignBase:
	}
	return false
}

// powerPointShrinksFromAbove reports whether a line of a body whose lines
// are 1.2 times their size, spaced under 100% by a percentage or by a
// saved spacing reduction, has its baseline where PowerPoint puts it
// ([builder.powerPointShrunkAscent]). Impress puts it at four fifths of
// the line, the size at most.
//
// # Corpus evidence
//
//   - litho/pptx, libreoffice/pptx, openxmlsdk/pptx, poi/pptx: the first
//     baselines of 195 boxes spaced under 100% in Calibri, Calibri Light
//     and Arial (90% and 93% bodies and titles, 80% and 70% under
//     lnSpcReduction, one at 50%), a rectangle each, with the print's
//     scale taken out
//     ([powerPointSingleAscent]): 190 stand round(max(L' - d, L' x T))
//     hundredths of an inch below the box's top inset, L' the shrunk line,
//     d the descent of the single line (Calibri 0.264 em, Arial 0.228)
//     and T the face's typographic ascender over its ascender plus
//     descender (Calibri 0.75, Arial 0.776). Calibri 28 at 90% sits 32
//     steps down (31.73 and 31.5); Calibri 18 at 80% 18 steps (17.4 and
//     18), Arial bold 24 at 93% 30 (29.61 and 28.86), Calibri 12 at 50% 8
//     (5.6 and 7.5). The five others are three boxes of a deck printed to
//     another paper and two under a 25% font scale whose block litho lays
//     out 0.2 to 0.4 point otherwise. With the shares of
//     [officeface.LineShares], Cambria 6 of 6, Corbel 4 of 4, Helvetica 6 of 6
//     and Aptos 2 of 2 fall on PowerPoint's too; one Tw Cen MT box stands
//     2.2 steps off.
func powerPointShrinksFromAbove(doc *Document) bool {
	return doc != nil && doc.Fallback != text.FallbackLibreOffice
}

// powerPointShrunkAscent returns where PowerPoint puts the baseline of a
// line of the style ts, n tall single spaced, shrunk to height: the line
// gives up its room above the glyphs and keeps the single line's descent,
// the baseline rising no higher than the face's typographic share of the
// line, on [officeGrid].
func (b *builder) powerPointShrunkAscent(ts text.Style, n, height float64) float64 {
	s := b.lineShares(ts)
	descent := float64(n * (1 - s.line))
	return officeGrid(max(height-descent, float64(height*s.typo)))
}

// spacedAscent is the share of a spaced line PowerPoint puts above its
// baseline ([powerPointSpacedAscent]).
const spacedAscent = 0.75

// powerPointSpacedAscent reports whether a line of a body whose lines are
// 1.2 times their size, spaced over 100% by a percentage or by an exact
// height (ECMA-376 Part 1, 21.1.2.2.5 lnSpc, spcPct and spcPts), has its
// baseline where PowerPoint puts it: [spacedAscent] of the line below its
// top, on [officeGrid], whatever the face and the size; a percentage that
// a saved reduction takes under 100% shrinks the line from above
// ([powerPointShrinksFromAbove]). The lines of one size keep their pitch;
// the first stands lower or higher in the box, and a line of another size
// moves by a quarter of its own height and three quarters of the next
// one's. Impress adds the room a spacing adds above the glyphs and takes
// it off there.
//
// # Corpus evidence
//
//   - probe, pptx: PowerPoint for the web sets the first of three one-line
//     paragraphs, the print's scale taken out, round(0.75 x L') hundredths
//     of an inch below the box's top, L' the spaced line: Calibri 12, 18
//     and 36 and Arial 18 at 150% 23, 34, 68 and 34 steps; at an exact 20
//     points 21 steps and an exact 30 points 31 steps in all four, Calibri
//     36 included, whose single line is taller; at 150% less a saved
//     reduction of 20% 20, 29, 59 and 29 steps. Arial's typographic share
//     (0.776) puts 18 points at 150% and an exact 30 points a step lower
//     (35, 32).
//   - probe, pptx: a 20-point line, an empty line and two 44-point lines
//     at 150% stand 104.57, 79.33 and 38.21 points apart, the last to a
//     14-point line: a quarter of each line's height and three quarters of
//     the next one's (104.4, 79.2, 38.7).
//   - litho/pptx: text-spacing prints Calibri 12 at 150% 23 steps down
//     and at an exact 30 points 31 steps.
func powerPointSpacedAscent(doc *Document) bool {
	return doc != nil && doc.Fallback != text.FallbackLibreOffice
}

// officeTextGrid is the step, in points, a hundredth of an inch, PowerPoint
// places the baseline of a text body's lines on below the line's top.
const officeTextGrid = 0.72

// officeGrid returns v, a distance below a line's top, on [officeTextGrid],
// a half step rounded down the page.
func officeGrid(v float64) float64 {
	// The tolerance keeps a distance computed a hair under a half step,
	// 31.5 steps as 31.4999, rounding as the half step it is.
	return float64(officeTextGrid * math.Floor(float64(v/officeTextGrid)+0.5+1e-6))
}

// lineShares is how a face splits a line PowerPoint spaces: line is the
// share of the face's ascent in its ascent plus descent as DirectWrite
// reads them, the OS/2 typographic ascender and descender for a face that
// sets USE_TYPO_METRICS, else its win ascent and descent; typo is the share
// of its typographic ascender in its ascender plus descender; ascent is
// that ascent in ems.
type lineShares struct {
	line, typo, ascent float64
}

// shareKey is what lineShares keeps a face's shares by: the style's first
// three families and their count, its weight, posture and language, which
// decide the face it matches, read without a copy.
type shareKey struct {
	f0, f1, f2, lang string
	n, weight        int
	italic           bool
}

// lineShares returns the shares of the line of style ts: those of the
// Microsoft face PowerPoint prints its first family with
// ([officeface.LineShares]), else those of the face ts matches, its ascent
// and descent standing for DirectWrite's ([text.Metrics] Ascent and
// Descent, EmAscent and EmDescent); a face that records none splits a
// line at 0.9 and 0.2 of its size, the metrics faceAndMetrics gives it.
func (b *builder) lineShares(ts text.Style) lineShares {
	if len(ts.Families) > 0 {
		if line, typo, ok := officeface.LineShares(ts.Families[0]); ok {
			ascent, _ := officeface.Ascent(ts.Families[0])
			return lineShares{line: line, typo: typo, ascent: ascent}
		}
	}
	k := shareKey{lang: ts.Lang, n: len(ts.Families), weight: ts.Weight, italic: ts.Italic}
	for i, f := range ts.Families {
		switch i {
		case 0:
			k.f0 = f
		case 1:
			k.f1 = f
		case 2:
			k.f2 = f
		}
	}
	if s, ok := b.shares[k]; ok {
		return s
	}
	m, _ := b.faceAndMetrics(ts)
	s := lineShares{line: 0.9 / 1.1, typo: 0.8, ascent: 0.9}
	if h := m.Ascent + m.Descent; numeric.Positive(h) {
		s.line = m.Ascent / h
	}
	if numeric.Positive(ts.Size) && numeric.Positive(m.Ascent) {
		s.ascent = m.Ascent / ts.Size
	}
	if h := m.EmAscent + m.EmDescent; numeric.Positive(h) {
		s.typo = m.EmAscent / h
	}
	if b.shares == nil {
		b.shares = map[shareKey]lineShares{}
	}
	if len(b.shares) < maxMetrics {
		b.shares[k] = s
	}
	return s
}

// lineBox is how the lines of a paragraph are spaced: each line's height
// and its baseline's distance below the line's top.
type lineBox struct {
	height, ascent float64
	// text is the line's natural height, before the spacing applies.
	text float64
}

// lines returns the line box of a paragraph whose largest run is set in
// the style ts at the scaling f, with the faces' metrics when fontLines (ImpEditEngine::CreateLines, the line
// spacing rules): a natural line is the ascent plus descent of the faces
// that draw the runs of that size (drawnMetrics), or
// 1.2 times the size with the size as ascent when the body spaces lines
// independently of the faces; a proportional spacing above 1 adds its
// room above the glyphs, below 1 it shrinks the line and caps the ascent
// at four fifths of it; an exact spacing changes the ascent by the
// difference.
func (b *builder) lines(p *Paragraph, ts text.Style, f fit, fontLines bool, runs []Run, big *RunStyle) lineBox {
	s := ts.Size
	a, n := s, float64(s*fixedLineFactor)
	if fontLines {
		m, fc := b.faceAndMetrics(ts)
		if d, ok := b.drawnMetrics(runs, ts, f.font, fc, big); ok {
			// Shaped bounds are on the shaper's 1/64 grid: a face that
			// draws the runs itself keeps its own metrics.
			if math.Abs(d.Ascent-m.Ascent) > shapedGrid {
				m.Ascent = d.Ascent
			}
			if math.Abs(d.Descent-m.Descent) > shapedGrid {
				m.Descent = d.Descent
			}
		}
		a, n = m.Ascent, m.Ascent+m.Descent
	}
	sf := f.spacing
	subtract := powerPointSubtractsReduction(b.doc)
	// scaled returns the proportional spacing prop at the fit's spacing:
	// reduced by its share under Impress's rules, by its amount under
	// PowerPoint's, at least a hundredth.
	scaled := func(prop float64) float64 {
		if subtract {
			return max(float64(prop-(1-sf)), 0.01)
		}
		return float64(prop * sf)
	}
	lb := lineBox{height: n, ascent: a, text: n}
	switch prop := p.LineSpacing; {
	case numeric.PositiveFinite(p.LineSpacingPoints):
		lb.height = min(p.LineSpacingPoints, maxCoordinate)
		if !subtract {
			lb.height = float64(lb.height * sf)
		}
		lb.ascent = a + lb.height - n
		if !fontLines && powerPointSpacedAscent(b.doc) {
			lb.ascent = officeGrid(float64(lb.height * spacedAscent))
		}
	case !numeric.PositiveFinite(prop) || prop == 1:
		if sf >= 1 && !fontLines && powerPointSingleAscent(b.doc) {
			lb.ascent = officeGrid(float64(n * b.lineShares(ts).line))
			if powerPointAlignsFontAscent(b.doc, p) {
				lb.ascent = officeGrid(max(float64(n*b.lineShares(ts).line), float64(s*b.lineShares(ts).ascent)))
			}
		}
		if sf < 1 {
			lb.height = float64(n * sf)
			lb.ascent = min(a, n*sf)
			if b.impressScalesAscent() {
				lb.ascent = min(a, n*sf*0.8)
			}
			if !fontLines && powerPointShrinksFromAbove(b.doc) {
				lb.ascent = b.powerPointShrunkAscent(ts, n, lb.height)
			}
		}
	case prop < 1:
		lb.height = float64(n * scaled(prop))
		lb.ascent = min(a, n*scaled(prop)*0.8)
		if !fontLines && powerPointShrinksFromAbove(b.doc) {
			lb.ascent = b.powerPointShrunkAscent(ts, n, lb.height)
		}
	default:
		lb.height = float64(n * scaled(min(prop, maxLineSpacing)))
		lb.ascent = a - (n - lb.height)
		if !fontLines && powerPointSpacedAscent(b.doc) {
			lb.ascent = officeGrid(float64(lb.height * spacedAscent))
			if lb.height < n && powerPointShrinksFromAbove(b.doc) {
				lb.ascent = b.powerPointShrunkAscent(ts, n, lb.height)
			}
		}
	}
	if least := p.LineSpacingAtLeast; least > lb.height && !math.IsInf(least, 0) {
		// A line shorter than the floor grows to it, the room going above
		// its glyphs (SvxLineSpaceRule::Min).
		least = min(least, maxCoordinate)
		lb.ascent += least - lb.height
		lb.height = least
	}
	lb.height = max(lb.height, 0.01)
	return lb
}

// stackedGap is the room, in ems, PowerPoint adds to a face's ascent and
// descent for the column a stacked letter stands in, as for its cell
// ([css.Office.Stacked]).
//
// # Corpus evidence
//
//   - probe, pptx: PowerPoint for the web stacks wordArtVert letters in
//     cells of 1.418 to 1.426 sizes for Calibri at 18 and 36 points, 1.3045
//     for Arial and 1.294 for Times New Roman at 18, about each face's win
//     ascent and descent plus 0.2 em (1.4207, 1.317, 1.307), and sets the
//     columns of single spaced Calibri 18 25.6 points apart.
const stackedGap = 0.2

// stackedLine returns the line box of a column of stacked text (21.1.10.83
// wordArtVert): a cell of the face's ascent and descent plus [stackedGap]
// ems across, times the paragraph's proportional spacing, the upright
// glyphs' axis, the central baseline, in its middle. It notes, for the
// clip of a body that cuts its overflow, how far the column runs past its
// baseline.
func (b *builder) stackedLine(p *Paragraph, ts text.Style, f fit) lineBox {
	m, _ := b.faceAndMetrics(ts)
	n := float64(m.Ascent + m.Descent + float64(stackedGap*ts.Size))
	if prop := p.LineSpacing; numeric.PositiveFinite(prop) && prop != 1 {
		n = float64(n * min(prop, maxLineSpacing))
	}
	n = max(float64(n*f.spacing), 0.01)
	// The central baseline lies (descent - ascent) / 2 of the em box below
	// the alphabetic one.
	a := float64(n/2) - float64((m.EmDescent-m.EmAscent)/2)
	b.stackedBelow = max(b.stackedBelow, n-a)
	return lineBox{height: n, ascent: a, text: n}
}

// reflectRuns reflects back the runs of frags, laid out in lines that a
// reflection across the diagonal turns into columns from the left: each
// run is drawn reflected across its baseline ([typeset.Text.Mirror]), an
// upright glyph moved across its line by its width so it stays centred
// on the column's axis, a sideways one reflected about the baseline.
func (b *builder) reflectRuns(frags []typeset.Fragment) {
	for _, f := range frags {
		switch v := f.(type) {
		case *typeset.Group:
			b.reflectRuns(v.Content)
		case *typeset.Text:
			v.CloneGlyphs()
			for i := range v.Glyphs {
				if v.Upright {
					v.SetGlyphY(i, v.GlyphY(i)-b.outlines.Advance(v, i))
				} else {
					v.SetGlyphY(i, -v.GlyphY(i))
				}
			}
			v.Mirror = true
		}
	}
}

// drawnMetrics returns the line bounds of the faces that draw the runs
// set at the size of ts at the font scale k: the largest ascent and the
// largest descent among them, false when no such run draws a glyph. Impress measures a line by
// the fonts its portions are drawn in (ImpEditEngine::CreateLines,
// FormatterFontMetric), so a run whose family is missing, or whose
// characters fall back to another face, takes that face's height: a
// Chinese run in a Latin family is as tall as its CJK face.
//
// # Corpus evidence
//
//   - libreoffice/odp: sd/tdf153161_FlushToSave.odp, Chinese text in a
//     family the fonts lack, 140 % proportional spacing: Impress spaces
//     the lines 40.05 pt apart at 22 pt with 90 % spacing, 1.448 em times
//     1.4 times 0.9, the height of Noto Sans CJK SC, which draws it.
func (b *builder) drawnMetrics(runs []Run, ts text.Style, k float64, fc *text.Face, big *RunStyle) (text.Metrics, bool) {
	if len(runs) == 0 || ownFaceDraws(runs, ts, k, fc, big) {
		return text.Metrics{}, false
	}
	key := drawnKey{run: &runs[0], size: ts.Size}
	if d, ok := b.drawn[key]; ok {
		return d.m, d.ok
	}
	m, ok := b.measureDrawn(runs, ts, k)
	if b.drawn == nil {
		b.drawn = map[drawnKey]drawnBounds{}
	}
	if len(b.drawn) < maxMetrics {
		b.drawn[key] = drawnBounds{m: m, ok: ok}
	}
	return m, ok
}

// ownFaceDraws reports whether fc, the face the largest run big matches
// in ts, draws every run of ts's size by itself: each such run is set in
// big's families, weight, posture and language, and fc holds its
// characters. The line then takes fc's metrics, as before any run is
// shaped.
func ownFaceDraws(runs []Run, ts text.Style, k float64, fc *text.Face, big *RunStyle) bool {
	if fc == nil || big == nil {
		return false
	}
	for i := range runs {
		r := &runs[i]
		if r.Break || r.Formula != nil || r.Text == "" || scaledSize(r.Style.Size, k) != ts.Size {
			continue
		}
		if r.Style.Bold != big.Bold || r.Style.Italic != big.Italic || r.Style.Lang != big.Lang ||
			!slices.Equal(r.Style.Families, big.Families) || !drawsAll(fc, r.Text) {
			return false
		}
	}
	return true
}

// drawnKey and drawnBounds cache drawnMetrics: a paragraph is laid out
// once a scale level a fit tries.
type drawnKey struct {
	run  *Run
	size float64
}

type drawnBounds struct {
	m  text.Metrics
	ok bool
}

// measureDrawn shapes the runs drawnMetrics measures.
//
// A run its own face draws whole takes that face's metrics unshaped; only
// a run with characters another face draws is shaped.
func (b *builder) measureDrawn(runs []Run, ts text.Style, k float64) (text.Metrics, bool) {
	var in []text.ParagraphRun
	var m text.Metrics
	left := maxMeasuredText
	for i := range runs {
		r := &runs[i]
		if r.Break || r.Formula != nil || r.Text == "" || left <= 0 {
			continue
		}
		rs := b.textStyle(&r.Style, k)
		if rs.Size != ts.Size {
			continue
		}
		t := r.Text
		if n := utf8.RuneCountInString(t); n > left {
			t = string([]rune(t)[:left])
		}
		left -= utf8.RuneCountInString(t)
		st := ts
		st.Families, st.Weight, st.Italic, st.Lang = rs.Families, rs.Weight, rs.Italic, rs.Lang
		st.Fallback = b.doc.Fallback
		if em, ok := b.ownFace(r, st); ok {
			m.Ascent = max(m.Ascent, float64(em.Ascent*st.Size))
			m.Descent = max(m.Descent, float64(em.Descent*st.Size))
			continue
		}
		in = append(in, text.ParagraphRun{Text: t, Style: st})
	}
	if len(in) == 0 {
		return m, m.Ascent+m.Descent > 0
	}
	// Only the metrics are kept: the line's glyph runs are laid out
	// uncharged and the paragraph's items give their charge back.
	p, _, err := b.fonts.Shape(limits.WithLayoutRuns(b.ctx), in, text.ParagraphOptions{})
	if err != nil {
		return text.Metrics{}, false
	}
	defer p.Release()
	for _, sp := range p.Line(0, p.Len(), false).Spans {
		if sp.Text == nil || len(sp.Text.Glyphs) == 0 {
			continue
		}
		m.Ascent = max(m.Ascent, sp.Ascent)
		m.Descent = max(m.Descent, sp.Descent)
	}
	return m, m.Ascent+m.Descent > 0
}

// ownFace returns the metrics at 1 point of the face the run r matches in
// st, true when that face draws every character of r; the answer is kept
// for the run, whatever its size.
func (b *builder) ownFace(r *Run, st text.Style) (text.Metrics, bool) {
	if o, ok := b.own[r]; ok {
		return o.em, o.ok
	}
	var o ownBounds
	if fc := b.faceOf(st); fc != nil && drawsAll(fc, r.Text) {
		o = ownBounds{em: fc.Metrics(1), ok: true}
	}
	if b.own == nil {
		b.own = map[*Run]ownBounds{}
	}
	if len(b.own) < maxMetrics {
		b.own[r] = o
	}
	return o.em, o.ok
}

// faceOf returns the face st matches, kept by its families, weight,
// posture and language.
func (b *builder) faceOf(st text.Style) *text.Face {
	k := faceKey{families: strings.Join(st.Families, ","), weight: st.Weight, italic: st.Italic, lang: st.Lang}
	if fc, ok := b.faces[k]; ok {
		return fc
	}
	fc := b.fonts.Match(st)
	if b.faces == nil {
		b.faces = map[faceKey]*text.Face{}
	}
	if len(b.faces) < maxMetrics {
		b.faces[k] = fc
	}
	return fc
}

// faceKey is what faceOf keeps a face by.
type faceKey struct {
	families, lang string
	weight         int
	italic         bool
}

// ownBounds is what ownFace found for a run.
type ownBounds struct {
	em text.Metrics
	ok bool
}

// drawsAll reports whether the face fc holds every character of s but
// the white space and the controls, which draw no ink of their own.
func drawsAll(fc *text.Face, s string) bool {
	for _, r := range s {
		if r < 0x20 || unicode.IsSpace(r) {
			continue
		}
		if !fc.Covers(r) {
			return false
		}
	}
	return true
}

// shapedGrid is the step of the line bounds the shaper gives, 1/64 of a
// point: a shaped bound within it of a face's own is that face's.
const shapedGrid = 1.0 / 64

// maxMeasuredText caps the characters of a paragraph shaped to find the
// faces that draw it. Anti-DoS guard, not spec-mandated: the faces of a
// paragraph show in its first characters, and a slide's paragraph seldom
// holds more.
const maxMeasuredText = 1024

// maxLineSpacing caps a proportional line spacing. Anti-DoS guard, not
// spec-mandated: DrawingML allows 132 times single spacing (21.1.10.64
// ST_TextSpacingPercentOrPercentString).
const maxLineSpacing = 132

// faceMetrics returns the metrics of the face ts matches at its size.
func (b *builder) faceMetrics(ts text.Style) text.Metrics {
	m, _ := b.faceAndMetrics(ts)
	return m
}

// faceAndMetrics returns the metrics of the face ts matches at its size
// and the face, nil when none matches.
func (b *builder) faceAndMetrics(ts text.Style) (text.Metrics, *text.Face) {
	k := fmt.Sprintf("%s|%d|%v|%g", strings.Join(ts.Families, ","), ts.Weight, ts.Italic, ts.Size)
	if e, ok := b.metrics[k]; ok {
		return e.m, e.fc
	}
	m := text.Metrics{Ascent: ts.Size * 0.9, Descent: ts.Size * 0.2}
	fc := b.fonts.Match(ts)
	if fc != nil {
		if mm := fc.Metrics(ts.Size); mm.Ascent+mm.Descent > 0 {
			m = mm
		}
	}
	if len(b.metrics) < maxMetrics {
		b.metrics[k] = faceEntry{m: m, fc: fc}
	}
	return m, fc
}

// faceEntry is a face faceAndMetrics matched, with its metrics.
type faceEntry struct {
	m  text.Metrics
	fc *text.Face
}

// maxMetrics caps the cached face metrics. Anti-DoS guard, not
// spec-mandated: a deck uses a few dozen faces and sizes.
const maxMetrics = 4096

// width returns the advance of s set in ts on one line.
func (b *builder) width(s string, ts text.Style) float64 {
	if s == "" {
		return 0
	}
	p, _, err := b.fonts.Shape(b.ctx, []text.ParagraphRun{{Text: s, Style: ts}}, text.ParagraphOptions{})
	if err != nil {
		return 0
	}
	// Only the width is kept: the paragraph's items give their charge back.
	defer p.Release()
	return p.MaxContent()
}

// lowerIs reports whether s is want, a word of lower-case ASCII letters,
// but for the case of its ASCII letters: what lower-casing s and comparing
// tells, without the copy.
func lowerIs(s, want string) bool {
	if len(s) != len(want) {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if 'A' <= c && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != want[i] {
			return false
		}
	}
	return true
}

// families returns the family list of a run style, fontconfig's generic
// aliases resolved, ending with the fallback face.
func families(fams []string) []string {
	out := make([]string, 0, len(fams)+1)
	for _, f := range fams {
		f = strings.TrimSpace(f)
		switch {
		case f == "":
			continue
		case lowerIs(f, "sans"):
			f = "sans-serif"
		case lowerIs(f, "mono"):
			f = "monospace"
		}
		out = append(out, f)
	}
	return append(out, FallbackFamily)
}

// textStyle returns the text stack's style of rs at the font scale k.
func (b *builder) textStyle(rs *RunStyle, k float64) text.Style {
	w := 400
	if rs.Bold {
		w = 700
	}
	lang := rs.Lang
	if lang == "" {
		lang = b.lang
	}
	return text.Style{Families: families(rs.Families), Weight: w, Italic: rs.Italic, Size: scaledSize(rs.Size, k), Lang: lang, Color: colorOf(textColor(rs.Color)), NoKerning: rs.NoKerning}
}

// powerPointPlainTranslucent reports a run of a presentation PowerPoint
// draws, of the translucent colour c, which PowerPoint fills without the
// synthetic bold of a face with no bold of its own: it emboldens the same
// run drawn opaque.
//
// # Corpus evidence
//
//   - probe, pptx: n63b, four 36 point lines; Arial Black of b 1 is
//     stroked 1.03 points wide (text rendering mode 2), its H stems 9.0
//     points thick, Arial Black of b 0 drawn plain at 8.0, Arial Black of
//     b 1 at alpha 20 % filled as outlines without a stroke, its stems
//     8.0, and Arial of b 1 in Arial Bold.
//   - libreoffice/pptx oox/tdf139618_ThemeColorTransparency.pptx: the
//     lower Happy, Arial Black of b 1 at alpha 20 %, prints filled alone.
func powerPointPlainTranslucent(doc *Document, c css.Color) bool {
	return doc != nil && doc.Fallback != text.FallbackLibreOffice && c.A < 1
}

// textColor returns the colour text of colour c is drawn in: black for
// the zero colour.
func textColor(c css.Color) css.Color {
	if c.A == 0 && c.R == 0 && c.G == 0 && c.B == 0 {
		return css.Color{A: 1}
	}
	return c
}

// symbolRule returns the rule a run of a symbol font draws by: Impress's
// for an OpenDocument presentation, Word's, which PowerPoint shares, for
// the others.
func (b *builder) symbolRule() symbolfont.Rule {
	if b.doc.Fallback == text.FallbackLibreOffice {
		return symbolfont.RuleLibreOffice
	}
	return symbolfont.RuleWord
}

// inline returns the style of a run of style rs at the font scale k,
// inside a paragraph of style ps.
func (b *builder) inline(ps *css.Style, rs *RunStyle, k float64) *css.Style {
	st := css.Initial()
	st.Display = css.Inline
	st.KeepHangul = b.doc != nil && b.doc.KeepHangulWords
	st.WhiteSpace = ps.WhiteSpace
	st.OverflowWrap = ps.OverflowWrap
	st.Direction = ps.Direction
	st.LineRule = ps.LineRule
	st.LineHeight = ps.LineHeight
	st.TabSize = ps.TabSize
	st.FontFamilies = families(rs.Families)
	size := scaledSize(rs.Size, k)
	st.FontSize = size
	st.FontWeight = 400
	if rs.Bold {
		st.FontWeight = 700
	}
	if rs.Italic {
		st.FontStyle = css.FontItalic
	}
	st.Color = textColor(rs.Color)
	st.NoSynthesizeWeight = powerPointPlainTranslucent(b.doc, st.Color)
	st.TextDecorationColor = st.Color
	if rs.Highlight.A > 0 {
		st.BackgroundColor = rs.Highlight
	}
	st.TextEffects = b.textEffects(rs)
	st.TextPaint = b.textPaint(rs)
	// PowerPoint draws emoji in Segoe UI Emoji, at its advances, and
	// breaks no line between an emoji and an emoji or a letter.
	st.OfficeEmoji = b.doc != nil && b.doc.Fallback != text.FallbackLibreOffice
	st.KeepEmoji = st.OfficeEmoji
	st.KeepInWord = powerPointKeepsInWord(b.doc)
	st.ClusterAlone = powerPointClusterAlone(b.doc)
	st.NonNegativeAdvance = powerPointFloorsAdvances(b.doc)
	st.ZigzagWave = powerPointZigzagWave(b.doc)
	if powerPointDropsLigatures(b.doc) {
		st.FontVariantLigatures = css.LigaturesCommonOff
	}
	if tp := st.TextPaint; tp != nil && (tp.NoFill || len(tp.Gradient) >= 2) && !(st.Color.A > 0) {
		// The glyphs are painted invisible under their paint: a text of
		// no fill, or of a gradient whose first stop is transparent,
		// keeps an opaque colour for its line's opacity.
		st.Color.A = 1
	}
	if rs.Underline {
		st.TextDecoration |= css.Underline
		st.TextDecorationStyle = rs.UnderlineStyle
		switch {
		case rs.UnderlineHeavy:
			// A tenth of the size, unrounded: PowerPoint draws a heavy
			// underline 1.44 pt thick under 14 pt text, twice its single
			// one.
			st.TextDecorationThickness = css.Pts(st.FontSize / 10)
		case rs.UnderlineStyle == css.DecorationDouble:
			// Two lines a twenty-fifth of the size thick: PowerPoint
			// draws them 0.72 pt thick under 18 pt text, where the
			// rounded tenth of a single line would set them 4.5 pt deep.
			st.TextDecorationThickness = css.Pts(st.FontSize / 25)
		}
		if rs.UnderlineColor.A > 0 {
			st.TextDecorationColor = rs.UnderlineColor
		}
		if w := rs.UnderlineWidth; numeric.PositiveFinite(w) {
			// PowerPoint strokes the underline's line around its fill:
			// the underline grows by the line's width, and shows the
			// line's colour once the line covers the fill.
			base := st.FontSize / singleUnderline
			switch {
			case rs.UnderlineHeavy:
				base = st.FontSize / 10
			case rs.UnderlineStyle == css.DecorationDouble:
				base = st.FontSize / 25
			}
			w = min(w, maxFontSize)
			st.TextDecorationThickness = css.Pts(base + w)
			if rs.UnderlineLineColor.A > 0 && w >= base {
				st.TextDecorationColor = rs.UnderlineLineColor
			}
		}
	}
	if rs.Strike {
		st.TextDecoration |= css.LineThrough
		// One decoration style serves every line of a run: a double
		// strike over an underline keeps the underline's.
		if rs.DoubleStrike && !rs.Underline {
			st.TextDecorationStyle = css.DecorationDouble
		}
	}
	if rs.NoKerning {
		st.FontKerning = css.KerningNone
	}
	if sp := rs.Spacing; sp != 0 && !math.IsNaN(sp) {
		switch {
		case math.Abs(sp) < maxFontSize:
			st.LetterSpacing = css.Pts(sp * k)
		case sp < 0 && st.NonNegativeAdvance:
			// A spacing past the cap takes every advance to zero, as
			// the cap itself does once floored.
			st.LetterSpacing = css.Pts(-maxFontSize)
		}
	}
	switch rs.Caps {
	case CapsAll:
		st.TextTransform = css.Uppercase
	case CapsSmall:
		st.FontVariant = css.SmallCaps
	case CapsNone:
	}
	switch rs.Script {
	case Superscript:
		st.FontSize = size * b.scriptScale()
		up := size * superRise
		if b.autoScript {
			up = scriptShift(size, b.faceMetrics(b.textStyle(rs, k)), false)
		}
		st.VerticalAlign = css.VerticalAlign{Kind: css.AlignLength, Length: css.Pts(up)}
	case Subscript:
		st.FontSize = size * b.scriptScale()
		down := size * subDrop
		if b.autoScript {
			down = scriptShift(size, b.faceMetrics(b.textStyle(rs, k)), true)
		}
		st.VerticalAlign = css.VerticalAlign{Kind: css.AlignLength, Length: css.Pts(-down)}
	case Baseline:
	}
	if r := rs.Rise; r != 0 && !math.IsNaN(r) && math.Abs(r) <= maxRise {
		// An explicit shift replaces the script's own, as a fraction of
		// the text's size (ECMA-376 Part 1, 21.1.2.3.9 baseline; ODF 1.3
		// Part 3, 20.374 style:text-position).
		st.VerticalAlign = css.VerticalAlign{Kind: css.AlignLength, Length: css.Pts(r * size)}
	}
	if b.powerPointSingleUnderline(rs) && len(st.FontFamilies) > 0 {
		if top, thick, ok := officeface.Underline(st.FontFamilies[0], rs.Bold, st.FontSize, officeTextGrid); ok {
			st.TextUnderlineOffset, st.TextDecorationThickness = css.Pts(top), css.Pts(thick)
		}
	}
	if b.powerPointHeavyUnderline(rs) && len(st.FontFamilies) > 0 {
		if top, thick, ok := powerPointHeavy(st.FontFamilies[0], rs.Bold, st.FontSize, rs.UnderlineStyle == css.DecorationSolid); ok {
			st.TextUnderlineOffset, st.TextDecorationThickness = css.Pts(top), css.Pts(thick)
		}
	}
	if rs.Underline && rs.UnderlineOffice != css.OfficeUnderlineNone && b.doc != nil && b.doc.Fallback != text.FallbackLibreOffice {
		st.OfficeUnderline = rs.UnderlineOffice
		st.OfficeUnderlineUnit = float32(powerPointUnderlineUnit(st, rs.Bold))
		// The runs of one kind, place and thickness that touch draw one
		// line, their pattern running on ([css.OfficeLineJoined]).
		st.OfficeUnderlineLine = css.OfficeLineJoined
	}
	if line := b.powerPointUnderlineLine(rs, st); line != css.OfficeLineNone {
		st.OfficeUnderlineUnit = float32(powerPointUnderlineUnit(st, rs.Bold))
		st.OfficeUnderlineLine = line
	}
	return st
}

// powerPointUnderlineLine returns how PowerPoint joins the underline of
// run style rs, set in style st, to those of the runs beside it
// ([css.Office.OfficeUnderlineLine]): a single, patterned or wavy
// underline of a face whose underline was measured ([officeface.Underline])
// joins the runs of its face at their mean unit and place
// ([css.OfficeLinePowerPoint]), a heavy one as a heavy line
// ([css.OfficeLinePowerPointHeavy]). A double or wavy underline, one with
// a line of its own (uLn), one of a face not measured and Impress's join
// none at another place.
//
// # Corpus evidence
//
//   - probe, pptx: u03-pptx-underline-mixed: sng, dash and heavy under
//     Calibri runs of 28 and 18, 18 and 28, 18, 28 and 18, and 28 and 11
//     points draw one line each at the runs' mean unit and place, 12 of
//     12.
func (b *builder) powerPointUnderlineLine(rs *RunStyle, st *css.Style) css.OfficeUnderlineLine {
	single, heavy := b.powerPointSingleUnderline(rs), b.powerPointHeavyUnderline(rs)
	if !single && !heavy || rs.UnderlineStyle == css.DecorationWavy || len(st.FontFamilies) == 0 {
		return css.OfficeLineNone
	}
	if _, _, ok := officeface.Underline(st.FontFamilies[0], rs.Bold, st.FontSize, officeTextGrid); !ok {
		return css.OfficeLineNone
	}
	if heavy {
		return css.OfficeLinePowerPointHeavy
	}
	return css.OfficeLinePowerPoint
}

// powerPointUnderlineUnit returns the thickness, in points, of the single
// underline PowerPoint draws under text of style st, bold or not: its
// face's on
// PowerPoint's grid ([officeface.Underline]), else a fifteenth of the
// size on that grid. PowerPoint measures the patterns of its other
// underline kinds in it, heavy or not.
//
// # Corpus evidence
//
//   - probe, pptx: p58-pptx-underline-kinds: Calibri 12, 18, 36 and 54
//     points draw dotDash, dotDotDash and dashLong and their heavy forms
//     in units of 0.72, 1.44, 2.16 and 3.6 points, the thickness of the
//     single underline at each size, the heavy lines thicker.
func powerPointUnderlineUnit(st *css.Style, bold bool) float64 {
	if len(st.FontFamilies) > 0 {
		if _, thick, ok := officeface.Underline(st.FontFamilies[0], bold, st.FontSize, officeTextGrid); ok {
			return thick
		}
	}
	return max(officeGrid(st.FontSize/singleUnderline), officeTextGrid)
}

// powerPointSingleUnderline reports whether run style rs draws a plain
// single underline under PowerPoint's rules, which PowerPoint places at
// the face's own metrics on its grid ([officeface.Underline],
// [officeTextGrid]): solid, or of a kind PowerPoint draws in a pattern of
// its own ([RunStyle.UnderlineOffice]), not heavy but for wavyHeavy,
// whose wave starts where wavy's does, without a line of its own (uLn).
// Impress keeps the face's metrics, and the other kinds their own
// geometry.
//
// # Corpus evidence
//
//   - litho/pptx: hyperlinks: Calibri 24 underlines 2.88 points below
//     the baseline once the print's text scale is taken out, 1.44
//     thick, where litho drew them 1.5 below, 2.25 thick; Calibri 20
//     2.16 and 1.44.
//   - openxmlsdk/pptx, libreoffice/pptx: Calibri 6.5 to 44, Tahoma 10.8,
//     Verdana bold 24 and Arial bold 18 underlines are whole steps of
//     0.72 point thick and stand whole steps below the baseline.
//   - litho/pptx: text-character-format: PowerPoint draws Calibri 14
//     dotted, dash, dashLong, dotDash and dotDotDash underlines at its
//     single underline's place and thickness, and its wavyDbl underline's
//     lower strip at the single underline's top.
func (b *builder) powerPointSingleUnderline(rs *RunStyle) bool {
	return b.doc != nil && b.doc.Fallback != text.FallbackLibreOffice && rs.Underline && (!rs.UnderlineHeavy || rs.UnderlineOffice == css.PowerPointWavyHeavy) &&
		(rs.UnderlineStyle == css.DecorationSolid || rs.UnderlineOffice != css.OfficeUnderlineNone) && !numeric.PositiveFinite(rs.UnderlineWidth)
}

// powerPointHeavyUnderline reports whether run style rs draws a heavy
// underline under PowerPoint's rules ([powerPointHeavy]): heavy, dottedHeavy
// and the dashed heavy kinds (ECMA-376 Part 1, 20.1.10.82
// ST_TextUnderlineType), without a line of their own (uLn). wavyHeavy keeps
// its own geometry, and Impress the decoration's.
func (b *builder) powerPointHeavyUnderline(rs *RunStyle) bool {
	if b.doc == nil || b.doc.Fallback == text.FallbackLibreOffice || !rs.Underline || !rs.UnderlineHeavy || numeric.PositiveFinite(rs.UnderlineWidth) {
		return false
	}
	switch rs.UnderlineStyle {
	case css.DecorationSolid, css.DecorationDotted, css.DecorationDashed:
		return true
	case css.DecorationDouble, css.DecorationWavy:
	}
	return false
}

// powerPointHeavy returns where PowerPoint draws a heavy underline of text
// in family at size points, bold or not: the top of the line below the
// baseline and its thickness, in points. Its thickness is one and a half
// times the single underline's, in steps of PowerPoint's grid
// ([officeface.Underline], [officeTextGrid]), rounded up for a solid line
// and down for a dotted or dashed one; its top lies the single
// underline's thickness above the single underline's top. ok is false for
// a family whose underline was not measured.
//
// # Corpus evidence
//
//   - probe, pptx: u02-pptx-underline-patterns: PowerPoint draws Calibri
//     heavy underlines at 10, 14, 20, 24, 28, 44 and 60 points 1.44, 1.44,
//     2.16, 2.16, 3.6, 4.32 and 5.76 thick, over single underlines of 1,
//     1, 2, 2, 3, 4 and 5 steps of 0.72; dashHeavy and dottedHeavy 0.72,
//     0.72, 2.16, 2.16, 2.88, 4.32 and 5.04; the heavy line's top a single
//     underline's thickness above the single's top, 13 of 14 lines
//     (dashHeavy at 60 points a step lower).
//   - probe, pptx: p58-pptx-underline-kinds: the dashed heavy kinds at
//     Calibri 12, 18, 36 and 54 points 0.72, 2.16, 2.88 and 5.04 thick,
//     their tops a single thickness above the single's.
//   - litho/pptx: text-character-format: Calibri 14 heavy 1.44 thick,
//     dashHeavy and dottedHeavy 0.72.
//   - probe, pptx: u03-pptx-underline-mixed: at Calibri 66, 72 and 80
//     points, over single underlines of 6, 7 and 7 steps, heavy 6.48, 7.92
//     and 7.92 thick, dashHeavy and dottedHeavy 6.48, 7.2 and 7.2, all
//     nine a single underline's thickness above the single's top.
func powerPointHeavy(family string, bold bool, size float64, solid bool) (top, thick float64, ok bool) {
	top, unit, ok := officeface.Underline(family, bold, size, officeTextGrid)
	if !ok {
		return 0, 0, false
	}
	steps := float64(1.5 * math.Round(unit/officeTextGrid))
	if solid {
		steps = math.Ceil(steps)
	} else {
		steps = math.Floor(steps)
	}
	return top - unit, steps * officeTextGrid, true
}

// paragraph returns the block of the i-th of n paragraphs of body at the
// scaling f, number its list number, budget the characters left to lay
// out.
func (b *builder) paragraph(p *Paragraph, i, n int, body *TextBody, f fit, number int, budget *int) *layout.Node {
	runs := p.Runs
	if len(runs) > maxRuns {
		b.warn(warn.LimitReached, warn.Omitted, fmt.Sprintf("a paragraph has more than %d runs; the rest are left out", maxRuns))
		runs = runs[:maxRuns]
	}
	// The style the line heights and the bullet follow: the largest run's,
	// the first run's for the bullet, the paragraph's own when empty.
	first := &p.Style
	if len(runs) > 0 {
		first = &runs[0].Style
	}
	big := first
	for k := range runs {
		if !runs[k].Break && runs[k].Style.Size > big.Size {
			big = &runs[k].Style
		}
	}
	bigTS := b.textStyle(big, f.font)
	// An empty line keeps its spacing whatever the fit scales the others
	// by (ImpEditEngine::CreateAndInsertEmptyLine), its font scaled alone.
	emptyFit := fit{font: f.font, spacing: 1}
	lf := f
	if len(runs) == 0 {
		lf = emptyFit
	}
	lb := b.lines(p, bigTS, lf, body.FontLineSpacing, runs, big)
	b.runLines = append(b.runLines[:0], make([]lineBox, len(runs))...)
	if body.Stacked {
		lb = b.stackedLine(p, bigTS, lf)
	}
	boxes := b.formulaBoxes(runs, f.font)
	for _, fb := range boxes {
		// A line grows to hold its formulas: its ascent to the tallest
		// formula's, its descent to the deepest one's.
		if fb != nil {
			below := max(float64(lb.height-lb.ascent), fb.Descent)
			lb.ascent = max(lb.ascent, fb.Ascent)
			lb.height = float64(lb.ascent + below)
		}
	}
	size := bigTS.Size

	st := css.Initial()
	st.Display = css.Block
	st.FontFamilies = bigTS.Families
	st.FontSize = size
	st.Color = textColor(first.Color)
	st.WhiteSpace = css.PreWrap
	// A word wider than the line breaks at the line's end, as Impress
	// breaks it.
	st.OverflowWrap = css.BreakWord
	if !body.Wrap {
		st.WhiteSpace = css.Pre
	}
	if p.RightToLeft || body.RightToLeft {
		st.Direction = css.RTL
	}
	st.LineRule = css.LineRuleExact
	if body.MaxParagraphSpacing {
		// Impress sets the lines a wrapped field continues on its ascent
		// apart (impressFieldPitch).
		st.LineRule = css.LineRuleExactFields
		if body.FieldBreakLine {
			st.LineRule = css.LineRuleExactFieldsBreak
		}
	}
	st.LineHeight = css.Pts(lb.height)
	st.Position = css.Relative
	// Each line is as tall as the text on it makes it, the empty one a
	// break leaves as its break (runLines); a stacked column keeps the
	// paragraph's line, and the exact rule puts its baseline at four
	// fifths of it, the paragraph moving down by what Impress's ascent
	// adds to that.
	runLines := !body.Stacked
	if runLines {
		st.RunLine = css.RunLine{Ascent: lb.ascent, Height: lb.height}
	} else {
		st.Top = css.Pts(lb.ascent - float64(0.8*lb.height))
	}

	st.TabSize = css.Pts(defaultTab)
	if body.FontLineSpacing {
		st.TabSize = css.Pts(odfDefaultTab)
	}
	if t := p.DefaultTab; numeric.PositiveFinite(t) {
		st.TabSize = css.Pts(max(min(t, maxCoordinate), minDefaultTab))
	}
	st.Orphans, st.Widows = 1, 1
	st.TextAlign = p.Align
	if p.Align == css.AlignAuto {
		st.TextAlign = css.AlignStart
	}
	st.TextJustify = p.Justify
	sideLen := func(v float64) float64 {
		if !numeric.Finite(v) {
			return 0
		}
		return min(max(v, -maxCoordinate), maxCoordinate)
	}
	ml, indent, mr := sideLen(p.MarginLeft), sideLen(p.Indent), max(sideLen(p.MarginRight), 0)
	// A first line, or the label box before it, that would start left of
	// the box pushes the paragraph right until it starts at the box's edge
	// (Outliner::ImpCalcBulletArea).
	lead := indent
	if p.Bullet != nil && numeric.PositiveFinite(p.LabelWidth) {
		lead = indent - min(p.LabelWidth, maxCoordinate)
	}
	// shift moves a bulleted first line, its bullet and its text, right
	// of where its indent would start it.
	shift := 0.0
	if ml+lead < 0 {
		switch {
		case !powerPointClampsIndent(b.doc):
			ml = -lead
		case p.Bullet == nil:
			indent -= ml + lead
		default:
			shift = -(ml + lead)
		}
	}
	ml = max(ml, 0)
	start, end := css.Left, css.Right
	if st.Direction == css.RTL {
		start, end = css.Right, css.Left
	}
	st.Margin[start], st.Margin[end] = css.Pts(ml), css.Pts(mr)
	st.TextIndent = css.Pts(indent + shift)
	stops := make([]css.TabStop, 0, len(p.TabStops))
	for _, t := range p.TabStops {
		if pos := t - ml; pos >= 0 && !math.IsInf(pos, 0) && len(stops) < maxTabStops {
			stops = append(stops, css.TabStop{Pos: pos})
		}
	}
	sortStops(stops)
	st.TabStops = stops
	spacing := f.spacing
	if powerPointKeepsParagraphSpace(b.doc, body) {
		spacing = 1
	}
	space := func(pts, pct float64) float64 {
		v := pts
		if pct > 0 && !numeric.Positive(pts) {
			v = pct * pctLine(size)
		}
		if !numeric.PositiveFinite(v) {
			return 0
		}
		return min(v, maxCoordinate) * spacing
	}
	// The spacing between two paragraphs is the first's after plus the
	// second's before, or the larger of the two (IsSummationOfParagraphs),
	// the first paragraph's before and the last one's after dropped.
	if i > 0 {
		before := space(p.SpaceBefore, p.SpaceBeforePct)
		if body.MaxParagraphSpacing {
			prev := &body.Paragraphs[i-1]
			psize := size
			if len(prev.Runs) > 0 {
				psize = scaledSize(prev.Runs[0].Style.Size, f.font)
			}
			after := prev.SpaceAfter
			if prev.SpaceAfterPct > 0 && !numeric.Positive(after) {
				after = prev.SpaceAfterPct * pctLine(psize)
			}
			if numeric.PositiveFinite(after) {
				before = max(before, min(after, maxCoordinate)*spacing)
			}
		}
		st.Padding[css.Top] = css.Pts(before)
	}
	if i < n-1 && !body.MaxParagraphSpacing {
		st.Padding[css.Bottom] = css.Pts(space(p.SpaceAfter, p.SpaceAfterPct))
	}
	node := &layout.Node{Kind: layout.Element, Style: st, Role: "P"}
	if body.Heading {
		// A slide's title heads the slide, its Sect: every slide's is
		// H1, which skips no level whatever slide a reader starts at
		// (ISO 14289-1, 7.4.2).
		node.Role = "H1"
	}
	if len(runs) == 0 {
		// An empty paragraph keeps its line.
		st.Height = css.Pts(lb.height)
		return node
	}
	// A row of left-to-right runs reads as one left-to-right isolate
	// ([EmbedLeftToRight]), a row of right-to-left runs as one
	// right-to-left isolate ([EmbedRightToLeft]); row holds it while the
	// row lasts. The row's box carries the direction and the isolation
	// alone: it paints and decorates nothing, and
	// its font and line height are the paragraph's, which the line box
	// holds already.
	// Numbers a right-to-left row reads left to right sit in one
	// left-to-right isolate of their own inside it, sub while it lasts.
	var row, sub *layout.Node
	var rowKind Embedding
	add := func(child *layout.Node, e Embedding, numbers bool) {
		if e == EmbedNone {
			row, sub = nil, nil
			node.Children = append(node.Children, child)
			return
		}
		if row == nil || rowKind != e {
			row, sub = &layout.Node{Kind: layout.Element, Style: rowStyle(st, e)}, nil
			rowKind = e
			node.Children = append(node.Children, row)
		}
		if !numbers {
			sub = nil
			row.Children = append(row.Children, child)
			return
		}
		if sub == nil {
			sub = &layout.Node{Kind: layout.Element, Style: rowStyle(st, EmbedLeftToRight)}
			row.Children = append(row.Children, sub)
		}
		sub.Children = append(sub.Children, child)
	}
	texts := make([]string, len(runs))
	for k := range runs {
		if !runs[k].Break {
			texts[k] = b.fieldText(&runs[k])
		}
	}
	cuts := languageParts(runs, texts)
	for k := range runs {
		r := &runs[k]
		if r.Break {
			row, sub = nil, nil
			bs := st
			if runLines {
				if rl := b.runLine(p, runs, k, lf, body); rl != st.RunLine {
					c := *st
					c.RunLine = rl
					bs = &c
				}
			}
			node.Children = append(node.Children, &layout.Node{Kind: layout.LineBreak, Style: bs})
			continue
		}
		s := texts[k]
		if s == "" {
			continue
		}
		if utf8.RuneCountInString(s) > *budget {
			b.warn(warn.LimitReached, warn.Omitted, fmt.Sprintf("a text body has more than %d characters; the rest are left out", maxBodyText))
			break
		}
		*budget -= utf8.RuneCountInString(s)
		is := b.inline(st, &r.Style, f.font)
		switch r.Embedding {
		case EmbedRightToLeft:
			// Each run of the row resolves its numbers and neutrals on
			// its own: a Latin letter of the run before turns none of
			// them left to right.
			is.Direction, is.UnicodeBidi = css.RTL, css.Isolate
		case EmbedLeftToRight:
			is.Direction = css.LTR
		case EmbedNone:
		}
		if body.Vertical == css.VerticalRL || body.Vertical == css.VerticalLR {
			// The runs of East Asian vertical text set their East Asian
			// characters upright in the lines the body turns (ECMA-376
			// Part 1, 20.1.10.83 eaVert; ODF 1.3, Part 3, 20.404 tb-rl;
			// [css.TextOrientation]); the paragraph's block stays
			// horizontal, the lines being turned with the body.
			is.WritingMode = body.Vertical
			if body.Stacked {
				is.TextOrientation = css.OrientUpright
				is.Stacked = true
			}
		}
		if k < len(boxes) && boxes[k] != nil {
			fb := boxes[k]
			add(formulaNode(r, is, fb), r.Embedding, false)
			continue
		}
		rlb := lb
		if runLines {
			is.RunLine = b.runLine(p, runs, k, lf, body)
			rlb = lineBox{height: is.RunLine.Height, ascent: is.RunLine.Ascent}
		}
		href := r.Href
		if href == "" && r.Jump > 0 {
			href = jumpPrefix + strconv.Itoa(r.Jump)
		}
		if href != "" && body.MaxParagraphSpacing && rlb.ascent < rlb.height {
			c := *is
			c.LineHeight = css.Pts(impressFieldPitch(rlb))
			is = &c
		}
		parts := []part{{text: s, embedding: r.Embedding}}
		if cuts != nil && cuts[k] != nil {
			parts = cuts[k]
		}
		for _, pt := range parts {
			ps := is
			if pt.embedding != r.Embedding || pt.numbers {
				// A part read left to right is laid as the paragraph's own
				// text in its row, or in the numbers' isolate.
				c := *is
				c.Direction, c.UnicodeBidi = css.LTR, css.BidiNormal
				ps = &c
			}
			// PowerPoint sets a run's East Asian characters in its East
			// Asian typeface and the others in its Latin one.
			kids := slotNodes(ps, pt.text, &r.Style, cmp.Or(r.Style.Lang, b.lang))
			if kids == nil {
				kids = []*layout.Node{{Kind: layout.Text, Style: ps, Text: pt.text}}
			}
			for _, tn := range kids {
				office.SymbolNode(tn, b.fonts, b.symbolRule(), b.symbols)
			}
			run := &layout.Node{Kind: layout.Element, Style: ps, Lang: r.Style.Lang, Href: href, Children: kids}
			if href != "" {
				run.Role = "Link"
			}
			add(run, pt.embedding, pt.numbers)
		}
	}
	if last := runs[len(runs)-1]; last.Break {
		// A line break that ends the paragraph keeps the empty line after
		// it, as tall as the paragraph's end mark makes it, or under
		// Impress's rules as the break itself.
		mark := &p.Style
		if b.impressSizesClosingBreak() {
			mark = &last.Style
		}
		empty := b.lines(p, b.textStyle(mark, f.font), emptyFit, body.FontLineSpacing, nil, nil)
		if k := len(node.Children) - 1; k > 0 && hasText(runs) {
			node.Children = node.Children[:k]
			st.Padding[css.Bottom] = css.Pts(st.Padding[css.Bottom].Value + empty.height)
		} else {
			zs := st
			if rl := (css.RunLine{Ascent: empty.ascent, Height: empty.height}); runLines && rl != st.RunLine {
				c := *st
				c.RunLine = rl
				zs = &c
			}
			node.Children = append(node.Children, &layout.Node{Kind: layout.Text, Style: zs, Text: "\u200b"})
		}
	}
	if p.Bullet != nil && hasText(runs) {
		lead := lb
		if runLines {
			lead = b.firstLine(p, runs, boxes, lf, body)
		}
		b.bullet(node, p, first, lead, runLines, f, number, indent, shift)
	}
	return node
}

// runLine returns the line box run k of runs takes on a line of paragraph
// p at the scaling f (see [css.RunLine]): the line of its own face and
// size, spaced as the paragraph's lines are.
func (b *builder) runLine(p *Paragraph, runs []Run, k int, f fit, body *TextBody) css.RunLine {
	lb := b.runLineBox(p, runs, k, f, body)
	return css.RunLine{Ascent: lb.ascent, Height: lb.height}
}

// runLineBox is the line box behind runLine, measured once a run of the
// paragraph being built ([builder.runLines]): a measured line is never of
// no height ([builder.lines]).
func (b *builder) runLineBox(p *Paragraph, runs []Run, k int, f fit, body *TextBody) lineBox {
	if k < len(b.runLines) && b.runLines[k].height > 0 {
		return b.runLines[k]
	}
	r := &runs[k]
	lb := b.lines(p, b.textStyle(&r.Style, f.font), f, body.FontLineSpacing, runs[k:k+1], &r.Style)
	if k < len(b.runLines) {
		b.runLines[k] = lb
	}
	return lb
}

// firstLine returns the line box of the first line of paragraph p, which
// the bullet sits on: the line its runs before the first break take, as
// the layout sizes a line by its runs ([css.RunLine]), the formulas among
// them growing it, or the line of that break when the paragraph begins
// with one. A first line that wraps before its last run is taken whole.
func (b *builder) firstLine(p *Paragraph, runs []Run, boxes []*formula.Box, f fit, body *TextBody) lineBox {
	var lb lineBox
	depth := 0.0
	n := len(runs)
	for k := range runs {
		if runs[k].Break && k > 0 {
			n = k
			break
		}
	}
	for k := range n {
		if k < len(boxes) && boxes[k] != nil {
			continue
		}
		ts := b.runLineBox(p, runs, k, f, body)
		lb.height = max(lb.height, ts.height)
		depth = max(depth, ts.height-ts.ascent)
		lb.text = max(lb.text, ts.text)
	}
	lb.ascent = lb.height - depth
	for k := range min(n, len(boxes)) {
		if fb := boxes[k]; fb != nil {
			below := max(float64(lb.height-lb.ascent), fb.Descent)
			lb.ascent = max(lb.ascent, fb.Ascent)
			lb.height = float64(lb.ascent + below)
		}
	}
	return lb
}

// impressFieldPitch returns how far below the line before Impress sets a
// line that a wrapped text field continues on, in a paragraph of line box
// lb: the line's ascent, the pitch less the room below the baseline.
// Impress lays a field out as one portion and advances its inner lines by
// their ascent (EditEngine); a hyperlink is a field.
//
// # Corpus evidence
//
//   - libreoffice/odp: sd/tdf148966-withflag.odp and
//     sd/tdf148966-withoutflag.odp set the second line of a wrapped 44
//     point hyperlink 44.0 points below its first, the next text's lines
//     52.78 apart, under font-independent line spacing.
//   - probe, odp: hyperlinks of Liberation Sans 44 and 20 wrapping on two
//     and four lines, single spaced, step 39.83 and 18.12 points, the
//     face's ascent, where the lines after them step 49.21 and 22.30; at
//     150% 64.43 where the lines step 73.82, at a fixed 2 cm 47.31 where
//     they step 56.69. A line that begins inside a field set after small
//     text steps the same; two fields in a row step so throughout.
func impressFieldPitch(lb lineBox) float64 {
	return lb.ascent
}

// rowStyle returns the style of the box that holds a row of runs of the
// embedding e in the paragraph of block style ps: an isolate (UAX #9,
// X5a and X5b; CSS Writing Modes 4, 2.2) left to right for
// [EmbedLeftToRight], right to left for [EmbedRightToLeft], in the
// paragraph's font, size and line height, with nothing of the initial
// style's that paints or decorates (no background, no text decoration,
// no text effect or paint), so that its runs draw as they would outside
// it.
//
// A right-to-left row is an isolate, not an embedding: the numbers and
// neutrals after it take the direction of the text before it, and two
// rows that a left-to-right row parts keep the paragraph's order.
//
// # Corpus evidence
//
//   - probe, pptx: pptbidi6-runs.pptx, printed by PowerPoint for the web
//     at 16:44 UTC on 6 December 2026, lays an en-US "A ", a he-IL
//     "שלום" and an en-US " 2026 abc" of a left-to-right paragraph as
//     "A שלום 2026 abc", the space after the Hebrew at its right; an
//     embedding gives that space and the number the Hebrew's direction
//     ("A  שלום2026 abc").
func rowStyle(ps *css.Style, e Embedding) *css.Style {
	st := css.Initial()
	st.Display = css.Inline
	st.Direction, st.UnicodeBidi = css.LTR, css.Isolate
	if e == EmbedRightToLeft {
		st.Direction = css.RTL
	}
	st.WhiteSpace = ps.WhiteSpace
	st.OverflowWrap = ps.OverflowWrap
	st.LineRule = ps.LineRule
	st.LineHeight = ps.LineHeight
	st.TabSize = ps.TabSize
	st.FontFamilies = ps.FontFamilies
	st.FontSize = ps.FontSize
	st.Color = ps.Color
	return st
}

// powerPointKeepsInWord reports whether the runs of doc keep a closing
// bracket, a solidus, a question or an exclamation mark or an ellipsis
// with the character after it ([css.Office.KeepInWord]): under PowerPoint's rules,
// which break a line inside a word only after a hyphen, or where the line
// ends when no other opportunity is left; Impress breaks where UAX #14
// does.
//
// # Corpus evidence
//
//   - openxmlsdk/pptx: v2FxTestFiles/presentation's
//     AutoShapes_3D_Bevel_Circle_Shadow_Offset_Diagonal_ and
//     AutoShapes_3D_Bevel_Riblet_Reflection_full_ print their titles
//     "(Circle)+Shadow(Outer_Diagonal" and "(3D_Bevel(Riblet)+Reflection(full,8"
//     whole on their lines, moved down a line where they do not fit,
//     though UAX #14 breaks between ")" and "+".
//   - probe, pptx: in 70-point Calibri 18 boxes, "aaaa/bbbb/cccc" prints
//     "aaaa/bbb" and "b/cccc", "aaaa?bbbb!cccc" "aaaa?bb" and "bb!cccc",
//     "aaaa(bb)(cccc" "aaaa(bb)(" and "cccc", each broken where the line
//     ends, and "aaaa-bbbb-cccc" breaks after each hyphen.
//   - probe, pptx: in the same boxes "aaaa}bbbb}cccc" prints "aaaa}bbb"
//     and "b}cccc", "aaaa…bbbb…cc" "aaaa…bb" and "bb…cc", where
//     "aaaa—bbbb—cc" breaks after the first em dash; ";", ":", ">", "&",
//     "%" between digits and straight quotes break only where the line
//     ends, as UAX #14 has them.
func powerPointKeepsInWord(doc *Document) bool {
	return doc != nil && doc.Fallback != text.FallbackLibreOffice
}

// powerPointClusterAlone reports whether the runs of doc set a character
// too wide for its line alone on the line ([css.Office.ClusterAlone]):
// under PowerPoint's rules, which break a line between any two characters
// when not even one fits; Impress lets the word overflow.
//
// # Corpus evidence
//
//   - openxmlsdk/pptx: O14ISOStrict/PowerPoint's
//     marR51206400_mainLvl2ppr_MarginRightLevel2Maximum, whose second
//     paragraph's right margin leaves its lines no room, prints that
//     paragraph one character a line, each space after its character.
func powerPointClusterAlone(doc *Document) bool {
	return doc != nil && doc.Fallback != text.FallbackLibreOffice
}

// powerPointFloorsAdvances reports whether the runs of doc floor at zero
// each glyph's advance once their letter spacing is added
// ([css.Office.NonNegativeAdvance]): under PowerPoint's rules, whose
// negative spacing (ECMA-376 Part 1, 21.1.2.3.9 rPr spc) never sets a
// glyph left of the one before it; Impress moves it back by the spacing.
//
// # Corpus evidence
//
//   - probe, pptx: "ABCDE iiii WWWW" in Calibri 18 at spc -2, -5, -10 and
//     -20 points prints each glyph's advance plus the spacing, at least 0,
//     on PowerPoint's 0.72-point grid: at -5 the spaces and each "i" take
//     no room, at -10 every glyph but W, at -20 every glyph.
//   - openxmlsdk/pptx: O14ISOStrict/PowerPoint/spc-400000_rPr_CharacterSpacingMinimum
//     prints its run at -4000 points as glyphs set on one another.
func powerPointFloorsAdvances(doc *Document) bool {
	return doc != nil && doc.Fallback != text.FallbackLibreOffice
}

// powerPointZigzagWave reports whether the runs of doc draw a wavy
// underline (ECMA-376 Part 1, 20.1.10.82 ST_TextUnderlineType wavy) as a
// filled zigzag strip ([css.Office.ZigzagWave]): under PowerPoint's
// rules; Impress strokes a wave.
//
// # Corpus evidence
//
//   - probe, pptx: Calibri 12, 18, 36 and 54 point runs underlined wavy
//     print a strip of 0.72, 1.44, 2.16 and 3.6 points zigzagging over a
//     band of twice that, 0.67, 1.32, 2.66 and 3.2 points below the
//     baseline.
func powerPointZigzagWave(doc *Document) bool {
	return doc != nil && doc.Fallback != text.FallbackLibreOffice
}

// powerPointDropsLigatures reports whether the runs of doc leave out the
// face's common ligatures (CSS Fonts 4, 6.4 font-variant-ligatures
// no-common-ligatures): under PowerPoint's rules, which print "fi", "ft"
// and "tt" as their letters whatever the face holds; Impress draws the
// face's ligatures.
//
// # Corpus evidence
//
//   - litho/pptx, libreoffice/pptx, openxmlsdk/pptx, poi/pptx: none of
//     the 681 PowerPoint references maps a glyph to two letters or more
//     in its ToUnicode maps, 95 of the 171 that carry such maps holding
//     "fi", "ff", "fl", "ft", "ti", "tf" or "tt" in their text.
//   - litho/pptx: size-letter-portrait's Calibri title "Content on
//     Portrait letter" sets "letter" 97.44 points wide, the six letters'
//     advances, and breaks before it; Carlito's "tt" ligature set it 96.39
//     wide and kept it on the first line, 0.36 point inside the box.
func powerPointDropsLigatures(doc *Document) bool {
	return doc != nil && doc.Fallback != text.FallbackLibreOffice
}

// powerPointClampsIndent reports whether the first line of a paragraph
// that its indent would start left of the text rectangle starts at the
// rectangle's edge, the other lines keeping their margin: under
// PowerPoint's rules, which take the excess off the indent of a paragraph
// without a bullet and move a bulleted first line right by it, its bullet
// at the edge and its text as far past the bullet as the indent puts it.
// Impress pushes the whole paragraph right by the excess instead.
//
// # Corpus evidence
//
//   - openxmlsdk/pptx: O14ISOStrict/PowerPoint/indent-51206400_mainLvl2ppr_IndentLevel2Minimum.pptx's
//     second paragraph, no bullet, margin 36 points and indent -4,032,
//     prints its first line at the box's left inset and wraps the rest at
//     the 36-point margin within the box.
//   - libreoffice/pptx: sd/bullet-indent.pptx's third paragraph, a bullet,
//     margin 0 and indent -25.5 points, prints its bullet at the box's
//     left inset and its text 25.5 points in.
//   - probe, pptx: PowerPoint for the web prints a three-line Calibri 18
//     paragraph with an Arial bullet in a box of 7.2-point insets at
//     margin 0 and indent -25.5, margin 36 and indent -100, margin 36 and
//     indent -4,032: the bullet at the inset (79.25), the first line's
//     text 25.5, 100 and 4,034 points past it, the other lines at the
//     margin (79.25, 115.25); without a bullet the first line at the inset
//     and the others at the margin.
func powerPointClampsIndent(doc *Document) bool {
	return doc != nil && doc.Fallback != text.FallbackLibreOffice
}

// powerPointUnwrapsEmptyRect reports whether the text of doc whose
// geometry's text rectangle has no length along its lines (ECMA-376 Part
// 1, 20.1.9.22 rect, l equal to r) is laid out on unwrapped lines: under
// PowerPoint's rules, which then set each paragraph on one line from the
// rectangle's start, where a rectangle that its insets or margins alone
// leave no room still breaks between characters (powerPointClusterAlone).
//
// # Corpus evidence
//
//   - openxmlsdk/pptx: O14ISOStrict/Graphics/5.9.3.7_unfinished_.pptx's
//     "Blah" point, whose custom triangle states the text rectangle 0 0
//     0 0: PowerPoint prints "Blah" as one word at the rectangle's corner.
func powerPointUnwrapsEmptyRect(doc *Document) bool {
	return doc != nil && doc.Fallback != text.FallbackLibreOffice
}

// powerPointLinesOutside reports whether the lines of doc that follow a
// text warp's path stand on its outer side, each on its own curve
// ([officefx.Warp.LinesOutside]): under PowerPoint's rules; Impress sets
// every line on the path's points.
//
// # Corpus evidence
//
//   - libreoffice/pptx: oox/tdf125582_TextOnCircle.pptx prints its two
//     lines on textCircle with the second on the circle and the first
//     43.6 points outside it, its glyphs 0.91 to 0.94 of their advances
//     apart on both baselines; sd/tdf125573_FontWorkScaleX.pptx prints
//     its first line on textArchDown and its second below it, the glyphs
//     of each about their advances apart.
func powerPointLinesOutside(doc *Document) bool {
	return doc != nil && doc.Fallback != text.FallbackLibreOffice
}

// pctLine returns the length a percentage spacing before or after a
// paragraph whose largest size is size takes its share of: a single line
// of that size, 1.2 times it, where ECMA-376 Part 1, 21.1.2.2.11 spcPct
// names the text size, as PowerPoint spaces a PresentationML paragraph.
//
// # Corpus evidence
//
//   - libreoffice/pptx: sd/n778859.pptx's 18-point paragraphs with a
//     spacing before of 20% print 25.95 points apart, 21.6 plus 20% of it.
//   - openxmlsdk/pptx: v2FxTestFiles/presentation/Text_200chars.pptx's
//     32-point paragraphs with a spacing before of 20% print 7.9 points
//     more apart than their lines.
func pctLine(size float64) float64 {
	return float64(size * fixedLineFactor)
}

// maxTabStops caps a paragraph's tab stops. Anti-DoS guard, not
// spec-mandated: DrawingML stops at 32 (21.1.2.2.13 tabLst).
const maxTabStops = 64

// sortStops sorts tab stops by position, insertion sort over a short
// list.
func sortStops(s []css.TabStop) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j].Pos < s[j-1].Pos; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

// hasText reports whether runs hold a character to draw: Impress draws
// no bullet on an empty paragraph.
func hasText(runs []Run) bool {
	for _, r := range runs {
		if !r.Break && (r.Text != "" || r.Field != FieldNone) {
			return true
		}
	}
	return false
}

// fieldText returns what the run r shows: its field's value on the slide
// being drawn, else its text (ECMA-376 Part 1, 21.1.2.3.6 fld; ODF 1.3
// Part 3, 7.3).
func (b *builder) fieldText(r *Run) string {
	switch r.Field {
	case FieldSlideNumber:
		return strconv.Itoa(b.number)
	case FieldSlideCount:
		return strconv.Itoa(b.count)
	case FieldDate, FieldTime:
		if !b.opts.PrintDate.IsZero() {
			return b.dateText(r)
		}
	case FieldSlideName:
		if b.slide != nil {
			return b.slide.Name
		}
		return ""
	case FieldTitle:
		return b.doc.Meta.Title
	case FieldAuthor:
		return b.doc.Meta.Author
	case FieldNone:
	}
	return r.Text
}

// The number formats a date and a time field show without one of their
// own, as Impress prints them: the month, day and year of the date, the
// hours, minutes and seconds of the time on a 12-hour clock.
//
// # Corpus evidence
//
//   - probe, odp: a text:date and a text:time without a data style print
//     11/8/26 and 11:05:48 AM.
const (
	defaultDateFormat = "M/D/YY"
	defaultTimeFormat = "HH:MM:SS AM/PM"
)

// dateText returns the print date as the date or time field r shows it,
// through its number format, else the kind's default.
func (b *builder) dateText(r *Run) string {
	code := r.Format
	if code == "" {
		code = defaultDateFormat
		if r.Field == FieldTime {
			code = defaultTimeFormat
		}
	}
	f, err := numfmt.Parse(code)
	if err != nil {
		b.warn(warn.ValueFormatUnsupported, warn.Approximated, "the field format "+quote(code)+" is not understood; the default one shows")
		if r.Field == FieldTime {
			f, err = numfmt.Parse(defaultTimeFormat)
		} else {
			f, err = numfmt.Parse(defaultDateFormat)
		}
		if err != nil {
			return r.Text
		}
	}
	// A field of a deck and a run that state no language writes the names
	// of the conversion's locale (office.FieldLocale), as its format
	// writes the locale's order and separators; a reader may name the
	// locale itself (Run.Locale).
	loc := r.Locale
	if loc == "" {
		loc = office.FieldLocale(b.opts.Locale, cmp.Or(r.Style.Lang, b.doc.Meta.Lang))
	}
	f = f.WithLocale(loc)
	// The serial number of the print date's wall clock, days since the
	// spreadsheet epoch, 30 December 1899.
	d := b.opts.PrintDate
	day := time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, time.UTC)
	serial := math.Floor(day.Sub(time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC)).Hours()/24+0.5) +
		float64(d.Hour()*3600+d.Minute()*60+d.Second())/86400
	return f.Apply(numfmt.Value{Kind: numfmt.Number, Number: serial}).Text
}

// quote returns s quoted for a warning, shortened.
func quote(s string) string {
	if utf8.RuneCountInString(s) > 64 {
		s = string([]rune(s)[:64]) + "…"
	}
	return strconv.Quote(s)
}

// groupFits returns the scaling of each shrink group of the shapes, the
// smallest any AutofitShrink body of the group needs in its own text
// rectangle, as Impress fits the text of a SmartArt diagram with one
// scale (TextBody.ShrinkGroup).
func (b *builder) groupFits(shapes []*Shape) map[int]fit {
	var out map[int]fit
	var walk func(shapes []*Shape, depth int)
	walk = func(shapes []*Shape, depth int) {
		for _, s := range shapes {
			if s == nil || !finite(s.Box) || depth > maxGroupDepth || b.ctx.Err() != nil {
				continue
			}
			if s.Kind == KindGroup {
				child := s.Child
				if !usable(child) {
					child = s.Box
				}
				sx, sy := s.Box.Width/child.Width, s.Box.Height/child.Height
				kids := make([]*Shape, 0, len(s.Kids))
				for _, k := range s.Kids {
					if k == nil {
						continue
					}
					kk := *k
					kk.Box = kidBox(k, child, s.Box, sx, sy)
					kids = append(kids, &kk)
				}
				walk(kids, depth+1)
				continue
			}
			t := s.Text
			if s.Kind != KindGeometry || t == nil || t.ShrinkGroup == 0 || t.Autofit != AutofitShrink || len(t.Paragraphs) == 0 {
				continue
			}
			inner := b.insetRect(shape.TextRect(s.Geometry, s.Box), t.Insets)
			w, h := inner.Width, inner.Height
			if t.Vertical.Vertical() {
				w, h = h, w
			}
			f := b.fitBody(t, w, h)
			if out == nil {
				out = map[int]fit{}
			}
			if g, ok := out[t.ShrinkGroup]; !ok || f.font < g.font || (f.font == g.font && f.spacing < g.spacing) {
				out[t.ShrinkGroup] = f
			}
		}
	}
	walk(shapes, 0)
	return out
}

// formulaBoxes returns the formulas of runs laid out at the font scale
// k, by run, nil for a run that draws no formula; nil when no run does.
// A formula that does not lay out is drawn as its text.
func (b *builder) formulaBoxes(runs []Run, k float64) []*formula.Box {
	var out []*formula.Box
	for i := range runs {
		r := &runs[i]
		if r.Formula == nil {
			continue
		}
		if b.formulas == nil {
			b.formulas = formula.NewSetter(b.fonts, b.opts.Logger)
		}
		st := r.Formula.Style()
		st.Size = scaledSize(st.Size, k)
		st.Lang = b.textStyle(&r.Style, k).Lang
		box, err := r.Formula.Layout(b.ctx, b.formulas, st)
		if err != nil {
			if b.ctx.Err() == nil {
				b.warn(warn.ContentUnsupported, warn.Approximated, "an equation is drawn as its plain text: "+err.Error())
			}
			continue
		}
		for _, w := range box.Warnings {
			b.warn(w.Code, w.Effect, w.Message)
		}
		if out == nil {
			out = make([]*formula.Box, len(runs))
		}
		out[i] = box
	}
	return out
}

// formulaNode returns the replaced box of the formula run r, styled is,
// laid out as box: on its line by its own baseline, a Formula structure
// element whose alternate description is the formula's (ISO 32000-1,
// 14.8.4.5).
func formulaNode(r *Run, is *css.Style, box *formula.Box) *layout.Node {
	node := &layout.Node{Kind: layout.Replaced, Style: is, Lang: r.Style.Lang, Role: "Formula", Alt: r.Formula.AltText()}
	if box.Width > 0 && box.Ascent+box.Descent > 0 {
		node.Picture = &layout.Picture{
			Width: box.Width, Height: box.Ascent + box.Descent, NoRatio: true,
			HasBaseline: true, Baseline: box.Ascent,
			Vector: func(_ context.Context, rect typeset.Rect) []typeset.Fragment {
				return box.Draw(rect.X, float64(rect.Y+box.Ascent))
			},
		}
	}
	return node
}

// singleUnderline is the font size over the thickness of the fill of a
// single underline that PowerPoint strokes a line around (ECMA-376 Part
// 1, 21.1.2.3 uLn).
//
// # Corpus evidence
//
//   - probe, pptx: 32 point runs underlined single print a 2.2 point
//     line; with a 3 point uLn, a 5 point line in the uLn's colour over
//     a uFill; heavy with a 1 point uLn, 4.3 points, the uFill's colour
//     inside a band of the uLn's on either edge.
const singleUnderline = 15
