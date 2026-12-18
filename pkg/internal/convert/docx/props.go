package docx

import (
	"maps"
	"math"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
)

// w is the WordprocessingML namespace, which every element and attribute
// the converter reads is in.
const w = ooxml.NSW

// colorSpec is a w:color value: a colour, or auto (ECMA-376 Part 1,
// 17.3.2.6).
type colorSpec struct {
	auto bool
	c    css.Color
}

// underlineSpec is a w:u value (ECMA-376 Part 1, 17.3.2.40): its style
// (none, single, double, thick, dotted, dash, wave...) and its colour.
type underlineSpec struct {
	style string
	color *colorSpec
}

// fontSpec is a w:rFonts value (ECMA-376 Part 1, 17.3.2.26), each slot
// set or empty: the typefaces of the four script classes, each possibly
// named through the theme, and the hint that sends the characters the
// classes share to one of them (ST_Hint: default, eastAsia, cs).
type fontSpec struct {
	ascii, hAnsi, eastAsia, cs, hint string
}

// runProps are the run properties the converter reads (ECMA-376 Part 1,
// 17.3.2), each nil when not specified at the level that holds them, so
// that levels merge: a later level overrides the properties it sets.
type runProps struct {
	style                                          string
	fonts                                          fontSpec
	bold, italic, caps, smallCaps, strike, dstrike *bool
	vanish, outline, shadow, emboss, imprint, rtl  *bool
	size                                           *float64
	// sizeCs, boldCs and italicCs are the size, bold and italic of
	// complex script text (17.3.2.39 szCs, 17.3.2.2 bCs, 17.3.2.17
	// iCs), and cs makes the run's text complex script whatever its
	// characters (17.3.2.7 cs).
	sizeCs                   *float64
	boldCs, italicCs, cs     *bool
	color                    *colorSpec
	underline                *underlineSpec
	highlight, shading       *css.Color
	noHighlight, noShading   bool
	spacing, scale, position *float64
	// kern is the least font size in points that kerns (17.3.2.19), 0
	// for none.
	kern                                    *float64
	vertAlign, lang, langEastAsia, langBidi *string
	specVanish                              *bool
	// combine sets the run's text, in a vertical line, as one character
	// standing upright (17.3.2.10 eastAsianLayout vert).
	combine *bool
	// twoLines sets the run's text as two lines in one (17.3.2.10
	// eastAsianLayout combine), brackets the brackets around them
	// (combineBrackets, 17.18.8 ST_CombineBrackets).
	twoLines *bool
	brackets *string
	// emphasis is the run's emphasis mark (17.3.2.12 em, 17.18.24
	// ST_Em), "none" for none.
	emphasis *string
	// glow, textShadow and reflection are the run's text effects (MS-DOCX,
	// 2.6.1 w14:glow, w14:shadow, w14:reflection), each nil when unset.
	glow       *css.OfficeGlow
	textShadow *css.OfficeShadow
	reflection *css.OfficeReflection
	// textPaint is how w14:textFill and w14:textOutline paint the glyphs,
	// textSolid a w14:textFill's solid colour, each nil when unset.
	textPaint *css.OfficeTextPaint
	textSolid *css.Color
	// border is the run's border (17.3.2.4 bdr), nil when unset.
	border *borderSpec
	// snapToGrid false keeps the run's characters off the character grid
	// of its section (17.3.2.34 snapToGrid).
	snapToGrid *bool
}

// merge returns r with the properties o sets laid over it.
func (r runProps) merge(o *runProps) runProps {
	if o == nil {
		return r
	}
	if o.style != "" {
		r.style = o.style
	}
	setStr := func(dst *string, v string) {
		if v != "" {
			*dst = v
		}
	}
	setStr(&r.fonts.ascii, o.fonts.ascii)
	setStr(&r.fonts.hAnsi, o.fonts.hAnsi)
	setStr(&r.fonts.eastAsia, o.fonts.eastAsia)
	setStr(&r.fonts.cs, o.fonts.cs)
	setStr(&r.fonts.hint, o.fonts.hint)
	for _, p := range []struct{ dst, src **bool }{
		{&r.bold, &o.bold},
		{&r.italic, &o.italic},
		{&r.caps, &o.caps},
		{&r.smallCaps, &o.smallCaps},
		{&r.strike, &o.strike},
		{&r.dstrike, &o.dstrike},
		{&r.vanish, &o.vanish},
		{&r.outline, &o.outline},
		{&r.shadow, &o.shadow},
		{&r.emboss, &o.emboss},
		{&r.imprint, &o.imprint},
		{&r.rtl, &o.rtl},
		{&r.specVanish, &o.specVanish},
		{&r.combine, &o.combine},
		{&r.twoLines, &o.twoLines},
		{&r.boldCs, &o.boldCs},
		{&r.italicCs, &o.italicCs},
		{&r.cs, &o.cs},
		{&r.snapToGrid, &o.snapToGrid},
	} {
		if *p.src != nil {
			*p.dst = *p.src
		}
	}
	for _, p := range []struct{ dst, src **float64 }{
		{&r.size, &o.size}, {&r.sizeCs, &o.sizeCs}, {&r.spacing, &o.spacing}, {&r.scale, &o.scale}, {&r.position, &o.position}, {&r.kern, &o.kern},
	} {
		if *p.src != nil {
			*p.dst = *p.src
		}
	}
	for _, p := range []struct{ dst, src **string }{
		{&r.vertAlign, &o.vertAlign}, {&r.brackets, &o.brackets}, {&r.emphasis, &o.emphasis}, {&r.lang, &o.lang}, {&r.langEastAsia, &o.langEastAsia}, {&r.langBidi, &o.langBidi},
	} {
		if *p.src != nil {
			*p.dst = *p.src
		}
	}
	if o.color != nil {
		r.color = o.color
	}
	if o.underline != nil {
		r.underline = o.underline
	}
	if o.highlight != nil || o.noHighlight {
		r.highlight, r.noHighlight = o.highlight, o.noHighlight
	}
	if o.shading != nil || o.noShading {
		r.shading, r.noShading = o.shading, o.noShading
	}
	if o.border != nil {
		r.border = o.border
	}
	if o.glow != nil {
		r.glow = o.glow
	}
	if o.textShadow != nil {
		r.textShadow = o.textShadow
	}
	if o.reflection != nil {
		r.reflection = o.reflection
	}
	if o.textPaint != nil || o.textSolid != nil {
		r.textPaint, r.textSolid = o.textPaint, o.textSolid
	}
	return r
}

