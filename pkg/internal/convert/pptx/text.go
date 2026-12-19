package pptx

import (
	"encoding/xml"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/unicode/bidi"

	"github.com/gotenberg/litho/pkg/internal/convert/slides"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/intconv"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/omml"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// The defaults of a text body (ECMA-376 Part 1, 21.1.2.1.1 bodyPr: insets
// of 0.1 inch left and right and 0.05 inch top and bottom) and of a run
// (21.1.2.3.9 rPr: 18 points when no style sets a size, as PowerPoint and
// Impress default).
const (
	defaultInsetLR  = 7.2
	defaultInsetTB  = 3.6
	defaultTextSize = 18.0
	// maxTextSize bounds a font size, sz at most 4000 points (ST_TextFontSize).
	maxTextSize = 4000.0
	// maxLevel is the deepest list level, lvl 8 (21.1.2.2.7 ST_TextIndentLevelType).
	maxLevel = 8
	// maxColumns is the most text columns, numCol 16 (ECMA-376 Part 1,
	// ST_TextColumnCount).
	maxColumns = 16
	// maxSpacingPoints is the largest spcPts, 1584 points (ECMA-376 Part 1,
	// ST_TextSpacingPoint).
	maxSpacingPoints = 1584
	// maxSpacingPercent is the largest spcPct as a fraction, 132
	// (ECMA-376 Part 1, ST_TextSpacingPercent, 13,200,000).
	maxSpacingPercent = 132
	// maxStartAt is the largest buAutoNum startAt, 32767 (ECMA-376 Part 1,
	// ST_TextBulletStartAtNum).
	maxStartAt = 32767
)

// chain is a list of property elements looked up in order, the first
// that sets a property deciding it: a paragraph's pPr then its level's
// pPr in the list styles it inherits, or a run's rPr then those levels'
// defRPr.
type chain []*ooxml.Element

// attr returns the first value of the attribute local along the chain.
func (c chain) attr(local string) (string, bool) {
	for _, e := range c {
		if v, ok := e.Attr(local); ok {
			return v, true
		}
	}
	return "", false
}

// child returns the first DrawingML child local along the chain.
func (c chain) child(local string) *ooxml.Element {
	for _, e := range c {
		if k := e.Child(ooxml.NSA, local); k != nil {
			return k
		}
	}
	return nil
}

// first returns the first DrawingML child among locals along the chain,
// the element that sets the property locals name together (a bullet's
// kind, a fill...).
func (c chain) first(locals ...string) *ooxml.Element {
	k, _ := c.firstWith(locals...)
	return k
}

// firstWith is [chain.first] that also returns the chain element holding
// the child.
func (c chain) firstWith(locals ...string) (child, holder *ooxml.Element) {
	for _, e := range c {
		for _, k := range e.Kids() {
			if k.Space != ooxml.NSA {
				continue
			}
			if slices.Contains(locals, k.Local) {
				return k, e
			}
		}
	}
	return nil, nil
}

// textStyles are the list styles a text body inherits, in priority order
// (21.1.2.4.12 lstStyle; 19.3.1.51 txStyles; 19.2.1.8 defaultTextStyle):
// the shape's own and its placeholders', then extra (a shape style's font
// reference or a table style's text style, as a level of its own), then
// the master's text style for the placeholder's kind, then the
// presentation's default text style.
type textStyles struct {
	lists  []*ooxml.Element
	extra  *ooxml.Element
	master *ooxml.Element
	def    *ooxml.Element
	sc     scope
	part   string
	// owners maps a list style to the part its bullet pictures belong to,
	// when not part.
	owners map[*ooxml.Element]string
}

// partOf returns the part of the list level e of the chain belongs to.
func (ts *textStyles) partOf(e *ooxml.Element) string {
	if p, ok := ts.owners[e]; ok {
		return p
	}
	return ts.part
}

// level returns the paragraph property chain of list level lvl (0-based).
func (ts *textStyles) level(lvl int) chain {
	name := "lvl" + strconv.Itoa(lvl+1) + "pPr"
	var c chain
	add := func(e *ooxml.Element) {
		if e != nil {
			c = append(c, e)
		}
	}
	for _, l := range ts.lists {
		lv := l.Child(ooxml.NSA, name)
		add(lv)
		if p, ok := ts.owners[l]; ok && lv != nil {
			ts.owners[lv] = p
		}
	}
	add(ts.extra)
	if lv := ts.master.Child(ooxml.NSA, name); lv != nil {
		add(lv)
		if p, ok := ts.owners[ts.master]; ok {
			ts.owners[lv] = p
		}
	}
	add(ts.def.Child(ooxml.NSA, name))
	add(ts.def.Child(ooxml.NSA, "defPPr"))
	return c
}

// runChain returns the run property chain of a run whose own properties
// are pr: pr, then the defRPr of each paragraph level of pc.
func runChain(pr *ooxml.Element, pc chain) chain {
	c := chain{}
	if pr != nil {
		c = append(c, pr)
	}
	for _, p := range pc {
		if d := p.Child(ooxml.NSA, "defRPr"); d != nil {
			c = append(c, d)
		}
	}
	return c
}

// fontRefLevel returns a list level standing for a shape style's font
// reference (20.1.4.2.10 fontRef): the theme's major or minor font and
// the reference's colour, as a defRPr.
func fontRefLevel(ref *ooxml.Element) *ooxml.Element {
	if ref == nil {
		return nil
	}
	face := "+mn-lt"
	if attr(ref, "idx") == "major" {
		face = "+mj-lt"
	}
	rpr := &ooxml.Element{Space: ooxml.NSA, Local: "defRPr", Children: []*ooxml.Element{
		{Space: ooxml.NSA, Local: "latin", Attrs: attrs("typeface", face)},
	}}
	if len(ref.Children) > 0 {
		rpr.Children = append(rpr.Children, &ooxml.Element{Space: ooxml.NSA, Local: "solidFill", Children: ref.Children})
	}
	return &ooxml.Element{Space: ooxml.NSA, Local: "lvlpPr", Children: []*ooxml.Element{rpr}}
}

// textBody reads the text body of the first shape of chain (19.3.1.51
// txBody), its body properties and list styles inherited along the
// chain, its paragraphs resolved through the text styles of the
// placeholder p (the master's other style for a shape that is no
// placeholder). ref is the shape style's font reference. nil for a shape
// without a text body.
//
// # Corpus evidence
//
//   - libreoffice/pptx: sd/tdf120028's body placeholder of an index its
//     layout lacks prints in the master body style's Arial.
//   - libreoffice/pptx: sd-data/n759180's body placeholder of the index
//     4294967295 prints the master body style's bullets, indent and
//     spacing.
//   - libreoffice/pptx: sd/bullet-indent's <p:ph/> prints its bullets at
//     margin 0.
func (r *reader) textBody(c *shapeCtx, sc []*ooxml.Element, p placeholder, ref *ooxml.Element) *slides.TextBody {
	tb := kid(sc[0], "txBody")
	if tb == nil {
		return nil
	}
	// A placeholder takes its master's text style for its type even when
	// its layout lacks it, one of the index 4294967295 too, as PowerPoint
	// prints it.
	own, isPh := phOf(sc[0])
	master := c.layer.styleFor(p, isPh)
	if isPh && own.typ == "obj" && !own.hasIdx {
		// An object placeholder without an index takes no list style of
		// its layout's or master's placeholder and no master body style:
		// the presentation's default text style.
		sc, master = sc[:1], nil
	}
	ts := &textStyles{extra: fontRefLevel(ref), master: master, def: r.defaultText, sc: c.sc, part: c.part, owners: map[*ooxml.Element]string{}}
	if ts.master != nil {
		ts.owners[ts.master] = r.partOf(ts.master, c.part)
	}
	var bodies chain
	for _, el := range sc {
		b := kid(el, "txBody")
		if b == nil {
			continue
		}
		if l := b.Child(ooxml.NSA, "lstStyle"); l != nil {
			ts.lists = append(ts.lists, l)
			ts.owners[l] = r.partOf(el, c.part)
		}
		if pr := b.Child(ooxml.NSA, "bodyPr"); pr != nil {
			bodies = append(bodies, pr)
		}
	}
	body := bodyProps(bodies)
	body.Warp = ooxml.TextWarpOf(bodies.child("prstTxWarp"))
	if warpSetsOneLine(body.Warp) {
		body.Wrap = false
	}
	if v, ok := bodies.attr("fromWordArt"); ok {
		body.WarpFit = ooxml.OnOff(v, false)
	}
	body.Paragraphs = r.paragraphs(tb, ts)
	r.textScene(body, bodies, c.sc)
	return body
}

// textScene sets body's 3-D scene from the first text body properties of
// bodies that give one (21.1.2.1.1 bodyPr scene3d and sp3d): a parallel
// or perspective camera turns or projects the text, its top bevel
// raises the glyphs' edges (20.1.5.2 bevelT) and its depth extrudes the
// glyphs, their walls in the extrusion colour, else the colour of the
// body's first run, resolved in sc; an unknown camera and a bottom bevel
// are reported, and the text prints flat or without it.
func (r *reader) textScene(body *slides.TextBody, bodies chain, sc scope) {
	for _, pr := range bodies {
		s3, ok := ooxml.ParseScene3D(pr)
		if !ok {
			continue
		}
		if !s3.Scene.Drawn() {
			r.warn(warn.ContentUnsupported, warn.Approximated, "a text's unknown 3-D camera is not drawn: the text prints flat")
			return
		}
		if s3.BottomBevel {
			r.warn(warn.ContentUnsupported, warn.Approximated, "a text's 3-D bottom bevel is not drawn")
		}
		scene := s3.Scene
		body.Scene = &scene
		side, ok := sc.color(s3.Extrusion, nil)
		for _, p := range body.Paragraphs {
			if !ok && len(p.Runs) > 0 {
				side, ok = p.Runs[0].Style.Color, true
			}
		}
		scene.Side = typeset.Color{R: side.R, G: side.G, B: side.B, A: side.A}
		return
	}
}

// warpSetsOneLine reports whether the text warp w (ECMA-376 Part 1,
// 20.1.9.19 prstTxWarp) sets each paragraph of its body on one line,
// whatever the body's wrap (21.1.2.1.1 bodyPr wrap) says: every preset
// but textNoShape, which warps nothing, as PowerPoint prints them.
//
// # Corpus evidence
//
//   - libreoffice/pptx: sd/tdf116350-texteffects.pptx prints
//     "FontEffectArcUp" in Calibri Bold 40 on one line of a box 135 points
//     wide that wraps; oox/tdf125582_TextOnCircle.pptx prints "Fontwork
//     40pt" and "type Circle curve" at 40 points, each on one line, in a
//     text rectangle of 156 points that wraps.
func warpSetsOneLine(w *shape.TextWarp) bool {
	return w != nil && (w.Custom != nil || w.Preset != "textNoShape")
}

// bodyProps reads the body properties along a chain of bodyPr elements
// (21.1.2.1.1): insets, anchor, wrap, the text's rotation, columns,
// vertical text, direction and autofit.
//
// # Corpus evidence
//
//   - libreoffice/pptx: sd/n862510_4 prints its spAutoFit boxes at their
//     saved height.
//   - libreoffice/pptx: oox/tdf149551_TextRot's text, bodyPr rot 720000 in
//     a right triangle, prints turned 12 degrees clockwise in Office's
//     page, about the middle of the triangle's text rectangle;
//     oox/tdf149551_vert270AndTextRot turns its vert270 lines alike.
func bodyProps(bc chain) *slides.TextBody {
	b := &slides.TextBody{Insets: [4]float64{defaultInsetTB, defaultInsetLR, defaultInsetTB, defaultInsetLR}, Wrap: true}
	for side, name := range [4]string{"tIns", "rIns", "bIns", "lIns"} {
		if v, ok := bc.attr(name); ok {
			if pt, ok := ooxml.EMU(v); ok {
				b.Insets[side] = max(0, pt)
			}
		}
	}
	if v, ok := bc.attr("anchorCtr"); ok && ooxml.OnOff(v, true) {
		b.HorizontalAnchor = slides.HorizontalCenter
	}
	switch v, _ := bc.attr("anchor"); v {
	case "ctr":
		b.Anchor = slides.AnchorMiddle
	case "b":
		b.Anchor = slides.AnchorBottom
	}
	if v, ok := bc.attr("wrap"); ok {
		b.Wrap = v != "none"
	}
	if v, ok := bc.attr("rot"); ok {
		// ST_Angle: 60000ths of a degree, at 32 bits.
		if n, err := intconv.Atoi32(strings.TrimSpace(v)); err == nil {
			b.Rotation = math.Mod(float64(n)/60000, 360)
		}
	}
	if v, ok := bc.attr("upright"); ok {
		b.Upright = ooxml.OnOff(v, false)
	}
	if v, ok := bc.attr("numCol"); ok {
		if n, ok := ooxml.Int(v); ok {
			b.Columns = max(1, min(n, maxColumns))
		}
	}
	if v, ok := bc.attr("spcCol"); ok {
		b.ColumnGap, _ = ooxml.EMU(v)
		b.ColumnGap = max(0, b.ColumnGap)
	}
	switch v, _ := bc.attr("vert"); v {
	case "vert":
		b.Vertical = css.SidewaysRL
	case "vert270":
		b.Vertical = css.SidewaysLR
	case "eaVert":
		b.Vertical = css.VerticalRL
	case "wordArtVert":
		b.Vertical, b.Stacked = css.VerticalLR, true
	case "wordArtVertRtl":
		b.Vertical, b.Stacked = css.VerticalRL, true
	case "mongolianVert":
		b.Vertical = css.VerticalLR
	}
	// A text cut at the box's bottom, or ellipsised there (21.1.2.1.1
	// vertOverflow clip and ellipsis), is clipped as Impress clips both.
	if v, ok := bc.attr("vertOverflow"); ok {
		b.Clip = v == "clip" || v == "ellipsis"
	}
	// rtlCol orders the columns alone: each paragraph keeps the direction
	// its pPr rtl gives it (21.1.2.1.1 bodyPr rtlCol).
	if v, ok := bc.attr("rtlCol"); ok {
		b.ColumnsRightToLeft = ooxml.OnOff(v, true)
	}
	switch fit := bc.first("normAutofit", "spAutoFit", "noAutofit"); {
	case fit == nil:
	case fit.Local == "normAutofit":
		b.Autofit, b.SavedFit = slides.AutofitShrink, true
		b.FontScale = percent(attr(fit, "fontScale"))
		b.SpacingReduction = percent(attr(fit, "lnSpcReduction"))
	case fit.Local == "spAutoFit":
		// Impress keeps the box the file saved for a shape that fits its
		// text: the text runs past the box as it would without.
		b.Autofit = slides.AutofitNone
	}
	return b
}

// percent parses an ST_TextFontScalePercentOrPercentString or
// ST_TextSpacingPercentOrPercentString ("62500" or "62.5%") as a fraction
// of 1, 0 when it does not parse.
func percent(v string) float64 {
	v = strings.TrimSpace(v)
	if s, ok := strings.CutSuffix(v, "%"); ok {
		f, err := strconv.ParseFloat(s, 64)
		if err != nil || math.IsNaN(f) {
			return 0
		}
		return max(0, min(1, f/100))
	}
	n, ok := ooxml.Int(v)
	if !ok {
		return 0
	}
	return max(0, min(1, float64(n)/100000))
}

// paragraphs reads the paragraphs of a text body.
func (r *reader) paragraphs(tb *ooxml.Element, ts *textStyles) []slides.Paragraph {
	var out []slides.Paragraph
	for _, p := range tb.Kids() {
		if !p.Is(ooxml.NSA, "p") {
			continue
		}
		if len(out) >= maxParagraphs {
			r.warn(warn.LimitReached, warn.Omitted, fmt.Sprintf("a text body holds more than %d paragraphs: the rest are left out", maxParagraphs))
			break
		}
		if r.runes > maxRunes {
			r.warn(warn.LimitReached, warn.Omitted, fmt.Sprintf("the presentation holds more than %d characters of text: the rest are left out", maxRunes))
			break
		}
		out = append(out, r.paragraph(p, ts))
	}
	return out
}

// paragraph reads one a:p (21.1.2.2.6) with its properties resolved along
// its level's chain.
//
// # Corpus evidence
//
//   - libreoffice/pptx: sd/tdf102261_testParaTabStopDefaultDistance's
//     paragraphs of defTabSz 457200 and 1828800 print their tabbed digits
//     every 36 and 144 points.
//   - libreoffice/pptx: sd/n778859.pptx's tab opening a paragraph of
//     margin 27 and indent -27 points ends at the margin, 27 points in.
//   - litho/pptx: text-alignment's thaiDist paragraphs print their last
//     lines, "veniam, q" and "Short last", at the start with single
//     spaces, the lines above justified to both edges; text-complex-scripts'
//     one-line thaiDist paragraph of Latin and Thai text ends 367 points
//     short of its 866-point box.
//   - openxmlsdk/pptx: O14ISOStrict's algnThaiDist_mainLvl2ppr and
//     algnThaiDist_mainLvl5ppr print the last line of their thaiDist
//     paragraph unspread.
func (r *reader) paragraph(p *ooxml.Element, ts *textStyles) slides.Paragraph {
	ppr := p.Child(ooxml.NSA, "pPr")
	lvl, _ := intAttr(ppr, "lvl")
	lvl = max(0, min(lvl, maxLevel))
	pc := append(chain{}, ts.level(lvl)...)
	if ppr != nil {
		pc = append(chain{ppr}, pc...)
	}
	out := slides.Paragraph{Level: lvl, LineSpacing: 1}
	switch v, _ := pc.attr("algn"); v {
	case "ctr":
		out.Align = css.AlignCenter
	case "r":
		out.Align = css.AlignRight
	case "just", "justLow":
		out.Align = css.AlignJustify
	case "dist":
		// PowerPoint spreads every line, the last one too, past what its
		// spaces may grow (css.JustifyDistributeCapped).
		out.Align, out.Justify = css.AlignJustifyAll, css.JustifyDistributeCapped
	case "thaiDist":
		// PowerPoint justifies the lines but the last, which stays at the
		// start, as just (thaiDist).
		out.Align = css.AlignJustify
	default:
		out.Align = css.AlignLeft
	}
	switch v, _ := pc.attr("fontAlgn"); v {
	case "base":
		out.FontAlign = slides.FontAlignBase
	case "t":
		out.FontAlign = slides.FontAlignTop
	case "ctr":
		out.FontAlign = slides.FontAlignCenter
	case "b":
		out.FontAlign = slides.FontAlignBottom
	}
	out.MarginLeft = emuOf(pc, "marL")
	out.Indent = emuOf(pc, "indent")
	out.MarginRight = emuOf(pc, "marR")
	if v, ok := pc.attr("rtl"); ok {
		out.RightToLeft = ooxml.OnOff(v, true)
	}
	if ls := pc.child("lnSpc"); ls != nil {
		pct, pts := spacing(ls)
		if pts > 0 {
			out.LineSpacingPoints = pts
		} else if pct > 0 {
			out.LineSpacing = pct
		}
	}
	if sb := pc.child("spcBef"); sb != nil {
		out.SpaceBeforePct, out.SpaceBefore = spacing(sb)
	}
	if sa := pc.child("spcAft"); sa != nil {
		out.SpaceAfterPct, out.SpaceAfter = spacing(sa)
	}
	for _, t := range pc.child("tabLst").Kids() {
		if !t.Is(ooxml.NSA, "tab") {
			continue
		}
		v, ok := ooxml.EMU(attr(t, "pos"))
		if !ok {
			continue
		}
		if len(out.TabStops) >= maxTabStops {
			r.warn(warn.LimitReached, warn.Omitted, tabStopsCut)
			break
		}
		out.TabStops = append(out.TabStops, max(0, v))
	}
	if out.Indent < 0 && out.MarginLeft > 0 {
		// A hanging indent is a tab stop (ECMA-376 Part 1, 21.1.2.2.7 marL
		// and indent): a tab on the first line before the margin goes to
		// the margin, as PowerPoint prints it.
		if len(out.TabStops) >= maxTabStops {
			r.warn(warn.LimitReached, warn.Omitted, tabStopsCut)
		} else {
			out.TabStops = append(out.TabStops, out.MarginLeft)
		}
	}
	// The interval of the default stops past the last explicit one,
	// from the paragraph, its list levels, the master's text style or the
	// presentation's default text style (21.1.2.2.7 pPr defTabSz).
	if v, ok := pc.attr("defTabSz"); ok {
		if d, ok := ooxml.EMU(v); ok && d >= 1 {
			out.DefaultTab = min(d, maxTabInterval)
		}
	}
	out.Style = r.runStyle(runChain(p.Child(ooxml.NSA, "endParaRPr"), pc), ts.sc)
	// afterRTL holds whether the last run laid was cut by
	// [directionPieces] and ends in a piece read right to left.
	afterRTL := false
	for _, k := range p.Kids() {
		if len(out.Runs) >= maxRuns {
			r.warn(warn.LimitReached, warn.Omitted, fmt.Sprintf("a paragraph holds more than %d runs: the rest are left out", maxRuns))
			break
		}
		var run slides.Run
		switch {
		case k.Is(ooxml.NSA, "r"), k.Is(ooxml.NSA, "fld"):
			pr := k.Child(ooxml.NSA, "rPr")
			run.Text = k.Child(ooxml.NSA, "t").Text
			run.Style = r.runStyle(runChain(pr, pc), ts.sc)
			lang := run.Style.Lang
			if k.Local == "fld" {
				run.Field = fieldOf(attr(k, "type"))
				if run.Field == slides.FieldDate || run.Field == slides.FieldTime {
					lang = fieldLanguage(attr(pr, "lang"))
				}
			}
			run.Embedding = runEmbedding(lang, run.Text, out.RightToLeft)
			if k.Local == "fld" {
				if run.Field == slides.FieldDate || run.Field == slides.FieldTime {
					loc := fieldLocale(r.locale, attr(pr, "lang"))
					run.Format, run.Locale = dateFormat(attr(k, "type"), loc, r.printDate)
					if run.Format == "" {
						// PowerPoint prints the text the field saved.
						run.Field = slides.FieldNone
					}
				}
			}
			if h := pr.Child(ooxml.NSA, "hlinkClick"); h != nil {
				run.Href, run.Jump = r.href(ts.part, h), r.jump(ts.part, h)
				if run.Href != "" || run.Jump != 0 {
					r.linkStyle(&run.Style, h, ts.sc)
				}
			}
		case k.Is(ooxml.NSA, "br"):
			run.Break = true
			run.Style = r.runStyle(runChain(k.Child(ooxml.NSA, "rPr"), pc), ts.sc)
		case k.Is(nsA14, "m"):
			zone := k.Child(ooxml.NSM, "oMathPara")
			if zone == nil {
				zone = k.Child(ooxml.NSM, "oMath")
			}
			run.Text = mathText(k)
			if run.Text == "" || zone == nil {
				continue
			}
			run.Style = r.runStyle(runChain(k.Find(ooxml.NSA, "rPr"), pc), ts.sc)
			if q := r.equation(zone, pc, ts); q != nil {
				run.Formula = q
				if q.Display() {
					out.Align = displayAlign(q.Justify())
				}
			}
		default:
			continue
		}
		r.runes += utf8.RuneCountInString(run.Text)
		if k.Local == "r" {
			if pieces := directionPieces(run.Style.Lang, run.Text, afterRTL); len(pieces) > 0 && len(out.Runs)+len(pieces) <= maxRuns {
				for _, pc := range pieces {
					part := run
					part.Text, part.Embedding = pc.text, slides.EmbedLeftToRight
					if pc.rtl {
						part.Embedding = slides.EmbedRightToLeft
					}
					out.Runs = append(out.Runs, part)
				}
				afterRTL = pieces[len(pieces)-1].rtl
				continue
			}
		}
		if k.Local != "r" || run.Text != "" {
			afterRTL = false
		}
		out.Runs = append(out.Runs, run)
	}
	if !hasText(out.Runs) {
		// Impress draws no bullet on an empty paragraph.
		return out
	}
	out.Bullet = r.bullet(pc, ts)
	return out
}

// runEmbedding returns the embedding PowerPoint lays a run of the
// language lang in, in a paragraph marked right to left when rtl
// (ECMA-376 Part 1, 21.1.2.3.9 rPr lang; 21.1.2.2.7 pPr rtl): a run of
// a language written right to left ([rightToLeftLanguage]), a field or
// plain text, reads in a right-to-left isolate of its own whatever
// its paragraph's direction, and a run of a stated left-to-right
// language reads, with the left-to-right runs beside it, as one
// left-to-right isolate in a right-to-left paragraph
// ([slides.EmbedLeftToRight]); the layout reads right-to-left runs of
// one language next to each other as one text, its Latin letters at the
// paragraph's level. Without them, UAX #9 gives the weak and
// neutral characters at a run's ends to its neighbours: a run of Hebrew
// "05/12/2026 15:47" after a Latin label would read left to right, and a
// Latin label's closing colon would go to the label's left in a
// right-to-left paragraph.
//
// The evidence stops there, and so does the rule. A run whose style
// states no language keeps its paragraph's context, and so does a run
// of a left-to-right language that holds a right-to-left letter (text
// typed without switching the proofing language), which the reader
// cuts into pieces of each direction ([directionPieces]). A run's
// language is read with its style's inheritance; altLang is not read.
//
// # Corpus evidence
//
//   - probe, pptx: pptbidi5-languages.pptx, printed by PowerPoint for the
//     web, lays the runs "05/12/2026 15:47" of fa-IR, ur-PK, ar-EG,
//     ar-AE, he and yi after an en-US label, in left-to-right
//     paragraphs, as "15:47 05/12/2026" from left to right, and the
//     datetime12 fields of fa-IR, ur-PK and ar-EG with the time's day
//     period at their left end; in a paragraph marked rtl="1" it lays a
//     fa-IR "abc: " before a he-IL run with its colon at the label's
//     left. It reads altLang nowhere: an en-US run whose altLang is
//     he-IL reads left to right, a he-IL run whose altLang is en-US
//     right to left.
//   - probe, pptx: pptdates4-bidi.pptx prints in PowerPoint, in
//     left-to-right paragraphs, a plain he-IL run "05/12/2026 15:47"
//     after an en-US label as "15:47 05/12/2026" from left to right and
//     the same text in an en-US run unchanged; he-IL "5 דצמבר, 2026" and
//     ar-SA "25 جمادى الثانية، 1448" and "05/12/2026 03:47 م" with their
//     first number at their right end; the he-IL and ar-SA date fields
//     alone, after an en-US label and after a label of their language
//     the same way.
//   - probe, pptx: the same deck prints, in paragraphs marked rtl="1",
//     an en-US label "he-IL datetime12: " with its colon at its right,
//     the label at the line's right and the field's "05/12/2026 17:50"
//     at its left as "17:50 05/12/2026".
func runEmbedding(lang, text string, rtl bool) slides.Embedding {
	primary, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(lang)), "-")
	switch {
	case rightToLeftLanguage(lang):
		return slides.EmbedRightToLeft
	case rtl && primary != "" && primary != "x" && !holdsRightToLeft(text):
		return slides.EmbedLeftToRight
	}
	return slides.EmbedNone
}

