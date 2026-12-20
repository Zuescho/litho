package xlsx

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/effect"
	"github.com/gotenberg/litho/pkg/internal/intconv"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/officeface"
	"github.com/gotenberg/litho/pkg/internal/officefx"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// maxShapeRunes caps the characters of one shape's text. Anti-DoS guard,
// not spec-mandated: a text box holds a few paragraphs.
const maxShapeRunes = 8192

// The defaults of a shape's text body (ECMA-376 Part 1, 21.1.2.1.1
// bodyPr: insets of 0.1 inch left and right and 0.05 inch top and bottom;
// 21.1.2.3.9 rPr: a size of 18 points the spreadsheet application
// replaces by 11, Excel's and LibreOffice's text box default).
const (
	shapeInsetLR   = 7.2
	shapeInsetTB   = 3.6
	shapeTextSize  = 11.0
	maxShapeTextPt = 400.0
)

// shapeText is the text body of a shape (ECMA-376 Part 1, 20.5.2.31
// txBody): its paragraphs, insets, vertical anchoring and wrapping.
type shapeText struct {
	paras  []shapePara
	insets [4]float64
	// anchor is the bodyPr anchor: "t", "ctr" or "b".
	anchor string
	wrap   bool
	// upright keeps the text horizontal when the shape turns (bodyPr
	// upright).
	upright bool
	// clips keeps the text within the shape's box: bodyPr vertOverflow
	// or horzOverflow clip, or ellipsis, which litho draws as a clip. By
	// default text that does not fit its box runs past it.
	clips bool
	// vert is the direction of the text's lines ([textVertical]).
	vert textVertical
	// scene is the text's own 3-D scene (bodyPr scene3d), nil for none or
	// a camera that is not parallel.
	scene *shape.Scene
	// index is where its paragraphs sit ([textIndex]); reach is how far
	// past its lines' box a paragraph draws, banded set when that is
	// bounded ([shapeText.pad]).
	index  indexed
	reach  float64
	banded bool
}

// shapePara is one paragraph of a shape's text with its alignment, "l",
// "ctr", "r" or "just", and the paint of each of its runs.
type shapePara struct {
	runs  []text.Run
	paint []runPaint
	// painted is set when a run's paint strokes its glyphs or draws
	// effects under them.
	painted bool
	// under marks the runs of a single underline, nil when none is.
	under []bool
	align string
	size  float64
}

// runPaint is how a run of a shape's text paints its glyphs besides
// filling them in its colour (ECMA-376 Part 1, 21.1.2.3.9 rPr): unfilled
// (20.1.8.44 noFill) or filled with a gradient or a pattern (20.1.8.33
// gradFill, 20.1.8.47 pattFill), the line its glyph outlines are stroked
// with (20.1.2.2.24 ln), solid or a gradient, and the effects drawn under
// them (20.1.8.26 effectLst). The zero value fills the glyphs alone.
type runPaint struct {
	noFill bool
	// circle marks a fill of a circle path gradient (20.1.10.67
	// ST_PathShadeType circle), drawn as Excel prints it ([circleOverRun]).
	circle bool
	// fill, when set, fills the glyph outlines instead of the run's
	// colour: a gradient or a pattern.
	fill *shape.Paint
	// line strokes the outlines when its width is positive; grad, when
	// set, paints it instead of its colour.
	line shape.Line
	grad *ooxml.Gradient
	// fx are the run's effects, nil for none.
	fx *css.OfficeEffects
}

// stroked reports a paint that strokes the glyph outlines.
func (p runPaint) stroked() bool { return p.line.Width > 0 }

// drawn reports a paint that draws more than the glyphs' fill.
func (p runPaint) drawn() bool { return p.stroked() || p.fx != nil || p.fill != nil }

