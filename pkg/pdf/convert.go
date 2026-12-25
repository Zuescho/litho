package pdf

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync/atomic"

	"github.com/gotenberg/litho/pkg/internal/convert/csv"
	"github.com/gotenberg/litho/pkg/internal/convert/docx"
	htmlconv "github.com/gotenberg/litho/pkg/internal/convert/html"
	"github.com/gotenberg/litho/pkg/internal/convert/markdown"
	"github.com/gotenberg/litho/pkg/internal/convert/odp"
	"github.com/gotenberg/litho/pkg/internal/convert/ods"
	"github.com/gotenberg/litho/pkg/internal/convert/odt"
	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/convert/picture"
	"github.com/gotenberg/litho/pkg/internal/convert/plaintext"
	"github.com/gotenberg/litho/pkg/internal/convert/pptx"
	"github.com/gotenberg/litho/pkg/internal/convert/xlsx"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
	"github.com/gotenberg/litho/pkg/models"
)

// convertKind is the format of the source a [Conversion] reads.
type convertKind int

const (
	kindText convertKind = iota
	kindHTML
	kindMarkdown
	kindDOCX
	kindODT
	kindXLSX
	kindODS
	kindCSV
	kindPPTX
	kindODP
	kindImage
)

// name names the kind in an error.
func (k convertKind) name() string {
	switch k {
	case kindText:
		return "text"
	case kindHTML:
		return "HTML"
	case kindMarkdown:
		return "Markdown"
	case kindDOCX:
		return "DOCX"
	case kindODT:
		return "ODT"
	case kindXLSX:
		return "XLSX"
	case kindODS:
		return "ODS"
	case kindCSV:
		return "CSV"
	case kindPPTX:
		return "PPTX"
	case kindODP:
		return "ODP"
	case kindImage:
		return "image"
	}
	return "source"
}

// Conversion is one source document and how it is laid out as a PDF. A
// constructor makes it, one per format the conversion reads: [FromText],
// [FromHTML], [FromMarkdown], [FromDOCX], [FromODT], [FromXLSX], [FromODS],
// [FromCSV], [FromPPTX], [FromODP] and [FromImage]. Each takes the options
// of its format alone, so an option a format has no use for does not
// compile.
//
// [Conversion.WriteTo] runs it alone. [Pipeline.Convert] opens a pipeline on
// its output, so that later stages edit, remediate, encrypt or sign what it
// wrote, and [Pipeline.MergePipelines] runs several at once and merges their
// outputs.
//
// # Paper and orientation
//
// The page size follows one rule in every format:
//
//  1. [WithPaper] sets every page, its size and its orientation, replacing
//     what the source names; with [models.OrientationPerPage] each page
//     keeps its orientation, and the paper turns to it.
//  2. Without it, the source's own size applies: an @page size, each
//     section of a DOCX or ODT source, each sheet's page setup, the slide
//     size of a presentation, an image's size. An XLSX sheet that names a
//     paper other than Letter, Tabloid, Legal, Statement, Executive, A3,
//     A4, A5, B4 (JIS) or B5 (JIS), an envelope or a postcard, prints on
//     the paper of a sheet that names none, as Excel prints it.
//  3. A source that names none takes [WithDefaultPaper], else [models.PaperA4].
//
// [WithOrientation] then turns the pages that are not turned as it asks.
//
// The margins come last: [WithMargins] and its one-sided forms replace, side
// by side, those of every page of a text document and of every sheet, and
// [WithFitToPages] fits a sheet to the room they leave.
//
// # Output
//
// The file is tagged PDF (ISO 32000-1, 14.8) of the version
// [WithConvertVersion] names, 1.7 by default. Its fonts are embedded, each
// subset to the glyphs drawn; a font program that cannot be subset is
// embedded whole, which [WithConvertLogger] reports. It claims no
// conformance: remediate it in a
// later pipeline stage to conform to a PDF/A or PDF/UA profile. A source
// with no content, an empty text, HTML or Markdown file, writes one blank
// page.
//
// The file packs its objects into object streams, as [WithObjectStreams]
// does, but at [WithConvertVersion] "1.4", which defines none (ISO 32000-1,
// 7.5.7). A later stage that rewrites the file keeps them where its output
// can hold them.
//
// A document that needs more than 1,000,000 structure elements, such as a
// CSV file of 950,000 fields, is written without tags. So is a spreadsheet
// that [models.Limits.MaxConvertMemoryBytes] holds only without its
// structure elements, such as an XLSX workbook of 850,000 cells under the
// default budget. The pages, links and bookmarks are the same, and the first
// of [models.ConvertReport.Warnings] is a [models.WarningLimitReached] that
// says which of the two it was. A remediation to a profile that requires
// tags infers them from the pages, as it does for any untagged file: it
// knows nothing of the source's own structure. Under [WithStrictLimits] the
// conversion fails instead.
//
// Identical source bytes, options and font files write identical bytes, on
// every machine and architecture (amd64, arm64, 386, arm), whatever its
// clock, time zone, locale and the conversions running beside it: a
// conversion never reads the clock, and a field of the current date shows
// the date of [WithDate], else what its file stores. Three things outside the source change the output: the font files and the order of
// their directories ([WithConvertFontDirs]); without that option, the fonts
// installed on the host; and the resources an HTML or Markdown source
// reads, which [WithResources] and [WithHTTPClient] deliver.
//
// # The application each format follows
//
// A conversion prints a document as the application its format belongs to
// prints it, and where the two differ, that application wins over any
// other:
//
//   - HTML and Markdown: Chromium's print of the page.
//   - DOCX, XLSX and PPTX: Microsoft Office, as Office for the web prints
//     the document.
//   - ODT, ODS, ODP and CSV: LibreOffice's PDF export.
//   - Plain text: a word processor that opens the file, in Liberation Mono
//     at 10 points (see [FromText]).
//
// What a conversion cannot print as that application does, it reports in
// [models.ConvertReport.Warnings]. Text set in a font other than the one the
// document names takes other room on the page, so lines and pages break
// elsewhere (see Fonts below).
//
// # Fonts
//
// A conversion draws its text in the fonts of [WithConvertFontDirs], else
// of the operating system's font directories, and in the fonts the source
// carries: the @font-face rules of an HTML or Markdown source, the fonts a
// DOCX, PPTX or ODT file embeds. A directory that does not exist holds no
// font and is no error; a conversion that finds no usable font at all
// fails with [ErrConvertNoFonts].
//
// A family the source names that no face draws is replaced: by its
// metric-compatible family where one is installed (Carlito for Calibri,
// Caladea for Cambria, Liberation Sans for Arial, Liberation Serif for
// Times New Roman, Liberation Mono for Courier New and the others
// [models.MissingFont.Compatible] lists), which keeps its line breaks,
// else by another family, which does not. Caladea 1.002, of 2013, has
// Cambria's advance widths, and Caladea 1.001, of 2020, narrower ones.
// Each such family is listed once in [models.ConvertReport.MissingFonts]
// with the family that drew its text. A character no installed face
// covers, in the text or in a formula, prints as the missing-glyph box and
// is reported as [models.WarningMissingGlyph]: Chinese, Japanese and Korean
// text needs a CJK family such as Noto Sans CJK, and emoji a
// colour emoji font. An Office document keeps its line breaks where the
// Microsoft families it names, or their metric-compatible families, are
// installed.
//
// # Hyphenation
//
// Automatic hyphenation breaks words at the end of a line by the
// hyphenation patterns of eight languages: English (American for en and
// en-US, British for the other regions), German in the reformed spelling,
// French, Spanish, Italian, Portuguese and Dutch.
//
//   - HTML and Markdown: text under hyphens: auto whose language, its lang
//     attribute, else [WithDefaultLanguage], is one of the eight, as
//     Chromium hyphenates it: at least two letters before a break and three
//     after, an English word that starts with a capital kept whole, and the
//     last word of a paragraph too unless it is wider than its line, when
//     it starts a line of its own and breaks there. Text of another language
//     breaks at its soft hyphens alone, with a
//     [models.WarningCSSUnsupported].
//     hyphenate-limit-chars is not supported.
//   - ODT: the paragraphs whose style sets fo:hyphenate, with Writer's
//     limits (fo:hyphenation-remain-char-count,
//     fo:hyphenation-push-char-count, fo:hyphenation-ladder-count and
//     LibreOffice's word length, capitals and last word settings), in one
//     of the eight languages.
//   - DOCX: no automatic hyphenation, even where the document turns it on
//     (w:autoHyphenation), as Office for the web prints it.
//
// Plain text, spreadsheets and presentations are not hyphenated. A soft
// hyphen (U+00AD) of an HTML, Markdown, DOCX or ODT source breaks its word
// with a hyphen; a text source may break a line there and draws no hyphen.
//
// # Memory
//
// A conversion spends memory within [models.Limits.MaxConvertMemoryBytes] and
// fails with [ErrConvertInputTooLarge] past it. The index of the installed
// fonts is not charged to it: the process shares it between conversions
// (see [WithConvertFontDirs]). A text source, a
// spreadsheet, a presentation and an image file write each page as it is
// laid out, under a page selection too ([WithPageRanges]); an HTML or Markdown source and a DOCX or ODT source are laid
// out whole first. A package source (DOCX, XLSX, PPTX, ODT, ODS, ODP)
// past a sixty-fourth of the budget is read from a temporary file
// ([WithConvertTempDir]) and costs the budget what the conversion parses
// of it, not the pictures it writes as they are.
//
// # Refusals and caps
//
// A conversion that does not write a file fails for one of three reasons,
// which a caller tells apart:
//
//   - The memory budget: the source would make the conversion hold more
//     than [models.Limits.MaxConvertMemoryBytes]. The error wraps
//     [ErrConvertMemoryBudget], which wraps [ErrConvertInputTooLarge], and
//     its message names what was being held. A larger budget converts the
//     document. The output bound alike: the file would pass
//     [models.Limits.MaxConvertOutputBytes]; the error wraps
//     [ErrConvertOutputTooLarge], which wraps [ErrConvertInputTooLarge],
//     and its message names what was being written. A larger bound
//     converts the document.
//   - A cap on the source: its bytes past
//     [models.Limits.MaxConvertInputBytes], its pages past
//     [models.Limits.MaxConvertPages] ([ErrConvertTooManyPages]), or a
//     structure past a fixed cap set far above real documents, such as
//     XML elements nested deeper than 256 or HTML elements deeper than
//     512, which wraps [ErrConvertInputTooLarge] with a message naming the
//     cap. A source that is not a document of its format fails with
//     [ErrConvertMalformed], an option out of range with
//     [ErrInvalidConvertOptions]. [IsInvalidInput] reports each of these:
//     the caller's input caused it.
//   - The host: a destination or a temporary file that does not write, no
//     usable font ([ErrConvertNoFonts]), the context ending. [IsInvalidInput]
//     reports none of them.
//
// Other caps cut what lies past them and the conversion goes on: a
// picture past [models.Limits.MaxImagePixels], drawn reduced where its
// format allows, else left out (under [WithStrictLimits] it fails the
// conversion with [ErrConvertInputTooLarge] instead), the resources of an HTML
// source past the counts of [WithResources], the rows and columns past a
// sheet's size, the comments and index entries past the counts their
// options state, the form fields past the counts of [WithFormFields], a
// paragraph's tab stops past 64, a CSS
// font-family list's families past 64. Each cut is reported with a
// warning, most as a [models.WarningLimitReached].
//
// # Not supported
//
// No conversion runs a script or a macro, plays an animation, a
// transition, audio or video, or reads a file or a URL the options do not
// give it. What else a conversion leaves out or draws simpler, each case
// reported in [models.ConvertReport.Warnings], falls in a few groups:
//
//   - Stand-ins the file stores: an embedded object prints as its
//     replacement picture, a pivot table as its saved output, a SmartArt
//     diagram as its saved drawing; without the stand-in, the object, the
//     diagram or a formula of StarMath text alone is left out.
//   - Office drawing effects, in part: some 3-D settings print flat (an
//     unknown camera, a bottom bevel); preset shadows, blur, fill
//     overlays and effect containers are left out, and so are a soft edge
//     over a fill of more than one colour and an inner shadow on a sheet's
//     drawing text; warped text of an unknown shape is drawn unwarped; ODP
//     text glows and text shadows are left out.
//   - Pictures in a format no decoder reads: SVM, an EMF of EMF+ records
//     alone, AVIF, HEIF and JPEG XL, within an HTML or Office document JPEG
//     2000, and within an OpenDocument file ICO too, which [FromImage]
//     reads as files of their own and which Chromium or LibreOffice do not
//     draw in a page either.
//   - Values: a number, date or list format litho does not know prints in
//     a default one.
//   - CSS: a property, value or rule the cascade does not apply is
//     ignored with a [models.WarningCSSUnsupported].
//
// # Ownership and concurrency
//
// A Conversion reads its source once, to its end, and never closes it. Under
// a [MemoryPool] it may read a source that is an [io.Seeker] again, from
// where it stood. It runs once, and a second run fails with
// [ErrConversionReused]. It is not safe for concurrent use. Distinct
// Conversions run concurrently: they share only the read-only font index.
type Conversion struct {
	kind convertKind
	src  io.Reader
	cfg  convertConfig
	// used is set by the first run.
	used atomic.Bool
}

