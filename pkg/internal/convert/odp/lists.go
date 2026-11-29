package odp

import (
	"strings"

	"github.com/gotenberg/litho/pkg/internal/convert/slides"
	"github.com/gotenberg/litho/pkg/internal/intconv"
	"github.com/gotenberg/litho/pkg/internal/odf"
	"github.com/gotenberg/litho/pkg/internal/symbolfont"
)

// The list Impress lays out for a text:list that names no list style
// (measured on the pinned LibreOffice): each level indented 0.6 cm more
// than the last, its label 0.6 cm wide, a bullet of OpenSymbol at 45% of
// the text's size.
const (
	defaultListStep  = 0.6 * 72 / 2.54
	defaultListLabel = 0.6 * 72 / 2.54
	// defaultBulletScale is the size of a bullet or number whose level
	// sets none, as a fraction of the text's: Impress draws it at 45%.
	defaultBulletScale = 0.45
)

// listLevel returns the level lv of ls, nil when ls leaves it out or is
// nil.
func listLevel(ls *odf.ListStyle, lv int) *odf.ListLevel {
	if ls == nil || lv < 0 {
		return nil
	}
	return ls.Levels[min(lv, odf.MaxListLevels-1)]
}

// listIndents returns a list paragraph's left margin and first-line
// offset from its level of ls (ODF 1.3, Part 3, 17.20
// style:list-level-properties): the text at text:space-before plus
// text:min-label-width, the label at text:space-before. Impress lays a
// level in the label-alignment mode (text:list-level-position-and-space-
// mode) out with no indent at all, the label then the text from the
// paragraph's edge (measured on the pinned LibreOffice). A list of no
// style takes Impress's default list.
func (r *reader) listIndents(ls *odf.ListStyle, lv int) (float64, float64) {
	l := listLevel(ls, lv)
	if l == nil {
		return float64(float64(lv)*defaultListStep) + defaultListLabel, -defaultListLabel
	}
	if l.Props.Get("text:list-level-position-and-space-mode") == "label-alignment" {
		return 0, 0
	}
	sb, _ := odf.Length(l.Props.Get("text:space-before"))
	mlw, _ := odf.Length(l.Props.Get("text:min-label-width"))
	sb, mlw = max(sb, 0), max(mlw, 0)
	return sb + mlw, -mlw
}

// itemIndents returns the left margin, first-line offset and label width
// of a list item's paragraph at level lv of ls whose own style sets the
// left margin ml and the first-line offset ind: Impress adds the level's
// text:space-before and text:min-label-width to the paragraph's margin,
// sets the first line ind from there and the label in the min-label-width
// before it (ImpEditEngine::GetSpaceBeforeAndMinLabelWidth). A level in
// the label-alignment mode keeps no indent at all, as [reader.listIndents]
// says.
//
// # Corpus evidence
//
//   - libreoffice/odp: sd/tdf169524.odp prints the labels of its second
//     outline level 1.2 cm into its frame and their text 2.2 cm in, the
//     level style's 1.6 cm margin and -1 cm offset plus the list's 0.6 cm
//     space before and 1 cm label width.
//   - probe, odp: outline-levels.odp prints the same level's wrapped lines
//     3.2 cm in and a third level, 2.6 cm and -0.6 cm under 2 cm and
//     0.6 cm, labelled at 4 cm with its wrapped lines at 5.2 cm; a list
//     of 0.3 cm and 0.8 cm under a paragraph of 1 cm and -0.5 cm labels
//     at 0.8 cm and wraps at 2.1 cm.
func (r *reader) itemIndents(ls *odf.ListStyle, lv int, ml, ind float64) (float64, float64, float64) {
	text, first := r.listIndents(ls, lv)
	if text == 0 && first == 0 {
		return 0, 0, 0
	}
	return float64(ml + text), ind, -first
}