// shapeTextOf reads a shape's text body, nil when it holds no text: the
// runs, fields and breaks of its paragraphs, each run in its rPr face,
// size, weight, slant and solid colour over the shape style's font
// reference (ECMA-376 Part 1, 20.1.4.2.10 fontRef), the theme's minor
// font when the run names none.
func (r *reader) shapeTextOf(tb, style *ooxml.Element) *shapeText {
	if tb == nil || tb.Find(ooxml.NSA, "t") == nil {
		return nil
	}
	st := &shapeText{insets: [4]float64{shapeInsetTB, shapeInsetLR, shapeInsetTB, shapeInsetLR}, anchor: "t", wrap: true}
	body := tb.Child(ooxml.NSA, "bodyPr")
	for side, name := range [4]string{"tIns", "rIns", "bIns", "lIns"} {
		if v, ok := ooxml.EMU(attr(body, name)); ok {
			st.insets[side] = max(0, v)
		}
	}
	if a := attr(body, "anchor"); a == "ctr" || a == "b" {
		st.anchor = a
	}
	st.wrap = attr(body, "wrap") != "none"
	st.upright = boolAttr(body, "upright")
	for _, name := range [2]string{"vertOverflow", "horzOverflow"} {
		if v := attr(body, name); v == "clip" || v == "ellipsis" {
			st.clips = true
		}
	}
	st.vert = r.textVerticalOf(attr(body, "vert"))
	st.scene = r.textScene3D(body)
	base := text.Style{Families: r.themeFont("+mn-lt"), Size: shapeTextSize, Color: typeset.Color{A: 1}}
	if fr := style.Child(ooxml.NSA, "fontRef"); fr != nil {
		if c, ok := ooxml.SchemeColor(fr, r.theme); ok {
			base.Color = typesetColor(c)
		}
		if attr(fr, "idx") == "major" {
			base.Families = r.themeFont("+mj-lt")
		}
	}
	lst := tb.Child(ooxml.NSA, "lstStyle")
	n := 0
paras:
	for _, p := range tb.Kids() {
		if !p.Is(ooxml.NSA, "p") {
			continue
		}
		pPr := p.Child(ooxml.NSA, "pPr")
		level := levelStyle(lst, attr(pPr, "lvl"))
		para := shapePara{align: attr(pPr, "algn"), size: base.Size}
		if para.align == "" {
			para.align = attr(level, "algn")
		}
		base := r.runStyle(level.Child(ooxml.NSA, "defRPr"), base)
		endStyle := r.runStyle(p.Child(ooxml.NSA, "endParaRPr"), base)
		para.size = endStyle.Size
		for _, k := range p.Kids() {
			var s string
			switch {
			case k.Is(ooxml.NSA, "r"), k.Is(ooxml.NSA, "fld"):
				s = textOf(k.Child(ooxml.NSA, "t"))
			case k.Is(ooxml.NSA, "br"):
				s = "\n"
			default:
				continue
			}
			if n += utf8.RuneCountInString(s); n > maxShapeRunes {
				break paras
			}
			rPr := k.Child(ooxml.NSA, "rPr")
			para.runs = append(para.runs, text.Run{Text: s, Style: r.runStyle(rPr, base)})
			paint := r.runPaint(rPr, level.Child(ooxml.NSA, "defRPr"))
			para.paint = append(para.paint, paint)
			para.painted = para.painted || paint.drawn()
			if underlined(rPr, level.Child(ooxml.NSA, "defRPr")) {
				if para.under == nil {
					para.under = make([]bool, len(para.runs)-1, len(para.runs))
				}
				para.under = append(para.under, true)
			} else if para.under != nil {
				para.under = append(para.under, false)
			}
		}
		st.paras = append(st.paras, para)
	}
	if len(st.paras) > maxIndexedParagraphs {
		// Too many paragraphs to index: the text keeps to its box, laid
		// out whole on each page that shows it.
		st.clips = true
	}
	st.reach, st.banded = st.pad()
	return st
}

// textVertical is the direction a shape's text runs in (ECMA-376 Part
// 1, 21.1.2.1.1 bodyPr vert, 20.1.10.83 ST_TextVerticalType).
type textVertical uint8

const (
	// textHorizontal sets the lines across the shape, stacked down it.
	textHorizontal textVertical = iota
	// textDown turns the text a quarter turn clockwise: the lines read
	// down the shape and stack from its right side leftwards (vert, and
	// eaVert, whose East Asian letters Excel sets upright where litho
	// turns them with the rest).
	textDown
	// textUp turns the text a quarter turn counter-clockwise: the lines
	// read up the shape and stack from its left side rightwards (vert270).
	textUp
)

// textVerticalOf reads a text body's vert. The stacked kinds
// (wordArtVert, wordArtVertRtl) and mongolianVert, which no corpus
// workbook holds, are set horizontal, with a warning.
func (r *reader) textVerticalOf(v string) textVertical {
	switch v {
	case "vert", "eaVert":
		return textDown
	case "vert270":
		return textUp
	case "wordArtVert", "wordArtVertRtl", "mongolianVert":
		r.warn(warn.ContentUnsupported, warn.Approximated, fmt.Sprintf("a drawing's %s text is set horizontal", v))
	}
	return textHorizontal
}

// turned returns, for text running in the direction v in box, the box
// the lines lay out in, their insets in it, and the transform that sets
// that box onto box: the lines of turned text are as long as box is high
// and stack across its width, each inset staying on its side of the shape
// as Excel keeps them; ok is false for horizontal text.
//
// # Corpus evidence
//
//   - litho/xlsx: shapes_textboxes.xlsx prints in Excel its vert text box
//     "Vertical text box", Calibri 14 at the page's 0.7615 scale, centred,
//     turned clockwise: the first line reads down from 2.78 points under
//     the box's top (its top inset, 3.6 scaled, 2.74) and its baseline
//     stands 308.38 points across, the two lines' block centred on the
//     box's middle at 305.46 with the first on the right (308.33 by the
//     face's ascent and descent).
//   - libreoffice/xlsx: sc/tdf141644.xlsx prints in Excel its vert270
//     text "Textdir: 270 deg" turned counter-clockwise, read upwards.
func (v textVertical) turned(box typeset.Rect, ins [4]float64) (lay typeset.Rect, in [4]float64, m typeset.Matrix, ok bool) {
	lay = typeset.Rect{Width: box.Height, Height: box.Width}
	switch v {
	case textDown:
		in[css.Top], in[css.Right], in[css.Bottom], in[css.Left] = ins[css.Right], ins[css.Bottom], ins[css.Left], ins[css.Top]
		return lay, in, typeset.Matrix{A: 0, B: 1, C: -1, D: 0, E: box.X + box.Width, F: box.Y}, true
	case textUp:
		in[css.Top], in[css.Right], in[css.Bottom], in[css.Left] = ins[css.Left], ins[css.Top], ins[css.Right], ins[css.Bottom]
		return lay, in, typeset.Matrix{A: 0, B: -1, C: 1, D: 0, E: box.X, F: box.Y + box.Height}, true
	case textHorizontal:
	}
	return box, ins, typeset.Matrix{}, false
}

