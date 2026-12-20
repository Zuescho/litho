package slides

import (
	"math"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/symbolfont"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// bullet makes the paragraph node a list item with the bullet or number
// of p (ECMA-376 Part 1, 21.1.2.4; Outliner::ImpCalcBulletArea and
// StripBullet): the bullet's size is its scale of the first run's size,
// its colour the bullet's or the first run's. With a hanging indent the
// bullet sits at the first line's indent and the text at the left margin,
// pushed past the bullet when the bullet is wider than the indent; with
// any other indent, or a centred or end-aligned paragraph, the bullet
// opens the first line. A number stands on the text's baseline, and so
// does a character or a picture under PowerPoint's rules, which sets a
// bullet on its paragraph's baseline, a picture at its own size
// ([powerPointPictureBullet]); under Impress's a character or a picture,
// as tall as the size, is centred on the first line's text height. A
// character of a symbol font drawn in another face takes, under
// PowerPoint's rules, the advance Office's font gives it ([officeAdvance]),
// so that the text after it starts where PowerPoint starts it.
//
// The bullet so sits at the larger of 0 and the smaller of the margin and
// the margin plus the indent, and the text the indent's magnitude past the
// bullet whatever its sign, as Impress maps a DrawingML margin and indent
// onto its numbering (TextParagraphProperties::pushToPropSet). A first line
// that starts shift points right of where its indent puts it moves its
// bullet and its text by as much ([powerPointClampsIndent]).
//
// # Corpus evidence
//
//   - libreoffice/pptx: sd/bullet-indent.pptx with its first paragraph's margin and
//     positive indent set to 0 and 25.5, 36 and 25.5, 36 and 54, 18 and 10,
//     54 and 18 points prints the bullet at the margin and the text at the
//     margin plus the indent, to 0.01 point, in each.
//   - libreoffice/pptx: sd/n83889.pptx prints its Wingdings 0xA7 bullets
//     at 18.025 points on the baselines of their lines, 343.76 and 311.31,
//     8.26 points wide, the text starting 8.24 points after the bullet,
//     where its margin and indent are both 0.
func (b *builder) bullet(node *layout.Node, p *Paragraph, first *RunStyle, lb lineBox, runLines bool, f fit, number int, indent, shift float64) {
	bu := p.Bullet
	rel := bu.Scale
	if !numeric.Positive(rel) || rel > maxBulletScale {
		rel = 1
	}
	size := min(max(first.Size, 0), maxFontSize)
	if size == 0 {
		size = defaultFontSize
	}
	pts := bu.Points > 0 && bu.Points <= maxFontSize
	switch {
	case powerPointRoundsBullet(b.doc) && f.font != 1:
		if pts {
			size = scaledSize(bu.Points, f.font)
		} else {
			size = scaledSize(size, f.font) * rel
		}
	case pts:
		size = bu.Points * f.font
	default:
		size *= rel * f.font
	}
	size = max(size, 1)
	rs := *first
	rs.Size = size
	rs.Underline, rs.Strike, rs.Script, rs.Caps, rs.Spacing = false, false, Baseline, CapsNone, 0
	rs.UnderlineStyle, rs.UnderlineHeavy, rs.DoubleStrike = css.DecorationSolid, false, false
	rs.UnderlineOffice = css.OfficeUnderlineNone
	rs.Effects = nil
	if len(bu.Families) > 0 {
		rs.Families = bu.Families
	}
	if bu.Color.A > 0 {
		rs.Color = bu.Color
	}
	ms := b.inline(node.Style, &rs, 1)
	ms.WhiteSpace = css.Pre
	ms.TextAlign = css.AlignStart
	var label string
	var bw float64
	symbol, office := true, false
	marker := &layout.Node{Kind: layout.Element, Style: ms, Role: "Lbl"}
	kind, char := bu.Kind, bu.Char
	if c, ok := wingdingsCircle(bu.Format, max(number, 1)); ok && kind == BulletNumber {
		// PowerPoint draws the Wingdings circled numbers as it draws a
		// Wingdings bullet.
		kind, char, rs.Families = BulletChar, string(c), []string{"Wingdings"}
	}
	switch kind {
	case BulletChar:
		var txt string
		fams := rs.Families
		label, txt, rs.Families = symbolfont.Recode(char, rs.Families)
		if label == "" {
			return
		}
		if u, ok := powerPointBullet(char, fams); ok && !b.doc.ImpressBullets {
			txt = u
		}
		ms.FontFamilies = families(rs.Families)
		marker.Children = []*layout.Node{{Kind: layout.Text, Style: ms, Text: label}}
		bw = b.width(label, b.textStyle(&rs, 1))
		rec := recoded{text: txt}
		if !b.doc.ImpressBullets {
			office = true
			if w, ok := officeAdvance(char, fams); ok {
				if numeric.Positive(bw) && math.Abs(w-bw/size) > officeAdvanceTolerance {
					rec.scale = w * size / bw
				}
				bw = w * size
			}
		}
		if (txt != label || rec.scale != 0) && len(b.recode) < maxRecode {
			b.recode[label] = rec
		}
	case BulletNumber:
		var ok bool
		label, ok = formatNumber(bu.Format, max(number, 1))
		if !ok {
			msg := " is drawn in Arabic numbers"
			if !isASCII(label) {
				msg = " is approximated at " + itoa(max(number, 1))
			}
			b.warn(warn.ValueFormatUnsupported, warn.Approximated, "the number format "+quote(bu.Format)+msg)
		}
		symbol = false
		if script, latinPunct := complexScriptScheme(bu.Format); script && !b.doc.ImpressBullets {
			marker.Children, bw = b.complexScriptLabel(node.Style, label, rs, first, latinPunct)
			break
		}
		if len(bu.Families) > 0 && !isASCII(label) {
			rs.Families = numberFamilies(bu.Families, first.Families)
			if ea := int(first.EastAsian) - 1; ea >= 0 && ea < len(first.Families) && !hasASCII(label) {
				rs.Families = numberFamilies(first.Families[ea:ea+1], rs.Families)
			}
			ms.FontFamilies = families(rs.Families)
		}
		marker.Children = []*layout.Node{{Kind: layout.Text, Style: ms, Text: label}}
		bw = b.width(label, b.textStyle(&rs, 1))
	case BulletPicture:
		pic := bu.Picture
		if pic == nil || (pic.Source == nil && pic.Vector == nil) || !numeric.Positive(pic.Width) || !numeric.Positive(pic.Height) {
			b.warn(warn.PictureMissing, warn.Omitted, "a picture bullet has no picture and is left out")
			return
		}
		ps := css.Initial()
		ps.Display = css.InlineBlock
		h := size
		bw = size * pic.Width / pic.Height
		if !b.doc.ImpressBullets {
			h, bw = powerPointPictureBullet(size, pic.Width/pic.Height)
			office = true
		}
		ps.Height = css.Pts(h)
		ps.Width = css.Pts(bw)
		marker.Children = []*layout.Node{{Kind: layout.Replaced, Style: ps, Picture: pic}}
	case BulletNone:
		return
	default:
		return
	}
	raise := 0.0
	if symbol && !office {
		// Centred on the first line's text height: the bullet's box, its
		// face's ascent plus descent tall, centred on the line's natural
		// height, which sits at the bottom of the spaced line.
		bh, bd := size, 0.0
		if kind == BulletChar {
			m := b.faceMetrics(b.textStyle(&rs, 1))
			bh, bd = m.Ascent+m.Descent, m.Descent
		}
		base := lb.height - lb.text + float64(lb.text/2) + float64(bh/2) - bd
		if r := lb.ascent - base; numeric.Finite(r) {
			raise = r
		}
	}
	// In a start-aligned paragraph the bullet is a box of its own at the
	// first line's indent when it hangs, else at the margin, its baseline
	// on the line's less its raise; the first line's text starts at the
	// indent, or past the bullet when the bullet reaches further. A label
	// box (LabelWidth) ends where the first line starts, the indent.
	// Otherwise the bullet opens the first line, as wide as the hanging
	// indent or the label box when it is wider.
	st := node.Style
	startAligned := st.TextAlign == css.AlignStart || st.TextAlign == css.AlignJustify ||
		(st.TextAlign == css.AlignLeft && st.Direction != css.RTL) || (st.TextAlign == css.AlignRight && st.Direction == css.RTL)
	lw := 0.0
	if numeric.PositiveFinite(p.LabelWidth) {
		lw = min(p.LabelWidth, maxCoordinate)
	}
	if startAligned {
		bx, from := min(indent, 0), max(indent, 0)
		if lw > 0 {
			bx, from = indent-lw, indent
		}
		bx, from = bx+shift, from+shift
		ms.Display = css.Block
		ms.Position = css.Absolute
		// Painted first in its paragraph, which stacks its own content, so
		// that the bullet reads just before its own text.
		ms.ZIndex = css.ZIndex{Level: -1}
		st.ZIndex = css.ZIndex{}
		ms.LineRule = css.LineRuleExact
		ms.LineHeight = css.Pts(lb.height)
		ms.Top = css.Pts(st.Padding[css.Top].Value - raise)
		if runLines {
			// The paragraph sets its first line's baseline at the line's
			// ascent, where the bullet's exact line sets its own at four
			// fifths of the line.
			ms.Top = css.Pts(st.Padding[css.Top].Value - raise + lb.ascent - float64(0.8*lb.height))
		}
		if st.Direction == css.RTL {
			ms.Right = css.Pts(bx)
			ms.TextAlign = css.AlignRight
		} else {
			ms.Left = css.Pts(bx)
		}
		ms.Width = css.Pts(bw + 1)
		st.TextIndent = css.Pts(max(from, bx+bw))
		node.Children = append([]*layout.Node{marker}, node.Children...)
		return
	}
	ms.Display = css.InlineBlock
	ms.Width = css.Pts(max(bw, -indent))
	if lw > 0 {
		st.TextIndent = css.Pts(indent - lw + shift)
		ms.Width = css.Pts(max(bw, lw))
	}
	ms.Position = css.Relative
	ms.Top = css.Pts(-raise)
	if runLines {
		// The bullet opens the first line as tall as the line's text,
		// growing it none.
		ms.RunLine = css.RunLine{Ascent: lb.ascent, Height: lb.height}
	}
	node.Children = append([]*layout.Node{marker}, node.Children...)
}

// powerPointBullet returns the character PowerPoint writes in the text of
// a bullet of the character c in the families fams, the first Wingdings
// or Symbol: the Unicode character [powerPointBullets] gives its code, a
// character from 0x20 to 0xFF or that code in the private use area at
// U+F000, as ISO 32000-1, 9.10.3 lets a ToUnicode map a glyph to the
// character it stands for. It is false for another font and for a code
// the table leaves out, whose private-use character PowerPoint writes as
// it is.
func powerPointBullet(c string, fams []string) (string, bool) {
	code, size := utf8.DecodeRuneInString(c)
	if size == 0 || size != len(c) || len(fams) == 0 {
		return "", false
	}
	table, ok := powerPointBullets[strings.ToLower(strings.TrimSpace(fams[0]))]
	if !ok {
		return "", false
	}
	if code >= 0xf020 && code <= 0xf0ff {
		code -= 0xf000
	}
	u, ok := table[code]
	if !ok {
		return "", false
	}
	return string(u), true
}

// officeAdvance returns the advance, in ems, Office's symbol font gives
// the character c of a bullet in the families fams, the first a symbol
// font [symbolfont.OfficeAdvance] knows: c is one code, from 0x20 to 0xFF
// or that code in the private use area at U+F000. It is false for any
// other bullet, whose face draws it at its own advance.
func officeAdvance(c string, fams []string) (float64, bool) {
	code, size := utf8.DecodeRuneInString(c)
	if size == 0 || size != len(c) || len(fams) == 0 {
		return 0, false
	}
	return symbolfont.OfficeAdvance(fams[0], code)
}

// powerPointBullets maps, by family, the codes of Wingdings and Symbol to
// the character PowerPoint writes in the text of a bullet of the code,
// where its PDF names one; PowerPoint writes every other code of these
// fonts, and every code of Wingdings 2, Wingdings 3 and Webdings, as its
// private-use character.
//
// # Corpus evidence
//
//   - probe, pptx: PowerPoint prints every code 0x21 to 0xFF of Wingdings,
//     Wingdings 2, Wingdings 3, Symbol and Webdings as a bullet; its text
//     names these characters and the private-use one for every other.
//   - libreoffice/pptx: sd/bulletColor.pptx and sd/bulletMarginAndIndent.pptx
//     write Wingdings "q" as U+2751, sd/n83889.pptx Wingdings 0xA7 as
//     U+25AA, sd/rightToLeftParagraph.pptx Wingdings "v" as U+2756,
//     oox/outliner-list-style.pptx and sd/bullet-indent.pptx Wingdings "l"
//     as U+26AB, sd/tdf123090.pptx Wingdings "n" as U+25FC.
//   - litho/pptx: bullets-character writes Wingdings 0xD8 as U+27A2 and
//     0xFC as U+2713.
//   - openxmlsdk/pptx: v2FxTestFiles/presentation/O12_templates
//     EdStudPres_TP10167125.potx writes Wingdings 0xA8 as U+F0A8, and
//     Stafftrain_TP10167128.potx Wingdings 2 0x97 as U+F097.
var powerPointBullets = map[string]map[rune]rune{
	"wingdings": {
		0x4A: '\u263a', 0x6C: '\u26ab', 0x6E: '\u25fc', 0x71: '\u2751', 0x73: '\u2b27', 0x74: '\u29eb', 0x75: '\u25c6',
		0x76: '\u2756', 0xA7: '\u25aa', 0xD8: '\u27a2', 0xE0: '\u2192', 0xE8: '\u2794', 0xFC: '\u2713',
	},
	"symbol": {
		0x28: '(', 0x29: ')', 0x2B: '+', 0x2D: '\u2212', 0x3D: '=', 0x5E: '\u22a5', 0xAE: '\u2192', 0xB7: '\u2022',
		0xBE: '\u23af', 0xD3: '\u00a9', 0xE3: '\u00a9',
	},
}

// maxRecode caps the recoded bullet characters a text body remembers.
// Anti-DoS guard, not spec-mandated: a body's bullets use a few
// characters, and a symbol font has 224.
const maxRecode = 1024

// officeAdvanceTolerance is the difference, in ems, between Office's
// advance of a symbol font's code and the advance of the glyph drawn for
// it past which the glyph's text is written at Office's advance: the
// precision of [symbolfont.OfficeAdvance], a thousandth of an em.
const officeAdvanceTolerance = 0.001

// recoded is what a bullet's character drawn in a face that stands in for
// a symbol font stands for.
type recoded struct {
	// text is the text the character stands for, as the printed text
	// reads it.
	text string
	// scale, when not 0, is Office's advance of the code over the advance
	// of the glyph drawn ([recodeLabels]).
	scale float64
}

// recodeLabels gives the glyphs of the bullets of frags the text their
// characters stand for, by recode: a bullet drawn at an OpenSymbol code
// point reads as its symbol font's private-use code, or as the character
// PowerPoint writes for it. The bullets are the runs of the frags whose
// structure element is a Lbl. It returns frags, a bullet that changes its
// advance replaced as below.
//
// A private-use code means nothing to a reader, so the Lbl of a recoded
// bullet carries as its ActualText the text it stands for, else the
// character drawn when that text is private-use, a bullet when that one
// is too (ISO 19005-2, 6.2.11.7.3; ISO 14289-2, 8.4.3).
//
// A bullet of one glyph whose recoding carries a scale reads at Office's
// advance, as PowerPoint writes it: its glyph stays as drawn, painted as
// its outline, an artifact, and its text is written invisible over it,
// scaled across to that advance (ISO 32000-1, 9.3.4 and 9.3.6), so that a
// reader sets it apart from the text after it where PowerPoint's PDF
// does. A run drawn in a colour face, or stroked, keeps its glyph.
func (b *builder) recodeLabels(frags []typeset.Fragment, recode map[string]recoded) []typeset.Fragment {
	var out []typeset.Fragment
	for k, f := range frags {
		switch v := f.(type) {
		case *typeset.Text:
			if v.Parent == nil || v.Parent.Role != "Lbl" {
				break
			}
			scale := 0.0
			for i, g := range v.Glyphs {
				if !g.HasText() {
					continue
				}
				if r, ok := recode[v.GlyphText(i)]; ok {
					if v.Parent.ActualText == "" {
						v.Parent.ActualText = readable(v.GlyphText(i))
						if readable(r.text) == r.text {
							v.Parent.ActualText = r.text
						}
					}
					scale = r.scale
				}
			}
			v.MapGlyphTexts(func(s string) string {
				if r, ok := recode[s]; ok {
					return r.text
				}
				return s
			})
			if shown := b.officeGlyph(v, scale); shown != nil {
				if out == nil {
					out = append(make([]typeset.Fragment, 0, len(frags)+1), frags[:k]...)
				}
				out = append(out, shown)
			}
		case *typeset.Group:
			v.Content = b.recodeLabels(v.Content, recode)
		}
		if out != nil {
			out = append(out, f)
		}
	}
	if out == nil {
		return frags
	}
	return out
}

// officeGlyph returns the outline of the one glyph of the bullet run t,
// an artifact, and makes t invisible text scaled across by scale, when
// scale is positive and t can be so drawn; else nil, t unchanged.
func (b *builder) officeGlyph(t *typeset.Text, scale float64) *typeset.Path {
	if !numeric.Positive(scale) || len(t.Glyphs) != 1 || t.Invisible || t.Stroke > 0 || t.Palette != nil || t.HScale != 0 || t.Skew != 0 || !(t.Color.A > 0) {
		return nil
	}
	ops := b.outlines.Run(nil, t)
	if len(ops) == 0 {
		return nil
	}
	t.Invisible = true
	t.HScale = min(max(scale, typeset.MinHScale), typeset.MaxHScale)
	return &typeset.Path{Ops: ops, Fill: &typeset.Fill{Color: t.Color}}
}

// readable returns s, or a bullet when s holds a private-use character
// (Unicode, 23.5), which a reader cannot name.
func readable(s string) string {
	for _, r := range s {
		if unicode.In(r, unicode.Co) {
			return "•"
		}
	}
	return s
}

// powerPointPictureBullet returns the height and width of a picture
// bullet of the size size, its picture's width over its height aspect,
// as PowerPoint prints it (ECMA-376 Part 1, 21.1.2.4.2 buBlip; the
// clause leaves the size to the application): seven tenths of the size
// tall, the width by the aspect, each a whole hundredth of an inch. The
// bullet stands on its line's baseline.
//
// # Corpus evidence
//
//   - litho/pptx: bullets-picture's bullets of 12, 18, 20, 24 and 30
//     points print 8.64, 12.96, 13.68, 16.56 and 20.88 points tall, their
//     bottoms on their lines' baselines.
//   - libreoffice/pptx: sd/tdf114913.pptx's bullet of 28 points prints 19.44
//     points tall, sd-data/fdo90607.pptx's of 32 points 22.32.
func powerPointPictureBullet(size, aspect float64) (h, w float64) {
	const hundredth = 0.72
	h = max(math.Round(size*0.7/hundredth), 1) * hundredth
	if !numeric.PositiveFinite(aspect) {
		aspect = 1
	}
	w = max(math.Round(h*aspect/hundredth), 1) * hundredth
	return h, w
}

// powerPointRoundsBullet reports whether a bullet of doc under a saved
// font scale is sized from its text's size as that text is scaled,
// rounded to a point ([scaledSize]), then by its own scale: under
// PowerPoint's rules. Impress scales the unrounded size.
//
// # Corpus evidence
//
//   - litho/pptx: text-autofit's body of 28-point text at fontScale 55%
//     prints its text and its bullets at 15 points (15.145 on the
//     reference's page scale of 1.0097, the 20-point title at 20.185),
//     where the unrounded 15.4 would print the bullets larger.
func powerPointRoundsBullet(doc *Document) bool {
	return doc != nil && doc.Fallback != text.FallbackLibreOffice
}

// maxBulletScale caps a bullet's scale of the text size. Anti-DoS guard,
// not spec-mandated: DrawingML allows 25% to 400% (21.1.10.29
// ST_TextBulletSizePercent).
const maxBulletScale = 4

// numberFamilies returns first's faces, then those of then that first
// lacks: the faces of a number label beyond ASCII, whose bullet face is
// bu, in a paragraph whose first run's faces are run, are
// numberFamilies(bu, run), the run's for the characters the bullet's
// face lacks. PowerPoint draws an East Asian numeral in the run's East
// Asian face, the ASCII punctuation after it in the bullet face: a label
// of no ASCII character takes that face first, where the run names one.
//
// # Corpus evidence
//
//   - litho/pptx: bullets-autonumber, bullet face +mj-lt (Calibri) and
//     runs of East Asian face Noto Sans CJK JP, prints its 一, 四, １
//     and ４ in a gothic face (MS Gothic, for the Noto Sans CJK JP the
//     printer lacks), where the face that would replace Calibri for
//     them is a Mincho, and the full stop after 一 in Calibri.
//   - probe, pptx: ea-numbering, bullet face +mj-lt and runs of East
//     Asian face MS Gothic, prints in PowerPoint ① to ⑳, １ to
//     １００００, 一○○, and 一○． with its full-width full stop in MS
//     Gothic, where Calibri has ①; the full stop after क and अ in
//     Calibri.
func numberFamilies(first, then []string) []string {
	out := make([]string, 0, len(first)+len(then))
	out = append(out, first...)
	for _, f := range then {
		if !slices.Contains(out, f) {
			out = append(out, f)
		}
	}
	return out
}

// complexScriptScheme reports an autonumber scheme of format written in
// a complex script, Thai, Arabic, Hebrew or Devanagari, and whether its
// punctuation, Devanagari's, takes the run's Latin face
// ([builder.complexScriptLabel]).
func complexScriptScheme(format string) (script, latinPunct bool) {
	for _, p := range []string{"thai", "arabic1", "arabic2", "hebrew", "hindi"} {
		if strings.HasPrefix(format, p) {
			return true, p == "hindi"
		}
	}
	return false, false
}

// powerPointComplexScriptFace is the face PowerPoint draws a complex
// script label in when its paragraph's first run names no complex script
// face.
const powerPointComplexScriptFace = "Arial"

// complexScriptLabel returns the text of the label of a complex script
// scheme ([complexScriptScheme]) drawn under PowerPoint's rules, and its
// width: PowerPoint draws it in the complex script face of the first run
// first, whatever the bullet's face, and Arial where the run names none;
// the punctuation of a Devanagari scheme in the run's Latin face. rs is
// the label's run style, ps the paragraph's style.
//
// # Corpus evidence
//
//   - probe, pptx: ea-punct-face prints in PowerPoint thaiAlpha, thaiNum,
//     arabic1Minus, arabic2Minus and hebrew2Minus labels, letters and
//     punctuation, in Tahoma for runs of complex script face Tahoma, in
//     Arial for runs that name Arial or none (the Thai letters, which
//     Arial lacks, in Browallia New); the hindiAlpha, hindiAlpha1 and
//     hindiNum letters in Mangal and their full stop and parenthesis in
//     the run's Latin face, Calibri or Times New Roman; the same with no
//     bullet face and with a bullet face of Calibri, Times New Roman or
//     Courier New.
func (b *builder) complexScriptLabel(ps *css.Style, label string, rs RunStyle, first *RunStyle, latinPunct bool) ([]*layout.Node, float64) {
	cs := powerPointComplexScriptFace
	if i := int(first.ComplexScript) - 1; i >= 0 && i < len(first.Families) {
		cs = first.Families[i]
	}
	scriptStyle, latinStyle := rs, rs
	scriptStyle.Families = numberFamilies([]string{cs}, first.Families)
	latinStyle.Families = first.Families
	var out []*layout.Node
	w := 0.0
	for label != "" {
		latin := latinPunct && label[0] < utf8.RuneSelf
		n := 0
		for n < len(label) && (latinPunct && label[n] < utf8.RuneSelf) == latin {
			_, size := utf8.DecodeRuneInString(label[n:])
			n += size
		}
		part := &scriptStyle
		if latin {
			part = &latinStyle
		}
		st := b.inline(ps, part, 1)
		st.WhiteSpace = css.Pre
		out = append(out, &layout.Node{Kind: layout.Text, Style: st, Text: label[:n]})
		w += b.width(label[:n], b.textStyle(part, 1))
		label = label[n:]
	}
	return out, w
}

// hasASCII reports whether s holds an ASCII character.
func hasASCII(s string) bool {
	for i := range len(s) {
		if s[i] < utf8.RuneSelf {
			return true
		}
	}
	return false
}

// isASCII reports whether s is all ASCII, which a bullet face writes.
func isASCII(s string) bool {
	for i := range len(s) {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// formatNumber returns the label of the number n in the DrawingML
// autonumber scheme format (ECMA-376 Part 1, 21.1.10.62
// ST_TextAutonumberScheme): the scheme's numeral system, then its
// punctuation. It reports false for a scheme it does not know, which
// takes arabicPeriod, and for a number whose form PowerPoint's print
// does not settle, which the scheme's rule writes on.
//
// The systems are the clause's:
//
//   - arabic, alphaLc and alphaUc (a to z, then aa, bb), romanLc and
//     romanUc;
//   - arabicDb: Arabic numbers in full-width digits, as Word's
//     decimalFullWidth (17.18.59);
//   - circleNumDb: the circled numbers ① to ⑳, Arabic numbers from 21
//     ([office.Autonumber]); circleNumWdBlack and circleNumWdWhite are
//     Wingdings' circled numbers ([wingdingsCircle]);
//   - ea1Chs, ea1Cht, ea1JpnKor and ea1JpnChs: Simplified Chinese,
//     Traditional Chinese and Japanese or Korean numbers, as PowerPoint
//     prints them ([office.Autonumber]);
//   - arabic1 and arabic2: the Arabic alphabet and abjad orders; hebrew2:
//     the Hebrew alphabet; thaiAlpha: the Thai alphabet; hindiAlpha and
//     hindiAlpha1: the Hindi vowels and consonants; each as PowerPoint
//     prints it ([office.Autonumber]);
//   - thaiNum and hindiNum: Thai and Devanagari digits.
//
// The punctuation: Period a full stop, ParenR a closing parenthesis,
// ParenBoth both, Plain none, Minus a hyphen-minus after the number, Db
// in DbPeriod and DbPlain full-width digits and a full-width full stop
// (U+FF0E).
//
// # Corpus evidence
//
//   - litho/pptx: bullets-autonumber prints in PowerPoint each scheme at
//     1 and 4: ① and ④ for circleNumDbPlain, １． ４． and １ ４ for
//     arabicDbPeriod and arabicDbPlain, 一. 四. for ea1ChsPeriod,
//     ea1ChtPeriod and ea1JpnKorPeriod, 一 四 for their Plain schemes,
//     一． 四． for ea1JpnChsDbPeriod; أ- ث- for arabic1Minus, أ- د- for
//     arabic2Minus, א- ד- for hebrew2Minus, ก. ง. ก) ง) (ก) (ง) for the
//     thaiAlpha schemes, ๑. ๔. for thaiNumPeriod, अ. ई. for
//     hindiAlphaPeriod, क. घ. for hindiAlpha1Period, १. ४. for
//     hindiNumPeriod.
//   - openxmlsdk/pptx: O14ISOStrict/PowerPoint/main_buautonum_type_ea1jpnkorperiod.pptx
//     prints 一. in PowerPoint.
func formatNumber(format string, n int) (string, bool) {
	var system autonumSystem
	rest := ""
	for _, sys := range autonumSystems {
		if after, ok := strings.CutPrefix(format, sys.prefix); ok {
			system, rest = sys, after
			break
		}
	}
	open, punct := "", "."
	known := system.prefix != ""
	switch rest {
	case "Period":
	case "ParenR":
		punct = ")"
	case "ParenBoth":
		open, punct = "(", ")"
	case "Plain":
		punct = ""
	case "Minus":
		punct = "-"
	case "DbPeriod":
		punct = "\uff0e"
	case "DbPlain":
		punct = ""
	default:
		known = false
	}
	if !known {
		return itoa(n) + ".", false
	}
	s, ok := system.write(n)
	if strings.HasPrefix(rest, "Db") && system.prefix == "arabic" {
		s, ok = office.Numeral(n, "decimalFullWidth")
	}
	if s == "" {
		s, ok = itoa(n), false
	}
	return open + s + punct, ok
}

// autonumSystem is the numeral system of the autonumber schemes whose
// names start with prefix: write returns n's numeral, false where the
// clause leaves it open.
type autonumSystem struct {
	prefix string
	write  func(n int) (string, bool)
}

// autonumSystems are the numeral systems of ST_TextAutonumberScheme
// (21.1.10.62), a longer prefix before the shorter one it starts with.
var autonumSystems = []autonumSystem{
	{"alphaLc", func(n int) (string, bool) { return letters(n, 'a'), true }},
	{"alphaUc", func(n int) (string, bool) { return letters(n, 'A'), true }},
	{"romanLc", func(n int) (string, bool) { return strings.ToLower(roman(n)), true }},
	{"romanUc", func(n int) (string, bool) { return roman(n), true }},
	{"arabic1", officeAutonumber("arabic1")},
	{"arabic2", officeAutonumber("arabic2")},
	{"arabic", func(n int) (string, bool) { return itoa(n), true }},
	{"circleNumDb", officeAutonumber("circleNumDb")},
	{"circleNumWdBlack", wingdingsNumber("circleNumWdBlack")},
	{"circleNumWdWhite", wingdingsNumber("circleNumWdWhite")},
	{"ea1Chs", officeAutonumber("ea1Chs")},
	{"ea1Cht", officeAutonumber("ea1Cht")},
	{"ea1JpnKor", officeAutonumber("ea1JpnKor")},
	{"ea1JpnChs", officeAutonumber("ea1JpnChs")},
	{"hebrew2", officeAutonumber("hebrew2")},
	{"thaiAlpha", officeAutonumber("thaiAlpha")},
	{"thaiNum", digitsNumber("thaiNumbers")},
	{"hindiAlpha1", officeAutonumber("hindiAlpha1")},
	{"hindiAlpha", officeAutonumber("hindiAlpha")},
	{"hindiNum", digitsNumber("hindiNumbers")},
}

// digitsNumber writes n in the decimal digits of Word's positional
// format.
func digitsNumber(format string) func(int) (string, bool) {
	return func(n int) (string, bool) {
		if n < 1 {
			return "", false
		}
		return office.Numeral(n, format)
	}
}

// officeAutonumber writes n in the numeral system of the schemes that
// start with system, as [office.Autonumber] holds it.
func officeAutonumber(system string) func(int) (string, bool) {
	return func(n int) (string, bool) { return office.Autonumber(n, system) }
}

// wingdingsNumber writes n in the Wingdings circled scheme that starts
// with system as the private-use code of its circle ([wingdingsCircle]).
func wingdingsNumber(system string) func(int) (string, bool) {
	return func(n int) (string, bool) {
		c, ok := wingdingsCircle(system, n)
		if !ok {
			return "", false
		}
		return string(c), true
	}
}

// wingdingsCircle returns the Wingdings code of the circled number n of
// the scheme format, circleNumWdBlackPlain or circleNumWdWhitePlain
// (21.1.10.62): Wingdings' white circled 1 to 10 at 0x81 to 0x8A and
// black at 0x8C to 0x95, in the private use area at U+F000, as
// PowerPoint writes them; past 10 the circles start again, 11 drawn as
// 1 and 20 as 10, as PowerPoint prints them, where the clause leaves the
// numbers open. False for n below 1 and for other schemes.
//
// # Corpus evidence
//
//   - litho/pptx: bullets-autonumber prints in PowerPoint circleNumWdBlackPlain
//     at 1 and 4 as Wingdings' black circled 1 and 4, U+F08C and U+F08F
//     in the text, circleNumWdWhitePlain as its white ones, U+F081 and
//     U+F084.
//   - probe, pptx: ea-numbering prints in PowerPoint both schemes at 11
//     to 20 as their circled 1 to 10, at 21 to 25 as 1 to 5, at 99, 100,
//     101, 1000 and 10000 as 9, 10, 1, 10 and 10.
func wingdingsCircle(format string, n int) (rune, bool) {
	if n < 1 {
		return 0, false
	}
	n = (n-1)%10 + 1
	switch {
	case strings.HasPrefix(format, "circleNumWdBlack"):
		return 0xF08B + rune(n), true
	case strings.HasPrefix(format, "circleNumWdWhite"):
		return 0xF080 + rune(n), true
	}
	return 0, false
}

// itoa writes n in decimal.
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	neg := n < 0
	if neg {
		n = -n
	}
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	if neg {
		b = append([]byte{'-'}, b...)
	}
	return string(b)
}

// letters writes n >= 1 as PowerPoint's alphabetic numbers do: a to z,
// then aa, bb and so on, the letter repeated.
func letters(n int, base byte) string {
	if n < 1 {
		return itoa(n)
	}
	n--
	return strings.Repeat(string(rune(base)+rune(n%26)), min(n/26+1, maxLetterRepeat))
}

// maxLetterRepeat caps the repeats of an alphabetic number's letter.
// Anti-DoS guard, not spec-mandated: maxNumber is 1,261 repeats of z.
const maxLetterRepeat = 1 << 11

// roman writes 1 <= n <= 3999 in Roman numerals, other numbers in
// decimal.
func roman(n int) string {
	if n < 1 || n > 3999 {
		return itoa(n)
	}
	vals := []int{1000, 900, 500, 400, 100, 90, 50, 40, 10, 9, 5, 4, 1}
	syms := []string{"M", "CM", "D", "CD", "C", "XC", "L", "XL", "X", "IX", "V", "IV", "I"}
	var b strings.Builder
	for i, v := range vals {
		for n >= v {
			b.WriteString(syms[i])
			n -= v
		}
	}
	return b.String()
}