// boolOf returns the value of an on/off property, false when unset.
func boolOf(b *bool) bool { return b != nil && *b }

// parseRunProps reads a w:rPr element; nil yields an empty set.
func (d *document) parseRunProps(e *ooxml.Element) *runProps {
	r := &runProps{}
	if e == nil {
		return r
	}
	for _, c := range e.Kids() {
		if c.Space != w {
			continue
		}
		val, hasVal := c.Attr("val")
		switch c.Local {
		case "rStyle":
			r.style = val
		case "rFonts":
			r.fonts = d.parseFonts(c)
		case "b":
			r.bold = new(ooxml.Toggle(c))
		case "i":
			r.italic = new(ooxml.Toggle(c))
		case "bCs":
			r.boldCs = new(ooxml.Toggle(c))
		case "iCs":
			r.italicCs = new(ooxml.Toggle(c))
		case "cs":
			r.cs = new(ooxml.Toggle(c))
		case "caps":
			r.caps = new(ooxml.Toggle(c))
		case "smallCaps":
			r.smallCaps = new(ooxml.Toggle(c))
		case "strike":
			r.strike = new(ooxml.Toggle(c))
		case "dstrike":
			r.dstrike = new(ooxml.Toggle(c))
		case "vanish":
			r.vanish = new(ooxml.Toggle(c))
		case "specVanish":
			r.specVanish = new(ooxml.Toggle(c))
		case "outline":
			r.outline = new(ooxml.Toggle(c))
		case "shadow":
			r.shadow = new(ooxml.Toggle(c))
		case "emboss":
			r.emboss = new(ooxml.Toggle(c))
		case "imprint":
			r.imprint = new(ooxml.Toggle(c))
		case "rtl":
			r.rtl = new(ooxml.Toggle(c))
		case "snapToGrid":
			r.snapToGrid = new(ooxml.Toggle(c))
		case "sz":
			// ST_HpsMeasure, half-points (17.3.2.38).
			if v, ok := ooxml.Measure(val, 0.5); ok && v > 0 {
				r.size = new(min(v, maxFontSize))
			}
		case "szCs":
			if v, ok := ooxml.Measure(val, 0.5); ok && v > 0 {
				r.sizeCs = new(min(v, maxFontSize))
			}
		case "color":
			r.color = d.parseColor(c, "val")
		case "u":
			u := &underlineSpec{style: "single"}
			if hasVal {
				u.style = val
			}
			if _, ok := c.Attr("color"); ok {
				u.color = d.parseColor(c, "color")
			}
			r.underline = u
		case "highlight":
			if col, ok := highlightColor(val, d.settings.compat); ok {
				r.highlight = &col
			} else {
				r.noHighlight = true
			}
		case "shd":
			if col, ok := d.shadingColor(c); ok {
				r.shading = &col
			} else {
				r.noShading = true
			}
		case "bdr":
			r.border = d.parseBorder(c)
		case "spacing":
			if v, ok := ooxml.Twips(val); ok {
				r.spacing = new(max(-maxFontSize, min(maxFontSize, v)))
			}
		case "w":
			// ST_TextScale, a percentage, 1 to 600 (17.3.2.43).
			if v, ok := ooxml.Int(strings.TrimSuffix(val, "%")); ok && v > 0 {
				r.scale = new(float64(min(v, 600)) / 100)
			}
		case "kern":
			// ST_HpsMeasure, half-points (17.3.2.19).
			if v, ok := ooxml.Measure(val, 0.5); ok {
				r.kern = new(max(0, min(maxFontSize, v)))
			}
		case "position":
			if v, ok := ooxml.Measure(val, 0.5); ok {
				r.position = new(max(-maxFontSize, min(maxFontSize, v)))
			}
		case "vertAlign":
			r.vertAlign = new(val)
		case "em":
			r.emphasis = new(val)
		case "eastAsianLayout":
			if v, ok := c.Attr("vert"); ok {
				r.combine = new(ooxml.OnOff(v, true))
			}
			if v, ok := c.Attr("combine"); ok {
				r.twoLines = new(ooxml.OnOff(v, true))
			}
			if v, ok := c.Attr("combineBrackets"); ok {
				r.brackets = new(v)
			}
		case "lang":
			if hasVal {
				r.lang = new(val)
			}
			if v, ok := c.Attr("eastAsia"); ok {
				r.langEastAsia = new(v)
			}
			if v, ok := c.Attr("bidi"); ok {
				r.langBidi = new(v)
			}
		}
	}
	fx := ooxml.ParseTextEffects(e, d.theme).Effects
	r.glow, r.textShadow, r.reflection = fx.Glow, fx.Shadow, fx.Reflection
	r.textPaint, r.textSolid = ooxml.ParseTextPaint(e, d.theme)
	return r
}