// underlined reports whether a run of the properties pr, over the
// defaults def of its paragraph's level, is underlined with a single line
// (ECMA-376 Part 1, 21.1.2.3.9 rPr u, 20.1.10.82 ST_TextUnderlineType
// sng), the nearest of the two that states u deciding.
func underlined(pr, def *ooxml.Element) bool {
	for _, e := range [2]*ooxml.Element{pr, def} {
		if v, ok := e.Attr("u"); ok {
			return v == "sng"
		}
	}
	return false
}

// levelStyle returns the paragraph properties the text body's list style
// lst gives a paragraph of level lvl (ECMA-376 Part 1, 21.1.2.4, lstStyle
// and lvl1pPr to lvl9pPr; 21.1.2.2.7, pPr lvl, 0 to 8, 0 when absent): their alignment and their defRPr run properties stand under
// the paragraph's own. nil when the list style sets none.
//
// # Corpus evidence
//
//   - poi/xlsx: 57826.xlsx prints the text "test ok" of a text box whose
//     list style's lvl1pPr is centred with a defRPr in Arial centred in
//     the box, in Arial.
func levelStyle(lst *ooxml.Element, lvl string) *ooxml.Element {
	n, err := intconv.Atoi(strings.TrimSpace(lvl))
	if err != nil || n < 0 || n > 8 {
		n = 0
	}
	return lst.Child(ooxml.NSA, "lvl"+strconv.Itoa(n+1)+"pPr")
}

// themeFont returns the face a DrawingML typeface names: the theme's
// minor or major Latin font for +mn-lt and +mj-lt, the name itself
// otherwise.
func (r *reader) themeFont(name string) []string {
	switch name {
	case "+mn-lt", "+mn-ea", "+mn-cs":
		if r.theme != nil && r.theme.Minor.Latin != "" {
			return []string{r.theme.Minor.Latin}
		}
		return []string{"Calibri"}
	case "+mj-lt", "+mj-ea", "+mj-cs":
		if r.theme != nil && r.theme.Major.Latin != "" {
			return []string{r.theme.Major.Latin}
		}
		return []string{"Calibri Light"}
	}
	return []string{name}
}

// runStyle applies a DrawingML run's properties (ECMA-376 Part 1,
// 21.1.2.3.9 rPr: sz in hundredths of a point, b, i, a solid fill, the
// latin typeface) over base.
func (r *reader) runStyle(pr *ooxml.Element, base text.Style) text.Style {
	s := base
	if pr == nil {
		return s
	}
	if v, err := intconv.Atoi(strings.TrimSpace(attr(pr, "sz"))); err == nil && v > 0 {
		s.Size = min(float64(v)/100, maxShapeTextPt)
	}
	if v, ok := pr.Attr("b"); ok {
		s.Weight = 400
		if ooxml.OnOff(v, true) {
			s.Weight = 700
		}
	}
	if v, ok := pr.Attr("i"); ok {
		s.Italic = ooxml.OnOff(v, true)
	}
	if f := pr.Child(ooxml.NSA, "solidFill"); f != nil {
		if c, ok := ooxml.SchemeColor(f, r.theme); ok {
			s.Color = typesetColor(c)
		}
	}
	if l := attr(pr.Child(ooxml.NSA, "latin"), "typeface"); l != "" {
		s.Families = r.themeFont(l)
	}
	return s
}

// runPaint reads how a run's properties pr, over the defaults def of its
// paragraph's level, paint its glyphs besides their fill: the fill of
// the nearest of the two that states one, unfilled (20.1.8.44 noFill) or
// filled with a gradient or a pattern ([reader.glyphFill]), and the line
// of the nearest of the two that states one (20.1.2.2.24 ln), at its
// width, preset dash, cap and join, in its solid colour or its gradient
// (20.1.8.33 gradFill). A line of no fill or no colour strokes nothing.
//
// # Corpus evidence
//
//   - openxmlsdk/xlsx: O14ISOStrict/Graphics/3DRotation-O12-XL-OartTextEffects
//     prints in Excel fifteen WordArt runs filled at a 15 % tint of
//     accent 6 inside their 2.5 pt gradient line, dark orange at the
//     bottom and light at the top; litho drew the near-white fill alone.
func (r *reader) runPaint(pr, def *ooxml.Element) runPaint {
	var p runPaint
	for _, e := range [2]*ooxml.Element{pr, def} {
		if e.Child(ooxml.NSA, "noFill") != nil {
			p.noFill = true
		}
		if e.Child(ooxml.NSA, "solidFill") != nil || e.Child(ooxml.NSA, "gradFill") != nil || e.Child(ooxml.NSA, "noFill") != nil ||
			e.Child(ooxml.NSA, "pattFill") != nil || e.Child(ooxml.NSA, "blipFill") != nil || e.Child(ooxml.NSA, "grpFill") != nil {
			p.fill = r.glyphFill(e)
			kind, _ := e.Child(ooxml.NSA, "gradFill").Child(ooxml.NSA, "path").Attr("path")
			p.circle = p.fill != nil && p.fill.Kind == shape.PaintGradient && p.fill.Radial && kind == "circle"
			break
		}
	}
	for _, e := range [2]*ooxml.Element{pr, def} {
		if e.Child(ooxml.NSA, "ln") == nil {
			continue
		}
		st := ooxml.ParseShapeStyle(e, nil, r.theme)
		if st.Line == nil || !numeric.PositiveFinite(st.LineWidth) {
			break
		}
		w := min(st.LineWidth, maxRunLine)
		p.line = shape.Line{Width: w, Color: typesetColor(*st.Line), Dash: shape.PresetDash(st.Dash, w), Cap: st.Cap, Join: st.Join}
		p.grad = st.LineGradient
		break
	}
	p.fx = r.runEffects(pr, def)
	return p
}