// directionPiece is a stretch of a run that reads in one direction.
type directionPiece struct {
	text string
	rtl  bool
}

// maxDirectionPieces caps the pieces [directionPieces] cuts one run into.
// Anti-DoS guard, not spec-mandated: a run typed in the wrong proofing
// language holds a few words of the other script; past the cap the run
// keeps its paragraph's context.
const maxDirectionPieces = 256

// directionPieces cuts a run of a stated left-to-right language lang
// whose text holds a right-to-left letter, or starts with white space
// when afterRTL, into the pieces PowerPoint orders it by, nil for any
// other run: each stretch of right-to-left characters (a letter of class
// R or AL, a character of a right-to-left script's block, the Arabic
// comma among them, and the white space that follows one) reads right
// to left, and every other stretch, numbers
// and Latin punctuation included, reads left to right; the paragraph
// orders the pieces by its direction. UAX #9 alone gives a number after
// a Hebrew word, and the neutrals before it, the right-to-left
// direction. Two right-to-left words that Latin punctuation parts
// ("שלום, עולם") are two pieces in the line's order, as PowerPoint
// prints them, though a Hebrew reader reads them backwards.
//
// The white space that starts a run after a run cut so that its last
// piece reads right to left (afterRTL) reads with that piece, as it
// would in one run: the run is cut although it holds no right-to-left
// letter. The prints show it for runs of one language; runs of two
// left-to-right languages take the same rule. Any other character that
// starts a run (a comma, a full stop, a closing bracket) reads left to
// right, as it does after a right-to-left word in one run.
//
// # Corpus evidence
//
//   - probe, pptx: pptbidi5-languages.pptx, printed by PowerPoint for the
//     web at 08:00 UTC on 6 December 2026, lays the en-US runs "abc
//     דצמבר, 2026", "abc דצמבר، 2026", "abc דצמבר 2026", "abc דצמבר.
//     def", "abc جمادى، 1448", "abc جمادى, 1448", "abc جمادى 1448", "abc
//     جمادى. def" and "abc جمادى (1448)" of left-to-right paragraphs with
//     the number, the Latin comma, full stop and brackets at the right of
//     the right-to-left word and in their order, the Arabic comma and a
//     space after the word at the word's left; in a paragraph marked
//     rtl="1" it lays an en-US "مرحبا بالعالم." with its full stop at the
//     left.
//   - probe, pptx: pptbidi6-runs.pptx, printed by PowerPoint for the web
//     at 16:44 UTC on 6 December 2026, lays the en-US runs "שלום, עולם"
//     and "abc שלום, עולם def" with the first word at the left, the
//     comma, then the second word; "abc שלום עולם 2026" with the second
//     word at the first's left and a space between them; the em dash,
//     colon, hyphen, guillemets and a number after a Hebrew word at its
//     right in their order; "abc ", "דצמבר" and ", 2026" in three en-US
//     runs as the one run; in paragraphs marked rtl="1", "abc שלום, עולם
//     def" from the right as "abc", the first word, the comma, the
//     second word and "def".
//   - probe, pptx: pptdates4-bidi.pptx lays the en-US runs "5 דצמבר,
//     2026" as "5 רבמצד, 2026", "25 جمادى الثانية، 1448" with the Arabic
//     comma and its space at the Arabic's left and 1448 at its right, and
//     "05/12/2026 03:47 م" in its order.
//   - probe, pptx: pptbidi7-runs.pptx, printed by PowerPoint for the web
//     at 16:33 UTC on 7 December 2026, lays the en-US runs "A abc ",
//     "דצמבר" and " 2026", and "B abc דצמבר" and " 2026", as the en-US
//     "C abc " and fr-FR "דצמבר " before an en-US "2026": "abc", two
//     spaces, the Hebrew word, "2026" against it; in a paragraph marked
//     rtl="1", A's runs from the left as "2026", a space, the Hebrew
//     word, "D abc ".
func directionPieces(lang, text string, afterRTL bool) []directionPiece {
	primary, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(lang)), "-")
	if primary == "" || primary == "x" || rightToLeftLanguage(lang) {
		return nil
	}
	if !holdsRightToLeft(text) && (!afterRTL || !startsWithSpace(text)) {
		return nil
	}
	var out []directionPiece
	start, rtl := 0, afterRTL
	for i, c := range text {
		p, _ := bidi.LookupRune(c)
		cls := p.Class()
		r := rightToLeftChar(c, cls) || (rtl && cls == bidi.WS)
		if i > start && r != rtl {
			if len(out) == maxDirectionPieces-1 {
				return nil
			}
			out = append(out, directionPiece{text[start:i], rtl})
			start = i
		}
		rtl = r
	}
	return append(out, directionPiece{text[start:], rtl})
}

