package docx

import (
	"github.com/gotenberg/litho/pkg/internal/css"
)

// complexScript reports a character Word sets as complex script text, in
// the complex script font, size, bold and italic of its run: the Hebrew,
// Arabic, Syriac, Thaana, N'Ko, Samaritan and Mandaic blocks and their
// presentation forms, the Indic blocks from Devanagari to Sinhala, Thai,
// Lao, Tibetan, Myanmar and Khmer (ECMA-376 Part 1, 17.3.2.26 rFonts:
// the cs slot serves the complex script ranges).
func complexScript(r rune) bool {
	switch {
	case r < 0x0590:
		return false
	case r <= 0x08FF, r >= 0x0900 && r <= 0x0DFF, r >= 0x0E00 && r <= 0x0FFF,
		r >= 0x1000 && r <= 0x109F, r >= 0x1780 && r <= 0x17FF, r >= 0x19E0 && r <= 0x19FF,
		r >= 0xFB1D && r <= 0xFDFF, r >= 0xFE70 && r <= 0xFEFF:
		return true
	}
	return false
}

// joinsPrevious reports a character that takes the class of the one
// before it: a joiner or a direction mark between complex script letters.
func joinsPrevious(r rune) bool {
	return r >= 0x200C && r <= 0x200F
}

// complexSpans returns the boundaries of the complex script spans of s,
// as pairs of byte offsets, nil when s holds none.
func complexSpans(s string) [][2]int {
	var out [][2]int
	start, prev := -1, false
	for i, r := range s {
		cs := complexScript(r) || joinsPrevious(r) && prev
		switch {
		case cs && start < 0:
			start = i
		case !cs && start >= 0:
			out = append(out, [2]int{start, i})
			start = -1
		}
		prev = cs
	}
	if start >= 0 {
		out = append(out, [2]int{start, len(s)})
	}
	return out
}

// complexStyle returns the style of a run's complex script text, ps the
// paragraph's style: the run's properties with its complex script size,
// bold and italic (17.3.2.39 szCs, 17.3.2.2 bCs, 17.3.2.17 iCs), set in
// its complex script font first (17.3.2.26 rFonts cs), Word's choice for
// every character of a complex script range and for every character of a
// run marked cs or rtl (17.3.2.7, 17.3.2.30).
//
// # Corpus evidence
//
//   - litho/docx run-font-slots: Word prints Arabic of szCs 40 in a run
//     of sz 22 at 20 points, its Latin at 11; Latin text of a run marked
//     cs in the run's cs font, Courier New.
func (d *document) complexStyle(ps *css.Style, r runProps, lineMult float64) *css.Style {
	cr := r
	cr.size, cr.bold, cr.italic = r.sizeCs, r.boldCs, r.italicCs
	if r.fonts.cs != "" {
		cr.fonts.ascii, cr.fonts.hAnsi, cr.fonts.cs = r.fonts.cs, r.fonts.cs, r.fonts.ascii
	}
	rs := inlineOf(ps)
	d.applyRun(&rs, cr, lineMult)
	ltrRun(&rs, r)
	runBorder(&rs, r.border)
	return d.share(&rs)
}