// glyphFill returns the paint the run properties e fill a run's glyph
// outlines with when they state a gradient or a pattern (ECMA-376 Part
// 1, 20.1.8.33 gradFill, 20.1.8.47 pattFill), nil for any other fill: a
// picture fill (20.1.8.14 blipFill) is drawn in the run's colour, with a
// warning. The paint lies over the run's box ([runPaint.overGlyphs]); the
// text itself stays, invisible, under the outlines that show it.
//
// # Corpus evidence
//
//   - litho/pptx: text-fill-effects prints in PowerPoint a run of a
//     gradient fill as its glyph outlines filled with a shading over text
//     painted invisible; no Excel print of the corpora fills a drawing's
//     text with a gradient or a pattern.
func (r *reader) glyphFill(e *ooxml.Element) *shape.Paint {
	if e.Child(ooxml.NSA, "blipFill") != nil {
		r.warn(warn.ContentUnsupported, warn.Approximated, "a picture filling a drawing's text is drawn in the text's colour")
		return nil
	}
	if e.Child(ooxml.NSA, "gradFill") == nil && e.Child(ooxml.NSA, "pattFill") == nil {
		return nil
	}
	st := ooxml.ParseShapeStyle(e, nil, r.theme)
	switch {
	case st.Gradient != nil:
		g := st.Gradient
		return &shape.Paint{Kind: shape.PaintGradient, Stops: g.Stops, Angle: g.Angle, Radial: g.Radial, Rect: g.Rect}
	case st.Pattern != "" && st.Fill != nil && st.PatternBg != nil:
		return &shape.Paint{Kind: shape.PaintPattern, Pattern: st.Pattern, Color: typesetColor(*st.Fill), Background: typesetColor(*st.PatternBg)}
	}
	return nil
}

// runEffects reads the effects of a run whose properties are pr, over the
// defaults def of its paragraph's level: the effect list of the nearest
// of the two that states one (ECMA-376 Part 1, 21.1.2.3.9 rPr,
// 20.1.8.26 effectLst; an empty list means none, an effect container,
// 20.1.8.25 effectDag, is left out whole). Its outer shadow, glow and
// reflection are drawn under the glyphs by Word's rules for a run's
// ([officefx.Under]), as Excel's drawings take Word's; the members a run
// does not draw by them are left out with a warning. nil when the run
// draws none.
//
// # Corpus evidence
//
//   - openxmlsdk/xlsx: O14ISOStrict/Graphics/3DRotation-O12-XL-OartTextEffects
//     prints in Excel its flat WordArt run, "Some Text" in 54 pt bold
//     inside a 2.5 pt line, over the soft mask of a black shadow at 33 %
//     (blurRad 4 pt, dist 3.15 pt down) drawn from the glyphs and their
//     line as they paint: the mask's alpha sums to 0.328 of their ink.
//     A Gaussian of the run's glyphs moved down fits it best at 2.69 pt
//     and a deviation of 1.00 pt (rms 1.29 levels of 255 at 100 pixels
//     an inch); Word's rules for a run's shadow, the lengths scaled by
//     (54/72)^0.69, give 2.58 pt and 1.09 pt (rms 1.52), PowerPoint's
//     2.42 and 1.03 (rms 2.37), the stated lengths 3.15 and 1.33 (rms
//     5.38). Its fourteen other runs print as pictures of their 3-D
//     scenes, their shadows inside them.
//   - probe, xlsx: x56 prints in Excel bold Calibri runs at 12, 24, 48,
//     72 and 96 points over a shadow 10 points down and unblurred as the
//     glyph outlines moved 2.80, 4.54, 7.42, 9.85 and 12.06 points: Word's
//     scale gives 2.90, 4.69, 7.56, 10.00 and 12.19, within 0.16 points,
//     PowerPoint's 2.82, 4.48, 7.11, 9.32 and 11.29, up to 0.77 short.
func (r *reader) runEffects(pr, def *ooxml.Element) *css.OfficeEffects {
	for _, e := range [2]*ooxml.Element{pr, def} {
		if e.Child(ooxml.NSA, "effectLst") == nil && e.Child(ooxml.NSA, "effectDag") == nil {
			continue
		}
		l := ooxml.ParseEffectList(e, nil, r.theme)
		for _, n := range l.Undrawn {
			r.warn(warn.ContentUnsupported, warn.Omitted, fmt.Sprintf("a drawing text run's %s is not drawn", n))
		}
		fx := l.Effects
		if fx.InnerShadow != nil || fx.SoftEdge > 0 || fx.Blur != nil || fx.FillOverlay != nil || fx.Preset != nil {
			r.warn(warn.ContentUnsupported, warn.Omitted, "a drawing text run's inner shadow, soft edge, blur, fill overlay or preset shadow is not drawn")
		}
		if fx.Shadow == nil && fx.Glow == nil && fx.Reflection == nil {
			return nil
		}
		return &css.OfficeEffects{Shadow: fx.Shadow, Glow: fx.Glow, Reflection: fx.Reflection, Rules: css.OfficeWord}
	}
	return nil
}