// newConversion returns the conversion of src as kind with cfg.
func newConversion(kind convertKind, src io.Reader, cfg convertConfig) *Conversion {
	return &Conversion{kind: kind, src: src, cfg: cfg}
}

// FromText returns the conversion of src, plain text.
//
// The text is read in the encoding of its byte order mark, UTF-8 or UTF-16,
// which is dropped; without one, in UTF-8 when the whole text is valid; else
// in the Windows code page of the language of [WithLocale], when it is another
// than 1252; else in Windows-1252, with a [models.WarningEncodingGuessed]. A
// byte the encoding does not define reads as U+FFFD. The whole text is read
// once before the first page: src is sought back when it is an [io.Seeker],
// and otherwise kept, in a temp file past a share of
// [models.Limits.MaxConvertMemoryBytes]. CR LF and a lone CR end a line as LF
// does.
//
//   - The text prints in a monospaced font, Liberation Mono at 10 points
//     ([WithFontFamilies], [WithFontSize]), so columns aligned with spaces
//     line up; a character of another width, such as a Chinese one, moves
//     what follows it.
//   - Each source line is a paragraph, wrapped at the width between the
//     margins at the line break opportunities of UAX #14, a word wider than
//     the line at a character boundary. Spaces are kept. There is no
//     hyphenation and no justification.
//   - Paragraph direction follows the first strong character (UAX #9), so
//     right-to-left text shapes and orders right to left; within a line, a
//     run of the opposite direction is reversed as a block, and deeper
//     embedding levels are not reordered. Every line starts at the left
//     margin.
//   - A tab moves to the next tab stop, counted from the start of the line
//     it lands on ([WithTabWidth]). An empty line
//     takes one line height. A form feed starts a new page; form feeds no
//     text follows start none.
//   - Lines sit [WithLineHeight] apart and flow onto the next page when the
//     page is full, a paragraph included: there is no widow or orphan
//     control.
//
// The structure tree holds a Document element with one P element for each
// source line that draws text. The language is [WithDefaultLanguage]'s.
func FromText(src io.Reader, opts ...TextOption) *Conversion {
	var cfg convertConfig
	for _, o := range opts {
		if o != nil {
			o.applyConvert(&cfg)
		}
	}
	return newConversion(kindText, src, cfg)
}

