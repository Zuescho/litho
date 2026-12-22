// Package cff provides a lightweight parser for Compact Font Format (CFF) data.
// It extracts the charset (GID → glyph name mapping), the encoding, the
// units-per-em and the glyph advance widths that PDF text extraction and width
// validation need, cuts a name-keyed program down to the glyphs a document
// shows ([Subset]), empties unused glyphs in place ([SubsetInPlace]), and
// appends empty glyphs to a CID-keyed program ([AddEmptyCIDGlyphs]). The width,
// encoding and subset readers scan charstrings only for their width operand
// and the seac components of an accented glyph; [ParseFont] reads a program
// for rendering, and its Type 2 interpreter turns each glyph's charstring into
// an outline ([Font.Glyph]).
package cff