// maxRunLine caps the width, in points, of a run's line. Anti-DoS guard,
// not spec-mandated: a line wider than the largest glyph a shape's text
// holds ([maxShapeTextPt]) hides the text it outlines.
const maxRunLine = maxShapeTextPt

// typesetColor converts a CSS colour to a compose one.
func typesetColor(c css.Color) typeset.Color {
	return typeset.Color{R: c.R, G: c.G, B: c.B, A: c.A}
}

// draw lays the text out in box, inside the insets, each paragraph's
// lines aligned and the whole anchored to the top, middle or bottom, and
// returns its glyph runs, each over the bitmaps of its effects
// ([runEffects]), whose pixels count against pixels, the page's; what
// drawing them leaves out is reported to late. Turned text lays out in
// the box its direction turns ([textVertical.turned]). Text that does not
// lay out draws nothing.
func (st *shapeText) draw(ctx context.Context, fonts *text.Fonts, box typeset.Rect, pixels *effect.Page, late *lateWarnings) []typeset.Fragment {
	out, _, _ := st.drawSpan(ctx, fonts, box, everything, pixels, late)
	return out
}

// drawSpan returns what [shapeText.draw] returns, of the paragraphs that
// reach b alone, and the box all its lines take ([shapeText.extent]).
// [shapeText.bandIn] gives b for a page.
func (st *shapeText) drawSpan(ctx context.Context, fonts *text.Fonts, box typeset.Rect, b band, pixels *effect.Page, late *lateWarnings) ([]typeset.Fragment, typeset.Rect, bool) {
	lay, ins, m, turned := st.vert.turned(box, st.insets)
	lines, idx, top := st.layout(ctx, fonts, lay, ins, b)
	ext, ok := idx.extent(lay, ins, top, m, turned)
	out := st.drawIn(ctx, lines, pixels, late)
	if !turned || len(out) == 0 {
		return out, ext, ok
	}
	return []typeset.Fragment{&typeset.Group{Transform: m, Content: out}}, ext, ok
}

// bandIn returns the band of the text laid out in box that a page region
// showing area needs, area in the coordinates the text's box, carried
// through outer, lands in: everything for text whose effects reach
// without bound ([shapeText.pad]).
func (st *shapeText) bandIn(box typeset.Rect, outer typeset.Matrix, area typeset.Rect) band {
	if !st.banded {
		return everything
	}
	_, _, m, turned := st.vert.turned(box, st.insets)
	if !turned {
		m = typeset.Identity
	}
	return bandOf(area, mulMatrix(outer, m))
}

// extent returns the box the lines of the text laid out in box take, as
// [shapeText.draw] sets them: each line from its start to the end of its
// advance, from the top of its ascent to the bottom of its descent, under
// the text's turn; false for text that sets no line. The lines are
// measured and dropped, so their glyph runs are laid out uncharged
// ([limits.WithLayoutRuns]): charged, they would stay held until the
// document is written.
func (st *shapeText) extent(ctx context.Context, fonts *text.Fonts, box typeset.Rect) (typeset.Rect, bool) {
	lay, ins, m, turned := st.vert.turned(box, st.insets)
	_, idx, top := st.layout(limits.WithLayoutRuns(ctx), fonts, lay, ins, nothing)
	return idx.extent(lay, ins, top, m, turned)
}

// extent returns the box the lines of a text indexed by x take, laid out
// in box inside ins from top, under m when turned ([shapeText.extent]).
func (x *textIndex) extent(box typeset.Rect, ins [4]float64, top float64, m typeset.Matrix, turned bool) (typeset.Rect, bool) {
	if x == nil || !x.lines {
		return typeset.Rect{}, false
	}
	t := typeset.Identity
	if turned {
		t = m
	}
	left := box.X + ins[css.Left]
	b := newInk()
	b.box(t, left+x.x0, top, left+x.x1, top+x.y1)
	return b.rect()
}

// placedLine is a line of a shape's text where [shapeText.layout] sets
// it: its start x and its baseline y, the paragraph it belongs to.
type placedLine struct {
	line text.Line
	para int
	x, y float64
}

