// Package odt converts an OpenDocument text document, an ODT package or
// a flat .fodt document (ODF 1.3, Part 3 for the document, Part 2 for
// the package), to the typeset model as LibreOffice prints it: it
// reads the package through the odf package, resolves the automatic and
// common styles, the page layouts and master pages, builds a layout.Node
// tree in the vocabulary of css.Style, and lays it out with
// layout.Layout.
//
// # What is drawn
//
//   - Text: paragraphs and headings with their outline levels, spans, the
//     white space rules of 6.1.2, spaces, tabs, line breaks, links and
//     bookmarks; the text properties (fonts through the font-face
//     declarations, the asian and complex fonts as fallback families,
//     size, weight, slant, colour, background, underline, line-through
//     and overline, super and subscript with Writer's automatic
//     escapement, case, small capitals, letter spacing, horizontal scale,
//     shadow, language, hidden text).
//   - Paragraphs: margins and indents (the space between paragraphs is
//     their margins added, as Writer sets it, with contextual spacing),
//     alignment, line spacing, keep-with-next, widows and orphans,
//     breaks, backgrounds, borders joined between paragraphs, padding,
//     shadows, tab stops and the default tab distance, right-to-left
//     writing.
//   - Lists: numbered, bullet and image levels in both position modes,
//     prefixes, suffixes, the levels a label shows, start values,
//     restarts and continued lists; outline numbering of headings.
//   - Pages: page layouts and master pages with their size, orientation,
//     margins, background, border, columns and number format; headers
//     and footers, left and first ones included, with page numbers and
//     counts; master page chains and restarts; sections with columns and
//     backgrounds.
//   - Tables: column widths, header rows repeated on each page, row
//     heights, spans, borders in the collapsing or separating model,
//     padding, backgrounds and vertical alignment, nested tables.
//   - Frames: pictures (PNG, JPEG, GIF, BMP, TIFF, SVG) as characters,
//     floating beside the text or standing above it, cropped and mirrored;
//     text boxes; the replacement pictures of objects; rectangles,
//     ellipses, lines, polygons and paths, and the custom shapes whose
//     geometry the shape engine knows, with the text they hold.
//   - Form controls as LibreOffice prints them, or as interactive form
//     fields when office.Options.FormFields asks.
//   - Notes: footnotes at the bottom of their page under the page
//     layout's separator, endnotes on a page after the text, each
//     citation and its note's number linked both ways.
//   - Fields show the text the document saved, page numbers, counts and
//     chapters in headers and footers excepted, and the date and time fields that
//     are not fixed, which show office.Options.PrintDate when it is set;
//     tables of contents are rebuilt
//     from the headings and the pages they land on, as Writer updates
//     them before printing.
//   - The outline from the headings, the structure roles, and the
//     document information of meta.xml.
//   - Tracked changes (5.5) in the view office.Options.TrackedChanges
//     asks for: the accepted text, the rejected text, or both marked as
//     LibreOffice marks them: each insertion underlined and each deletion
//     struck through in its author's colour, a deletion and an insertion
//     LibreOffice pairs as moved text doubly so in green, a formatting
//     change bold, an inserted or deleted tracked row shaded, and a
//     change bar beside each changed line; formatting changes keep their
//     new formatting.
//   - Encrypted packages (ODF 1.3, Part 2, 3.4), opened with the options'
//     password: Blowfish, AES-CBC and AES-GCM entries, and LibreOffice's
//     whole-package encryption. A missing or wrong password fails with
//     office.ErrEncrypted.
//
// # Single page
//
// office.Options.SinglePage lays the document out on one page as tall as
// its content, at most office.Options.FittedPageLimit, past the 14,400
// points of ISO 32000-1, Annex C.2 when the content is taller, the content
// past it left out
// with a warning: the first page's width, side and top margins, and the
// bottom margin of the master page a page after the first of the last
// master page use shows. No break ends the page; the columns of every
// page layout and section balance; a master page of another width lays
// its content out in the first page's, with a warning. The header of the
// first page draws once at the top and the footer of that last master
// page once at the bottom, both numbered as the first page and counting
// one page. Footnotes follow the body; a frame centred in the page or at
// its bottom moves to the single page's, and a frame anchored to a
// numbered page sits on the single page.
//
// # What is not
//
// WMF, EMF and SVM pictures, the tables of drawing shapes, other custom
// shape geometries and comments are not drawn, each with a warning where
// the document holds one. A drop cap in vertical text keeps its
// letters in line, with a warning. Line numbers are drawn left or
// right of the body's lines; the lines of text frames are not counted, nor
// a separator printed between numbers. Ruby
// annotations are drawn above or below their base, centred or from its
// start; their other alignments center. The marked view draws no mark in a
// header or a footer, and no change bar beside the lines of a frame.
package odt
