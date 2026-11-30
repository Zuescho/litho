package css

import (
	"maps"
)

// shorthandDef defines a shorthand: the longhands it sets and how it
// expands a value into them. A longhand the value leaves out is reset to
// its initial value (CSS Cascade 4, 1.2).
type shorthandDef struct {
	longhands []propID
	expand    func(v []token, c *declCtx) ([]entry, bool)
}

// shorthands maps every shorthand and multi-longhand alias to its
// definition.
var shorthands map[string]shorthandDef

func ids(first propID, n int) []propID {
	out := make([]propID, n)
	for i := range out {
		out[i] = first + propID(i)
	}
	return out
}

// sideValues maps the count of values of a 1-to-4 value box shorthand,
// less one, to the value each of top, right, bottom and left takes (CSS
// Box 4, 3.1): one value sets the four sides; two set top and bottom, then
// right and left; three set top, then right and left, then bottom.
var sideValues = [4][4]int{{0, 0, 0, 0}, {0, 1, 0, 1}, {0, 1, 2, 1}, {0, 1, 2, 3}}

// boxShorthand expands a 1-to-4 value box shorthand onto the longhands of
// top, right, bottom and left (CSS Box 4, 3.1).
func boxShorthand(longhands [4]propID) shorthandDef {
	return shorthandDef{
		longhands: longhands[:],
		expand: func(v []token, c *declCtx) ([]entry, bool) {
			if len(v) < 1 || len(v) > 4 {
				return nil, false
			}
			vals := make([]any, len(v))
			for i, t := range v {
				pv, ok := props[longhands[0]].parse([]token{t}, c)
				if !ok {
					return nil, false
				}
				vals[i] = pv
			}
			pick := sideValues[len(v)-1]
			out := make([]entry, 4)
			for i := range out {
				out[i] = entry{id: longhands[i], v: vals[pick[i]]}
			}
			return out, true
		},
	}
}

// pairShorthand expands a 1-or-2 value logical shorthand (margin-block,
// padding-inline): start then end.
func pairShorthand(start, end propID) shorthandDef {
	return shorthandDef{
		longhands: []propID{start, end},
		expand: func(v []token, c *declCtx) ([]entry, bool) {
			if len(v) < 1 || len(v) > 2 {
				return nil, false
			}
			a, ok := props[start].parse(v[:1], c)
			if !ok {
				return nil, false
			}
			b := a
			if len(v) == 2 {
				if b, ok = props[end].parse(v[1:], c); !ok {
					return nil, false
				}
			}
			return []entry{{start, a}, {end, b}}, true
		},
	}
}

// borderSide parses <line-width> || <line-style> || <color> (CSS
// Backgrounds 3, 4.4) into width, style and colour values, initial for
// those left out.
func borderSide(v []token, c *declCtx) (width, style, colour any, ok bool) {
	if len(v) < 1 || len(v) > 3 {
		return nil, nil, nil, false
	}
	width, style, colour = wideInitial, wideInitial, wideInitial
	var w, s, col bool
	for _, t := range v {
		one := []token{t}
		if !s {
			if pv, ok := props[pBorderTopStyle].parse(one, c); ok {
				style, s = pv, true
				continue
			}
		}
		if !w {
			if pv, ok := parseBorderWidth(one, c); ok {
				width, w = pv, true
				continue
			}
		}
		if !col {
			if pv, ok := parseColor(t); ok {
				colour, col = pv, true
				continue
			}
		}
		return nil, nil, nil, false
	}
	return width, style, colour, true
}

func borderSideShorthand(side Side) shorthandDef {
	i := propID(side)
	return shorthandDef{
		longhands: []propID{pBorderTopWidth + i, pBorderTopStyle + i, pBorderTopColor + i},
		expand: func(v []token, c *declCtx) ([]entry, bool) {
			w, s, col, ok := borderSide(v, c)
			if !ok {
				return nil, false
			}
			return []entry{{pBorderTopWidth + i, w}, {pBorderTopStyle + i, s}, {pBorderTopColor + i, col}}, true
		},
	}
}