// startsWithSpace reports whether text starts with white space, of bidi
// class WS (UAX #9, Table 4).
func startsWithSpace(text string) bool {
	c, n := utf8.DecodeRuneInString(text)
	if n == 0 {
		return false
	}
	p, _ := bidi.LookupRune(c)
	return p.Class() == bidi.WS
}

// rightToLeftChar reports whether c, of bidi class cls, reads right to
// left in a run cut by [directionPieces]: a letter of class R or AL, or a
// character of the Hebrew, Arabic, Syriac, Thaana, N'Ko, Samaritan and
// Mandaic blocks or of the Hebrew and Arabic presentation forms, its
// punctuation and its digits included.
func rightToLeftChar(c rune, cls bidi.Class) bool {
	switch {
	case cls == bidi.R || cls == bidi.AL:
		return true
	case c >= 0x0590 && c <= 0x08FF, c >= 0xFB1D && c <= 0xFDFF, c >= 0xFE70 && c <= 0xFEFF:
		return true
	}
	return false
}

// fieldLanguage returns the language whose direction a date or time
// field whose own run states the language lang reads in: lang, and en-US
// for a run that states none, as the field prints in ([fieldLocale])
// whatever language the text styles above it state. Any other field
// (a slide number) reads in the language its style gives, as a plain
// run does.
//
// # Corpus evidence
//
//   - probe, pptx: pptbidi5-languages.pptx, printed by PowerPoint for the
//     web, lays in a box whose list style gives its first level lang
//     he-IL a datetime12 field that states no language as "8:00 AM" from
//     left to right, after an en-US label, where a plain run of that box
//     that states no language, "05/12/2026 15:47", reads right to left.
//   - probe, pptx: pptbidi6-runs.pptx, printed the same way at 16:44 UTC
//     on 6 December 2026, lays in such a box the datetime12 and
//     datetime1 fields stating no language left to right, in
//     left-to-right and right-to-left paragraphs, and a slide number
//     field stating none before a plain run " / 9" stating none as
//     "9 / 5", the number at the right, in the face of its right-to-left
//     text.
func fieldLanguage(lang string) string {
	if lang == "" {
		return "en-US"
	}
	return lang
}

