// Package docx converts a WordprocessingML document, a DOCX file (ECMA-376
// Part 1, 17; Part 2 for the package), to the typeset model: it reads
// the package, resolves the styles, numbering and sections, builds a
// layout.Node tree in the vocabulary of css.Style, and lays it out with
// layout.Layout. LibreOffice is the reference wherever the specification
// leaves room or LibreOffice departs from it; see [Convert].
//
// # Text and styles
//
// Properties resolve as Word layers them (17.7.2): document defaults,
// table style conditional formatting, the paragraph style's basedOn
// chain, the numbering level, direct formatting; a run adds its character
// style's chain and its own properties. Fonts list the ASCII, high ANSI,
// East Asian and complex script typefaces in that order, theme fonts
// resolved, then the fallback face fontconfig gives the family's class
// (from the font table's family or PANOSE classification). A family the
// font table embeds (17.8.1, obfuscated or not) draws with its embedded
// faces ahead of any installed one. Bold, italic,
// underline styles, strike and double strike, colour (theme colours with
// their tint and shade), size, highlight and shading, caps and small caps,
// hidden text, letter spacing, horizontal scale, raised and lowered text,
// superscript and subscript (58% of the size, as LibreOffice draws them),
// language, horizontal-in-vertical runs (eastAsianLayout vert) set upright
// as one character, and shadow, emboss and imprint as a grey text shadow
// are read; outline text draws as plain text. A run is kerned only at or
// above the size its kern property sets, as LibreOffice kerns.
//
// Paragraphs read their alignment, indents with first-line and hanging
// indents, spacing (the space between two paragraphs is the larger of
// the space after one and before the next, as LibreOffice lays DOCX
// documents out, and contextual spacing drops it between paragraphs of
// one style), line spacing (proportional and exact spacing placed as
// Writer places them, at-least spacing), keep with next, keep lines
// together, widow control, page break before, borders with the between
// border of a group, drawn whole on every page as Writer draws them,
// shading, tab stops with
// the default interval, outline levels and right-to-left direction. A
// frame or a drop cap floats. Spaces are preserved, as Word lays them out.
//
// # Lists
//
// Numbering reads abstract numberings, instances with level overrides
// and start overrides, numbering style links, the common number formats,
// level text placeholders, legal numbering and level restarts, the
// Chinese, Japanese and Korean counting, legal, digital and cyclic
// formats as LibreOffice writes them; the counters of an abstract
// numbering continue across its instances. A label followed by a tab
// over a hanging indent is a marker box as wide as the indent, aligned by
// the level's justification, a wider label pushing the text to the next
// tab stop; any other label opens its paragraph. Symbol and Wingdings
// bullets map to Unicode.
//
// # Sections and pages
//
// A document that states no default run properties prints in Calibri 12,
// as Word prints it. The lines of a section with a document grid of lines are
// counted in pitches of the grid, the glyphs centred, as Word lays them out.
//
// Each section is a named page with its size, orientation, margins,
// gutter (at the left, the top or the right, on the inside of mirrored
// margins), columns of equal or unequal widths, page borders and break
// type (a continuous break keeps the page, and its margins, when the page
// size does not change). Headers and footers of the default, first and
// even kinds, inherited across sections, draw in the margins, which grow
// to hold a taller header or footer; a first or even one no section
// defines is empty, as Word and LibreOffice show it. PAGE and NUMPAGES are computed
// per page in the section's number format; STYLEREF in a header or footer
// shows the paragraph of its style each page holds, a page whose header
// grows with it laid out again; DATE, TIME and PRINTDATE show office.Options.PrintDate when it is
// set and the field is not locked; SECTIONPAGES in a header or footer
// counts the pages of its section; every other field shows the result
// Word last computed.
// A section's line numbering (lnNumType) prints the numbers of the body's
// lines left of the text, the lines of tables, text boxes, notes and
// paragraphs that suppress them left out.
// The empty paragraph that only carries a section break is not laid out.
// The document's background colour, or its gradient, paints every page,
// as Word prints it.
//
// office.Options.SinglePage lays the document out on one page as tall as
// its content, at most office.Options.FittedPageLimit, past the 14,400
// points of ISO 32000-1, Annex C.2 when the content is taller, the content
// past it left out
// with a warning: the first section's width, side and top margins, the
// last section's bottom margin. No break ends the page; the columns of
// every section balance; a section of another width lays its content out
// in the first section's, with a warning. The header of the first page
// draws once at the top and the footer of the last section, as a page
// after its first shows it, once at the bottom, both numbered as the
// first page and counting one page. Footnotes follow the body; a drawing
// positioned from the page's middle or bottom moves to the single page's.
//
// # Tables
//
// Tables are laid out with the fixed algorithm over their grid, borders
// collapsed, with the table width, alignment and indent (measured to the
// first cell's text before Word 2013's compatibility mode, as LibreOffice
// places it; a row's alignment aligns a table that sets none), the
// borders, shading and cell margins of the table, its
// style's conditional formatting under its look, and of each cell, column
// spans, vertical merges, row heights, rows that do not split, header
// rows repeated across pages, vertical alignment and nested tables. A
// floating table floats on its side; a centred one is centred on its own
// line.
//
// # Drawings
//
// Inline pictures are replaced boxes at their extent, cropped and
// transformed; anchored ones float, stand on their own line or are
// positioned by their wrapping, from their page when their vertical
// position is relative to the page or its margins, else from their
// paragraph. Text boxes, preset rectangles, rounded rectangles, ellipses
// and lines, and groups are drawn, in DrawingML and in VML: VML groups
// with their coordinate spaces, text boxes, pictures, and shapes with
// their fill, opacity and stroke. Charts, Office 2016 charts included,
// draw from their chart parts. PNG, JPEG, GIF, BMP, TIFF, ICO (its
// largest image) and SVG pictures decode; JPEG 2000 pictures are left out
// with a warning; EMF, WMF, SmartArt and embedded objects without a fallback
// picture are left out with a warning.
//
// # Notes, links and revisions
//
// Footnotes go to the footnote area of their page, under the separator
// LibreOffice draws, endnotes after the text; a note's call and its
// number link to each other. Hyperlinks to a URI or a bookmark,
// HYPERLINK fields and bookmarks become links and anchors. Tracked
// changes print in the view office.Options.TrackedChanges asks for: the
// accepted text, as Word prints a document, the rejected text, or both
// marked as LibreOffice marks them: each insertion underlined and each
// deletion struck through in its author's colour, moved text doubly so in
// green, the runs of a property change bold, an inserted or deleted row
// shaded, and a change bar beside each changed line; a paragraph whose
// mark the view deletes, or whose mark is hidden, joins the next one, and
// property changes print their new properties. Comments are left out;
// equations draw as their text with a warning.
//
// # Document
//
// The outline comes from the paragraphs' outline levels; the structure
// tree tags paragraphs, headings, lists, tables, figures, links and
// notes; the core properties give the title, author, subject, keywords
// and language.
//
// # Encryption
//
// A password-protected document, a compound file holding the encrypted
// package (MS-OFFCRYPTO, 2.3.4.4), opens with the options' Password, with
// the Agile and Standard schemes offcrypto reads.
//
// # Not supported
//
// Vertical text outside table cells and text boxes, section vertical
// alignment, SmartArt, VML shapes of custom geometry, form fields beyond
// their text, and the binary .doc format.
package docx
