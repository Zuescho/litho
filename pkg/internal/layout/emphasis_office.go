package layout

import "github.com/gotenberg/litho/pkg/internal/css"

// wordMark is the geometry of an emphasis mark as Word draws it over or
// under each character of a run of w:em (ECMA-376 Part 1, 17.3.2.12): a
// glyph of one face at the run's size, whatever the run's own face, its
// baseline a fixed height over or under the text's, its pen placed so
// that centre, in ems, lies over the middle of the character's advance;
// the line reaching reach ems over or under its baseline to hold it.
type wordMark struct {
	face string
	// over and lift give the height of the mark's baseline over the
	// text's: over ems of the run's size and lift points, negative under.
	over, lift float64
	centre     float64
	reach      float64
	under      bool
}

// rise returns the height of the mark's baseline over the text's at the
// font size size.
func (w *wordMark) rise(size float64) float64 {
	return float64(w.over*size) + w.lift
}

// The marks Word draws for the values of w:em, keyed by the mark the
// docx converter sets for each (css.Style TextEmphasisMark).
var (
	wordDot      = wordMark{face: "MS Mincho", over: 1, lift: 0.25, centre: 0.35, reach: 1.34}
	wordComma    = wordDot
	wordCircle   = wordMark{face: "Batang", over: 0.29, centre: 0.313, reach: 1.34}
	wordUnderDot = wordMark{face: "SimSun", over: -0.375, lift: -0.25, centre: 0.4, reach: 0.6, under: true}
)

// wordMarkOf returns the geometry Word draws the emphasis mark of style
// st with, under Word's rules, and nil for a mark set by CSS's rules.
//
// # Corpus evidence
//
//   - probe, docx: emphasis-marks, runs Hxg強 of Calibri, Times New Roman,
//     MS Mincho and SimSun at 8, 11, 20 and 32 points: Word draws dot as
//     a fullwidth full stop and comma as an ideographic comma of MS
//     Mincho at the run's size, their baselines 8.25, 11.25, 20.28 and
//     32.25 points over the text's (an em and a quarter point); circle
//     as a ring above (U+02DA) of Batang 2.25, 3.25, 5.75 and 9.25 over
//     it (0.29 em); underDot as a fullwidth full stop of SimSun 3.25,
//     4.25, 7.75 and 12.25 under it (0.375 em and a quarter point), in
//     every face of the run. Each mark's pen lies half of 0.35 em (dot,
//     comma: 0.33 to 0.37), 0.31 to 0.33 (circle, the ring's advance)
//     and 0.40 to 0.44 (underDot) left of the middle of its character's
//     advance, over H and x of every face and over 強; over g of Calibri
//     and MS Mincho it lies 0.13 em further right, where centring the
//     mark over the glyph's cluster puts it too (1.48 points against
//     Word's 1.50).
//   - probe, docx: emphasis-more, 強調、。「括弧」（）, . ! ? 12 ab under
//     dot, comma, circle and underDot in Calibri and MS Mincho 11: Word
//     sets 18 marks a line, one over each character but the spaces,
//     ideographic and ASCII punctuation included; in a tbRl section the
//     marks stand right of the column beside every character, the
//     sideways Latin letters and digits included.
//   - probe, docx: emphasis-marks: a line with marks over and under its
//     runs reaches 1.33 to 1.36 em over its baseline (Calibri 8, 11 and
//     20, Times New Roman 20, MS Mincho 11) and 0.59 to 0.62 em under it
//     (Calibri, MS Mincho; Times New Roman 0.63 to 0.66).
//   - libreoffice/docx ooxmlexport/em.docx, litho/docx run-effects and
//     intl-cjk-layout, Calibri and MS Mincho 11: the same faces, heights
//     and centres; a space of a marked run takes no mark.
func wordMarkOf(st *css.Style) *wordMark {
	if st.WordRules == 0 {
		return nil
	}
	switch st.TextEmphasisMark {
	case wordMarkDot:
		if st.TextEmphasisPosition == css.EmphasisUnder {
			return &wordUnderDot
		}
		return &wordDot
	case wordMarkComma:
		return &wordComma
	case wordMarkCircle:
		return &wordCircle
	}
	return nil
}

// The characters Word draws its emphasis marks with: dot and underDot,
// comma, circle.
const (
	wordMarkDot    = "．"
	wordMarkComma  = "、"
	wordMarkCircle = "˚"
)