// rightToLeftLanguage reports whether the language tag lang (BCP 47,
// ECMA-376 Part 1, 21.1.2.3.9 rPr lang) names a language written in a
// right-to-left script: its primary subtag one written so by default
// (CLDR likely-subtags and the scripts' direction, UAX #9 Table 4:
// Arabic, Hebrew and Hebrew's former code iw, Persian, Urdu, Pashto,
// Sindhi, Uyghur, Dhivehi, Syriac, Central Kurdish, Yiddish and N'Ko), or
// a script subtag that names a right-to-left script whatever its
// language (the Arabic, Hebrew, Syriac, Thaana, N'Ko, Samaritan and
// Mandaic scripts, those whose blocks [rightToLeftChar] reads right to
// left), as Office writes Kurdish in the Arabic script, ku-Arab-IQ.
//
// # Corpus evidence
//
//   - probe, pptx: pptdates4-languages.pptx, printed by PowerPoint for
//     the web on 7 December 2026 at 16:41 UTC, lays the date fields of a
//     ku-Arab-IQ run right to left, after an en-US label: the year of
//     its long date at its left, the day's name at its right.
func rightToLeftLanguage(lang string) bool {
	tag := strings.Split(strings.ToLower(strings.TrimSpace(lang)), "-")
	switch tag[0] {
	case "ar", "he", "iw", "fa", "ur", "ps", "sd", "ug", "dv", "syr", "ckb", "yi", "nqo":
		return true
	}
	if len(tag) > 1 {
		switch tag[1] {
		case "arab", "hebr", "syrc", "thaa", "nkoo", "samr", "mand":
			return true
		}
	}
	return false
}