// FromHTML returns the conversion of src, an HTML document with its CSS.
//
// The document is read in the encoding its byte order mark or <meta
// charset> names, UTF-8 otherwise, and laid out for paged media with the
// stylesheets of its <style> and <link rel=stylesheet> elements, their
// imports, its style attributes and its presentational attributes, and
// those of [WithUserStylesheet], evaluated for the media type of
// [WithMediaType]. No script runs: a document that holds one a browser
// would run reports [models.WarningScriptNotRun].
//
// The document's DOCTYPE sets its mode as it does in a browser (HTML
// Standard, 13.2.6.4.1): <!DOCTYPE html> lays it out in no-quirks mode;
// a document without a DOCTYPE, an HTML fragment among them, or with an
// old one, is laid out in quirks mode, with the quirks a printed page
// shows (Quirks Mode Standard); the transitional and frameset DOCTYPEs
// of HTML 4.01 with a system identifier and of XHTML 1.0 give the
// limited-quirks mode. Bands and a frame's srcdoc document are always in
// no-quirks mode.
//
//   - Layout covers the visual formatting model of CSS 2.1, flexbox, grid
//     without subgrid, multi-column layout, positioning, transforms,
//     generated content and counters, bidirectional and CJK text, and
//     hyphens: auto in eight languages (see Hyphenation in [Conversion]).
//   - Paged media covers @page rules with named pages, page groups and
//     page-margin boxes (CSS Paged Media 3), and the footnotes, leaders,
//     running elements, string sets, cross-references and bookmarks of
//     CSS Generated Content.
//   - Headers and footers are the page-margin boxes of the document's
//     stylesheets, or the bands of [WithHeader] and [WithFooter]: HTML
//     fragments, each laid out in a document of its own and drawn in the
//     top or the bottom margin of the pages it selects in the place of
//     that margin's page-margin boxes, with the page's numbers, named
//     strings and cross-references (see [models.PageBand]).
//   - CSS animations print at time zero, or finished with
//     [WithFinishedAnimations]. No transition runs.
//   - Stylesheets, images and fonts are read from [WithResources], or
//     fetched through [WithHTTPClient] for http and https URLs. PNG, JPEG,
//     GIF, WebP, BMP, TIFF, ICO (its largest image, as Chromium draws an
//     icon) and SVG images are drawn, a JPEG or a PNG turned
//     as its EXIF orientation says; an image that cannot be read is
//     replaced by its alt text. @font-face reads TrueType, OpenType, WOFF
//     and WOFF2.
//   - Form controls draw with the widgets a browser gives them: text
//     fields, text areas, buttons, check boxes, radio buttons, drop-down
//     and list boxes, sliders, progress bars, meters, colour wells and
//     file controls, in the light or the dark colours of color-scheme
//     and the accent of accent-color. A control whose author styles its
//     border or its background draws that box in the widget's place. A
//     date or time field shows its value in the en-US form.
//   - A frame, an object or an embed draws the first viewport of its
//     document, an HTML document, a picture or a plain text file, which
//     loads as an image does. Audio is left out; a video draws its
//     poster, which loads as an image does, and neither its frames nor
//     its controls.
//
// A construct that is not drawn as the document means it is reported in
// [models.ConvertReport.Warnings].
//
// Each element maps to the standard structure type of its meaning (ISO
// 32000-1, 14.8.4), images carry their alt text, and the root element's
// lang is the document's language. Links become Link annotations, the
// elements with a bookmark-level the outline, h1 to h6 unless a stylesheet
// says otherwise, and <title> and <meta name> author, description and
// keywords the document information. Page-margin boxes and bands are
// artifacts and add no outline entry.
func FromHTML(src io.Reader, opts ...HTMLOption) *Conversion {
	var cfg convertConfig
	for _, o := range opts {
		if o != nil {
			o.applyConvert(&cfg)
		}
	}
	return newConversion(kindHTML, src, cfg)
}

// FromMarkdown returns the conversion of src, a Markdown document in UTF-8.
//
// The Markdown is rendered to HTML by github.com/gomarkdown/markdown with
// its common extensions: the tables of GitHub Flavored Markdown, fenced
// code blocks, autolinks, strikethrough, definition lists, heading
// identifiers written {#id}, backslash line breaks, and math between
// dollar signs printed as its TeX source between \( and \); and with
// smart punctuation:
// curly quotes, en and em dashes, fractions. Footnotes, task lists
// (printed as their text), automatic heading identifiers, superscripts and
// subscripts are not supported. The HTML is placed in the template of
// [WithMarkdownTemplate], which may also insert Markdown files of
// [WithResources] by name. That document is laid out as
// [FromHTML] lays one out, with every option of an HTML source: its
// relative images and links resolve in [WithResources] or against
// [WithBaseURL]. The raw HTML a Markdown document holds is kept,
// unsanitised: no script runs. [models.Limits.MaxConvertInputBytes] caps the
// Markdown, not the HTML it renders to. The default template titles the
// document with its first heading, which a band of [WithHeader] or
// [WithFooter] shows as string(document-title).
func FromMarkdown(src io.Reader, opts ...MarkdownOption) *Conversion {
	var cfg convertConfig
	for _, o := range opts {
		if o != nil {
			o.applyConvert(&cfg)
		}
	}
	return newConversion(kindMarkdown, src, cfg)
}

// FromDOCX returns the conversion of src, a WordprocessingML document, a
// DOCX file (ECMA-376).
//
// The document is laid out as a word processor prints it: its sections with
// their page size, orientation, margins, columns, headers and footers, its
// paragraph and character styles, numbering and lists, tables, pictures,
// charts, text boxes, footnotes and endnotes, fields, hyperlinks and
// bookmarks. A field shows the result its file stores, a date or time field
// the date of [WithDate] when one is given, and a page number its page.
// [WithTrackedChanges] chooses how tracked changes print. Comments are left
// out of the pages; [WithComments] writes them as annotations. Macros never
// run; an embedded object draws as its preview picture when the package
// holds one. A construct that is not drawn is reported in
// [models.ConvertReport.Warnings].
//
// A DOCX source prints as Office for the web prints it, without automatic
// hyphenation; an ODT source as LibreOffice Writer prints it, hyphenated
// where its styles ask (see Hyphenation in [Conversion]).
//
// A source that is not a DOCX package fails with [ErrConvertMalformed], an
// encrypted one [WithOfficePassword] does not open with
// [ErrConvertEncrypted].
func FromDOCX(src io.Reader, opts ...WordProcessingOption) *Conversion {
	return newConversion(kindDOCX, src, wordProcessingConfig(opts))
}

// FromODT returns the conversion of src, an OpenDocument text document, an
// ODT file (ODF 1.3). It is laid out and fails as [FromDOCX] describes.
func FromODT(src io.Reader, opts ...WordProcessingOption) *Conversion {
	return newConversion(kindODT, src, wordProcessingConfig(opts))
}

// wordProcessingConfig applies opts.
func wordProcessingConfig(opts []WordProcessingOption) convertConfig {
	var cfg convertConfig
	for _, o := range opts {
		if o != nil {
			o.applyConvert(&cfg)
		}
	}
	return cfg
}