// layout lays the text out in box inside the insets ins, each paragraph's
// lines aligned and the whole anchored to the top, middle or bottom,
// unturned, and returns the lines of the paragraphs that reach b, the
// text's index and the top its lines start from. Text that does not lay
// out sets no line.
//
// The first layout at a width lays every paragraph out and indexes where
// each sits ([textIndex]); a later one lays out only the paragraphs that
// reach b, each from where the index puts it, so that a text drawn on
// each of many pages is laid out about once, not once a page. Every
// layout places a paragraph's lines from its indexed start, so a page
// sets the lines it shares with another alike.
func (st *shapeText) layout(ctx context.Context, fonts *text.Fonts, box typeset.Rect, ins [4]float64, b band) ([]placedLine, *textIndex, float64) {
	avail := box.Width - ins[css.Left] - ins[css.Right]
	w := avail
	if !st.wrap || w <= 0 {
		w = 1 << 16
	}
	type placed struct {
		line  text.Line
		align string
		para  int
	}
	var lines []placed
	lay := func(pi int) []text.Line {
		p := &st.paras[pi]
		runs := p.runs
		if len(runs) == 0 || allEmpty(runs) {
			runs = []text.Run{{Text: " ", Style: text.Style{Size: p.size, Families: []string{"Calibri"}}}}
		}
		ls, _, err := fonts.Layout(ctx, runs, w, text.Options{Whitespace: text.Preserve})
		if err != nil {
			return nil
		}
		for _, l := range ls {
			lines = append(lines, placed{l, p.align, pi})
		}
		return ls
	}
	// laid is set once every paragraph is laid out.
	laid := b.all
	idx := st.index.get(w, avail)
	if idx == nil {
		idx = &textIndex{width: w, avail: avail, at: make([]float64, len(st.paras)+1), x0: math.Inf(1), x1: math.Inf(-1)}
		cursor := 0.0
		for pi := range st.paras {
			if ctx.Err() != nil {
				return nil, nil, 0
			}
			idx.at[pi] = cursor
			for _, l := range lay(pi) {
				idx.height += l.Ascent + l.Descent + l.LineGap
				x := lineShift(st.paras[pi].align, avail, l.Width)
				idx.x0, idx.x1 = min(idx.x0, x), max(idx.x1, x+l.Width)
				idx.y1 = cursor + l.Ascent + l.Descent
				cursor += l.Ascent + l.Descent + l.LineGap
				idx.lines = true
			}
		}
		idx.at[len(st.paras)] = cursor
		if mem := limits.BudgetFrom(ctx); len(st.paras) <= maxIndexedParagraphs && mem.Take(int64(len(idx.at)), 8, "shape text index") && mem.Take(1, textIndexCost, "shape text index") {
			st.index.put(idx)
		}
		laid = true
	} else if b.all {
		for pi := range st.paras {
			if ctx.Err() != nil {
				return nil, idx, 0
			}
			lay(pi)
		}
	}
	top := box.Y + ins[css.Top]
	inner := box.Height - ins[css.Top] - ins[css.Bottom]
	switch st.anchor {
	case "ctr":
		top += float64((inner - idx.height) / 2)
	case "b":
		top += inner - idx.height
	}
	if !laid {
		// The paragraphs that reach the band, found by where the index
		// puts them: their starts grow down the text.
		n := len(st.paras)
		first := sort.Search(n, func(p int) bool { return top+idx.at[p+1]+st.reach >= b.y0 })
		for pi := first; pi < n && top+idx.at[pi]-st.reach <= b.y1; pi++ {
			if ctx.Err() != nil {
				return nil, idx, top
			}
			lay(pi)
		}
	}
	out := make([]placedLine, 0, len(lines))
	para, y := -1, top
	for _, pl := range lines {
		l := pl.line
		if pl.para != para {
			para, y = pl.para, top+idx.at[pl.para]
		}
		y += l.Ascent
		x := box.X + ins[css.Left] + lineShift(pl.align, avail, l.Width)
		out = append(out, placedLine{line: l, para: pl.para, x: x, y: y})
		y += l.Descent + l.LineGap
	}
	return out, idx, top
}

// lineShift returns how far right of the left inset a line width wide
// starts, aligned by align in avail.
func lineShift(align string, avail, width float64) float64 {
	switch align {
	case "ctr":
		return float64((avail - width) / 2)
	case "r":
		return avail - width
	}
	return 0
}

// drawIn returns the glyph runs of the lines [shapeText.layout] set, as
// [shapeText.draw] does, unturned.
func (st *shapeText) drawIn(ctx context.Context, lines []placedLine, pixels *effect.Page, late *lateWarnings) []typeset.Fragment {
	var out []typeset.Fragment
	// outlines reads the glyphs of the runs whose line strokes them or
	// whose effects are drawn from them.
	var outlines text.Outlines
	effects := true
	// cursor is how far into its paragraph's text the underlined runs are
	// read, by paragraph.
	var cursor []int
	for _, pl := range lines {
		l := pl.line
		x, y := pl.x, pl.y
		if p := &st.paras[pl.para]; p.under != nil {
			if cursor == nil {
				cursor = make([]int, len(st.paras))
			}
			out = append(out, p.underlines(&l, x, y, &cursor[pl.para])...)
		}
		for ri, run := range l.Runs {
			if run.Color.A <= 0 {
				// A fully transparent run paints nothing, and compose
				// refuses one.
				continue
			}
			t := *run
			t.Origin = typeset.Point{X: x + run.Origin.X, Y: y}
			paint := st.paras[pl.para].paintOf(run)
			t.Invisible = paint.noFill && paint.stroked() || paint.fill != nil
			if paint.fx != nil && effects {
				var fx []typeset.Fragment
				fx, effects = paint.drawEffects(ctx, &outlines, &t, pixels, late)
				out = append(out, fx...)
			}
			out = append(out, &t)
			if paint.stroked() || paint.fill != nil {
				end := l.Width
				if ri+1 < len(l.Runs) {
					end = l.Runs[ri+1].Origin.X
				}
				box := typeset.Rect{X: t.Origin.X, Y: y - l.Ascent, Width: max(end-run.Origin.X, 0), Height: l.Ascent + l.Descent}
				out = append(out, paint.overGlyphs(&outlines, &t, box)...)
			}
		}
	}
	return out
}

// The single underline of a drawing's text in a face whose underline
// Office was not measured on ([officeface.Underline]), in ems of the run's
// size: the top of the line below the baseline, and its thickness, the
// thickness Excel gives Calibri's.
const (
	shapeUnderlineGap       = 0.105
	shapeUnderlineThickness = 135.0 / 2048
)