func initShorthands() {
	shorthands = map[string]shorthandDef{
		"margin":       boxShorthand([4]propID{pMarginTop, pMarginRight, pMarginBottom, pMarginLeft}),
		"padding":      boxShorthand([4]propID{pPaddingTop, pPaddingRight, pPaddingBottom, pPaddingLeft}),
		"inset":        boxShorthand([4]propID{pTop, pRight, pBottom, pLeft}),
		"position-try": positionTryShorthand(),
		"border-width": boxShorthand([4]propID{pBorderTopWidth, pBorderRightWidth, pBorderBottomWidth, pBorderLeftWidth}),
		"border-style": boxShorthand([4]propID{pBorderTopStyle, pBorderRightStyle, pBorderBottomStyle, pBorderLeftStyle}),
		"border-color": boxShorthand([4]propID{pBorderTopColor, pBorderRightColor, pBorderBottomColor, pBorderLeftColor}),

		"margin-block":   pairShorthand(pMarginTop, pMarginBottom),
		"margin-inline":  pairShorthand(pMarginLeft, pMarginRight),
		"padding-block":  pairShorthand(pPaddingTop, pPaddingBottom),
		"padding-inline": pairShorthand(pPaddingLeft, pPaddingRight),
		"inset-block":    pairShorthand(pTop, pBottom),
		"overflow":       pairShorthand(pOverflowX, pOverflowY),
		"inset-inline":   pairShorthand(pLeft, pRight),

		"contain-intrinsic-size": containIntrinsicShorthand(),
		"text-box":               textBoxShorthand(),
		"background-position":    bgPositionShorthand(),

		"border-top":    borderSideShorthand(Top),
		"border-right":  borderSideShorthand(Right),
		"border-bottom": borderSideShorthand(Bottom),
		"border-left":   borderSideShorthand(Left),
		"border": {
			longhands: append(append(append(ids(pBorderTopStyle, 4), ids(pBorderTopWidth, 4)...), ids(pBorderTopColor, 4)...), ids(pBorderImageSource, 5)...),
			expand: func(v []token, c *declCtx) ([]entry, bool) {
				w, s, col, ok := borderSide(v, c)
				if !ok {
					return nil, false
				}
				out := make([]entry, 0, 17)
				for i := range propID(4) {
					out = append(out, entry{pBorderTopStyle + i, s}, entry{pBorderTopWidth + i, w}, entry{pBorderTopColor + i, col})
				}
				// CSS Backgrounds 3, 4.4: border also resets border-image
				// to its initial value.
				for i := range propID(5) {
					out = append(out, entry{pBorderImageSource + i, wideInitial})
				}
				return out, true
			},
		},
		"border-radius": {longhands: ids(pRadiusTopLeft, 4), expand: expandRadius},
		"outline":       {longhands: ids(pOutlineStyle, 3), expand: expandOutline},
		"background":    {longhands: append(ids(pBgColor, 7), pBgPositionY, pBgAttachment), expand: expandBackground},
		"font": {
			longhands: append([]propID{pFontStyle, pFontWeight, pFontSize, pLineHeight, pFontFamily, pFontStretch, pFontKerning, pFontFeatureSettings, pFontLanguageOverride, pFontSizeAdjust, pFontVariationSettings, pFontOpticalSizing}, variantLonghands...),
			expand:    expandFont,
		},
		"list-style": {longhands: []propID{pListStyleType, pListStylePosition, pListStyleImage}, expand: expandListStyle},
		"text-decoration": {
			longhands: []propID{pTextDecoration, pTextDecorationStyle, pTextDecorationColor, pTextDecorationThickness},
			expand:    expandTextDecoration,
		},
		"white-space":         {longhands: []propID{pWhiteSpace, pTextWrapMode}, expand: expandWhiteSpace},
		"text-wrap":           {longhands: []propID{pTextWrapMode, pTextWrapStyle}, expand: expandTextWrap},
		"-webkit-text-stroke": {longhands: []propID{pTextStrokeWidth, pTextStrokeColor}, expand: expandTextStroke},
		"offset": {
			longhands: []propID{pOffsetPosition, pOffsetPath, pOffsetDistance, pOffsetRotate, pOffsetAnchor},
			expand:    expandOffset,
		},
		"text-emphasis": {
			longhands: []propID{pTextEmphasisStyle, pTextEmphasisColor},
			expand:    expandTextEmphasis,
		},
		"word-break": {
			longhands: []propID{pWordBreak, pOverflowWrap},
			expand: func(v []token, c *declCtx) ([]entry, bool) {
				// CSS Text 3, 5.2: the legacy break-word value is
				// word-break: normal with overflow-wrap: anywhere.
				if k, ok := keyword(v); ok && k == "break-word" {
					return []entry{{pWordBreak, WordBreakNormal}, {pOverflowWrap, Anywhere}}, true
				}
				pv, ok := props[pWordBreak].parse(v, c)
				if !ok {
					return nil, false
				}
				return []entry{{pWordBreak, pv}}, true
			},
		},
		"border-image":           {longhands: ids(pBorderImageSource, 5), expand: expandBorderImage(pBorderImageSource)},
		"mask-border":            {longhands: ids(pMaskBorderSource, 6), expand: expandMaskBorder},
		"-webkit-border-image":   {longhands: ids(pBorderImageSource, 5), expand: expandLegacyBorderImage(pBorderImageSource)},
		"-webkit-mask-box-image": {longhands: ids(pMaskBorderSource, 5), expand: expandLegacyBorderImage(pMaskBorderSource)},
		"mask":                   {longhands: ids(pMaskImage, 8), expand: expandMask},
		"page-break-before":      legacyBreak(pBreakBefore),
		"page-break-after":       legacyBreak(pBreakAfter),
		"page-break-inside":      legacyBreakInside(),
		"all":                    {longhands: allLonghands(), expand: expandAll},
		"font-variant":           {longhands: variantLonghands, expand: expandFontVariant},
		"container":              {longhands: []propID{pContainerName, pContainerType}, expand: expandContainer},
	}
	maps.Copy(shorthands, flexShorthands())
	maps.Copy(shorthands, gridShorthands())
	maps.Copy(shorthands, textOverflowShorthands())
	maps.Copy(shorthands, logicalShorthands())
	maps.Copy(shorthands, textFontShorthands())
	maps.Copy(shorthands, multicolShorthands())
	maps.Copy(shorthands, animationShorthands())
	maps.Copy(shorthands, chromiumKeywordNames())
	// word-break is a shorthand for its legacy break-word value: the name
	// resolves through the shorthand alone.
	delete(longhandByName, "word-break")
}

