package models

// ConvertReport is what a [github.com/gotenberg/litho/pkg/pdf.Conversion]
// reports beside the PDF. Concurrent reads of a value are safe; a write needs
// synchronization.
type ConvertReport struct {
	// Pages is the number of pages written.
	Pages int `json:"pages"`
	// Warnings lists what the conversion could not render as the source
	// meant it, in the order met: the first 1,024, then, past them, one
	// warning of code [WarningLimitReached] counting the warnings left
	// out.
	Warnings []ConvertWarning `json:"warnings"`
	// MissingFonts lists the font families the source sets printed text in
	// that no face of the family drew, each once, sorted by family name.
	// It is never nil: a conversion that drew every family it names
	// reports an empty list, which JSON writes as []. See [MissingFont]
	// for what counts and what does not.
	MissingFonts []MissingFont `json:"missingFonts"`
}

// MissingFont is a font family a source sets printed text in that no face
// of the family drew: the text kept its place in the document but drew in
// another family. Concurrent reads of a value are safe; a write needs
// synchronization.
//
// A family counts when the text set in it prints: body text, headers and
// footers, notes, tables, text boxes and shapes, charts, SmartArt, form
// field appearances, the text of a picture or a drawing the conversion
// lays out. Text the conversion lays out and then leaves off the page
// counts too: text hidden by CSS visibility, clipped by its box, or on a
// page [github.com/gotenberg/litho/pkg/pdf.WithPageRanges] leaves out. A
// face of the family draws it when the family is installed in
// the font directories of the conversion
// ([github.com/gotenberg/litho/pkg/pdf.WithConvertFontDirs], else the
// system's), embedded in the document, or loaded by an @font-face rule of
// an HTML or Markdown source.
//
// Not missing: a family the document declares and no printed text uses; a
// character a family that is present lacks, which another face draws (a
// [ConvertWarning] reports a character no face draws); a family the source
// embeds or loads itself. Where a metric-compatible family stands in, only
// the characters it draws count: those it lacks, which another face draws,
// are taken for characters the original lacks too, so Korean set in
// Calibri, drawn in a Korean face where Carlito stands in, reports nothing.
// A stand-in can cover less than its original, Liberation Sans has no
// Arabic where Arial has, and such text goes unreported. A CSS font-family list (HTML, Markdown, SVG)
// reports nothing while one family of the list is available, since its
// text draws in that family; otherwise it reports the first family of the
// list whose metric-compatible family draws its text, else its first
// family. Generic families (serif, sans-serif, monospace, system-ui and
// the others) are never reported, nor are families listed after one, nor
// the system keywords -apple-system and BlinkMacSystemFont, nor Latin
// Modern Math, the face a browser asks for in place of math. In an Office or
// OpenDocument source, a run is set in the one family it names for its
// script, the families a converter tries after it being its stand-ins; a
// text source is set in the first family
// [github.com/gotenberg/litho/pkg/pdf.WithFontFamilies] names. Text whose
// source names no family is set in its format's default, Calibri for a
// workbook and Liberation Serif for a text source among them, and reports
// that family as any other. A symbol font (Symbol, Wingdings and their kin)
// drawn through OpenSymbol is reported with OpenSymbol as its replacement.
//
// To make an entry go away, install the family, or name the directory
// that holds it with
// [github.com/gotenberg/litho/pkg/pdf.WithConvertFontDirs].
//
// A conversion reports at most 256 families, those whose names, compared
// without regard to case or spaces, sort first, and keeps at most the
// first 256 bytes of a name, cut on a character boundary.
type MissingFont struct {
	// Family is the family the source names, as it spells it.
	Family string `json:"family"`
	// Replacement is the family that drew most of the family's printed
	// characters; between two that drew as many, the one whose name sorts
	// first.
	Replacement string `json:"replacement"`
	// Compatible reports that Replacement is a metric-compatible family of
	// Family, one made to have its advance widths: Carlito for Calibri,
	// Caladea for Cambria, Liberation Sans or Arimo for Arial and
	// Helvetica, Liberation Serif or Tinos for Times New Roman, Liberation
	// Mono or Cousine for Courier New, Gelasio for Georgia, and the URW
	// clones of the PostScript base fonts. Text set in it takes the room
	// it took in Family, so lines and pages break where they did unless
	// kerning or ligatures differ; the letter shapes differ. False means
	// the replacement has widths of its own: text may run longer or
	// shorter, and lines, pages and fitted text break elsewhere.
	//
	// The pairs are fontconfig's metric aliases, matched by family name: a
	// release of the replacement drawn with other advance widths than the
	// one the pair was made for still reports true, and its text takes
	// other room. Caladea 1.002, of 2013, has Cambria's advance widths;
	// Caladea 1.001, of 2020, sets Cambria's text up to 5 % narrower.
	Compatible bool `json:"compatible"`
}

// ConvertWarning is one construct of the source a
// [github.com/gotenberg/litho/pkg/pdf.Conversion] did not render faithfully.
// Concurrent reads of a value are safe; a write needs synchronization.
type ConvertWarning struct {
	// Code names the kind of construct: one of the Warning constants (see
	// [ConvertWarningCode]).
	Code ConvertWarningCode `json:"code"`
	// Effect says what the construct cost the PDF: content left out or
	// content printed differently (see [ConvertWarningEffect]). It is
	// never "".
	Effect ConvertWarningEffect `json:"effect"`
	// Message explains the construct and what was done instead. It
	// quotes at most 256 bytes of a name the source or the options give,
	// and holds at most 4 KiB: a longer name or message is cut on a
	// character boundary and ends with "...".
	Message string `json:"message"`
	// Page is the 1-based page the construct lands on, 0 when it has none.
	Page int `json:"page"`
}