// themeFont returns the typeface of a theme font name (ECMA-376 Part 1,
// 17.18.96 ST_Theme), "" for none. An East Asian or complex script name
// the theme's font scheme leaves empty takes the scheme's typeface for the
// script of the language w:themeFontLang names for that class (17.15.1.88:
// the languages that choose the theme fonts of the East Asian and complex
// script text).
//
// # Corpus evidence
//
//   - libreoffice/docx layout/merge_hidden_redline: runs in minorBidi under
//     a theme whose a:cs is empty and a w:themeFontLang bidi of ar-SA print
//     in Arial, the theme's Arab typeface.
func (d *document) themeFont(name string) string {
	if f := d.theme.Font(name); f != "" || d.theme == nil {
		return f
	}
	fs := d.theme.Minor
	if strings.HasPrefix(name, "major") {
		fs = d.theme.Major
	}
	var script string
	switch {
	case strings.HasSuffix(name, "Bidi"):
		script = langScript(d.settings.langBidi)
	case strings.HasSuffix(name, "EastAsia"):
		script = langScript(d.settings.langEastAsia)
	}
	if script == "" {
		return ""
	}
	return fs.Scripts[script]
}

// langScript returns the ISO 15924 code of the script a BCP 47 language
// tag is written in, as a theme's a:font script names it (ECMA-376 Part
// 1, 20.1.4.1.16), "" for a language it does not know.
func langScript(tag string) string {
	lang, region, _ := strings.Cut(strings.ToLower(tag), "-")
	switch lang {
	case "ar", "fa", "ur", "ps", "sd", "ug":
		return "Arab"
	case "he", "yi":
		return "Hebr"
	case "th":
		return "Thai"
	case "ja":
		return "Jpan"
	case "ko":
		return "Hang"
	case "zh":
		switch region {
		case "tw", "hk", "mo", "hant":
			return "Hant"
		}
		return "Hans"
	case "hi", "mr", "ne", "sa":
		return "Deva"
	case "bn", "as":
		return "Beng"
	case "ta":
		return "Taml"
	case "te":
		return "Telu"
	case "gu":
		return "Gujr"
	case "kn":
		return "Knda"
	case "ml":
		return "Mlym"
	case "pa":
		return "Guru"
	case "si":
		return "Sinh"
	case "km":
		return "Khmr"
	case "lo":
		return "Laoo"
	case "my":
		return "Mymr"
	case "am", "ti":
		return "Ethi"
	case "dv":
		return "Thaa"
	case "bo":
		return "Tibt"
	case "mn":
		return "Mong"
	case "chr":
		return "Cher"
	case "iu":
		return "Cans"
	case "syr":
		return "Syrc"
	case "ka":
		return "Geor"
	case "hy":
		return "Armn"
	}
	return ""
}

// parseFonts reads a w:rFonts element, resolving the theme font attributes
// (asciiTheme, hAnsiTheme, eastAsiaTheme, cstheme), which take precedence
// over the plain ones (ECMA-376 Part 1, 17.3.2.26).
func (d *document) parseFonts(e *ooxml.Element) fontSpec {
	pick := func(plain, theme string) string {
		if t, ok := e.Attr(theme); ok {
			if f := d.themeFont(t); f != "" {
				return f
			}
		}
		v, _ := e.Attr(plain)
		return v
	}
	return fontSpec{
		ascii:    pick("ascii", "asciiTheme"),
		hAnsi:    pick("hAnsi", "hAnsiTheme"),
		eastAsia: pick("eastAsia", "eastAsiaTheme"),
		cs:       pick("cs", "cstheme"),
		hint:     attrOr(e, "hint"),
	}
}

// parseColor reads the colour of a w:color element (attr val), or of a
// w:u, border or w:background element (attr color): its theme colour with
// its tint or shade when it names one the theme holds, else the attribute
// as written, else auto (ECMA-376 Part 1, 17.3.2.6).
func (d *document) parseColor(e *ooxml.Element, attr string) *colorSpec {
	if c, ok := d.themed(e, "themeColor", "themeTint", "themeShade"); ok {
		return &colorSpec{c: c}
	}
	if v, ok := e.Attr(attr); ok {
		if c, ok := ooxml.HexColor(v); ok {
			return &colorSpec{c: c}
		}
	}
	return &colorSpec{auto: true}
}

// themed returns the theme colour e's attribute name names, with the tint
// or the shade its attributes tint and shade give, false when e names none
// the theme holds (ECMA-376 Part 1, 17.3.2.6, 17.3.5). Word paints the
// theme colour over the colour stored beside it, which records what Word
// last computed.
//
// # Corpus evidence
//
//   - litho/docx run-theme-fonts-colors: every run stores w:val 000000
//     beside a theme colour; Word paints each in its theme colour, tinted
//     or shaded.
//   - litho/docx styles-custom-theme: runs shaded w:fill 000000 beside
//     w:themeFill accent1 to accent6 are painted in the accents, a run
//     coloured 000000 beside accent2 tinted 66 in 214,227,188.
func (d *document) themed(e *ooxml.Element, name, tint, shade string) (css.Color, bool) {
	t, ok := e.Attr(name)
	if !ok {
		return css.Color{}, false
	}
	c, ok := d.theme.Color(t)
	if !ok {
		return css.Color{}, false
	}
	if v, ok := ooxml.HexByte(attrOr(e, tint)); ok {
		c = ooxml.Tint(c, v)
	}
	if v, ok := ooxml.HexByte(attrOr(e, shade)); ok {
		c = ooxml.Shade(c, v)
	}
	return c, true
}

