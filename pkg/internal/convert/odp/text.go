package odp

import (
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/convert/slides"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/intconv"
	"github.com/gotenberg/litho/pkg/internal/odf"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// defaultFontSize is the size of text no style sizes: the built-in
// "standard" style's 18 points.
const defaultFontSize = 18

// maxListDepth bounds the nesting of text:list elements read: 10, the
// levels of a list style (ODF 1.3, Part 3, 19.840); deeper lists take
// the last level.
const maxListDepth = 10

// textCtx is what the text of one shape reads: its styles, its page,
// and the colour behind it, which an automatic text colour contrasts with.
type textCtx struct {
	ss *shapeStyle
	pc *pageCtx
	bg css.Color
}

// textBody reads the paragraphs and lists of container, a draw:text-box
// or a shape (ODF 1.3, Part 3, 10.4.3 and 10.3).
//
// # Corpus evidence
//
//   - libreoffice/odp: sd/tdf148966-withflag.odp spaces its 44-point lines
//     52.78 points apart, 1.2 times their size, as the draw:text-style-name
//     of its shape asks with style:font-independent-line-spacing.
//   - probe, odp: independent-lines.odp: the same spacing named by the text
//     style of a frame spaces its lines 1.2 times their size; named by its
//     paragraphs' own style it changes nothing.
func (r *reader) textBody(container *odf.Element, ss *shapeStyle, pc *pageCtx) *slides.TextBody {
	tb := &slides.TextBody{}
	if container == nil {
		return tb
	}
	tc := &textCtx{ss: ss, pc: pc, bg: r.backdrop(ss, pc)}
	r.blocks(container, tc, listCtx{}, &tb.Paragraphs, 0)
	// Impress spaces an OpenDocument text by its faces' metrics unless the
	// style asks for font-independent lines (ODF 1.3, Part 3, 20.330), and
	// stacks its paragraphs by the larger of their spacings. The shape's
	// text style sets the spacing for the whole text, as no paragraph's
	// own style does.
	tb.FontLineSpacing = true
	for _, l := range slices.Concat(ss.text, ss.shapeText) {
		if v, ok := l.para.Lookup("style:font-independent-line-spacing"); ok {
			tb.FontLineSpacing = v != "true"
		}
	}
	tb.MaxParagraphSpacing = true
	tb.FieldBreakLine = r.fieldBreakLine
	return tb
}

// backdrop returns the colour an automatic text colour is chosen against:
// the shape's fill, else the slide's background, else white; a gradient
// stands for its first stop.
func (r *reader) backdrop(ss *shapeStyle, pc *pageCtx) css.Color {
	white := css.Color{R: 1, G: 1, B: 1, A: 1}
	of := func(f slides.Fill) (css.Color, bool) {
		switch f.Kind {
		case slides.FillSolid:
			return f.Color, f.Color.A > 0
		case slides.FillGradient:
			if f.Gradient != nil && len(f.Gradient.Stops) > 0 {
				return f.Gradient.Stops[0].Color, true
			}
		case slides.FillPattern:
			return f.Background, f.Background.A > 0
		case slides.FillNone, slides.FillPicture:
		}
		return css.Color{}, false
	}
	if c, ok := of(r.fill(ss.graphic, "solid")); ok {
		return c
	}
	if c, ok := of(pc.background); ok {
		return c
	}
	return white
}

// listCtx is where a paragraph sits in lists: the list style in force,
// its level, 0 for the first, and whether it opens a list item.
type listCtx struct {
	style  *odf.ListStyle
	level  int
	inList bool
	header bool
	first  bool
	item   *odf.Element
	// listStart marks the first item of a list that does not continue
	// another's numbering (19.791 text:continue-numbering, 19.790
	// text:continue-list).
	listStart bool
}

// blocks reads the paragraphs, headings and lists of el into out.
func (r *reader) blocks(el *odf.Element, tc *textCtx, lc listCtx, out *[]slides.Paragraph, depth int) {
	for _, k := range el.Children {
		if !r.tick() {
			return
		}
		switch {
		case k.Is(odf.NSText, "p"), k.Is(odf.NSText, "h"):
			if r.paras >= maxParagraphs {
				r.warn("too-many-paragraphs", warn.LimitReached, warn.Omitted, fmt.Sprintf("paragraphs past %d are not read", maxParagraphs))
				return
			}
			r.paras++
			*out = append(*out, r.paragraph(k, tc, lc))
			lc.first = false
		case k.Is(odf.NSText, "list"):
			if depth >= maxListDepth*2 {
				continue
			}
			nl := listCtx{inList: true, style: lc.style}
			if lc.inList {
				nl.level = min(lc.level+1, maxListDepth-1)
			}
			if name := k.A(odf.NSText, "style-name"); name != "" {
				if ls := r.styles.List(tc.ss.scope, name); ls != nil {
					nl.style = ls
				}
			}
			fresh := k.A(odf.NSText, "continue-numbering") != "true" && k.A(odf.NSText, "continue-list") == ""
			for _, item := range k.Children {
				if item.Is(odf.NSText, "list-item") || item.Is(odf.NSText, "list-header") {
					ic := nl
					ic.header, ic.first, ic.item = item.Is(odf.NSText, "list-header"), true, item
					ic.listStart, fresh = fresh, false
					r.blocks(item, tc, ic, out, depth+1)
				}
			}
		case k.Is(odf.NSText, "section"):
			r.blocks(k, tc, lc, out, depth+1)
		}
	}
}

// paraState is a paragraph's properties as its layers set them (ODF 1.3,
// Part 3, 17.6 style:paragraph-properties).
type paraState struct {
	align                    css.TextAlign
	marginL, marginR, indent float64
	spacing, spacingPts      float64
	atLeast                  float64
	before, after            float64
	rtl                      bool
	tabs                     []float64
	defaultTab               float64
}

// applyPara lays the paragraph properties p over ps; direction says
// whether their style:writing-mode sets the paragraphs' direction, which
// an automatic graphic or presentation style's does not: Impress takes
// it for the shape's text writing mode, so a paragraph keeps the
// direction of the default style or a common style. Start and end read
// as left and right in a document LibreOffice wrote
// ([odf.AbsoluteStartEnd]).
//
// # Corpus evidence
//
//   - probe, odp: frames of a flat presentation whose default graphic style
//     is rl-tb print right to left with an automatic graphic or
//     presentation style of lr-tb, left to right with a common graphic
//     style or a paragraph style of lr-tb.
//   - libreoffice/odp: sd/tdf128985's outline, of an automatic lr-tb style,
//     prints its bullet right of its text, and its paragraph of
//     fo:text-align start at the left: LibreOfficeDev 7.2 wrote it.
//   - probe, odp: through gotenberg/gotenberg:9.4.1, right-to-left
//     paragraphs aligned start print at the left of their frame and those
//     aligned end at the right under the generator LibreOffice 7.4; at the
//     right and the left under none and Apache OpenOffice 4.1.
func (r *reader) applyPara(ps *paraState, p odf.Props, direction bool) {
	switch p.Get("fo:text-align") {
	case "start":
		ps.align = css.AlignStart
		if r.absoluteAlign {
			ps.align = css.AlignLeft
		}
	case "end":
		ps.align = css.AlignEnd
		if r.absoluteAlign {
			ps.align = css.AlignRight
		}
	case "left":
		ps.align = css.AlignLeft
	case "right":
		ps.align = css.AlignRight
	case "center":
		ps.align = css.AlignCenter
	case "justify":
		ps.align = css.AlignJustify
	}
	length := func(key string, dst *float64) {
		if v, ok := odf.Length(p.Get(key)); ok {
			*dst = v
		}
	}
	length("fo:margin-left", &ps.marginL)
	length("fo:margin-right", &ps.marginR)
	length("fo:text-indent", &ps.indent)
	length("fo:margin-top", &ps.before)
	length("fo:margin-bottom", &ps.after)
	// fo:line-height and style:line-height-at-least replace each other
	// (ODF 1.3, Part 3, 20.204 and 20.327): the last layer that sets
	// either decides.
	if v := p.Get("fo:line-height"); v != "" {
		if f, ok := odf.Percent(v); ok && f > 0 {
			ps.spacing, ps.spacingPts, ps.atLeast = f, 0, 0
		} else if l, ok := odf.Length(v); ok && l > 0 {
			ps.spacing, ps.spacingPts, ps.atLeast = 0, l, 0
		} else if v == "normal" {
			ps.spacing, ps.spacingPts, ps.atLeast = 1, 0, 0
		}
	}
	if l, ok := odf.Length(p.Get("style:line-height-at-least")); ok && l > 0 {
		ps.spacing, ps.spacingPts, ps.atLeast = 1, 0, l
	}
	if l, ok := odf.Length(p.Get("style:tab-stop-distance")); ok && l > 0 {
		ps.defaultTab = l
	}
	if l, ok := odf.Length(p.Get("style:line-spacing")); ok && l != 0 {
		r.warn("line-spacing", warn.ContentUnsupported, warn.Approximated, "a paragraph's leading is not applied")
	}
	switch v := p.Get("style:writing-mode"); {
	case !direction:
	case v == "rl-tb", v == "rl":
		ps.rtl = true
	case v == "lr-tb", v == "lr":
		ps.rtl = false
	}
	if ts := p.Child("style:tab-stops"); ts != nil {
		ps.tabs = nil
		for _, t := range ts.All(odf.NSStyle, "tab-stop") {
			if v, ok := odf.Length(t.A(odf.NSStyle, "position")); ok && len(ps.tabs) < maxTabStops {
				ps.tabs = append(ps.tabs, v)
			}
		}
	}
}

// maxTabStops bounds the tab stops of one paragraph: 64. Anti-DoS guard,
// not spec-mandated: a slide's paragraph sets a handful.
const maxTabStops = 64

// runState is a run's style as its layers set it (ODF 1.3, Part 3, 17.7
// style:text-properties), the automatic colour kept apart until the
// background is known.
type runState struct {
	style slides.RunStyle
	auto  bool
	// colored marks a colour a paragraph or span style of the run's own
	// sets, which a link's text keeps ([linkColor]).
	colored bool
	// scale is the size the text position gives the text, a fraction of
	// its font size, 0 for none.
	scale                 float64
	latin, asian, complex string
	// latinFixed marks a Western family of fixed pitch (ODF 1.3, Part 3,
	// 19.511 style:font-pitch).
	latinFixed bool
	// latinGeneric is the CSS generic family the Western face's
	// declaration names, read for the text of a Fontwork shape alone.
	latinGeneric  string
	lang, country string
	// scripts are the size, weight, posture and language of Asian and
	// complex text, which a style sets apart from the Western text's.
	scripts [2]scriptText
}

// scriptText is the text properties a style gives Asian or complex text
// apart from Western text: the -asian and -complex counterparts of
// fo:font-size, fo:font-weight, fo:font-style, fo:language and fo:country
// (ODF 1.3, Part 3, 20.270 to 20.281). A size of 0 is Impress's default,
// [defaultFontSize] for every script.
//
// # Corpus evidence
//
//   - probe, odp: through gotenberg/gotenberg:9.4.1, a text box without a
//     default style prints "abc 漢字 عربي" at 18 points, and at 20, 18 and
//     18 points under a paragraph style setting fo:font-size 20pt alone.
type scriptText struct {
	size          float64
	bold, italic  bool
	lang, country string
}

// applyScriptText lays the Asian or complex text properties of p, the
// attributes of suffix -asian or -complex, over s.
func applyScriptText(s *scriptText, p odf.Props, suffix string) {
	if l, ok := odf.Length(p.Get("style:font-size" + suffix)); ok && l > 0 {
		// A percentage leaves the size below (see [reader.applyText]).
		s.size = l
	}
	switch w := p.Get("style:font-weight" + suffix); w {
	case "":
	case "bold", "bolder", "600", "700", "800", "900":
		s.bold = true
	default:
		s.bold = false
	}
	switch p.Get("style:font-style" + suffix) {
	case "italic", "oblique":
		s.italic = true
	case "normal":
		s.italic = false
	}
	if v, ok := p.Lookup("style:language" + suffix); ok {
		s.lang, s.country = v, p.Get("style:country"+suffix)
	}
}

// fontFamily returns the family a style:font-name names through the
// font-face declarations (16.23), else the fo:font-family given beside
// it, else the name itself.
func (r *reader) fontFamily(name, family string) string {
	if name != "" {
		if ff, ok := r.styles.Fonts[name]; ok {
			return ff.Family
		}
	}
	if family != "" {
		return odf.Unquote(family)
	}
	return name
}

// fixedPitch reports a family of fixed pitch: the style:font-pitch of the
// font-face declaration a style:font-name names (ODF 1.3, Part 3, 16.23),
// else the one given beside fo:font-family.
func (r *reader) fixedPitch(name, pitch string) bool {
	if ff, ok := r.styles.Fonts[name]; ok && name != "" {
		return ff.Pitch == "fixed"
	}
	return pitch == "fixed"
}

// applyText lays the text properties p over rs. A font size in percent,
// which ODF 1.3, Part 3, 20.190 lets a common style give relative to its
// parent, leaves the size below as it is, as Impress reads one in any
// graphic, paragraph or text style; a bullet's percentage is read apart
// ([reader.bullet]). A run's fo:background-color paints its text box
// behind its glyphs, as Impress highlights it.
//
// # Corpus evidence
//
//   - libreoffice/odp: sd/tdf128096.odp prints its runs of
//     fo:background-color #ffff00 on yellow.
//   - probe, odp: through gotenberg/gotenberg:9.4.1, a span of
//     fo:background-color #ffff00 prints a yellow box behind its word.
//   - probe, odp: through gotenberg/gotenberg:9.4.1, "abc 漢字 עברית" in a
//     text box of a common graphic style setting 50% in all three
//     scripts under one of 20pt prints at 20 points, as under an
//     automatic graphic style setting 50%, a common one setting 200%
//     under that one, and in a box of 20pt an automatic or common
//     paragraph style, an automatic or common text style, or both,
//     setting 50%.
func (r *reader) applyText(rs *runState, p odf.Props) {
	for _, f := range []struct {
		dst          *string
		name, family string
	}{
		{&rs.latin, "style:font-name", "fo:font-family"},
		{&rs.asian, "style:font-name-asian", "style:font-family-asian"},
		{&rs.complex, "style:font-name-complex", "style:font-family-complex"},
	} {
		if v := r.fontFamily(p.Get(f.name), p.Get(f.family)); v != "" {
			*f.dst = v
			if f.dst == &rs.latin {
				rs.latinFixed = r.fixedPitch(p.Get(f.name), p.Get("style:font-pitch"))
				rs.latinGeneric = ""
				if ff, ok := r.styles.Fonts[p.Get(f.name)]; ok && r.inFontwork {
					rs.latinGeneric = odf.GenericFamily(ff.Generic)
				}
			}
		}
	}
	if l, ok := odf.Length(p.Get("fo:font-size")); ok && l > 0 {
		rs.style.Size = l
	}
	switch w := p.Get("fo:font-weight"); w {
	case "":
	case "bold", "bolder", "600", "700", "800", "900":
		rs.style.Bold = true
	default:
		rs.style.Bold = false
	}
	switch p.Get("fo:font-style") {
	case "italic", "oblique":
		rs.style.Italic = true
	case "normal":
		rs.style.Italic = false
	}
	if v, ok := p.Lookup("style:text-underline-style"); ok {
		rs.style.Underline = v != "none"
	}
	if p.Get("style:text-underline-type") == "none" {
		rs.style.Underline = false
	}
	if v, ok := p.Lookup("style:text-line-through-style"); ok {
		rs.style.Strike = v != "none"
	}
	if p.Get("style:text-line-through-type") == "none" {
		rs.style.Strike = false
	}
	if c, ok := odf.ParseColor(p.Get("fo:color")); ok {
		rs.style.Color, rs.auto = cssColor(c), false
	}
	if p.Get("style:use-window-font-color") == "true" {
		rs.auto = true
	}
	if v := p.Get("fo:letter-spacing"); v == "normal" {
		rs.style.Spacing = 0
	} else if l, ok := odf.Length(v); ok {
		rs.style.Spacing = l
	}
	if v := p.Get("style:text-position"); v != "" {
		rs.style.Script, rs.style.Rise, rs.scale = textPosition(v)
	}
	switch p.Get("fo:text-transform") {
	case "uppercase":
		rs.style.Caps = slides.CapsAll
	case "none":
		if rs.style.Caps == slides.CapsAll {
			rs.style.Caps = slides.CapsNone
		}
	case "lowercase", "capitalize":
		r.warn("text-transform", warn.ContentUnsupported, warn.Approximated, "lowercase and capitalized text transforms are not applied")
	}
	switch p.Get("fo:font-variant") {
	case "small-caps":
		rs.style.Caps = slides.CapsSmall
	case "normal":
		if rs.style.Caps == slides.CapsSmall {
			rs.style.Caps = slides.CapsNone
		}
	}
	if v, ok := p.Lookup("fo:language"); ok {
		rs.lang, rs.country = v, p.Get("fo:country")
	}
	applyScriptText(&rs.scripts[0], p, "-asian")
	applyScriptText(&rs.scripts[1], p, "-complex")
	if v := p.Get("fo:text-shadow"); v != "" && v != "none" {
		r.warn("text-shadow", warn.ContentUnsupported, warn.Approximated, "text shadows are not drawn")
	}
	if p.Get("style:text-outline") == "true" {
		r.warn("text-outline", warn.ContentUnsupported, warn.Approximated, "outlined text is drawn filled")
	}
	if v, ok := p.Lookup("fo:background-color"); ok {
		// transparent clears a highlight inherited.
		rs.style.Highlight = css.Color{}
		if c, ok := odf.ParseColor(v); ok {
			rs.style.Highlight = cssColor(c)
		}
	}
}

// linkColor is the colour Impress draws the text of a link in when no
// paragraph or span style of the text's own sets one: LibreOffice's link
// colour, navy.
//
// # Corpus evidence
//
//   - libreoffice/odp: sd/tdf149311.odp prints a link to a slide, of no
//     colour of its own, in #000080.
//   - probe, odp: through gotenberg/gotenberg:9.4.1, links to a web page
//     and to a slide print in #000080, a link inside a red span in red,
//     a link in a paragraph whose automatic style sets blue in blue.
var linkColor = css.Color{R: 0, G: 0, B: 128.0 / 255, A: 1}

// textPosition reads style:text-position (ODF 1.3, Part 3, 20.374): the
// keywords super and sub, the automatic shifts the builder places, or a
// percentage of the size raising (positive) or lowering the text, which
// gives the rise and leaves the script at the baseline; the optional
// second percentage is the text's size as a fraction of the font size,
// 58% when absent but for a shift of 0%, as LibreOffice reads it
// (xmloff's XMLEscapementHeightPropHdl, DFLT_ESC_PROP). A keyword
// leaves the size to the builder's script rule.
func textPosition(v string) (slides.Script, float64, float64) {
	f := strings.Fields(v)
	if len(f) == 0 {
		return slides.Baseline, 0, 0
	}
	switch f[0] {
	case "super":
		return slides.Superscript, 0, 0
	case "sub":
		return slides.Subscript, 0, 0
	}
	rise, ok := odf.Percent(f[0])
	if !ok || math.IsNaN(rise) {
		return slides.Baseline, 0, 0
	}
	rise = max(-1, min(rise, 1))
	scale := 0.58
	if rise == 0 {
		scale = 1
	}
	if len(f) > 1 {
		if p, ok := odf.Percent(f[1]); ok && p > 0 {
			scale = min(p, 1)
		}
	}
	return slides.Baseline, rise, scale
}

// final returns the run style rs resolves to against the backdrop bg: the
// families, the Latin face and the face LibreOffice substitutes for it
// ahead of the Asian and complex faces, a size where no style sets one,
// the language as a BCP 47 tag, and an automatic colour black on a light
// backdrop and white on a dark one, as Impress chooses it (tools'
// Color::IsDark: a WCAG relative luminance of at most 87 out of 255).
//
// # Corpus evidence
//
//   - libreoffice/odp: sd-data/bnc822347_EmptyBullet.odp sets its title in
//     Arial Black, which the image lacks, under DejaVu Sans as the Asian
//     face; Impress prints it in Noto Sans.
func (rs runState) final(bg css.Color) slides.RunStyle {
	st := rs.style
	st.Families = make([]string, 0, 4)
	sub := ""
	if rs.latin != "" {
		// Impress reads no style:font-family-generic for the face it
		// substitutes but in a Fontwork shape. The slides end every list
		// with their fallback face, so that one is listed here only
		// before the Asian and complex families, which a Latin letter
		// missing from the run's face does not take.
		sub = text.LibreOfficeSubstitute(rs.latin, rs.latinFixed, rs.latinGeneric)
		if sub == slides.FallbackFamily && rs.asian == "" && rs.complex == "" {
			sub = ""
		}
	}
	for _, f := range []string{rs.latin, sub, rs.asian, rs.complex} {
		if f != "" && !slices.Contains(st.Families, f) {
			st.Families = append(st.Families, f)
		}
	}
	if st.Size <= 0 {
		st.Size = defaultFontSize
	}
	if rs.scale > 0 {
		st.Size *= rs.scale
	}
	if rs.auto {
		st.Color = css.Color{A: 1}
		if isDark(bg) {
			st.Color = css.Color{R: 1, G: 1, B: 1, A: 1}
		}
	}
	if rs.lang != "" && rs.lang != "zxx" && rs.lang != "none" {
		st.Lang = rs.lang
		if rs.country != "" && rs.country != "none" {
			st.Lang += "-" + rs.country
		}
	}
	return st
}

// finalScript returns the run style of text of the script sc rs resolves
// to against bg: the script's face listed first, its size, weight,
// posture and language (ODF 1.3, Part 3, 20.270 to 20.281).
func (rs runState) finalScript(bg css.Color, sc odf.Script) slides.RunStyle {
	if sc == odf.Western {
		return rs.final(bg)
	}
	s := rs.scripts[sc-1]
	lead := rs.asian
	if sc == odf.Complex {
		lead = rs.complex
	}
	rs.style.Size = s.size
	rs.style.Bold, rs.style.Italic = s.bold, s.italic
	rs.lang, rs.country = s.lang, s.country
	st := rs.final(bg)
	if lead != "" {
		st.Families = append([]string{lead}, slices.DeleteFunc(st.Families, func(f string) bool { return f == lead })...)
	}
	return st
}

// isDark reports a colour Impress draws automatic text on in white:
// tools' Color::IsDark, its WCAG 2.1 relative luminance scaled to 255 at
// most 87, but for the default shape fill, 0x729fcf, dark when its
// luma, (76 R + 151 G + 29 B) / 256, is at most 62.
func isDark(c css.Color) bool {
	if c.A == 0 {
		return false
	}
	r8, g8, b8 := uint8(float64(c.R*255)+0.5), uint8(float64(c.G*255)+0.5), uint8(float64(c.B*255)+0.5)
	if r8 == 0x72 && g8 == 0x9f && b8 == 0xcf {
		return (uint(b8)*29+uint(g8)*151+uint(r8)*76)>>8 <= 62
	}
	lin := func(v float64) float64 {
		if v <= 0.04045 {
			return v / 12.92
		}
		return detmath.Pow((v+0.055)/1.055, 2.4)
	}
	l := float64(lin(c.R)*0.2126) + float64(lin(c.G)*0.7152) + float64(lin(c.B)*0.0722)
	return uint8(l*255) <= 87
}

// paragraph reads one text:p or text:h with the layers its shape, its
// outline level and its paragraph style give it, its bullet when it
// opens a list item, and its runs. An empty paragraph takes the style of
// its last empty span, as Impress keeps an empty paragraph's attributes
// in the empty spans it saves.
//
// # Corpus evidence
//
//   - libreoffice/odp: sd/tdf161430.odp's first slide leaves an empty
//     paragraph of an empty 38-point span between its 38- and 28-point
//     lines, 46.4 points tall, where its paragraph style sets 18 points.
//   - libreoffice/odp: sd/tdf149311.odp prints the text of a list header
//     1.2 cm inside its frame, the 0.3 cm space before and 0.9 cm label
//     width of its level, with no bullet.
func (r *reader) paragraph(p *odf.Element, tc *textCtx, lc listCtx) slides.Paragraph {
	lv := 0
	if lc.inList {
		lv = lc.level
	}
	ps, rs := r.paraLayers(tc.ss, lv, p.A(odf.NSText, "style-name"))
	out := slides.Paragraph{
		Align: ps.align, Level: lv,
		MarginLeft: ps.marginL, Indent: ps.indent, MarginRight: ps.marginR,
		LineSpacing: ps.spacing, LineSpacingPoints: ps.spacingPts, LineSpacingAtLeast: ps.atLeast,
		DefaultTab:  ps.defaultTab,
		SpaceBefore: ps.before, SpaceAfter: ps.after, RightToLeft: ps.rtl,
	}
	if lc.inList && lc.header {
		// A list header takes its level's indent and no label, its first
		// line starting where an item's text does (ODF 1.3, Part 3,
		// 5.3.3 text:list-header).
		out.MarginLeft, _ = r.listIndents(lc.style, lv)
		out.Indent = 0
	}
	if lc.inList && !lc.header {
		out.MarginLeft, out.Indent, out.LabelWidth = r.itemIndents(lc.style, lv, ps.marginL, ps.indent)
		if lc.first {
			out.Bullet = r.bullet(lc.style, lv, lc.item, lc.listStart)
		}
	}
	for _, t := range ps.tabs {
		out.TabStops = append(out.TabStops, out.MarginLeft+t)
	}
	w := newRunWriter(r)
	r.inline(p, tc, rs, "", w, 0)
	w.trim()
	out.Runs = r.splitScripts(w.runs, w.scripts, ps.rtl)
	for i := range out.Runs {
		out.Runs[i].Href, out.Runs[i].Jump = r.linkTarget(out.Runs[i].Href)
	}
	out.Style = rs.final(tc.bg)
	if len(out.Runs) == 0 && w.blank != nil {
		out.Style = *w.blank
	}
	return out
}

// paraLayers returns the paragraph and run properties of a paragraph of
// the style name at the outline level lv of the shape ss: the layers of
// its shape and level, then its own style's. They are a function of the
// shape's layers, the level's index, the style, the styles of the
// document, read-only once loaded, and whether the shape is Fontwork
// alone, so a shape folds them once for each level and style, not once a
// paragraph. A paragraph that takes a kept resolution misses no warning:
// the fold that kept it wrote every warning its layers give.
// The slices the result holds are shared with every paragraph that takes
// it, and no reader writes through them.
func (r *reader) paraLayers(ss *shapeStyle, lv int, name string) (paraState, runState) {
	k := paraKey{level: ss.levelIndex(lv), name: name, fontwork: r.inFontwork}
	if res, ok := ss.paras[k]; ok {
		return res.para, res.run
	}
	r.paraFolds++
	own := r.textLayers(ss.scope, odf.FamilyParagraph, name)
	layers := append(slices.Clip(ss.levelLayers(lv)), own...)
	var ps paraState
	ps.spacing = 1
	var rs runState
	for i, l := range layers {
		r.applyPara(&ps, l.para, !l.shapeAuto)
		r.applyText(&rs, l.text)
		if i >= len(layers)-len(own) && l.text.Has("fo:color") {
			rs.colored = true
		}
	}
	if len(ss.paras) < maxShapeParaStyles {
		if ss.paras == nil {
			ss.paras = map[paraKey]paraResolved{}
		}
		ss.paras[k] = paraResolved{para: ps, run: rs}
	}
	return ps, rs
}

// splitScripts cuts the runs of a paragraph, scripts holding each one's
// style as Asian and as complex text, at each change of script, rtl when
// the paragraph runs right to left: each part takes its script's style
// (ODF 1.3, Part 3, 20.270 to 20.281; [odf.Scripts]). A field or a break
// keeps its style; its text counts as the context of the others.
//
// # Corpus evidence
//
//   - probe, odp: through gotenberg/gotenberg:9.4.1, text boxes of mixed
//     Latin, Han, Arabic and Hebrew paragraphs print each character in
//     the size of the script a Writer paragraph gives it, in
//     left-to-right and right-to-left paragraphs alike.
func (r *reader) splitScripts(runs []slides.Run, scripts [][2]slides.RunStyle, rtl bool) []slides.Run {
	texts := make([]string, len(runs))
	for i, run := range runs {
		texts[i] = run.Text
	}
	parts, err := odf.SplitScripts(r.ctx, texts, rtl)
	if err != nil {
		r.stop(err)
		return runs
	}
	if parts == nil {
		return runs
	}
	out := make([]slides.Run, 0, len(runs))
	for i, run := range runs {
		if run.Field != slides.FieldNone || run.Break || len(parts[i]) == 0 {
			out = append(out, run)
			continue
		}
		for _, p := range parts[i] {
			part := run
			part.Text = p.Text
			if p.Script != odf.Western {
				part.Style = scripts[i][p.Script-1]
			}
			out = append(out, part)
		}
	}
	return out
}

// linkTarget returns a text link's target (ODF 1.3, Part 3, 6.1.8 text:a
// xlink:href) as an external href or, for "#name" naming a slide by its
// draw:name or the name Impress shows ("Slide 2"), the slide's 1-based
// position in the document; an anchor naming no slide stays an href.
func (r *reader) linkTarget(href string) (string, int) {
	if name, ok := strings.CutPrefix(href, "#"); ok {
		if n := r.pageNames[name]; n >= 1 && n <= r.pageCount {
			return "", n
		}
	}
	return href, 0
}

// runWriter collects the runs of one paragraph, collapsing white space
// as ODF 1.3, Part 3, 6.1.2 says: a run of spaces, tabs and line feeds is
// one space, none at the paragraph's start or end; text:s, text:tab and
// text:line-break are kept as they are.
type runWriter struct {
	r    *reader
	runs []slides.Run
	// scripts holds, for each run, its style as Asian and as complex
	// text; cur is the pair the runs written now take.
	scripts [][2]slides.RunStyle
	cur     [2]slides.RunStyle
	// space reports that the last character written is white space, so
	// collapsible white space after it writes nothing; collapsed reports
	// that it is a collapsed space, which the paragraph's end trims.
	space, collapsed bool
	full             bool
	// blank is the style of the last span that wrote nothing, which an
	// empty paragraph's line takes; blanks counts those spans.
	blank  *slides.RunStyle
	blanks int
	// merged gathers the text of the runs merged into the last one while
	// merging is set, so a paragraph of many spans alike copies its text
	// once, not once a span; settle writes it to the run.
	merged  []byte
	merging bool
}

// settle writes the text merged into the last run to it.
func (w *runWriter) settle() {
	if w.merging {
		w.runs[len(w.runs)-1].Text = string(w.merged)
		w.merged, w.merging = w.merged[:0], false
	}
}

// newRunWriter returns a writer at a paragraph's start, where white space
// collapses to nothing.
func newRunWriter(r *reader) *runWriter { return &runWriter{r: r, space: true} }

// add appends run, merged into the last run when it has the same style,
// link and no field.
func (w *runWriter) add(run slides.Run) {
	if w.full {
		return
	}
	if n := len(w.runs); n > 0 && run.Field == slides.FieldNone && !run.Break {
		last := &w.runs[n-1]
		if last.Field == slides.FieldNone && !last.Break && last.Href == run.Href && sameStyle(last.Style, run.Style) &&
			sameStyle(w.scripts[n-1][0], w.cur[0]) && sameStyle(w.scripts[n-1][1], w.cur[1]) {
			if !w.merging {
				w.merged, w.merging = append(w.merged[:0], last.Text...), true
			}
			w.merged = append(w.merged, run.Text...)
			return
		}
	}
	w.settle()
	if len(w.runs) >= maxRuns {
		w.r.warn("too-many-runs", warn.LimitReached, warn.Omitted, fmt.Sprintf("runs past %d in a paragraph are not read", maxRuns))
		w.full = true
		return
	}
	w.runs = append(w.runs, run)
	w.scripts = append(w.scripts, w.cur)
}

// text writes character data, collapsing its white space.
func (w *runWriter) text(s string, st slides.RunStyle, href string) {
	var b strings.Builder
	for _, c := range s {
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' {
			if w.space {
				continue
			}
			b.WriteByte(' ')
			w.space, w.collapsed = true, true
			continue
		}
		b.WriteRune(c)
		w.space, w.collapsed = false, false
	}
	if b.Len() > 0 {
		w.add(slides.Run{Text: b.String(), Style: st, Href: href})
	}
}