// FromXLSX returns the conversion of src, a SpreadsheetML workbook: an XLSX
// file (ECMA-376), a macro-enabled XLSM or a template XLTX alike.
//
// The workbook is laid out as a spreadsheet application prints it: the
// sheets [WithSheets], [WithSheetNumbers] or [WithHiddenSheets] select,
// every sheet that is not hidden without them, in book order, each cut into
// pages by its page setup (paper, orientation, margins, scale or
// fit-to-pages, page order, print ranges, repeated rows and columns, manual
// breaks), with its headers and footers, the cell values formatted by their
// number formats and drawn with their fonts, fills, borders, alignment,
// wrapping and rotation, merged cells, conditional formats, pictures,
// charts and hyperlinks. A formula shows the value its file stores unless
// [WithFormulaRecalculation] computes it again. Macros never run. A
// construct that is not drawn is reported in [models.ConvertReport.Warnings].
//
// A sheet prints, as Excel prints it, every page of its used range or
// print range in its page order up to the last that holds something, the
// blank pages between included. When those pages of the workbook pass
// [models.Limits.MaxConvertPages], the pages that hold nothing are left
// out (a page holds something when one of its own cells holds a value, a
// border, a fill or an empty string, a drawing overlaps it, or a text
// runs into it from the left; the repeated rows and columns it shows do
// not count), the pages kept number and count among themselves, and the
// report holds one [models.WarningLimitReached] saying how many were left
// out. A workbook whose pages that hold something pass the limit by
// themselves fails with [ErrConvertTooManyPages]. An OpenDocument
// spreadsheet prints the pages that hold something alone, as LibreOffice
// Calc does, and fails past the limit.
//
// A workbook holds at most 1,000,000 cells. An XLSX workbook that lists
// more fails with [ErrConvertInputTooLarge]; an OpenDocument spreadsheet
// prints its first 1,000,000 and reports the rest with a
// [models.WarningLimitReached]. An XLSX file, and each part of an
// OpenDocument one, holds at most 2,000,000 XML elements, which fails first,
// with the same error, for an XLSX sheet of more than about 950,000 numbers
// in ten columns.
//
// Each cell is charged to [models.Limits.MaxConvertMemoryBytes] as it is
// read, and so are its tags. Under the default budget an XLSX workbook of
// more than about 810,000 short numbers in ten columns is written without
// tags (see [Conversion]), and an OpenDocument one, whose XML is held while
// its cells are read, of more than about 510,000. A workbook the budget does
// not hold without them either fails with [ErrConvertMemoryBudget]: an
// OpenDocument one of more than about 670,000 cells, unless the file repeats
// cells or rows, which cost no XML. A sheet prints, as Excel and Calc do, at
// most 1,048,576 rows of 16,384 columns.
//
// The notes of a sheet's cells print where its page setup asks, as its
// application prints them, and nowhere when it asks for none, the
// default. A workbook's sheet that prints them at the end (cellComments
// atEnd, ECMA-376 Part 1, 18.18.5) prints, after its pages, each note's
// cell and text row by row under the labels Cell and Comment; one that
// prints them as displayed (asDisplayed) draws each note the sheet shows
// in its box beside its cell, with the arrow that points at the cell. A
// threaded comment prints the text of the note its workbook writes for
// it. An OpenDocument spreadsheet whose page style prints annotations
// (style:print, ODF 1.3 Part 3, 20.325) prints, after each sheet's pages,
// each note's cell and text column by column, as LibreOffice Calc prints
// them; Calc prints no note on the sheet itself.
//
// A source that is not a workbook of its format fails with
// [ErrConvertMalformed], an encrypted one [WithOfficePassword] does not
// open with [ErrConvertEncrypted].
func FromXLSX(src io.Reader, opts ...SpreadsheetOption) *Conversion {
	return newConversion(kindXLSX, src, spreadsheetConfig(opts))
}

// FromODS returns the conversion of src, an OpenDocument spreadsheet: an
// ODS file or a flat FODS document (ODF 1.3). It is laid out and fails as
// [FromXLSX] describes.
func FromODS(src io.Reader, opts ...SpreadsheetOption) *Conversion {
	return newConversion(kindODS, src, spreadsheetConfig(opts))
}

// spreadsheetConfig applies opts.
func spreadsheetConfig(opts []SpreadsheetOption) convertConfig {
	var cfg convertConfig
	for _, o := range opts {
		if o != nil {
			o.applyConvert(&cfg)
		}
	}
	return cfg
}

// FromCSV returns the conversion of src, a comma-separated values file (RFC
// 4180). It is read in the encoding [FromText] describes.
//
// The file is laid out as LibreOffice Calc prints it, a spreadsheet of one
// sheet named after the file ([WithSourceFileName]), Sheet1 without a name: its
// fields split at the separators of [WithCSVSeparators], else at the one a first
// line sep=; names, which does not print, else at the one its first records
// show, a comma, a semicolon, a tab or a bar, double quotes
// enclosing a field that holds a separator, a quote or a line break, and,
// unless [WithCSVTypeDetection] turns it off, a field that reads as a
// number, a date or a time laid out as one, quoted or not.
// The sheet prints on the paper of [WithPaper], else of [WithDefaultPaper],
// with a page footer, "Page" and the page number, and no header.
//
// A control character other than a tab or a line break is dropped. The sheet holds at most 1,048,576 rows of 16,384 fields,
// Calc's sheet size, and a field at most 65,536 bytes: what lies past them
// is left out with a [models.WarningLimitReached], and so are the fields
// that hold something past the first 1,000,000. The default memory budget
// holds that many short numbers and words, written without tags (see
// [Conversion]); a file a lower budget does not hold without them either
// fails with [ErrConvertMemoryBudget]. An empty file fails with
// [ErrConvertMalformed]; any other bytes convert.
func FromCSV(src io.Reader, opts ...CSVOption) *Conversion {
	var cfg convertConfig
	for _, o := range opts {
		if o != nil {
			o.applyConvert(&cfg)
		}
	}
	return newConversion(kindCSV, src, cfg)
}

// FromPPTX returns the conversion of src, a PresentationML presentation: a
// PPTX file (ECMA-376), a macro-enabled PPTM, a template POTX or a slide
// show PPSX alike.
//
// The presentation is laid out as a presentation prints: one page per slide
// at the slide size, the slide's background and its shapes in stacking
// order, the masters' and layouts' shapes that show through included, each
// shape its geometry with its fill and line, its picture, chart or table,
// its text laid out in its box with the insets, anchor, wrapping, columns
// and autofit the file asks for, bullets and numbering, and the slide
// number, date and footer fields. Hidden slides are left out unless
// [WithHiddenSlides] asks for them; [WithNotes] adds a notes page per
// slide or prints the notes pages alone, and [WithHandouts] prints handout
// pages in place of the slides.
// Transitions, animations, narration and comments are not printed. Macros
// never run. A construct that is not drawn is reported in
// [models.ConvertReport.Warnings].
//
// A source that is not a presentation of its format fails with
// [ErrConvertMalformed], an encrypted one [WithOfficePassword] does not
// open with [ErrConvertEncrypted].
func FromPPTX(src io.Reader, opts ...PresentationOption) *Conversion {
	return newConversion(kindPPTX, src, presentationConfig(opts))
}

// FromODP returns the conversion of src, an OpenDocument presentation: an
// ODP file, a template OTP or a flat FODP document (ODF 1.3). It is laid
// out and fails as [FromPPTX] describes.
func FromODP(src io.Reader, opts ...PresentationOption) *Conversion {
	return newConversion(kindODP, src, presentationConfig(opts))
}

// presentationConfig applies opts.
func presentationConfig(opts []PresentationOption) convertConfig {
	var cfg convertConfig
	for _, o := range opts {
		if o != nil {
			o.applyConvert(&cfg)
		}
	}
	return cfg
}