// attrOr returns e's attribute local, "" when absent.
func attrOr(e *ooxml.Element, local string) string {
	v, _ := e.Attr(local)
	return v
}

// shadingColor returns the colour a w:shd paints (ECMA-376 Part 1,
// 17.3.5): its fill, the pattern colour for a solid pattern, and the
// colour pct patterns mix of the two; false for none or auto. A theme
// fill or pattern colour wins over the one stored beside it ([document.themed]).
func (d *document) shadingColor(e *ooxml.Element) (css.Color, bool) {
	val := attrOr(e, "val")
	fill, okFill := d.themed(e, "themeFill", "themeFillTint", "themeFillShade")
	if !okFill {
		fill, okFill = ooxml.HexColor(attrOr(e, "fill"))
	}
	pat, okPat := d.themed(e, "themeColor", "themeTint", "themeShade")
	if !okPat {
		pat, okPat = ooxml.HexColor(attrOr(e, "color"))
	}
	if !okPat {
		pat = css.Color{A: 1}
	}
	switch {
	case val == "solid":
		return pat, true
	case strings.HasPrefix(val, "pct"):
		p, ok := ooxml.Int(strings.TrimPrefix(val, "pct"))
		if !ok {
			break
		}
		if !okFill {
			fill = css.Color{R: 1, G: 1, B: 1, A: 1}
		}
		f := float64(p) / 100
		return css.Color{R: float64(fill.R*(1-f)) + float64(pat.R*f), G: float64(fill.G*(1-f)) + float64(pat.G*f), B: float64(fill.B*(1-f)) + float64(pat.B*f), A: 1}, true
	}
	return fill, okFill
}

// highlightColor returns the colour of an ST_HighlightColor (ECMA-376
// Part 1, 17.18.40) in a document of the compatibility mode compat
// (MS-DOCX, 2.3.4 compatibilityMode), false for none: the clause's
// colours, but for the dark ones and light grey of a Word 2013 document
// (compat 15 and later), which Word paints in its own shades.
//
// # Corpus evidence
//
//   - litho/docx run-highlight-shading (compat 15): Word paints darkBlue
//     00008B, darkCyan 008B8B, darkGreen 006400, darkRed 8B0000,
//     darkGray A9A9A9 and lightGray D3D3D3, where the clause has 000080,
//     008080, 008000, 800000, 808080 and C0C0C0; darkMagenta 800080 and
//     darkYellow 808000 as the clause, and the eight full colours.
//   - probe, docx (compat 15): darkBlue 00008B, darkRed 8B0000, darkGray
//     A9A9A9.
//   - poi/docx document/bug57031.docx (no compatibility mode): Word
//     paints lightGray C0C0C0, as the clause.
func highlightColor(name string, compat int) (css.Color, bool) {
	hex := map[string]string{
		"black": "000000", "blue": "0000FF", "cyan": "00FFFF", "green": "00FF00",
		"magenta": "FF00FF", "red": "FF0000", "yellow": "FFFF00", "white": "FFFFFF",
		"darkBlue": "000080", "darkCyan": "008080", "darkGreen": "008000",
		"darkMagenta": "800080", "darkRed": "800000", "darkYellow": "808000",
		"darkGray": "808080", "lightGray": "C0C0C0",
	}[name]
	if compat >= 15 {
		if h, ok := map[string]string{
			"darkBlue": "00008B", "darkCyan": "008B8B", "darkGreen": "006400",
			"darkRed": "8B0000", "darkGray": "A9A9A9", "lightGray": "D3D3D3",
		}[name]; ok {
			hex = h
		}
	}
	return ooxml.HexColor(hex)
}

// maxFontSize bounds font sizes and letter spacing, in points: ECMA-376
// Part 1, 17.3.2.38 allows sizes to 1638 points; the text stack takes at
// most 1000.
const maxFontSize = 1000

// borderSpec is one border of a paragraph, a table or a cell (ECMA-376
// Part 1, 17.3.4).
type borderSpec struct {
	css.Border
	// space is the distance from the text to the border in points.
	space float64
	// val is the border's ST_Border value (17.18.2), which tells borders
	// apart that draw in one CSS style; auto marks a colour of auto.
	val  string
	auto bool
}

// tabSpec is one custom tab stop of a paragraph (ECMA-376 Part 1,
// 17.3.1.37), or a clear of an inherited one.
type tabSpec struct {
	stop  css.TabStop
	clear bool
}