// holdsRightToLeft reports whether text holds a character of a strong
// right-to-left class, R or AL (UAX #9, Table 4).
func holdsRightToLeft(text string) bool {
	for _, r := range text {
		if r < 0x0590 {
			continue
		}
		p, _ := bidi.LookupRune(r)
		if c := p.Class(); c == bidi.R || c == bidi.AL {
			return true
		}
	}
	return false
}

// maxTabInterval caps the default tab interval at 1584 points, 22 inches,
// the widest slide PowerPoint makes. Anti-DoS guard, not spec-mandated:
// a wider interval puts every default stop past the text.
const maxTabInterval = 1584

// maxTabStops caps a paragraph's tab stops. Anti-DoS guard, not
// spec-mandated: PowerPoint keeps at most 32.
const maxTabStops = 64

// tabStopsCut is the warning of a paragraph's tab stops past [maxTabStops].
var tabStopsCut = fmt.Sprintf("a paragraph's tab stops past %d are left out", maxTabStops)

// emuOf returns the EMU attribute local along c in points, 0 when unset.
func emuOf(c chain, local string) float64 {
	v, ok := c.attr(local)
	if !ok {
		return 0
	}
	pt, _ := ooxml.EMU(v)
	return pt
}

// spacing reads a spacing element (21.1.2.2.5 lnSpc, 21.1.2.2.10 spcBef,
// 21.1.2.2.9 spcAft): a percentage of the line as a fraction, or points.
func spacing(e *ooxml.Element) (pct, pts float64) {
	if p := e.Child(ooxml.NSA, "spcPct"); p != nil {
		return percentAny(attr(p, "val")), 0
	}
	if p := e.Child(ooxml.NSA, "spcPts"); p != nil {
		n, _ := ooxml.Int(attr(p, "val"))
		return 0, max(0, min(float64(n)/100, maxSpacingPoints))
	}
	return 0, 0
}

// percentAny parses a percentage that may pass 100% ("150000" or "150%")
// as a fraction, at most [maxSpacingPercent].
func percentAny(v string) float64 {
	v = strings.TrimSpace(v)
	if s, ok := strings.CutSuffix(v, "%"); ok {
		f, err := strconv.ParseFloat(s, 64)
		if err != nil || math.IsNaN(f) {
			return 0
		}
		return max(0, min(maxSpacingPercent, f/100))
	}
	n, _ := ooxml.Int(v)
	return max(0, min(maxSpacingPercent, float64(n)/100000))
}

// fieldOf maps a field type (ECMA-376 Part 1, 21.1.2.2.4 fld type) to
// the model's field: slidenum, the datetime formats the clause names
// (datetime10 to datetime13 being times) with datetimeFigureOut, and
// anything else as the text the file saved, a type that only starts as a
// date's does among them, as PowerPoint prints it.
//
// # Corpus evidence
//
//   - libreoffice/pptx: sd/tdf126324.pptx's field of a type made of
//     "datetime" followed by quotes and digits prints in PowerPoint the
//     "17" the file saved, not a date.
func fieldOf(typ string) slides.Field {
	switch typ {
	case "slidenum":
		return slides.FieldSlideNumber
	case "datetime10", "datetime11", "datetime12", "datetime13":
		return slides.FieldTime
	case "datetimeFigureOut":
		return slides.FieldDate
	}
	if _, ok := usDateFormats[typ]; ok {
		return slides.FieldDate
	}
	return slides.FieldNone
}