// shapeUnderline returns where Excel draws the single underline of a
// drawing's text run in style at size points: the top of the line below
// the baseline and its thickness, the run's first face's underline on
// Excel's printer grid as Excel draws a cell's ([officeface.Underline],
// [printerPixel]), the gap and thickness of [shapeUnderlineGap] for a
// face whose underline was not measured.
//
// # Corpus evidence
//
//   - libreoffice/xlsx: sc/fontSize.xlsx, a text box's "sardfasef" in 18
//     point bold italic Calibri, u="sng": Excel draws a bar under the
//     word's advance, its top 2.02 points below the baseline, 1.20 thick;
//     Calibri's own underline on the printer grid gives 2.04 and 1.20, the
//     0.105 em of [shapeUnderlineGap] 1.89 and 1.19.
//   - poi/xlsx: spreadsheet/56514.xlsx, "my styled text" in 11 point
//     Calibri, "styled" bold italic and underlined: the bar under
//     "styled" alone, 411.60 to 438.96 points, its top 1.18 below the
//     baseline, 0.72 thick; Calibri's gives 1.20 and 0.72, the 0.105 em
//     1.16 and 0.73.
func shapeUnderline(style text.Style, size float64) (gap, thick float64) {
	if len(style.Families) > 0 {
		if gap, thick, ok := officeface.Underline(style.Families[0], style.Weight >= 700, size, printerPixel); ok {
			return gap, thick
		}
	}
	return float64(shapeUnderlineGap * size), float64(shapeUnderlineThickness * size)
}

// underlines returns the single underlines of the line l of the paragraph,
// set from x on the baseline y: a bar under each stretch of glyphs of
// underlined runs, from a glyph's origin to the next one's, the line's
// hanging spaces left out, where Excel draws the run's ([shapeUnderline]).
// The laid-out runs carry no source run, so each glyph's characters are
// found in the paragraph's text from cursor on, which it moves past them.
func (p *shapePara) underlines(l *text.Line, x, y float64, cursor *int) []typeset.Fragment {
	var out []typeset.Fragment
	src := p.text()
	for ri, t := range l.Runs {
		end := l.Width
		if ri+1 < len(l.Runs) {
			end = min(end, l.Runs[ri+1].Origin.X)
		}
		under, from := -1, 0.0
		flush := func(to float64) {
			if under >= 0 && to > from {
				gap, thick := shapeUnderline(p.runs[under].Style, t.Size)
				out = append(out, &typeset.Path{
					Ops:  rectOps(typeset.Rect{X: x + from, Y: y + gap, Width: to - from, Height: thick}),
					Fill: &typeset.Fill{Color: t.Color},
				})
			}
		}
		for gi, g := range t.Glyphs {
			text := t.GlyphText(gi)
			if text == "" {
				continue
			}
			at := t.Origin.X + g.X
			u := under
			if i := strings.Index(src[*cursor:], text); i >= 0 {
				pos := *cursor + i
				*cursor = pos + len(text)
				u = p.underAt(pos)
			}
			if u != under {
				flush(min(at, end))
				under, from = u, at
			}
		}
		flush(end)
	}
	return out
}

// text returns the paragraph's text, its runs' joined.
func (p *shapePara) text() string {
	var b strings.Builder
	for _, r := range p.runs {
		b.WriteString(r.Text)
	}
	return b.String()
}

// underAt returns the index of the run holding the byte pos of the
// paragraph's text when that run is underlined, -1 when it is not.
func (p *shapePara) underAt(pos int) int {
	n := 0
	for i, r := range p.runs {
		n += len(r.Text)
		if pos < n {
			if i < len(p.under) && p.under[i] {
				return i
			}
			return -1
		}
	}
	return -1
}

// paintOf returns the paint of the source run a laid-out run t of the
// paragraph comes from: the first run of the paragraph at t's size and
// colour, as the layout keeps them. Runs that differ in their paint
// alone take the first one's. A paragraph no run of which strokes its
// glyphs is not searched.
func (p *shapePara) paintOf(t *typeset.Text) runPaint {
	if !p.painted {
		return runPaint{}
	}
	for i, r := range p.runs {
		if i < len(p.paint) && r.Style.Size == t.Size && r.Style.Color == t.Color {
			return p.paint[i]
		}
	}
	return runPaint{}
}

// drawEffects returns the bitmaps of the paint's effects under the run t,
// drawn from its glyph outlines, read with ol, filled unless the run is
// unfilled and stroked at the width of its line, by Word's rules for a
// run of text ([officefx.Under]): the box their alignment refers to is
// the run's ink across and its font size up from the baseline. Their
// pixels count against pixels; what they leave out is reported to late.
// It returns false when the conversion stops, and no more effects are
// drawn: the layout's own check of ctx reports it.
func (p runPaint) drawEffects(ctx context.Context, ol *text.Outlines, t *typeset.Text, pixels *effect.Page, late *lateWarnings) ([]typeset.Fragment, bool) {
	ops := ol.Run(nil, t)
	if len(ops) == 0 || pixels == nil {
		return nil, true
	}
	var paths []effect.Path
	if !p.noFill {
		paths = append(paths, effect.Path{Ops: ops, Rule: effect.NonZero})
	}
	if p.stroked() {
		paths = append(paths, effect.Path{Ops: ops, Width: p.line.Width})
	}
	if len(paths) == 0 {
		return nil, true
	}
	x0, _, x1, _ := opsBox(ops)
	src := &officefx.Source{
		Paths:  paths,
		Bounds: typeset.Rect{X: x0, Y: t.Origin.Y - t.Size, Width: max(x1-x0, 0), Height: t.Size},
		Color:  t.Color, Text: true, Size: t.Size,
	}
	frags, notes, err := officefx.Under(ctx, src, p.fx, pixels)
	if notes.Skipped {
		late.add(warn.LimitReached, warn.Omitted, fmt.Sprintf("drawing text effects past %s are not drawn", effect.Caps()))
	}
	if notes.Reduced {
		late.add(warn.LimitReached, warn.Approximated, fmt.Sprintf("drawing text effects past %d pixels a bitmap are drawn at a lower resolution", effect.MaxPixels))
	}
	switch {
	case limits.Stops(err):
		return nil, false
	case err != nil:
		late.add(warn.ContentUnsupported, warn.Omitted, fmt.Sprintf("a drawing text run's effects are not drawn: %v", err))
		return nil, true
	}
	return frags, true
}