// paraProps are the paragraph properties the converter reads (ECMA-376
// Part 1, 17.3.1), each nil when not specified at their level.
type paraProps struct {
	style                        string
	jc                           *string
	indLeft, indRight, firstLine *float64
	// leftChars, rightChars and firstChars are indLeft, indRight and
	// firstLine in hundredths of a character when the indent is in
	// character units (17.3.1.12 ind leftChars), nil when it is in twips:
	// a document grid sets the width of that character
	// ([charGrid]).
	leftChars, rightChars, firstChars *float64
	before, after, line               *float64
	// beforeLines and afterLines are before and after in hundredths of a
	// line when the spacing is in lines (17.3.1.33 spacing beforeLines),
	// nil when it is in twips: a document grid sets that line
	// ([spacingLines]).
	beforeLines, afterLines                   *float64
	beforeAuto, afterAuto                     *bool
	lineRule                                  *string
	contextual, keepNext, keepLines, widow    *bool
	pageBreakBefore, bidi, suppressLineNumber *bool
	// snapToGrid is 17.3.1.32: false keeps the paragraph off the
	// section's document grid.
	snapToGrid *bool
	// autoSpaceDE and autoSpaceDN are 17.3.1.2 and 17.3.1.3: the space
	// between East Asian text and Latin letters, and digits
	// ([wordAutospace]).
	autoSpaceDE, autoSpaceDN *bool
	// overflowPunct is 17.3.1.21: whether punctuation may hang past the
	// end of a line ([css.Style.OverflowPunctuation]).
	overflowPunct *bool
	borders       map[string]*borderSpec
	shading       *css.Color
	noShading     bool
	// tabsCut records that tab stops past [maxTabStops] were left out,
	// here or in the properties merged into these.
	tabsCut bool
	// pattern is the URL of the tile of a pattern shading, "" for a
	// shading of one colour ([document.shadePattern]).
	pattern     string
	tabs        []tabSpec
	outline     *int
	numID, ilvl *int
	framePr     *ooxml.Element
	// textAlign is 17.3.1.39 textAlignment, nil for none.
	textAlign *string
	// textDir is 17.3.1.41 textDirection, which a text frame's
	// paragraphs turn by ([document.placeFrame]); "" for none.
	textDir string
	// mark holds the run properties of the paragraph mark (17.3.1.29),
	// which also style a list label.
	mark *runProps
}

// maxTabStops bounds the tab stops a paragraph's properties keep, its
// own and those its styles pass on, in document order. Anti-DoS guard, not
// spec-mandated: the layout sorts them and every run's style carries and
// hashes them, so a list of n costs n squared; the corpora's paragraphs and
// styles state at most 16, and Writer's paragraphs keep 64 as well.
const maxTabStops = 64

// merge returns p with the properties o sets laid over it; the tab stops
// accumulate, a clear removing an inherited stop at its position.
func (p paraProps) merge(o *paraProps) paraProps {
	if o == nil {
		return p
	}
	if o.style != "" {
		p.style = o.style
	}
	for _, f := range []struct{ dst, src, dstChars, srcChars **float64 }{
		{&p.indLeft, &o.indLeft, &p.leftChars, &o.leftChars},
		{&p.indRight, &o.indRight, &p.rightChars, &o.rightChars},
		{&p.firstLine, &o.firstLine, &p.firstChars, &o.firstChars},
	} {
		if *f.src != nil {
			*f.dst, *f.dstChars = *f.src, *f.srcChars
		}
	}
	for _, f := range []struct{ dst, src, dstLines, srcLines **float64 }{
		{&p.before, &o.before, &p.beforeLines, &o.beforeLines},
		{&p.after, &o.after, &p.afterLines, &o.afterLines},
	} {
		if *f.src != nil {
			*f.dst, *f.dstLines = *f.src, *f.srcLines
		}
	}
	if o.line != nil {
		p.line = o.line
	}
	for _, f := range []struct{ dst, src **bool }{
		{&p.beforeAuto, &o.beforeAuto},
		{&p.afterAuto, &o.afterAuto},
		{&p.contextual, &o.contextual},
		{&p.keepNext, &o.keepNext},
		{&p.keepLines, &o.keepLines},
		{&p.widow, &o.widow},
		{&p.pageBreakBefore, &o.pageBreakBefore},
		{&p.bidi, &o.bidi},
		{&p.suppressLineNumber, &o.suppressLineNumber},
		{&p.snapToGrid, &o.snapToGrid},
		{&p.autoSpaceDE, &o.autoSpaceDE},
		{&p.autoSpaceDN, &o.autoSpaceDN},
		{&p.overflowPunct, &o.overflowPunct},
	} {
		if *f.src != nil {
			*f.dst = *f.src
		}
	}
	for _, f := range []struct{ dst, src **string }{{&p.jc, &o.jc}, {&p.lineRule, &o.lineRule}, {&p.textAlign, &o.textAlign}} {
		if *f.src != nil {
			*f.dst = *f.src
		}
	}
	for _, f := range []struct{ dst, src **int }{{&p.outline, &o.outline}, {&p.numID, &o.numID}, {&p.ilvl, &o.ilvl}} {
		if *f.src != nil {
			*f.dst = *f.src
		}
	}
	if len(o.borders) > 0 {
		merged := make(map[string]*borderSpec, len(p.borders)+len(o.borders))
		maps.Copy(merged, p.borders)
		maps.Copy(merged, o.borders)
		p.borders = merged
	}
	if o.shading != nil || o.noShading {
		p.shading, p.noShading, p.pattern = o.shading, o.noShading, o.pattern
	}
	if len(o.tabs) > 0 {
		var tabs []tabSpec
		for _, t := range p.tabs {
			cleared := false
			for _, n := range o.tabs {
				if n.clear && math.Abs(n.stop.Pos-t.stop.Pos) < 0.5 {
					cleared = true
				}
			}
			if !cleared {
				tabs = append(tabs, t)
			}
		}
		for _, n := range o.tabs {
			if n.clear {
				continue
			}
			if len(tabs) >= maxTabStops {
				p.tabsCut = true
				continue
			}
			tabs = append(tabs, n)
		}
		p.tabs = tabs
	}
	p.tabsCut = p.tabsCut || o.tabsCut
	if o.framePr != nil {
		p.framePr = o.framePr
	}
	if o.textDir != "" {
		p.textDir = o.textDir
	}
	if o.mark != nil {
		m := runProps{}
		if p.mark != nil {
			m = *p.mark
		}
		m = m.merge(o.mark)
		p.mark = &m
	}
	return p
}