// allLonghands returns the longhands the all shorthand resets: every
// property but direction and unicode-bidi (CSS Cascade 5, 3.2). Custom
// properties are not longhands and keep their values.
func allLonghands() []propID {
	out := make([]propID, 0, numProps)
	for id := range numProps {
		if id != pDirection && id != pUnicodeBidi {
			out = append(out, id)
		}
	}
	return out
}

// expandAll expands a value of all that is not a CSS-wide keyword, which
// the declaration's expansion handles before: all accepts only those
// (CSS Cascade 5, 3.2), so any other value is invalid.
func expandAll([]token, *declCtx) ([]entry, bool) {
	return nil, false
}

// legacyBreak maps page-break-before and page-break-after onto
// break-before and break-after (CSS Fragmentation 3, 3.4): always is page.
func legacyBreak(id propID) shorthandDef {
	return shorthandDef{
		longhands: []propID{id},
		expand: func(v []token, _ *declCtx) ([]entry, bool) {
			k, ok := keyword(v)
			if !ok {
				return nil, false
			}
			b, ok := map[string]Break{
				"auto": BreakAuto, "always": Page, "avoid": BreakAvoid, "left": LeftPage, "right": RightPage,
			}[k]
			return []entry{{id, b}}, ok
		},
	}
}

// legacyBreakInside maps page-break-inside onto break-inside (CSS
// Fragmentation 3, 3.4): auto and avoid alone, the values the two share.
func legacyBreakInside() shorthandDef {
	return shorthandDef{
		longhands: []propID{pBreakInside},
		expand: func(v []token, _ *declCtx) ([]entry, bool) {
			k, ok := keyword(v)
			if !ok {
				return nil, false
			}
			b, ok := map[string]BreakInside{"auto": InsideAuto, "avoid": InsideAvoid}[k]
			return []entry{{pBreakInside, b}}, ok
		},
	}
}

// expandRadius expands border-radius (CSS Backgrounds 3, 5.1): one to four
// horizontal radii, optionally a slash and one to four vertical radii.
func expandRadius(v []token, _ *declCtx) ([]entry, bool) {
	h, vv, ok := parseRadii(v)
	if !ok {
		return nil, false
	}
	out := make([]entry, 4)
	for i := range out {
		out[i] = entry{pRadiusTopLeft + propID(i), radiusSpec{h: h[i], v: vv[i]}}
	}
	return out, true
}

