package docx

import "github.com/gotenberg/litho/pkg/internal/css"

// complexStyle returns the style of the text of a run marked cs or rtl
// (17.3.2.7, 17.3.2.30), ps the paragraph's style: the run's properties
// with its complex script size, bold and italic (17.3.2.39 szCs, 17.3.2.2
// bCs, 17.3.2.17 iCs), set in its complex script font first (17.3.2.26
// rFonts cs). A run marked neither keeps its sz, b and i whatever its
// characters, as Word prints it.
//
// # Corpus evidence
//
//   - litho/docx run-font-slots: Word prints the Arabic of an rtl run of
//     szCs 40 and sz 22 at 20 points, the Latin before it at 11; Latin
//     text of a run marked cs in the run's cs font, Courier New.
//   - probe, docx: in a paragraph style of sz 40 without szCs, Word
//     prints the Arabic of an rtl run at the defaults' szCs of 11 points
//     and the Hebrew of a run without rtl at 20; the Arabic of an rtl run
//     of b without bCs is not bold.
func (d *document) complexStyle(ps *css.Style, r runProps, lineMult float64) *css.Style {
	cr := r
	cr.size, cr.bold, cr.italic = r.sizeCs, r.boldCs, r.italicCs
	if r.fonts.cs != "" {
		cr.fonts.ascii, cr.fonts.hAnsi, cr.fonts.cs = r.fonts.cs, r.fonts.cs, r.fonts.ascii
	}
	rs := inlineOf(ps)
	d.applyRun(&rs, cr, lineMult)
	runDirection(&rs, r)
	runBorder(&rs, r.border)
	return d.share(&rs)
}