// raw writes run as it is: a text:s, a text:tab or a field, which white
// space around it does not collapse into (6.1.2, step 7).
func (w *runWriter) raw(run slides.Run) {
	w.add(run)
	w.space, w.collapsed = false, false
}

// lineBreak writes a forced line break, after which white space
// collapses as at the paragraph's start.
func (w *runWriter) lineBreak(st slides.RunStyle, href string) {
	w.trim()
	w.add(slides.Run{Break: true, Style: st, Href: href})
	w.space, w.collapsed = true, false
}

// trim removes a collapsed space ending the runs written, the text merged
// into the last one written to it first.
func (w *runWriter) trim() {
	w.settle()
	if !w.collapsed {
		return
	}
	w.collapsed = false
	for i := len(w.runs) - 1; i >= 0; i-- {
		r := &w.runs[i]
		if r.Break || r.Field != slides.FieldNone {
			return
		}
		if t, ok := strings.CutSuffix(r.Text, " "); ok {
			r.Text = t
			if t == "" {
				w.runs = append(w.runs[:i], w.runs[i+1:]...)
				w.scripts = append(w.scripts[:i], w.scripts[i+1:]...)
			}
			return
		}
	}
}

// sameStyle reports equal run styles.
func sameStyle(a, b slides.RunStyle) bool {
	return slices.Equal(a.Families, b.Families) && a.Size == b.Size && a.Bold == b.Bold && a.Italic == b.Italic &&
		a.Underline == b.Underline && a.UnderlineStyle == b.UnderlineStyle && a.UnderlineHeavy == b.UnderlineHeavy &&
		a.Strike == b.Strike && a.DoubleStrike == b.DoubleStrike && a.Color == b.Color && a.Spacing == b.Spacing &&
		a.Script == b.Script && a.Rise == b.Rise && a.Caps == b.Caps && a.Lang == b.Lang && a.Highlight == b.Highlight
}