// parseRadii parses the value of border-radius into the horizontal and
// vertical radius of each corner (CSS Backgrounds 3, 5.1).
func parseRadii(v []token) ([4]length, [4]length, bool) {
	hs, vs := v, []token(nil)
	for i, t := range v {
		if t.isDelim('/') {
			hs, vs = v[:i], v[i+1:]
			if len(vs) == 0 {
				return [4]length{}, [4]length{}, false
			}
			break
		}
	}
	parse4 := func(l []token) ([4]length, bool) {
		var out [4]length
		if len(l) < 1 || len(l) > 4 {
			return out, false
		}
		vals := make([]length, len(l))
		for i, t := range l {
			x, ok := parseLength(t, allowPct|nonNeg|allowMixed)
			if !ok {
				return out, false
			}
			vals[i] = x
		}
		pick := sideValues[len(l)-1]
		for i := range out {
			out[i] = vals[pick[i]]
		}
		return out, true
	}
	h, ok := parse4(hs)
	if !ok {
		return h, h, false
	}
	vv := h
	if vs != nil {
		if vv, ok = parse4(vs); !ok {
			return h, vv, false
		}
	}
	return h, vv, true
}

// systemFonts are the system font keywords of the font shorthand (CSS
// Fonts 4, 2.8).
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 prints a paragraph of each of the six in
//     Liberation Sans at 12 points, its standard sans-serif at the medium
//     size, upright and of normal weight, a later font-weight: bold
//     applying over caption.
var systemFonts = map[string]bool{
	"caption": true, "icon": true, "menu": true, "message-box": true, "small-caption": true, "status-bar": true,
}

// expandFont expands the font shorthand (CSS Fonts 4, 2.8): up to four of
// style, variant, weight and stretch keyword (normal matching any), the
// size, an optional slash and line height, then the
// families. A system font keyword sets the system font ([systemFonts]).
func expandFont(v []token, c *declCtx) ([]entry, bool) {
	out := []entry{
		{pFontStyle, wideInitial},
		{pFontVariant, wideInitial},
		{pFontWeight, wideInitial},
		{pFontSize, wideInitial},
		{pLineHeight, wideInitial},
		{pFontFamily, wideInitial},
		{pFontStretch, wideInitial},
		// The shorthand resets font-kerning, font-feature-settings,
		// font-language-override, font-size-adjust,
		// font-variation-settings, font-optical-sizing and the
		// font-variant longhands it cannot set (CSS Fonts 4, 2.8).
		{pFontKerning, wideInitial},
		{pFontFeatureSettings, wideInitial},
		{pFontVariationSettings, wideInitial},
		{pFontOpticalSizing, wideInitial},
		{pFontLanguageOverride, wideInitial},
		{pFontSizeAdjust, wideInitial},
		{pFontVariantLigatures, wideInitial},
		{pFontVariantAlternates, wideInitial},
		{pFontVariantNumeric, wideInitial},
		{pFontVariantEastAsian, wideInitial},
		{pFontVariantPosition, wideInitial},
		{pFontVariantEmoji, wideInitial},
	}
	if k, ok := keyword(v); ok && systemFonts[k] {
		// A system font sets the longhands to the font of the system's
		// widgets (CSS Fonts 4, 2.8). Chromium on Linux draws all six as
		// its standard sans-serif face at the medium size, upright and of
		// normal weight; litho takes them so.
		size, sok := parseFontSize([]token{{typ: tIdent, value: "medium"}}, c)
		fam, fok := parseFontFamily([]token{{typ: tIdent, value: "sans-serif"}}, c)
		if !sok || !fok {
			return nil, false
		}
		out[3].v, out[5].v = size, fam
		return out, true
	}
	i := 0
	var style, variant, weight, stretch bool
	for n := 0; i < len(v) && n < 4; n++ {
		t := v[i]
		one := v[i : i+1]
		if t.isIdent("normal") {
			i++
			continue
		}
		if !style {
			if pv, ok := parseFontStyle(one, c); ok {
				out[0].v, style = pv, true
				i++
				continue
			}
		}
		if !variant && t.isIdent("small-caps") {
			out[1].v, variant = SmallCaps, true
			i++
			continue
		}
		if !weight && (t.typ == tNumber || t.typ == tIdent) {
			if pv, ok := parseFontWeight(one, c); ok {
				out[2].v, weight = pv, true
				i++
				continue
			}
		}
		if p, ok := stretchKeywords[lower(t.value)]; ok && !stretch && t.typ == tIdent {
			out[6].v, stretch = p, true
			i++
			continue
		}
		break
	}
	if i >= len(v) {
		return nil, false
	}
	size, ok := parseFontSize(v[i:i+1], c)
	if !ok {
		return nil, false
	}
	out[3].v = size
	i++
	if i < len(v) && v[i].isDelim('/') {
		if i+1 >= len(v) {
			return nil, false
		}
		lh, ok := parseLineHeight(v[i+1:i+2], c)
		if !ok {
			return nil, false
		}
		out[4].v = lh
		i += 2
	}
	fam, ok := parseFontFamily(v[i:], c)
	if !ok {
		return nil, false
	}
	out[5].v = fam
	return out, true
}

