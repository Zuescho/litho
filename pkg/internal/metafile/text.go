package metafile

import (
	"fmt"
	"math"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/korean"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"

	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/symbolfont"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// maxTextChars caps the characters one text record draws. Anti-DoS
// guard, not spec-mandated: a GDI program writes a line of text a record,
// and a record of 8,192 characters is longer than any page holds.
const maxTextChars = 8192

// maxShapeSize bounds the size text is shaped at, in points; a larger
// text is shaped at it and scaled. Overflow guard, not spec-mandated: see
// text.Style.Size.
const maxShapeSize = 1000

// minShapeSize is the smallest size text is shaped at; a smaller text is
// shaped at it and scaled.
const minShapeSize = 1

// The text output options ([MS-EMF] 2.1.11).
const (
	etoOpaque     = 0x0002
	etoClipped    = 0x0004
	etoGlyphIndex = 0x0010
	etoPDY        = 0x2000
)

// symbolCharset is the character set of a symbol font ([MS-WMF] 2.1.1.5):
// its codes are drawn from the font's own symbol cmap.
const symbolCharset = 2

// textRun is a string a text record draws: its characters, the index of
// the first record unit (a UTF-16 unit or a byte) of each, and the
// advance of each unit from the record's spacing array, nil without one,
// in logical units.
type textRun struct {
	runes []rune
	unit  []int
	dx    []float64
}

// utf16Run returns the run of the UTF-16 string s with the spacing dx.
func utf16Run(s []uint16, dx []float64) textRun {
	t := textRun{dx: dx}
	for i := 0; i < len(s); {
		r := rune(s[i])
		n := 1
		if utf16.IsSurrogate(r) && i+1 < len(s) {
			if c := utf16.DecodeRune(r, rune(s[i+1])); c != utf8.RuneError {
				r, n = c, 2
			}
		}
		t.runes = append(t.runes, r)
		t.unit = append(t.unit, i)
		i += n
	}
	return t
}

// byteRun returns the run of the 8-bit string s in the character set of
// the font ([MS-WMF] 2.1.1.5), with the spacing dx, an entry a byte.
func byteRun(s []byte, charset uint8, dx []float64) textRun {
	t := textRun{dx: dx}
	if charset == symbolCharset {
		for i, b := range s {
			t.runes = append(t.runes, 0xF000+rune(b))
			t.unit = append(t.unit, i)
		}
		return t
	}
	enc := charsetEncoding(charset)
	if enc == nil {
		enc = charmap.Windows1252
	}
	dec := enc.NewDecoder()
	for i := 0; i < len(s); {
		n := 1
		if multiByte(charset) && s[i] >= 0x80 && i+1 < len(s) {
			n = 2
		}
		out, err := dec.Bytes(s[i : i+n])
		r := '�'
		if err == nil {
			if c, _ := utf8.DecodeRune(out); c != utf8.RuneError {
				r = c
			}
		}
		t.runes = append(t.runes, r)
		t.unit = append(t.unit, i)
		i += n
	}
	return t
}

// multiByte reports whether a character set codes characters in one or
// two bytes, a lead byte at 0x80 or above starting a pair.
func multiByte(charset uint8) bool {
	switch charset {
	case 128, 129, 130, 134, 136:
		return true
	}
	return false
}

// charsetEncoding returns the encoding of a character set ([MS-WMF]
// 2.1.1.5), nil for the default, Windows-1252.
func charsetEncoding(charset uint8) encoding.Encoding {
	switch charset {
	case 77:
		return charmap.Macintosh
	case 128:
		return japanese.ShiftJIS
	case 129, 130:
		return korean.EUCKR
	case 134:
		return simplifiedchinese.GBK
	case 136:
		return traditionalchinese.Big5
	case 161:
		return charmap.Windows1253
	case 162:
		return charmap.Windows1254
	case 163:
		return charmap.Windows1258
	case 177:
		return charmap.Windows1255
	case 178:
		return charmap.Windows1256
	case 186:
		return charmap.Windows1257
	case 204:
		return charmap.Windows1251
	case 222:
		return charmap.Windows874
	case 238:
		return charmap.Windows1250
	}
	return nil
}

// drawText draws the run t at the logical reference point ref under the
// text record's options and its logical rectangle rect ([MS-EMF] 2.2.5
// EmrText, [MS-WMF] 2.3.3.5 META_EXTTEXTOUT): the font's escapement and
// the transform turn it, the alignment flags place it, its spacing array
// spaces its characters, and the opaque background mode fills behind it.
func (p *player) drawText(ref pt, t textRun, opts uint32, rect *box) {
	p.flushStroke()
	d := p.dc
	if d.textAlign&taUpdateCP != 0 {
		ref = d.cur
	}
	if opts&etoOpaque != 0 && rect != nil {
		ops := p.boxPath(rect.norm())
		if len(ops) > 0 {
			p.paint(&typeset.Path{Ops: ops, Fill: &typeset.Fill{Color: d.bkColor}})
		}
	}
	if len(t.runes) == 0 {
		return
	}
	if opts&etoGlyphIndex != 0 {
		p.warn(warn.TextNotLaidOut, warn.Omitted, "text given as glyph indices is not drawn")
		return
	}
	if p.opts.Fonts == nil {
		p.warn(warn.TextNotLaidOut, warn.Omitted, "text is not drawn: no fonts are available")
		return
	}
	m := p.matrix()
	f := d.font
	e := f.escapement / 10 * math.Pi / 180
	sin, cos := detmath.Sincos(e)
	bl := pt{X: cos, Y: -sin}
	if det(m) < 0 {
		bl.Y = sin
	}
	up := pt{X: bl.Y, Y: -bl.X}
	dv := vec(m, bl)
	xs, ys := length(dv), length(vec(m, up))
	if !(xs > 0) || !(ys > 0) || math.IsInf(xs, 0) || math.IsInf(ys, 0) {
		return
	}
	dir := pt{X: dv.X / xs, Y: dv.Y / xs}

	var guess float64
	switch {
	case f.height < 0:
		guess = float64(-f.height * ys)
	case f.height > 0:
		guess = float64(f.height*ys) * 0.85
	default:
		guess = float64(12*25.4/72) * p.pxPerMM.Y
	}
	size := math.Min(maxShapeSize, math.Max(minShapeSize, guess))
	str := string(t.runes)
	families := []string{f.face}
	if f.face == "" {
		families = nil
	}
	if f.charset == symbolCharset || symbolfont.Recodes(f.face) {
		rule := symbolfont.RuleWord
		if p.opts.Fallback == text.FallbackLibreOffice {
			rule = symbolfont.RuleLibreOffice
		}
		if draw, fams, ok := symbolfont.Draw(str, f.face, rule, p.opts.Fonts.Covers); ok && utf8.RuneCountInString(draw) == len(t.runes) {
			str = draw
			if fams != nil {
				families = fams
			}
		}
	}
	weight := f.weight
	if weight <= 0 {
		weight = 400
	}
	st := text.Style{Families: families, Weight: min(weight, 1000), Italic: f.italic, Size: size, Fallback: p.opts.Fallback, Color: d.textColor}
	para, _, err := p.opts.Fonts.Shape(p.ctx, []text.ParagraphRun{{Text: str, Style: st}}, text.ParagraphOptions{})
	if err != nil {
		if p.ctx.Err() != nil {
			p.done = true
			return
		}
		p.warn(warn.TextNotLaidOut, warn.Omitted, fmt.Sprintf("text was left out: %v", err))
		return
	}
	// The paragraph is dropped once its line is read: its items' charge
	// goes back, the line's glyph runs keeping theirs.
	defer para.Release()
	line := para.Line(0, para.Len(), false)
	var asc, desc, ulPos, ulThick, soPos, soThick float64
	for i, sp := range line.Spans {
		asc, desc = max(asc, sp.Ascent), max(desc, sp.Descent)
		if i == 0 {
			ulPos, ulThick, soPos, soThick = sp.UnderlinePosition, sp.UnderlineThickness, sp.StrikeoutPosition, sp.StrikeoutThickness
		}
	}
	// k is the device units of a unit of the shaped text, up the glyphs.
	var k float64
	switch {
	case f.height > 0 && asc+desc > 0:
		// A positive height is the cell's, ascent plus descent ([MS-WMF]
		// 2.2.1.2).
		k = float64(f.height*ys) / (asc + desc)
	default:
		k = guess / size
	}
	if !(k > 0) || math.IsInf(k, 0) {
		return
	}
	kx := float64(k*xs) / ys
	extra := d.charExtra
	var xsOf func(int) float64
	width := line.Width
	if t.dx != nil || extra != 0 {
		pre := make([]float64, len(t.runes)+1)
		var acc float64
		for i := range t.runes {
			pre[i] = acc
			end := len(t.dx)
			if i+1 < len(t.unit) {
				end = t.unit[i+1]
			}
			if t.dx != nil {
				for u := t.unit[i]; u < end && u < len(t.dx); u++ {
					acc += t.dx[u]
				}
			} else {
				acc += extra
			}
		}
		pre[len(t.runes)] = acc
		toText := xs / kx
		if t.dx == nil {
			// Extra spacing adds to the shaped advances ([MS-WMF] 2.3.5.20
			// META_SETTEXTCHAREXTRA).
			xsOf = func(i int) float64 { return float64(pre[i] * toText) }
			width += float64(acc * toText)
		} else {
			xsOf = func(i int) float64 { return float64(pre[i] * toText) }
			width = float64(acc * toText)
		}
	}
	var dxOK bool
	if xsOf != nil {
		var b strings.Builder
		for _, sp := range line.Spans {
			if sp.Text != nil {
				for _, g := range sp.Text.Glyphs {
					b.WriteString(g.Text)
				}
			}
		}
		dxOK = b.String() == str
	}

	var x0 float64
	switch d.textAlign & taCenter {
	case taCenter:
		x0 = -width / 2
	case taRight:
		x0 = -width
	}
	var y0 float64
	switch d.textAlign & taBaseline {
	case taBaseline:
	case taBottom:
		y0 = -desc
	default:
		y0 = asc
	}

	var content []typeset.Fragment
	if d.bkMode == bkOpaque && opts&etoOpaque == 0 {
		content = append(content, &typeset.Path{Ops: rectOps(box{x0, y0 - asc, x0 + width, y0 + desc}), Fill: &typeset.Fill{Color: d.bkColor}})
	}
	ci := 0
	for _, sp := range line.Spans {
		if sp.Text == nil {
			continue
		}
		run := *sp.Text
		run.Glyphs = append([]typeset.Glyph(nil), sp.Text.Glyphs...)
		run.Origin = pt{X: x0 + run.Origin.X, Y: y0 + run.Origin.Y}
		if xsOf != nil && dxOK {
			var clusterAt, shapedAt float64
			for gi := range run.Glyphs {
				g := &run.Glyphs[gi]
				if g.Text != "" {
					shapedAt = g.X
					if t.dx == nil {
						clusterAt = g.X + xsOf(ci)
					} else {
						clusterAt = xsOf(ci) - sp.Text.Origin.X
					}
					ci += utf8.RuneCountInString(g.Text)
				}
				g.X = clusterAt + (g.X - shapedAt)
			}
		}
		content = append(content, &run)
	}
	if f.underline && ulThick > 0 {
		content = append(content, &typeset.Path{Ops: rectOps(box{x0, y0 + ulPos, x0 + width, y0 + ulPos + ulThick}), Fill: &typeset.Fill{Color: d.textColor}})
	}
	if f.strikeout && soThick > 0 {
		content = append(content, &typeset.Path{Ops: rectOps(box{x0, y0 - soPos, x0 + width, y0 - soPos + soThick}), Fill: &typeset.Fill{Color: d.textColor}})
	}
	if len(content) == 0 {
		return
	}
	at := apply(m, ref)
	g := typeset.Matrix{
		A: float64(kx * dir.X), B: float64(kx * dir.Y),
		C: -float64(k * dir.Y), D: float64(k * dir.X),
		E: at.X, F: at.Y,
	}
	if !finiteMatrix(g) {
		return
	}
	for _, c := range [4]pt{{X: x0, Y: y0 - asc}, {X: x0 + width, Y: y0 - asc}, {X: x0 + width, Y: y0 + desc}, {X: x0, Y: y0 + desc}} {
		p.extend(apply(g, c))
	}
	saved := d.clip
	if opts&etoClipped != 0 && rect != nil && m.B == 0 && m.C == 0 {
		a, b := apply(m, pt{X: rect.x0, Y: rect.y0}), apply(m, pt{X: rect.x1, Y: rect.y1})
		p.intersectClip([]box{{a.X, a.Y, b.X, b.Y}}, false)
	}
	if g.A == 1 && g.B == 0 && g.C == 0 && g.D == 1 {
		for _, c := range content {
			switch v := c.(type) {
			case *typeset.Text:
				v.Origin.X += at.X
				v.Origin.Y += at.Y
			case *typeset.Path:
				for i := range v.Ops {
					for j := range 3 {
						v.Ops[i].P[j].X += at.X
						v.Ops[i].P[j].Y += at.Y
					}
				}
			}
			p.emit(c)
		}
	} else {
		p.emit(&typeset.Group{Transform: g, Content: content})
	}
	d.clip = saved
	if d.textAlign&taUpdateCP != 0 {
		adv := float64(width*kx) / xs
		d.cur = pt{X: ref.X + float64(bl.X*adv), Y: ref.Y + float64(bl.Y*adv)}
	}
}