// overGlyphs returns the fragments that paint the glyph outlines of t,
// read with ol, over its text: filled with the paint's gradient or
// pattern laid over run, the run's box, then stroked with its line, a
// gradient line laid over the run's ink box. run spans the run's advance
// along its baseline and its line's ascent and descent across.
//
// # Corpus evidence
//
//   - probe, xlsx: x56 prints in Excel a 48 point bold Calibri run
//     "HHxgH" filled with a red to blue linear gradient: down, the shading
//     runs from 45.7 points over the baseline to 12.9 under it (58.6, the
//     face's ascent and descent, 1.221 em); across, from the run's origin
//     to its advance, 3.34 points before the first H's ink and after the
//     last's; a circle path gradient centred on that box, its radius half
//     its diagonal (73.88 points); two paragraphs of the run, one shading
//     a line. The ink box made the top of the H red where Excel prints it
//     magenta.
func (p runPaint) overGlyphs(ol *text.Outlines, t *typeset.Text, run typeset.Rect) []typeset.Fragment {
	ops := ol.Run(nil, t)
	if len(ops) == 0 {
		return nil
	}
	x0, y0, x1, y1 := opsBox(ops)
	box := typeset.Rect{X: x0, Y: y0, Width: x1 - x0, Height: y1 - y0}
	var out []typeset.Fragment
	if p.fill != nil {
		out = shape.Fill(ops, run, *p.fill)
		if p.circle {
			circleOverRun(out, run)
		}
	}
	switch {
	case !p.stroked():
	case p.grad == nil:
		out = append(out, shape.Stroke(ops, p.line)...)
	default:
		out = append(out, shape.GradientStroke(ops, p.line, shape.Paint{Kind: shape.PaintGradient, Stops: p.grad.Stops, Angle: p.grad.Angle, Radial: p.grad.Radial}, box)...)
	}
	return out
}

// circleOverRun makes the radial shadings of frags, which [shape.Fill]
// draws as the ellipse through the corners of run, the run's box, the
// circle about the box's centre through its corners: the radius half the
// box's diagonal, as Excel prints a circle path gradient filling a run's
// glyphs (ECMA-376 Part 1, 20.1.8.46 path, 20.1.10.67 ST_PathShadeType
// circle). A box of no area leaves the shadings as they are. The focus
// rectangle (20.1.8.31 fillToRect) of a circle off the box's centre is
// not modelled: the circle stays about the centre.
//
// # Corpus evidence
//
//   - probe, xlsx: x56 prints in Excel a 48 point bold Calibri run
//     "HHxgH" filled with a red to blue circle path gradient of focus
//     rectangle 50 % on every side as a radial shading of matrix [73.884
//     0 0 73.884 266.4 630] over the unit circle: centred on the run's
//     box, from its origin to its advance (135.66 points) across and its
//     line's ascent and descent (58.6) down, its radius the half diagonal
//     of that box, 73.88 points, in both directions.
func circleOverRun(frags []typeset.Fragment, run typeset.Rect) {
	if !numeric.PositiveFinite(run.Width) || !numeric.PositiveFinite(run.Height) {
		return
	}
	r := detmath.Hypot(run.Width, run.Height) / 2
	cx, cy := run.X+float64(run.Width/2), run.Y+float64(run.Height/2)
	for _, f := range frags {
		if p, ok := f.(*typeset.Path); ok && p.Fill != nil && p.Fill.Shading != nil && p.Fill.Shading.Kind == typeset.Radial {
			p.Fill.Shading.Transform = typeset.Matrix{A: r, D: r, E: cx, F: cy}
		}
	}
}

// opsBox returns the bounds of the points of ops: the one point of a
// move or a line, the three of a curve, none of a close; the unused
// points of an op's array are not read.
func opsBox(ops []typeset.PathOp) (x0, y0, x1, y1 float64) {
	x0, y0, x1, y1 = math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, op := range ops {
		n := 1
		switch op.Kind {
		case typeset.CurveTo:
			n = 3
		case typeset.ClosePath:
			n = 0
		case typeset.MoveTo, typeset.LineTo:
		}
		for _, q := range op.P[:n] {
			x0, y0, x1, y1 = math.Min(x0, q.X), math.Min(y0, q.Y), math.Max(x1, q.X), math.Max(y1, q.Y)
		}
	}
	return x0, y0, x1, y1
}

// allEmpty reports whether every run's text is empty.
func allEmpty(runs []text.Run) bool {
	for _, r := range runs {
		if r.Text != "" {
			return false
		}
	}
	return true
}