// underline maps an ST_TextUnderlineType (ECMA-376 Part 1, 20.1.10.82)
// onto whether the run is underlined, the line's style and whether it is
// heavy. The long dashes and the dash-dot patterns draw as dashes and the
// double wavy line as a wavy line, in PowerPoint's patterns
// ([underlineKind]).
// words underlines the spaces too: PowerPoint draws it as sng, against
// the clause's "just the words and not the spaces between them".
//
// # Corpus evidence
//
//   - litho/pptx: text-character-format prints in PowerPoint dbl as two
//     lines, heavy at twice sng's thickness, dotted, dash, dashLong and
//     the dot-dash patterns as dots and dashes, wavy and wavyHeavy as one
//     wavy line, wavyDbl as two, and words under the spaces too.
//   - openxmlsdk/pptx: O14ISOStrict uDbl_rprU_UnderlineDouble prints two
//     0.72 pt lines 1.44 pt apart at 18 pt.
func underline(v string) (bool, css.DecorationStyle, bool) {
	switch v {
	case "", "none":
		return false, css.DecorationSolid, false
	case "dbl":
		return true, css.DecorationDouble, false
	case "heavy":
		return true, css.DecorationSolid, true
	case "dotted":
		return true, css.DecorationDotted, false
	case "dottedHeavy":
		return true, css.DecorationDotted, true
	case "dash", "dashLong", "dotDash", "dotDotDash":
		return true, css.DecorationDashed, false
	case "dashHeavy", "dashLongHeavy", "dotDashHeavy", "dotDotDashHeavy":
		return true, css.DecorationDashed, true
	case "wavy", "wavyDbl":
		return true, css.DecorationWavy, false
	case "wavyHeavy":
		return true, css.DecorationWavy, true
	}
	return true, css.DecorationSolid, false
}

// underlineKind returns the PowerPoint underline kind of an
// ST_TextUnderlineType (ECMA-376 Part 1, 20.1.10.82) whose geometry is
// PowerPoint's own ([slides.RunStyle.UnderlineOffice]): its pattern is the
// same, heavy or not.
func underlineKind(v string) css.OfficeUnderline {
	switch v {
	case "dotted", "dottedHeavy":
		return css.PowerPointDotted
	case "dash", "dashHeavy":
		return css.PowerPointDash
	case "dashLong", "dashLongHeavy":
		return css.PowerPointDashLong
	case "dotDash", "dotDashHeavy":
		return css.PowerPointDotDash
	case "dotDotDash", "dotDotDashHeavy":
		return css.PowerPointDotDotDash
	case "wavyDbl":
		return css.PowerPointWavyDouble
	case "wavy":
		return css.PowerPointWavy
	case "wavyHeavy":
		return css.PowerPointWavyHeavy
	}
	return css.OfficeUnderlineNone
}

// hasText reports whether a run holds text.
func hasText(runs []slides.Run) bool {
	for _, r := range runs {
		if r.Text != "" {
			return true
		}
	}
	return false
}

// runStyle resolves a run's properties along c (21.1.2.3.9 rPr): faces
// with theme fonts resolved, size, weight, slant, underline, strike,
// spacing, capitals, baseline, colour, highlight, language and the
// effects drawn from its glyphs ([reader.textEffects]).
//
// # Corpus evidence
//
//   - libreoffice/pptx: sd/tdf118776's text of noFill prints nothing.
//   - libreoffice/pptx: sd/tdf127129.pptx prints its highlighted 18-point
//     Arial run over a green box 20.18 points tall, the face's ascent and
//     descent, as wide as the run.
func (r *reader) runStyle(c chain, sc scope) slides.RunStyle {
	s := slides.RunStyle{Size: defaultTextSize}
	// seen numbers each face from 1 in the order of Families.
	seen := map[string]uint8{}
	var n uint8
	for _, script := range []string{"latin", "ea", "cs", "sym"} {
		if f := c.child(script); f != nil {
			name := sc.theme.font(attr(f, "typeface"))
			if name != "" && seen[name] == 0 {
				n++
				seen[name] = n
				s.Families = append(s.Families, name)
			}
			switch script {
			case "ea":
				s.EastAsian = seen[name]
			case "cs":
				s.ComplexScript = seen[name]
			}
		}
	}
	if len(s.Families) == 0 && sc.theme.Minor.Latin != "" {
		s.Families = []string{sc.theme.Minor.Latin}
	}
	if v, ok := c.attr("sz"); ok {
		if n, ok := ooxml.Int(v); ok && n > 0 {
			s.Size = min(float64(n)/100, maxTextSize)
		}
	}
	s.NoKerning = unkerned(c, s.Size, r.defaultText == nil)
	if v, ok := c.attr("b"); ok {
		s.Bold = ooxml.OnOff(v, true)
	}
	if v, ok := c.attr("i"); ok {
		s.Italic = ooxml.OnOff(v, true)
	}
	if v, ok := c.attr("u"); ok {
		s.Underline, s.UnderlineStyle, s.UnderlineHeavy = underline(v)
		s.UnderlineOffice = underlineKind(v)
	}
	if v, ok := c.attr("strike"); ok {
		s.Strike = v == "sngStrike" || v == "dblStrike"
		s.DoubleStrike = v == "dblStrike"
	}
	if v, ok := c.attr("spc"); ok {
		if n, ok := ooxml.Int(v); ok {
			s.Spacing = max(-maxTextSize, min(float64(n)/100, maxTextSize))
		}
	}
	switch v, _ := c.attr("cap"); v {
	case "all":
		s.Caps = slides.CapsAll
	case "small":
		s.Caps = slides.CapsSmall
	}
	if v, ok := c.attr("baseline"); ok {
		if n, ok := ooxml.Int(v); ok {
			// The shift as a fraction of the size, ST_Percentage in
			// thousandths of a percent.
			s.Rise = max(-1, min(float64(n)/100000, 1))
			switch {
			case n > 0:
				s.Script = slides.Superscript
			case n < 0:
				s.Script = slides.Subscript
			}
		}
	}
	if fill := c.first("solidFill", "gradFill", "noFill", "pattFill", "blipFill", "grpFill"); fill != nil {
		switch fill.Local {
		case "solidFill":
			if col, ok := sc.color(fill, nil); ok {
				s.Color = col
			}
		case "gradFill":
			if col, ok := sc.color(fill.Child(ooxml.NSA, "gsLst").Child(ooxml.NSA, "gs"), nil); ok {
				s.Color = col
			}
		case "pattFill":
			if col, ok := sc.color(fill.Child(ooxml.NSA, "fgClr"), nil); ok {
				s.Color = col
			}
		case "noFill":
			// Text of no fill paints nothing: a transparent colour, which
			// the zero colour, black, is not.
			s.Color = css.Color{R: 1, G: 1, B: 1}
		}
	} else if col, ok := sc.resolver(nil)("tx1"); ok {
		s.Color = col
	}
	r.underlineApart(c, sc, &s)
	if h := c.child("highlight"); h != nil {
		if col, ok := sc.color(h, nil); ok {
			s.Highlight = col
		}
	}
	if v, ok := c.attr("lang"); ok {
		s.Lang = v
	}
	if lst := c.first("effectLst", "effectDag"); lst != nil {
		s.Effects = r.textEffects(lst, sc)
	}
	s.Paint = r.runPaint(c, sc)
	return s
}