// expandListStyle expands list-style (CSS Lists 3, 3.4): type, position
// and image in any order; none sets whichever of type and image is left.
func expandListStyle(v []token, c *declCtx) ([]entry, bool) {
	if len(v) < 1 || len(v) > 3 {
		return nil, false
	}
	var typ, pos, img any
	nones := 0
	for _, t := range v {
		one := []token{t}
		if t.isIdent("none") {
			nones++
			continue
		}
		if pos == nil {
			if pv, ok := props[pListStylePosition].parse(one, c); ok {
				pos = pv
				continue
			}
		}
		if img == nil && t.typ != tIdent {
			if pv, ok := parseImage(one, c); ok {
				img = pv
				continue
			}
		}
		if typ == nil {
			if pv, ok := parseListStyleType(one, c); ok {
				typ = pv
				continue
			}
		}
		return nil, false
	}
	for ; nones > 0; nones-- {
		switch {
		case typ == nil:
			typ = ListNone
		case img == nil:
			img = ""
		default:
			return nil, false
		}
	}
	if typ == nil {
		typ = wideInitial
	}
	if pos == nil {
		pos = wideInitial
	}
	if img == nil {
		img = wideInitial
	}
	return []entry{{pListStyleType, typ}, {pListStylePosition, pos}, {pListStyleImage, img}}, true
}

// decorationStyles are the text-decoration-style keywords.
var decorationStyles = map[string]DecorationStyle{
	"solid": DecorationSolid, "double": DecorationDouble, "dotted": DecorationDotted, "dashed": DecorationDashed, "wavy": DecorationWavy,
}

// expandTextDecoration expands text-decoration (CSS Text Decoration 3,
// 2.4, with the thickness of level 4) onto its line, style, colour and
// thickness.
func expandTextDecoration(v []token, c *declCtx) ([]entry, bool) {
	var lines []token
	var style, colour, thick any = wideInitial, wideInitial, wideInitial
	seenStyle, seenColour, seenThick := false, false, false
	for _, t := range v {
		switch {
		case t.typ == tIdent && !seenStyle && hasKey(decorationStyles, lower(t.value)):
			style, seenStyle = decorationStyles[lower(t.value)], true
		case t.typ == tIdent && (lower(t.value) == "underline" || lower(t.value) == "overline" ||
			lower(t.value) == "line-through" || lower(t.value) == "blink" || lower(t.value) == "none"):
			lines = append(lines, t)
		default:
			if col, ok := parseColor(t); ok && !seenColour {
				colour, seenColour = col, true
				continue
			}
			if d, ok := parseDim([]token{t}, allowPct|allowMixed, kwThickness, false); ok && !seenThick {
				thick, seenThick = d, true
				continue
			}
			return nil, false
		}
	}
	var line any = wideInitial
	if len(lines) > 0 {
		d, ok := parseDecorationLine(lines, c)
		if !ok {
			return nil, false
		}
		line = d
	}
	return []entry{{pTextDecoration, line}, {pTextDecorationStyle, style}, {pTextDecorationColor, colour}, {pTextDecorationThickness, thick}}, true
}

// hasKey reports whether m holds k.
func hasKey[V any](m map[string]V, k string) bool {
	_, ok := m[k]
	return ok
}