// FromImage returns the conversion of src, an image file: PNG, JPEG, GIF,
// WebP, BMP, TIFF, JPEG 2000, ICO or SVG, told from its bytes.
//
// # Pages
//
// Each picture of the file is a page: the one picture of a PNG, a JPEG, a
// BMP, a JPEG 2000 or an SVG file; every page of a TIFF or BigTIFF file, its
// reduced-resolution images left out; the first frame of an animated GIF
// or WebP file, composed on its canvas, the rest of it transparent; the
// largest picture of an ICO file, as a viewer shows an icon.
//
// A page is its picture's size: its pixels at the resolution the file
// states (PNG pHYs, JFIF density, else EXIF resolution, TIFF resolution
// tags, BMP pixels a metre) when it lies between 1 and 100,000 pixels an
// inch, else 96 pixels an inch, a CSS pixel; a GIF,
// a WebP, an ICO and a JPEG 2000 file state none that is read. An SVG
// page is its width and height, else its view box, in CSS pixels, else
// 300 by 150 pixels. [WithPaper] makes every page the paper, the picture
// scaled down to fit it, never up, and centred; [WithOrientation] turns
// the page and fits the picture to it. A picture always names its size,
// so [WithDefaultPaper] changes nothing. A page of the picture's size may
// pass the 14,400 points ISO 32000-1, Annex C.2 lists, as a single page
// does (see [WithSinglePage]): a side past 1,048,576 points, or 32,767
// under [WithConvertVersion] "1.4", or past 14,400 points on a paper, is
// cut to it, the picture scaled down to fit, and a side under 3 points
// grown to 3, the picture centred, each with a warning. [WithPageRanges]
// selects among the pages.
//
// # Pictures
//
//   - A JPEG is written as it is, never decoded, whatever its process,
//     progressive included, and its colour space; an Adobe CMYK file's
//     inverted samples are read inverted back.
//   - A JPEG 2000 file is written as it is from PDF 1.5 on when it holds
//     one colour specification, one or three colour channels of one depth,
//     no palette and no opacity channel; otherwise, and under PDF 1.4,
//     which has no JPXDecode filter, it is decoded and written losslessly
//     at 8 bits a sample, a deeper component rounded to 8.
//   - Every other format is decoded and written losslessly: an indexed
//     picture indexed, a gray one at the fewest bits that hold its levels,
//     16-bit samples at 16 bits, at 8 under PDF 1.4, which has no 16-bit
//     component.
//   - A CMYK TIFF page stays CMYK, at 8 bits a sample; its samples past
//     the four inks, as those of any TIFF page past its colours and its
//     alpha, are left out with a warning.
//   - An alpha channel is a soft mask, which a PDF/A-1 remediation
//     flattens, as it flattens any transparency.
//   - The EXIF orientation of a JPEG, a PNG or a WebP file, and the TIFF
//     orientation, turn the picture as it is drawn, its samples untouched.
//   - An embedded ICC profile of a gray, RGB or CMYK space is kept;
//     without one, the samples are read in the device space of their count,
//     as sRGB for RGB. A profile the PDF version does not read, a version
//     4 profile under PDF 1.4, is left out with a warning. PNG gAMA and
//     cHRM chunks are not applied.
//   - An SVG file stays vector, drawn as an HTML page draws an SVG
//     picture, its text in the fonts of [WithConvertFontDirs]; its image
//     elements are left out with a warning. The entities its DOCTYPE's
//     internal subset declares are expanded as Chromium expands them, in
//     an SVG picture of any source: in content and attribute values, the
//     declarations of its parameter entities read; an external entity is
//     never fetched and expands to nothing. Default attribute values of
//     ATTLIST declarations are not applied.
//
// # Structure
//
// The structure tree holds a Document element with a Figure a page. The
// figure's description is what the format defines as one: a PNG text
// chunk of keyword Description (PNG 3rd edition, 11.3.3.2), an SVG
// root's title, else its desc (SVG 2, 5.9); else the picture's title: a
// PNG text chunk of keyword Title, the EXIF ImageDescription of a JPEG or
// a WebP file, a TIFF page's own ImageDescription. The document's title
// is what the format defines as a title: a PNG text chunk of keyword
// Title, the EXIF ImageDescription of a JPEG, a TIFF or a WebP file (EXIF
// 2.32, 4.6.5), an SVG root's title. A figure without a description
// fails a PDF/UA remediation unless [WithFigureAltText] gives it one.
//
// # Not supported
//
// HEIF, AVIF, JPEG XL, cursors and gzip-compressed SVG fail with
// [ErrConvertMalformed], their message naming the format. So do a BMP of
// 2 bits a pixel, or of the Huffman or 24-bit run-length encoding of OS/2;
// a TIFF page of CIE L*a*b* colours, of signed or floating-point samples,
// of 12, 24 or 32 bits a sample, or compressed otherwise than by CCITT,
// LZW, Deflate, PackBits or JPEG; and a JPEG 2000 file of a CMYK, sYCC or
// CIE L*a*b* colour space.
//
// # Errors
//
// A source that is no image of these formats, or whose bytes do not read as
// its format, fails with [ErrConvertMalformed]. A source past
// [models.Limits.MaxConvertInputBytes] fails with [ErrConvertInputTooLarge].
// A PNG that is not interlaced or a JPEG past
// [models.Limits.MaxImagePixels], or whose decoded pixels alone pass
// [models.Limits.MaxConvertMemoryBytes], is drawn reduced at its size on the
// page, with a [models.WarningLimitReached] warning; a picture of another
// format past them fails with [ErrConvertInputTooLarge], before any of its
// pixels is decoded. Under [WithStrictLimits] a PNG or JPEG past
// MaxImagePixels fails the same way, and one whose decoded pixels pass
// the budget fails with [ErrConvertMemoryBudget]. A TIFF file of more pages than
// [models.Limits.MaxConvertPages] fails with [ErrConvertTooManyPages].
// An SVG file whose entities expand past 16 MiB, or that declares more
// than 4,096 of them, fails with [ErrConvertInputTooLarge] before the
// expansion is held; one whose entity references set off more than ten
// expansions from one reference, as one that refers to itself does,
// fails with [ErrConvertMalformed], as Chromium refuses it.
func FromImage(src io.Reader, opts ...ImageOption) *Conversion {
	var cfg convertConfig
	for _, o := range opts {
		if o != nil {
			o.applyConvert(&cfg)
		}
	}
	return newConversion(kindImage, src, cfg)
}

// WriteTo runs the conversion and writes the PDF to dst.
//
// It reads the source to its end and writes dst; it closes neither.
// Under a [MemoryPool] it may wait for memory, and start again from the
// source's current position when the source is an [io.Seeker].
// Nothing reaches dst until the whole file is laid out, so a failure before
// then leaves dst as it was. The file is then copied to dst, and a failure
// during that copy, dst's own error, ctx ending, the file passing
// [models.Limits.MaxConvertOutputBytes] or a temporary file that does not
// read back, leaves dst holding part of the file; past the output bound,
// that part is shorter than the bound.
//
// It returns an error wrapping [ErrConversionReused] when the conversion
// already ran, [ErrNilSource] for a nil Conversion or a nil source,
// [ErrNilDestination] for a nil dst, [ErrInvalidLimits] or
// [ErrInvalidConvertOptions] for an option out of range, two options that
// exclude each other or a page range the document has no pages for,
// [ErrConvertInputTooLarge] past [models.Limits.MaxConvertInputBytes],
// [models.Limits.MaxConvertMemoryBytes] or
// [models.Limits.MaxConvertOutputBytes], or for a document past one of the
// converter's caps on its structure (its XML elements and their nesting, its
// package entries and parts, its cells, its HTML elements, cascade or
// boxes), [ErrConvertTooManyPages] past
// [models.Limits.MaxConvertPages], [ErrConvertNoFonts] when the font
// directories hold no usable font, [ErrConvertMalformed] for an Office or
// image source that is not a document of its format and for an empty CSV
// file, [ErrConvertEncrypted] for
// one [WithOfficePassword] does not open, [ErrConvertResourceUnavailable] for
// a resource of an HTML or Markdown source that does not load under
// [WithRequiredResources] or a Markdown file a template names that does
// not load, [ErrInternalPanic] for a recovered panic, and ctx's
// error when ctx ends first. A failure to write dst or a temporary file
// wraps the error it met and no sentinel. The type's documentation, under
// Refusals and caps, says how to tell these apart.
func (c *Conversion) WriteTo(ctx context.Context, dst io.Writer) (*models.ConvertReport, error) {
	return c.run(ctx, dst, convertEnv{})
}