// maxInlineDepth bounds the nesting of spans and links read in one
// paragraph: 64. Anti-DoS guard, not spec-mandated: a paragraph nests a
// span in a link a few levels deep.
const maxInlineDepth = 64

// inline reads the content of a paragraph or a span (ODF 1.3, Part 3,
// 6.1 and 7): character data, text:span with its text style, text:a,
// text:s, text:tab, text:line-break and the fields, LibreOffice's
// loext:page-name, the slide's name, among them.
func (r *reader) inline(el *odf.Element, tc *textCtx, rs runState, href string, w *runWriter, depth int) {
	if depth > maxInlineDepth {
		return
	}
	st := rs.final(tc.bg)
	outer := w.cur
	w.cur = [2]slides.RunStyle{rs.finalScript(tc.bg, odf.Asian), rs.finalScript(tc.bg, odf.Complex)}
	defer func() { w.cur = outer }()
	for _, k := range el.Children {
		if k.IsText() {
			w.text(k.Text, st, href)
			continue
		}
		if k.Name.Space == odf.NSPresentation {
			r.presentationField(k, tc, st, href, w)
			continue
		}
		if k.Is(odf.NSLOExt, "page-name") || k.Is(odf.NSText, "page-name") {
			w.raw(slides.Run{Text: k.TextContent(), Style: st, Href: href, Field: slides.FieldSlideName})
			continue
		}
		if k.Name.Space != odf.NSText {
			if k.Is(odf.NSOffice, "annotation") {
				r.warn("comments", warn.ContentUnsupported, warn.Omitted, "comments are not printed")
			}
			continue
		}
		switch k.Name.Local {
		case "span":
			sub := rs
			for _, l := range r.textLayers(tc.ss.scope, odf.FamilyText, k.A(odf.NSText, "style-name")) {
				r.applyText(&sub, l.text)
				sub.colored = sub.colored || l.text.Has("fo:color")
			}
			n, blanks := len(w.runs), w.blanks
			r.inline(k, tc, sub, href, w, depth+1)
			if len(w.runs) == n && w.blanks == blanks {
				s := sub.final(tc.bg)
				w.blank = &s
				w.blanks++
			}
		case "a":
			sub := rs
			if !sub.colored {
				sub.style.Color, sub.auto = linkColor, false
			}
			r.inline(k, tc, sub, k.A(odf.NSXLink, "href"), w, depth+1)
		case "s":
			n, err := intconv.Atoi(k.A(odf.NSText, "c"))
			if err != nil || n < 1 {
				n = 1
			}
			w.raw(slides.Run{Text: strings.Repeat(" ", min(n, maxSpaces)), Style: st, Href: href})
		case "tab":
			w.raw(slides.Run{Text: "\t", Style: st, Href: href})
		case "line-break":
			w.lineBreak(st, href)
		case "page-number":
			w.raw(slides.Run{Text: k.TextContent(), Style: st, Href: href, Field: slides.FieldSlideNumber})
		case "page-count":
			w.raw(slides.Run{Text: k.TextContent(), Style: st, Href: href, Field: slides.FieldSlideCount})
		case "date", "time":
			f := slides.FieldDate
			if k.Name.Local == "time" {
				f = slides.FieldTime
			}
			if k.A(odf.NSText, "fixed") == "true" {
				f = slides.FieldNone
			}
			run := slides.Run{Text: k.TextContent(), Style: st, Href: href, Field: f}
			if f != slides.FieldNone {
				// The field's data style (19.500 style:data-style-name)
				// as a format code; none takes the kind's default.
				run.Locale = r.fieldLocale(st)
				run.Format = r.fieldCode(tc.ss.scope, k.A(odf.NSStyle, "data-style-name"), f == slides.FieldTime, run.Locale)
			}
			w.raw(run)
		case "file-name":
			// The field shows the name of the file the document was opened
			// from (ODF 1.3 Part 3, 7.3.6), which a conversion has none of:
			// it prints the name the file stores, as the Writer and Word
			// converters print theirs.
			w.text(k.TextContent(), st, href)
		case "title":
			w.raw(slides.Run{Text: k.TextContent(), Style: st, Href: href, Field: slides.FieldTitle})
		case "author-name", "author-initials":
			// A field that is not fixed shows the name of whoever opens the
			// document, which a conversion has none of: Impress prints
			// nothing (measured on the pinned LibreOffice).
			if k.A(odf.NSText, "fixed") == "true" {
				w.text(k.TextContent(), st, href)
			}
		case "initial-creator", "creator":
			w.raw(slides.Run{Text: k.TextContent(), Style: st, Href: href, Field: slides.FieldAuthor})
		case "ruby":
			r.inline(k.Child(odf.NSText, "ruby-base"), tc, rs, href, w, depth+1)
		case "soft-page-break", "bookmark", "bookmark-start", "bookmark-end", "reference-mark", "reference-mark-start",
			"reference-mark-end", "change", "change-start", "change-end", "note", "ruby-text":
		default:
			r.inline(k, tc, rs, href, w, depth+1)
		}
	}
}