// parseParaProps reads a w:pPr element; nil yields an empty set.
func (d *document) parseParaProps(e *ooxml.Element) *paraProps {
	p := &paraProps{}
	if e == nil {
		return p
	}
	for _, c := range e.Kids() {
		if c.Space != w {
			continue
		}
		val := attrOr(c, "val")
		switch c.Local {
		case "pStyle":
			p.style = val
		case "jc":
			p.jc = new(val)
		case "ind":
			d.parseInd(c, p)
		case "spacing":
			for _, a := range []struct {
				name string
				dst  **float64
			}{{"before", &p.before}, {"after", &p.after}} {
				if v, ok := ooxml.Twips(attrOr(c, a.name)); ok {
					*a.dst = new(max(0, v))
				}
			}
			// beforeLines and afterLines are hundredths of a line, which
			// win over the twips ([spacingLines]).
			for _, a := range []struct {
				name       string
				dst, lines **float64
			}{{"beforeLines", &p.before, &p.beforeLines}, {"afterLines", &p.after, &p.afterLines}} {
				if v, ok := ooxml.Int(attrOr(c, a.name)); ok {
					*a.lines = new(float64(max(0, v)))
					*a.dst = new(spacingLines(**a.lines, 0))
				}
			}
			if v, ok := c.Attr("beforeAutospacing"); ok {
				p.beforeAuto = new(ooxml.OnOff(v, true))
			}
			if v, ok := c.Attr("afterAutospacing"); ok {
				p.afterAuto = new(ooxml.OnOff(v, true))
			}
			if v, ok := ooxml.Int(attrOr(c, "line")); ok {
				p.line = new(float64(v))
				if p.lineRule == nil {
					p.lineRule = new("auto")
				}
			}
			if v, ok := c.Attr("lineRule"); ok {
				p.lineRule = new(v)
			}
		case "contextualSpacing":
			p.contextual = new(ooxml.Toggle(c))
		case "keepNext":
			p.keepNext = new(ooxml.Toggle(c))
		case "keepLines":
			p.keepLines = new(ooxml.Toggle(c))
		case "widowControl":
			p.widow = new(ooxml.Toggle(c))
		case "pageBreakBefore":
			p.pageBreakBefore = new(ooxml.Toggle(c))
		case "bidi":
			p.bidi = new(ooxml.Toggle(c))
		case "suppressLineNumbers":
			p.suppressLineNumber = new(ooxml.Toggle(c))
		case "snapToGrid":
			p.snapToGrid = new(ooxml.Toggle(c))
		case "autoSpaceDE":
			p.autoSpaceDE = new(ooxml.Toggle(c))
		case "autoSpaceDN":
			p.autoSpaceDN = new(ooxml.Toggle(c))
		case "overflowPunct":
			p.overflowPunct = new(ooxml.Toggle(c))
		case "pBdr":
			p.borders = map[string]*borderSpec{}
			for _, b := range c.Kids() {
				name := b.Local
				switch name {
				case "start":
					name = "left"
				case "end":
					name = "right"
				}
				p.borders[name] = d.parseBorder(b)
			}
		case "shd":
			col, ok := d.shadingColor(c)
			if p.pattern = d.shadePattern(c); p.pattern != "" && !ok {
				// A pattern paints its tile whatever its colours: auto
				// ones are black on white.
				col, ok = css.Color{R: 1, G: 1, B: 1, A: 1}, true
			}
			if ok {
				p.shading = &col
			} else {
				p.noShading = true
			}
		case "tabs":
			for _, t := range c.Kids() {
				if !t.Is(w, "tab") {
					continue
				}
				if len(p.tabs) >= maxTabStops {
					p.tabsCut = true
					continue
				}
				if ts, ok := parseTab(t); ok {
					p.tabs = append(p.tabs, ts)
				}
			}
		case "outlineLvl":
			if v, ok := ooxml.Int(val); ok && v >= 0 && v <= 9 {
				p.outline = new(v)
			}
		case "numPr":
			if v, ok := ooxml.Int(attrOr(c.Child(w, "numId"), "val")); ok {
				p.numID = new(v)
			}
			if v, ok := ooxml.Int(attrOr(c.Child(w, "ilvl"), "val")); ok {
				p.ilvl = new(max(0, min(8, v)))
			}
		case "framePr":
			p.framePr = c
		case "textDirection":
			p.textDir = attrOr(c, "val")
		case "textAlignment":
			p.textAlign = new(val)
		case "rPr":
			p.mark = d.parseRunProps(c)
		}
	}
	return p
}

// spacingLines returns the space in points of a count of hundredths of
// a line (17.3.1.33 spacing beforeLines, afterLines) in a section whose
// document grid spaces its lines pitch points apart ([linePitch]), 0
// for none: a line is the grid's pitch, or 12 points without a grid, the
// default grid's w:linePitch unused, even for a paragraph of snapToGrid
// 0.
//
// # Corpus evidence
//
//   - probe, docx: grid-beforelines.docx, printed by Word for the web
//     (compatibility mode 15): beforeLines and afterLines of 50 and 100
//     add 6 and 12 points with no w:docGrid and with a default one of
//     linePitch 360 or 480; 9 and 18 points on a lines grid of pitch
//     360, 12 and 24 on one of 480, a paragraph of snapToGrid 0
//     included; beforeLines 50 beside before 480 adds 9 points on the
//     360 grid, the lines winning over the twips.
//   - poi/docx: integration/stress019.docx (compatibility mode 14),
//     beforeLines 50 on a grid of pitch 360, 9 points.
func spacingLines(hundredths, pitch float64) float64 {
	if pitch <= 0 {
		pitch = 12
	}
	return hundredths * pitch / 100
}