// builtInKern is the kern, in hundredths of a point, PowerPoint gives a
// run of a presentation that has no default text style and states no
// kern ([unkerned]).
const builtInKern = 1200

// unkerned reports whether a run of size points is set without the
// font's pair kerning: kern along c, the least size in hundredths of a
// point that kerns (ECMA-376 Part 1, 21.1.2.3.9 rPr kern), is above size
// or 0. Where no kern is stated along the chain (run, paragraph, list
// styles, master, the presentation's default text style), the clause
// kerns every size; PowerPoint kerns none when the presentation has a
// default text style (19.2.1.8 defaultTextStyle), and gives the run
// [builtInKern] when it has none (builtIn). The stated size decides,
// before any autofit scale.
//
// # Corpus evidence
//
//   - libreoffice/pptx, litho/pptx, openxmlsdk/pptx, poi/pptx: the slide
//     text PowerPoint prints in Calibri at or over a stated kern of 1200
//     (2,296 words holding a pair of Carlito's, 202 runs of one size)
//     takes 0.89 of Carlito's kerning by a least-squares fit of each
//     word's width between its first and last glyph, the median word 0.98;
//     Arial in the same case, 0.93 of Arial's own pairs (9 words). Under
//     it, 580 Calibri words take 0.07 and 76 Arial words -0.11: not
//     kerned.
//   - probe, pptx: 14 pt Arial text boxes with kern 1200 in 24 decks, 93
//     words holding a pair, take 0.96 of Arial's kerning.
//   - probe, pptx: PowerPoint for the web prints a text box of pair-heavy
//     words at 18 and 10 points, in Calibri and Arial, its presentation's
//     default text style, master and layouts stating no kern: at kern 1200
//     its 18-point line kerned ("AVATAR" 55.18 points in Calibri, 66.98 in
//     Arial) and its 10-point line not; at kern 0 and with no kern stated
//     both lines word for word as wide as at kern 2400, unkerned
//     ("AVATAR" 60.14 and 72.00 points; 16 words a line).
//   - litho/pptx text-autofit: 20 pt text shrunk to 5 pt by its autofit
//     scale stays kerned.
func unkerned(c chain, size float64, builtIn bool) bool {
	n := builtInKern
	if v, ok := c.attr("kern"); ok {
		k, ok := ooxml.Int(v)
		if !ok {
			return true
		}
		n = k
	} else if !builtIn {
		return true
	}
	return n == 0 || float64(n)/100 > size
}

// underlineApart reads the underline's own fill and line along c
// (ECMA-376 Part 1, 21.1.2.3.9 rPr): uFill, a fill whose colour fills the
// underline, and uLn, a line PowerPoint strokes around it, its width and
// its fill's colour; uFillTx and uLnTx, the text's own, leave them to the
// text.
func (r *reader) underlineApart(c chain, sc scope, s *slides.RunStyle) {
	if f := c.first("uFill", "uFillTx"); f != nil && f.Local == "uFill" {
		if col, ok := sc.color(f.Child(ooxml.NSA, "solidFill"), nil); ok {
			s.UnderlineColor = col
		}
	}
	if l := c.first("uLn", "uLnTx"); l != nil && l.Local == "uLn" {
		if w := emuAttr(l, "w"); numeric.PositiveFinite(w) {
			s.UnderlineWidth = w
		}
		if col, ok := sc.color(l.Child(ooxml.NSA, "solidFill"), nil); ok {
			s.UnderlineLineColor = col
		}
	}
}

// runPaint reads how a run's properties paint its glyphs otherwise than
// filled in one colour, along c (21.1.2.3.9 rPr): unfilled (20.1.8.44
// noFill) under a line, a gradient (20.1.8.33 gradFill) along its linear
// angle (20.1.8.41 lin) or from the run's centre for a path gradient
// (20.1.8.46 path), a preset pattern (20.1.8.47 pattFill), and the run's
// line (20.1.2.2.24 ln) in its colour, a gradient line in its first
// stop's, at its width rounded to whole pixels at 100 an inch, one at
// least, dashed as the line is. It returns nil for a run of a solid fill
// or of no fill, and no line. A picture fill (20.1.8.14 blipFill) is
// drawn in the run's colour, with a warning.
//
// # Corpus evidence
//
//   - libreoffice/pptx: sd/tdf118776 prints in PowerPoint its run of no
//     fill and no line as nothing, no text either.
//   - litho/pptx: text-fill-effects prints in PowerPoint lines of 1.5 and
//     2.25 points around 40 point runs as strokes 1.4404 and 2.1605 points
//     wide, two and three pixels at 100 an inch; the second dashed 4 and 3
//     widths, the gradient line as the stroke's outline filled with a
//     shading.
//   - openxmlsdk/pptx: presentation/Text_withEffects_100chars prints a
//     title's line of a point as a stroke 0.72 points wide, one pixel.
func (r *reader) runPaint(c chain, sc scope) *css.OfficeTextPaint {
	var p css.OfficeTextPaint
	set := false
	switch fill := c.first("solidFill", "gradFill", "noFill", "pattFill", "blipFill", "grpFill"); {
	case fill == nil:
	case fill.Local == "noFill":
		// Text of no fill and no line prints nothing, no text either: its
		// transparent colour paints it so (see [reader.runStyle]).
		p.NoFill = true
	case fill.Local == "pattFill":
		if f, ok := r.fillChoice(&fillCtx{sc: sc}, fill); ok && f.Kind == slides.FillPattern {
			p.Pattern, p.PatternColor, p.PatternBackground = f.Pattern, f.Color, f.Background
			set = true
		}
	case fill.Local == "blipFill":
		r.warn(warn.ContentUnsupported, warn.Approximated, "a picture filling text is drawn in the text's colour")
	case fill.Local == "gradFill":
		if g := r.gradient(&fillCtx{sc: sc}, fill); g != nil {
			p.Angle, p.Radial = g.Angle, g.Radial
			stops := g.Blend
			if stops == nil {
				stops = g.Stops
			}
			for _, st := range stops {
				p.Gradient = append(p.Gradient, css.OfficeStop{Pos: st.Position, Color: st.Color})
			}
			set = true
		}
	}
	var srcs []lineSource
	for _, e := range c {
		if ln := e.Child(ooxml.NSA, "ln"); ln != nil {
			srcs = append(srcs, lineSource{ln, &fillCtx{sc: sc}})
		}
	}
	if l := r.lineOf(srcs); l.Color.A > 0 && !zeroWidth(srcs) && numeric.PositiveFinite(l.Width) {
		w := max(math.Round(l.Width/runLinePixel), 1) * runLinePixel
		p.Outline, set = &css.OfficeOutline{Color: l.Color, Width: w, RoundCap: l.Cap == slides.CapRound}, true
		// The dash was resolved at the line's own width; the stroke is
		// drawn at w.
		for _, d := range l.Dash {
			p.Outline.Dash = append(p.Outline.Dash, float64(d*w)/l.Width)
		}
	}
	if !set {
		return nil
	}
	return &p
}

// runLinePixel is a pixel at 100 pixels an inch, in points: PowerPoint
// strokes a run's line at its width rounded to whole ones (see
// [reader.runPaint]).
const runLinePixel = 0.72

// linkStyle gives a hyperlink run the theme's hyperlink colour over the
// run's own, and an underline, as Impress imports a run with a
// hlinkClick, unless the link asks for the text's colour (the Office 2019
// hlinkClr extension of 21.1.2.3.5 hlinkClick, val "tx").
//
// # Corpus evidence
//
//   - libreoffice/pptx: sd/bnc887230's link run of colour CCCCFF prints in the
//     theme's hlink, 0000FF.
func (r *reader) linkStyle(s *slides.RunStyle, h *ooxml.Element, sc scope) {
	s.Underline = true
	for _, ext := range h.Child(ooxml.NSA, "extLst").Kids() {
		for _, k := range ext.Kids() {
			if k.Local == "hlinkClr" && attr(k, "val") == "tx" {
				return
			}
		}
	}
	if col, ok := sc.resolver(nil)("hlink"); ok {
		s.Color = col
	}
}