// convertEnv is what the caller of a conversion lends it where its own
// options name none: a pipeline lends its logger and its temp directory.
type convertEnv struct {
	logger  *slog.Logger
	tempDir string
}

// run converts c's source and writes the PDF to dst (see
// [Conversion.WriteTo]).
func (c *Conversion) run(ctx context.Context, dst io.Writer, env convertEnv) (_ *models.ConvertReport, err error) {
	if c == nil {
		return nil, fmt.Errorf("converting: nil conversion: %w", ErrNilSource)
	}
	o := c.cfg
	if o.logger == nil {
		o.logger = env.logger
	}
	if o.tempDir == "" {
		o.tempDir = env.tempDir
	}
	defer recoverToError(o.logger, "Conversion.WriteTo", &err)

	name := c.kind.name()
	if c.src == nil {
		return nil, fmt.Errorf("converting %s: %w", name, ErrNilSource)
	}
	if dst == nil {
		return nil, fmt.Errorf("converting %s: %w", name, ErrNilDestination)
	}
	if err := ValidateLimits(o.limits); err != nil {
		return nil, fmt.Errorf("converting %s: %w", name, err)
	}
	if err := o.validate(); err != nil {
		return nil, fmt.Errorf("converting %s: %w", name, err)
	}
	if err := o.validateFor(c.kind); err != nil {
		return nil, fmt.Errorf("converting %s: %w", name, err)
	}
	version, err := resolveConvertVersion(o.version)
	if err != nil {
		return nil, fmt.Errorf("converting %s: %w", name, err)
	}
	if !c.used.CompareAndSwap(false, true) {
		return nil, fmt.Errorf("converting %s: %w", name, ErrConversionReused)
	}

	pool := limits.PoolFrom(ctx)
	if pool == nil {
		return c.convert(ctx, dst, o, version, nil, false)
	}
	lease := pool.Conversion(ctx)
	defer lease.End()
	src, again := c.src.(io.Seeker)
	var at int64
	if again {
		at, err = src.Seek(0, io.SeekCurrent)
		again = err == nil // a pipe has the method and does not seek
	}
	for {
		report, err := c.convert(ctx, committingWriter{dst, lease}, o, version, lease, again)
		if stopped := lease.End(); err == nil || !stopped {
			return report, err
		}
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("converting %s: %w", name, err)
		}
		if o.logger != nil {
			o.logger.Debug("convert: stopped for an older one, starting again")
		}
		if _, err := src.Seek(at, io.SeekStart); err != nil {
			return nil, fmt.Errorf("converting %s: reading the source again: %w", name, err)
		}
	}
}

// committingWriter keeps the pool from stopping a conversion once its file
// starts to go out.
type committingWriter struct {
	io.Writer
	lease *limits.Lease
}

func (w committingWriter) Write(p []byte) (int, error) {
	if err := w.lease.Commit(); err != nil {
		return 0, err
	}
	return w.Writer.Write(p)
}

// convert is one attempt of [Conversion.run] at the conversion, o its
// configuration. lease is what it holds of the pool, nil without one, and
// again whether the pool may stop it, as its source can be read again.
func (c *Conversion) convert(ctx context.Context, dst io.Writer, o convertConfig, version typeset.Version, lease *limits.Lease, again bool) (_ *models.ConvertReport, err error) {
	name := c.kind.name()
	budget := limits.WithDefaults(o.limits)
	ctx, mem, endBudget := limits.WithBudget(ctx, budget)
	defer endBudget()
	if o.strictLimits {
		mem.SetStrict()
	}
	if o.budgetHook != nil {
		o.budgetHook(mem)
	}
	defer func() { err = convertBudgetError(o.logger, name, mem, err) }()
	if lease != nil {
		if ctx, err = mem.Lease(ctx, lease, again); err != nil {
			return nil, fmt.Errorf("converting %s: waiting for memory: %w", name, err)
		}
	}
	src := &chargedReader{r: c.src, b: mem}
	// The pictures of a large document wait for the file in a temp file of
	// their own, removed on every path once the file is written.
	ctx, pictures := typeset.WithPictureStore(ctx, o.tempDir, o.spool)
	defer func() {
		if err := pictures.Close(); err != nil && o.logger != nil {
			o.logger.Debug("convert: removing the picture store failed", slog.Any("error", err))
		}
	}()

	dirs := o.fontDirs
	if len(dirs) == 0 {
		dirs = hostFontDirs()
	}
	fonts, err := convertFonts(ctx, o.logger, dirs)
	if err != nil {
		return nil, fmt.Errorf("converting %s: indexing fonts: %w", name, err)
	}
	// The index of this conversion records the families its text names
	// that no face draws, for the report.
	var missing text.Substitutions
	fonts = fonts.Recording(&missing)
	if o.plainGlyphs {
		fonts = fonts.WithPlainGlyphs()
	}

	// Every converter tags its output, so the stream marks content as it
	// writes each page.
	stream, err := typeset.NewStream(ctx, typeset.Options{Logger: o.logger, Version: version, TempDir: o.tempDir, Spool: o.spool, MaxStructElems: o.structElems}, true)
	if err != nil {
		return nil, fmt.Errorf("converting %s: %w", name, err)
	}
	defer stream.Abort()
	selectPages(stream, &o, c.kind)

	var doc *typeset.Document
	switch c.kind {
	case kindHTML, kindMarkdown:
		doc, err = convertHTML(ctx, src, c.kind, fonts, &o, version, budget.MaxConvertInputBytes, budget.MaxConvertPages)
	case kindDOCX, kindODT, kindXLSX, kindODS, kindCSV, kindPPTX, kindODP:
		var sink typeset.PageSink = stream
		if o.skipsBlankPages(c.kind) {
			// The blank pages are known once every page is laid out: the
			// pages come back whole, and the stream holds them until the
			// selection that leaves the blank ones out resolves.
			sink = nil
		}
		// A package converter reads its source itself, and charges what
		// it holds of it (office.ReadSource); a CSV source is held whole.
		var in io.Reader = src
		if c.kind != kindCSV {
			in = c.src
		}
		doc, err = convertOffice(ctx, in, c.kind, fonts, &o, version, budget, sink)
	case kindText:
		// The text converter holds a piece of its source at a time, or what
		// it keeps of one that does not seek, and charges it itself.
		doc, err = convertPlainText(ctx, c.src, fonts, &o, budget.MaxConvertInputBytes, sourceHold(budget, o.spool), budget.MaxConvertPages, stream)
	case kindImage:
		doc, err = convertImage(ctx, src, fonts, &o, version, budget.MaxConvertInputBytes, budget.MaxConvertPages, stream)
	}
	// The other converters hold their source whole, or the tree they parse
	// it into, until they return.
	mem.Release(src.charged)
	if err != nil {
		return nil, err
	}
	if err := mem.Err(); err != nil {
		return nil, err
	}
	if o.skipsBlankPages(c.kind) {
		selectWrittenPages(stream, &o, doc.Pages)
	}
	// A converter that does not hand its pages over as it makes them
	// returns them: they go to the stream now, without tags when the tree,
	// whole by then, is past what a file is tagged with.
	if len(doc.Pages) > 0 {
		tagged, err := stream.Elements(ctx, typeset.CountElems(doc.Structure))
		if err != nil {
			return nil, fmt.Errorf("converting %s: writing the PDF: %w", name, err)
		}
		if !tagged {
			doc.Structure = nil
		}
	}
	for _, p := range doc.Pages {
		if err := stream.Page(ctx, p); err != nil {
			return nil, fmt.Errorf("converting %s: writing the PDF: %w", name, err)
		}
	}
	tail := *doc
	tail.Pages = nil
	if err := stream.Close(ctx, &tail, dst); err != nil {
		if errors.Is(err, ErrInvalidConvertOptions) {
			// A page range the laid-out document has no pages for is refused
			// as the stream closes: an option error, not a failed write.
			return nil, fmt.Errorf("converting %s: %w", name, err)
		}
		return nil, fmt.Errorf("converting %s: writing the PDF: %w", name, err)
	}

	report := &models.ConvertReport{Pages: stream.Pages(), MissingFonts: missingFonts(&missing)}
	for i, w := range tail.Warnings {
		if i == warn.MaxReported {
			report.Warnings = append(report.Warnings, models.ConvertWarning{Code: models.WarningLimitReached, Effect: models.EffectOmitted, Message: fmt.Sprintf("the conversion met %d warnings more, left out of the report", len(tail.Warnings)-i)})
			break
		}
		report.Warnings = append(report.Warnings, models.ConvertWarning{Code: models.ConvertWarningCode(w.Code.String()), Effect: models.ConvertWarningEffect(w.Effect.String()), Message: warn.Message(w.Message), Page: w.Page})
	}
	return report, nil
}