// defaultCharUnit is the width in points of the character an indent in
// character units counts hundredths of before the styles are read: the
// 10.5-point default of East Asian text.
const defaultCharUnit = 10.5

// maxIndentChars bounds an indent in character units, in hundredths of a
// character. Anti-DoS guard, not spec-mandated: 10,000 characters of a
// 1,000-point font is wider than any page, and the layout clamps an
// indent to its column all the same.
const maxIndentChars = 1_000_000

// setCharUnit sets the character an indent in character units counts
// from the document's default run size, size points, the default
// [defaultCharUnit] when the defaults state none.
func (d *document) setCharUnit(size *float64) {
	d.charUnit = defaultCharUnit
	if size != nil && *size > 0 {
		d.charUnit = *size
	}
}

// parseInd reads a w:ind element (ECMA-376 Part 1, 17.3.1.12): left or
// start, right or end, and firstLine or hanging, a hanging indent stored
// as a negative first line. An indent in character units, startChars or
// leftChars, endChars or rightChars, firstLineChars, hangingChars, in
// hundredths of a character, wins over the one in twips when it is not
// 0; a character is as wide as the document's default run size
// ([document.charUnit]).
//
// # Corpus evidence
//
//   - openxmlsdk/docx v2FxTestFiles/wordprocessing/ParaPr/paraind.docx,
//     of a default run size of 10.5 points: Word sets a paragraph of
//     leftChars 250 and left 630 at 26.25 points from the margin, and a
//     16-point heading of leftChars 1844 and left 1800 at 193.6.
//   - litho/docx para-indent, of a default run size of 11 points: Word
//     sets leftChars 200, firstLineChars 200 and hangingChars 300 at 22,
//     22 and 33 points, which its twips state too.
func (d *document) parseInd(c *ooxml.Element, p *paraProps) {
	for _, a := range []struct {
		names     []string
		dst, hund **float64
	}{{[]string{"start", "left"}, &p.indLeft, &p.leftChars}, {[]string{"end", "right"}, &p.indRight, &p.rightChars}} {
		for _, n := range a.names {
			if v, ok := ooxml.Twips(attrOr(c, n)); ok {
				*a.dst, *a.hund = new(v), nil
				break
			}
		}
	}
	unit := d.charUnit
	if unit <= 0 {
		unit = defaultCharUnit
	}
	chars := func(names ...string) (float64, bool) {
		for _, n := range names {
			if v, ok := ooxml.Int(attrOr(c, n)); ok && v != 0 {
				return float64(max(-maxIndentChars, min(maxIndentChars, v))), true
			}
		}
		return 0, false
	}
	pts := func(v float64) *float64 { return new(float64(v*unit) / 100) }
	if v, ok := chars("startChars", "leftChars"); ok {
		p.indLeft, p.leftChars = pts(v), new(v)
	}
	if v, ok := chars("endChars", "rightChars"); ok {
		p.indRight, p.rightChars = pts(v), new(v)
	}
	if v, ok := ooxml.Twips(attrOr(c, "firstLine")); ok {
		p.firstLine, p.firstChars = new(v), nil
	}
	if v, ok := chars("firstLineChars"); ok {
		p.firstLine, p.firstChars = pts(v), new(v)
	}
	if v, ok := ooxml.Twips(attrOr(c, "hanging")); ok {
		p.firstLine, p.firstChars = new(-v), nil
	}
	if v, ok := chars("hangingChars"); ok {
		p.firstLine, p.firstChars = pts(-v), new(-v)
	}
}

// parseTab reads a w:tab stop (ECMA-376 Part 1, 17.3.1.37).
func parseTab(t *ooxml.Element) (tabSpec, bool) {
	pos, ok := ooxml.Twips(attrOr(t, "pos"))
	if !ok {
		return tabSpec{}, false
	}
	ts := tabSpec{stop: css.TabStop{Pos: max(0, pos)}}
	switch attrOr(t, "val") {
	case "clear":
		ts.clear = true
	case "center":
		ts.stop.Align = css.TabCenter
	case "right", "end":
		ts.stop.Align = css.TabRight
	case "decimal":
		ts.stop.Align = css.TabDecimal
	case "bar":
		// Word draws a rule at a bar stop and sets no tab at it: a tab
		// goes on to the next stop (17.18.84 ST_TabJc bar). litho/docx
		// para-tabs prints "after bar" at the left stop past the bar.
		ts.stop.Align = css.TabBar
	}
	ts.stop.Leader = tabLeader(attrOr(t, "leader"))
	return ts, true
}

// tabLeader maps a tab's leader (17.18.84 ST_TabTlc, 17.18.72
// ST_PTabLeader) to its fill.
func tabLeader(val string) css.TabLeader {
	switch val {
	case "dot":
		return css.TabLeaderDots
	case "hyphen":
		return css.TabLeaderHyphens
	case "underscore", "heavy":
		return css.TabLeaderUnderscore
	case "middleDot":
		return css.TabLeaderMiddleDots
	}
	return css.TabLeaderNone
}