// bullet resolves a paragraph's bullet along its chain (21.1.2.4): the
// first of buNone, buChar, buAutoNum and buBlip sets the kind; the font,
// colour and size come each from the first element that sets them.
//
// # Corpus evidence
//
//   - libreoffice/pptx: sd/bnc862510_5's buChar "••" prints one bullet.
//   - libreoffice/pptx: sd/bnc862510_5's and sd/n862510_2's diagram
//     bullets, of no face in any level, print in Calibri, the text's face,
//     at its advance, 0.4975 em.
func (r *reader) bullet(pc chain, ts *textStyles) *slides.Bullet {
	kind, holder := pc.firstWith("buNone", "buChar", "buAutoNum", "buBlip")
	if kind == nil || kind.Local == "buNone" {
		return nil
	}
	b := &slides.Bullet{}
	switch kind.Local {
	case "buChar":
		// Impress draws a bullet of one character: the first of a longer
		// buChar char.
		b.Kind, b.Char = slides.BulletChar, firstRune(attr(kind, "char"))
		if b.Char == "" {
			return nil
		}
	case "buAutoNum":
		// A stated start restarts the count; none continues it
		// (slides.Bullet.StartAt 0).
		b.Kind, b.Format = slides.BulletNumber, attr(kind, "type")
		if n, ok := intAttr(kind, "startAt"); ok && n >= 1 {
			b.StartAt = min(n, maxStartAt)
		}
		if b.Format == "" {
			b.Format = "arabicPeriod"
		}
	case "buBlip":
		ref := ooxml.ParsePicture(&ooxml.Element{Space: ooxml.NSPic, Local: "pic", Children: []*ooxml.Element{
			{Space: ooxml.NSA, Local: "blipFill", Children: kind.Children},
		}})
		b.Kind, b.Picture = slides.BulletPicture, r.pictureOf(ts.partOf(holder), ref)
		if b.Picture == nil {
			b.Kind, b.Char = slides.BulletChar, "•"
		}
	}
	// A bullet character no level gives a face follows the text's face,
	// as buFontTx asks (21.1.2.4.7): it draws in its paragraph's first
	// run's face.
	if f := pc.first("buFont", "buFontTx"); f != nil && f.Local == "buFont" {
		if name := ts.sc.theme.font(attr(f, "typeface")); name != "" {
			b.Families = []string{name}
		}
	}
	if c := pc.first("buClr", "buClrTx"); c != nil && c.Local == "buClr" {
		if col, ok := ts.sc.color(c, nil); ok {
			b.Color = col
		}
	}
	if z := pc.first("buSzPct", "buSzPts", "buSzTx"); z != nil {
		switch z.Local {
		case "buSzPct":
			b.Scale = percentAny(attr(z, "val"))
			if b.Scale < 0.25 || b.Scale > 4 {
				b.Scale = max(0.25, min(4, b.Scale))
			}
		case "buSzPts":
			n, _ := ooxml.Int(attr(z, "val"))
			b.Points = max(0, min(float64(n)/100, maxTextSize))
		}
	}
	return b
}

// firstRune returns the first character of s, "" for none.
func firstRune(s string) string {
	for _, r := range s {
		return string(r)
	}
	return ""
}

// empty reports whether a text body holds no text.
func empty(b *slides.TextBody) bool {
	for _, p := range b.Paragraphs {
		if hasText(p.Runs) {
			return false
		}
	}
	return true
}

// plain returns a text body's text, its paragraphs and line breaks joined
// by spaces.
func plain(b *slides.TextBody) string {
	var sb strings.Builder
	for _, p := range b.Paragraphs {
		for _, run := range p.Runs {
			if run.Break {
				sb.WriteByte(' ')
				continue
			}
			sb.WriteString(run.Text)
		}
		sb.WriteByte(' ')
	}
	return strings.Join(strings.Fields(sb.String()), " ")
}

// attrs returns the attributes of the name and value pairs kv.
func attrs(kv ...string) []xml.Attr {
	var out []xml.Attr
	for i := 0; i+1 < len(kv); i += 2 {
		out = append(out, xml.Attr{Name: xml.Name{Local: kv[i]}, Value: kv[i+1]})
	}
	return out
}

// nsA14 is the namespace of the DrawingML extensions of Office 2010, whose
// a14:m holds an Office Math zone in a text paragraph.
const nsA14 = "http://schemas.microsoft.com/office/drawing/2010/main"

// equation reads the Office Math zone of a paragraph, an m:oMathPara or
// m:oMath (ECMA-376 Part 1, 22.1.2.78 and 22.1.2.77), whose math runs
// take their DrawingML run properties (a:rPr) over the paragraph's chain
// pc as text runs do; nil when it holds nothing to draw. A presentation
// has no math settings: Word's defaults apply (22.1.2.62).
func (r *reader) equation(zone *ooxml.Element, pc chain, ts *textStyles) *omml.Equation {
	q := omml.Read(zone, omml.Options{Settings: omml.DefaultSettings(), Run: func(mr *ooxml.Element) omml.RunStyle {
		st := r.runStyle(runChain(mr.Child(ooxml.NSA, "rPr"), pc), ts.sc)
		c := st.Color
		if c == (css.Color{}) {
			c = css.Color{A: 1}
		}
		cl := func(v float64) float64 { return min(max(v, 0), 1) }
		return omml.RunStyle{Size: st.Size, Color: typeset.Color{R: cl(c.R), G: cl(c.G), B: cl(c.B), A: cl(c.A)}}
	}})
	if q == nil {
		return nil
	}
	for _, w := range q.Warnings() {
		r.warn(w.Code, w.Effect, w.Message)
	}
	return q
}

// displayAlign returns the alignment of a paragraph holding a display
// equation of justification j (22.1.2.51 jc): centred, the default for
// centerGroup, else left or right.
func displayAlign(j omml.Justify) css.TextAlign {
	switch j {
	case omml.Left:
		return css.AlignLeft
	case omml.Right:
		return css.AlignRight
	case omml.Center, omml.CenterGroup:
	}
	return css.AlignCenter
}

// maxMathDepth bounds the nesting of an Office Math zone that mathText
// walks. Anti-DoS guard, not spec-mandated: an equation nests a few
// levels of fractions, scripts and radicals.
const maxMathDepth = 64

// mathText returns the text of the m:t elements of an Office Math zone
// (ECMA-376 Part 1, 22.1.2.116 t), in document order: the equation as its
// plain text, as a Word document's equation is drawn.
func mathText(e *ooxml.Element) string {
	var b strings.Builder
	var walk func(x *ooxml.Element, depth int)
	walk = func(x *ooxml.Element, depth int) {
		if depth > maxMathDepth || b.Len() > maxMathBytes {
			return
		}
		if x.Is(ooxml.NSM, "t") {
			b.WriteString(x.Text)
		}
		for _, c := range x.Kids() {
			walk(c, depth+1)
		}
	}
	walk(e, 0)
	return b.String()
}

// maxMathBytes bounds the bytes of one equation's text. Anti-DoS guard,
// not spec-mandated: an equation holds a few dozen characters.
const maxMathBytes = 8192

// zeroWidth reports a run outline whose first width stated is 0 (ECMA-376
// Part 1, 20.1.2.2.24 ln w): the run is drawn without an outline, where a
// shape's line of width 0 prints at the narrowest width
// ([ooxml.OfficeLineWidth]).
func zeroWidth(srcs []lineSource) bool {
	for _, s := range srcs {
		if w, ok := s.ln.Attr("w"); ok {
			v, ok := ooxml.EMU(w)
			return ok && v == 0
		}
	}
	return false
}
