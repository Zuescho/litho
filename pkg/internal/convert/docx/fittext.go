package docx

import (
	"unicode/utf8"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
)

// fitRun is what a w:fitText (ECMA-376 Part 1, 17.3.2.14) makes of one of
// the runs it fits: a horizontal scale, or a spacing after each of its
// characters but the last of the fitted text.
type fitRun struct {
	// scale is the horizontal scale of a run of text squeezed into its
	// width, 0 for text spread over it.
	scale float64
	// spacing is the room added after each character of text spread over
	// its width, in points.
	spacing float64
	// last marks the fitted text's last run: its last character takes no
	// spacing.
	last bool
}

// maxFitRuns bounds the runs a document fits to a width. Anti-DoS guard,
// not spec-mandated: fitted text is a label of a few characters, a form
// holds a few hundred; past it the runs print at their own width.
const maxFitRuns = 1 << 16

// maxFitWidth bounds the width text is fitted to, in points: 22 inches,
// the widest page Word sets. Anti-DoS guard, not spec-mandated: a wider
// value would only spread a run off any page.
const maxFitWidth = 1584

// fitTexts records what w:fitText makes of the runs of the paragraph p
// (ECMA-376 Part 1, 17.3.2.14): the consecutive runs of one id are fitted
// to its width together, laid out at their natural width and then
// spread over it by a spacing shared out between their characters, the
// last character keeping none, or squeezed into it by a horizontal scale
// when they are wider. Each run takes its style as [document.run] makes
// it; the run's own spacing and scale give way to the fit, as Word
// recomputes them. A run of ruby text, a hidden run and a run stating
// w:fitText through a character style alone are left as they are, and so
// is one character fitted to a wider width.
//
// # Corpus evidence
//
//   - poi/docx integration/stress019.docx: Word spreads 所　在　地 and
//     団　体　名 (12 point, five characters, 60 points) over 84 points
//     6 points after each of the first four characters, 電話番号 12
//     points after each of the first three, and the ruby base 担当者氏名
//     6 points after each of the first four, the last character ending at
//     the width; it ignores the 3 points of spacing the first run states.
//   - litho/docx run-position-spacing: Word spreads Stretched (Calibri 11,
//     43.4 points) over 144 points, 12.52 points after each of the first
//     eight characters on average, and squeezes Squeezed into 1 inch (92.7
//     points) into 72 by a horizontal scale of 0.739 and 0.16 points
//     after each character.
//   - litho/docx intl-cjk-layout: Word squeezes 株式会社 (11 point, 44
//     points) into 36 by a scale of 0.773 and 0.5 points after each
//     character. Word's division of a squeeze between scale and spacing
//     is not derived; litho scales alone, to the same width.
func (d *document) fitTexts(rp resolvedPara, ps *css.Style, lineMult float64, p *ooxml.Element) {
	if !hasFitText(p, 0) {
		return
	}
	var group []*ooxml.Element
	var id, val string
	end := func() {
		if len(group) > 0 {
			d.fitGroup(rp, ps, lineMult, group, val)
		}
		group, id, val = group[:0], "", ""
	}
	var walk func(e *ooxml.Element, depth int)
	walk = func(e *ooxml.Element, depth int) {
		if depth > maxNesting {
			return
		}
		for _, c := range e.Kids() {
			switch {
			case c.Is(w, "r") && c.Child(w, "ruby") != nil:
				// The base is the fitted text; the ruby text over it is
				// spread as w:rubyAlign says.
				walk(c.Child(w, "ruby").Child(w, "rubyBase"), depth+1)
			case c.Is(w, "r"):
				ft := c.Child(w, "rPr").Child(w, "fitText")
				if ft == nil {
					end()
					continue
				}
				i, v := attrOr(ft, "id"), attrOr(ft, "val")
				if len(group) > 0 && (i != id || v != val) {
					end()
				}
				id, val = i, v
				group = append(group, c)
			case fitContainer(c):
				walk(c, depth+1)
			}
		}
	}
	walk(p, 0)
	end()
}

// fitContainer reports an element whose runs fitTexts looks into: those
// a paragraph's runs sit in.
func fitContainer(c *ooxml.Element) bool {
	return c.Is(w, "hyperlink") || c.Is(w, "fldSimple") || c.Is(w, "ins") || c.Is(w, "moveTo") || c.Is(w, "smartTag") || c.Is(w, "customXml") || c.Is(w, "dir") || c.Is(w, "bdo") || c.Is(w, "sdt") || c.Is(w, "sdtContent")
}

// hasFitText reports whether a run fitTexts reads under e states
// w:fitText.
func hasFitText(e *ooxml.Element, depth int) bool {
	if depth > maxNesting {
		return false
	}
	for _, c := range e.Kids() {
		switch {
		case c.Is(w, "r") && c.Child(w, "ruby") != nil:
			if hasFitText(c.Child(w, "ruby").Child(w, "rubyBase"), depth+1) {
				return true
			}
		case c.Is(w, "r"):
			if c.Child(w, "rPr").Child(w, "fitText") != nil {
				return true
			}
		case fitContainer(c):
			if hasFitText(c, depth+1) {
				return true
			}
		}
	}
	return false
}

// fitGroup records the fit of the runs group, fitted together to the
// width val, in twips.
func (d *document) fitGroup(rp resolvedPara, ps *css.Style, lineMult float64, group []*ooxml.Element, val string) {
	width, ok := ooxml.Twips(val)
	if !ok || width <= 0 || len(d.fits)+len(group) > maxFitRuns {
		return
	}
	width = min(width, maxFitWidth)
	natural, chars := 0.0, 0
	for _, r := range group {
		props := rp.run
		direct := d.parseRunProps(r.Child(w, "rPr"))
		if direct.style != "" {
			props = props.merge(new(d.styles.charStyle(direct.style)))
		}
		props = props.merge(direct)
		if boolOf(props.vanish) {
			return
		}
		rs := inlineOf(ps)
		d.applyRun(&rs, props, lineMult)
		for _, c := range r.Kids() {
			if c.Is(w, "t") {
				t := wordText(c)
				natural += d.textWidth(t, &rs)
				chars += utf8.RuneCountInString(t)
			}
		}
	}
	if natural <= 0 || chars == 0 {
		return
	}
	fit := fitRun{}
	switch {
	case natural > width:
		fit.scale = width / natural
	case chars > 1:
		fit.spacing = (width - natural) / float64(chars-1)
	default:
		return
	}
	if d.fits == nil {
		d.fits = map[*ooxml.Element]fitRun{}
	}
	for i, r := range group {
		f := fit
		f.last = i == len(group)-1
		d.fits[r] = f
	}
}

// applyFit sets the fit of a run on its style st (see [document.fitTexts]).
func applyFit(st *css.Style, fit fitRun) {
	st.LetterSpacing = css.Dimension{Kind: css.Normal}
	st.TextScale = 0
	if fit.scale > 0 {
		st.TextScale = fit.scale
		return
	}
	st.LetterSpacing = css.Pts(fit.spacing)
}