// borderLines maps the compound and 3-D border styles of ST_Border
// (ECMA-376 Part 1, 17.18.2) to the bands Word prints them in
// ([css.BorderLines]).
var borderLines = map[string]css.LinesKind{
	"double":                 css.LinesDouble,
	"triple":                 css.LinesTriple,
	"thinThickSmallGap":      css.LinesThinThickSmall,
	"thickThinSmallGap":      css.LinesThickThinSmall,
	"thinThickThinSmallGap":  css.LinesThinThickThinSmall,
	"thinThickMediumGap":     css.LinesThinThickMedium,
	"thickThinMediumGap":     css.LinesThickThinMedium,
	"thinThickThinMediumGap": css.LinesThinThickThinMedium,
	"thinThickLargeGap":      css.LinesThinThickLarge,
	"thickThinLargeGap":      css.LinesThickThinLarge,
	"thinThickThinLargeGap":  css.LinesThinThickThinLarge,
	"threeDEmboss":           css.LinesEmboss,
	"threeDEngrave":          css.LinesEngrave,
}

// maxBorderEighths is the widest border read, in eighths of a point: a
// larger sz is read as this. Anti-DoS guard, not spec-mandated (17.18.24
// ST_EighthPointMeasure sets no maximum): Word keeps a border's width in
// a byte (MS-DOC, 2.9.16 Brc, dptLineWidth), and prints a sz of 255 at
// 31.875 points.
const maxBorderEighths = 255

// parseBorder reads one border element (ECMA-376 Part 1, 17.3.4: its val,
// its sz in eighths of a point, its space in points and its colour). A
// sz past the 96 eighths Word's interface offers is printed at its value
// ([maxBorderEighths]). A dotted, dashed, dashSmallGap, dotDash or
// dotDotDash border draws Word's dash pattern ([css.BorderDash]); Word
// fills dashDotStroked with a hatched tile, drawn here as dashed.
//
// # Corpus evidence
//
//   - openxmlsdk/docx O14ISOStrict/Word/top-Table_Top_Border-sz-255.docx:
//     Word prints table borders of dashSmallGap and sz 255 as dashes 32
//     points thick.
func (d *document) parseBorder(b *ooxml.Element) *borderSpec {
	val := attrOr(b, "val")
	bs := &borderSpec{val: val}
	sz := 4.0
	if v, ok := ooxml.Int(attrOr(b, "sz")); ok {
		sz = float64(max(2, min(maxBorderEighths, v)))
	}
	bs.Width = float64(sz / 8)
	switch val {
	case "nil", "none", "":
		bs.Style = css.BorderNone
		bs.Width = 0
	case "double", "triple", "thinThickSmallGap", "thickThinSmallGap", "thinThickThinSmallGap",
		"thinThickMediumGap", "thickThinMediumGap", "thinThickThinMediumGap",
		"thinThickLargeGap", "thickThinLargeGap", "thinThickThinLargeGap":
		bs.Style = css.Double
		bs.Lines = css.BorderLines{Kind: borderLines[val], Eighths: uint8(sz)} // fits uint8: at most maxBorderEighths
		bs.Width = bs.Lines.Width()
	case "wave", "doubleWave":
		// The sz stays in the lines so that paragraphs of borders of
		// other sizes keep their own boxes, though the zigzags are as
		// wide at every sz.
		bs.Style = css.Solid
		kind := css.LinesWave
		if val == "doubleWave" {
			bs.Style, kind = css.Double, css.LinesDoubleWave
		}
		bs.Lines = css.BorderLines{Kind: kind, Eighths: uint8(sz)} // fits uint8: at most maxBorderEighths
		bs.Width = bs.Lines.Width()
	case "dotted":
		bs.Style, bs.Dash = css.Dotted, css.DashWordDotted
	case "dashed":
		bs.Style, bs.Dash = css.Dashed, css.DashWordDashed
	case "dashSmallGap":
		bs.Style, bs.Dash = css.Dashed, css.DashWordSmallGap
	case "dotDash":
		bs.Style, bs.Dash = css.Dashed, css.DashWordDotDash
	case "dotDotDash":
		bs.Style, bs.Dash = css.Dashed, css.DashWordDotDotDash
	case "dashDotStroked":
		bs.Style = css.Dashed
	case "threeDEmboss", "threeDEngrave":
		bs.Style = css.Ridge
		if val == "threeDEngrave" {
			bs.Style = css.Groove
		}
		bs.Lines = css.BorderLines{Kind: borderLines[val], Eighths: uint8(sz)} // fits uint8: at most maxBorderEighths
		bs.Width = bs.Lines.Width()
	case "outset":
		bs.Style = css.Outset
	case "inset":
		bs.Style = css.Inset
	default:
		bs.Style = css.Solid
	}
	if v, ok := ooxml.Int(attrOr(b, "space")); ok {
		bs.space = float64(max(0, min(31, v)))
	}
	bs.Color = css.Color{A: 1}
	if c := d.parseColor(b, "color"); !c.auto {
		bs.Color = c.c
	} else {
		bs.auto = true
	}
	return bs
}

// singleLine3D returns b with an inset or outset style as a single solid
// line in its colour, as Word prints an inset or outset border (17.18.2)
// of a paragraph, of a page and of the cells of a table whose cells
// touch: the two shades of the 3-D look are drawn between spaced cells
// alone.
//
// # Corpus evidence
//
//   - litho/docx para-borders-shading: Word prints the inset and outset
//     paragraph borders of sz 12 in 2F5496 as 1.5-point lines of 2F5496
//     on every side.
//   - litho/docx tables-borders: Word prints the inset and outset borders
//     of sz 12 in 2F5496 of two tables of touching cells, outer and
//     inside, as solid lines of 2F5496.
//   - poi/docx document/bib-chernigovka.netdo.ru_download_docs_17459.docx:
//     the outset borders of a table of spaced cells print in a light and
//     a grey shade.
func singleLine3D(b css.Border) css.Border {
	if b.Style == css.Inset || b.Style == css.Outset {
		b.Style = css.Solid
	}
	return b
}