// missingFonts returns the families s recorded, an empty list for none
// (see [models.ConvertReport.MissingFonts]).
func missingFonts(s *text.Substitutions) []models.MissingFont {
	subs := s.List()
	out := make([]models.MissingFont, len(subs))
	for i, sub := range subs {
		out[i] = models.MissingFont{Family: sub.Family, Replacement: sub.Replacement, Compatible: sub.Compatible}
	}
	return out
}

// resolveConvertVersion returns the version v names, 1.7 for "", or an
// error wrapping [ErrInvalidConvertOptions] for one a conversion does not
// write (see [WithConvertVersion]).
func resolveConvertVersion(v string) (typeset.Version, error) {
	if v == "" {
		return typeset.Version17, nil
	}
	switch version := typeset.Version(v); version {
	case typeset.Version14, typeset.Version15, typeset.Version16, typeset.Version17, typeset.Version20:
		return version, nil
	}
	return "", fmt.Errorf("%w: PDF version %q", ErrInvalidConvertOptions, warn.Shown(v))
}

// turned returns the paper w by h turned as o's orientation asks.
func (o *convertConfig) turned(w, h float64) (float64, float64) {
	if o.orientation == models.OrientationLandscape && w < h || o.orientation == models.OrientationPortrait && w > h {
		return h, w
	}
	return w, h
}

// basePaper returns the paper the options name before any turn: the
// caller's, else the default one.
func (o *convertConfig) basePaper() (float64, float64) {
	if o.paperSet {
		return o.paper.Width, o.paper.Height
	}
	return o.fallbackPaper()
}

// fallbackPaper returns the paper of a source that names none: the one
// [WithDefaultPaper] names, else [models.PaperA4].
func (o *convertConfig) fallbackPaper() (float64, float64) {
	if o.defaultPaperSet {
		return o.defaultPaper.Width, o.defaultPaper.Height
	}
	return models.PaperA4.Width, models.PaperA4.Height
}

// pageMargins returns the page margins of a source without pages of its
// own: the caller's, else 2 cm, side by side.
func (o *convertConfig) pageMargins() (top, right, bottom, left float64) {
	d := plaintext.DefaultMargin
	m := o.margins.Apply([4]float64{d, d, d, d})
	return m[css.Top], m[css.Right], m[css.Bottom], m[css.Left]
}

// convertPlainText lays a text source out, handing its pages to sink as it
// makes them. Its errors wrap the public sentinels themselves.
func convertPlainText(ctx context.Context, src io.Reader, fonts *text.Fonts, o *convertConfig, maxBytes, sourceHold int64, maxPages int, sink typeset.PageSink) (*typeset.Document, error) {
	w, h := o.turned(o.basePaper())
	if o.orientation == models.OrientationPerPage {
		// A text has no orientation: it takes that of the paper of a
		// source that names none.
		if dw, dh := o.fallbackPaper(); (w > h) != (dw > dh) {
			w, h = h, w
		}
	}
	top, right, bottom, left := o.pageMargins()
	doc, err := plaintext.Convert(ctx, src, fonts, plaintext.Options{
		PageWidth:     w,
		PageHeight:    h,
		MarginTop:     top,
		MarginRight:   right,
		MarginBottom:  bottom,
		MarginLeft:    left,
		FontFamilies:  o.families,
		FontSize:      o.fontSize,
		LineHeight:    o.lineHeight,
		TabWidth:      o.tabWidth,
		MaxInputBytes: maxBytes,
		MaxPages:      maxPages,
		Locale:        o.locale,
		SourceHold:    sourceHold,
		TempDir:       o.tempDir,
		DefaultLang:   o.defaultLang,
		Sink:          sink,
	})
	if err != nil {
		// The converter's errors wrap the public sentinels themselves.
		err = fmt.Errorf("converting text: %w", err)
	}
	return doc, err
}

// convertHTML lays an HTML or Markdown source out. Its errors wrap the
// public sentinels themselves: its option errors
// [ErrInvalidConvertOptions], every cap on the document's size or
// complexity [ErrConvertInputTooLarge], its page cap
// [ErrConvertTooManyPages].
func convertHTML(ctx context.Context, src io.Reader, kind convertKind, fonts *text.Fonts, o *convertConfig, version typeset.Version, maxBytes int64, maxPages int) (*typeset.Document, error) {
	// The converter takes the paper as a portrait sheet and a landscape
	// switch, which also widens a single page. A paper the caller neither
	// turns nor names portrait goes as it is.
	w, h := o.basePaper()
	landscape := o.orientation == models.OrientationLandscape
	if (landscape || o.orientation == models.OrientationPortrait) && w > h {
		w, h = h, w
	}
	top, right, bottom, left := o.pageMargins()
	opts := htmlconv.Options{
		PageWidth:     w,
		PageHeight:    h,
		MarginTop:     top,
		MarginRight:   right,
		MarginBottom:  bottom,
		MarginLeft:    left,
		Media:         o.media,
		Resources:     o.resources,
		MaxInputBytes: maxBytes,
		MaxPages:      maxPages,
		Logger:        o.logger,

		Landscape: landscape,
		// Without a caller's paper, the document's @page size is the
		// page (CSS Paged Media 3, 7.1): the default paper only stands in
		// for a page that names none.
		PreferCSSPageSize:     !o.paperSet,
		Scale:                 o.scale,
		SinglePage:            o.singlePage,
		FittedLimit:           typeset.FittedPageLimit(version),
		Version:               version,
		OmitBackgrounds:       o.omitCanvasBackground,
		OmitOutline:           o.omitOutline,
		NoShrinkToFit:         o.noShrinkToFit,
		AnimationsAtEnd:       o.finishedAnimations,
		FractionalFontMetrics: o.fractionalFontMetrics,
		Bands:                 o.htmlBands(),
		PageCounterStart:      o.pageCounterStart(),
		BaseURL:               o.baseURL,
		HTTPClient:            o.httpClient,
		MediaFeatures:         o.mediaFeatures,
		DefaultLang:           o.defaultLang,
		UserStylesheets:       o.userStylesheets,
		DerivedAltText:        o.derivedAltText,
		RequiredResources:     o.requiredResources,
	}
	name := kind.name()
	var doc *typeset.Document
	var err error
	if kind == kindMarkdown {
		doc, err = markdown.Convert(ctx, src, fonts, markdown.Options{HTML: opts, Template: o.markdownTemplate})
	} else {
		doc, err = htmlconv.Convert(ctx, src, fonts, opts)
	}
	if err != nil {
		// The converter's errors wrap the public sentinels themselves.
		return nil, fmt.Errorf("converting %s: %w", name, err)
	}
	return doc, nil
}