// maxSpaces bounds the spaces one text:s writes: 1,024. Anti-DoS guard,
// not spec-mandated: text:c is a count the file sets.
const maxSpaces = 1024

// presentationField writes a presentation field (ODF 1.3, Part 3,
// 10.9.3): presentation:footer and presentation:header show the slide's
// declarations, presentation:date-time the slide's date-time
// declaration, its saved text when fixed, the date when current in its
// data style's format (LibreOffice writes current as "current-date").
func (r *reader) presentationField(k *odf.Element, tc *textCtx, st slides.RunStyle, href string, w *runWriter) {
	switch k.Name.Local {
	case "footer":
		w.text(tc.pc.footer, st, href)
	case "header":
		w.text(tc.pc.header, st, href)
	case "date-time":
		d := tc.pc.date
		if d == nil {
			return
		}
		if src := d.A(odf.NSPresentation, "source"); src == "current" || src == "current-date" {
			// The declaration's data style, of content.xml's styles.
			loc := r.fieldLocale(st)
			code := r.fieldCode(odf.ScopeContent, d.A(odf.NSStyle, "data-style-name"), false, loc)
			w.raw(slides.Run{Text: d.TextContent(), Style: st, Href: href, Field: slides.FieldDate, Format: code, Locale: loc})
			return
		}
		w.text(d.TextContent(), st, href)
	}
}