// bullet returns the label of a paragraph opening a list item at level
// lv of ls (ODF 1.3, Part 3, 16.33 text:list-level-style-bullet, 16.32
// text:list-level-style-number, 16.34 text:list-level-style-image): nil
// for a level that shows none. A number's StartAt restarts the count
// where the file states a start (the contract's 0 continues it);
// listStart marks the first item of a list that does not continue
// another.
func (r *reader) bullet(ls *odf.ListStyle, lv int, item *odf.Element, listStart bool) *slides.Bullet {
	l := listLevel(ls, lv)
	if l == nil {
		// Impress's default outline bullet, StarBats' U+F095, which
		// draws as OpenSymbol's bullet.
		return &slides.Bullet{Kind: slides.BulletChar, Char: "\uf095", Families: []string{"StarBats"}, Scale: defaultBulletScale}
	}
	b := &slides.Bullet{Scale: defaultBulletScale}
	if v := l.Text.Get("fo:font-size"); v != "" {
		if f, ok := odf.Percent(v); ok && f > 0 {
			b.Scale = f
		} else if p, ok := odf.Length(v); ok && p > 0 {
			b.Points = p
		}
	} else if f, ok := odf.Percent(l.El.A(odf.NSText, "bullet-relative-size")); ok && f > 0 {
		b.Scale = f
	}
	if c, ok := odf.ParseColor(l.Text.Get("fo:color")); ok && l.Text.Get("style:use-window-font-color") != "true" {
		b.Color = cssColor(c)
	}
	switch l.Kind {
	case "bullet":
		ch := l.El.A(odf.NSText, "bullet-char")
		if ch == "" {
			return nil
		}
		fam := r.fontFamily(l.Text.Get("style:font-name"), l.Text.Get("fo:font-family"))
		ch, fam = symbolChar(ch, fam)
		b.Kind, b.Char = slides.BulletChar, ch
		if fam != "" {
			b.Families = []string{fam}
		}
	case "number", "outline":
		f := l.El.A(odf.NSStyle, "num-format")
		if f == "" {
			return nil
		}
		b.Kind = slides.BulletNumber
		b.Format = numberScheme(f, l.El.A(odf.NSStyle, "num-prefix"), l.El.A(odf.NSStyle, "num-suffix"))
		// An item's text:start-value restarts the count (19.868); the
		// level's restarts it where a list starts, when it is not 1, the
		// count every run of numbered paragraphs starts at.
		if n, err := intconv.Atoi(l.El.A(odf.NSText, "start-value")); err == nil && n > 1 && listStart {
			b.StartAt = min(n, intconv.MaxCountStart)
		}
		if n, err := intconv.Atoi(item.A(odf.NSText, "start-value")); err == nil && n >= 1 {
			b.StartAt = min(n, intconv.MaxCountStart)
		}
	case "image":
		pic := r.picture(l.El)
		if pic == nil {
			return nil
		}
		b.Kind, b.Picture = slides.BulletPicture, pic
		if h, ok := odf.Length(l.Props.Get("fo:height")); ok && h > 0 {
			b.Points, b.Scale = h, 0
		}
	default:
		return nil
	}
	return b
}

// numberScheme maps an ODF number format (ODF 1.3, Part 3, 19.504
// style:num-format, with style:num-prefix and style:num-suffix) onto the
// DrawingML autonumber scheme of the same digits and punctuation
// (ECMA-376 Part 1, 20.1.10.62 ST_TextAutonumberScheme): "1" with "." is
// arabicPeriod, "a" with ")" alphaLcParenR, "(" and ")" a ParenBoth
// scheme, none a Plain one (romanUcPlain, which DrawingML lacks for any
// digits but Arabic, and the builder prints bare). A punctuation the
// schemes lack takes the period; a digit set they lack, the Arabic
// digits.
func numberScheme(format, prefix, suffix string) string {
	base := "arabic"
	switch format {
	case "a":
		base = "alphaLc"
	case "A":
		base = "alphaUc"
	case "i":
		base = "romanLc"
	case "I":
		base = "romanUc"
	}
	switch {
	case strings.HasSuffix(prefix, "(") && strings.HasPrefix(suffix, ")"):
		return base + "ParenBoth"
	case strings.HasPrefix(suffix, ")"):
		return base + "ParenR"
	case suffix == "" && prefix == "":
		// A number of no punctuation prints bare: "I", "a", "1".
		return base + "Plain"
	}
	return base + "Period"
}

// symbolChar returns the character and family a bullet of a list style
// in the font family draws as: a StarBats character mapped onto
// OpenSymbol, as LibreOffice converts the StarOffice symbol fonts of a
// document's list styles on import (unotools' font conversion tables),
// the text then holding the mapped character; any other character as it
// is, for the builder to recode.
//
// # Corpus evidence
//
//   - gotenberg/odp: pitch.odp's level of StarBats U+F095 prints "•" in its text,
//     where pitch.fodp's default outline bullet, Impress's own StarBats
//     U+F095, prints U+F095.
func symbolChar(ch, family string) (string, string) {
	rs := []rune(ch)
	if strings.ToLower(strings.ReplaceAll(family, " ", "")) != "starbats" || len(rs) != 1 {
		return ch, family
	}
	if m, ok := symbolfont.Lookup("StarBats", rs[0]); ok {
		return string(m), "OpenSymbol"
	}
	return ch, family
}