// convertOffice lays an Office source out, handing its pages to sink as a
// converter that streams makes them. Its errors wrap the public sentinels
// themselves: its option errors [ErrInvalidConvertOptions], its size caps
// [ErrConvertInputTooLarge], its page cap [ErrConvertTooManyPages], a
// package that is not one [ErrConvertMalformed], an encrypted one
// [ErrConvertEncrypted].
func convertOffice(ctx context.Context, src io.Reader, kind convertKind, fonts *text.Fonts, o *convertConfig, version typeset.Version, l models.Limits, sink typeset.PageSink) (*typeset.Document, error) {
	name := kind.name()
	var conv func(context.Context, io.Reader, *text.Fonts, office.Options) (*typeset.Document, error)
	switch kind {
	case kindDOCX:
		conv = docx.Convert
	case kindODT:
		conv = odt.Convert
	case kindXLSX:
		conv = xlsx.Convert
	case kindODS:
		conv = ods.Convert
	case kindCSV:
		conv = csv.Convert
	case kindPPTX:
		conv = pptx.Convert
	case kindODP:
		conv = odp.Convert
	case kindText, kindHTML, kindMarkdown, kindImage:
		// run lays these kinds out without an Office converter.
		return nil, fmt.Errorf("converting %s: no Office converter reads it", name)
	}
	dw, dh := o.fallbackPaper()
	opts := office.Options{
		Landscape:         o.orientation == models.OrientationLandscape,
		Portrait:          o.orientation == models.OrientationPortrait,
		KeepOrientation:   o.orientation == models.OrientationPerPage,
		DefaultPageWidth:  dw,
		DefaultPageHeight: dh,
		Margins:           o.margins,
		FitToPages:        o.fitToPages,
		RepeatRows:        o.repeatRows,
		GridLines:         o.gridLines,
		Headings:          o.headings,
		Password:          o.password,
		OmitOutline:       o.omitOutline,
		SinglePageSheets:  o.onePagePerSheet,
		SinglePage:        o.singlePage,
		FittedLimit:       typeset.FittedPageLimit(version),
		PrintDate:         o.date,
		SourceFileName:    o.sourceFileName,
		TrackedChanges:    o.trackedChanges,
		Comments:          o.comments,
		FormFields:        o.formFields,
		UpdateIndexes:     o.updateIndexes,
		HiddenSheets:      o.hiddenSheets,
		Recalculation:     o.recalculation,
		CSVKeepText:       o.csvKeepText,
		Locale:            o.locale,
		HiddenSlides:      o.hiddenSlides,
		Notes:             o.notes,
		Handouts:          o.handouts,
		DefaultLang:       o.defaultLang,
		DerivedAltText:    o.derivedAltText,
		MaxPages:          l.MaxConvertPages,
		SourceHold:        sourceHold(l, o.spool),
		TempDir:           o.tempDir,
		Logger:            o.logger,
		Sink:              sink,
	}
	opts.MaxInputBytes, opts.MaxParsedBytes = l.MaxConvertInputBytes, 0
	if kind != kindCSV {
		opts.MaxInputBytes, opts.MaxParsedBytes = packageInput(l)
	}
	if o.paperSet {
		opts.PageWidth, opts.PageHeight = o.paper.Width, o.paper.Height
	}
	if o.sheetsSet {
		opts.Sheets = o.sheets
	}
	if o.sheetNumbersSet {
		opts.SheetNumbers = o.sheetNumbers
	}
	if o.csvSeparatorSet {
		opts.CSVSeparators = o.csvSeparators
	}
	doc, err := conv(ctx, src, fonts, opts)
	if err != nil {
		// The converters' errors wrap the public sentinels themselves.
		return nil, fmt.Errorf("converting %s: %w", name, err)
	}
	return doc, nil
}

// convertImage lays an image source out, handing its pages to sink as it
// makes them. Its errors wrap the public sentinels themselves: a source
// that is no image of a format litho reads [ErrConvertMalformed], its size
// caps and a picture past the pixel cap [ErrConvertInputTooLarge], its
// page cap [ErrConvertTooManyPages].
func convertImage(ctx context.Context, src io.Reader, fonts *text.Fonts, o *convertConfig, version typeset.Version, maxBytes int64, maxPages int, sink typeset.PageSink) (*typeset.Document, error) {
	opts := picture.Options{
		Landscape:       o.orientation == models.OrientationLandscape,
		Portrait:        o.orientation == models.OrientationPortrait,
		KeepOrientation: o.orientation == models.OrientationPerPage,
		Version:         version,
		DefaultLang:     o.defaultLang,
		MaxInputBytes:   maxBytes,
		MaxPages:        maxPages,
		Logger:          o.logger,
		Sink:            sink,
	}
	if o.paperSet {
		opts.PageWidth, opts.PageHeight = o.paper.Width, o.paper.Height
	}
	doc, err := picture.Convert(ctx, src, fonts, opts)
	if err != nil {
		// The converter's errors wrap the public sentinels themselves.
		return nil, fmt.Errorf("converting image: %w", err)
	}
	return doc, nil
}

// skipsBlankPages reports whether a conversion of kind leaves its blank
// pages out ([WithBlankPages]): a DOCX source asked to. An ODT source
// writes no blank page.
func (o *convertConfig) skipsBlankPages(kind convertKind) bool {
	return o.skipBlankPages && kind == kindDOCX
}

// selectWrittenPages makes stream leave out the blank pages of pages
// ([typeset.Page.Blank]) and write, of the others, those o's page range
// specification names, resolved against the pages left: the selection
// [selectPages] makes, counted after the blank pages go. It replaces that
// selection, and is made before the first page is handed over. A document
// of blank pages alone keeps them.
func selectWrittenPages(stream *typeset.Stream, o *convertConfig, pages []*typeset.Page) {
	kept := make([]int, 0, len(pages))
	for i, p := range pages {
		if !p.Blank {
			kept = append(kept, i+1)
		}
	}
	if len(kept) == len(pages) || len(kept) == 0 {
		return
	}
	spec := o.pageRanges
	stream.Select(func(count int) ([]int, error) {
		if count != len(pages) {
			return nil, fmt.Errorf("selecting pages: %d pages for %d laid out", count, len(pages))
		}
		if spec == "" {
			return kept, nil
		}
		picked, err := ParsePageRanges(spec, len(kept))
		if err != nil {
			return nil, fmt.Errorf("selecting pages: %w: %w", ErrInvalidConvertOptions, err)
		}
		out := make([]int, len(picked))
		for i, n := range picked {
			out[i] = kept[n-1]
		}
		return out, nil
	})
}

// selectPages makes stream write the pages that o's page range
// specification names, resolved against the pages the document lays out on
// with [ParsePageRanges], in the order it lists them; an empty
// specification keeps every page. A specification [ParsePageRanges] refuses
// fails the stream with [ErrInvalidConvertOptions] wrapping its error.
//
// A conversion of kind whose converter writes each page as it lays it out,
// a text source or an image file, decides the selection page by page
// ([pageRangeOrder]), so that it holds the pages it writes later than they
// come, not every page.
func selectPages(stream *typeset.Stream, o *convertConfig, kind convertKind) {
	if o.pageRanges == "" {
		return
	}
	spec := o.pageRanges
	if kind == kindText || kind == kindImage {
		if order, ok := newPageRangeOrder(spec); ok {
			stream.SelectInOrder(order)
			return
		}
	}
	stream.Select(func(count int) ([]int, error) {
		return resolvePageRanges(spec, count)
	})
}

// resolvePageRanges resolves spec against count pages with
// [ParsePageRanges], its error wrapped in [ErrInvalidConvertOptions].
func resolvePageRanges(spec string, count int) ([]int, error) {
	pages, err := ParsePageRanges(spec, count)
	if err != nil {
		return nil, fmt.Errorf("selecting pages: %w: %w", ErrInvalidConvertOptions, err)
	}
	return pages, nil
}
